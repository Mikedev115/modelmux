package server

import (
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
