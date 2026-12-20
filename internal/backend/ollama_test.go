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

	"github.com/Mikedev115/modelmux/internal/config"
)

func TestOllamaModelsAndChat(t *testing.T) {
	var sawAuth []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3:4b","size":2500000000,"details":{"quantization_level":"Q4_K_M"}}]}`)
		case "/api/ps":
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3:4b"}]}`)
		case "/api/show":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["model"] != "qwen3:4b" {
				t.Errorf("show asked for %q", req["model"])
			}
			_, _ = io.WriteString(w, `{"model_info":{"qwen3.context_length":40960}}`)
		case "/v1/chat/completions":
			sawAuth = append(sawAuth, r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[]}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	models, err := o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 {
		t.Fatalf("models = %d, want 1", len(models))
	}
	m := models[0]
	if m.ContextLength != 40960 || m.Quant != "Q4_K_M" || !m.Loaded || m.SizeBytes != 2500000000 {
		t.Errorf("model = %+v", m)
	}

	resp, err := o.OpenChat(context.Background(), "qwen3:4b", []byte(`{"model":"qwen3:4b"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "data:") {
		t.Errorf("body = %q", body)
	}
	if len(sawAuth) != 1 || sawAuth[0] != "" {
		t.Errorf("backend saw Authorization %q, want none", sawAuth)
	}
}

func TestOllamaHasUnknownModel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"models":[]}`)
	}))
	defer ts.Close()
	o := NewOllama("local", ts.URL)
	ok, err := o.Has(context.Background(), "nope")
	if err != nil || ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
}

func TestOllamaDownIsAnError(t *testing.T) {
	o := NewOllama("local", "http://127.0.0.1:1")
	if _, err := o.Has(context.Background(), "qwen3:4b"); err == nil {
		t.Fatal("want an error when the server is not there")
	}
}

