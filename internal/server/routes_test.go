package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestRouteTableAccess is the guard the hand-written wrappers never had: a
// route this hub serves without the access it is supposed to have fails here,
// and so does a route added without anyone deciding what it needs.
func TestRouteTableAccess(t *testing.T) {
	s, _ := newTestServer("")

	want := map[string]access{
		"GET /healthz": accessPublic,
		"GET /ui/":     accessPublic,
		"GET /":        accessPublic,

		"GET /v1/models":                     accessAuth,
		"GET /hub/v1/state":                  accessAuth,
		"GET /hub/v1/running":                accessAuth,
		"GET /hub/v1/logs":                   accessAuth,
		"GET /hub/v1/metrics":                accessAuth,
		"GET /hub/v1/analytics":              accessAuth,
		"GET /hub/v1/events":                 accessAdmin,
		"POST /v1/chat/completions":          accessAuth,
		"POST /v1/messages":                  accessAuth,
		"POST /v1/embeddings":                accessAuth,
		"POST /v1/rerank":                    accessAuth,
		"POST /v1/rag/ingest":                accessAuth,
		"POST /v1/rag/query":                 accessAuth,
		"POST /v1/vector_stores/{id}/search": accessAuth,
		"POST /v1/responses":                 accessAuth,

		"GET /api/version":   accessAuth,
		"GET /api/tags":      accessAuth,
		"GET /api/ps":        accessAuth,
		"POST /api/show":     accessAuth,
		"POST /api/chat":     accessAuth,
		"POST /api/generate": accessAuth,

		"GET /hub/v1/config":                    accessAdmin,
		"GET /hub/v1/config/export":             accessAdmin,
		"POST /hub/v1/config/import":            accessAdmin,
		"GET /hub/v1/env-check":                 accessAdmin,
		"POST /hub/v1/backends":                 accessAdmin,
		"DELETE /hub/v1/backends/{kind}/{name}": accessAdmin,
		"POST /hub/v1/backends/test":            accessAdmin,
		"POST /hub/v1/settings":                 accessAdmin,
		"POST /hub/v1/gateway":                  accessAdmin,
		"POST /hub/v1/auth-mode":                accessAdmin,
		"POST /hub/v1/limits":                   accessAdmin,
		"DELETE /hub/v1/limits/{model}":         accessAdmin,
		"POST /hub/v1/models/{id}/settings":     accessAdmin,
		"DELETE /hub/v1/models/{id}/settings":   accessAdmin,
		"POST /hub/v1/keys":                     accessAdmin,
		"POST /hub/v1/keys/generate":            accessAdmin,
		"POST /hub/v1/keys/{name}/revoke":       accessAdmin,
		"DELETE /hub/v1/keys/{name}":            accessAdmin,
		"POST /hub/v1/routes":                   accessAdmin,
		"DELETE /hub/v1/routes/{model}":         accessAdmin,
		"POST /hub/v1/selectors":                accessAdmin,
		"DELETE /hub/v1/selectors/{name}":       accessAdmin,
		"GET /hub/v1/rag/stores":                accessAdmin,
		"GET /hub/v1/rag/stores/{id}":           accessAdmin,
		"DELETE /hub/v1/rag/stores/{id}":        accessAdmin,
		"POST /hub/v1/maintenance/clear-logs":   accessAdmin,
		"POST /hub/v1/maintenance/clear-cache":  accessAdmin,
		"GET /upstream/{backend}/{path...}":     accessAdmin,
		"POST /hub/v1/models/{id}/unload":       accessAdmin,
		"POST /hub/v1/pause":                    accessAdmin,
		"POST /hub/v1/resume":                   accessAdmin,
		"POST /hub/v1/inflight/{id}/cancel":     accessAdmin,
	}

	got := make(map[string]access, len(want))
	for _, rt := range s.routeTable() {
		if prev, dup := got[rt.pattern]; dup {
			t.Errorf("route %q is registered twice (%s and %s)", rt.pattern, prev, rt.access)
			continue
		}
		got[rt.pattern] = rt.access
	}

	for pattern, a := range got {
		w, ok := want[pattern]
		if !ok {
			t.Errorf("route %q is registered as %s but is missing from the expected map: add it there with the access it needs", pattern, a)
			continue
		}
		if a != w {
			t.Errorf("route %q is %s, want %s: a route with too little access serves what it should refuse", pattern, a, w)
		}
	}
	for pattern := range want {
		if _, ok := got[pattern]; !ok {
			t.Errorf("route %q is in the expected map but the server no longer serves it: register it again or delete it from the map", pattern)
		}
	}
}

// TestRoutesAreAllRegistered checks what Handler would otherwise discover at
// run time or not at all: every entry has a handler and a known class, and the
// patterns install on one mux without colliding.
func TestRoutesAreAllRegistered(t *testing.T) {
	s, _ := newTestServer("")

	seen := make(map[string]string, len(s.routeTable()))
	for _, rt := range s.routeTable() {
		if rt.handler == nil {
			t.Errorf("route %q has no handler", rt.pattern)
		}
		if rt.access != accessPublic && rt.access != accessAuth && rt.access != accessAdmin {
			t.Errorf("route %q has unknown access %d", rt.pattern, rt.access)
		}
		method, path := "", rt.pattern
		if m, p, ok := strings.Cut(rt.pattern, " "); ok {
			method, path = m, p
		}
		key := method + " " + path
		if prev, dup := seen[key]; dup {
			t.Errorf("routes %q and %q are the same method and path", prev, rt.pattern)
			continue
		}
		seen[key] = rt.pattern
	}

	// http.ServeMux panics on a malformed or overlapping pattern, so serving
	// every entry through it once is the cheapest proof the table installs.
	defer func() {
		if v := recover(); v != nil {
			t.Errorf("the route table does not install on a fresh mux: %v", v)
		}
	}()
	mux := http.NewServeMux()
	for _, rt := range s.routeTable() {
		mux.HandleFunc(rt.pattern, rt.handler)
	}
}
