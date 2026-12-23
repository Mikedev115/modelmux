package backend

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

func statusOf(t *testing.T, b Backend) (bool, *ModelStatus) {
	t.Helper()
	list, err := b.Models(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("models = %v, %v", list, err)
	}
	return list[0].Loaded, list[0].Status
}

func TestModelStatusFollowsALoad(t *testing.T) {
	var percent atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		p := percent.Load()
		if p == 100 {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		if p == 0 {
			_, _ = io.WriteString(w, `{"error":{"message":"Loading model","type":"unavailable_error","code":503}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"progress":%g}`, float64(p)/100)
	}))
	t.Cleanup(srv.Close)
	m := testModel(t, "m1")
	m.Port = portOf(t, srv.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 10*time.Second, 0, []config.LlamaModel{m})
	b.spawn = (&spawner{}).spawn
	if loaded, st := statusOf(t, b); loaded || st != nil {
		t.Fatalf("idle: loaded %v, status %+v", loaded, st)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = ask(t, b, "m1").Body.Close() }()

	waitFor(t, func() bool { _, st := statusOf(t, b); return st != nil && st.Phase == phaseLoading }, 5*time.Second)
	if _, st := statusOf(t, b); st.Progress != nil {
		t.Errorf("progress = %v, want none from a server that gave none", *st.Progress)
	}
	percent.Store(40)
	waitFor(t, func() bool { _, st := statusOf(t, b); return st != nil && st.Progress != nil && *st.Progress == 0.4 }, 5*time.Second)
	percent.Store(100)
	<-done
	if loaded, st := statusOf(t, b); !loaded || st != nil {
		t.Errorf("after the load: loaded %v, status %+v", loaded, st)
	}
	if b.entry("m1").lastLoad <= 0 {
		t.Error("the load time was not kept")
	}
}

func TestModelStatusSaysWhyAStartFailed(t *testing.T) {
	checkPorts(t)
	m := servedModel(t, "m1") // the fake server holds the port
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 0, []config.LlamaModel{m})
	b.spawn = (&spawner{}).spawn
	_, _ = b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
	if _, st := statusOf(t, b); st == nil || st.Phase != phaseFailed || st.Code != "port_busy" || st.Detail == "" {
		t.Fatalf("status = %+v, want failed port_busy", st)
	}
	portFree = func(int) error { return nil }
	_ = ask(t, b, "m1").Body.Close()
	if _, st := statusOf(t, b); st != nil {
		t.Fatalf("status = %+v after a start that worked", st)
	}
	p := b.entry("m1").proc.(*fakeProc)
	p.once.Do(func() { close(p.exited) })
	waitFor(t, func() bool { _, st := statusOf(t, b); return st != nil && st.Code == "crashed" }, 5*time.Second)
}

func TestUnreachableNamesTheReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer srv.Close()
	for want, base := range map[string]string{
		"refused":      fmt.Sprintf("http://127.0.0.1:%d", freePort(t)),
		"unauthorized": srv.URL,
	} {
		_, err := NewOpenAIEndpoint("x", base, "").Models(t.Context())
		if err == nil || Unreachable(err) != want {
			t.Errorf("%s: %v read as %q", want, err, Unreachable(err))
		}
	}
	if got := Unreachable(fmt.Errorf("x: %w within 3s", errNoAnswer)); got != "timeout" {
		t.Errorf("no answer read as %q", got)
	}
	if got := Unreachable(context.DeadlineExceeded); got != "timeout" {
		t.Errorf("deadline read as %q", got)
	}
}
