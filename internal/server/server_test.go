package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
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
	req.Host = hubHost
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

func TestDuplicateModelIDAcrossBackendsIsReported(t *testing.T) {
	a := &fakeBackend{name: "a", ids: map[string]bool{"m": true}, models: []backend.ModelInfo{{ID: "m", Backend: "a"}}}
	b := &fakeBackend{name: "b", ids: map[string]bool{"m": true}, models: []backend.ModelInfo{{ID: "m", Backend: "b"}}}
	s := New([]backend.Backend{a, b}, "", "test")

	rec := do(t, s, http.MethodGet, "/v1/models", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("models: %d", rec.Code)
	}
	var list struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Data) != 1 || list.Data[0].OwnedBy != "a" {
		t.Fatalf("models = %+v, want one entry owned by the first backend", list.Data)
	}

	rec = do(t, s, http.MethodGet, "/hub/v1/state", "", "")
	var state struct {
		Conflicts []struct {
			ID      string `json:"id"`
			Kept    string `json:"kept"`
			Dropped string `json:"dropped"`
		} `json:"conflicts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Conflicts) != 1 || state.Conflicts[0].ID != "m" || state.Conflicts[0].Kept != "a" || state.Conflicts[0].Dropped != "b" {
		t.Fatalf("conflicts = %+v, want m kept by a and dropped from b", state.Conflicts)
	}
}

// chunkThenFail streams one event and then breaks, which is what a backend
// does when the model dies mid-answer.
type chunkThenFail struct{ sent bool }

func (c *chunkThenFail) Read(p []byte) (int, error) {
	if c.sent {
		return 0, io.ErrUnexpectedEOF
	}
	c.sent = true
	return copy(p, "data: {\"x\":1}\n\n"), nil
}

func (c *chunkThenFail) Close() error { return nil }

func routeFixture(t *testing.T) (*Server, *int) {
	t.Helper()
	dead := &fakeBackend{
		name: "dead", ids: map[string]bool{"a": true},
		models: []backend.ModelInfo{{ID: "a", Backend: "dead"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			return nil, errors.New("connection refused")
		},
	}
	seconded := 0
	live := &fakeBackend{
		name: "live", ids: map[string]bool{"b": true},
		models: []backend.ModelInfo{{ID: "b", Backend: "live"}},
		open: func(_ context.Context, id string, body []byte) (*http.Response, error) {
			seconded++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"from live"}}]}`)),
			}, nil
		},
	}
	return New([]backend.Backend{dead, live}, "", "test"), &seconded
}

func TestRouteFallsBackOnStartFailure(t *testing.T) {
	s, _ := routeFixture(t)
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}, On: []string{"start_failed"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "from live") {
		t.Fatalf("body = %s, want the second candidate's answer", rec.Body)
	}
}

func TestRouteDoesNotFallBackWithoutPolicy(t *testing.T) {
	s, seconded := routeFixture(t)
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502: an empty on says never", rec.Code)
	}
	if *seconded != 0 {
		t.Fatalf("second candidate was called %d times, want 0", *seconded)
	}
}

