package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestInflightCancelStopsOneRequest is the contract of the operator's cancel: a
// dispatched request is listed under an id, that id stops that request and no
// other, the backend sees its own context die, the registry empties, and the id
// is spent.
func TestInflightCancelStopsOneRequest(t *testing.T) {
	// A key is needed: the cancel route is admin, and on a hub with no keys
	// that means a loopback caller, which a test request is not.
	s, fb := newTestServer("sesame")
	entered := make(chan struct{})
	var once sync.Once
	fb.open = func(ctx context.Context, id string, body []byte) (*http.Response, error) {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		return nil, ctx.Err()
	}

	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m1"}`))
		req.Host = hubHost
		req.Header.Set("Authorization", "Bearer sesame")
		s.Handler().ServeHTTP(rec, req)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the fake backend was never called")
	}

	// The id is registered before the backend call, so it is already there; the
	// loop is for the mutex, not for a race the test has to win.
	deadline := time.Now().Add(time.Second)
	var id string
	for id == "" {
		if ids := s.inflight.ids("m1"); len(ids) == 1 {
			id = ids[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no request was registered as in flight; count = %d", s.inflight.count())
		}
		time.Sleep(time.Millisecond)
	}
	if !strings.HasPrefix(id, "m1-") {
		t.Fatalf("id = %q, want it to start with the model it is waiting on", id)
	}

	// The id has to be findable by an operator who did not read this test: the
	// running route is where a hub names what it is doing.
	if run := do(t, s, http.MethodGet, "/hub/v1/running", "sesame", ""); !strings.Contains(run.Body.String(), `"`+id+`"`) {
		t.Fatalf("running does not list %q: %s", id, run.Body)
	}

	answered := do(t, s, http.MethodPost, "/hub/v1/inflight/"+id+"/cancel", "sesame", "")
	if answered.Code != http.StatusOK {
		t.Fatalf("cancel answered %d: %s", answered.Code, answered.Body)
	}
	var body struct {
		Cancelled string `json:"cancelled"`
	}
	if err := json.Unmarshal(answered.Body.Bytes(), &body); err != nil {
		t.Fatalf("cancel answered %s: %v", answered.Body, err)
	}
	if body.Cancelled != id {
		t.Fatalf("cancelled = %q, want %q", body.Cancelled, id)
	}

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("the cancelled request did not return within a second of the cancel")
	}
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("cancelled request answered %d: %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "backend_error") {
		t.Fatalf("cancelled request answered %s, want the backend_error a failed backend gets", rec.Body)
	}
	if n := s.inflight.count(); n != 0 {
		t.Fatalf("inflight count = %d after the cancel, want 0", n)
	}

	second := do(t, s, http.MethodPost, "/hub/v1/inflight/"+id+"/cancel", "sesame", "")
	if second.Code != http.StatusNotFound {
		t.Fatalf("a second cancel answered %d, want 404: %s", second.Code, second.Body)
	}
	if !strings.Contains(second.Body.String(), "inflight_not_found") {
		t.Fatalf("a second cancel answered %s, want code inflight_not_found", second.Body)
	}
}

// TestInflightRegistry pins the registry alone: the id it builds, what done
// releases, and that a spent id cannot cancel whatever came after it.
func TestInflightRegistry(t *testing.T) {
	reg := newInflight()

	id, ctx, done := reg.track(context.Background(), "gpu:m1")
	if id != "gpu:m1-1" {
		t.Fatalf("id = %q, want gpu:m1-1", id)
	}
	if reg.count() != 1 {
		t.Fatalf("count = %d after track, want 1", reg.count())
	}
	select {
	case <-ctx.Done():
		t.Fatal("a fresh context is already cancelled")
	default:
	}

	done()
	done() // a handler defers it and an error path may reach it as well
	if reg.count() != 0 {
		t.Fatalf("count = %d after done, want 0", reg.count())
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("done did not cancel the request's context")
	}
	if reg.cancel(id) {
		t.Fatal("cancel accepted an id whose request had already finished")
	}

	// A second request gets its own id, and cancelling that one leaves the
	// first alone: an id names one request, not one model.
	second, ctx2, done2 := reg.track(context.Background(), "gpu:m1")
	if second == id {
		t.Fatalf("two requests share the id %q", id)
	}
	if !reg.cancel(second) {
		t.Fatalf("cancel refused the live id %q", second)
	}
	select {
	case <-ctx2.Done():
	case <-time.After(time.Second):
		t.Fatal("cancel did not stop the request's context")
	}
	if reg.count() != 0 {
		t.Fatalf("count = %d after cancel, want 0", reg.count())
	}
	done2()
}

// TestInflightIDsAreOnePathSegment keeps a model id whose own id carries a slash
// cancellable: the cancel route addresses one URL segment.
func TestInflightIDsAreOnePathSegment(t *testing.T) {
	reg := newInflight()
	id, _, done := reg.track(context.Background(), "odd/model")
	defer done()
	if strings.Contains(id, "/") {
		t.Fatalf("id = %q, which no cancel route can address", id)
	}
}
