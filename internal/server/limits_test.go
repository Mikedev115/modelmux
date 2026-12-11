package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

// TestConcurrencyLimitReturns429 holds the first request inside the backend
// and sends the second while it is there: with a cap of 1 the second must be
// refused by the hub, and the backend must never see it.
func TestConcurrencyLimitReturns429(t *testing.T) {
	s, fb := newTestServer("")
	s.SetConfig("", &config.Config{Ollama: []config.OllamaSpec{{Name: "fake", ConcurrencyLimit: 1}}})

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var calls atomic.Int32
	fb.open = func(ctx context.Context, id string, body []byte) (*http.Response, error) {
		calls.Add(1)
		once.Do(func() { close(started) })
		<-release
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	}

	first := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		first <- do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1"}`)
	}()
	<-started

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: %d %s, want 429", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}
	var out struct {
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("refusal is not JSON: %v (%s)", err, rec.Body)
	}
	if out.Error.Code != "concurrency_limit" || out.Error.Type != "rate_limit_error" {
		t.Fatalf("error = %+v, want type rate_limit_error and code concurrency_limit", out.Error)
	}
	if !strings.Contains(out.Error.Message, "m1") {
		t.Fatalf("message %q does not name the model", out.Error.Message)
	}

	close(release)
	if got := <-first; got.Code != http.StatusOK {
		t.Fatalf("first request: %d %s", got.Code, got.Body)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("backend saw %d requests, want exactly 1", got)
	}
}
