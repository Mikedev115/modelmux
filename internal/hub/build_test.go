package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

func writeGGUF(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "model.gguf")
	if err := os.WriteFile(p, []byte("GGUF"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestBuildDropsMissingModelWithWarning(t *testing.T) {
	present := writeGGUF(t)
	missing := filepath.Join(t.TempDir(), "missing.gguf")
	cfg := &config.Config{LlamaCPP: []config.LlamaCPPSpec{{
		Name:   "gpu",
		Binary: "llama-server",
		Models: []config.LlamaModel{
			{ID: "present", Path: present, Port: 18080},
			{ID: "missing", Path: missing, Port: 18081},
		},
	}}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)

	list, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name() != "gpu" {
		t.Fatalf("backends = %+v, want the one gpu backend", list)
	}
	models, err := list[0].Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "present" {
		t.Fatalf("models = %+v, want the missing model dropped", models)
	}
	logText := logs.String()
	if !strings.Contains(logText, "model file missing") || !strings.Contains(logText, "model=missing") {
		t.Fatalf("log = %q, want a warning naming the skipped model", logText)
	}
}

func TestBuildErrorsWhenAllModelsMissing(t *testing.T) {
	cfg := &config.Config{LlamaCPP: []config.LlamaCPPSpec{{
		Name:   "gpu",
		Binary: "llama-server",
		Models: []config.LlamaModel{{
			ID:   "gone",
			Path: filepath.Join(t.TempDir(), "gone.gguf"),
			Port: 18080,
		}},
	}}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	_ = captureLog(t)

	list, err := Build(cfg)
	if err == nil || !strings.Contains(err.Error(), "no backend is usable") {
		t.Fatalf("Build = %+v, %v, want an error saying no backend is usable", list, err)
	}
	if list != nil {
		t.Fatalf("backends = %+v, want none", list)
	}
}

func TestBuildProviderKeyEnvEmpty(t *testing.T) {
	t.Run("anthropic", func(t *testing.T) {
		t.Setenv("MODELMUX_TEST_EMPTY_KEY", "")
		cfg := &config.Config{Anthropic: []config.AnthropicSpec{{
			Name:   "claude",
			KeyEnv: "MODELMUX_TEST_EMPTY_KEY",
			Models: []string{"claude-sonnet-4-5"},
		}}}
		if err := cfg.Normalize(); err != nil {
			t.Fatal(err)
		}
		if _, err := Build(cfg); err == nil || !strings.Contains(err.Error(), "is empty") {
			t.Fatalf("Build err = %v, want the anthropic key_env refusal", err)
		}
		// A spec built in code with no key_env at all is refused the same way.
		raw := &config.Config{Anthropic: []config.AnthropicSpec{{
			Name:   "claude",
			Models: []string{"claude-sonnet-4-5"},
		}}}
		if _, err := Build(raw); err == nil || !strings.Contains(err.Error(), "is empty") {
			t.Fatalf("Build err = %v, want the anthropic key_env refusal", err)
		}
	})

	t.Run("google", func(t *testing.T) {
		t.Setenv("MODELMUX_TEST_EMPTY_KEY", "")
		cfg := &config.Config{Google: []config.GoogleSpec{{
			Name:   "gemini",
			KeyEnv: "MODELMUX_TEST_EMPTY_KEY",
			Models: []string{"gemini-2.5-pro"},
		}}}
		if err := cfg.Normalize(); err != nil {
			t.Fatal(err)
		}
		if _, err := Build(cfg); err == nil || !strings.Contains(err.Error(), "is empty") {
			t.Fatalf("Build err = %v, want the google key_env refusal", err)
		}
		raw := &config.Config{Google: []config.GoogleSpec{{
			Name:   "gemini",
			Models: []string{"gemini-2.5-pro"},
		}}}
		if _, err := Build(raw); err == nil || !strings.Contains(err.Error(), "is empty") {
			t.Fatalf("Build err = %v, want the google key_env refusal", err)
		}
	})
}

func TestBuildNodeEmptyKeyEnvBuilds(t *testing.T) {
	t.Run("key_env unset", func(t *testing.T) {
		cfg := &config.Config{Nodes: []config.NodeSpec{{
			Name:    "desk",
			BaseURL: "http://127.0.0.1:11435",
		}}}
		if err := cfg.Normalize(); err != nil {
			t.Fatal(err)
		}
		logs := captureLog(t)
		list, err := Build(cfg)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(list) != 1 || list[0].Name() != "desk" || !backend.IsRemote(list[0]) {
			t.Fatalf("backends = %+v, want one remote desk node", list)
		}
		if strings.Contains(logs.String(), "node token is empty") {
			t.Errorf("log = %q, want no warning when no key_env is declared", logs.String())
		}
	})

	t.Run("key_env set but empty", func(t *testing.T) {
		t.Setenv("MODELMUX_TEST_NODE_TOKEN", "")
		cfg := &config.Config{Nodes: []config.NodeSpec{{
			Name:    "desk",
			BaseURL: "http://127.0.0.1:11435",
			KeyEnv:  "MODELMUX_TEST_NODE_TOKEN",
		}}}
		if err := cfg.Normalize(); err != nil {
			t.Fatal(err)
		}
		logs := captureLog(t)
		list, err := Build(cfg)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(list) != 1 || list[0].Name() != "desk" {
			t.Fatalf("backends = %+v, want the node built anyway", list)
		}
		if !strings.Contains(logs.String(), "node token is empty") {
			t.Errorf("log = %q, want a warning that the token is empty", logs.String())
		}
	})
}

func TestBuildModelFiltersMatchRawIDAcrossEntries(t *testing.T) {
	present := writeGGUF(t)

	var seenBody []byte
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			seenBody, _ = io.ReadAll(r.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[]}`)
	}))
	defer ollama.Close()

	cfg := &config.Config{
		Ollama: []config.OllamaSpec{{Name: "local", BaseURL: ollama.URL}},
		LlamaCPP: []config.LlamaCPPSpec{
			{
				Name:   "gpu",
				Binary: "llama-server",
				Models: []config.LlamaModel{{ID: "other", Path: present, Port: 18080}},
			},
			{
				Name:   "gpu2",
				Binary: "llama-server",
				Models: []config.LlamaModel{{
					ID:   "shared",
					Path: present,
					Port: 18081,
					Filters: &config.Filters{
						StripParams: []string{"top_k"},
						SetParams: map[string]json.RawMessage{
							"temperature": json.RawMessage(`0.1`),
						},
					},
					UseModelName: "upstream-shared",
				}},
			},
		},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	filters := modelFilters(cfg)
	if strip, set, name, ok := filters("shared"); !ok || len(strip) != 1 || strip[0] != "top_k" || string(set["temperature"]) != "0.1" || name != "upstream-shared" {
		t.Fatalf("filters(shared) = %v %v %q %v, want the entry's rewrite", strip, set, name, ok)
	}
	if strip, set, name, ok := filters("desk:shared"); ok || strip != nil || set != nil || name != "" {
		t.Fatalf("filters(desk:shared) = %v %v %q %v, want no match for a prefixed id", strip, set, name, ok)
	}
	if strip, set, name, ok := filters("other"); !ok || strip != nil || set != nil || name != "" {
		t.Fatalf("filters(other) = %v %v %q %v, want ok with no declared rewrite", strip, set, name, ok)
	}
	if _, _, _, ok := filters("unknown"); ok {
		t.Fatal("filters(unknown) matched an id no entry names")
	}

	// The filter on the llama.cpp entry reaches an Ollama server that serves
	// the same raw id.
	list, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var local backend.Backend
	for _, b := range list {
		if b.Name() == "local" {
			local = b
		}
	}
	if local == nil {
		t.Fatal("the ollama backend was not built")
	}
	resp, err := local.OpenChat(context.Background(), "shared", []byte(`{"model":"shared","top_k":40}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	var sent map[string]any
	if err := json.Unmarshal(seenBody, &sent); err != nil {
		t.Fatalf("forwarded body %s: %v", seenBody, err)
	}
	if _, exists := sent["top_k"]; exists {
		t.Errorf("top_k survived the filter: %v", sent)
	}
	if sent["temperature"] != float64(0.1) || sent["model"] != "upstream-shared" {
		t.Errorf("forwarded body = %s, want the set value and use_model_name", seenBody)
	}
}

func TestBuildAppliesPrefixAndRemotePerConfig(t *testing.T) {
	present := writeGGUF(t)
	t.Setenv("MODELMUX_TEST_ANTHROPIC_KEY", "anth-key")
	t.Setenv("MODELMUX_TEST_GOOGLE_KEY", "goog-key")

	cfg := &config.Config{
		Ollama: []config.OllamaSpec{{
			Name:    "local",
			BaseURL: "http://127.0.0.1:11434",
			Prefix:  "loc:",
			Remote:  true,
		}},
		LlamaCPP: []config.LlamaCPPSpec{{
			Name:   "gpu",
			Binary: "llama-server",
			Prefix: "gpu:",
			Models: []config.LlamaModel{{ID: "m1", Path: present, Port: 18080}},
		}},
		Nodes: []config.NodeSpec{{
			Name:    "desk",
			BaseURL: "http://127.0.0.1:11435",
			Prefix:  "desk:",
		}},
		Anthropic: []config.AnthropicSpec{{
			Name:   "claude",
			KeyEnv: "MODELMUX_TEST_ANTHROPIC_KEY",
			Prefix: "claude:",
			Models: []string{"claude-sonnet-4-5"},
		}},
		Google: []config.GoogleSpec{{
			Name:   "gemini",
			KeyEnv: "MODELMUX_TEST_GOOGLE_KEY",
			Prefix: "gemini:",
			Models: []string{"gemini-2.5-pro"},
		}},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	list, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("backends = %d, want 5", len(list))
	}
	byName := map[string]backend.Backend{}
	for _, b := range list {
		byName[b.Name()] = b
	}
	wantRemote := map[string]bool{
		"local":  true,
		"gpu":    false,
		"desk":   true,
		"claude": true,
		"gemini": true,
	}
	for name, want := range wantRemote {
		b := byName[name]
		if b == nil {
			t.Fatalf("backend %q missing", name)
		}
		if got := backend.IsRemote(b); got != want {
			t.Errorf("%s IsRemote = %v, want %v", name, got, want)
		}
	}

	// Prefix wraps ids on the backends whose model lists answer from config.
	gpuModels, err := byName["gpu"].Models(context.Background())
	if err != nil || len(gpuModels) != 1 || gpuModels[0].ID != "gpu:m1" {
		t.Errorf("gpu models = %+v, %v, want gpu:m1", gpuModels, err)
	}
	if ok, _ := byName["gpu"].Has(context.Background(), "gpu:m1"); !ok {
		t.Error("gpu Has(gpu:m1) = false")
	}
	if ok, _ := byName["gpu"].Has(context.Background(), "m1"); ok {
		t.Error("gpu Has(m1) = true, want the bare id not served")
	}
	claudeModels, err := byName["claude"].Models(context.Background())
	if err != nil || len(claudeModels) != 1 || claudeModels[0].ID != "claude:claude-sonnet-4-5" {
		t.Errorf("claude models = %+v, %v, want the prefixed id", claudeModels, err)
	}
	geminiModels, err := byName["gemini"].Models(context.Background())
	if err != nil || len(geminiModels) != 1 || geminiModels[0].ID != "gemini:gemini-2.5-pro" {
		t.Errorf("gemini models = %+v, %v, want the prefixed id", geminiModels, err)
	}

	// The wrappers strip the prefix before reaching a backend that answers
	// UpstreamBase for any id.
	if up, ok := byName["local"].(backend.Upstreamer); !ok {
		t.Fatal("local does not expose Upstreamer")
	} else if _, ok := up.UpstreamBase("loc:any"); !ok {
		t.Error("local UpstreamBase(loc:any) = false, want the prefixed id stripped")
	} else if _, ok := up.UpstreamBase("any"); ok {
		t.Error("local UpstreamBase(any) = true, want the bare id refused")
	}
	if up, ok := byName["desk"].(backend.Upstreamer); !ok {
		t.Fatal("desk does not expose Upstreamer")
	} else if _, ok := up.UpstreamBase("desk:any"); !ok {
		t.Error("desk UpstreamBase(desk:any) = false, want the prefixed id stripped")
	} else if _, ok := up.UpstreamBase("any"); ok {
		t.Error("desk UpstreamBase(any) = true, want the bare id refused")
	}
}

func TestBuildOne(t *testing.T) {
	present := writeGGUF(t)
	t.Setenv("MODELMUX_TEST_ANTHROPIC_KEY", "k")
	t.Setenv("MODELMUX_TEST_GOOGLE_KEY", "k")

	cases := []struct {
		kind   string
		spec   string
		name   string
		remote bool
		prefix string
		models []string
	}{
		{"ollama", `{"name":"local","base_url":"http://127.0.0.1:11434"}`, "local", false, "", nil},
		{"node", `{"name":"desk","base_url":"http://127.0.0.1:11435","prefix":"desk:"}`, "desk", true, "desk:", nil},
		{"llamacpp", `{"name":"gpu","binary":"llama-server","prefix":"gpu:","models":[{"id":"m1","path":` + mustJSON(present) + `,"port":18080}]}`, "gpu", false, "gpu:", []string{"gpu:m1"}},
		{"anthropic", `{"name":"claude","key_env":"MODELMUX_TEST_ANTHROPIC_KEY","prefix":"claude:","models":["claude-sonnet-4-5"]}`, "claude", true, "claude:", []string{"claude:claude-sonnet-4-5"}},
		{"google", `{"name":"gemini","key_env":"MODELMUX_TEST_GOOGLE_KEY","prefix":"gemini:","models":["gemini-2.5-pro"]}`, "gemini", true, "gemini:", []string{"gemini:gemini-2.5-pro"}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			b, err := BuildOne(tc.kind, json.RawMessage(tc.spec))
			if err != nil {
				t.Fatalf("BuildOne(%s): %v", tc.kind, err)
			}
			if b.Name() != tc.name {
				t.Errorf("name = %q, want %q", b.Name(), tc.name)
			}
			if got := backend.IsRemote(b); got != tc.remote {
				t.Errorf("remote = %v, want %v", got, tc.remote)
			}
			if len(tc.models) > 0 {
				models, err := b.Models(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if len(models) != len(tc.models) || models[0].ID != tc.models[0] {
					t.Errorf("models = %+v, want %v", models, tc.models)
				}
			}
			if tc.prefix != "" {
				if ok, _ := b.Has(context.Background(), tc.prefix+"unknown-model-xyz"); ok {
					t.Error("an unconfigured prefixed id was claimed")
				}
			}
		})
	}

	if _, err := BuildOne("bogus", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "is not a backend kind") {
		t.Errorf("unknown kind err = %v, want it refused as not a backend kind", err)
	}
	if _, err := BuildOne("ollama", json.RawMessage(`{`)); err == nil || !strings.Contains(err.Error(), "ollama") {
		t.Errorf("malformed spec err = %v, want the ollama decode failure", err)
	}
	if _, err := BuildOne("node", json.RawMessage(`[]`)); err == nil || !strings.Contains(err.Error(), "node") {
		t.Errorf("malformed spec err = %v, want the node decode failure", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.gguf")
	_ = captureLog(t)
	spec := `{"name":"gpu","binary":"llama-server","models":[{"id":"m1","path":` + mustJSON(missing) + `,"port":18080}]}`
	if _, err := BuildOne("llamacpp", json.RawMessage(spec)); err == nil || !strings.Contains(err.Error(), "no backend is usable") {
		t.Errorf("missing model file err = %v, want no backend is usable", err)
	}
}

func TestKindsOrder(t *testing.T) {
	want := []string{"ollama", "llamacpp", "node", "anthropic", "google", "openai"}
	if len(Kinds) != len(want) {
		t.Fatalf("Kinds = %v, want %v", Kinds, want)
	}
	for i := range want {
		if Kinds[i] != want[i] {
			t.Errorf("Kinds[%d] = %q, want %q", i, Kinds[i], want[i])
		}
	}
}

func TestBuildOpenAI(t *testing.T) {
	var mu sync.Mutex
	var paths, auths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","context_length":4096}]}`)
	}))
	defer ts.Close()

	t.Setenv("MODELMUX_TEST_OPENAI_KEY", "secret-key")
	logs := captureLog(t)
	cfg := &config.Config{OpenAI: []config.OpenAISpec{
		{Name: "magnitude", BaseURL: ts.URL + "/inference/v1", KeyEnv: "MODELMUX_TEST_OPENAI_KEY"},
		{Name: "vllm", BaseURL: ts.URL + "/v1", Prefix: "v:", Remote: true},
	}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	list, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("backends = %d, want 2", len(list))
	}
	byName := map[string]backend.Backend{}
	for _, b := range list {
		byName[b.Name()] = b
	}
	mag := byName["magnitude"]
	vllm := byName["vllm"]
	if mag == nil || vllm == nil {
		t.Fatalf("backends = %+v, want magnitude and vllm", list)
	}
	if backend.IsRemote(mag) {
		t.Error("magnitude IsRemote = true, want false without remote")
	}
	if !backend.IsRemote(vllm) {
		t.Error("vllm IsRemote = false, want true with remote")
	}

	models, err := mag.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "m1" || models[0].Backend != "magnitude" || models[0].ContextLength != 4096 {
		t.Errorf("magnitude models = %+v, want m1 with context 4096", models)
	}
	vmodels, err := vllm.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(vmodels) != 1 || vmodels[0].ID != "v:m1" {
		t.Errorf("vllm models = %+v, want v:m1", vmodels)
	}
	if ok, err := vllm.Has(context.Background(), "v:m1"); err != nil || !ok {
		t.Errorf("vllm Has(v:m1) = %v, %v, want true", ok, err)
	}
	if ok, _ := vllm.Has(context.Background(), "m1"); ok {
		t.Error("vllm Has(m1) = true, want the bare id not served")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || paths[0] != "/inference/v1/models" || paths[1] != "/v1/models" {
		t.Errorf("request paths = %v, want one /models call against each base", paths)
	}
	if auths[0] != "Bearer secret-key" {
		t.Errorf("magnitude Authorization = %q, want Bearer secret-key", auths[0])
	}
	if auths[1] != "" {
		t.Errorf("vllm Authorization = %q, want none without key_env", auths[1])
	}
	if strings.Contains(logs.String(), "openai key is empty") {
		t.Errorf("log = %q, want no empty-key warning when the key is set", logs.String())
	}
}

func TestBuildOpenAIEmptyKeyEnvWarns(t *testing.T) {
	t.Setenv("MODELMUX_TEST_OPENAI_EMPTY", "")
	cfg := &config.Config{OpenAI: []config.OpenAISpec{{
		Name:    "mag",
		BaseURL: "http://127.0.0.1:10100/inference/v1",
		KeyEnv:  "MODELMUX_TEST_OPENAI_EMPTY",
	}}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	list, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(list) != 1 || list[0].Name() != "mag" {
		t.Fatalf("backends = %+v, want the openai backend built anyway", list)
	}
	if !strings.Contains(logs.String(), "openai key is empty") {
		t.Errorf("log = %q, want a warning that the key is empty", logs.String())
	}
}

func TestBuildOneOpenAI(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","context_length":2048}]}`)
	}))
	defer ts.Close()

	spec := `{"name":"magnitude","base_url":` + mustJSON(ts.URL+"/inference/v1") + `,"prefix":"mag:","remote":true}`
	b, err := BuildOne("openai", json.RawMessage(spec))
	if err != nil {
		t.Fatalf("BuildOne(openai): %v", err)
	}
	if b.Name() != "magnitude" {
		t.Errorf("name = %q, want magnitude", b.Name())
	}
	if !backend.IsRemote(b) {
		t.Error("remote = false, want true")
	}
	models, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "mag:m1" || models[0].ContextLength != 2048 {
		t.Errorf("models = %+v, want mag:m1 with context 2048", models)
	}
	if _, ok := b.(backend.PathPoster); !ok {
		t.Error("prefixed remote openai backend does not expose PathPoster")
	}
	if _, err := BuildOne("openai", json.RawMessage(`[]`)); err == nil || !strings.Contains(err.Error(), "openai") {
		t.Errorf("malformed spec err = %v, want the openai decode failure", err)
	}
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// The optional interfaces must survive the prefix and remote wrappers, and the
// server must be asked for its own id: vLLM answers 404 to any other name.
func TestBuildOpenAIServesEmbeddingsAndRerankThroughWrappers(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"org/m1","max_model_len":512}]}`)
			return
		}
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "org/m1" {
			t.Errorf("%s asked for %q, want org/m1", r.URL.Path, req.Model)
		}
		if r.URL.Path == "/v1/rerank" {
			_, _ = io.WriteString(w, `[{"index":0,"score":0.5}]`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer ts.Close()

	b, err := BuildOne("openai", json.RawMessage(`{"name":"sgl","base_url":`+mustJSON(ts.URL+"/v1")+`,"prefix":"sgl:","remote":true,"capabilities":["embedding","rerank"]}`))
	if err != nil {
		t.Fatal(err)
	}
	models, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ContextLength != 512 || strings.Join(models[0].Capabilities, ",") != "embedding,rerank" {
		t.Fatalf("models = %+v", models)
	}
	body := []byte(`{"model":"sgl:org/m1"}`)
	resp, err := b.(backend.Embedder).Embed(context.Background(), "sgl:org/m1", body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	resp, err = b.(backend.Ranker).Rerank(context.Background(), "sgl:org/m1", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got, _ := io.ReadAll(resp.Body); !strings.Contains(string(got), `"relevance_score":0.5`) {
		t.Fatalf("rerank = %s, want the Jina shape", got)
	}
}