// A model's filters reach the server as a rewrite of the body: strip removes a
// path, set writes one, and a key ending in "?" leaves a value the caller
// chose alone. A path naming model is refused however it is spelled, because
// which model a request reaches is routing's decision.
func TestCaseInsensitiveFilters(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[]}`)
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	o.SetFilters(func(id string) ([]string, map[string]json.RawMessage, string, bool) {
		if id != "m1" {
			return nil, nil, "", false
		}
		return []string{"top_k", "a.b"}, map[string]json.RawMessage{
			"temperature": json.RawMessage(`0.2`),
			"seed?":       json.RawMessage(`7`),
			"a.c":         json.RawMessage(`true`),
		}, "", true
	})

	send := func(body string) (map[string]any, string) {
		t.Helper()
		resp, err := o.OpenChat(context.Background(), "m1", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		mu.Lock()
		raw := bodies[len(bodies)-1]
		mu.Unlock()
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		var out map[string]any
		if err := dec.Decode(&out); err != nil {
			t.Fatalf("upstream body %q: %v", raw, err)
		}
		return out, raw
	}

	got, _ := send(`{"model":"m1","top_k":40,"a":{"b":1,"c":false}}`)
	if _, ok := got["top_k"]; ok {
		t.Errorf("top_k survived the strip: %v", got)
	}
	if n, ok := got["temperature"].(json.Number); !ok || n.String() != "0.2" {
		t.Errorf("temperature = %v, want 0.2", got["temperature"])
	}
	if n, ok := got["seed"].(json.Number); !ok || n.String() != "7" {
		t.Errorf("seed = %v, want the configured 7", got["seed"])
	}
	a, ok := got["a"].(map[string]any)
	if !ok {
		t.Fatalf("a = %v, want an object", got["a"])
	}
	if _, ok := a["b"]; ok {
		t.Errorf("a.b survived the strip: %v", a)
	}
	if a["c"] != true {
		t.Errorf("a.c = %v, want the configured true", a["c"])
	}
	if got["model"] != "m1" {
		t.Errorf("model = %v, want the id routing sent", got["model"])
	}

	// "seed?" is written only where the client said nothing: a value the
	// caller chose survives.
	got, _ = send(`{"model":"m1","seed":1}`)
	if n, ok := got["seed"].(json.Number); !ok || n.String() != "1" {
		t.Errorf("seed = %v, want the caller's 1", got["seed"])
	}

	// A body that is not a JSON object is forwarded as it arrived.
	resp, err := o.OpenChat(context.Background(), "m1", []byte(`[1,2]`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	mu.Lock()
	raw := bodies[len(bodies)-1]
	mu.Unlock()
	if raw != `[1,2]` {
		t.Errorf("array body = %q, want it untouched", raw)
	}

	// model is refused, in any spelling, by the second door as well as by
	// Normalize.
	if _, err := ApplyRequestFilters([]byte(`{"model":"m1"}`), []string{"MODEL"}, nil); err == nil || !strings.Contains(err.Error(), "model") {
		t.Errorf("strip of MODEL: err = %v, want a refusal naming model", err)
	}
	if _, err := ApplyRequestFilters([]byte(`{"model":"m1"}`), nil, map[string]json.RawMessage{"Model.slug": json.RawMessage(`"x"`)}); err == nil || !strings.Contains(err.Error(), "model") {
		t.Errorf("set of Model.slug: err = %v, want a refusal naming model", err)
	}
	cfg := &config.Config{LlamaCPP: []config.LlamaCPPSpec{{Name: "gpu", Binary: "llama-server", Models: []config.LlamaModel{{
		ID: "m1", Path: "m1.gguf", Port: 18099,
		Filters: &config.Filters{StripParams: []string{"model"}},
	}}}}}
	if err := cfg.Normalize(); err == nil || !strings.Contains(err.Error(), "model") {
		t.Errorf("Normalize accepted a strip of model: err = %v", err)
	}
}

func TestOllamaCapabilitiesAndEmbed(t *testing.T) {
	var sawModel string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[
				{"name":"qwen3:4b","capabilities":["completion","tools","thinking"]},
				{"name":"bge-m3:latest","capabilities":["embedding"]},
				{"name":"old:1b"}]}`)
		case "/api/ps":
			_, _ = io.WriteString(w, `{"models":[]}`)
		case "/api/show":
			_, _ = io.WriteString(w, `{"model_info":{}}`)
		case "/api/embed":
			var req struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			sawModel = req.Model
			_, _ = io.WriteString(w, `{"embeddings":[[0.1,0.2],[0.3,0.4]],"prompt_eval_count":5}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	list, err := o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("models = %d, want 3", len(list))
	}
	for i, want := range []string{CapChat, CapEmbedding, CapChat} {
		if got := list[i].Capabilities; len(got) != 1 || got[0] != want {
			t.Errorf("%s capabilities = %q, want [%s]", list[i].ID, got, want)
		}
	}

	resp, err := o.Embed(context.Background(), "bge-m3:latest", []byte(`{"model":"bge-m3:latest","input":["a","b"]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("embed status = %d", resp.StatusCode)
	}
	if sawModel != "bge-m3:latest" {
		t.Errorf("embed asked for %q", sawModel)
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Object != "list" || len(out.Data) != 2 || out.Data[1].Index != 1 || len(out.Data[1].Embedding) != 2 {
		t.Fatalf("answer = %+v", out)
	}
	if out.Usage.PromptTokens != 5 {
		t.Errorf("prompt tokens = %d, want 5", out.Usage.PromptTokens)
	}
}

func TestOllamaTagsCacheTTL(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"name":"m1"}]}`)
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	for i := 0; i < 3; i++ {
		ok, err := o.Has(context.Background(), "m1")
		if err != nil || !ok {
			t.Fatalf("Has #%d = %v, %v", i, ok, err)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("tags hits = %d, want 1 within the TTL", got)
	}

	o.mu.Lock()
	o.fetched = time.Now().Add(-(ollamaTagsTTL + time.Second))
	o.mu.Unlock()
	if ok, err := o.Has(context.Background(), "m1"); err != nil || !ok {
		t.Fatalf("Has after TTL = %v, %v", ok, err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("tags hits = %d, want 2 once the TTL expired", got)
	}
}

func TestOllamaShowCacheStoresOnlySuccess(t *testing.T) {
	var showHits atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"m1"}]}`)
		case "/api/ps":
			_, _ = io.WriteString(w, `{"models":[]}`)
		case "/api/show":
			showHits.Add(1)
			if fail.Load() {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, `{"model_info":{"llama.context_length":16384}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	list, err := o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ContextLength != 0 {
		t.Fatalf("models with show failing = %+v, want one model without a context length", list)
	}
	if got := showHits.Load(); got != 1 {
		t.Fatalf("show hits = %d, want 1", got)
	}

	fail.Store(false)
	list, err = o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ContextLength != 16384 {
		t.Fatalf("models after show recovered = %+v, want context length 16384", list)
	}
	if got := showHits.Load(); got != 2 {
		t.Fatalf("show hits = %d, want 2: a failed show is not cached", got)
	}

	for i := 0; i < 2; i++ {
		if _, err := o.Models(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := showHits.Load(); got != 2 {
		t.Fatalf("show hits = %d, want 2: a successful show is cached", got)
	}
}

func TestOllamaCapabilitiesTable(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, []string{CapChat}},
		{"empty", []string{}, []string{CapChat}},
		{"completion", []string{"completion"}, []string{CapChat}},
		{"embedding", []string{"embedding"}, []string{CapEmbedding}},
		{"vision", []string{"vision"}, []string{CapChat, CapVision}},
		{"completion with unknown", []string{"completion", "tools", "thinking"}, []string{CapChat}},
		{"embedding then completion", []string{"embedding", "completion"}, []string{CapEmbedding, CapChat}},
		{"duplicates", []string{"vision", "vision", "embedding", "embedding"}, []string{CapChat, CapVision, CapEmbedding}},
		{"unknown only", []string{"tools"}, []string{CapChat}},
	}
	for _, tc := range cases {
		if got := ollamaCapabilities(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%s: ollamaCapabilities(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestOllamaEmbedMissingInputAndNonJSON(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"embeddings":[]}`)
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	readErr := func(body string) (int, string) {
		t.Helper()
		resp, err := o.Embed(context.Background(), "m", []byte(body))
		if err != nil {
			t.Fatalf("Embed(%s) returned a transport error: %v", body, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var out struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("Embed(%s) answer %s: %v", body, raw, err)
		}
		if out.Error.Type != "api_error" {
			t.Errorf("Embed(%s) error type = %q, want api_error", body, out.Error.Type)
		}
		return resp.StatusCode, out.Error.Message
	}

	if status, msg := readErr(`{"model":"m"}`); status != http.StatusBadRequest || !strings.Contains(msg, "input is missing") {
		t.Fatalf("missing input = %d %q, want 400 naming the missing input", status, msg)
	}
	if status, msg := readErr(`not json`); status != http.StatusBadRequest || !strings.Contains(msg, "not JSON") {
		t.Fatalf("non-JSON body = %d %q, want 400 saying not JSON", status, msg)
	}
	if calls.Load() != 0 {
		t.Fatalf("server /api/embed calls = %d, want 0 for refused bodies", calls.Load())
	}
}

