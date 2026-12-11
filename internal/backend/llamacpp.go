package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// Process is one spawned llama-server, seen only through what the hub needs.
type Process interface {
	// Stop asks the process to exit and gives it grace before the tree is
	// killed; an idle model leaves this way, so it can unload instead of
	// being cut off.
	Stop(grace time.Duration) error
	// Kill takes the tree down now, for the hub itself going away.
	Kill() error
	Exited() <-chan struct{}
	Tail() string
}

// SpawnFunc starts a process with the full environment it should see, the
// hub's own first. Production uses execSpawn; tests replace it.
type SpawnFunc func(bin string, args, env []string) (Process, error)

// LlamaCPP owns one llama-server binary and the processes it starts, one per
// model. A model is loaded on first use and stopped after the idle timeout
// with no request in flight — that is the whole placement policy.
//
// Nothing a request carries reaches a command line: the binary, model path,
// port and extra flags all come from the configuration file, and a model id
// only selects an entry that already exists.
type LlamaCPP struct {
	name  string
	bin   string
	idle  time.Duration
	start time.Duration
	// budget is the declared ceiling in MB over every model that is
	// resident or loading; zero means no ceiling.
	budget int

	client *http.Client
	spawn  SpawnFunc

	mu      sync.Mutex
	entries map[string]*entry
	order   []*entry
	// roomChanged is closed and replaced whenever room may have been freed:
	// a model's last request finishing, a stop, a start that failed. A waiter
	// takes this channel under mu just before it unlocks to sleep, so a
	// release cannot land between "no room" and "asleep" and be lost.
	roomChanged chan struct{}
	// waiters are the models in line for room, oldest first. Their ids only
	// order the list for reporting: whoever wakes and finds the room takes
	// it, so a waiter that can never fit cannot block one that would.
	waiters    []waiter
	nextWaiter uint64
}

// NewLlamaCPP builds the backend over the models that already passed the
// file check in main, one process each.
func NewLlamaCPP(name, bin string, idle, start time.Duration, budgetMB int, models []config.LlamaModel) *LlamaCPP {
	b := &LlamaCPP{
		name:    name,
		bin:     bin,
		idle:    idle,
		start:   start,
		budget:  budgetMB,
		client:  &http.Client{},
		spawn:   execSpawn,
		entries: map[string]*entry{},

		roomChanged: make(chan struct{}),
	}
	for _, m := range models {
		e := &entry{b: b, id: m.ID, spec: m, base: fmt.Sprintf("http://127.0.0.1:%d", m.Port)}
		b.entries[m.ID] = e
		b.order = append(b.order, e)
	}
	return b
}

func (b *LlamaCPP) Name() string { return b.name }

func (b *LlamaCPP) Models(ctx context.Context) ([]ModelInfo, error) {
	b.mu.Lock()
	order := append([]*entry(nil), b.order...)
	b.mu.Unlock()

	out := make([]ModelInfo, 0, len(order))
	for _, e := range order {
		var size int64
		if st, err := os.Stat(e.spec.Path); err == nil {
			size = st.Size()
		}
		e.mu.Lock()
		loaded := e.proc != nil
		e.mu.Unlock()
		out = append(out, ModelInfo{
			ID:            e.id,
			Backend:       b.name,
			ContextLength: e.spec.Ctx,
			SizeBytes:     size,
			Loaded:        loaded,
			Capabilities:  e.capabilities(),
		})
	}
	return out, nil
}

func (b *LlamaCPP) Has(ctx context.Context, id string) (bool, error) {
	b.mu.Lock()
	_, ok := b.entries[id]
	b.mu.Unlock()
	return ok, nil
}

func (b *LlamaCPP) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	b.mu.Lock()
	e := b.entries[id]
	b.mu.Unlock()
	if e == nil {
		return nil, ErrUnknownModel
	}
	// The rewrite comes before the model is woken: a body the filters refuse
	// must not start a process for a request that cannot be sent.
	body, err := e.rewriteBody(body)
	if err != nil {
		return nil, err
	}
	if err := e.acquire(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		e.release()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := b.client.Do(req)
	if err != nil {
		e.release()
		return nil, err
	}
	resp.Body = &releaseBody{ReadCloser: resp.Body, release: e.release}
	return resp, nil
}

