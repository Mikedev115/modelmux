package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

type fakeProc struct {
	killed atomic.Bool
	exited chan struct{}
	once   sync.Once
}

func newFakeProc() *fakeProc { return &fakeProc{exited: make(chan struct{})} }

func (p *fakeProc) Kill() error {
	p.killed.Store(true)
	p.once.Do(func() { close(p.exited) })
	return nil
}

func (p *fakeProc) Stop(time.Duration) error { return p.Kill() }

func (p *fakeProc) Exited() <-chan struct{} { return p.exited }

func (p *fakeProc) Tail() string { return "boom" }

func testModel(t *testing.T, id string) config.LlamaModel {
	t.Helper()
	p := filepath.Join(t.TempDir(), id+".gguf")
	if err := os.WriteFile(p, []byte("GGUF"), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.LlamaModel{ID: id, Path: p}
}

func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[]}`)
	}))
}

func waitFor(t *testing.T, cond func() bool, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not met in time")
}

// An operator unload stops the process now instead of at the idle timeout,
// cancels the timer that would have done it later, and has nothing to stop the
// second time.
func TestLlamaCPPUnloadStopsProcess(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m})
	proc := newFakeProc()
	b.spawn = func(string, []string, []string) (Process, error) { return proc, nil }

	resp, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	if err := b.Unload("m1"); err != nil {
		t.Fatalf("unload: %v", err)
	}
	if !proc.killed.Load() {
		t.Fatal("the process was not stopped")
	}
	if err := b.Unload("m1"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("second unload = %v, want ErrUnknownModel", err)
	}
	if err := b.Unload("never-configured"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("unload of an unknown id = %v, want ErrUnknownModel", err)
	}
}

// The debugging proxy's address is configuration, not state: it is reported
// whether or not the model is running, so looking at a stopped model never
// starts one.
func TestLlamaCPPUpstreamBaseNeedsNoProcess(t *testing.T) {
	m := testModel(t, "m1")
	m.Port = 18099
	b := NewLlamaCPP("gpu", "llama-server", time.Minute, time.Second, 0, []config.LlamaModel{m})

	base, ok := b.UpstreamBase("m1")
	if !ok || base != "http://127.0.0.1:18099" {
		t.Fatalf("UpstreamBase(m1) = %q, %v, want the configured port", base, ok)
	}
	if _, ok := b.UpstreamBase("other"); ok {
		t.Fatal("UpstreamBase answered for an id this backend does not hold")
	}
}

// PostPath is a passthrough: it reaches the model's own server on the path the
// hub names, and releases the slot the way a chat request does.
func TestLlamaCPPPostPathForwardsAndReleases(t *testing.T) {
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"response"}`)
	}))
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Minute, 2*time.Second, 0, []config.LlamaModel{m})
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }

	resp, err := b.PostPath(context.Background(), "m1", "/v1/responses", []byte(`{"model":"m1"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if gotPath != "/v1/responses" || !strings.Contains(string(body), "response") {
		t.Fatalf("server saw %q and answered %s", gotPath, body)
	}
	b.mu.Lock()
	e := b.entries["m1"]
	b.mu.Unlock()
	e.mu.Lock()
	inflight := e.inflight
	e.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("inflight = %d after the body closed, want 0", inflight)
	}
}

func TestLlamaCPPStartsOnFirstUseThenStopsWhenIdle(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", 50*time.Millisecond, 2*time.Second, 0, []config.LlamaModel{m})

	var calls atomic.Int32
	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(bin string, args, env []string) (Process, error) {
		calls.Add(1)
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}

	chat := func() {
		resp, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	chat()
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(procs) == 1 && procs[0].killed.Load()
	}, 2*time.Second)

	// The next request starts a fresh process instead of talking to a dead one.
	chat()
	if got := calls.Load(); got != 2 {
		t.Fatalf("spawn calls = %d, want 2", got)
	}
}

func TestLlamaCPPDoesNotStopWhileRequestInFlight(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", 50*time.Millisecond, 2*time.Second, 0, []config.LlamaModel{m})
	p := newFakeProc()
	b.spawn = func(string, []string, []string) (Process, error) { return p, nil }

	resp1, err := b.OpenChat(context.Background(), "m1", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := b.OpenChat(context.Background(), "m1", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp1.Body.Close()
	time.Sleep(150 * time.Millisecond)
	if p.killed.Load() {
		t.Fatal("process was killed while a request was still in flight")
	}
	_ = resp2.Body.Close()
	waitFor(t, func() bool { return p.killed.Load() }, 2*time.Second)
}

func TestLlamaCPPStartFailureIsReported(t *testing.T) {
	m := testModel(t, "m1")
	m.Port = 18099
	b := NewLlamaCPP("gpu", "llama-server", time.Minute, time.Second, 0, []config.LlamaModel{m})
	b.spawn = func(string, []string, []string) (Process, error) { return nil, fmt.Errorf("boom") }
	if _, err := b.OpenChat(context.Background(), "m1", []byte(`{}`)); err == nil {
		t.Fatal("want an error when the process cannot start")
	}
}

func TestLlamaCPPUnknownModel(t *testing.T) {
	b := NewLlamaCPP("gpu", "x", time.Minute, time.Second, 0, nil)
	if _, err := b.OpenChat(context.Background(), "nope", nil); err != ErrUnknownModel {
		t.Fatalf("err = %v", err)
	}
}

func TestLlamaCPPListsConfiguredModel(t *testing.T) {
	m := testModel(t, "m1")
	m.Ctx = 8192
	b := NewLlamaCPP("gpu", "x", time.Minute, time.Second, 0, []config.LlamaModel{m})
	models, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ContextLength != 8192 || models[0].SizeBytes != 4 || models[0].Loaded {
		t.Fatalf("models = %+v", models)
	}
}

// The command line is built from the configuration only: an id that a client
// could shape never reaches the arguments.
func TestLlamaCPPArgsComeFromConfig(t *testing.T) {
	m := testModel(t, "m1")
	m.Port = 18080
	m.Ctx = 4096
	m.NGL = 99
	m.Args = []string{"-fa"}
	b := NewLlamaCPP("gpu", "llama-server", time.Minute, time.Second, 0, []config.LlamaModel{m})
	args := b.entries["m1"].args()
	want := []string{"-m", m.Path, "--host", "127.0.0.1", "--port", "18080", "-c", "4096", "-ngl", "99", "-fa"}
	if len(args) != len(want) {
		t.Fatalf("args = %q", args)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args = %q, want %q", args, want)
		}
	}
}

func TestLlamaCPPKeepsWithinBudget(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB = port, 4000
	c := testModel(t, "c")
	c.Port, c.RAMMB = port, 4000
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 6000, []config.LlamaModel{a, c})

	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	chat := func(id string) {
		resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	alive := func(i int) bool {
		mu.Lock()
		defer mu.Unlock()
		return i < len(procs) && !procs[i].killed.Load()
	}

	chat("a")
	chat("c")
	if alive(0) || !alive(1) {
		t.Fatalf("a should have been stopped to make room for c (spawns=%d)", len(procs))
	}
	chat("a")
	if alive(1) || !alive(2) {
		t.Fatalf("c should have been stopped to make room for a (spawns=%d)", len(procs))
	}
	if used, total := b.Budget(); used != 4000 || total != 6000 {
		t.Fatalf("budget = %d/%d MB, want 4000/6000", used, total)
	}
}

func TestLlamaCPPRefusesModelLargerThanBudget(t *testing.T) {
	m := testModel(t, "big")
	m.Port, m.RAMMB = 18080, 20000
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 8000, []config.LlamaModel{m})
	var spawned atomic.Bool
	b.spawn = func(string, []string, []string) (Process, error) {
		spawned.Store(true)
		return newFakeProc(), nil
	}

	_, err := b.OpenChat(context.Background(), "big", []byte(`{}`))
	if !errors.Is(err, ErrNoBudget) {
		t.Fatalf("err = %v, want ErrNoBudget", err)
	}
	if spawned.Load() {
		t.Fatal("a model larger than the budget must not be spawned")
	}
}

func TestLlamaCPPDoesNotEvictWhileInFlight(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB = port, 4000
	c := testModel(t, "c")
	c.Port, c.RAMMB = port, 4000
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 4000, []config.LlamaModel{a, c})
	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}

	held, err := b.OpenChat(context.Background(), "a", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// The only model holding memory is being used, so the other one waits
	// for it instead of killing a request in flight.
	done := make(chan error, 1)
	go func() {
		resp, err := b.OpenChat(context.Background(), "c", []byte(`{}`))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			err = resp.Body.Close()
		}
		done <- err
	}()
	time.Sleep(150 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("c was answered while a held the budget: %v", err)
	default:
	}
	mu.Lock()
	aAlive := len(procs) == 1 && !procs[0].killed.Load()
	mu.Unlock()
	if !aAlive {
		t.Fatal("a was killed while its request was in flight")
	}

	_ = held.Body.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("after release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("c never got the room a released")
	}
}

// A load that keeps reporting progress is not killed at the timeout; a load
// that only keeps rewording its message, with progress standing still, is.
func TestStartExtendsDeadlineOnProgress(t *testing.T) {
	began := time.Now()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch elapsed := time.Since(began); {
		case elapsed < 120*time.Millisecond:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"progress":0.1}`)
		case elapsed < 300*time.Millisecond:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"progress":0.6}`)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}
	}))
	defer ts.Close()

	m := testModel(t, "slow")
	m.Port = portOf(t, ts.URL)
	// The load answers /health for longer than the start timeout, and only
	// the moving progress value keeps the wait alive past it.
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 300*time.Millisecond, 0, []config.LlamaModel{m})
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }
	resp, err := b.OpenChat(context.Background(), "slow", []byte(`{"model":"slow"}`))
	if err != nil {
		t.Fatalf("a load that is progressing was timed out: %v", err)
	}
	_ = resp.Body.Close()

	// The same timeout against a server that only says it is loading: the
	// text changes nothing, so the start fails and says which timeout it was.
	stuck := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"loading, almost there"}`)
	}))
	defer stuck.Close()
	m2 := testModel(t, "stuck")
	m2.Port = portOf(t, stuck.URL)
	b2 := NewLlamaCPP("gpu", "llama-server", time.Hour, 300*time.Millisecond, 0, []config.LlamaModel{m2})
	b2.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }
	_, err = b2.OpenChat(context.Background(), "stuck", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "no loading progress") {
		t.Fatalf("err = %v, want a no-loading-progress timeout", err)
	}
}

