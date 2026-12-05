package backend

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// Process is one spawned llama-server, seen only through what the hub needs.
type Process interface {
	Kill() error
	Exited() <-chan struct{}
	Tail() string
}

// SpawnFunc starts a process. Production uses execSpawn; tests replace it.
type SpawnFunc func(bin string, args []string) (Process, error)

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

		err := e.b.makeRoom(e)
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
		return err
	}
}

func (e *entry) release() {
	e.mu.Lock()
	e.inflight--
	if e.inflight <= 0 && e.b.idle > 0 {
		e.cancelTimerLocked()
		e.timer = time.AfterFunc(e.b.idle, e.stopIfIdle)
	}
	e.mu.Unlock()
}

func (e *entry) cancelTimerLocked() {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
}

func (e *entry) stopIfIdle() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inflight > 0 || e.proc == nil {
		return
	}
	_ = e.proc.Kill()
	e.proc = nil
}

func (e *entry) stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancelTimerLocked()
	if e.proc != nil {
		_ = e.proc.Kill()
		e.proc = nil
	}
}

// startProcess spawns llama-server and waits for its /health to answer. It is
// not tied to the caller's request context: a client that disconnects while
// the model loads does not leave a half-loaded server behind or restart the
// load for the next caller.
func (e *entry) startProcess() (Process, error) {
	p, err := e.b.spawn(e.b.bin, e.args())
	if err != nil {
		return nil, fmt.Errorf("start llama-server for %q: %w", e.id, err)
	}
	deadline := time.Now().Add(e.b.start)
	for {
		if e.healthy() {
			return p, nil
		}
		select {
		case <-p.Exited():
			return nil, fmt.Errorf("llama-server for %q exited while loading: %s", e.id, lastLine(p.Tail()))
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			_ = p.Kill()
			return nil, fmt.Errorf("llama-server for %q did not answer /health within %s: %s", e.id, e.b.start, lastLine(p.Tail()))
		}
	}
}

func (e *entry) healthy() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := e.b.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode == http.StatusOK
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
	return append(args, e.spec.Args...)
}

// makeRoom stops idle models until want fits under the budget. The backend's
// lock is held across the whole decision, so two requests cannot both see the
// same free memory. A model that is loading or streaming is never a victim:
// killing it would fail a request that is already being served.
func (b *LlamaCPP) makeRoom(want *entry) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.budget <= 0 || want.spec.RAMMB <= 0 {
		return nil
	}
	for {
		used := 0
		for _, e := range b.order {
			if e == want {
				continue
			}
			e.mu.Lock()
			busy := e.proc != nil || e.starting != nil
			e.mu.Unlock()
			if busy {
				used += e.spec.RAMMB
			}
		}
		if used+want.spec.RAMMB <= b.budget {
			return nil
		}
		victim := b.lruLocked(want)
		if victim == nil {
			return fmt.Errorf("%w: %q needs %d MB, %d MB of %d MB is held and none of it is idle", ErrNoBudget, want.id, want.spec.RAMMB, used, b.budget)
		}
		victim.stop()
	}
}

// lruLocked is the least recently used model that can be stopped safely:
// resident, with nothing in flight, and with a declared size so stopping it
// actually frees room.
func (b *LlamaCPP) lruLocked(want *entry) *entry {
	var best *entry
	var bestAt time.Time
	for _, e := range b.order {
		if e == want || e.spec.RAMMB <= 0 {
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

// Budget reports what the resident models hold and the declared cap, in MB.
func (b *LlamaCPP) Budget() (usedMB, totalMB int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.order {
		e.mu.Lock()
		if e.proc != nil || e.starting != nil {
			usedMB += e.spec.RAMMB
		}
		e.mu.Unlock()
	}
	return usedMB, b.budget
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
