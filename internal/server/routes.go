package server

import (
	"fmt"
	"net/http"
)

// access is what a route demands before its handler runs. It is data rather
// than a wrapper written by hand at each line, so a route cannot exist without
// saying which class it is, and a test can pin every route to its class.
type access int

const (
	// accessPublic needs no key; the listener itself is what keeps it local.
	accessPublic access = iota
	// accessAuth needs any valid key.
	accessAuth
	// accessAdmin needs a key whose scope says admin, on top of auth.
	accessAdmin
)

func (a access) String() string {
	switch a {
	case accessPublic:
		return "public"
	case accessAuth:
		return "auth"
	case accessAdmin:
		return "admin"
	}
	return fmt.Sprintf("access(%d)", int(a))
}

// routeEntry is one route: the Go 1.22 pattern net/http matches, what it
// demands, and the handler that answers it.
type routeEntry struct {
	pattern string
	access  access
	handler http.HandlerFunc
}

// routeTable is every route the hub serves, in one list. Handler wraps each
// entry according to its access, so a route added here cannot skip its guard
// by forgetting a call to s.auth.
func (s *Server) routeTable() []routeEntry {
	ui := http.StripPrefix("/ui/", uiAssetsHandler())
	return []routeEntry{
		{"GET /healthz", accessPublic, s.health},

		{"GET /v1/models", accessAuth, s.models},
		{"GET /hub/v1/state", accessAuth, s.state},
		// The three an operator reads when a request is slow or refused:
		// what is loaded and in flight, the log tail, and the counters.
		{"GET /hub/v1/running", accessAuth, s.running},
		{"GET /hub/v1/logs", accessAuth, s.logsHandler},
		{"GET /hub/v1/metrics", accessAuth, s.metricsHandler},
		// The state route, pushed: one frame on connect, then one per change.
		// Admin, because it is the same body an admin's page reads and a
		// long-lived stream is a connection an open key could hold forever.
		{"GET /hub/v1/events", accessAdmin, s.events},
		{"POST /v1/chat/completions", accessAuth, s.chat},
		{"POST /v1/embeddings", accessAuth, s.embeddings},
		{"POST /v1/rerank", accessAuth, s.rerank},
		// Forwarded untranslated to the backend that serves the model: the
		// hub resolves and admits, and relays what comes back.
		{"POST /v1/responses", accessAuth, s.responses},

		// The same hub, in the shape an Ollama client already speaks. They
		// stay even though the shapes look redundant: an Ollama client can
		// point at this hub only because they do.
		{"GET /api/version", accessAuth, s.ollamaVersion},
		{"GET /api/tags", accessAuth, s.ollamaTags},
		{"GET /api/ps", accessAuth, s.ollamaPS},
		{"POST /api/show", accessAuth, s.ollamaShow},
		{"POST /api/chat", accessAuth, s.ollamaChat},
		{"POST /api/generate", accessAuth, s.ollamaGenerate},

		{"GET /hub/v1/config", accessAdmin, s.configGet},
		{"POST /hub/v1/backends", accessAdmin, s.backendSave},
		{"DELETE /hub/v1/backends/{kind}/{name}", accessAdmin, s.backendDelete},
		{"POST /hub/v1/backends/test", accessAdmin, s.backendTest},
		// The maintenance switch: stop every model on this machine now, and
		// refuse the local ones until resume. A cloud or node candidate keeps
		// answering, because a backup was declared to answer.
		{"POST /hub/v1/pause", accessAdmin, s.pause},
		{"POST /hub/v1/resume", accessAdmin, s.resume},
		// An operator's two levers and one window: see what a backend says,
		// and free the memory a model is holding now rather than at its idle
		// timeout.
		{"GET /upstream/{backend}/{path...}", accessAdmin, s.upstream},
		{"POST /hub/v1/models/{id}/unload", accessAdmin, s.unload},
		// Stop one request instead of the whole hub. The id is the one
		// /hub/v1/running and the request log name; it does not survive a
		// restart of this process.
		{"POST /hub/v1/inflight/{id}/cancel", accessAdmin, s.inflightCancel},

		{"GET /ui/", accessPublic, ui.ServeHTTP},
		{"GET /", accessPublic, s.uiPage},
	}
}