func TestNoSwitchAfterFirstByte(t *testing.T) {
	broken := &fakeBackend{
		name: "broken", ids: map[string]bool{"a": true},
		models: []backend.ModelInfo{{ID: "a", Backend: "broken"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &chunkThenFail{},
			}, nil
		},
	}
	seconded := 0
	live := &fakeBackend{
		name: "live", ids: map[string]bool{"b": true},
		models: []backend.ModelInfo{{ID: "b", Backend: "live"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			seconded++
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		},
	}
	s := New([]backend.Backend{broken, live}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"a", "b"}, On: []string{"start_failed", "http_error"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","stream":true,"messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"x":1`) {
		t.Fatalf("body = %q, want the part the first backend sent", rec.Body)
	}
	if seconded != 0 {
		t.Fatalf("second candidate was called %d times after the stream began, want 0", seconded)
	}
}

type budgetFake struct{ *fakeBackend }

func (budgetFake) Budget() (int, int) { return 4000, 8000 }

func TestChatSetsBackendHeader(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	if got := rec.Header().Get("X-Modelmux-Backend"); got != "fake" {
		t.Fatalf("X-Modelmux-Backend = %q, want the backend that answered", got)
	}
}

func TestStateReportsBudgetAndRoutes(t *testing.T) {
	fb := &fakeBackend{name: "gpu", ids: map[string]bool{"m1": true}, models: []backend.ModelInfo{{ID: "m1", Backend: "gpu"}}}
	s := New([]backend.Backend{budgetFake{fb}}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"m1"}, On: []string{"start_failed"}}})

	rec := do(t, s, http.MethodGet, "/hub/v1/state", "", "")
	var state struct {
		Backends []struct {
			Name     string `json:"name"`
			BudgetMB int    `json:"budget_mb"`
			UsedMB   int    `json:"used_mb"`
		} `json:"backends"`
		Routes []struct {
			Model string   `json:"model"`
			Chain []string `json:"chain"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Backends) != 1 || state.Backends[0].BudgetMB != 8000 || state.Backends[0].UsedMB != 4000 {
		t.Fatalf("backends = %+v, want the declared budget reported", state.Backends)
	}
	if len(state.Routes) != 1 || state.Routes[0].Model != "q" || len(state.Routes[0].Chain) != 1 {
		t.Fatalf("routes = %+v, want the route table reported", state.Routes)
	}
}

func jsonBackend(name, id, text string) *fakeBackend {
	return &fakeBackend{
		name:   name,
		ids:    map[string]bool{id: true},
		models: []backend.ModelInfo{{ID: id, Backend: name}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"` + text + `"}}]}`)),
			}, nil
		},
	}
}

func TestKeyScopeBlocksRemoteBackends(t *testing.T) {
	local := jsonBackend("gpu", "m", "local answer")
	cloud := jsonBackend("cloud", "c", "cloud answer")
	s := New([]backend.Backend{local, backend.Remote(cloud)}, "", "test")
	s.SetKeys([]Key{{Name: "mine", Token: "k1"}})
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"c"}, On: []string{"start_failed"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403 for a local key reaching a remote backend", rec.Code)
	}

	rec = do(t, s, http.MethodGet, "/v1/models", "k1", "")
	if strings.Contains(rec.Body.String(), `"c"`) {
		t.Fatalf("models = %s, want the remote model hidden from a local key", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"m"`) {
		t.Fatalf("models = %s, want the local model listed", rec.Body)
	}
}

func TestKeyScopeAllowsRemoteWhenDeclared(t *testing.T) {
	local := jsonBackend("gpu", "m", "local answer")
	cloud := jsonBackend("cloud", "c", "cloud answer")
	s := New([]backend.Backend{local, backend.Remote(cloud)}, "", "test")
	s.SetKeys([]Key{{Name: "mine", Token: "k1", Scope: []string{"remote"}}})
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"c"}, On: []string{"start_failed"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "cloud answer") {
		t.Fatalf("body = %s, want the remote backend's answer", rec.Body)
	}

	rec = do(t, s, http.MethodGet, "/v1/models", "k1", "")
	if !strings.Contains(rec.Body.String(), `"c"`) {
		t.Fatalf("models = %s, want the remote model listed for a remote key", rec.Body)
	}
}

