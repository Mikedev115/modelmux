package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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
