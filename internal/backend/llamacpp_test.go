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

func TestLlamaCPPStartsOnFirstUseThenStopsWhenIdle(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", 50*time.Millisecond, 2*time.Second, 0, []config.LlamaModel{m})

	var calls atomic.Int32
	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(bin string, args []string) (Process, error) {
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
	b.spawn = func(string, []string) (Process, error) { return p, nil }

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
	b.spawn = func(string, []string) (Process, error) { return nil, fmt.Errorf("boom") }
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
	b.spawn = func(string, []string) (Process, error) {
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
	b.spawn = func(string, []string) (Process, error) {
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
	b.spawn = func(string, []string) (Process, error) { return newFakeProc(), nil }

	held, err := b.OpenChat(context.Background(), "a", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// The only model holding memory is being used, so the other one is
	// refused instead of killing a request in flight.
	if _, err := b.OpenChat(context.Background(), "c", []byte(`{}`)); !errors.Is(err, ErrNoBudget) {
		t.Fatalf("err = %v, want ErrNoBudget", err)
	}
	_ = held.Body.Close()
	if _, err := b.OpenChat(context.Background(), "c", []byte(`{}`)); err != nil {
		t.Fatalf("after release: %v", err)
	}
}