func TestLegacyTokenIsALocalKey(t *testing.T) {
	local := jsonBackend("gpu", "m", "local answer")
	cloud := jsonBackend("cloud", "c", "cloud answer")
	s := New([]backend.Backend{local, backend.Remote(cloud)}, "sesame", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"c"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "sesame", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d: the single token is a local key", rec.Code)
	}
	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "sesame", `{"model":"m","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want the local model served to the single token", rec.Code)
	}
}

func TestRateLimitRefusesAndSaysWhenToRetry(t *testing.T) {
	s, _ := newTestServer("")
	s.SetKeys([]Key{{Name: "limited", Token: "k1", RPM: 1}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request: %d, body = %s", rec.Code, rec.Body)
	}
	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got == "" {
		t.Fatal("Retry-After is missing, so a client cannot know when to try again")
	}
}

func TestLimiterRefillsOverTime(t *testing.T) {
	now := time.Unix(0, 0)
	l := &limiter{rate: 1, burst: 1, tokens: 1, last: now, now: func() time.Time { return now }}
	if wait := l.take(); wait != 0 {
		t.Fatalf("wait = %v, want the token that was there", wait)
	}
	if wait := l.take(); wait <= 0 {
		t.Fatalf("wait = %v, want a refusal while the bucket is empty", wait)
	}
	now = now.Add(time.Second)
	if wait := l.take(); wait != 0 {
		t.Fatalf("wait = %v, want the token a second refills", wait)
	}
}

func TestServerAnswersOverTLS(t *testing.T) {
	s, _ := newTestServer("")
	ts := httptest.NewTLSServer(s.Handler())
	defer ts.Close()

	resp, err := ts.Client().Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz over tls: %d", resp.StatusCode)
	}
	resp2, err := ts.Client().Get(ts.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("models over tls: %d", resp2.StatusCode)
	}
}

func TestAuthLockoutAfterWrongKeys(t *testing.T) {
	s, _ := newTestServer("sesame")
	s.guard = newFailureGuard(2, time.Minute)

	for i := 0; i < 2; i++ {
		if rec := do(t, s, http.MethodGet, "/v1/models", "wrong", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d: %d, want 401", i, rec.Code)
		}
	}
	rec := do(t, s, http.MethodGet, "/v1/models", "wrong", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("past the limit: %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("Retry-After is missing, so a caller cannot know when to stop")
	}
	if rec := do(t, s, http.MethodGet, "/v1/models", "sesame", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("a right key while blocked: %d, want 429", rec.Code)
	}

	s.guard.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if rec := do(t, s, http.MethodGet, "/v1/models", "sesame", ""); rec.Code != http.StatusOK {
		t.Fatalf("after the window: %d, want 200", rec.Code)
	}
}

func TestAuthLockoutForgetsOnASuccess(t *testing.T) {
	s, _ := newTestServer("sesame")
	s.guard = newFailureGuard(2, time.Minute)

	if rec := do(t, s, http.MethodGet, "/v1/models", "wrong", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("first wrong key: %d", rec.Code)
	}
	if rec := do(t, s, http.MethodGet, "/v1/models", "sesame", ""); rec.Code != http.StatusOK {
		t.Fatalf("right key: %d", rec.Code)
	}
	for i := 0; i < 2; i++ {
		if rec := do(t, s, http.MethodGet, "/v1/models", "wrong", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d after a success: %d, want 401, the count was reset", i, rec.Code)
		}
	}
}

func TestReadRoutesShareALimitThatTheUIPollFitsIn(t *testing.T) {
	old := readPerMinute
	readPerMinute = 2
	defer func() { readPerMinute = old }()

	s, _ := newTestServer("k1")
	for i := 0; i < 2; i++ {
		if rec := do(t, s, http.MethodGet, "/v1/models", "k1", ""); rec.Code != http.StatusOK {
			t.Fatalf("read %d: %d", i, rec.Code)
		}
	}
	rec := do(t, s, http.MethodGet, "/hub/v1/state", "k1", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("past the read limit: %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("Retry-After is missing")
	}
	// The chat bucket is separate: a page polling the state must not spend it.
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"m1","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("chat while reads are limited: %d, body = %s", rec.Code, rec.Body)
	}
}

func TestAuditLineNamesTheKeyAndNeverItsValue(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	s, _ := newTestServer("")
	s.SetKeys([]Key{{Name: "laptop", Token: "k-secret-value"}})
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k-secret-value", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat: %d", rec.Code)
	}

	line := buf.String()
	for _, want := range []string{"msg=request", "key=laptop", "backend=fake", "status=200", "ms="} {
		if !strings.Contains(line, want) {
			t.Fatalf("log = %q, want it to carry %q", line, want)
		}
	}
	if strings.Contains(line, "k-secret-value") {
		t.Fatalf("log = %q, the key itself must never be written", line)
	}
}

func TestDailyLimitCoversRemoteBackends(t *testing.T) {
	local := jsonBackend("gpu", "m", "local answer")
	cloud := jsonBackend("cloud", "c", "cloud answer")
	s := New([]backend.Backend{local, backend.Remote(cloud)}, "", "test")
	s.SetKeys([]Key{{Name: "phone", Token: "k1", Scope: []string{"local", "remote"}, DailyRequests: 1}})
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"c"}}})

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"q","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("first remote request: %d, body = %s", rec.Code, rec.Body)
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"q","messages":[]}`)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "daily_limit") {
		t.Fatalf("second remote request: %d, body = %s, want the daily ceiling", rec.Code, rec.Body)
	}
	// Local models are not what the ceiling protects.
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"m","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("local request: %d, body = %s", rec.Code, rec.Body)
	}
}

