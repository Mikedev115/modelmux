package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// unloadingFake owns its models' processes so the prefix wrapper's Unload can
// be checked: the inner backend must be handed the raw model id.
type unloadingFake struct {
	*fakeBackend
	mu       sync.Mutex
	unloaded []string
}

func (u *unloadingFake) Unload(id string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.unloaded = append(u.unloaded, id)
	return nil
}

func (u *unloadingFake) calls() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.unloaded...)
}

// prefixedHub is one llama.cpp backend behind a namespace with a model, its
// alias and a selector pinning that model, as hub.json declares them.
func prefixedHub(t *testing.T) (*Server, *unloadingFake, *[]string, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var openedIDs, openedBodies []string
	fb := &fakeBackend{
		name:   "gpu",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "gpu"}},
		open: func(_ context.Context, id string, body []byte) (*http.Response, error) {
			mu.Lock()
			openedIDs = append(openedIDs, id)
			openedBodies = append(openedBodies, string(body))
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}]}`)),
			}, nil
		},
	}
	uf := &unloadingFake{fakeBackend: fb}
	cfg := &config.Config{
		LlamaCPP: []config.LlamaCPPSpec{{
			Name:   "gpu",
			Binary: "b",
			Prefix: "gpu:",
			Models: []config.LlamaModel{{ID: "m1", Path: "x.gguf", Port: 18080, Aliases: []string{"q"}}},
		}},
		Selectors: map[string]config.Selector{"fast": {Strategy: config.SelectorPin, Targets: []string{"m1"}}},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	s := New([]backend.Backend{backend.Prefix(uf, "gpu:")}, "", "test")
	s.SetConfig("", cfg)
	return s, uf, &openedIDs, &openedBodies
}

func TestPrefixedLlamaCPPModelsAndAliases(t *testing.T) {
	s, _, openedIDs, openedBodies := prefixedHub(t)

	ids := listedIDs(t, s)
	found := map[string]bool{}
	for _, id := range ids {
		found[id] = true
	}
	if !found["gpu:m1"] || !found["q"] {
		t.Fatalf("models = %v, want gpu:m1 and alias q", ids)
	}

	// An alias is sent upstream under the inner backend's raw model id, and
	// the body names that id rather than the alias or the qualified one.
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat to alias: %d %s", rec.Code, rec.Body)
	}
	if len(*openedIDs) != 1 || (*openedIDs)[0] != "m1" {
		t.Fatalf("inner OpenChat ids = %v, want m1", *openedIDs)
	}
	if !strings.Contains((*openedBodies)[0], `"model":"m1"`) {
		t.Fatalf("inner body = %s, want model m1", (*openedBodies)[0])
	}

	// A selector target names the raw configured id and must reach the same
	// qualified model.
	*openedIDs, *openedBodies = nil, nil
	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat to selector: %d %s", rec.Code, rec.Body)
	}
	if len(*openedIDs) != 1 || (*openedIDs)[0] != "m1" {
		t.Fatalf("selector inner OpenChat ids = %v, want m1", *openedIDs)
	}
	if !strings.Contains((*openedBodies)[0], `"model":"m1"`) {
		t.Fatalf("selector inner body = %s, want model m1", (*openedBodies)[0])
	}
}

func TestPrefixedLlamaCPPUnloadByAlias(t *testing.T) {
	s, uf, _, _ := prefixedHub(t)

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/q/unload", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("unload: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Unloaded string `json:"unloaded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unload body %q: %v", rec.Body, err)
	}
	if out.Unloaded != "gpu:m1" {
		t.Fatalf("unloaded = %q, want gpu:m1", out.Unloaded)
	}
	if got := uf.calls(); len(got) != 1 || got[0] != "m1" {
		t.Fatalf("inner Unload ids = %v, want m1", got)
	}
}
