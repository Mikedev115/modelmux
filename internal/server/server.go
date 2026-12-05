// Package server is the HTTP surface: OpenAI-shaped routes for clients, and
// one state route for the machine's owner.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// maxRequestBody bounds a chat body before the handler parses it; a var so a
// test can prove the refusal without allocating 64 MiB.
var maxRequestBody int64 = 64 << 20

const maxResponseBody = 32 << 20

// Server routes requests to the backend that serves the requested model.
type Server struct {
	backends []backend.Backend
	routes   []config.Route
	keys     []keyEntry
	guard    *failureGuard
	version  string
	started  time.Time

	// mu guards backends: a write from the page swaps the list while requests
	// are still reading it. The slice is replaced, never mutated, so a reader
	// that took it under RLock keeps a consistent list.
	mu sync.RWMutex
	// cfgMu serialises configuration writes and guards cfg and cfgPath.
	cfgMu   sync.Mutex
	cfg     *config.Config
	cfgPath string

	// reported holds the conflicts already written to the log: a client
	// polls /v1/models, and the same warning every few seconds is noise.
	conflictMu sync.Mutex
	reported   map[string]bool
}

// Key is one credential a client may present. Scope limits which backends it
// may reach; empty means local only, which is the safe default on a machine
// that also holds cloud keys.
type Key struct {
	Name  string
	Token string
	Scope []string
	// RPM caps this key at that many chat requests a minute; zero is no
	// cap.
	RPM int
	// DailyRequests caps what this key may send to backends off this
	// machine in one day; zero is no cap.
	DailyRequests int
	// Admin lets this key change hub.json from the page. It is not a
	// reach: scope still says which backends the key may send to.
	Admin bool
}

// readPerMinute is the ceiling on read routes (state, models) for one key.
// It is generous on purpose: the web UI polls the state every three seconds,
// so a low figure here would lock the page out of its own hub.
var readPerMinute = 240

// keyEntry is a key with the buckets it spends from: one for chat and one for
// reads, so a page polling state cannot use up what a request needs.
type keyEntry struct {
	k     Key
	limit *limiter
	read  *limiter
	day   *dayCount
}

// New builds the server. An empty token means the hub is reachable only from
// this machine (main refuses to start otherwise).
func New(backends []backend.Backend, token, version string) *Server {
	s := &Server{
		backends: backends,
		version:  version,
		started:  time.Now(),
		reported: map[string]bool{},
		guard:    newFailureGuard(authFailLimit, authFailWindow),
	}
	if token != "" {
		// The token from token_env is this machine's own, so it may edit the
		// hub; a named key has to say admin in its scope.
		s.keys = []keyEntry{{k: Key{Name: "default", Token: token, Admin: true}, read: newLimiter(readPerMinute)}}
	}
	return s
}

// SetKeys adds named keys beside the single token from New, which keeps
// working as a key named "default" limited to local backends.
func (s *Server) SetKeys(keys []Key) {
	for _, k := range keys {
		s.keys = append(s.keys, keyEntry{k: k, limit: newLimiter(k.RPM), read: newLimiter(readPerMinute), day: newDayCount(k.DailyRequests)})
	}
}

// entryFrom is the key that admitted this request, with its bucket.
func entryFrom(ctx context.Context) (keyEntry, bool) {
	e, ok := ctx.Value(keyCtx{}).(keyEntry)
	return e, ok
}

// allows reports whether this key may reach b.
func (k Key) allows(b backend.Backend) bool {
	if len(k.Scope) == 0 {
		return !backend.IsRemote(b)
	}
	for _, scope := range k.Scope {
		switch scope {
		case b.Name():
			return true
		case "local":
			if !backend.IsRemote(b) {
				return true
			}
		case "remote":
			if backend.IsRemote(b) {
				return true
			}
		case "admin":
			// The admin scope names no backend: it is the permission to
			// edit the hub, checked where a write happens.
			continue
		}
	}
	return false
}

// backendList is the backends as they are right now, taken under the lock. A
// configuration write swaps the slice, so a caller works from one snapshot
// rather than reading the field again mid-request.
func (s *Server) backendList() []backend.Backend {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.backends
}

