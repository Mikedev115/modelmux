package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// posterFake is the fake backend with the passthrough: it records what the hub
// sent and answers with a status and body of its own, so the test can prove the
// answer was relayed rather than built.
type posterFake struct {
	*fakeBackend
	mu     sync.Mutex
	id     string
	path   string
	body   string
	status int
	answer string
	ctype  string
}

func (p *posterFake) PostPath(_ context.Context, id, path string, body []byte) (*http.Response, error) {
	p.mu.Lock()
	p.id, p.path, p.body = id, path, string(body)
	p.mu.Unlock()
	ct := p.ctype
	if ct == "" {
		ct = "application/json"
	}
	return &http.Response{
		StatusCode: p.status,
		Header:     http.Header{"Content-Type": []string{ct}},
		Body:       io.NopCloser(strings.NewReader(p.answer)),
	}, nil
}

func (p *posterFake) sent() (id, path, body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.id, p.path, p.body
}

// A Responses API request reaches the backend that serves the model under the
// canonical id, and its status and body come back unchanged. A backend with no
// passthrough is refused instead of answered with a translation.
func TestResponsesPassthrough(t *testing.T) {
	pf := &posterFake{
		fakeBackend: &fakeBackend{name: "fake", ids: map[string]bool{"m1": true}, models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}}},
		status:      http.StatusCreated,
		answer:      `{"id":"resp_1","object":"response"}`,
	}
	s := New([]backend.Backend{pf}, "", "test")
	s.SetConfig("", configuredModel(t, config.LlamaModel{ID: "m1", Port: 18093, Aliases: []string{"fast"}}))

	rec := do(t, s, http.MethodPost, "/v1/responses", "", `{"model":"fast","input":"hi"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("responses: %d %s", rec.Code, rec.Body)
	}
	if got := rec.Body.String(); !strings.Contains(got, `"resp_1"`) {
		t.Fatalf("answer = %s, want the backend's own body", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	id, path, body := pf.sent()
	if id != "m1" || path != "/v1/responses" {
		t.Fatalf("backend asked for id %q path %q, want m1 /v1/responses", id, path)
	}
	if !strings.Contains(body, `"model":"m1"`) {
		t.Fatalf("body sent upstream = %s, want the canonical id", body)
	}

	// An event stream is streamed through whether the client asked for it or
	// the answer turned out to be one.
	events := &posterFake{
		fakeBackend: &fakeBackend{name: "events", ids: map[string]bool{"m2": true}, models: []backend.ModelInfo{{ID: "m2", Backend: "events"}}},
		status:      http.StatusOK,
		ctype:       "text/event-stream",
		answer:      "data: {\"object\":\"response\"}\n\n",
	}
	se := New([]backend.Backend{events}, "", "test")
	rec = do(t, se, http.MethodPost, "/v1/responses", "", `{"model":"m2","input":"hi"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data: {\"object\":\"response\"}") {
		t.Fatalf("stream: %d %s", rec.Code, rec.Body)
	}

	// Anthropic and Google do not implement PathPoster, so the hub says so
	// rather than guessing at a shape it does not speak.
	plain := &fakeBackend{name: "plain", ids: map[string]bool{"m3": true}, models: []backend.ModelInfo{{ID: "m3", Backend: "plain"}}}
	sp := New([]backend.Backend{plain}, "", "test")
	rec = do(t, sp, http.MethodPost, "/v1/responses", "", `{"model":"m3","input":"hi"}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("unsupported backend: %d %s, want 501", rec.Code, rec.Body)
	}
}

// upFake is a backend that can say where its server is, the way Ollama and a
// node do.
type upFake struct {
	*fakeBackend
	base string
}

func (u *upFake) UpstreamBase(string) (string, bool) { return u.base, u.base != "" }

// The debugging proxy is admin-only, refuses a path that climbs out, relays to
// the backend it names, and 404s a name it does not have.
func TestUpstreamAdminOnlyAndNoTraversal(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"uri":%q,"method":%q,"debug":%q}`, r.URL.RequestURI(), r.Method, r.Header.Get("X-Debug"))
	}))
	defer stub.Close()

	up := &upFake{fakeBackend: &fakeBackend{name: "fake", ids: map[string]bool{"m1": true}}, base: stub.URL}
	s := New([]backend.Backend{up}, "", "test")
	s.SetKeys([]Key{
		{Name: "client", Token: "sk-client"},
		{Name: "root", Token: "sk-root", Scope: []string{"admin"}, Admin: true},
	})

	if rec := do(t, s, http.MethodGet, "/upstream/fake/v1/models", "sk-client", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin key: %d %s, want 403", rec.Code, rec.Body)
	}

	// The escaped dots are the form that reaches the handler: ServeMux cleans a
	// literal segment and answers 301 before any route runs.
	if rec := do(t, s, http.MethodGet, "/upstream/fake/%2e%2e/etc", "sk-root", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal: %d %s, want 400", rec.Code, rec.Body)
	}

	if rec := do(t, s, http.MethodGet, "/upstream/nope/v1/models", "sk-root", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown backend: %d %s, want 404", rec.Code, rec.Body)
	}

	req := httptest.NewRequest(http.MethodGet, "/upstream/fake/slots?x=1", nil)
	req.Host = hubHost
	req.Header.Set("Authorization", "Bearer sk-root")
	req.Header.Set("X-Debug", "yes")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("relay: %d %s", rec.Code, rec.Body)
	}
	var got struct {
		URI    string `json:"uri"`
		Method string `json:"method"`
		Debug  string `json:"debug"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.URI != "/slots?x=1" || got.Method != http.MethodGet || got.Debug != "yes" {
		t.Fatalf("backend saw %+v, want the path, query, method and headers preserved", got)
	}

	// A backend whose server is not running answers 502 and says why: nothing
	// here starts a model, so a stopped llama.cpp model is a refused connection.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	deadUp := &upFake{fakeBackend: &fakeBackend{name: "fake", ids: map[string]bool{"m1": true}}, base: dead.URL}
	sd := New([]backend.Backend{deadUp}, "", "test")
	sd.SetKeys([]Key{{Name: "root", Token: "sk-root", Scope: []string{"admin"}, Admin: true}})
	rec = do(t, sd, http.MethodGet, "/upstream/fake/health", "sk-root", "")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "loaded") {
		t.Fatalf("stopped model: %d %s, want 502 naming the load", rec.Code, rec.Body)
	}
}

// unloadFake owns its models' processes the way llama.cpp does: an id it does
// not hold loaded is a not-found, and a second unload has nothing to stop.
type unloadFake struct {
	*fakeBackend
	mu     sync.Mutex
	loaded map[string]bool
	calls  []string
}

func (u *unloadFake) Unload(id string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = append(u.calls, id)
	if !u.loaded[id] {
		return backend.ErrUnknownModel
	}
	delete(u.loaded, id)
	return nil
}

func (u *unloadFake) isLoaded(id string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.loaded[id]
}

func (u *unloadFake) setLoaded(id string, loaded bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if loaded {
		u.loaded[id] = true
		return
	}
	delete(u.loaded, id)
}

// An operator unload stops the process, a second one finds nothing to stop, and
// an alias unloads the model it names and says which one that was.
func TestUnloadStopsModel(t *testing.T) {
	uf := &unloadFake{
		fakeBackend: &fakeBackend{name: "fake", ids: map[string]bool{"m1": true}, models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Loaded: true}}},
		loaded:      map[string]bool{"m1": true},
	}
	s := New([]backend.Backend{uf}, "", "test")
	s.SetConfig("", configuredModel(t, config.LlamaModel{ID: "m1", Port: 18094, Aliases: []string{"fast"}}))

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/unload", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("unload: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Unloaded string `json:"unloaded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Unloaded != "m1" {
		t.Fatalf("unloaded = %q, want m1", out.Unloaded)
	}
	if uf.isLoaded("m1") {
		t.Fatal("the model still holds its process")
	}

	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/unload", "", "", "127.0.0.1:5555"); rec.Code != http.StatusNotFound {
		t.Fatalf("second unload: %d %s, want 404", rec.Code, rec.Body)
	}

	uf.setLoaded("m1", true)
	rec = doFrom(t, s, http.MethodPost, "/hub/v1/models/fast/unload", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("alias unload: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Unloaded != "m1" {
		t.Fatalf("alias unloaded = %q, want the canonical m1", out.Unloaded)
	}

	// A node, like Ollama, does not own the processes behind its ids.
	node := &fakeBackend{name: "node", ids: map[string]bool{"m2": true}, models: []backend.ModelInfo{{ID: "m2", Backend: "node"}}}
	sn := New([]backend.Backend{backend.Remote(node)}, "", "test")
	if rec := doFrom(t, sn, http.MethodPost, "/hub/v1/models/m2/unload", "", "", "127.0.0.1:5555"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("unload on a node: %d %s, want 501", rec.Code, rec.Body)
	}
}

// Every refusal names the layer that said no, before the error object, so a
// client that also calls the backends can tell the two apart.
func TestErrorBodyHasSrc(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"nope","messages":[]}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	raw := rec.Body.String()
	srcAt, errAt := strings.Index(raw, `"src"`), strings.Index(raw, `"error"`)
	if srcAt < 0 || errAt < 0 || srcAt > errAt {
		t.Fatalf("body = %s, want src before error", raw)
	}
	var out struct {
		Src   string `json:"src"`
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Src != "modelmux" {
		t.Fatalf("src = %q, want modelmux", out.Src)
	}
	if out.Error.Message == "" || out.Error.Type != "invalid_request_error" || out.Error.Code != "model_not_found" {
		t.Fatalf("error object = %+v", out.Error)
	}
}
