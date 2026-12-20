package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNodeFallsBackToModelsWhenStateFails(t *testing.T) {
	cases := []struct {
		name  string
		state func(http.ResponseWriter)
	}{
		{"non-200", func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "state is down")
		}},
		{"malformed json", func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, `{"models":[{"id":"cut off"`)
		}},
		{"not an object", func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, `[]`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stateHits, modelsHits atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/hub/v1/state":
					stateHits.Add(1)
					tc.state(w)
				case "/v1/models":
					modelsHits.Add(1)
					_, _ = io.WriteString(w, `{"data":[{"id":"fallback"}]}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer ts.Close()

			n := NewNode("desk", ts.URL, "")
			list, err := n.Models(context.Background())
			if err != nil {
				t.Fatalf("Models: %v", err)
			}
			if len(list) != 1 || list[0].ID != "fallback" || list[0].Backend != "desk" {
				t.Fatalf("models = %+v, want the /v1/models fallback", list)
			}
			if stateHits.Load() != 1 || modelsHits.Load() != 1 {
				t.Fatalf("state hits = %d, models hits = %d, want 1 each", stateHits.Load(), modelsHits.Load())
			}
			if _, err := n.Models(context.Background()); err != nil {
				t.Fatal(err)
			}
			if stateHits.Load() != 1 || modelsHits.Load() != 1 {
				t.Fatalf("after cached read: state hits = %d, models hits = %d, want 1 each", stateHits.Load(), modelsHits.Load())
			}
		})
	}
}

func TestNodeCacheTTLExpires(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hub/v1/state" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"id":"m1"}]}`)
	}))
	defer ts.Close()

	n := NewNode("desk", ts.URL, "")
	for i := 0; i < 2; i++ {
		list, err := n.Models(context.Background())
		if err != nil || len(list) != 1 || list[0].ID != "m1" {
			t.Fatalf("Models #%d = %+v, %v", i, list, err)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("state hits = %d, want 1 within the TTL", got)
	}

	n.mu.Lock()
	n.fetched = time.Now().Add(-(n.ttl + time.Second))
	n.mu.Unlock()
	if list, err := n.Models(context.Background()); err != nil || len(list) != 1 {
		t.Fatalf("Models after TTL = %+v, %v", list, err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("state hits = %d, want 2 once the TTL expired", got)
	}
}

func TestNodeTrustChecks(t *testing.T) {
	digest := strings.Repeat("d", 200)
	quant := strings.Repeat("q", 40)
	body, err := json.Marshal(map[string]any{"models": []map[string]any{
		{
			"id":             "good",
			"digest":         digest,
			"context_length": 999999999,
			"quant":          quant,
			"size_bytes":     int64(1<<40) + 100,
			"capabilities":   []string{"chat", "bogus", "embedding", "chat", "vision", "bogus"},
		},
		{
			"id":             "neg",
			"context_length": -10,
			"size_bytes":     -10,
			"capabilities":   []string{"bogus"},
		},
		{"id": "vision-only", "capabilities": []string{"vision"}},
		{"id": "<script>alert(1)</script>"},
		{"id": ""},
		{"id": "bad id"},
		{"id": "..dot"},
		{"id": "-lead"},
		{"id": strings.Repeat("a", 129)},
		{"id": "valid_ok", "context_length": 8192},
	}})
	if err != nil {
		t.Fatal(err)
	}
	ts := stateServer(t, string(body))
	n := NewNode("desk", ts.URL, "")
	list, err := n.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 {
		t.Fatalf("models = %+v, want 4 after invalid ids are skipped", list)
	}
	if got := []string{list[0].ID, list[1].ID, list[2].ID, list[3].ID}; !slices.Equal(got, []string{"good", "neg", "vision-only", "valid_ok"}) {
		t.Fatalf("ids = %v", got)
	}

	good := list[0]
	if good.Backend != "desk" || good.Digest != strings.Repeat("d", 128) || good.ContextLength != maxNodeContext ||
		good.Quant != strings.Repeat("q", 24) || good.SizeBytes != maxNodeBytes {
		t.Errorf("good = %+v, want digest 128 bytes, context clamped to %d, quant 24 bytes, size clamped to %d",
			good, maxNodeContext, maxNodeBytes)
	}
	if !slices.Equal(good.Capabilities, []string{CapChat, CapEmbedding, CapVision}) {
		t.Errorf("good capabilities = %q, want known capabilities deduped in order", good.Capabilities)
	}

	neg := list[1]
	if neg.ContextLength != 0 || neg.SizeBytes != 0 {
		t.Errorf("neg = %+v, want negative context and size clamped to 0", neg)
	}
	if !slices.Equal(neg.Capabilities, []string{CapChat}) {
		t.Errorf("neg capabilities = %q, want chat when only unknown capabilities were listed", neg.Capabilities)
	}
	if !slices.Equal(list[2].Capabilities, []string{CapVision}) {
		t.Errorf("vision-only capabilities = %q, want the listed capability kept", list[2].Capabilities)
	}
	if list[3].ContextLength != 8192 || !slices.Equal(list[3].Capabilities, []string{CapChat}) {
		t.Errorf("valid_ok = %+v, want its context and the default chat capability", list[3])
	}
}

func TestNodeSendsBearerOnEveryRoute(t *testing.T) {
	type seenReq struct {
		auth string
		body string
	}
	var mu sync.Mutex
	seen := map[string]seenReq{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen[r.URL.Path] = seenReq{auth: r.Header.Get("Authorization"), body: string(raw)}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/hub/v1/state":
			w.WriteHeader(http.StatusInternalServerError)
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"m1"}]}`)
		default:
			_, _ = io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer ts.Close()

	ctx := context.Background()
	n := NewNode("desk", ts.URL, "secret")
	if _, err := n.Models(ctx); err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{
		"/v1/chat/completions": `{"model":"m1","x":1}`,
		"/v1/responses":        `{"model":"m1","input":"hi"}`,
		"/v1/embeddings":       `{"model":"m1","input":"hi"}`,
		"/v1/rerank":           `{"model":"m1","query":"q","documents":["a"]}`,
	}
	finish := func(resp *http.Response, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	resp, err := n.OpenChat(ctx, "m1", []byte(bodies["/v1/chat/completions"]))
	finish(resp, err)
	resp, err = n.PostPath(ctx, "m1", "/v1/responses", []byte(bodies["/v1/responses"]))
	finish(resp, err)
	resp, err = n.Embed(ctx, "m1", []byte(bodies["/v1/embeddings"]))
	finish(resp, err)
	resp, err = n.Rerank(ctx, "m1", []byte(bodies["/v1/rerank"]))
	finish(resp, err)

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/hub/v1/state", "/v1/models", "/v1/chat/completions", "/v1/responses", "/v1/embeddings", "/v1/rerank"} {
		req, ok := seen[path]
		if !ok {
			t.Errorf("%s was not requested", path)
			continue
		}
		if req.auth != "Bearer secret" {
			t.Errorf("%s Authorization = %q, want Bearer secret", path, req.auth)
		}
		if want, ok := bodies[path]; ok && req.body != want {
			t.Errorf("%s body = %q, want it forwarded unchanged %q", path, req.body, want)
		}
	}

	var authMu sync.Mutex
	var auths []string
	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authMu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		authMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer ts2.Close()
	plain := NewNode("plain", ts2.URL, "")
	resp, err = plain.OpenChat(ctx, "m1", []byte(`{"model":"m1"}`))
	finish(resp, err)
	authMu.Lock()
	defer authMu.Unlock()
	if len(auths) != 1 || auths[0] != "" {
		t.Errorf("Authorization with no token = %q, want none", auths)
	}
}

func TestNodeBodyReadIsCapped(t *testing.T) {
	huge := `{"models":[{"id":"ok"}],"pad":"` + strings.Repeat("x", maxNodeFacts+1024) + `"}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/hub/v1/state":
			_, _ = io.WriteString(w, huge)
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"fallback"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	n := NewNode("desk", ts.URL, "")
	list, err := n.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "fallback" {
		t.Fatalf("models = %+v, want the oversized state body rejected and the models route used", list)
	}
}

func TestNodeUpstreamBase(t *testing.T) {
	n := NewNode("desk", "http://10.0.0.2:11435/", "")
	base, ok := n.UpstreamBase("anything")
	if !ok || base != "http://10.0.0.2:11435" {
		t.Fatalf("UpstreamBase = %q, %v, want the node base without the trailing slash", base, ok)
	}
}