// rewriteBody applies this model's filters and use_model_name to a request
// body, in the order docs/agents.md declares: strip, set, then the name. A
// model that declares none gets the caller's slice back, so a plain entry pays
// nothing on the hot path. The caller's body is never written to: an entry
// that rewrites anything works on a freshly decoded copy.
func (e *entry) rewriteBody(body []byte) ([]byte, error) {
	strip, set := e.spec.FilterSpec()
	if len(strip) == 0 && len(set) == 0 && e.spec.UseModelName == "" {
		return body, nil
	}
	out, err := ApplyRequestFilters(body, strip, set)
	if err != nil {
		return nil, fmt.Errorf("model %q: %w", e.id, err)
	}
	if e.spec.UseModelName != "" {
		return SetModelName(out, e.spec.UseModelName)
	}
	return out, nil
}

// capabilities is what this model advertises: the operator's list when one is
// declared, else what its kind implies.
func (e *entry) capabilities() []string {
	if len(e.spec.Capabilities) > 0 {
		return append([]string(nil), e.spec.Capabilities...)
	}
	return llamaCapabilities(e.spec.Kind)
}

// llamaCapabilities reads the declared kind. Vision is not a kind here: the
// projector comes from the operator's args, and a capability this layer cannot
// check would make a client send an image to a model that drops it.
func llamaCapabilities(kind string) []string {
	switch kind {
	case config.KindEmbedding:
		return []string{CapEmbedding}
	case config.KindRerank:
		return []string{CapRerank}
	}
	return []string{CapChat}
}

// Embed carries an embeddings request to this model's own llama-server.
func (b *LlamaCPP) Embed(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return b.doModel(ctx, id, "/v1/embeddings", body)
}

// Rerank carries a Jina-shaped rerank request to this model's llama-server,
// which answers the same Jina shape.
func (b *LlamaCPP) Rerank(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return b.doModel(ctx, id, "/v1/rerank", body)
}

// doModel is the one path an embeddings or rerank request takes: the same
// acquire and release as chat, so an idle timer cannot stop a model that is
// still answering.
func (b *LlamaCPP) doModel(ctx context.Context, id, path string, body []byte) (*http.Response, error) {
	return b.doModelAccept(ctx, id, path, body, "")
}

// PostPath forwards a path this hub does not translate to the model's own
// llama-server, with the acquire and release doModel uses: an idle timer
// cannot stop a model that is still answering a passthrough.
func (b *LlamaCPP) PostPath(ctx context.Context, id, path string, body []byte) (*http.Response, error) {
	return b.doModelAccept(ctx, id, path, body, "application/json, text/event-stream")
}

// doModelAccept is doModel with the Accept header a chat-shaped client sends;
// an empty accept leaves it out.
func (b *LlamaCPP) doModelAccept(ctx context.Context, id, path string, body []byte, accept string) (*http.Response, error) {
	b.mu.Lock()
	e := b.entries[id]
	b.mu.Unlock()
	if e == nil {
		return nil, ErrUnknownModel
	}
	body, err := e.rewriteBody(body)
	if err != nil {
		return nil, err
	}
	if err := e.acquire(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.base+path, bytes.NewReader(body))
	if err != nil {
		e.release()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		e.release()
		return nil, err
	}
	resp.Body = &releaseBody{ReadCloser: resp.Body, release: e.release}
	return resp, nil
}

// UpstreamBase answers for a model whose process the hub owns: each one listens
// on its configured port whether or not it is running. Reporting the address of
// a stopped model is the point — the debugging proxy is how its absence is
// seen, and starting one to debug it would change what is being looked at.
func (b *LlamaCPP) UpstreamBase(id string) (string, bool) {
	b.mu.Lock()
	e := b.entries[id]
	b.mu.Unlock()
	if e == nil {
		return "", false
	}
	return e.base, true
}