// SetRoutes installs the route table. Without one the hub serves every model
// its backends report, resolved by id, which is what it did before routes.
func (s *Server) SetRoutes(routes []config.Route) {
	s.routes = routes
}

// route finds the route that names model, if any.
func (s *Server) route(model string) (config.Route, bool) {
	for _, r := range s.routes {
		if r.Model == model {
			return r, true
		}
	}
	return config.Route{}, false
}

// routeOn reports whether this model's route may move to its next candidate
// on trigger. No route, or a route with an empty on, means never.
func (s *Server) routeOn(model, trigger string) bool {
	r, ok := s.route(model)
	if !ok {
		return false
	}
	for _, t := range r.On {
		if t == trigger {
			return true
		}
	}
	return false
}

// Handler is the whole route table.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/models", s.auth(s.models))
	mux.HandleFunc("GET /hub/v1/state", s.auth(s.state))
	mux.HandleFunc("POST /v1/chat/completions", s.auth(s.chat))
	mux.HandleFunc("GET /hub/v1/config", s.auth(s.adminOnly(s.configGet)))
	mux.HandleFunc("POST /hub/v1/backends", s.auth(s.adminOnly(s.backendSave)))
	mux.HandleFunc("DELETE /hub/v1/backends/{kind}/{name}", s.auth(s.adminOnly(s.backendDelete)))
	mux.HandleFunc("POST /hub/v1/backends/test", s.auth(s.adminOnly(s.backendTest)))
	mux.Handle("GET /ui/", http.StripPrefix("/ui/", uiAssetsHandler()))
	mux.HandleFunc("GET /", s.uiPage)
	return mux
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// auth admits the request under the key it presents. Every key is compared in
// constant time, and the refusal says nothing about which part was wrong, so
// a caller learns only that it is not admitted.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(s.keys) == 0 {
			next(w, r)
			return
		}
		addr := clientAddr(r)
		if wait := s.guard.blocked(addr); wait > 0 {
			w.Header().Set("Retry-After", retryAfter(wait))
			writeError(w, http.StatusTooManyRequests, "rate_limit_error", "too_many_failures", "too many wrong keys from this address; try again shortly")
			return
		}
		entry, ok := s.keyFor(bearer(r))
		if !ok {
			slog.Warn("auth refused", "ip", addr, "reason", "invalid_token")
			s.guard.fail(addr)
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "authentication_error", "invalid_token", "missing or invalid bearer token")
			return
		}
		s.guard.succeed(addr)
		bucket := entry.limit
		if r.Method == http.MethodGet {
			bucket = entry.read
		}
		if bucket != nil {
			if wait := bucket.take(); wait > 0 {
				w.Header().Set("Retry-After", retryAfter(wait))
				writeError(w, http.StatusTooManyRequests, "rate_limit_error", "rate_limited", "this key is over its requests a minute; retry shortly")
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), keyCtx{}, entry)))
	}
}

type keyCtx struct{}

// retryAfter is the header a refused caller reads: whole seconds, never zero.
func retryAfter(d time.Duration) string {
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return strconv.Itoa(secs)
}

func bearer(r *http.Request) string {
	got := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(got) <= len(prefix) || !strings.EqualFold(got[:len(prefix)], prefix) {
		return ""
	}
	return got[len(prefix):]
}

func (s *Server) keyFor(token string) (keyEntry, bool) {
	if token == "" {
		return keyEntry{}, false
	}
	for _, e := range s.keys {
		if subtle.ConstantTimeCompare([]byte(token), []byte(e.k.Token)) == 1 {
			return e, true
		}
	}
	return keyEntry{}, false
}

func keyFrom(ctx context.Context) (Key, bool) {
	e, ok := entryFrom(ctx)
	return e.k, ok
}