// The declared kind is what makes llama-server answer the non-chat routes: a
// process started without the flag 404s /v1/embeddings and /v1/rerank.
func TestLlamaCPPKindSelectsServerMode(t *testing.T) {
	cases := map[string]string{
		config.KindEmbedding: "--embeddings",
		config.KindRerank:    "--reranking",
	}
	for kind, want := range cases {
		m := testModel(t, "m-"+kind)
		m.Port = 18080
		m.Kind = kind
		b := NewLlamaCPP("gpu", "llama-server", time.Minute, time.Second, 0, []config.LlamaModel{m})
		found := false
		for _, a := range b.entries[m.ID].args() {
			if a == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: args %q missing %s", kind, b.entries[m.ID].args(), want)
		}
		if caps := llamaCapabilities(kind); len(caps) != 1 || caps[0] != kind {
			t.Errorf("%s: capabilities = %q", kind, caps)
		}
	}
	if caps := llamaCapabilities(config.KindChat); len(caps) != 1 || caps[0] != CapChat {
		t.Errorf("chat capabilities = %q", caps)
	}
}

// A model's own idle_timeout decides when its process is stopped; the
// backend's value applies to the models that did not declare one.
func TestLlamaCPPUsesPerModelIdleTimeout(t *testing.T) {
	quickServer := fakeServer(t)
	defer quickServer.Close()
	slowServer := fakeServer(t)
	defer slowServer.Close()

	quick := testModel(t, "quick")
	quick.Port = portOf(t, quickServer.URL)
	quick.IdleTimeout = "40ms"
	slow := testModel(t, "slow")
	slow.Port = portOf(t, slowServer.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{quick, slow})

	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	chat := func(id string) {
		resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	killed := func(i int) bool {
		mu.Lock()
		defer mu.Unlock()
		return i < len(procs) && procs[i].killed.Load()
	}

	chat("quick")
	chat("slow")
	waitFor(t, func() bool { return killed(0) }, 2*time.Second)
	if killed(1) {
		t.Fatal("the backend's idle timeout stopped a model that declared its own")
	}
}

// A model's own start_timeout is the one its failed start reports.
func TestLlamaCPPUsesPerModelStartTimeout(t *testing.T) {
	stuck := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"loading"}`)
	}))
	defer stuck.Close()

	m := testModel(t, "stuck")
	m.Port = portOf(t, stuck.URL)
	m.StartTimeout = "50ms"
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Hour, 0, []config.LlamaModel{m})
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }

	_, err := b.OpenChat(context.Background(), "stuck", []byte(`{}`))
	if err == nil {
		t.Fatal("want a start timeout")
	}
	if !strings.Contains(err.Error(), "50ms") {
		t.Fatalf("err = %v, want the model's own start timeout", err)
	}
	if strings.Contains(err.Error(), "1h0m0s") {
		t.Fatalf("err = %v, want the backend's timeout left out", err)
	}
}

// A protected model is not the one an over-budget start evicts, even when it
// is the least recently used resident model.
func TestLlamaCPPProtectKeepsModelOutOfLRU(t *testing.T) {
	pinned := testModel(t, "pinned")
	pinned.RAMMB, pinned.Protect = 4000, true
	other := testModel(t, "other")
	other.RAMMB = 4000
	want := testModel(t, "want")
	want.RAMMB = 4000
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 6000, []config.LlamaModel{pinned, other, want})

	for id, at := range map[string]time.Time{
		"pinned": time.Now().Add(-2 * time.Minute),
		"other":  time.Now().Add(-time.Minute),
	} {
		e := b.entries[id]
		e.mu.Lock()
		e.proc = newFakeProc()
		e.lastUsed = at
		e.mu.Unlock()
	}

	b.mu.Lock()
	victim := b.lruLocked(b.entries["want"])
	b.mu.Unlock()
	if victim == nil || victim.id != "other" {
		t.Fatalf("victim = %v, want the unprotected model", victim)
	}

	// With only protected models resident there is no victim at all: the
	// request waits for room instead of taking a pinned model away.
	b.entries["other"].stop()
	b.mu.Lock()
	victim = b.lruLocked(b.entries["want"])
	b.mu.Unlock()
	if victim != nil {
		t.Fatalf("victim = %q, want none while every resident model is protected", victim.id)
	}
}

// A declared capability list is what /v1/models reports, even where the kind
// says otherwise; a model that declares none keeps the kind's mapping.
func TestLlamaCPPCapabilitiesOverrideKind(t *testing.T) {
	declared := testModel(t, "vision")
	declared.Kind = config.KindEmbedding
	declared.Capabilities = []string{config.CapEmbedding, config.CapVision}
	plain := testModel(t, "plain")
	plain.Kind = config.KindRerank
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{declared, plain})

	infos, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(infos[0].Capabilities, ","); got != "embedding,vision" {
		t.Errorf("declared capabilities = %q, want embedding,vision", got)
	}
	if got := strings.Join(infos[1].Capabilities, ","); got != config.CapRerank {
		t.Errorf("kind capabilities = %q, want rerank", got)
	}
}

func TestLlamaCPPConcurrentFirstAcquireSpawnsOnce(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m})

	var spawns atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	b.spawn = func(string, []string, []string) (Process, error) {
		if spawns.Add(1) == 1 {
			close(started)
		}
		<-release
		return newFakeProc(), nil
	}

	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			resp, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				err = resp.Body.Close()
			}
			errs <- err
		}()
	}
	<-started
	// Give the other callers time to reach acquire and wait on the start.
	time.Sleep(100 * time.Millisecond)
	if got := spawns.Load(); got != 1 {
		t.Fatalf("spawns while starting = %d, want 1", got)
	}
	close(release)
	for i := 0; i < n; i++ {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatalf("concurrent request %d: %v", i, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("concurrent request %d never finished", i)
		}
	}
	if got := spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d, want exactly 1 for concurrent first requests", got)
	}
}

func TestLlamaCPPWaiterCancelsWhileStarting(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m})

	var spawns atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	b.spawn = func(string, []string, []string) (Process, error) {
		spawns.Add(1)
		close(started)
		<-release
		return newFakeProc(), nil
	}

	first := make(chan error, 1)
	go func() {
		resp, err := b.OpenChat(context.Background(), "m1", []byte(`{}`))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			err = resp.Body.Close()
		}
		first <- err
	}()
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan error, 1)
	go func() {
		_, err := b.OpenChat(ctx, "m1", []byte(`{}`))
		second <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-second:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled waiter err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a waiter whose context was cancelled did not return while the model was starting")
	}
	select {
	case err := <-first:
		t.Fatalf("the starting request returned before the spawn was released: %v", err)
	default:
	}

	close(release)
	select {
	case err := <-first:
		if err != nil {
			t.Fatalf("starting request: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the starting request never finished")
	}
	if got := spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d, want 1", got)
	}
}

func TestLlamaCPPModelIdleOverrideCanOutlastBackend(t *testing.T) {
	quickServer := fakeServer(t)
	defer quickServer.Close()
	slowServer := fakeServer(t)
	defer slowServer.Close()

	quick := testModel(t, "quick")
	quick.Port = portOf(t, quickServer.URL)
	slow := testModel(t, "slow")
	slow.Port = portOf(t, slowServer.URL)
	slow.IdleTimeout = "10m"
	b := NewLlamaCPP("gpu", "llama-server", 40*time.Millisecond, 2*time.Second, 0, []config.LlamaModel{quick, slow})

	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	chat := func(id string) {
		t.Helper()
		resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	killed := func(i int) bool {
		mu.Lock()
		defer mu.Unlock()
		return i < len(procs) && procs[i].killed.Load()
	}

	chat("quick")
	chat("slow")
	waitFor(t, func() bool { return killed(0) }, 2*time.Second)
	time.Sleep(150 * time.Millisecond)
	if killed(1) {
		t.Fatal("the backend's short idle timeout stopped a model that declared a longer one")
	}
	if err := b.Unload("slow"); err != nil {
		t.Fatalf("Unload(slow): %v", err)
	}
	if !killed(1) {
		t.Fatal("Unload did not stop the model with its own idle_timeout")
	}
}

func TestLlamaCPPUnloadCutsRequestInFlight(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	other := testModel(t, "m2")
	other.Port = 18081
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m, other})
	t.Cleanup(func() { _ = b.Close() })

	p := newFakeProc()
	b.spawn = func(string, []string, []string) (Process, error) { return p, nil }

	if err := b.Unload("m2"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("Unload of a configured but never-loaded model = %v, want ErrUnknownModel", err)
	}

	resp, err := b.OpenChat(context.Background(), "m1", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	e := b.entries["m1"]
	e.mu.Lock()
	inflight := e.inflight
	e.mu.Unlock()
	if inflight != 1 {
		t.Fatalf("inflight = %d, want 1 while the response is open", inflight)
	}

	if err := b.Unload("m1"); err != nil {
		t.Fatalf("Unload with a request in flight: %v", err)
	}
	if !p.killed.Load() {
		t.Fatal("Unload did not stop a process whose request was still in flight")
	}
	e.mu.Lock()
	proc := e.proc
	e.mu.Unlock()
	if proc != nil {
		t.Fatal("Unload left the process recorded on the entry")
	}
	if base, ok := b.UpstreamBase("m1"); !ok || base != fmt.Sprintf("http://127.0.0.1:%d", m.Port) {
		t.Fatalf("UpstreamBase after unload = %q, %v, want the configured address", base, ok)
	}

	_ = resp.Body.Close()
	e.mu.Lock()
	inflight = e.inflight
	e.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("inflight = %d after closing the response, want 0", inflight)
	}
	if err := b.Unload("m1"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("second Unload = %v, want ErrUnknownModel", err)
	}
}

func TestLlamaCPPCloseKillsAllAndStopsTimers(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	m1 := testModel(t, "m1")
	m1.Port = port
	m2 := testModel(t, "m2")
	m2.Port = port
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m1, m2})

	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	for _, id := range []string{"m1", "m2"} {
		resp, err := b.OpenChat(context.Background(), id, []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		e := b.entries[id]
		e.mu.Lock()
		timer, proc := e.timer, e.proc
		e.mu.Unlock()
		if timer == nil || proc == nil {
			t.Fatalf("%s after chat: timer=%v proc=%v, want an idle timer and a live process", id, timer, proc)
		}
	}

	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	mu.Lock()
	if len(procs) != 2 {
		t.Fatalf("spawned %d processes, want 2", len(procs))
	}
	for i, p := range procs {
		if !p.killed.Load() {
			t.Errorf("process %d was not killed by Close", i)
		}
	}
	mu.Unlock()
	for _, id := range []string{"m1", "m2"} {
		e := b.entries[id]
		e.mu.Lock()
		timer, proc := e.timer, e.proc
		e.mu.Unlock()
		if timer != nil || proc != nil {
			t.Errorf("%s after Close: timer=%v proc=%v, want both cleared", id, timer, proc)
		}
	}
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestLlamaCPPStartProcessStallOnRepeatedProgress(t *testing.T) {
	began := time.Now()
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if time.Since(began) > 3*time.Second {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintf(w, `{"progress":0.5,"message":"still loading, eta %ds"}`, n)
	}))
	defer ts.Close()

	m := testModel(t, "stuck")
	m.Port = portOf(t, ts.URL)
	m.StartTimeout = "250ms"
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{m})
	p := newFakeProc()
	b.spawn = func(string, []string, []string) (Process, error) { return p, nil }

	_, err := b.OpenChat(context.Background(), "stuck", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "made no loading progress") {
		t.Fatalf("err = %v, want a no-loading-progress timeout when only the message changed", err)
	}
	if !p.killed.Load() {
		t.Fatal("the stalled process was not killed")
	}
}

func TestLlamaCPPStartProcessNeverAnswered(t *testing.T) {
	cases := []struct {
		name      string
		checkPath string
		wantPath  string
	}{
		{"default health", "", "/health"},
		{"custom check path", "/ready", "/ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, "warming up")
			}))
			defer ts.Close()

			m := testModel(t, "quiet")
			m.Port = portOf(t, ts.URL)
			m.CheckPath = tc.checkPath
			m.StartTimeout = "150ms"
			b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{m})
			p := newFakeProc()
			b.spawn = func(string, []string, []string) (Process, error) { return p, nil }

			_, err := b.OpenChat(context.Background(), "quiet", []byte(`{}`))
			if err == nil || !strings.Contains(err.Error(), "did not answer") {
				t.Fatalf("err = %v, want a did-not-answer timeout", err)
			}
			if !strings.Contains(err.Error(), tc.wantPath) {
				t.Errorf("err = %v, want it naming check path %s", err, tc.wantPath)
			}
			if strings.Contains(err.Error(), "no loading progress") {
				t.Errorf("err = %v, want absent-server timeout not a stall", err)
			}
			if !p.killed.Load() {
				t.Error("the silent process was not killed")
			}
			mu.Lock()
			defer mu.Unlock()
			if len(paths) == 0 {
				t.Fatal("the health route was never probed")
			}
			for _, p := range paths {
				if p != tc.wantPath {
					t.Errorf("probed %q, want %q", p, tc.wantPath)
				}
			}
		})
	}
}

func TestLlamaCPPStartProcessExitDuringLoadReportsTail(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"message":"loading"}`)
	}))
	defer ts.Close()

	m := testModel(t, "dies")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{m})
	proc := newFakeProc()
	b.spawn = func(string, []string, []string) (Process, error) {
		go func() {
			time.Sleep(30 * time.Millisecond)
			_ = proc.Kill()
		}()
		return proc, nil
	}

	_, err := b.OpenChat(context.Background(), "dies", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "exited while loading") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want the exit error carrying the process tail", err)
	}
}