// Unload stops one model's process with the graceful stop, cancelling the idle
// timer that would have done it later. An operator unload is a decision, not a
// hint: a request in flight on that model is cut off and sees the proxy error.
func (b *LlamaCPP) Unload(id string) error {
	b.mu.Lock()
	e := b.entries[id]
	b.mu.Unlock()
	if e == nil {
		return ErrUnknownModel
	}
	return e.unload()
}

// Close stops every process this backend started.
func (b *LlamaCPP) Close() error {
	b.mu.Lock()
	order := append([]*entry(nil), b.order...)
	b.mu.Unlock()
	for _, e := range order {
		e.stop()
	}
	return nil
}

// entry is the per-model process slot.
type entry struct {
	b    *LlamaCPP
	id   string
	spec config.LlamaModel
	base string

	mu       sync.Mutex
	proc     Process
	starting chan struct{}
	inflight int
	lastUsed time.Time
	timer    *time.Timer
}

// acquire makes sure the model's process is running and counts this request,
// so an idle timer cannot stop a server mid-stream. Concurrent first requests
// share one start: the later one waits on starting instead of spawning twice.
func (e *entry) acquire(ctx context.Context) error {
	for {
		e.mu.Lock()
		if e.starting != nil {
			ch := e.starting
			e.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if e.proc != nil {
			e.inflight++
			e.lastUsed = time.Now()
			e.cancelTimerLocked()
			e.mu.Unlock()
			return nil
		}
		e.starting = make(chan struct{})
		e.mu.Unlock()

		err := e.b.makeRoom(ctx, e)
		var p Process
		if err == nil {
			p, err = e.startProcess()
		}

		e.mu.Lock()
		if err == nil {
			e.proc = p
			e.inflight++
			e.lastUsed = time.Now()
		}
		close(e.starting)
		e.starting = nil
		e.mu.Unlock()
		if err != nil {
			// A start that failed — or a waiter that gave up — stops
			// holding room, and that is room the next waiter may use.
			// Without this the one behind it sleeps on a release that
			// already happened.
			e.b.notifyRoom()
		}
		return err
	}
}

func (e *entry) release() {
	e.mu.Lock()
	e.inflight--
	last := e.inflight <= 0
	if last {
		if idle := e.spec.IdleFor(e.b.idle); idle > 0 {
			e.cancelTimerLocked()
			e.timer = time.AfterFunc(idle, e.stopIfIdle)
		}
	}
	e.mu.Unlock()
	// A model whose last request just ended is the one a waiter can either
	// stream into or evict once its idle timer fires: either way, room is
	// about to move.
	if last {
		e.b.notifyRoom()
	}
}

func (e *entry) cancelTimerLocked() {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
}

func (e *entry) stopIfIdle() {
	e.mu.Lock()
	if e.inflight > 0 || e.proc == nil {
		e.mu.Unlock()
		return
	}
	// The lock stays held across the stop: a process still shutting down
	// holds the model's port, and a new one started beside it would fail its
	// start-up check on a socket the old server has not released yet.
	_ = e.proc.Stop(stopGrace)
	e.proc = nil
	e.mu.Unlock()
	// Announced after the model's lock is released: the order is always the
	// backend's lock then a model's, never the reverse.
	e.b.notifyRoom()
}

func (e *entry) stop() {
	e.mu.Lock()
	e.cancelTimerLocked()
	if e.proc != nil {
		_ = e.proc.Kill()
		e.proc = nil
	}
	e.mu.Unlock()
	e.b.notifyRoom()
}

// unload is the operator's stop: graceful, with the lock held across it for
// the reason stopIfIdle holds it — the port is not free until the process has
// exited, and a start in that window would fail its check on a socket the old
// server has not released.
func (e *entry) unload() error {
	e.mu.Lock()
	e.cancelTimerLocked()
	if e.proc == nil {
		e.mu.Unlock()
		return ErrUnknownModel
	}
	p := e.proc
	e.proc = nil
	err := p.Stop(stopGrace)
	e.mu.Unlock()
	e.b.notifyRoom()
	if err != nil {
		return fmt.Errorf("stop llama-server for %q: %w", e.id, err)
	}
	return nil
}

// startProcess spawns llama-server and waits for its check path to answer. It
// is not tied to the caller's request context: a client that disconnects while
// the model loads does not leave a half-loaded server behind or restart the
// load for the next caller.
//
// A load that keeps making progress keeps its time: every new progress value
// pushes the deadline out by the configured start timeout again, so a large
// model is killed only when the timeout passes with the load standing still.
func (e *entry) startProcess() (Process, error) {
	p, err := e.b.spawn(e.b.bin, e.args(), e.env())
	if err != nil {
		return nil, fmt.Errorf("start llama-server for %q: %w", e.id, err)
	}
	start := e.spec.StartFor(e.b.start)
	// Two failures the caller should not have to guess between: a server
	// that never answered the check path at all, and one that answered and
	// then stopped moving.
	deadline := time.Now().Add(start)
	var lastProgress *float64
	answered := false
	for {
		ready, progress, message := e.probe(context.Background())
		if ready {
			return p, nil
		}
		if progress != nil || message != "" {
			// The server is talking, so a timeout from here on is a stalled
			// load, not an absent server.
			answered = true
		}
		if progress != nil && (lastProgress == nil || *progress != *lastProgress) {
			// Only a value that moved buys more time. A stuck load goes on
			// rewriting its ETA — "2s left", "1s left" — with progress that
			// never changes, so extending on the text would hold the caller
			// until the machine gives up rather than until the timeout.
			lastProgress = progress
			deadline = time.Now().Add(start)
		}
		select {
		case <-p.Exited():
			return nil, fmt.Errorf("llama-server for %q exited while loading: %s", e.id, lastLine(p.Tail()))
		case <-time.After(probeInterval):
		}
		if time.Now().After(deadline) {
			_ = p.Kill()
			if answered {
				return nil, fmt.Errorf("llama-server for %q made no loading progress for %s: %s", e.id, start, lastLine(p.Tail()))
			}
			return nil, fmt.Errorf("llama-server for %q did not answer %s within %s: %s", e.id, e.checkPath(), start, lastLine(p.Tail()))
		}
	}
}

// checkPath is what the start-up wait polls: the configured path, or /health.
func (e *entry) checkPath() string {
	if e.spec.CheckPath != "" {
		return e.spec.CheckPath
	}
	return "/health"
}

// probe asks the check path whether the server is up yet, and while it is not,
// what the load says about itself. A 200 is ready, and its body is drained so
// the connection can be reused. Any other answer is read up to probeMaxBytes
// for a progress fraction or a message; a body that says neither — llama.cpp's
// own text, a proxy's HTML page — is simply no news, which is what an
// unreachable server has to report too.
func (e *entry) probe(ctx context.Context) (ready bool, progress *float64, message string) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+e.checkPath(), nil)
	if err != nil {
		return false, nil, ""
	}
	resp, err := e.b.client.Do(req)
	if err != nil {
		return false, nil, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, probeMaxBytes))
		return true, nil, ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, probeMaxBytes))
	progress, message = probeProgress(body)
	return false, progress, message
}