func TestOllamaEmbedDimensionsAndVectors(t *testing.T) {
	var mu sync.Mutex
	var payloads []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var seen map[string]any
		_ = json.Unmarshal(raw, &seen)
		mu.Lock()
		payloads = append(payloads, seen)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"embeddings":[[1,2],[3,4],[5,6]],"prompt_eval_count":9}`)
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	cases := []struct {
		body    string
		hasDim  bool
		wantDim any
	}{
		{`{"model":"m","input":["a","b","c"]}`, false, nil},
		{`{"model":"m","input":["a"],"dimensions":0}`, false, nil},
		{`{"model":"m","input":["a"],"dimensions":-5}`, false, nil},
		{`{"model":"m","input":["a"],"dimensions":256}`, true, float64(256)},
	}
	for i, tc := range cases {
		resp, err := o.Embed(context.Background(), "m", []byte(tc.body))
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("case %d status = %d body %s", i, resp.StatusCode, raw)
		}
		var out struct {
			Object string `json:"object"`
			Model  string `json:"model"`
			Data   []struct {
				Object    string    `json:"object"`
				Index     int       `json:"index"`
				Embedding []float64 `json:"embedding"`
			} `json:"data"`
			Usage struct {
				PromptTokens int `json:"prompt_tokens"`
				TotalTokens  int `json:"total_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("case %d answer %s: %v", i, raw, err)
		}
		if out.Object != "list" || out.Model != "m" || len(out.Data) != 3 {
			t.Fatalf("case %d answer = %+v, want a list of three embeddings", i, out)
		}
		wantVecs := [][]float64{{1, 2}, {3, 4}, {5, 6}}
		for j, d := range out.Data {
			if d.Object != "embedding" || d.Index != j || !slices.Equal(d.Embedding, wantVecs[j]) {
				t.Errorf("case %d data[%d] = %+v, want index %d vector %v in order", i, j, d, j, wantVecs[j])
			}
		}
		if out.Usage.PromptTokens != 9 || out.Usage.TotalTokens != 9 {
			t.Errorf("case %d usage = %+v, want prompt and total 9", i, out.Usage)
		}

		mu.Lock()
		seen := payloads[i]
		mu.Unlock()
		if seen["model"] != "m" || seen["input"] == nil {
			t.Errorf("case %d payload = %v", i, seen)
		}
		dim, has := seen["dimensions"]
		if has != tc.hasDim || (has && dim != tc.wantDim) {
			t.Errorf("case %d dimensions = %v (present %v), want present=%v value=%v", i, dim, has, tc.hasDim, tc.wantDim)
		}
	}
}

