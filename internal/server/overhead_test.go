package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

const overheadTestHeader = "X-Modelmux-Overhead-Ms"

// overheadBackend serves every route the overhead header covers, with an
// optional delay standing in for backend load/generation time.
type overheadBackend struct {
	*fakeBackend
	delay time.Duration
}

func (o *overheadBackend) wait() {
	if o.delay > 0 {
		time.Sleep(o.delay)
	}
}

func (o *overheadBackend) Embed(_ context.Context, id string, _ []byte) (*http.Response, error) {
	o.wait()
	return answer(`{"object":"list","model":"` + id + `","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}]}`), nil
}

func (o *overheadBackend) Rerank(_ context.Context, id string, _ []byte) (*http.Response, error) {
	o.wait()
	return answer(`{"model":"` + id + `","object":"rerank","results":[{"index":0,"relevance_score":0.9}]}`), nil
}

func (o *overheadBackend) PostPath(context.Context, string, string, []byte) (*http.Response, error) {
	o.wait()
	return answer(`{"id":"resp_1","object":"response"}`), nil
}

func overheadFixture(t *testing.T, delay time.Duration) (*Server, *overheadBackend) {
	t.Helper()
	fb := &overheadBackend{
		fakeBackend: &fakeBackend{
			name:   "fake",
			ids:    map[string]bool{"m1": true},
			models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Capabilities: []string{backend.CapChat, backend.CapEmbedding, backend.CapRerank}}},
		},
		delay: delay,
	}
	fb.open = func(context.Context, string, []byte) (*http.Response, error) {
		fb.wait()
		return answer(`{"id":"chatcmpl-1","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil
	}
	return New([]backend.Backend{fb}, "", "test"), fb
}

func requireOverhead(t *testing.T, h http.Header) int {
	t.Helper()
	vals := h.Values(overheadTestHeader)
	if len(vals) != 1 {
		t.Fatalf("%s values = %q, want exactly one header", overheadTestHeader, vals)
	}
	n, err := strconv.Atoi(vals[0])
	if err != nil || n < 0 {
		t.Fatalf("%s = %q, want a non-negative integer", overheadTestHeader, vals[0])
	}
	return n
}

type overheadRoute struct {
	name string
	path string
	body string
}

func overheadRoutes() []overheadRoute {
	return []overheadRoute{
		{"chat", "/v1/chat/completions", `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`},
		{"anthropic", "/v1/messages", `{"model":"m1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`},
		{"embeddings", "/v1/embeddings", `{"model":"m1","input":"hi"}`},
		{"rerank", "/v1/rerank", `{"model":"m1","query":"q","documents":["a"]}`},
		{"responses", "/v1/responses", `{"model":"m1","input":"hi"}`},
	}
}

func overheadRagFixture(t *testing.T, delay time.Duration) (*ragFixture, string) {
	t.Helper()
	f := ragNewFixture(t, "")
	store := ragIngestOK(t, f, "", ragIngestPayload("handbook.md", ragHandbookText(), "", "", "docs"))
	if delay > 0 {
		orig := f.backend.open
		f.backend.open = func(ctx context.Context, id string, body []byte) (*http.Response, error) {
			time.Sleep(delay)
			return orig(ctx, id, body)
		}
	}
	return f, store.VectorStoreID
}

func overheadRagBody(storeID string) string {
	return `{"model":"chat1","messages":[{"role":"user","content":"What does the alpha entry say?"}],` +
		`"retrieval_config":{"vector_store_id":"` + storeID + `","top_k":3}}`
}

// Every listed route returns a non-negative integer overhead header and keeps
// its existing response headers.
func TestOverheadHeaderOnListedRoutes(t *testing.T) {
	s, _ := overheadFixture(t, 0)
	for _, rt := range overheadRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			rec := do(t, s, http.MethodPost, rt.path, "", rt.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", rt.path, rec.Code, rec.Body)
			}
			h := rec.Result().Header
			requireOverhead(t, h)
			if got := h.Get("X-Modelmux-Backend"); got != "fake" {
				t.Fatalf("%s X-Modelmux-Backend = %q, want fake", rt.path, got)
			}
		})
	}

	f, storeID := overheadRagFixture(t, 0)
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", overheadRagBody(storeID))
	if rec.Code != http.StatusOK {
		t.Fatalf("rag query: %d %s", rec.Code, rec.Body)
	}
	h := rec.Result().Header
	requireOverhead(t, h)
	if got := h.Get("X-Modelmux-Backend"); got != "gpu" {
		t.Fatalf("rag X-Modelmux-Backend = %q, want gpu", got)
	}
	if got := do(t, s, http.MethodGet, "/v1/models", "", "").Result().Header.Get(overheadTestHeader); got != "" {
		t.Fatalf("unlisted /v1/models carried %s = %q", overheadTestHeader, got)
	}
}

