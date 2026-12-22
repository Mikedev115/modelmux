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
		{"GET /hub/v1/analytics", accessAuth, s.analyticsHandler},
		// The state route, pushed: one frame on connect, then one per change.
		// Admin, because it is the same body an admin's page reads and a
		// long-lived stream is a connection an open key could hold forever.
		{"GET /hub/v1/events", accessAdmin, s.events},
		{"POST /v1/chat/completions", accessAuth, s.chat},
		{"POST /v1/messages", accessAuth, s.anthropicMessages},
		{"POST /v1/embeddings", accessAuth, s.embeddings},
		{"POST /v1/rerank", accessAuth, s.rerank},
		{"POST /v1/rag/ingest", accessAuth, s.ragIngest},
		{"POST /v1/rag/query", accessAuth, s.ragQuery},
		{"POST /v1/vector_stores/{id}/search", accessAuth, s.vectorStoreSearch},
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
		{"GET /hub/v1/config/export", accessAdmin, s.configExport},
		{"POST /hub/v1/config/import", accessAdmin, s.configImport},
		{"GET /hub/v1/env-check", accessAdmin, s.envCheck},
		{"POST /hub/v1/backends", accessAdmin, s.backendSave},
		{"DELETE /hub/v1/backends/{kind}/{name}", accessAdmin, s.backendDelete},
		{"POST /hub/v1/backends/test", accessAdmin, s.backendTest},
		// Listener, key, route and selector writes land in hub.json and are
		// read at start; their answer says restart_required. Backends stay
		// live, which is why they keep answering {"ok":true}.
		{"POST /hub/v1/settings", accessAdmin, s.settingsSave},
		{"POST /hub/v1/gateway", accessAdmin, s.gatewaySave},
		{"POST /hub/v1/auth-mode", accessAdmin, s.authModeSave},
		{"POST /hub/v1/limits", accessAdmin, s.limitSave},
		{"DELETE /hub/v1/limits/{model}", accessAdmin, s.limitDelete},
		{"POST /hub/v1/models/{id}/settings", accessAdmin, s.modelSettingSave},
		{"DELETE /hub/v1/models/{id}/settings", accessAdmin, s.modelSettingDelete},
		{"POST /hub/v1/keys", accessAdmin, s.keySave},
		{"POST /hub/v1/keys/generate", accessAdmin, s.keyGenerate},
		{"POST /hub/v1/keys/{name}/revoke", accessAdmin, s.keyRevoke},
		{"DELETE /hub/v1/keys/{name}", accessAdmin, s.keyDelete},
		{"POST /hub/v1/routes", accessAdmin, s.routeSave},
		{"DELETE /hub/v1/routes/{model}", accessAdmin, s.routeDelete},
		{"POST /hub/v1/selectors", accessAdmin, s.selectorSave},
		{"DELETE /hub/v1/selectors/{name}", accessAdmin, s.selectorDelete},
		{"GET /hub/v1/rag/stores", accessAdmin, s.ragStores},
		{"GET /hub/v1/rag/stores/{id}", accessAdmin, s.ragStoreGet},
		{"DELETE /hub/v1/rag/stores/{id}", accessAdmin, s.ragStoreDelete},
		{"POST /hub/v1/maintenance/clear-logs", accessAdmin, s.maintenanceClearLogs},
		{"POST /hub/v1/maintenance/clear-cache", accessAdmin, s.maintenanceClearCache},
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
