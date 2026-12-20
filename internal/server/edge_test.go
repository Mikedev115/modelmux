package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

func edgeFake(name, id string, open func(context.Context, string, []byte) (*http.Response, error)) *fakeBackend {
	if open == nil {
		open = func(context.Context, string, []byte) (*http.Response, error) {
			return auditResp(http.StatusOK, auditOKChoices), nil
		}
	}
	return &fakeBackend{
		name:   name,
		ids:    map[string]bool{id: true},
		models: []backend.ModelInfo{{ID: id, Backend: name}},
		open:   open,
	}
}

func captureSlogDefault(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// A concurrency refusal on the first candidate is final: falling back to the
// next model would answer from a model the route did not choose for this
// request.
func TestConcurrencyLimitOnFirstCandidateDoesNotFallBack(t *testing.T) {
	for _, trigger := range []string{"start_failed", "http_error"} {
		t.Run(trigger, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()

			var cappedCalls, healthyCalls atomic.Int32
			capped := edgeFake("capped", "a", func(context.Context, string, []byte) (*http.Response, error) {
				if cappedCalls.Add(1) == 1 {
					close(started)
				}
				<-release
				return auditResp(http.StatusOK, auditOKChoices), nil
			})
			healthy := edgeFake("healthy", "b", func(context.Context, string, []byte) (*http.Response, error) {
				healthyCalls.Add(1)
				return auditResp(http.StatusOK, auditOKChoices), nil
			})
			s := New([]backend.Backend{capped, healthy}, "", "test")
			s.SetConfig("", &config.Config{Ollama: []config.OllamaSpec{{Name: "capped", ConcurrencyLimit: 1}}})
			s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}, On: []string{trigger}}})

			first := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				first <- do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
			}()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("first request never reached the capped backend")
			}

			rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("second request: %d %s, want 429", rec.Code, rec.Body)
			}
			if got := rec.Header().Get("Retry-After"); got != "1" {
				t.Fatalf("Retry-After = %q, want 1", got)
			}
			if e := errorCode(t, rec); e.Code != "concurrency_limit" || e.Type != "rate_limit_error" {
				t.Fatalf("refusal = %+v, want concurrency_limit", e)
			}
			if got := healthyCalls.Load(); got != 0 {
				t.Fatalf("second candidate was called %d times, want 0", got)
			}
			if got := cappedCalls.Load(); got != 1 {
				t.Fatalf("capped backend was called %d times, want 1", got)
			}

			unblock()
			if got := <-first; got.Code != http.StatusOK {
				t.Fatalf("first request: %d %s", got.Code, got.Body)
			}
		})
	}
}

func TestPausedMixedChainAndLocalRefusals(t *testing.T) {
	t.Run("mixed chain serves remote", func(t *testing.T) {
		var localCalls, remoteCalls atomic.Int32
		local := edgeFake("gpu", "m1", func(context.Context, string, []byte) (*http.Response, error) {
			localCalls.Add(1)
			return auditResp(http.StatusOK, auditOKChoices), nil
		})
		remote := edgeFake("desk", "n1", func(context.Context, string, []byte) (*http.Response, error) {
			remoteCalls.Add(1)
			return auditResp(http.StatusOK, auditOKChoices), nil
		})
		s := New([]backend.Backend{local, backend.Remote(remote)}, "", "test")
		s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"m1", "n1"}, On: []string{"start_failed"}}})
		s.paused.Store(true)

		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("paused mixed chain: %d %s, want remote 200", rec.Code, rec.Body)
		}
		if got := rec.Header().Get("X-Modelmux-Backend"); got != "desk" {
			t.Fatalf("X-Modelmux-Backend = %q, want desk", got)
		}
		if localCalls.Load() != 0 || remoteCalls.Load() != 1 {
			t.Fatalf("calls local=%d remote=%d, want 0 and 1", localCalls.Load(), remoteCalls.Load())
		}
	})

	t.Run("local only chain is refused", func(t *testing.T) {
		s, _ := newTestServer("")
		s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"m1"}, On: []string{"start_failed"}}})
		s.paused.Store(true)

		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("paused local chain: %d %s, want 503", rec.Code, rec.Body)
		}
		if e := errorCode(t, rec); e.Code != "paused" {
			t.Fatalf("refusal = %+v, want paused", e)
		}
	})

	t.Run("selector resolving local is refused", func(t *testing.T) {
		s, _, _ := selectorHub(t, `{"fast":{"strategy":"pin","targets":["qwen3-4b"]}}`)
		s.paused.Store(true)

		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("paused selector: %d %s, want 503", rec.Code, rec.Body)
		}
		if e := errorCode(t, rec); e.Code != "paused" {
			t.Fatalf("refusal = %+v, want paused", e)
		}
	})
}