func TestProbeProgressAndCleanMessage(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name    string
		body    string
		wantP   *float64
		wantMsg string
	}{
		{"negative clamped", `{"progress":-3}`, f(0), ""},
		{"above one clamped", `{"progress":2.5}`, f(1), ""},
		{"fraction kept", `{"progress":0.25,"message":"  a\tb\nc  "}`, f(0.25), "a b c"},
		{"message only", `{"message":"loading"}`, nil, "loading"},
		{"blank message", `{"message":"   "}`, nil, ""},
		{"empty object", `{}`, nil, ""},
		{"not json", `not json`, nil, ""},
		{"nan token", `{"progress":NaN}`, nil, ""},
		{"overflow", `{"progress":1e999}`, nil, ""},
		{"string progress", `{"progress":"0.5"}`, nil, ""},
	}
	for _, tc := range cases {
		p, msg := probeProgress([]byte(tc.body))
		if (p == nil) != (tc.wantP == nil) || (p != nil && *p != *tc.wantP) {
			t.Errorf("%s: progress = %v, want %v", tc.name, p, tc.wantP)
		}
		if msg != tc.wantMsg {
			t.Errorf("%s: message = %q, want %q", tc.name, msg, tc.wantMsg)
		}
	}

	if got := cleanProbeMessage("  one\t\t two\nthree  "); got != "one two three" {
		t.Errorf("cleanProbeMessage = %q, want whitespace collapsed and trimmed", got)
	}
	long := strings.Repeat("ก", probeMessageRunes+50)
	got := cleanProbeMessage(long)
	if len([]rune(got)) != probeMessageRunes {
		t.Errorf("cleanProbeMessage rune length = %d, want %d", len([]rune(got)), probeMessageRunes)
	}
	if got != string([]rune(long)[:probeMessageRunes]) {
		t.Error("cleanProbeMessage changed the runes it kept")
	}
}

