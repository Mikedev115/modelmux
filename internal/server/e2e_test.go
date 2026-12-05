package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// nodeFixture is a whole hub with one local model, served over HTTP: the same
// thing another machine would run.
func nodeFixture(t *testing.T, token string) *httptest.Server {
	t.Helper()
	local := &fakeBackend{
		name:   "gpu",
		ids:    map[string]bool{"qwen3-4b": true},
		models: []backend.ModelInfo{{ID: "qwen3-4b", Backend: "gpu", ContextLength: 8192}},
		open: func(_ context.Context, id string, body []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"from the node"}}]}`)),
			}, nil
		},
	}
	ts := httptest.NewServer(New([]backend.Backend{local}, token, "test").Handler())
	t.Cleanup(ts.Close)
	return ts
}

func hubWithNode(t *testing.T, nodeURL, token string) *httptest.Server {
	t.Helper()
	node := backend.Remote(backend.Prefix(backend.NewNode("desk", nodeURL, token), "desk:"))
	ts := httptest.NewServer(New([]backend.Backend{node}, "", "test").Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestEndToEndHubInFrontOfANode(t *testing.T) {
	node := nodeFixture(t, "node-token")
	hub := hubWithNode(t, node.URL, "node-token")

	resp, err := http.Get(hub.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(raw), `"desk:qwen3-4b"`) {
		t.Fatalf("models = %s, want the node's model under its prefix", raw)
	}

	chatResp, err := http.Post(hub.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"desk:qwen3-4b","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(chatResp.Body)
	_ = chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d, body = %s", chatResp.StatusCode, answer)
	}
	if !strings.Contains(string(answer), "from the node") {
		t.Fatalf("answer = %s, want the node's model to have answered", answer)
	}
	if got := chatResp.Header.Get("X-Modelmux-Backend"); got != "desk" {
		t.Fatalf("X-Modelmux-Backend = %q, want the node's backend name", got)
	}
}

func TestEndToEndRouteFallsBackToANode(t *testing.T) {
	node := nodeFixture(t, "node-token")
	dead := &fakeBackend{
		name:   "dead",
		ids:    map[string]bool{"ghost": true},
		models: []backend.ModelInfo{{ID: "ghost", Backend: "dead"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			return nil, errors.New("connection refused")
		},
	}
	nodeBackend := backend.Remote(backend.Prefix(backend.NewNode("desk", node.URL, "node-token"), "desk:"))
	s := New([]backend.Backend{dead, nodeBackend}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"ghost", "desk:qwen3-4b"}, On: []string{"start_failed"}}})
	hub := httptest.NewServer(s.Handler())
	defer hub.Close()

	resp, err := http.Post(hub.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"q","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "from the node") {
		t.Fatalf("status = %d, body = %s: the route should have fallen back to the node", resp.StatusCode, raw)
	}
}

func TestEndToEndLocalKeyCannotReachANode(t *testing.T) {
	node := nodeFixture(t, "node-token")
	nodeBackend := backend.Remote(backend.Prefix(backend.NewNode("desk", node.URL, "node-token"), "desk:"))
	s := New([]backend.Backend{nodeBackend}, "", "test")
	s.SetKeys([]Key{{Name: "mine", Token: "k1"}})
	hub := httptest.NewServer(s.Handler())
	defer hub.Close()

	req, _ := http.NewRequest(http.MethodPost, hub.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"desk:qwen3-4b","messages":[]}`))
	req.Header.Set("Authorization", "Bearer k1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, body = %s, want 403 before any request reaches the node", resp.StatusCode, body)
	}
}