func TestAliasAndRawIDInRouteChain(t *testing.T) {
	for _, tc := range []struct{ name, chain string }{
		{"alias", "q"},
		{"raw id", "m1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, openedIDs, openedBodies := prefixedHub(t)
			s.SetRoutes([]config.Route{{Model: "route1", Chain: []string{tc.chain}, On: []string{"start_failed"}}})

			rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"route1","messages":[]}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("chat through route chain: %d %s", rec.Code, rec.Body)
			}
			if len(*openedIDs) != 1 || (*openedIDs)[0] != "m1" {
				t.Fatalf("inner OpenChat ids = %v, want m1", *openedIDs)
			}
			if !strings.Contains((*openedBodies)[0], `"model":"m1"`) {
				t.Fatalf("inner body = %s, want model m1", (*openedBodies)[0])
			}
		})
	}
}

// A streaming cold first candidate commits 200 and its loading comment before
// the backend is called; when it fails and the route falls back, the second
// answer follows the comment and the audit status is the final 200.
func TestStreamingColdFirstCandidateFailsFallsBack(t *testing.T) {
	cold := &loadingBackend{
		name:  "cold-gpu",
		ready: false,
		wait:  15 * time.Millisecond,
		open: func(context.Context) (*http.Response, error) {
			return nil, errors.New("cold start failed")
		},
	}
	var warmCalls atomic.Int32
	warm := edgeFake("warm", "warm", func(context.Context, string, []byte) (*http.Response, error) {
		warmCalls.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("data: {\"from\":\"warm\"}\n\ndata: [DONE]\n\n")),
		}, nil
	})
	s := New([]backend.Backend{cold, warm}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"cold", "warm"}, On: []string{"start_failed"}}})
	buf := captureSlogDefault(t)

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	h := rec.Result().Header
	if got := h.Get("X-Modelmux-Backend"); got != "cold-gpu" {
		t.Fatalf("X-Modelmux-Backend = %q, want the waited-for backend cold-gpu", got)
	}
	if got := h.Get("X-Modelmux-Loading"); got != "1" {
		t.Fatalf("X-Modelmux-Loading = %q, want 1", got)
	}
	body := rec.Body.String()
	if !strings.HasPrefix(body, ": loading cold\n\n") {
		t.Fatalf("stream does not open with the loading comment: %q", body)
	}
	answer := strings.Index(body, `data: {"from":"warm"}`)
	if answer < 0 {
		t.Fatalf("second backend's answer missing: %q", body)
	}
	if strings.LastIndex(body, ": loading") > answer {
		t.Fatalf("a loading comment landed after the answer began: %q", body)
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream does not end with [DONE]: %q", body)
	}
	if warmCalls.Load() != 1 {
		t.Fatalf("warm backend calls = %d, want 1", warmCalls.Load())
	}

	samples, _ := s.metrics.samples()
	if len(samples) != 1 || samples[0].model != "q" || samples[0].status != http.StatusOK || samples[0].n != 1 {
		t.Fatalf("metrics samples = %+v, want one q/200", samples)
	}
	var requestLines []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "msg=request") {
			requestLines = append(requestLines, line)
		}
	}
	if len(requestLines) != 1 || !strings.Contains(requestLines[0], "status=200") {
		t.Fatalf("request log lines = %q, want one line with status=200", requestLines)
	}
}

