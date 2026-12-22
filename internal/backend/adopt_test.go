package backend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// spawner hands out fake processes and remembers them in order.
type spawner struct {
	mu    sync.Mutex
	procs []*fakeProc
	bins  []string
}

func (s *spawner) spawn(bin string, _, _ []string) (Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := newFakeProc()
	s.procs = append(s.procs, p)
	s.bins = append(s.bins, bin)
	return p, nil
}

func (s *spawner) all() []*fakeProc {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*fakeProc(nil), s.procs...)
}

func servedModel(t *testing.T, id string) config.LlamaModel {
	t.Helper()
	m := testModel(t, id)
	srv := fakeServer(t)
	t.Cleanup(srv.Close)
	m.Port = portOf(t, srv.URL)
	return m
}

func ask(t *testing.T, b Backend, id string) *http.Response {
	t.Helper()
	resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
	if err != nil {
		t.Fatalf("chat %s: %v", id, err)
	}
	return resp
}

func TestCrashedModelIsStartedAgain(t *testing.T) {
	sp := &spawner{}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{servedModel(t, "m1")})
	b.spawn = sp.spawn
	_ = ask(t, b, "m1").Body.Close()

	// The process dies without anyone here stopping it.
	first := sp.all()[0]
	first.once.Do(func() { close(first.exited) })
	waitFor(t, func() bool { return !b.Ready("m1") }, 5*time.Second)
	list, _ := b.Models(context.Background())
	if list[0].Loaded {
		t.Error("a crashed model is still reported as loaded")
	}

	_ = ask(t, b, "m1").Body.Close()
	if n := len(sp.all()); n != 2 {
		t.Fatalf("%d processes started, want a second one after the crash", n)
	}
	if !b.Ready("m1") {
		t.Error("the restarted model does not read as loaded")
	}
}

func TestStoppedModelIsNotReportedAsCrashed(t *testing.T) {
	sp := &spawner{}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{servedModel(t, "m1")})
	b.spawn = sp.spawn
	_ = ask(t, b, "m1").Body.Close()
	if err := b.Unload("m1"); err != nil {
		t.Fatal(err)
	}
	_ = ask(t, b, "m1").Body.Close()
	// The first process's watcher must not forget the second process.
	time.Sleep(50 * time.Millisecond)
	if !b.Ready("m1") {
		t.Fatal("the watcher of the stopped process dropped its successor")
	}
}

func TestAdoptKeepsUnchangedModelsAndReplacesTheRest(t *testing.T) {
	keep, change, drop := servedModel(t, "keep"), servedModel(t, "change"), servedModel(t, "drop")
	sp := &spawner{}
	old := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{keep, change, drop})
	old.spawn = sp.spawn
	streaming := ask(t, old, "keep")
	_ = ask(t, old, "change").Body.Close()
	_ = ask(t, old, "drop").Body.Close()

	// Labels are not part of the command line; the context size is.
	keep.Metadata = map[string]string{"task": "chat"}
	keep.Capabilities = []string{CapChat, CapVision}
	keep.Args = []string{}
	change.Ctx = 8192
	next := Prefix(NewLlamaCPP("gpu", "llama-server", 2*time.Hour, time.Second, 9000, []config.LlamaModel{keep, change, servedModel(t, "added")}), "g:")

	b, retire, ok := Adopt(next, Prefix(old, "old:"))
	if !ok {
		t.Fatal("Adopt refused two versions of one llama.cpp entry")
	}
	retire()
	procs := sp.all()
	for i, want := range []bool{false, true, true} {
		if got := procs[i].killed.Load(); got != want {
			t.Errorf("process %d killed = %v, want %v", i, got, want)
		}
	}
	if _, err := io.ReadAll(streaming.Body); err != nil {
		t.Errorf("the answer in progress was cut: %v", err)
	}
	_ = streaming.Body.Close()

	for _, id := range []string{"g:keep", "g:change", "g:added"} {
		_ = ask(t, b, id).Body.Close()
	}
	if n := len(sp.all()); n != 5 {
		t.Errorf("%d processes in all, want 5: keep must not have been started again", n)
	}
	if ok, _ := b.Has(context.Background(), "g:drop"); ok {
		t.Error("the dropped model is still served")
	}
	list, _ := b.Models(context.Background())
	if list[0].ID != "g:keep" || !strings.Contains(strings.Join(list[0].Capabilities, ","), CapVision) {
		t.Errorf("the kept model did not take its new settings: %+v", list[0])
	}
	if _, total := b.(Budgeter).Budget(); total != 9000 {
		t.Errorf("budget = %d, want the new 9000", total)
	}
}

