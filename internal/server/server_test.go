package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
)

type fakeBackend struct {
	name   string
	ids    map[string]bool
	models []backend.ModelInfo
	open   func(ctx context.Context, id string, body []byte) (*http.Response, error)
}

func (f *fakeBackend) Name() string { return f.name }

func (f *fakeBackend) Models(context.Context) ([]backend.ModelInfo, error) { return f.models, nil }

func (f *fakeBackend) Has(_ context.Context, id string) (bool, error) { return f.ids[id], nil }

func (f *fakeBackend) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return f.open(ctx, id, body)
}

func (f *fakeBackend) Close() error { return nil }

func newTestServer(token string) (*Server, *fakeBackend) {
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake", ContextLength: 8192, Loaded: true}},
		open: func(ctx context.Context, id string, body []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("data: {\"x\":1}\n\n")),
			}, nil
		},
	}
	return New([]backend.Backend{fb}, token, "test"), fb
}

func do(t *testing.T, s *Server, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestAuthRequired(t *testing.T) {
	s, _ := newTestServer("sesame")
	if rec := do(t, s, http.MethodGet, "/v1/models", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := do(t, s, http.MethodGet, "/v1/models", "wrong", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", rec.Code)
	}
	rec := do(t, s, http.MethodGet, "/v1/models", "sesame", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("right token: %d %s", rec.Code, rec.Body)
	}
}

func TestAuthCoversState(t *testing.T) {
	s, _ := newTestServer("sesame")
	if rec := do(t, s, http.MethodGet, "/hub/v1/state", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("state without token: %d", rec.Code)
	}
}

func TestNoTokenMeansNoAuthOnLoopback(t *testing.T) {
	s, _ := newTestServer("")
	if rec := do(t, s, http.MethodGet, "/v1/models", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
}

func TestListModels(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodGet, "/v1/models", "", "")
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Object != "list" || len(out.Data) != 1 || out.Data[0].ID != "m1" || out.Data[0].Object != "model" {
		t.Fatalf("%+v", out)
	}
}

func TestChatProxyStream(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "data:") {
		t.Fatalf("body %q", rec.Body)
	}
}

func TestChatUnknownModel(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"nope"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "model_not_found") {
		t.Fatalf("%s", rec.Body)
	}
}

// Each of these would be a different mistake downstream — a header split, a
// path walked out of, a shell argument — so none may reach a backend.
func TestChatRejectsInjectedModelID(t *testing.T) {
	s, fb := newTestServer("")
	called := false
	fb.open = func(ctx context.Context, id string, body []byte) (*http.Response, error) {
		called = true
		return nil, errors.New("should not be called")
	}
	for _, id := range []string{"m1\r\nX-Injected: 1", "../../etc/passwd", "m1;id", "m1 x", ""} {
		body := fmt.Sprintf(`{"model":%q}`, id)
		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("id %q: %d %s", id, rec.Code, rec.Body)
		}
	}
	if called {
		t.Fatal("a backend was called for a refused id")
	}
}

func TestChatBackendErrorIsOpaque(t *testing.T) {
	s, fb := newTestServer("")
	fb.open = func(ctx context.Context, id string, body []byte) (*http.Response, error) {
		return nil, errors.New("dial tcp 10.0.0.5:11434: boom-internal")
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("%d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "boom-internal") || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("error leaked internals: %s", rec.Body)
	}
}

func TestChatRejectsOversizeBody(t *testing.T) {
	old := maxRequestBody
	maxRequestBody = 1024
	defer func() { maxRequestBody = old }()
	s, _ := newTestServer("")
	big := `{"model":"m1","pad":"` + strings.Repeat("a", 2048) + `"}`
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", big)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("%d", rec.Code)
	}
}

func TestStateHasFactsAndNoSecrets(t *testing.T) {
	s, _ := newTestServer("sesame")
	rec := do(t, s, http.MethodGet, "/hub/v1/state", "sesame", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
	b := rec.Body.String()
	if strings.Contains(b, "sesame") || strings.Contains(b, ".gguf") || strings.Contains(b, `"path"`) {
		t.Fatalf("state leaked a secret or a path: %s", b)
	}
	if !strings.Contains(b, `"machine"`) || !strings.Contains(b, `"context_length":8192`) || !strings.Contains(b, `"loaded":true`) {
		t.Fatalf("state is missing facts: %s", b)
	}
}

func TestHealthHasNoAuth(t *testing.T) {
	s, _ := newTestServer("sesame")
	if rec := do(t, s, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
}