func TestResponsesEdgeCases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"backend error", errors.New("boom"), http.StatusBadGateway, "backend_error"},
		{"unsupported", backend.ErrUnsupported, http.StatusNotImplemented, "not_supported"},
	} {
		t.Run("first candidate only/"+tc.name, func(t *testing.T) {
			var secondCalls atomic.Int32
			first := &auditPost{
				fakeBackend: edgeFake("first", "a", nil),
				fn: func(context.Context, string, []byte) (*http.Response, error) {
					return nil, tc.err
				},
			}
			second := &auditPost{
				fakeBackend: edgeFake("second", "b", nil),
				fn: func(context.Context, string, []byte) (*http.Response, error) {
					secondCalls.Add(1)
					return auditResp(http.StatusOK, `{"id":"second"}`), nil
				},
			}
			s := New([]backend.Backend{first, second}, "", "test")
			s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}, On: []string{"start_failed", "http_error"}}})

			rec := do(t, s, http.MethodPost, "/v1/responses", "", `{"model":"q","input":"hi"}`)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			if e := errorCode(t, rec); e.Code != tc.code {
				t.Fatalf("error = %+v, want code %s", e, tc.code)
			}
			if got := secondCalls.Load(); got != 0 {
				t.Fatalf("second candidate was called %d times, want 0", got)
			}
		})
	}

	t.Run("no PathPoster is 501", func(t *testing.T) {
		s := New([]backend.Backend{edgeFake("plain", "m1", nil)}, "", "test")
		rec := do(t, s, http.MethodPost, "/v1/responses", "", `{"model":"m1","input":"hi"}`)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501: %s", rec.Code, rec.Body)
		}
		if e := errorCode(t, rec); e.Code != "not_supported" {
			t.Fatalf("error = %+v, want not_supported", e)
		}
	})

	t.Run("wrapper ErrUnsupported is 501", func(t *testing.T) {
		b := backend.Prefix(edgeFake("plain", "m1", nil), "p:")
		s := New([]backend.Backend{b}, "", "test")
		rec := do(t, s, http.MethodPost, "/v1/responses", "", `{"model":"p:m1","input":"hi"}`)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501: %s", rec.Code, rec.Body)
		}
		if e := errorCode(t, rec); e.Code != "not_supported" {
			t.Fatalf("error = %+v, want not_supported", e)
		}
	})

	t.Run("SSE streamed when stream false", func(t *testing.T) {
		poster := &auditPost{
			fakeBackend: edgeFake("fake", "m1", nil),
			fn: func(context.Context, string, []byte) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader("data: {\"ok\":true}\n\n")),
				}, nil
			},
		}
		s := New([]backend.Backend{poster}, "", "test")
		rec := do(t, s, http.MethodPost, "/v1/responses", "", `{"model":"m1","input":"hi","stream":false}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
			t.Fatalf("Content-Type = %q, want text/event-stream", ct)
		}
		if !strings.Contains(rec.Body.String(), "data: {\"ok\":true}") {
			t.Fatalf("body = %q, want the streamed event", rec.Body)
		}
	})

	t.Run("paused is 503", func(t *testing.T) {
		s, _ := newTestServer("")
		s.paused.Store(true)
		rec := do(t, s, http.MethodPost, "/v1/responses", "", `{"model":"m1","input":"hi"}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body)
		}
		if e := errorCode(t, rec); e.Code != "paused" {
			t.Fatalf("error = %+v, want paused", e)
		}
	})
}

func TestUnloadWithSlashInModelID(t *testing.T) {
	uf := &unloadFake{
		fakeBackend: &fakeBackend{
			name:   "desk",
			ids:    map[string]bool{"desk/qwen": true},
			models: []backend.ModelInfo{{ID: "desk/qwen", Backend: "desk", Loaded: true}},
		},
		loaded: map[string]bool{"desk/qwen": true},
	}
	s := New([]backend.Backend{uf}, "", "test")
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/desk%2Fqwen/unload", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("unload: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Unloaded string `json:"unloaded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unload body %q: %v", rec.Body, err)
	}
	if out.Unloaded != "desk/qwen" {
		t.Fatalf("unloaded = %q, want desk/qwen", out.Unloaded)
	}
	if uf.isLoaded("desk/qwen") {
		t.Fatal("the model is still loaded")
	}
}

func TestBodyLimitsPerRoute(t *testing.T) {
	old := maxRequestBody
	maxRequestBody = 64
	t.Cleanup(func() { maxRequestBody = old })

	s, _ := newTestServer("")
	big := `{"model":"m1","messages":[],"input":"hi","pad":"` + strings.Repeat("x", 512) + `"}`
	for _, path := range []string{"/v1/chat/completions", "/v1/embeddings", "/v1/rerank", "/v1/responses"} {
		t.Run(path, func(t *testing.T) {
			rec := do(t, s, http.MethodPost, path, "", big)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body)
			}
			if e := errorCode(t, rec); e.Code != "body_too_large" || e.Type != "invalid_request_error" {
				t.Fatalf("error = %+v, want body_too_large", e)
			}
		})
	}
	for _, path := range []string{"/api/chat", "/api/generate"} {
		t.Run(path+" ollama", func(t *testing.T) {
			rec := do(t, s, http.MethodPost, path, "", big)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413: %s", rec.Code, rec.Body)
			}
			var out struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Error == "" {
				t.Fatalf("body = %q, want Ollama error shape: %v", rec.Body, err)
			}
			if strings.Contains(rec.Body.String(), `"src"`) {
				t.Fatalf("Ollama body has the hub error shape: %s", rec.Body)
			}
		})
	}
}

// Current behaviour pending owner decision: a non-streaming answer larger than
// maxResponseBody is silently truncated to that many bytes, while the client
// still gets a 200. This characterizes the existing forward() behaviour and
// does not change the truncation semantics.
func TestForwardOversizedResponseTruncationCharacterization(t *testing.T) {
	old := maxResponseBody
	maxResponseBody = 8
	t.Cleanup(func() { maxResponseBody = old })

	s, fb := newTestServer("")
	fb.open = func(context.Context, string, []byte) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader("0123456789abcdef")),
		}, nil
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if got := rec.Body.String(); got != "01234567" {
		t.Fatalf("body = %q, want at most maxResponseBody bytes with the extra dropped silently", got)
	}
}
