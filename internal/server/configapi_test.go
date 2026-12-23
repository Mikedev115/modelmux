package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
)

// ollamaStub answers the three calls backend.Ollama makes, so a test adds a
// backend that really lists instead of a name that only looks right.
func ollamaStub(t *testing.T, models ...string) *httptest.Server {
	t.Helper()
	tags := struct {
		Models []map[string]any `json:"models"`
	}{}
	for _, id := range models {
		tags.Models = append(tags.Models, map[string]any{
			"name":    id,
			"size":    1024,
			"details": map[string]any{"quantization_level": "Q4_K_M"},
		})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tags)
	})
	mux.HandleFunc("/api/ps", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"models":[]}`))
	})
	mux.HandleFunc("/api/show", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model_info":{}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func writeConfig(t *testing.T, cfg *config.Config) string {
	t.Helper()
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	return path
}

// hubServer is a server serving the backends a test's configuration builds,
// reading and writing path.
func hubServer(t *testing.T, path string, cfg *config.Config, keys []Key) *Server {
	t.Helper()
	list, err := hub.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := New(list, "", "test")
	s.SetKeys(keys)
	s.SetConfig(path, cfg)
	return s
}

// doFrom is do with the caller's address, which is what a hub with no keys
// checks before it lets a write through.
func doFrom(t *testing.T, s *Server, method, path, token, body, remote string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Host = hubHost
	req.RemoteAddr = remote
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

const (
	remoteAddr   = "192.0.2.1:4000"
	loopbackAddr = "127.0.0.1:4000"
	// hubHost is the Host a client on this machine dials; httptest fills in
	// example.com, which a hub with no keys refuses.
	hubHost = "127.0.0.1:11435"
)

func TestConfigPageNeedsAdminScope(t *testing.T) {
	stub := ollamaStub(t, "m1")
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: stub.URL}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, []Key{
		{Name: "user", Token: "user-token"},
		{Name: "boss", Token: "boss-token", Admin: true},
	})

	if rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "user-token", "", remoteAddr); rec.Code != http.StatusForbidden {
		t.Fatalf("a key without admin got %d, want 403: it may use models, not edit the hub", rec.Code)
	}
	rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "boss-token", "", remoteAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin key got %d: %s", rec.Code, rec.Body)
	}
	var view struct {
		Backends []config.Entry `json:"backends"`
		Defaults configDefaults `json:"defaults"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Backends) != 1 || view.Backends[0].Kind != "ollama" {
		t.Fatalf("backends = %+v, want the one ollama entry", view.Backends)
	}
	if !strings.Contains(string(view.Backends[0].Spec), `"name":"local"`) {
		t.Fatalf("spec = %s, want the entry's own fields", view.Backends[0].Spec)
	}
	if view.Defaults.OllamaBaseURL == "" {
		t.Fatal("no default base_url: the page would have to carry a URL of its own")
	}
}

func TestConfigWritesFromLoopbackWhenHubHasNoKeys(t *testing.T) {
	stub := ollamaStub(t, "m1")
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: stub.URL}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	if rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", remoteAddr); rec.Code != http.StatusForbidden {
		t.Fatalf("an unnamed remote caller got %d, want 403", rec.Code)
	}
	if rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("this machine got %d, want 200", rec.Code)
	}
	body := `{"kind":"ollama","spec":{"name":"cloud","base_url":"` + stub.URL + `"}}`
	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/backends", "", body, loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("write from this machine got %d: %s", rec.Code, rec.Body)
	}
}

func TestBackendSaveAppliesAndPersists(t *testing.T) {
	first := ollamaStub(t, "m1")
	second := ollamaStub(t, "q7")
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: first.URL}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	body := `{"kind":"ollama","spec":{"name":"cloud","base_url":"` + second.URL + `/","prefix":"cloud:","remote":true}}`
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/backends", "", body, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("save got %d: %s", rec.Code, rec.Body)
	}

	saved, err := config.Load(path)
	if err != nil {
		t.Fatalf("the file no longer loads: %v", err)
	}
	if len(saved.Ollama) != 2 || saved.Ollama[1].Name != "cloud" {
		t.Fatalf("ollama = %+v, want the new entry written", saved.Ollama)
	}
	if !saved.Ollama[1].Remote || saved.Ollama[1].Prefix != "cloud:" || strings.HasSuffix(saved.Ollama[1].BaseURL, "/") {
		t.Fatalf("entry = %+v, want remote, the prefix, and no trailing slash", saved.Ollama[1])
	}

	rec = doFrom(t, s, http.MethodGet, "/v1/models", "", "", loopbackAddr)
	if !strings.Contains(rec.Body.String(), "cloud:q7") {
		t.Fatalf("models = %s, want the new backend serving already: the write applies without a restart", rec.Body)
	}
	rec = doFrom(t, s, http.MethodGet, "/hub/v1/state", "", "", loopbackAddr)
	if !strings.Contains(rec.Body.String(), `"name":"cloud"`) {
		t.Fatalf("state = %s, want the new backend listed", rec.Body)
	}
}