// visible drops the models this key may not reach: a client is not shown a
// model it would be refused.
func (s *Server) visible(r *http.Request, list []backend.ModelInfo) []backend.ModelInfo {
	k, ok := keyFrom(r.Context())
	if !ok {
		return list
	}
	out := list[:0]
	for _, m := range list {
		for _, b := range s.backendList() {
			if b.Name() == m.Backend && k.allows(b) {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

type modelEntry struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	list, _, errs := s.allModels(r.Context())
	for _, err := range errs {
		slog.Warn("models: backend failed", "err", err)
	}
	if n := len(s.backendList()); len(errs) == n && n > 0 {
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "no backend could be listed; see the modelmux log")
		return
	}
	list = s.visible(r, list)
	out := struct {
		Object string       `json:"object"`
		Data   []modelEntry `json:"data"`
	}{Object: "list", Data: make([]modelEntry, 0, len(list))}
	for _, m := range list {
		out.Data = append(out.Data, modelEntry{ID: m.ID, Object: "model", OwnedBy: m.Backend})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(out)
}

type machineInfo struct {
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_s"`
}

// backendState is one backend as the owner's route sees it: the name, and
// the memory it holds when it declares a ceiling.
type backendState struct {
	Name     string `json:"name"`
	Remote   bool   `json:"remote"`
	BudgetMB int    `json:"budget_mb,omitempty"`
	UsedMB   int    `json:"used_mb,omitempty"`
}

type modelState struct {
	ID string `json:"id"`
	// Remote says the facts cannot be checked from here: the backend that
	// reported them lives on another machine.
	Remote        bool   `json:"remote,omitempty"`
	Backend       string `json:"backend"`
	ContextLength int    `json:"context_length,omitempty"`
	Quant         string `json:"quant,omitempty"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	Loaded        bool   `json:"loaded"`
}

// state is the one route Aetox reads to fill in facts it would otherwise ask
// the user for. It carries no token, no path and no secret: model ids, counts
// and sizes only.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	list, conflicts, errs := s.allModels(r.Context())
	for _, err := range errs {
		slog.Warn("state: backend failed", "err", err)
	}
	hostname, _ := os.Hostname()
	bl := s.backendList()
	backends := make([]backendState, 0, len(bl))
	for _, b := range bl {
		bs := backendState{Name: b.Name(), Remote: backend.IsRemote(b)}
		if bud, ok := b.(backend.Budgeter); ok {
			bs.UsedMB, bs.BudgetMB = bud.Budget()
		}
		backends = append(backends, bs)
	}
	out := struct {
		Machine   machineInfo     `json:"machine"`
		Models    []modelState    `json:"models"`
		Backends  []backendState  `json:"backends,omitempty"`
		Routes    []config.Route  `json:"routes,omitempty"`
		Conflicts []modelConflict `json:"conflicts,omitempty"`
		// Admin says this caller may edit the hub; the page offers the
		// forms only to them.
		Admin bool `json:"admin,omitempty"`
	}{
		Machine: machineInfo{
			Hostname:      hostname,
			OS:            runtime.GOOS,
			Arch:          runtime.GOARCH,
			Version:       s.version,
			UptimeSeconds: int64(time.Since(s.started).Seconds()),
		},
		Models:    make([]modelState, 0, len(list)),
		Backends:  backends,
		Routes:    s.routes,
		Conflicts: conflicts,
		Admin:     s.isAdmin(r),
	}

	remoteBackend := map[string]bool{}
	for _, b := range bl {
		remoteBackend[b.Name()] = backend.IsRemote(b)
	}
	for _, m := range list {
		ms := modelState{
			ID:            m.ID,
			Backend:       m.Backend,
			Remote:        remoteBackend[m.Backend],
			ContextLength: m.ContextLength,
			Quant:         m.Quant,
			SizeBytes:     m.SizeBytes,
			Loaded:        m.Loaded,
		}
		out.Models = append(out.Models, ms)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	// From here to the last byte, so the audit line answers "how long did
	// that take" including a cold model load.
	started := time.Now()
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
	// The id is a lookup key and a log field; it is checked before either use
	// so no request can shape it into something else.
	if !config.ValidModelID(req.Model) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return
	}

	cands, err := s.chainFor(r.Context(), req.Model)
	if err != nil {
		if errors.Is(err, backend.ErrUnknownModel) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+req.Model)
			return
		}
		slog.Warn("resolve failed", "model", req.Model, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
		return
	}

	if k, ok := keyFrom(r.Context()); ok {
		allowed := make([]candidate, 0, len(cands))
		for _, c := range cands {
			if k.allows(c.b) {
				allowed = append(allowed, c)
			}
		}
		cands = allowed
		if len(cands) == 0 {
			writeError(w, http.StatusForbidden, "permission_error", "key_scope", "this key may not reach the backend that serves "+req.Model)
			return
		}
	}

	// A request that may reach a backend off this machine counts against the
	// key's daily ceiling: the first candidate when it is remote, or a later
	// one when the route is allowed to fall back to it.
	reachesRemote := false
	for i, c := range cands {
		if !backend.IsRemote(c.b) {
			continue
		}
		if i == 0 || s.routeOn(req.Model, "start_failed") || s.routeOn(req.Model, "http_error") {
			reachesRemote = true
			break
		}
	}
	if reachesRemote {
		if e, ok := entryFrom(r.Context()); ok && e.day != nil && !e.day.take() {
			writeError(w, http.StatusTooManyRequests, "rate_limit_error", "daily_limit", "this key has used its daily requests to remote backends")
			return
		}
	}

	resp, chosen, skipped, err := s.openChat(r, req.Model, cands, body)
	if err != nil {
		if errors.Is(err, backend.ErrNoBudget) {
			writeError(w, http.StatusServiceUnavailable, "api_error", "insufficient_memory", "the model does not fit in this backend's memory budget; see the modelmux log")
			return
		}
		if errors.Is(err, backend.ErrUnsupported) {
			writeError(w, http.StatusBadRequest, "invalid_request_error", "unsupported", err.Error())
			return
		}
		slog.Warn("chat failed", "model", req.Model, "skipped", skipped, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_error", "the backend did not answer; see the modelmux log")
		return
	}
	defer resp.Body.Close()

	// One line per request, for whoever has to answer "who called what":
	// the key by name, never its value, and no prompt text.
	keyName := "open"
	if e, ok := entryFrom(r.Context()); ok {
		keyName = e.k.Name
	}
	status := resp.StatusCode
	defer func() {
		slog.Info("request",
			"key", keyName,
			"model", req.Model,
			"served_as", chosen.id,
			"backend", chosen.b.Name(),
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"req_bytes", len(body))
	}()

	if len(skipped) > 0 {
		slog.Info("route fell back", "model", req.Model, "chosen", chosen.id, "backend", chosen.b.Name(), "skipped", skipped)
	}
	// Which backend answered: a caller can tell a route's first choice from
	// its fallback without reading this machine's log.
	w.Header().Set("X-Modelmux-Backend", sanitizeHeader(chosen.b.Name()))

	if ct := sanitizeHeader(resp.Header.Get("Content-Type")); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
		return
	}

	w.WriteHeader(http.StatusOK)
	if req.Stream {
		streamThrough(w, resp.Body)
		return
	}
	s.forward(w, resp.Body)
}

// forward copies a non-streaming answer in one piece.
//
// tok_per_sec is deliberately not reported: the only span this layer can
// time is the whole request, which includes the model's load and prefill,
// and a rate mixing load with decode is a number nobody can act on. It goes
// back in when a backend reports its own generation timing.
func (s *Server) forward(w http.ResponseWriter, body io.Reader) {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBody))
	if err != nil {
		// The status line is already out; the client gets a short body and
		// the reason goes to the log.
		slog.Warn("read response failed", "err", err)
		return
	}
	_, _ = w.Write(data)
}

// streamThrough copies server-sent events as they arrive instead of waiting
// for the whole answer.
func streamThrough(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// candidate is one backend and the id it knows the model by.
type candidate struct {
	id string
	b  backend.Backend
}

// chainFor is what a request for model will try, in order. A route names its
// candidates outright; without one the model id is resolved the way it always
// was, to the first backend that serves it.
func (s *Server) chainFor(ctx context.Context, model string) ([]candidate, error) {
	r, ok := s.route(model)
	if !ok {
		b, err := s.resolve(ctx, model)
		if err != nil {
			return nil, err
		}
		return []candidate{{id: model, b: b}}, nil
	}

	out := make([]candidate, 0, len(r.Chain))
	var firstErr error
	for _, id := range r.Chain {
		b, err := s.resolve(ctx, id)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", id, err)
			}
			continue
		}
		out = append(out, candidate{id: id, b: b})
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, backend.ErrUnknownModel
	}
	return out, nil
}

// openChat tries the candidates in order and stops at the first that answers.
// Moving on happens only where the route says it may, and only before a byte
// has been written: once a backend starts answering, the choice is final,
// because two models' tokens in one stream are not the answer asked for.
func (s *Server) openChat(r *http.Request, model string, cands []candidate, payload []byte) (*http.Response, candidate, []string, error) {
	var skipped []string
	var lastErr error
	for i, c := range cands {
		body := payload
		if c.id != model {
			body = backend.RenameModel(payload, c.id)
		}
		resp, err := c.b.OpenChat(r.Context(), c.id, body)
		last := i == len(cands)-1
		if err != nil {
			lastErr = err
			if errors.Is(err, backend.ErrNoBudget) || errors.Is(err, backend.ErrUnsupported) {
				return nil, c, skipped, err
			}
			if last || !s.routeOn(model, "start_failed") {
				return nil, c, skipped, err
			}
			skipped = append(skipped, c.id+": "+err.Error())
			continue
		}
		if resp.StatusCode != http.StatusOK && !last && s.routeOn(model, "http_error") {
			skipped = append(skipped, c.id+": "+resp.Status)
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("%s answered %s", c.id, resp.Status)
			continue
		}
		return resp, c, skipped, nil
	}
	if lastErr == nil {
		lastErr = backend.ErrUnknownModel
	}
	return nil, candidate{}, skipped, lastErr
}

func (s *Server) resolve(ctx context.Context, id string) (backend.Backend, error) {
	var firstErr error
	for _, b := range s.backendList() {
		ok, err := b.Has(ctx, id)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", b.Name(), err)
			}
			continue
		}
		if ok {
			return b, nil
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, backend.ErrUnknownModel
}

// modelConflict is one id two backends both claim: the first backend keeps
// it and the second's copy never reaches a client.
type modelConflict struct {
	ID      string `json:"id"`
	Kept    string `json:"kept"`
	Dropped string `json:"dropped"`
}

// allModels asks every backend, keeping the ones that answered and the errors
// of the ones that did not, so a single dead server does not blank the list.
//
// An id two backends both claim is the one thing this list cannot show. It is
// reported instead of swallowed: a model that never appears looks like a typo
// in the client, and with a node serving the same GGUF as this machine it is
// the first thing a second machine produces.
func (s *Server) allModels(ctx context.Context) ([]backend.ModelInfo, []modelConflict, []error) {
	var out []backend.ModelInfo
	var conflicts []modelConflict
	var errs []error
	seen := map[string]string{}
	for _, b := range s.backendList() {
		list, err := b.Models(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.Name(), err))
			continue
		}
		for _, m := range list {
			if kept, ok := seen[m.ID]; ok {
				c := modelConflict{ID: m.ID, Kept: kept, Dropped: b.Name()}
				conflicts = append(conflicts, c)
				s.reportConflict(c)
				continue
			}
			seen[m.ID] = b.Name()
			out = append(out, m)
		}
	}
	return out, conflicts, errs
}

// reportConflict writes each conflict to the log once, not once per poll.
func (s *Server) reportConflict(c modelConflict) {
	key := c.ID + "\x00" + c.Kept + "\x00" + c.Dropped
	s.conflictMu.Lock()
	seen := s.reported[key]
	s.reported[key] = true
	s.conflictMu.Unlock()
	if !seen {
		slog.Warn("model id is served by two backends; the first keeps it", "model", c.ID, "kept", c.Kept, "dropped", c.Dropped)
	}
}

// sanitizeHeader drops CR and LF from a value a backend supplied before it
// becomes a response header on our side.
func sanitizeHeader(v string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(v)
}

func writeError(w http.ResponseWriter, status int, typ, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    typ,
			"code":    code,
		},
	})
}