// probeProgress reads a loading report out of a not-ready answer. A fraction
// outside 0..1 is clamped rather than dropped: llama.cpp has reported both a
// percentage and a fraction across versions.
func probeProgress(body []byte) (progress *float64, message string) {
	var said struct {
		Progress *float64 `json:"progress"`
		Message  string   `json:"message"`
	}
	if err := json.Unmarshal(body, &said); err != nil {
		return nil, ""
	}
	if p := said.Progress; p != nil && !math.IsNaN(*p) {
		v := *p
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		progress = &v
	}
	return progress, cleanProbeMessage(said.Message)
}

// cleanProbeMessage folds the whitespace in a reported message and bounds it,
// so a server that sends a paragraph or a terminal repaint cannot turn an error
// line into pages of output.
func cleanProbeMessage(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > probeMessageRunes {
		s = string(r[:probeMessageRunes])
	}
	return s
}

const (
	// stopGrace is how long an idle server is given to unload its model and
	// exit on its own before the tree is killed.
	stopGrace = 5 * time.Second
	// probeInterval is how often an unready server is asked again.
	probeInterval = 200 * time.Millisecond
	// probeTimeout bounds one probe, so a socket that accepts and never
	// answers cannot stretch the start-up wait past its deadline.
	probeTimeout = 2 * time.Second
	// probeMaxBytes bounds what a not-ready body may cost the hub.
	probeMaxBytes = 64 << 10
	// probeMessageRunes bounds the message kept from such a body.
	probeMessageRunes = 1024
)