// embedBackend is the same fake with the two optional routes the hub probes
// for; a plain fakeBackend is a backend that serves neither.
type embedBackend struct {
	*fakeBackend
	embed func(ctx context.Context, id string, body []byte) (*http.Response, error)
	rank  func(ctx context.Context, id string, body []byte) (*http.Response, error)
}

func (e *embedBackend) Embed(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return e.embed(ctx, id, body)
}

func (e *embedBackend) Rerank(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return e.rank(ctx, id, body)
}

func answer(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestEmbeddingsGoToTheBackendThatServesThem(t *testing.T) {
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"bge": true},
		models: []backend.ModelInfo{{ID: "bge", Backend: "fake", Capabilities: []string{backend.CapEmbedding}}},
	}
	var gotID, gotBody string
	eb := &embedBackend{fakeBackend: fb, embed: func(_ context.Context, id string, body []byte) (*http.Response, error) {
		gotID, gotBody = id, string(body)
		return answer(`{"object":"list","model":"bge","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}]}`), nil
	}}
	s := New([]backend.Backend{eb}, "", "test")

	rec := do(t, s, http.MethodPost, "/v1/embeddings", "", `{"model":"bge","input":"hello"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if gotID != "bge" || !strings.Contains(gotBody, `"input":"hello"`) {
		t.Errorf("backend saw id %q body %q", gotID, gotBody)
	}
	if got := rec.Header().Get("X-Modelmux-Backend"); got != "fake" {
		t.Errorf("backend header = %q", got)
	}
	if !strings.Contains(rec.Body.String(), `"embedding"`) {
		t.Errorf("body = %s", rec.Body)
	}
}

func TestEmbeddingsRefusedWhenTheBackendCannot(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodPost, "/v1/embeddings", "", `{"model":"m1","input":"hello"}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "does not serve embeddings") {
		t.Errorf("body = %s", rec.Body)
	}
}

func TestRerankIsProxied(t *testing.T) {
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"rr": true},
		models: []backend.ModelInfo{{ID: "rr", Backend: "fake", Capabilities: []string{backend.CapRerank}}},
	}
	eb := &embedBackend{fakeBackend: fb, rank: func(_ context.Context, id string, body []byte) (*http.Response, error) {
		return answer(`{"model":"rr","object":"rerank","results":[{"index":0,"relevance_score":0.9}]}`), nil
	}}
	s := New([]backend.Backend{eb}, "", "test")

	rec := do(t, s, http.MethodPost, "/v1/rerank", "", `{"model":"rr","query":"q","documents":["a","b"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "relevance_score") {
		t.Errorf("body = %s", rec.Body)
	}
}

func TestRerankRefusedWhenTheBackendCannot(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodPost, "/v1/rerank", "", `{"model":"m1","query":"q","documents":["a"]}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "does not serve rerank") {
		t.Errorf("body = %s", rec.Body)
	}
}

// configuredModel is a configuration the server reads for what it declares
// about a model: an alias map and hidden flags come from Normalize, so a test
// builds the file rather than a struct it could not fill in.
func configuredModel(t *testing.T, m config.LlamaModel) *config.Config {
	t.Helper()
	if m.Path == "" {
		m.Path = filepath.Join(t.TempDir(), m.ID+".gguf")
	}
	cfg := &config.Config{LlamaCPP: []config.LlamaCPPSpec{{
		Name: "fake", Binary: "llama-server", Models: []config.LlamaModel{m},
	}}}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	return cfg
}

