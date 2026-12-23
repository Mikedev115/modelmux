package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// responses relays /v1/responses to the backend that serves the model. The id
// is resolved, scoped and admitted exactly as a chat request is, and the body
// and answer travel untranslated: the Routes API is a shape this hub does not
// speak, and a translated guess would answer a different question than the one
// asked.
func (s *Server) responses(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w = withOverhead(w, started)
	if cfg := s.configSnap(); cfg != nil && !cfg.OpenAIEnabled() {
		writeError(w, http.StatusForbidden, "invalid_request_error", "protocol_disabled", "OpenAI-compatible API endpoint is disabled in gateway settings")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", "body_unreadable", "request body could not be read")
		return
	}

	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
		return
	}
	if !config.ValidModelID(req.Model) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return
	}

	model := s.target(r.Context(), req.Model)
	if model != req.Model {
		body = backend.RenameModel(body, model)
	}
	cands, err := s.chatCandidates(r, model, body)
	if err != nil {
		s.candidatesError(w, r, req.Model, started, err)
		return
	}

	// The first candidate answers. A chain's second model is a different
	// model's answer, and nothing here can check that it says the same thing.
	chosen := cands[0]
	keyName := "open"
	if e, ok := entryFrom(r.Context()); ok {
		keyName = e.k.Name
	}
	inflightID := ""
	var usage tokenUsage
	audit := func(status int) {
		usage.normalize()
		s.observeAnswered(chosen.id, status, started)
		s.metrics.request(req.Model, status)
		if usage.Total > 0 {
			s.modelLimits.recordTokens(chosen.id, usage.Total)
			if req.Model != chosen.id {
				s.modelLimits.recordTokens(req.Model, usage.Total)
			}
			s.recordKeyTokens(r, usage.Total)
		}
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    req.Model,
			Target:   chosen.id,
			Backend:  chosen.b.Name(),
			Protocol: "responses",
			Status:   status,
			MS:       time.Since(started).Milliseconds(),
			Input:    usage.Input,
			Output:   usage.Output,
			Total:    usage.Total,
			CostUSD:  s.costFor(s.configSnap(), chosen.id, req.Model, usage.Input, usage.Output),
			Rejected: status == http.StatusTooManyRequests,
		})
		slog.Info("request", "key", keyName, "model", req.Model, "inflight", inflightID, "served_as", chosen.id, "backend", chosen.b.Name(), "status", status, "ms", time.Since(started).Milliseconds(), "req_bytes", len(body))
	}
	poster, ok := chosen.b.(backend.PathPoster)
	if !ok {
		// A provider this hub speaks for in its own shape cannot carry this
		// one, and inventing a translation is how a client gets an answer to a
		// question it did not ask.
		audit(http.StatusNotImplemented)
		writeError(w, http.StatusNotImplemented, "api_error", "not_supported", chosen.b.Name()+" does not forward /v1/responses")
		return
	}
	release, _, admitted := s.admit(chosen.b.Name(), chosen.id)
	if !admitted {
		w.Header().Set("Retry-After", "1")
		audit(http.StatusTooManyRequests)
		writeError(w, http.StatusTooManyRequests, "rate_limit_error", "concurrency_limit", "model "+req.Model+" is at its concurrency_limit; retry shortly")
		return
	}
	// Idempotent, so this is a safety net rather than a second release.
	defer release()

	payload := body
	if chosen.id != model {
		payload = backend.RenameModel(body, chosen.id)
	}
	id, ctx2, done := s.inflight.track(r.Context(), chosen.id)
	inflightID = id
	defer done()
	markOverhead(w, started)
	resp, err := poster.PostPath(ctx2, chosen.id, "/v1/responses", payload)
	if err != nil {
		switch {
		case errors.Is(err, backend.ErrUnsupported):
			audit(http.StatusNotImplemented)
			writeError(w, http.StatusNotImplemented, "api_error", "not_supported", chosen.b.Name()+" does not forward /v1/responses")
		case errors.Is(err, backend.ErrUnknownModel):
			audit(http.StatusNotFound)
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+req.Model)
		default:
			slog.Warn("responses failed", "model", req.Model, "backend", chosen.b.Name(), "err", err)
			audit(http.StatusBadGateway)
			writeError(w, http.StatusBadGateway, "api_error", "backend_error", "the backend did not answer; see the modelmux log")
		}
		return
	}
	defer resp.Body.Close()
	resp.Body = releaseOnClose{ReadCloser: resp.Body, release: release}

	if resp.StatusCode != http.StatusOK {
		audit(resp.StatusCode)
	}

	ct := sanitizeHeader(resp.Header.Get("Content-Type"))
	if ct == "" {
		ct = "application/json"
	}
	w.Header().Set("X-Modelmux-Backend", sanitizeHeader(chosen.b.Name()))
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	// A stream is streamed because the client asked, or because the backend
	// answered with events anyway: holding events until the end would turn a
	// stream into one slow response.
	if req.Stream || strings.HasPrefix(ct, "text/event-stream") {
		sniffer := newSSEUsageSniffer(resp.Body)
		streamThrough(w, sniffer)
		usage = sniffer.usage
		if resp.StatusCode == http.StatusOK {
			audit(http.StatusOK)
		}
		return
	}
	usage = s.forwardUsage(w, resp.Body)
	if resp.StatusCode == http.StatusOK {
		audit(http.StatusOK)
	}
}