// env is the hub's environment followed by this model's own, key by key in
// sorted order so two starts of the same entry see the same environment.
func (e *entry) env() []string {
	env := os.Environ()
	if len(e.spec.Env) == 0 {
		return env
	}
	keys := make([]string, 0, len(e.spec.Env))
	for k := range e.spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+e.spec.Env[k])
	}
	return env
}

// args builds the command line entirely from the configuration entry.
func (e *entry) args() []string {
	args := []string{"-m", e.spec.Path, "--host", "127.0.0.1", "--port", strconv.Itoa(e.spec.Port)}
	if e.spec.Ctx > 0 {
		args = append(args, "-c", strconv.Itoa(e.spec.Ctx))
	}
	if e.spec.NGL > 0 {
		args = append(args, "-ngl", strconv.Itoa(e.spec.NGL))
	}
	// The kind decides the server's mode; without the flag llama-server
	// answers /v1/embeddings and /v1/rerank with 404.
	switch e.spec.Kind {
	case config.KindEmbedding:
		args = append(args, "--embeddings")
	case config.KindRerank:
		args = append(args, "--reranking")
	}
	return append(args, e.spec.Args...)
}

// waiter is one model's place in line for room. The id identifies the place
// across the list being rebuilt; the entry is what is waiting for it.
type waiter struct {
	id   uint64
	want *entry
}