func listedIDs(t *testing.T, s *Server) []string {
	t.Helper()
	rec := do(t, s, http.MethodGet, "/v1/models", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("models: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Data []modelEntry `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		ids = append(ids, m.ID)
	}
	return ids
}

// A request for an alias is served by the model it names: every candidate is
// resolved under the canonical id, the body is handed over under that id, and
// /v1/models lists the alias beside the model so a client can pick it.
func TestAliasResolvesToModel(t *testing.T) {
	s, fb := newTestServer("")
	var mu sync.Mutex
	var ids []string
	var bodies []string
	fb.open = func(_ context.Context, id string, body []byte) (*http.Response, error) {
		mu.Lock()
		ids = append(ids, id)
		bodies = append(bodies, string(body))
		mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}]}`)),
		}, nil
	}
	s.SetConfig("", configuredModel(t, config.LlamaModel{ID: "m1", Port: 18091, Aliases: []string{"fast"}}))

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat to alias: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("answer = %s", rec.Body)
	}
	mu.Lock()
	if len(ids) != 1 || ids[0] != "m1" {
		mu.Unlock()
		t.Fatalf("backend asked for %q, want the canonical m1", ids)
	}
	if want := `"model":"m1"`; !strings.Contains(bodies[0], want) {
		mu.Unlock()
		t.Fatalf("body sent upstream = %s, want %s", bodies[0], want)
	}
	mu.Unlock()

	if got := listedIDs(t, s); len(got) != 2 || got[0] != "m1" || got[1] != "fast" {
		t.Fatalf("models = %v, want [m1 fast]", got)
	}
}

// Hidden keeps a model and its aliases out of the list a client picks from; it
// stays callable by every id it has.
func TestHiddenModelIsCallableButUnlisted(t *testing.T) {
	s, _ := newTestServer("")
	s.SetConfig("", configuredModel(t, config.LlamaModel{ID: "m1", Port: 18092, Hidden: true, Aliases: []string{"fast"}}))

	if got := listedIDs(t, s); len(got) != 0 {
		t.Fatalf("models = %v, want none: m1 is hidden", got)
	}
	for _, id := range []string{"m1", "fast"} {
		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"`+id+`","messages":[]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("chat to %s: %d %s", id, rec.Code, rec.Body)
		}
	}
}

// The name a server knows the model by is written into the body only. Routing,
// the log line and the metric keep the id the client asked for. The entry that
// declares the name is a llama.cpp one and an Ollama backend serves the same
// id, which is the case that makes the lookup hub.Build's to install: the id,
// not the backend, is what the operator declared the name against.
func TestUseModelNameRewritesOnlyTheBody(t *testing.T) {
	var mu sync.Mutex
	var upstream []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"m1"}]}`)
		case "/v1/chat/completions":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("upstream body: %v", err)
			}
			mu.Lock()
			upstream = append(upstream, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	gguf := filepath.Join(t.TempDir(), "m1.gguf")
	if err := os.WriteFile(gguf, []byte("GGUF"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Ollama: []config.OllamaSpec{{Name: "local", BaseURL: ts.URL}},
		LlamaCPP: []config.LlamaCPPSpec{{Name: "gpu", Binary: "llama-server", Models: []config.LlamaModel{{
			ID: "m1", Path: gguf, Port: 18093, UseModelName: "upstream-name",
		}}}},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	list, err := hub.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := New(list, "", "test")
	s.SetConfig("", cfg)

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	// Routing kept the requested id: the Ollama backend is the one that answered.
	if got := rec.Header().Get("X-Modelmux-Backend"); got != "local" {
		t.Fatalf("backend = %q, want local", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(upstream) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(upstream))
	}
	if got := upstream[0]["model"]; got != "upstream-name" {
		t.Fatalf("upstream model = %v, want upstream-name", got)
	}
	// The audit line and the metric are keyed by what the client asked for.
	samples, _ := s.metrics.samples()
	if len(samples) != 1 || samples[0].model != "m1" {
		t.Fatalf("metrics = %+v, want one sample for m1", samples)
	}
}

func TestStateReportsModelCapabilities(t *testing.T) {
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"bge": true},
		models: []backend.ModelInfo{{ID: "bge", Backend: "fake", Capabilities: []string{backend.CapEmbedding}}},
	}
	s := New([]backend.Backend{fb}, "", "test")
	rec := do(t, s, http.MethodGet, "/hub/v1/state", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var out struct {
		Models []struct {
			ID           string   `json:"id"`
			Capabilities []string `json:"capabilities"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Models) != 1 || len(out.Models[0].Capabilities) != 1 || out.Models[0].Capabilities[0] != backend.CapEmbedding {
		t.Fatalf("models = %+v", out.Models)
	}
}
