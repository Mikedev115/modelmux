// Package server is the HTTP surface: OpenAI-shaped routes for clients, and
// one state route for the machine's owner.
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// maxRequestBody bounds a chat body before the handler parses it; a var so a
// test can prove the refusal without allocating 64 MiB.
var maxRequestBody int64 = 64 << 20

// maxResponseBody bounds a non-stream answer; a var so a test can prove the
// current truncation without allocating 32 MiB (the limit is pending an owner
// decision).
var maxResponseBody int64 = 32 << 20

// Server routes requests to the backend that serves the requested model.
type Server struct {
	backends []backend.Backend
	routes   []config.Route
	keys     []keyEntry
	guard    *failureGuard
	version  string
	started  time.Time
	// paused is the operator's maintenance switch. It is read by every
	// model-dispatched request, so it is atomic rather than taken under mu.
	paused atomic.Bool
	// globalInflight counts active requests across all models for gateway.max_concurrent.
	globalInflight atomic.Int64
	// defaultToken keeps the env-based default token so live key reloads retain it.
	defaultToken string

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

	// gate is the per-model admission every chat and embedding goes through.
	gate        *gate
	cooldown    *cooldownTable
	modelLimits *modelLimiter
	metrics     *metrics
	analytics   *analyticsStore
	inflight    *inflightRegistry

	// clock reads the time the state snapshot reports. The events stream
	// decides whether to send by comparing snapshots, so a test holds this
	// still: a live time.Since would move the uptime across a second boundary
	// and make an unchanged hub look like a changed one.
	clock func() time.Time
	// logs is this server's ring for /hub/v1/logs. Nil reads the process ring
	// CaptureLogs installed; a test points it at its own.
	logs *logRing
}

// Key is one credential a client may present. Scope limits which backends it
// may reach; empty means local only, which is the safe default on a machine
// that also holds cloud keys.
type Key struct {
	Name      string
	Token     string
	TokenHash string
	Revoked   bool
	Scope     []string
	// ModelGlobs are the compiled "model:<glob>" grants of Scope, from
	// config.ModelGlobs. Empty means this key reaches every model its backend
	// scope allows, which is what a key did before the grants existed.
	ModelGlobs []config.ModelGlob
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

// SHA256Hex returns the lowercase hex SHA-256 digest of token.
func SHA256Hex(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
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
		backends:    backends,
		version:     version,
		started:     time.Now(),
		reported:    map[string]bool{},
		guard:       newFailureGuard(authFailLimit, authFailWindow),
		gate:        newGate(),
		cooldown:    newCooldownTable(),
		modelLimits: newModelLimiter(),
		metrics:     newMetrics(),
		analytics:   newAnalyticsStore(),
		inflight:    newInflight(),
		clock:       time.Now,
	}
	if token != "" {
		// The token from token_env is this machine's own, so it may edit the
		// hub; a named key has to say admin in its scope.
		s.defaultToken = token
		s.keys = []keyEntry{{k: Key{Name: "default", Token: token, Admin: true}, read: newLimiter(readPerMinute)}}
	}
	return s
}

// SetKeys adds named keys beside the single token from New, which keeps
// working as a key named "default" limited to local backends.
func (s *Server) SetKeys(keys []Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		s.keys = append(s.keys, keyEntry{k: k, limit: newLimiter(k.RPM), read: newLimiter(readPerMinute), day: newDayCount(k.DailyRequests)})
	}
}

func (s *Server) keyList() []keyEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.keys
}

// reloadKeys syncs config-managed generated (hashed) keys and revocation flags
// into s.keys live without restarting. Environment-backed keys are still read
// only at startup so adding a token_env entry cannot lock out the current session.
func (s *Server) reloadKeys(cfg *config.Config) {
	if cfg == nil {
		return
	}
	revokedByName := map[string]bool{}
	for _, k := range cfg.Keys {
		revokedByName[k.Name] = k.Revoked
	}

	s.mu.RLock()
	var keptStartup []keyEntry
	for _, e := range s.keys {
		if e.k.TokenHash == "" {
			if rev, ok := revokedByName[e.k.Name]; ok {
				e.k.Revoked = rev
			}
			keptStartup = append(keptStartup, e)
		}
	}
	s.mu.RUnlock()

	next := make([]keyEntry, 0, len(keptStartup)+len(cfg.Keys))
	next = append(next, keptStartup...)
	for _, k := range cfg.Keys {
		if k.TokenHash == "" {
			continue
		}
		globs := k.Models()
		if len(globs) == 0 && len(k.Scope) > 0 {
			if parsed, err := config.ModelGlobs(k.Scope); err == nil {
				globs = parsed
			}
		}
		next = append(next, keyEntry{
			k: Key{
				Name:          k.Name,
				TokenHash:     k.TokenHash,
				Revoked:       k.Revoked,
				Scope:         append([]string(nil), k.Scope...),
				ModelGlobs:    globs,
				RPM:           k.RPM,
				DailyRequests: k.DailyRequests,
				Admin:         slices.Contains(k.Scope, "admin"),
			},
			limit: newLimiter(k.RPM),
			read:  newLimiter(readPerMinute),
			day:   newDayCount(k.DailyRequests),
		})
	}
	s.mu.Lock()
	s.keys = next
	s.mu.Unlock()
}

// applyLiveConfig syncs runtime components (logger level, analytics retention,
// and generated/revoked API keys) from cfg without requiring a restart.
func (s *Server) applyLiveConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	if cfg.Logging != nil {
		SetLogLevel(cfg.Logging.LevelOrDefault())
		s.analytics.configure(cfg.Logging.TrackUsageEnabled(), cfg.Logging.RetentionDays)
	} else {
		SetLogLevel(config.LogLevelInfo)
		s.analytics.configure(true, 30)
	}
}

func (s *Server) configSnap() *config.Config {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg
}

// authRequired reports whether inbound requests must present a valid API key.
func (s *Server) authRequired() bool {
	cfg := s.configSnap()
	if cfg != nil {
		switch cfg.AuthMode {
		case config.AuthModeNone:
			if config.IsLoopback(cfg.Bind) {
				return false
			}
		case config.AuthModeAPIKey:
			return true
		}
	}
	return len(s.keyList()) > 0
}