// makeRoom makes room under the budget for want: it stops idle models first,
// and when everything holding room is busy it waits for one of them rather than
// refusing the caller over room that is about to come free. Each decision is
// taken under the backend's lock, so two requests cannot both count the same
// free memory; the wait itself is not, because releasing a request would then
// need the very lock the waiter gave up.
//
// A model that is loading or streaming is never a victim: killing it would fail
// a request that is already being served.
func (b *LlamaCPP) makeRoom(ctx context.Context, want *entry) error {
	if b.budget <= 0 || want.spec.RAMMB <= 0 {
		return nil
	}
	if want.spec.RAMMB > b.budget {
		// Waiting cannot help: the model is larger than the whole ceiling.
		return fmt.Errorf("%w: %q needs %d MB, more than the whole %d MB budget", ErrNoBudget, want.id, want.spec.RAMMB, b.budget)
	}
	w := &waiter{want: want}
	// Every way out of here leaves the line, including a cancelled context.
	defer b.dropWaiter(w)

	for {
		b.mu.Lock()
		used := b.usedLocked(want)
		if used+want.spec.RAMMB <= b.budget {
			b.mu.Unlock()
			return nil
		}
		if victim := b.lruLocked(want); victim != nil {
			b.mu.Unlock()
			// stop() frees the room and wakes the other waiters; the loop
			// counts again with the victim gone.
			victim.stop()
			continue
		}
		// Everything holding room is busy, and each of those notifies when it
		// lets go. Taking the place in line and the channel under the same
		// lock is what makes the wake impossible to lose: a release after
		// this unlock already sees the waiter's channel closed.
		b.addWaiterLocked(w)
		changed := b.roomChanged
		b.mu.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// notifyRoomLocked says that room may have been freed. The channel is closed
// and replaced, so every waiter asleep on the old one wakes once; called with
// mu held, and a waiter reads it under mu, so neither can miss the other.
func (b *LlamaCPP) notifyRoomLocked() {
	close(b.roomChanged)
	b.roomChanged = make(chan struct{})
}

// notifyRoom is notifyRoomLocked for callers holding a model's lock instead;
// they release it first, so the order is always the backend's lock then a
// model's, never the reverse.
func (b *LlamaCPP) notifyRoom() {
	b.mu.Lock()
	b.notifyRoomLocked()
	b.mu.Unlock()
}

// addWaiterLocked gives w a place in line if it has none, with mu held.
func (b *LlamaCPP) addWaiterLocked(w *waiter) {
	if w.id != 0 {
		return
	}
	b.nextWaiter++
	w.id = b.nextWaiter
	b.waiters = append(b.waiters, *w)
}

// removeWaiterLocked takes w out of the line, with mu held. A waiter that is
// woken and finds no room is added again at the back, so the report cannot
// show a model in two places.
func (b *LlamaCPP) removeWaiterLocked(w *waiter) {
	if w.id == 0 {
		return
	}
	for i := range b.waiters {
		if b.waiters[i].id == w.id {
			b.waiters = append(b.waiters[:i], b.waiters[i+1:]...)
			break
		}
	}
	w.id = 0
}

func (b *LlamaCPP) dropWaiter(w *waiter) {
	b.mu.Lock()
	b.removeWaiterLocked(w)
	b.mu.Unlock()
}

// waitingLocked reports whether e is in line for room, with mu held.
func (b *LlamaCPP) waitingLocked(e *entry) bool {
	for i := range b.waiters {
		if b.waiters[i].want == e {
			return true
		}
	}
	return false
}

// QueuePosition is a model's 1-based place in line for room, or 0 when it is
// not waiting. It is what the loading signal reports, so a client told to wait
// can say how far down the queue it is.
func (b *LlamaCPP) QueuePosition(id string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.waiters {
		if b.waiters[i].want.id == id {
			return i + 1
		}
	}
	return 0
}

// usedLocked is the declared size of every model holding room right now, with
// mu held and want and the models merely queued left out. A queued model holds
// nothing yet: counting it would let two waiters each see room the other one
// does not have, and neither would ever start.
func (b *LlamaCPP) usedLocked(want *entry) int {
	used := 0
	for _, e := range b.order {
		if e == want || b.waitingLocked(e) {
			continue
		}
		e.mu.Lock()
		held := e.proc != nil || e.starting != nil
		e.mu.Unlock()
		if held {
			used += e.spec.RAMMB
		}
	}
	return used
}

// lruLocked is the least recently used model that can be stopped safely:
// resident, with nothing in flight, and with a declared size so stopping it
// actually frees room.
func (b *LlamaCPP) lruLocked(want *entry) *entry {
	var best *entry
	var bestAt time.Time
	for _, e := range b.order {
		// A protected model turns a full budget into an earlier queue wait,
		// by design: the caller sleeps until the model it cannot evict lets
		// go of its request rather than losing a model the operator pinned.
		if e == want || e.spec.RAMMB <= 0 || e.spec.Protect {
			continue
		}
		e.mu.Lock()
		idle := e.proc != nil && e.inflight == 0 && e.starting == nil
		at := e.lastUsed
		e.mu.Unlock()
		if !idle {
			continue
		}
		if best == nil || at.Before(bestAt) {
			best, bestAt = e, at
		}
	}
	return best
}

// Budget reports what the resident models hold and the declared cap, in MB. A
// model waiting for room holds nothing and is not counted.
func (b *LlamaCPP) Budget() (usedMB, totalMB int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.usedLocked(nil), b.budget
}

// releaseBody releases the model when the response body is closed, however
// the request ends.
type releaseBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (r *releaseBody) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.release)
	return err
}

func lastLine(s string) string {
	s = strings.TrimRight(s, "\r\n")
	if i := strings.LastIndexAny(s, "\r\n"); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 200 {
		s = s[len(s)-200:]
	}
	if s == "" {
		return "(no output)"
	}
	return s
}