func TestLlamaCPPArgsOrderAcrossKinds(t *testing.T) {
	check := func(t *testing.T, got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("args = %q, want %q", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("args = %q, want %q", got, want)
			}
		}
	}

	m := testModel(t, "m1")
	m.Port = 18080
	m.Ctx = 8192
	m.NGL = 30
	m.Args = []string{"-fa", "--mlock"}
	prefix := []string{"-m", m.Path, "--host", "127.0.0.1", "--port", "18080", "-c", "8192", "-ngl", "30"}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{m})
	check(t, b.entries["m1"].args(), append(append([]string(nil), prefix...), "-fa", "--mlock"))

	for kind, flag := range map[string]string{config.KindEmbedding: "--embeddings", config.KindRerank: "--reranking"} {
		mk := m
		mk.Kind = kind
		bk := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{mk})
		want := append(append(append([]string(nil), prefix...), flag), "-fa", "--mlock")
		check(t, bk.entries["m1"].args(), want)
	}

	plain := testModel(t, "plain")
	plain.Port = 18080
	bp := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{plain})
	check(t, bp.entries["plain"].args(), []string{"-m", plain.Path, "--host", "127.0.0.1", "--port", "18080"})
}

type closeCounter struct {
	closes int
	err    error
}

func (c *closeCounter) Read([]byte) (int, error) { return 0, io.EOF }

func (c *closeCounter) Close() error {
	c.closes++
	return c.err
}

func TestReleaseBodyCloseIsIdempotent(t *testing.T) {
	baseErr := errors.New("close failed")
	c := &closeCounter{err: baseErr}
	releases := 0
	rb := &releaseBody{ReadCloser: c, release: func() { releases++ }}
	for i := 0; i < 2; i++ {
		if err := rb.Close(); !errors.Is(err, baseErr) {
			t.Fatalf("Close #%d err = %v, want the underlying close error", i, err)
		}
	}
	if releases != 1 || c.closes != 2 {
		t.Fatalf("releases = %d closes = %d, want the release run once and the body closed twice", releases, c.closes)
	}

	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m})
	t.Cleanup(func() { _ = b.Close() })
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }
	resp, err := b.OpenChat(context.Background(), "m1", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	_ = resp.Body.Close()
	e := b.entries["m1"]
	e.mu.Lock()
	inflight := e.inflight
	e.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("inflight = %d after closing the response body twice, want 0", inflight)
	}
}