func TestAdoptRestartsModelsWhenTheBinaryChanges(t *testing.T) {
	m := servedModel(t, "m1")
	sp := &spawner{}
	old := NewLlamaCPP("gpu", "one", time.Hour, 5*time.Second, 0, []config.LlamaModel{m})
	old.spawn = sp.spawn
	_ = ask(t, old, "m1").Body.Close()
	b, retire, _ := Adopt(NewLlamaCPP("gpu", "two", time.Hour, 5*time.Second, 0, []config.LlamaModel{m}), old)
	retire()
	_ = ask(t, b, "m1").Body.Close()
	if !sp.all()[0].killed.Load() || len(sp.bins) != 2 || sp.bins[1] != "two" {
		t.Fatalf("bins started = %v, want the old process stopped and \"two\" started", sp.bins)
	}
}

// The replacement may listen on the port the old process still holds, so it
// waits for that process instead of being answered by it.
func TestReplacementWaitsForTheProcessItReplaces(t *testing.T) {
	m := servedModel(t, "m1")
	sp := &spawner{}
	old := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{m})
	old.spawn = sp.spawn
	_ = ask(t, old, "m1").Body.Close()
	m.Ctx = 4096
	b, retire, _ := Adopt(NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{m}), old)

	done := make(chan error, 1)
	go func() {
		resp, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
		if err == nil {
			_ = resp.Body.Close()
		}
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if n := len(sp.all()); n != 1 {
		t.Fatalf("%d processes started before the old one was stopped, want 1", n)
	}
	retire()
	if err := <-done; err != nil {
		t.Fatalf("the waiting request failed: %v", err)
	}
	if n := len(sp.all()); n != 2 {
		t.Fatalf("%d processes started, want 2", n)
	}
}

// A model that is still loading when the hub closes used to be left running
// with nothing to stop it.
func TestCloseStopsAModelThatIsStillLoading(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	m := testModel(t, "m1")
	m.Port = portOf(t, srv.URL)
	sp := &spawner{}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Minute, 0, []config.LlamaModel{m})
	b.spawn = sp.spawn
	done := make(chan error, 1)
	go func() {
		_, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
		done <- err
	}()
	waitFor(t, func() bool { return len(sp.all()) == 1 }, 5*time.Second)
	_ = b.Close()
	if !sp.all()[0].killed.Load() {
		t.Fatal("Close returned with the loading process still running")
	}
	if err := <-done; err == nil {
		t.Fatal("the request was answered by a closed backend")
	}
	if _, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`)); err == nil || len(sp.all()) != 1 {
		t.Fatalf("a closed backend started a model again (err %v)", err)
	}
}

// slowProc takes its whole grace period, as llama-server does on Windows.
type slowProc struct {
	*fakeProc
	release chan struct{}
}

func (p *slowProc) Stop(time.Duration) error { <-p.release; return p.Kill() }

func TestListingDoesNotWaitForAStoppingModel(t *testing.T) {
	p := &slowProc{newFakeProc(), make(chan struct{})}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{servedModel(t, "m1")})
	b.spawn = func(string, []string, []string) (Process, error) { return p, nil }
	_ = ask(t, b, "m1").Body.Close()
	stopped := make(chan struct{})
	go func() { b.entry("m1").stopIfIdle(); close(stopped) }()
	waitFor(t, func() bool { return !b.Ready("m1") }, 5*time.Second)

	listed := make(chan struct{})
	go func() { _, _ = b.Models(context.Background()); b.Budget(); close(listed) }()
	select {
	case <-listed:
	case <-time.After(2 * time.Second):
		t.Error("the model list waits for a process that is shutting down")
	}
	close(p.release)
	<-stopped
}