// entryFrom is the key that admitted this request, with its bucket.
func entryFrom(ctx context.Context) (keyEntry, bool) {
	e, ok := ctx.Value(keyCtx{}).(keyEntry)
	return e, ok
}

// allows reports whether this key may reach b, by backend scope alone.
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

// allowsModel reports whether this key may reach modelID on backend. A key
// with no model: grant answers true: the grant narrows what the backend scope
// allows and never widens it, so a key that never asked for one keeps exactly
// the reach it had.
//
// The patterns are matched against the fully-qualified routed id — the id
// /v1/models shows and the request names, its backend prefix and all — because
// that is the id a client can read and the one the route hands the backend.
// The backend name takes no part in the match; it is in the signature because
// the decision is always read beside the backend scope, as one call.
func (k Key) allowsModel(_backend, modelID string) bool {
	if len(k.ModelGlobs) == 0 {
		return true
	}
	for _, g := range k.ModelGlobs {
		if g.Match(modelID) {
			return true
		}
	}
	return false
}

// mayReach is the one gate a candidate passes: the backend scope and the model
// grant together. It is a single call rather than two checks at each route so a
// route added later cannot apply half the rule and let a model-granted key
// reach every model on a backend it may use.
func (k Key) mayReach(b backend.Backend, id string) bool {
	return k.allows(b) && k.allowsModel(b.Name(), id)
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

// Handler serves the route table, wrapping each route in the guard its access
// class names. The wrapping happens here and nowhere else, so the table in
// routes.go is the one place a route is declared.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routeTable() {
		switch rt.access {
		case accessPublic:
			mux.HandleFunc(rt.pattern, rt.handler)
		case accessAuth:
			mux.HandleFunc(rt.pattern, s.auth(rt.handler))
		case accessAdmin:
			mux.HandleFunc(rt.pattern, s.auth(s.adminOnly(rt.handler)))
		default:
			// Fail where it is seen. Skipping the route would leave it
			// answering 404, and nobody would look for the missing case.
			panic("server: route " + rt.pattern + " has no known access class")
		}
	}
	return s.corsMiddleware(mux)
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			cfg := s.configSnap()
			if cfg != nil && len(cfg.CORSOrigins) > 0 {
				allowed := ""
				for _, o := range cfg.CORSOrigins {
					o = strings.TrimSpace(o)
					if o == "*" {
						allowed = "*"
						break
					}
					if strings.EqualFold(o, origin) {
						allowed = origin
						break
					}
				}
				if allowed != "" {
					w.Header().Set("Access-Control-Allow-Origin", allowed)
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
					w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version")
					if allowed != "*" {
						w.Header().Add("Vary", "Origin")
					}
					if r.Method == http.MethodOptions {
						w.WriteHeader(http.StatusNoContent)
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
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
		if !s.authRequired() {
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
	if len(got) > len(prefix) && strings.EqualFold(got[:len(prefix)], prefix) {
		return got[len(prefix):]
	}
	// Anthropic SDK / Claude Code clients pass the key in x-api-key instead of
	// Authorization: Bearer. Accepting both keeps one key table for every format.
	if k := strings.TrimSpace(r.Header.Get("x-api-key")); k != "" {
		return k
	}
	return ""
}

func (s *Server) keyFor(token string) (keyEntry, bool) {
	if token == "" {
		return keyEntry{}, false
	}
	var tokenDigest string
	for _, e := range s.keyList() {
		if e.k.Revoked {
			continue
		}
		if e.k.Token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(e.k.Token)) == 1 {
			return e, true
		}
		if e.k.TokenHash != "" {
			if tokenDigest == "" {
				tokenDigest = SHA256Hex(token)
			}
			if subtle.ConstantTimeCompare([]byte(tokenDigest), []byte(e.k.TokenHash)) == 1 {
				return e, true
			}
		}
	}
	return keyEntry{}, false
}

func keyFrom(ctx context.Context) (Key, bool) {
	e, ok := entryFrom(ctx)
	return e.k, ok
}

// visible drops the models this key may not reach: a client is not shown a
// model it would be refused, by backend scope or by a model: grant.
func (s *Server) visible(r *http.Request, list []backend.ModelInfo) []backend.ModelInfo {
	k, ok := keyFrom(r.Context())
	if !ok {
		return list
	}
	out := list[:0]
	for _, m := range list {
		for _, b := range s.backendList() {
			if b.Name() == m.Backend && k.mayReach(b, m.ID) {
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
	// Meta is what hub.json declares for this model; left out when it declares
	// nothing, so a hub that never used the field answers as it always did.
	Meta map[string]string `json:"meta,omitempty"`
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
	declared, prefixes := s.declaredModels()
	out := struct {
		Object string       `json:"object"`
		Data   []modelEntry `json:"data"`
	}{Object: "list", Data: make([]modelEntry, 0, len(list))}
	cfgSnap := s.configSnap()
	for _, m := range list {
		if cfgSnap != nil && cfgSnap.IsModelDisabled(m.ID) {
			continue
		}
		d := declared[strings.TrimPrefix(m.ID, prefixes[m.Backend])]
		if d.hidden {
			// Hidden keeps a model out of the list a client picks from, its
			// aliases with it; every id it has stays callable.
			continue
		}
		out.Data = append(out.Data, modelEntry{ID: m.ID, Object: "model", OwnedBy: m.Backend, Meta: d.meta})
		// An alias is listed as an entry of its own, on the backend that serves
		// the model: a client that picks the alias asks for an id resolution
		// knows, and never has to learn the canonical one. Model order, then
		// alias order, then selectors, so two listings of an unchanged hub read
		// the same.
		seenAlias := map[string]bool{}
		for _, alias := range d.aliases {
			seenAlias[alias] = true
			out.Data = append(out.Data, modelEntry{ID: alias, Object: "model", OwnedBy: m.Backend, Meta: d.meta})
		}
		if cfgSnap != nil {
			for _, alias := range cfgSnap.ModelSettingFor(m.ID).Aliases {
				if !seenAlias[alias] {
					seenAlias[alias] = true
					out.Data = append(out.Data, modelEntry{ID: alias, Object: "model", OwnedBy: m.Backend, Meta: d.meta})
				}
			}
		}
	}
	out.Data = append(out.Data, s.selectorEntries(r)...)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(out)
}

// declaredModel is what hub.json says about one listed id: whether it may be
// advertised, and the further ids that resolve to it.
type declaredModel struct {
	hidden  bool
	aliases []string
	meta    map[string]string
}

// declaredModels maps a model id to what the configuration declares for it,
// and remembers each backend's prefix so a listed id can be cut back to the id
// the file wrote. The id alone is the key, not the backend that serves it: two
// backends listing the same id is a conflict this hub already reports, and the
// operator wrote hidden and aliases against the model, not against one copy.
// A hub started without a configuration file declares nothing, so every model
// is listed under its own id.
func (s *Server) declaredModels() (map[string]declaredModel, map[string]string) {
	s.cfgMu.Lock()
	cfg := s.cfg
	s.cfgMu.Unlock()
	declared := map[string]declaredModel{}
	prefixes := map[string]string{}
	if cfg == nil {
		return declared, prefixes
	}
	for i := range cfg.LlamaCPP {
		l := &cfg.LlamaCPP[i]
		prefixes[l.Name] = l.Prefix
		for j := range l.Models {
			m := &l.Models[j]
			declared[m.ID] = declaredModel{hidden: m.Hidden, aliases: m.Aliases, meta: m.Metadata}
		}
	}
	return declared, prefixes
}

// selectorEntries is every selector this caller could be answered through, as
// a model entry of its own: a client may ask for one, so it is listed, and a
// client that would be refused one is not shown it.
func (s *Server) selectorEntries(r *http.Request) []modelEntry {
	s.cfgMu.Lock()
	cfg := s.cfg
	s.cfgMu.Unlock()
	if cfg == nil {
		return nil
	}
	var out []modelEntry
	for _, name := range cfg.SelectorNames() {
		if !s.selectorReachable(r, cfg.Selectors[name]) {
			continue
		}
		out = append(out, modelEntry{ID: name, Object: "model", OwnedBy: "selector"})
	}
	return out
}

// selectorReachable reports whether this caller may reach at least one of the
// selector's targets under the same rule a listed model follows. A target this
// hub cannot place yet is skipped rather than guessed at: a selector is shown
// for the targets that do resolve.
func (s *Server) selectorReachable(r *http.Request, sel config.Selector) bool {
	k, hasKey := keyFrom(r.Context())
	for _, target := range sel.Targets {
		id := s.alias(target)
		b, err := s.resolve(r.Context(), id)
		if err != nil {
			continue
		}
		if !hasKey || k.mayReach(b, id) {
			return true
		}
	}
	return false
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
	Remote        bool     `json:"remote,omitempty"`
	Backend       string   `json:"backend"`
	ContextLength int      `json:"context_length,omitempty"`
	Quant         string   `json:"quant,omitempty"`
	SizeBytes     int64    `json:"size_bytes,omitempty"`
	Loaded        bool     `json:"loaded"`
	Capabilities  []string `json:"capabilities,omitempty"`
	// Meta is what hub.json declares for this model, so the owner's page can
	// group and label models without a second lookup.
	Meta       map[string]string    `json:"meta,omitempty"`
	Limit      *config.ModelLimit   `json:"limit,omitempty"`
	LimitUsage *modelLimitUsage     `json:"limit_usage,omitempty"`
	Setting    *config.ModelSetting `json:"setting,omitempty"`
	Disabled   bool                 `json:"disabled,omitempty"`
}

// state is the one route Aetox reads to fill in facts it would otherwise ask
// the user for. It carries no token, no path and no secret: model ids, counts
// and sizes only.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	out, err := s.stateSnapshot(r)
	if err != nil {
		slog.Warn("state: backend failed", "err", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(out)
}

// stateBody is the one snapshot shape the state route and the events stream
// share, named so the stream can copy it and clear the live clock before
// fingerprinting.
type stateBody struct {
	Machine   machineInfo     `json:"machine"`
	Models    []modelState    `json:"models"`
	Backends  []backendState  `json:"backends,omitempty"`
	Routes    []config.Route  `json:"routes,omitempty"`
	Conflicts []modelConflict `json:"conflicts,omitempty"`
	// Admin says this caller may edit the hub; the page offers the
	// forms only to them.
	Admin bool `json:"admin,omitempty"`
	// Paused says the models on this machine are not being served right
	// now; a cloud or node candidate still answers.
	Paused bool `json:"paused"`
	// APIFormat is the gateway's active client-facing export profile ("dual",
	// "openai", or "anthropic"). All backends stay pooled regardless of value.
	APIFormat       string `json:"api_format,omitempty"`
	AuthMode        string `json:"auth_mode,omitempty"`
	EnableOpenAI    bool   `json:"enable_openai"`
	EnableAnthropic bool   `json:"enable_anthropic"`
}

// stateSnapshot is the state body itself, so the state route and the events
// stream answer from one function: a field added here reaches both without a
// second copy that can drift.
//
// The error names the backends that did not answer and is not fatal: their
// models are missing from the list, and the rest of the snapshot is still the
// truth about this machine.
func (s *Server) stateSnapshot(r *http.Request) (stateBody, error) {
	list, conflicts, errs := s.allModels(r.Context())
	// The same rule /v1/models applies: this caller is not shown a model its
	// own key would be refused.
	list = s.visible(r, list)
	declared, prefixes := s.declaredModels()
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
	apiFmt := config.APIFormatDual
	authMode := ""
	enOpenAI := true
	enAnthropic := true
	s.cfgMu.Lock()
	cfgSnap := s.cfg
	if cfgSnap != nil {
		if cfgSnap.APIFormat != "" {
			apiFmt = cfgSnap.APIFormat
		}
		authMode = cfgSnap.AuthMode
		enOpenAI = cfgSnap.OpenAIEnabled()
		enAnthropic = cfgSnap.AnthropicEnabled()
	}
	s.cfgMu.Unlock()
	if authMode == "" {
		if s.authRequired() {
			authMode = config.AuthModeAPIKey
		} else {
			authMode = config.AuthModeNone
		}
	}

	out := stateBody{
		Machine: machineInfo{
			Hostname:      hostname,
			OS:            runtime.GOOS,
			Arch:          runtime.GOARCH,
			Version:       s.version,
			UptimeSeconds: int64(s.clock().Sub(s.started).Seconds()),
		},
		Models:          make([]modelState, 0, len(list)),
		Backends:        backends,
		Routes:          s.routes,
		Conflicts:       conflicts,
		Admin:           s.isAdmin(r),
		Paused:          s.paused.Load(),
		APIFormat:       apiFmt,
		AuthMode:        authMode,
		EnableOpenAI:    enOpenAI,
		EnableAnthropic: enAnthropic,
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
			Capabilities:  m.Capabilities,
		}
		if d, ok := declared[strings.TrimPrefix(m.ID, prefixes[m.Backend])]; ok {
			ms.Meta = d.meta
		}
		if cfgSnap != nil {
			lim := cfgSnap.ModelLimitFor(m.ID)
			if lim.Concurrency == 0 {
				if conc := cfgSnap.LimitFor(m.Backend, m.ID); conc > 0 {
					lim.Concurrency = conc
				}
			}
			if lim.Concurrency > 0 || lim.RPM > 0 || lim.TPM > 0 || lim.DailyTokens > 0 {
				limCopy := lim
				ms.Limit = &limCopy
				u := s.modelLimits.usage(m.ID)
				ms.LimitUsage = &u
			}
			if setting := cfgSnap.ModelSettingFor(m.ID); !setting.IsEmpty() {
				sCopy := setting
				sCopy.Aliases = append([]string(nil), setting.Aliases...)
				ms.Setting = &sCopy
				ms.Disabled = !setting.IsEnabled()
				if setting.MaxContext > 0 {
					ms.ContextLength = setting.MaxContext
				}
			}
		}
		out.Models = append(out.Models, ms)
	}
	return out, errors.Join(errs...)
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	if cfg := s.configSnap(); cfg != nil && !cfg.OpenAIEnabled() {
		writeError(w, http.StatusForbidden, "invalid_request_error", "protocol_disabled", "OpenAI-compatible API endpoint is disabled in gateway settings")
		return
	}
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
	if req.Stream {
		if cfg := s.configSnap(); cfg != nil && cfg.Gateway != nil && !cfg.Gateway.StreamingEnabled() {
			writeError(w, http.StatusBadRequest, "invalid_request_error", "streaming_disabled", "streaming responses are disabled in gateway settings")
			return
		}
	}

	// Routing follows the model a selector or an alias names; the log line,
	// the metric and every message keep the id the client sent.
	model := s.target(r.Context(), req.Model)
	if model != req.Model {
		// The body still names the alias, and a backend asked for the canonical
		// id would also have to be handed it under that name.
		body = backend.RenameModel(body, model)
	}
	body = s.applyModelDefaults(model, body)

	cands, err := s.chatCandidates(r, model, body)
	if err != nil {
		switch {
		case errors.Is(err, errModelDisabled):
			writeError(w, http.StatusForbidden, "permission_error", "model_disabled", "model "+req.Model+" is disabled on this gateway")
		case errors.Is(err, backend.ErrUnknownModel):
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+req.Model)
		case errors.Is(err, errKeyScope):
			writeError(w, http.StatusForbidden, "permission_error", "key_scope", "this key may not reach the backend that serves "+req.Model)
		case errors.Is(err, errModelScope):
			writeError(w, http.StatusForbidden, "permission_error", "key_scope", "this key may not reach model "+req.Model)
		case errors.Is(err, errDailyLimit):
			writeError(w, http.StatusTooManyRequests, "rate_limit_error", "daily_limit", "this key has used its daily requests to remote backends")
		case errors.Is(err, errPaused):
			s.writePaused(w, r, req.Model, started)
		default:
			slog.Warn("resolve failed", "model", req.Model, "err", err)
			writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
		}
		return
	}

	// A streaming client whose first candidate has to load the model would
	// otherwise see a silent socket for the load and the queue wait in front of
	// it. Only a backend that can say it is not ready gets the signal; a loaded
	// model and a plain request take the path below untouched.
	first := cands[0]

	// Registered once the candidates are decided and before the backend call,
	// so the whole wait — a cold load included — is what an operator can see and
	// cancel. done runs at the end of the handler rather than at the answer, so a
	// stream that is still being read is still in flight.
	inflightID, ctx2, done := s.inflight.track(r.Context(), first.id)
	defer done()
	r = r.WithContext(ctx2)

	var sig *loadingSignal
	if req.Stream {
		if rd, ok := first.b.(backend.Readiness); ok && !rd.Ready(first.id) {
			sig = startLoading(w, sanitizeHeader(first.id), sanitizeHeader(first.b.Name()))
		}
	}

	if req.Stream {
		body = ensureIncludeUsage(body)
	}
	resp, chosen, skipped, err := s.openChat(r, model, cands, body)

	// Every byte the client reads from here on goes through the signal's
	// mutex, and this join is what keeps the comments out of the answer: one
	// arriving after the upstream stream began would sit inside it.
	if sig != nil {
		sig.stop()
	}

	// One line per request, for whoever has to answer "who called what":
	// the key by name, never its value, and no prompt text. The status is the
	// one the client was told, which after an early 200 is the frame's rather
	// than the one still on the wire.
	keyName := keyNameFrom(r)
	servedBy := ""
	if chosen.b != nil {
		servedBy = chosen.b.Name()
	}
	var usage tokenUsage
	audit := func(status int) {
		usage.normalize()
		s.metrics.request(req.Model, status)
		if usage.Total > 0 {
			s.modelLimits.recordTokens(req.Model, usage.Total)
			if chosen.id != "" && chosen.id != req.Model {
				s.modelLimits.recordTokens(chosen.id, usage.Total)
			}
		}
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    req.Model,
			Backend:  servedBy,
			Protocol: "openai",
			Status:   status,
			MS:       time.Since(started).Milliseconds(),
			Input:    usage.Input,
			Output:   usage.Output,
			Total:    usage.Total,
			Rejected: status == http.StatusTooManyRequests,
		})
		slog.Info("request",
			"key", keyName,
			"model", req.Model,
			"inflight", inflightID,
			"served_as", chosen.id,
			"backend", servedBy,
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"req_bytes", len(body),
			"in_tokens", usage.Input,
			"out_tokens", usage.Output)
	}

	if err != nil {
		f := failChat(err)
		if sig != nil {
			// The 200 is out, so the failure is an event in the stream; the
			// line reports the status that event carries.
			sig.fail(f.typ, f.code, f.message)
			audit(f.status)
			return
		}
		audit(f.status)
		if f.status == http.StatusTooManyRequests || f.code == "backend_cooling" {
			w.Header().Set("Retry-After", retryAfterErr(err))
		}
		if f.status == http.StatusBadGateway {
			slog.Warn("chat failed", "model", req.Model, "skipped", skipped, "err", err)
		}
		writeError(w, f.status, f.typ, f.code, f.message)
		return
	}
	defer resp.Body.Close()
	defer audit(resp.StatusCode)

	if len(skipped) > 0 {
		slog.Info("route fell back", "model", req.Model, "chosen", chosen.id, "backend", servedBy, "skipped", skipped)
	}
	// Headers only go out before the status line; after an early 200 they are
	// already sent, naming the backend the wait was for.
	if sig == nil {
		// Which backend answered: a caller can tell a route's first choice from
		// its fallback without reading this machine's log.
		w.Header().Set("X-Modelmux-Backend", sanitizeHeader(servedBy))

		if ct := sanitizeHeader(resp.Header.Get("Content-Type")); ct != "" {
			w.Header().Set("Content-Type", ct)
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}

	if resp.StatusCode != http.StatusOK {
		if sig != nil {
			// The upstream status cannot become this response's status any
			// more; it goes into the frame's message so the client still learns
			// what failed. An adapter builds its own response and sets no status
			// text, and "the backend answered" alone says nothing.
			status := resp.Status
			if status == "" {
				status = strconv.Itoa(resp.StatusCode)
			}
			sig.fail("api_error", "backend_error", "the backend answered "+status)
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
		return
	}

	if sig != nil {
		sniffer := newSSEUsageSniffer(resp.Body)
		sig.begin(sniffer)
		usage = sniffer.usage
		return
	}

	w.WriteHeader(http.StatusOK)
	if req.Stream {
		sniffer := newSSEUsageSniffer(resp.Body)
		streamThrough(w, sniffer)
		usage = sniffer.usage
		return
	}
	usage = s.forwardUsage(w, resp.Body)
}

func (s *Server) embeddings(w http.ResponseWriter, r *http.Request) { s.proxyModel(w, r, "embeddings") }
func (s *Server) rerank(w http.ResponseWriter, r *http.Request)     { s.proxyModel(w, r, "rerank") }

// proxyModel is the shape /v1/embeddings and /v1/rerank share: one model, one
// backend, the body forwarded untouched, the upstream status passed back.
// There is no route chain here: an embedding is not a question that a second
// model can answer, so a backend that cannot serve this kind gets 501 rather
// than a fallback that would return a different model's vector.
func (s *Server) proxyModel(w http.ResponseWriter, r *http.Request, kind string) {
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
		Model string `json:"model"`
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
	if cfg := s.configSnap(); cfg != nil && cfg.IsModelDisabled(model) {
		writeError(w, http.StatusForbidden, "permission_error", "model_disabled", "model "+req.Model+" is disabled on this gateway")
		return
	}
	b, err := s.resolve(r.Context(), model)
	if err != nil {
		if errors.Is(err, backend.ErrUnknownModel) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+req.Model)
			return
		}
		slog.Warn(kind+" resolve failed", "model", req.Model, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
		return
	}
	if k, ok := keyFrom(r.Context()); ok && !k.mayReach(b, model) {
		// The same two halves the chat route splits, for the routes with no
		// candidate chain: a backend the key may use is told so when the model
		// is the thing it may not have.
		message := "this key may not reach the backend that serves " + req.Model
		if k.allows(b) {
			message = "this key may not reach model " + req.Model
		}
		writeError(w, http.StatusForbidden, "permission_error", "key_scope", message)
		return
	}
	// The rule the chat routes apply, for the one kind of request that has no
	// route chain: a paused hub serves no model on this machine, and there is
	// nowhere else an embedding could go.
	if s.paused.Load() && !backend.IsRemote(b) {
		s.writePaused(w, r, req.Model, started)
		return
	}
	if backend.IsRemote(b) {
		if e, ok := entryFrom(r.Context()); ok && e.day != nil && !e.day.take() {
			writeError(w, http.StatusTooManyRequests, "rate_limit_error", "daily_limit", "this key has used its daily requests to remote backends")
			return
		}
	}

	keyName := "open"
	if e, ok := entryFrom(r.Context()); ok {
		keyName = e.k.Name
	}
	inflightID := ""
	audit := func(status int) {
		s.metrics.request(req.Model, status)
		slog.Info("request", "key", keyName, "model", req.Model, "kind", kind, "inflight", inflightID, "backend", b.Name(), "status", status, "ms", time.Since(started).Milliseconds(), "req_bytes", len(body))
	}

	// An embedding queued behind a full llama-server is an embedding that
	// times out, so the same cap covers this route.
	release, _, admitted := s.admit(b.Name(), model)
	if !admitted {
		w.Header().Set("Retry-After", "1")
		audit(http.StatusTooManyRequests)
		writeError(w, http.StatusTooManyRequests, "rate_limit_error", "concurrency_limit",
			"model "+req.Model+" is at its concurrency_limit; retry shortly")
		return
	}
	// Idempotent, so this is a safety net rather than a second release.
	defer release()

	id, ctx2, done := s.inflight.track(r.Context(), model)
	inflightID = id
	defer done()

	var resp *http.Response
	switch kind {
	case "embeddings":
		emb, ok := b.(backend.Embedder)
		if !ok {
			audit(http.StatusNotImplemented)
			writeError(w, http.StatusNotImplemented, "api_error", "not_supported", b.Name()+" does not serve embeddings")
			return
		}
		resp, err = emb.Embed(ctx2, model, body)
	default:
		rank, ok := b.(backend.Ranker)
		if !ok {
			audit(http.StatusNotImplemented)
			writeError(w, http.StatusNotImplemented, "api_error", "not_supported", b.Name()+" does not serve rerank")
			return
		}
		resp, err = rank.Rerank(ctx2, model, body)
	}
	if err != nil {
		switch {
		case errors.Is(err, backend.ErrUnsupported):
			audit(http.StatusNotImplemented)
			writeError(w, http.StatusNotImplemented, "api_error", "not_supported", b.Name()+" does not serve "+kind)
		case errors.Is(err, backend.ErrNoBudget):
			audit(http.StatusServiceUnavailable)
			writeError(w, http.StatusServiceUnavailable, "api_error", "insufficient_memory", "the model does not fit in this backend's memory budget; see the modelmux log")
		default:
			slog.Warn(kind+" failed", "model", req.Model, "backend", b.Name(), "err", err)
			audit(http.StatusBadGateway)
			writeError(w, http.StatusBadGateway, "api_error", "backend_error", "the backend did not answer; see the modelmux log")
		}
		return
	}
	defer resp.Body.Close()
	resp.Body = releaseOnClose{ReadCloser: resp.Body, release: release}

	audit(resp.StatusCode)

	w.Header().Set("X-Modelmux-Backend", sanitizeHeader(b.Name()))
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
	s.forward(w, resp.Body)
}

// forward copies a non-streaming answer in one piece.
//
// tok_per_sec is deliberately not reported: the only span this layer can
// time is the whole request, which includes the model's load and prefill,
// and a rate mixing load with decode is a number nobody can act on. It goes
// back in when a backend reports its own generation timing.
func (s *Server) forward(w http.ResponseWriter, body io.Reader) {
	_ = s.forwardUsage(w, body)
}

func (s *Server) forwardUsage(w http.ResponseWriter, body io.Reader) tokenUsage {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBody))
	if err != nil {
		// The status line is already out; the client gets a short body and
		// the reason goes to the log.
		slog.Warn("read response failed", "err", err)
		return tokenUsage{}
	}
	_, _ = w.Write(data)
	return extractJSONUsage(data)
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

// Errors chatCandidates reports as decisions rather than transport failures.
var (
	errKeyScope      = errors.New("key may not reach the backend that serves this model")
	errModelScope    = errors.New("key may not reach this model")
	errDailyLimit    = errors.New("key has used its daily requests to remote backends")
	errModelDisabled = errors.New("model is disabled on this gateway")
)

// applyModelDefaults injects per-model default temperature and max_tokens into
// an OpenAI-shaped request body when the caller omitted them.
func (s *Server) applyModelDefaults(model string, body []byte) []byte {
	cfg := s.configSnap()
	if cfg == nil {
		return body
	}
	ms := cfg.ModelSettingFor(model)
	if ms.Temperature == nil && ms.MaxTokens <= 0 {
		return body
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return body
	}
	changed := false
	if ms.Temperature != nil {
		if _, exists := m["temperature"]; !exists {
			if raw, err := json.Marshal(*ms.Temperature); err == nil {
				m["temperature"] = raw
				changed = true
			}
		}
	}
	if ms.MaxTokens > 0 {
		if _, exists := m["max_tokens"]; !exists {
			if _, exists2 := m["max_completion_tokens"]; !exists2 {
				if raw, err := json.Marshal(ms.MaxTokens); err == nil {
					m["max_tokens"] = raw
					changed = true
				}
			}
		}
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// acquireGlobalSlot enforces gateway.max_concurrent across all active requests.
func (s *Server) acquireGlobalSlot() (func(), int, bool) {
	cfg := s.configSnap()
	if cfg == nil || cfg.Gateway == nil || cfg.Gateway.MaxConcurrent <= 0 {
		return func() {}, 0, true
	}
	cap := cfg.Gateway.MaxConcurrent
	for {
		cur := s.globalInflight.Load()
		if int(cur) >= cap {
			return nil, cap, false
		}
		if s.globalInflight.CompareAndSwap(cur, cur+1) {
			var once sync.Once
			return func() { once.Do(func() { s.globalInflight.Add(-1) }) }, cap, true
		}
	}
}

// target is the id routing and resolution use for the id a client asked for: a
// selector picks one of its targets, an alias names its model, and any other id
// answers itself. The requested id stays the one a log line, a metric and the
// answer report, because that is what the caller can look up in its own code.
func (s *Server) target(ctx context.Context, id string) string {
	sel, ok := s.selector(id)
	if !ok {
		return s.alias(id)
	}
	chosen := s.pickTarget(ctx, sel)
	// One line per request, so an operator can say which model a virtual id
	// answered with and why a second request went elsewhere.
	slog.Info("selector", "selector", id, "chosen", chosen)
	return s.alias(chosen)
}

// selector is the selector this id names, if the configuration declares one.
func (s *Server) selector(id string) (config.Selector, bool) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return config.Selector{}, false
	}
	sel, ok := s.cfg.Selectors[id]
	return sel, ok
}

// pickTarget chooses the model a selector answers with.
//
// A warm selector takes a loaded target first because that request is answered
// now; a target whose backend only says it is ready comes next, because the
// process is up and just the model inside it still has to load; targets[0] last,
// because that answer never depends on what a backend can report this second.
func (s *Server) pickTarget(ctx context.Context, sel config.Selector) string {
	if len(sel.Targets) == 0 {
		// Normalize refuses an empty list; a spec built in code that skipped it
		// resolves to nothing rather than panicking on the index below.
		return ""
	}
	if sel.Strategy != config.SelectorWarm {
		return sel.Targets[0]
	}
	loaded := map[string]bool{}
	list, _, _ := s.allModels(ctx)
	for _, m := range list {
		if m.Loaded {
			loaded[m.ID] = true
		}
	}
	for _, target := range sel.Targets {
		if loaded[s.alias(target)] {
			return target
		}
	}
	for _, target := range sel.Targets {
		id := s.alias(target)
		b, err := s.resolve(ctx, id)
		if err != nil {
			continue
		}
		if rd, ok := b.(backend.Readiness); ok && rd.Ready(id) {
			return target
		}
	}
	return sel.Targets[0]
}

// alias resolves an id a client asked for to the model it names. Routing and
// resolution use the canonical id; the requested id stays the one a log line,
// a metric and the answer report, because that is what the caller can look up
// in its own code. An id that is no alias answers itself.
//
// A llama.cpp model behind a namespace is known to its backend as
// prefix+id: the configured id and every alias of it are qualified here, so
// resolution sees the id the wrapped backend actually serves. An id already
// qualified, or served by a backend without a prefix, is left alone.
func (s *Server) alias(id string) string {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return id
	}
	canonical := id
	if resolved, ok := s.cfg.AliasOf(id); ok {
		canonical = resolved
	}
	for i := range s.cfg.LlamaCPP {
		l := &s.cfg.LlamaCPP[i]
		if l.Prefix == "" {
			continue
		}
		for j := range l.Models {
			if l.Models[j].ID == canonical {
				return l.Prefix + canonical
			}
		}
	}
	return canonical
}

// chatCandidates resolves a model and applies the caller's reach before a byte
// is sent: the key's scope, and the daily ceiling for a request that may leave
// this machine. The OpenAI route and the Ollama one both come through here, so
// a key cannot reach more through one shape than the other. When the body
// carries an image in its trailing user turn, the chain is narrowed to the
// candidates whose backend declares vision.
func (s *Server) chatCandidates(r *http.Request, model string, body []byte) ([]candidate, error) {
	if cfg := s.configSnap(); cfg != nil && cfg.IsModelDisabled(model) {
		return nil, errModelDisabled
	}
	cands, err := s.chainFor(r.Context(), model)
	if err != nil {
		return nil, err
	}
	if k, ok := keyFrom(r.Context()); ok {
		allowed := make([]candidate, 0, len(cands))
		for _, c := range cands {
			if k.mayReach(c.b, c.id) {
				allowed = append(allowed, c)
			}
		}
		if len(allowed) == 0 {
			return nil, scopeRefusal(k, cands)
		}
		cands = allowed
	}
	// Pause is maintenance for the backends on this machine only. A cloud or
	// node candidate keeps answering: a paused hub must not silently spend
	// money, and it must not refuse a backup the operator declared. Only a
	// chain with nothing left on it is refused.
	if s.paused.Load() {
		awake := make([]candidate, 0, len(cands))
		for _, c := range cands {
			if backend.IsRemote(c.b) {
				awake = append(awake, c)
			}
		}
		if len(awake) == 0 {
			return nil, errPaused
		}
		cands = awake
	}
	reachesRemote := false
	for i, c := range cands {
		if !backend.IsRemote(c.b) {
			continue
		}
		if i == 0 || s.routeOn(model, "start_failed") || s.routeOn(model, "http_error") {
			reachesRemote = true
			break
		}
	}
	if reachesRemote {
		if e, ok := entryFrom(r.Context()); ok && e.day != nil && !e.day.take() {
			return nil, errDailyLimit
		}
	}
	cands = filterByCapability(r.Context(), cands, requiredCapabilities(body))
	return cands, nil
}

// scopeRefusal says which half of a key's reach said no: a backend the key may
// use but a model it may not is told so, instead of being sent looking for a
// backend that was never the problem.
func scopeRefusal(k Key, cands []candidate) error {
	for _, c := range cands {
		if k.allows(c.b) {
			return errModelScope
		}
	}
	return errKeyScope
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
		id := s.alias(model)
		cfg := s.configSnap()
		if cfg != nil && cfg.Gateway != nil && cfg.Gateway.Policy() == config.FallbackLocalOnly {
			var localCands []candidate
			var firstRemote *candidate
			var firstErr error
			for _, b := range s.backendList() {
				has, err := b.Has(ctx, id)
				if err != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("%s: %w", b.Name(), err)
					}
					continue
				}
				if !has {
					continue
				}
				if !backend.IsRemote(b) {
					localCands = append(localCands, candidate{id: id, b: b})
				} else if firstRemote == nil {
					c := candidate{id: id, b: b}
					firstRemote = &c
				}
			}
			if len(localCands) > 0 {
				return localCands, nil
			}
			if firstRemote != nil {
				return []candidate{*firstRemote}, nil
			}
			if firstErr != nil {
				return nil, firstErr
			}
			return nil, backend.ErrUnknownModel
		}
		b, err := s.resolve(ctx, id)
		if err != nil {
			return nil, err
		}
		return []candidate{{id: id, b: b}}, nil
	}

	out := make([]candidate, 0, len(r.Chain))
	var firstErr error
	for _, candidateID := range r.Chain {
		id := s.alias(candidateID)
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

// prefixedBody replays the bytes read to classify an upstream failure before
// the rest of the body, and closes the original body with it.
type prefixedBody struct {
	io.Reader
	io.Closer
}

// openChat tries the candidates in order and stops at the first that answers.
// Moving on happens only where the route says it may, and only before a byte
// has been written: once a backend starts answering, the choice is final,
// because two models' tokens in one stream are not the answer asked for.
func (s *Server) openChat(r *http.Request, model string, cands []candidate, payload []byte) (*http.Response, candidate, []string, error) {
	cfg := s.configSnap()
	mode := config.TokenSaverLossless
	if cfg != nil && cfg.Gateway != nil {
		mode = cfg.Gateway.TokenSaverMode()
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Modelmux-Token-Saver")), "off") {
		mode = config.TokenSaverOff
	}
	payload = applyTokenSaver(mode, payload)
	var payloadShape struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(payload, &payloadShape)
	streaming := payloadShape.Stream
	reqTimeout := time.Duration(0)
	maxRetries := 0
	fallbackPolicy := config.FallbackExplicit
	if cfg != nil && cfg.Gateway != nil {
		reqTimeout = cfg.Gateway.Timeout()
		maxRetries = cfg.Gateway.MaxRetries
		fallbackPolicy = cfg.Gateway.Policy()
	}

	var skipped []string
	var shortestCooling time.Duration
	ready := make([]candidate, 0, len(cands))
	for _, c := range cands {
		cooling, wait := s.cooldown.cooling(gateKey(c.b.Name(), c.id))
		if cooling {
			skipped = append(skipped, fmt.Sprintf("%s: cooling %ds", c.id, coolingRetryAfterSeconds(wait)))
			if shortestCooling == 0 || wait < shortestCooling {
				shortestCooling = wait
			}
			continue
		}
		ready = append(ready, c)
	}
	if len(ready) == 0 {
		return nil, candidate{}, skipped, &coolingError{model: model, retryAfter: shortestCooling}
	}
	cands = ready

	releaseGlobal, globalCap, globalOK := s.acquireGlobalSlot()
	if !globalOK {
		return nil, cands[0], skipped, &concurrencyError{backend: "gateway", model: model, limit: globalCap}
	}
	globalTransferred := false
	defer func() {
		if !globalTransferred {
			releaseGlobal()
		}
	}()

	var lastErr error
	for i, c := range cands {
		body := payload
		if c.id != model {
			body = backend.RenameModel(payload, c.id)
		}
		// Enforce live per-model RPM, TPM and daily token limits before
		// taking a concurrency slot or touching the upstream backend.
		if mlimErr := s.checkModelLimit(c.id); mlimErr != nil {
			return nil, c, skipped, mlimErr
		}
		// A model already at its cap is refused before the call, not after the
		// llama-server has queued it. The refusal is not a fallback trigger: a
		// second candidate chosen for spare capacity would answer from a model
		// the route never sent the request to.
		release, limit, admitted := s.admit(c.b.Name(), c.id)
		if !admitted {
			return nil, c, skipped, &concurrencyError{backend: c.b.Name(), model: c.id, limit: limit}
		}

		var resp *http.Response
		var err error
		var cancelTimeout context.CancelFunc
		for attempt := 0; attempt <= maxRetries; attempt++ {
			callCtx := r.Context()
			if reqTimeout > 0 {
				callCtx, cancelTimeout = context.WithTimeout(callCtx, reqTimeout)
			}
			resp, err = c.b.OpenChat(callCtx, c.id, body)
			if err == nil && resp.StatusCode == http.StatusOK {
				break
			}
			if errors.Is(err, backend.ErrNoBudget) || errors.Is(err, backend.ErrUnsupported) || r.Context().Err() != nil {
				if cancelTimeout != nil {
					cancelTimeout()
					cancelTimeout = nil
				}
				break
			}
			retryable := err != nil || (resp != nil && resp.StatusCode >= 500)
			if attempt < maxRetries && retryable {
				if resp != nil {
					_ = resp.Body.Close()
					resp = nil
				}
				if cancelTimeout != nil {
					cancelTimeout()
					cancelTimeout = nil
				}
				continue
			}
			break
		}

		last := i == len(cands)-1
		allowFallback := func(trigger string) bool {
			if last || fallbackPolicy == config.FallbackFailFast {
				return false
			}
			nextCand := cands[i+1]
			// A request leaves the machine ONLY along an explicit route whose on list includes trigger.
			if backend.IsRemote(nextCand.b) {
				return s.routeOn(model, trigger)
			}
			if fallbackPolicy == config.FallbackLocalOnly {
				return true
			}
			return s.routeOn(model, trigger)
		}

		if err == nil && resp != nil {
			if resp.StatusCode == http.StatusOK {
				empty := peekEmptyChatResponse(resp, streaming)
				if empty && allowFallback("empty_response") {
					skipped = append(skipped, c.id+": empty response")
					_ = resp.Body.Close()
					if cancelTimeout != nil {
						cancelTimeout()
					}
					release()
					lastErr = fmt.Errorf("%s returned an empty response", c.id)
					continue
				}
				if !empty {
					s.cooldown.clear(gateKey(c.b.Name(), c.id))
				}
			} else {
				prefix, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
				original := resp.Body
				resp.Body = prefixedBody{Reader: io.MultiReader(bytes.NewReader(prefix), original), Closer: original}
				class := classifyFailure(resp.StatusCode, string(prefix))
				if class.cool {
					s.cooldown.record(gateKey(c.b.Name(), c.id), class)
				}
			}
		}

		if err != nil {
			if cancelTimeout != nil {
				cancelTimeout()
			}
			release()
			lastErr = err
			if errors.Is(err, backend.ErrNoBudget) || errors.Is(err, backend.ErrUnsupported) {
				return nil, c, skipped, err
			}
			if !allowFallback("start_failed") {
				return nil, c, skipped, err
			}
			skipped = append(skipped, c.id+": "+err.Error())
			continue
		}
		if resp.StatusCode != http.StatusOK && allowFallback("http_error") {
			skipped = append(skipped, c.id+": "+resp.Status)
			_ = resp.Body.Close()
			if cancelTimeout != nil {
				cancelTimeout()
			}
			release()
			lastErr = fmt.Errorf("%s answered %s", c.id, resp.Status)
			continue
		}
		globalTransferred = true
		combinedRelease := func() {
			if cancelTimeout != nil {
				cancelTimeout()
			}
			release()
			releaseGlobal()
		}
		resp.Body = releaseOnClose{ReadCloser: resp.Body, release: combinedRelease}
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

// errorBody is the one shape a refusal from this hub arrives in. src names the
// layer that said no, so a client that also calls the backends directly can
// tell this hub's answer from one of theirs. It is a struct rather than a map
// because the key order is part of the shape a reader sees: src first.
type errorBody struct {
	Src   string       `json:"src"`
	Error errorMessage `json:"error"`
}

type errorMessage struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

func writeError(w http.ResponseWriter, status int, typ, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{
		Src:   "modelmux",
		Error: errorMessage{Message: message, Type: typ, Code: code},
	})
}
