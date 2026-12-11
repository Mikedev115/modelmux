package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
)

// loadingBackend is a backend with a model that has to be loaded before it can
// answer: OpenChat takes the wait a cold llama-server takes.
type loadingBackend struct {
	name  string
	ready bool
	wait  time.Duration
	open  func(ctx context.Context) (*http.Response, error)
}

func (b *loadingBackend) Name() string { return b.name }

func (b *loadingBackend) Models(context.Context) ([]backend.ModelInfo, error) {
	return []backend.ModelInfo{{ID: "cold", Backend: b.name, Loaded: b.ready}}, nil
}

func (b *loadingBackend) Has(_ context.Context, id string) (bool, error) { return id == "cold", nil }

func (b *loadingBackend) OpenChat(ctx context.Context, _ string, _ []byte) (*http.Response, error) {
	time.Sleep(b.wait)
	return b.open(ctx)
}

func (b *loadingBackend) Close() error { return nil }

func (b *loadingBackend) Ready(string) bool { return b.ready }

const (
	streamChat   = `{"model":"cold","stream":true}`
	plainChat    = `{"model":"cold","stream":false}`
	upstreamSSE  = "data: {\"ok\":true}\n\ndata: [DONE]\n\n"
	loadingCold  = ": loading cold\n\n"
	firstUpData  = `data: {"ok":true}`
	chatEndpoint = "/v1/chat/completions"
)

// upstreamOK is the answer a model gives once it is loaded.
func upstreamOK() (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstreamSSE)),
	}, nil
}

// A streaming client waiting on a cold model gets a comment naming the model
// before the answer, and its parser drops it: no chunk of the answer is faked.
func TestLoadingSignalCommentsBeforeStream(t *testing.T) {
	b := &loadingBackend{name: "cold-gpu", wait: 150 * time.Millisecond, open: func(context.Context) (*http.Response, error) {
		return upstreamOK()
	}}
	s := New([]backend.Backend{b}, "", "test")

	rec := do(t, s, http.MethodPost, chatEndpoint, "", streamChat)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %q", rec.Code, rec.Body.String())
	}
	h := rec.Result().Header
	if got := h.Get("X-Modelmux-Loading"); got != "1" {
		t.Fatalf("X-Modelmux-Loading = %q, want 1", got)
	}
	if got := h.Get("X-Modelmux-Backend"); got != "cold-gpu" {
		t.Fatalf("X-Modelmux-Backend = %q, want the backend the wait was for", got)
	}
	if got := h.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := h.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}

	body := rec.Body.String()
	if !strings.HasPrefix(body, loadingCold) {
		t.Fatalf("stream does not open with the loading comment: %q", body)
	}
	answer := strings.Index(body, firstUpData)
	if answer < 0 {
		t.Fatalf("the backend's data line is missing: %q", body)
	}
	if comment := strings.Index(body, loadingCold); comment > answer {
		t.Fatalf("the loading comment came after the answer: %q", body)
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream does not end with [DONE]: %q", body)
	}
}

// The 200 is already committed when the load fails, so the failure is an event
// in the stream: no plain HTTP error body after it, and no panic.
func TestLoadingSignalFramesOpenError(t *testing.T) {
	b := &loadingBackend{name: "cold-gpu", wait: 150 * time.Millisecond, open: func(context.Context) (*http.Response, error) {
		return nil, errors.New("llama-server for \"cold\" exited while loading: boom")
	}}
	s := New([]backend.Backend{b}, "", "test")

	rec := do(t, s, http.MethodPost, chatEndpoint, "", streamChat)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the committed 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `data: {"error":{"message":`) {
		t.Fatalf("no error frame: %q", body)
	}
	if !strings.Contains(body, `"code":"backend_error"`) {
		t.Fatalf("error frame does not carry the code: %q", body)
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream does not end with [DONE]: %q", body)
	}
	// Every line after the 200 is SSE framing: a comment, a data line or blank.
	for _, line := range strings.Split(body, "\n") {
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "data: ") {
			continue
		}
		t.Fatalf("line %q is not SSE framing", line)
	}
	if got := rec.Result().Header.Get("X-Modelmux-Loading"); got != "1" {
		t.Fatalf("X-Modelmux-Loading = %q, want 1", got)
	}
}

// A backend that answered with a refusal is reported the same way, with its
// status in the message: the client still learns what failed, and the stream
// still ends where a parser waits for it.
func TestLoadingSignalFramesUpstreamError(t *testing.T) {
	b := &loadingBackend{name: "cold-gpu", wait: 20 * time.Millisecond, open: func(context.Context) (*http.Response, error) {
		// An adapter builds its own response and sets no status text.
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}, Body: http.NoBody}, nil
	}}
	s := New([]backend.Backend{b}, "", "test")

	rec := do(t, s, http.MethodPost, chatEndpoint, "", streamChat)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the committed 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"message":"the backend answered 503"`) {
		t.Fatalf("the frame does not carry the upstream status: %q", body)
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream does not end with [DONE]: %q", body)
	}
}

// A model that is already loaded, and a request that is not streaming, keep the
// old path: no header and no comment.
func TestNoLoadingSignalWhenReadyOrPlain(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		ready bool
	}{
		{"ready stream", streamChat, true},
		{"cold plain", plainChat, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := &loadingBackend{name: "cold-gpu", ready: c.ready, open: func(context.Context) (*http.Response, error) {
				return upstreamOK()
			}}
			s := New([]backend.Backend{b}, "", "test")
			rec := do(t, s, http.MethodPost, chatEndpoint, "", c.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %q", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), ": loading") {
				t.Fatalf("a comment where none belongs: %q", rec.Body.String())
			}
			if got := rec.Result().Header.Get("X-Modelmux-Loading"); got != "" {
				t.Fatalf("X-Modelmux-Loading = %q, want none", got)
			}
			if got := rec.Result().Header.Get("X-Modelmux-Backend"); got != "cold-gpu" {
				t.Fatalf("X-Modelmux-Backend = %q, want the backend that answered", got)
			}
		})
	}
}

// The ticker is joined before the answer: nothing is written once [DONE] is out.
func TestLoadingCommentsStopWithTheAnswer(t *testing.T) {
	old := loadingCommentEvery
	loadingCommentEvery = 5 * time.Millisecond
	t.Cleanup(func() { loadingCommentEvery = old })

	b := &loadingBackend{name: "cold-gpu", wait: 60 * time.Millisecond, open: func(context.Context) (*http.Response, error) {
		return upstreamOK()
	}}
	s := New([]backend.Backend{b}, "", "test")

	rec := do(t, s, http.MethodPost, chatEndpoint, "", streamChat)
	body := rec.Body.String()
	if n := strings.Count(body, loadingCold); n < 2 {
		t.Fatalf("%d comments, want the first one and at least one repeat: %q", n, body)
	}
	answer := strings.Index(body, firstUpData)
	if answer < 0 {
		t.Fatalf("the backend's data line is missing: %q", body)
	}
	if last := strings.LastIndex(body, ": loading"); last > answer {
		t.Fatalf("a comment landed after the answer began: %q", body)
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream does not end with [DONE]: %q", body)
	}

	// A goroutine still holding the writer would append its next tick here.
	length := rec.Body.Len()
	time.Sleep(60 * time.Millisecond)
	if got := rec.Body.Len(); got != length {
		t.Fatalf("the stream grew from %d to %d bytes after the handler returned", length, got)
	}
}
