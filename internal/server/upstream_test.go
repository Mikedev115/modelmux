package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
)

// The admin key that admitted an /upstream request is this hub's credential: a
// backend it proxies to never sees it, and neither a client cookie nor a
// provider key travels along. Every other header still relays, which is what
// the proxy exists for.
func TestUpstreamStripsHubCredentials(t *testing.T) {
	var mu sync.Mutex
	var seen http.Header
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer stub.Close()

	up := &upFake{fakeBackend: &fakeBackend{name: "gpu", ids: map[string]bool{"m1": true}}, base: stub.URL}
	s := New([]backend.Backend{up}, "", "test")
	s.SetKeys([]Key{{Name: "root", Token: "sk-root", Scope: []string{"admin"}, Admin: true}})

	req := httptest.NewRequest(http.MethodGet, "/upstream/gpu/slots", nil)
	req.Host = hubHost
	req.Header.Set("Authorization", "Bearer sk-root")
	req.Header.Set("Cookie", "session=abc")
	req.Header.Set("Proxy-Authorization", "Basic Zm9vOmJhcg==")
	req.Header.Set("X-Api-Key", "sk-provider-live")
	req.Header.Set("X-Debug", "yes")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upstream: %d %s", rec.Code, rec.Body)
	}

	mu.Lock()
	got := seen.Clone()
	mu.Unlock()
	for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization", "X-Api-Key"} {
		if v := got.Get(name); v != "" {
			t.Errorf("the backend saw %s: %q", name, v)
		}
	}
	if v := got.Get("X-Debug"); v != "yes" {
		t.Errorf("the backend saw X-Debug %q, want the caller's header relayed", v)
	}
}

func TestUpstreamTraversalVariantsAndQuery(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"uri": r.URL.RequestURI()})
	}))
	defer stub.Close()

	up := &upFake{fakeBackend: &fakeBackend{name: "fake", ids: map[string]bool{"m1": true}}, base: stub.URL}
	s := New([]backend.Backend{up}, "", "test")
	s.SetKeys([]Key{{Name: "root", Token: "sk-root", Scope: []string{"admin"}, Admin: true}})

	for _, path := range []string{
		"/upstream/fake/%2e%2e",
		"/upstream/fake/%2e%2e/etc",
		"/upstream/fake/%2E%2E/etc",
		"/upstream/fake/%2e./etc",
		"/upstream/fake/..%2Fetc",
		"/upstream/fake/%2Fetc",
		"/upstream/fake/a/%2e%2e/%2e%2e/etc",
	} {
		t.Run(path, func(t *testing.T) {
			rec := do(t, s, http.MethodGet, path, "sk-root", "")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
			if e := errorCode(t, rec); e.Code != "invalid_path" {
				t.Fatalf("error = %+v, want invalid_path", e)
			}
		})
	}

	req := httptest.NewRequest(http.MethodGet, "/upstream/fake/slots?x=1&y=two", nil)
	req.Host = hubHost
	req.Header.Set("Authorization", "Bearer sk-root")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("query relay: %d %s", rec.Code, rec.Body)
	}
	var got struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.URI != "/slots?x=1&y=two" {
		t.Fatalf("backend URI = %q, want the query preserved", got.URI)
	}
}

// Literal dot segments in a URL are cleaned and redirected by ServeMux before
// this handler runs; these decoded path values are what the handler itself must
// refuse.
func TestUpstreamHandlerRejectsTraversalPathValues(t *testing.T) {
	up := &upFake{fakeBackend: &fakeBackend{name: "fake", ids: map[string]bool{"m1": true}}, base: "http://127.0.0.1:1"}
	s := New([]backend.Backend{up}, "", "test")

	for _, rel := range []string{"..", "../etc", "a/../../etc", "/etc"} {
		t.Run(rel, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/upstream/fake/x", nil)
			req.Host = hubHost
			req.SetPathValue("backend", "fake")
			req.SetPathValue("path", rel)
			rec := httptest.NewRecorder()
			s.upstream(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
			if e := errorCode(t, rec); e.Code != "invalid_path" {
				t.Fatalf("error = %+v, want invalid_path", e)
			}
		})
	}
}