// A backend that sleeps for half a second makes the request take at least that long,
// while the overhead header stays small: backend time is not included.
func TestOverheadExcludesBackendTime(t *testing.T) {
	const sleep = 500 * time.Millisecond
	// Counting the backend's time would show at least sleep. Half of it leaves
	// room for a busy machine, where the hub's own work can take over 100ms.
	const limit = int64(sleep/2) / int64(time.Millisecond)
	s, _ := overheadFixture(t, sleep)
	for _, rt := range overheadRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			start := time.Now()
			rec := do(t, s, http.MethodPost, rt.path, "", rt.body)
			elapsed := time.Since(start)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", rt.path, rec.Code, rec.Body)
			}
			if elapsed < sleep {
				t.Fatalf("%s took %v, want >= %v", rt.path, elapsed, sleep)
			}
			if ms := requireOverhead(t, rec.Result().Header); int64(ms) >= limit {
				t.Fatalf("%s overhead = %dms, want < %dms while backend slept %v", rt.path, ms, limit, sleep)
			}
		})
	}

	f, storeID := overheadRagFixture(t, sleep)
	start := time.Now()
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", overheadRagBody(storeID))
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("rag query: %d %s", rec.Code, rec.Body)
	}
	if elapsed < sleep {
		t.Fatalf("rag query took %v, want >= %v", elapsed, sleep)
	}
	if ms := requireOverhead(t, rec.Result().Header); int64(ms) >= limit {
		t.Fatalf("rag query overhead = %dms, want < %dms while backend slept %v", ms, limit, sleep)
	}
}

// The loading stream commits its headers before the backend wait starts, so
// its overhead header is fixed at stream open and flushes still work through
// the wrapper.
func TestOverheadAtLoadingStreamOpen(t *testing.T) {
	const wait = 200 * time.Millisecond
	b := &loadingBackend{name: "cold-gpu", wait: wait, open: func(context.Context) (*http.Response, error) {
		return upstreamOK()
	}}
	s := New([]backend.Backend{b}, "", "test")
	start := time.Now()
	rec := do(t, s, http.MethodPost, chatEndpoint, "", streamChat)
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if elapsed < wait {
		t.Fatalf("loading stream took %v, want >= %v", elapsed, wait)
	}
	h := rec.Result().Header
	if got := h.Get("X-Modelmux-Loading"); got != "1" {
		t.Fatalf("X-Modelmux-Loading = %q, want 1", got)
	}
	if ms := requireOverhead(t, h); ms >= 50 {
		t.Fatalf("loading stream overhead = %dms, want < 50ms fixed at stream open", ms)
	}
	if !rec.Flushed {
		t.Fatal("loading stream did not flush through the overhead wrapper")
	}
	if !strings.HasPrefix(rec.Body.String(), loadingCold) {
		t.Fatalf("loading stream body = %q, want the loading comment first", rec.Body.String())
	}
}

// Early errors written before any backend handoff still carry the header from
// the wrapper, including the protocol-disabled check before body parsing.
func TestOverheadOnEarlyErrors(t *testing.T) {
	s, _ := overheadFixture(t, 0)
	for _, rt := range overheadRoutes() {
		t.Run(rt.name, func(t *testing.T) {
			rec := do(t, s, http.MethodPost, rt.path, "", `{`)
			if rec.Code < 400 || rec.Code >= 500 {
				t.Fatalf("%s with bad JSON: %d %s", rt.path, rec.Code, rec.Body)
			}
			requireOverhead(t, rec.Result().Header)
		})
	}

	f, _ := overheadRagFixture(t, 0)
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", `{`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("rag bad JSON: %d %s, want 400", rec.Code, rec.Body)
	}
	requireOverhead(t, rec.Result().Header)

	// A refusal from requireRagStore happens before parsing and still carries
	// the header, because the wrapper is installed at route entry.
	noRag := New(nil, "", "test")
	rec = ragDo(t, noRag, http.MethodPost, "/v1/rag/query", "", `{}`)
	if rec.Code < 400 {
		t.Fatalf("rag without store: %d %s, want refusal", rec.Code, rec.Body)
	}
	requireOverhead(t, rec.Result().Header)

	disabled := false
	s2, _ := overheadFixture(t, 0)
	s2.SetConfig("", &config.Config{EnableOpenAI: &disabled})
	rec = do(t, s2, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled chat: %d %s, want 403", rec.Code, rec.Body)
	}
	requireOverhead(t, rec.Result().Header)
}