func TestOllamaEmbedNon200TrimmedError(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantMsg string
	}{
		{"first line trimmed", http.StatusServiceUnavailable, "  model 'm' not found\r\nsecond line  ", "model 'm' not found"},
		{"empty body", http.StatusNotFound, "", "Not Found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer ts.Close()

			o := NewOllama("local", ts.URL)
			resp, err := o.Embed(context.Background(), "m", []byte(`{"input":"hi"}`))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", ct)
			}
			var out struct {
				Error struct {
					Message string `json:"message"`
					Type    string `json:"type"`
				} `json:"error"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("answer %s: %v", raw, err)
			}
			if out.Error.Message != tc.wantMsg || out.Error.Type != "api_error" {
				t.Fatalf("error = %+v, want message %q and type api_error", out.Error, tc.wantMsg)
			}
		})
	}
}

func TestOllamaEmbedFiltersAppliedToBuiltPayload(t *testing.T) {
	var mu sync.Mutex
	var sent []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var seen map[string]any
		_ = json.Unmarshal(raw, &seen)
		mu.Lock()
		sent = append(sent, seen)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"embeddings":[[1]],"prompt_eval_count":1}`)
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	o.SetFilters(func(id string) ([]string, map[string]json.RawMessage, string, bool) {
		if id != "m1" {
			return nil, nil, "", false
		}
		return []string{"dimensions"}, map[string]json.RawMessage{
			"truncate": json.RawMessage(`true`),
			"keep?":    json.RawMessage(`"x"`),
		}, "", true
	})

	resp, err := o.Embed(context.Background(), "m1", []byte(`{"model":"m1","input":"hi","dimensions":8}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	mu.Lock()
	first := sent[0]
	mu.Unlock()
	if first["model"] != "m1" || first["input"] != "hi" || first["truncate"] != true || first["keep"] != "x" {
		t.Fatalf("embed payload = %v, want filters applied to the payload /api/embed takes", first)
	}
	if _, ok := first["dimensions"]; ok {
		t.Errorf("dimensions survived the strip: %v", first)
	}

	// use_model_name renames the model field of the embed payload too.
	o.SetFilters(func(id string) ([]string, map[string]json.RawMessage, string, bool) {
		return nil, nil, "server-m1", id == "m1"
	})
	resp, err = o.Embed(context.Background(), "m1", []byte(`{"model":"m1","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	mu.Lock()
	second := sent[1]
	mu.Unlock()
	if second["model"] != "server-m1" {
		t.Errorf("model = %v, want use_model_name applied to the embed payload", second["model"])
	}

	// A filter naming model is refused before the request is sent.
	o.SetFilters(func(id string) ([]string, map[string]json.RawMessage, string, bool) {
		return []string{"model"}, nil, "", true
	})
	if _, err := o.Embed(context.Background(), "m1", []byte(`{"input":"hi"}`)); err == nil || !strings.Contains(err.Error(), "model") {
		t.Fatalf("err = %v, want the model filter refused", err)
	}
	mu.Lock()
	calls := len(sent)
	mu.Unlock()
	if calls != 2 {
		t.Fatalf("embed calls = %d, want 2: a refused filter must not reach the server", calls)
	}
}

func TestOllamaContextLengthExtraction(t *testing.T) {
	cases := []struct {
		name string
		info map[string]any
		want int
	}{
		{"arch key", map[string]any{"general.architecture": "llama", "llama.context_length": float64(32768), "llama.embedding_length": float64(4096)}, 32768},
		{"string ignored", map[string]any{"llama.context_length": "32768"}, 0},
		{"other key", map[string]any{"llama.embedding_length": float64(4096)}, 0},
		{"empty", map[string]any{}, 0},
		{"nil", nil, 0},
	}
	for _, tc := range cases {
		if got := (ollamaShow{ModelInfo: tc.info}).contextLength(); got != tc.want {
			t.Errorf("%s: contextLength() = %d, want %d", tc.name, got, tc.want)
		}
	}
}
