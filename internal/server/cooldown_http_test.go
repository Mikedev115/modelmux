package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

const cooldownOKBody = `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`

func cooldownReply(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func cooldownBackend(name, id string, open func(context.Context, string, []byte) (*http.Response, error)) *fakeBackend {
	return &fakeBackend{
		name:   name,
		ids:    map[string]bool{id: true},
		models: []backend.ModelInfo{{ID: id, Backend: name}},
		open:   open,
	}
}

func TestCooldownFallsBackAndSkipsCoolingCandidate(t *testing.T) {
	var callsA, callsB int
	a := cooldownBackend("a", "a", func(context.Context, string, []byte) (*http.Response, error) {
		callsA++
		return cooldownReply(http.StatusTooManyRequests, `{"error":"rate limit exceeded"}`), nil
	})
	b := cooldownBackend("b", "b", func(context.Context, string, []byte) (*http.Response, error) {
		callsB++
		return cooldownReply(http.StatusOK, cooldownOKBody), nil
	})
	s := New([]backend.Backend{a, b}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}, On: []string{"http_error"}}})

	for i := 0; i < 2; i++ {
		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: code = %d, body = %s", i, rec.Code, rec.Body)
		}
	}
	if callsA != 1 || callsB != 2 {
		t.Fatalf("calls a=%d b=%d, want a=1 b=2", callsA, callsB)
	}
}

func TestCooldownIgnoresRequestScopedFailure(t *testing.T) {
	var callsA, callsB int
	a := cooldownBackend("a", "a", func(context.Context, string, []byte) (*http.Response, error) {
		callsA++
		return cooldownReply(http.StatusBadRequest, `{"error":"bad request"}`), nil
	})
	b := cooldownBackend("b", "b", func(context.Context, string, []byte) (*http.Response, error) {
		callsB++
		return cooldownReply(http.StatusOK, cooldownOKBody), nil
	})
	s := New([]backend.Backend{a, b}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}, On: []string{"http_error"}}})

	for i := 0; i < 2; i++ {
		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: code = %d, body = %s", i, rec.Code, rec.Body)
		}
	}
	if callsA != 2 || callsB != 2 {
		t.Fatalf("calls a=%d b=%d, want a=2 b=2", callsA, callsB)
	}
}

func TestCooldownSingleBackendReturns503(t *testing.T) {
	var callsC int
	c := cooldownBackend("c", "m1", func(context.Context, string, []byte) (*http.Response, error) {
		callsC++
		return cooldownReply(http.StatusTooManyRequests, `{"error":"rate limit exceeded"}`), nil
	})
	s := New([]backend.Backend{c}, "", "test")

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("first request: code = %d, body = %s", rec.Code, rec.Body)
	}
	if callsC != 1 {
		t.Fatalf("first request: calls = %d, want 1", callsC)
	}

	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("second request: code = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "backend_cooling") {
		t.Fatalf("second request: body = %s, want backend_cooling", rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("second request: Retry-After header is missing")
	}
	if callsC != 1 {
		t.Fatalf("calls = %d, want 1", callsC)
	}
}

func TestCooldownPreservesLargeErrorBody(t *testing.T) {
	upstream := `{"error":{"message":"` + strings.Repeat("x", 10000) + `","type":"invalid_request_error"}}`
	d := cooldownBackend("d", "m2", func(context.Context, string, []byte) (*http.Response, error) {
		return cooldownReply(http.StatusBadRequest, upstream), nil
	})
	s := New([]backend.Backend{d}, "", "test")

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m2","messages":[]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if rec.Body.String() != upstream {
		t.Fatalf("body differs from upstream: got %d bytes, want %d", rec.Body.Len(), len(upstream))
	}
}