// candidatesError answers a failed chatCandidates with the messages the chat
// route gives, so a client meets the same refusal whichever /v1 route it used.
func (s *Server) candidatesError(w http.ResponseWriter, r *http.Request, requested string, started time.Time, err error) {
	switch {
	case errors.Is(err, errModelDisabled):
		writeError(w, http.StatusForbidden, "permission_error", "model_disabled", "model "+requested+" is disabled on this gateway")
	case errors.Is(err, backend.ErrUnknownModel):
		writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+requested)
	case errors.Is(err, errKeyScope):
		writeError(w, http.StatusForbidden, "permission_error", "key_scope", "this key may not reach the backend that serves "+requested)
	case errors.Is(err, errModelScope):
		writeError(w, http.StatusForbidden, "permission_error", "key_scope", "this key may not reach model "+requested)
	case errors.Is(err, errDailyLimit):
		writeError(w, http.StatusTooManyRequests, "rate_limit_error", "daily_limit", "this key has used its daily requests to remote backends")
	case errors.Is(err, errPaused):
		s.writePaused(w, r, requested, started)
	default:
		slog.Warn("resolve failed", "model", requested, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
	}
}

// upstream relays a raw request to one backend's own server: llama.cpp's
// /slots and /props, Ollama's /api/ps, a node's own routes. Nothing is
// translated, which is the point — it is what an operator uses to see what the
// backend says when the hub's answer is not enough.
//
// It never starts a model. A llama.cpp model is reported at its configured port
// whether or not it is running, so asking for a stopped one is a connection
// refused, answered with a 502 that says so.
func (s *Server) upstream(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("backend")
	var target backend.Backend
	for _, b := range s.backendList() {
		if b.Name() == name {
			target = b
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "invalid_request_error", "unknown_backend", "no backend is named "+name)
		return
	}
	up, ok := target.(backend.Upstreamer)
	if !ok {
		writeError(w, http.StatusNotImplemented, "api_error", "not_supported", name+" has no base URL to forward to")
		return
	}

	rel := r.PathValue("path")
	if strings.HasPrefix(rel, "/") {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_path", "the path is relative to the backend and may not start with /")
		return
	}
	rel = path.Clean(rel)
	if rel == "." {
		rel = ""
	}
	// After Clean, every climb out of the base sits at the front; anything
	// further in was resolved away by Clean itself.
	if rel == ".." || strings.HasPrefix(rel, "../") {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_path", "the path may not climb out of the backend")
		return
	}

	base, ok := up.UpstreamBase("")
	tail := rel
	if !ok {
		// A llama.cpp backend has one port per model, so the model id is the
		// first segment: /upstream/gpu/qwen3-14b-q4/slots.
		id, rest, _ := strings.Cut(rel, "/")
		if base, ok = up.UpstreamBase(id); ok {
			tail = rest
		}
	}
	if !ok {
		writeError(w, http.StatusNotImplemented, "api_error", "not_supported", "no base URL for "+name+": name one of its models in the path, /upstream/"+name+"/<model>/<path>")
		return
	}

	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		writeError(w, http.StatusInternalServerError, "api_error", "bad_base_url", name+" has no usable base URL")
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		slog.Warn("upstream failed", "backend", name, "path", tail, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", name+" did not answer at "+base+"; a llama.cpp model is reachable only while it is loaded")
	}

	// The credential that admitted this request is the hub's own: it must not
	// reach a backend whose log, or whose operator, would then hold the admin
	// key of this hub. A cookie and a provider key are the same leak. Every
	// other header the caller sent still relays, because watching them is what
	// this proxy is for.
	for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization", "X-Api-Key"} {
		r.Header.Del(h)
	}

	// The path the proxy joins onto the base is the relative one, already
	// cleaned; the query string is the caller's and stays.
	r.URL.Path = "/" + tail
	r.URL.RawPath = ""
	proxy.ServeHTTP(w, r)
}

// unload stops a loaded model's process now, instead of waiting for its idle
// timeout: the operator's answer to a machine that needs the memory back.
//
// The id is resolved through its aliases first, so an operator who knows a
// model by a short name does not have to look up its canonical id. An operator
// unload is a decision rather than a hint: a request in flight on that model is
// stopped anyway and its caller sees the proxy error.
func (s *Server) unload(w http.ResponseWriter, r *http.Request) {
	requested := r.PathValue("id")
	if !config.ValidModelID(requested) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return
	}
	model := s.alias(requested)
	b, err := s.resolve(r.Context(), model)
	if err != nil {
		if errors.Is(err, backend.ErrUnknownModel) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+requested)
			return
		}
		slog.Warn("unload resolve failed", "model", requested, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
		return
	}
	u, ok := b.(backend.Unloader)
	if !ok {
		writeError(w, http.StatusNotImplemented, "api_error", "not_supported", b.Name()+" does not unload models: it does not own their processes")
		return
	}
	if err := u.Unload(model); err != nil {
		switch {
		case errors.Is(err, backend.ErrUnsupported):
			writeError(w, http.StatusNotImplemented, "api_error", "not_supported", b.Name()+" does not unload models: it does not own their processes")
		case errors.Is(err, backend.ErrUnknownModel):
			writeError(w, http.StatusNotFound, "invalid_request_error", "not_loaded", b.Name()+" has no loaded process for "+model)
		default:
			slog.Warn("unload failed", "model", model, "backend", b.Name(), "err", err)
			writeError(w, http.StatusBadGateway, "api_error", "backend_error", "the model could not be stopped; see the modelmux log")
		}
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]string{"unloaded": model})
}