func TestBackendSaveRefusesWhatCannotWork(t *testing.T) {
	stub := ollamaStub(t, "m1")
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: stub.URL}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	cases := []string{
		`{"kind":"telegram","spec":{"name":"x"}}`,
		`{"kind":"ollama","spec":{"name":"","base_url":"` + stub.URL + `"}}`,
		`{"kind":"ollama","spec":{"name":"cloud","base_url":"not a url"}}`,
		`{"kind":"anthropic","spec":{"name":"claude","key_env":"","models":["claude-3"]}}`,
		`not json`,
	}
	for _, body := range cases {
		rec := doFrom(t, s, http.MethodPost, "/hub/v1/backends", "", body, loopbackAddr)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d, want 400: %s", body, rec.Code, rec.Body)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("a refused write changed the file:\n%s", after)
	}
}

func TestBackendDeleteRemovesAndRefusesToEmptyTheHub(t *testing.T) {
	stub := ollamaStub(t, "m1")
	cfg := &config.Config{Ollama: []config.OllamaSpec{
		{Name: "local", BaseURL: stub.URL},
		{Name: "cloud", BaseURL: stub.URL},
	}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	if rec := doFrom(t, s, http.MethodDelete, "/hub/v1/backends/ollama/cloud", "", "", loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("delete got %d: %s", rec.Code, rec.Body)
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Ollama) != 1 || saved.Ollama[0].Name != "local" {
		t.Fatalf("ollama = %+v, want only local left", saved.Ollama)
	}

	rec := doFrom(t, s, http.MethodDelete, "/hub/v1/backends/ollama/cloud", "", "", loopbackAddr)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"no_such_backend"`) {
		t.Fatalf("deleting it twice got %d %s, want 404 with no_such_backend", rec.Code, rec.Body)
	}
	rec = doFrom(t, s, http.MethodDelete, "/hub/v1/backends/ollama/local", "", "", loopbackAddr)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"last_backend"`) {
		t.Fatalf("deleting the last backend got %d %s, want 400 with last_backend: the page says why in its own language", rec.Code, rec.Body)
	}
}

func TestBackendTestDiagnosesWithoutSaving(t *testing.T) {
	stub := ollamaStub(t, "m1", "m2")
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: stub.URL}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/backends/test", "", `{"kind":"ollama","spec":{"name":"cloud","base_url":"`+stub.URL+`"}}`, loopbackAddr)
	var ok struct {
		Ok      bool     `json:"ok"`
		Count   int      `json:"count"`
		Checked string   `json:"checked"`
		Models  []string `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ok); err != nil {
		t.Fatalf("test answer is not JSON: %s", rec.Body)
	}
	if rec.Code != http.StatusOK || !ok.Ok || ok.Count != 2 || ok.Checked != "models" {
		t.Fatalf("reachable backend: %s", rec.Body)
	}

	rec = doFrom(t, s, http.MethodPost, "/hub/v1/backends/test", "", `{"kind":"ollama","spec":{"name":"dead","base_url":"http://127.0.0.1:1"}}`, loopbackAddr)
	var bad struct {
		Ok    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bad); err != nil {
		t.Fatalf("test answer is not JSON: %s", rec.Body)
	}
	if rec.Code != http.StatusOK || bad.Ok || bad.Error == "" {
		t.Fatalf("unreachable backend: %s, want ok=false with the reason", rec.Body)
	}

	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Ollama) != 1 {
		t.Fatalf("a test wrote %d entries, want none", len(saved.Ollama))
	}
}
