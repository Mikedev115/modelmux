package server

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

const (
	defaultCacheTTL        = 5 * time.Minute
	defaultCacheMaxEntries = 128
	defaultCacheMaxBytes   = int64(8 << 20)
)

// cacheEntry is one stored non-stream JSON answer. It keeps the backend name
// and token usage too so a cache hit reports exactly like the request that
// filled the cache.
type cacheEntry struct {
	key         string
	status      int
	contentType string
	body        []byte
	usage       tokenUsage
	backend     string
	storedAt    time.Time
	expiresAt   time.Time
	elem        *list.Element
}

type modelCache struct {
	cfg        config.ModelCache
	ttl        time.Duration
	maxEntries int
	maxBytes   int64
	order      *list.List
	entries    map[string]*cacheEntry
	bytes      int64
}

// cacheManager holds one LRU response cache per target model id. SetConfigs
// clears a model whenever its effective cache settings change or it is removed,
// so a TTL or size edit cannot keep serving entries the old policy admitted.
type cacheManager struct {
	mu     sync.Mutex
	models map[string]*modelCache
}

func newCacheManager() *cacheManager {
	return &cacheManager{models: map[string]*modelCache{}}
}

func effectiveCache(c config.ModelCache) (ttl time.Duration, maxEntries int, maxBytes int64) {
	ttl = defaultCacheTTL
	if raw := strings.TrimSpace(c.TTL); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			ttl = d
		}
	}
	maxEntries = c.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultCacheMaxEntries
	}
	maxBytes = c.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultCacheMaxBytes
	}
	return ttl, maxEntries, maxBytes
}

func sameCacheConfig(a, b config.ModelCache) bool {
	at, ae, ab := effectiveCache(a)
	bt, be, bb := effectiveCache(b)
	return at == bt && ae == be && ab == bb
}

func newModelCache(c config.ModelCache) *modelCache {
	ttl, maxEntries, maxBytes := effectiveCache(c)
	return &modelCache{
		cfg:        c,
		ttl:        ttl,
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		order:      list.New(),
		entries:    map[string]*cacheEntry{},
	}
}

func (mc *modelCache) removeLocked(e *cacheEntry) {
	delete(mc.entries, e.key)
	if e.elem != nil {
		mc.order.Remove(e.elem)
		e.elem = nil
	}
	mc.bytes -= int64(len(e.body))
	if mc.bytes < 0 {
		mc.bytes = 0
	}
}

// get returns the live entry for key and moves it to the front of the LRU.
// An expired entry is removed and reported as a miss.
func (m *cacheManager) get(target, key string, now time.Time) *cacheEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	mc, ok := m.models[target]
	if !ok {
		return nil
	}
	e, ok := mc.entries[key]
	if !ok {
		return nil
	}
	if !e.expiresAt.After(now) {
		mc.removeLocked(e)
		return nil
	}
	mc.order.MoveToFront(e.elem)
	return e
}

// put stores entry under target/key. Bodies larger than max_bytes are not
// stored, expired entries are dropped, and the LRU is evicted until both the
// entry count and byte caps leave room.
func (m *cacheManager) put(target string, cfg config.ModelCache, entry cacheEntry, now time.Time) {
	size := int64(len(entry.body))
	_, _, maxBytes := effectiveCache(cfg)
	if size > maxBytes {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mc, ok := m.models[target]
	if !ok {
		mc = newModelCache(cfg)
		m.models[target] = mc
	} else if !sameCacheConfig(mc.cfg, cfg) {
		// A direct put with a changed setting is the same invalidation
		// setConfigs performs on a live config edit.
		mc.cfg = cfg
		mc.ttl, mc.maxEntries, mc.maxBytes = effectiveCache(cfg)
		mc.order.Init()
		mc.entries = map[string]*cacheEntry{}
		mc.bytes = 0
	}
	for e := mc.order.Back(); e != nil; {
		prev := e.Prev()
		ce := e.Value.(*cacheEntry)
		if !ce.expiresAt.After(now) {
			mc.removeLocked(ce)
		}
		e = prev
	}
	if old, ok := mc.entries[entry.key]; ok {
		mc.removeLocked(old)
	}
	for len(mc.entries) >= mc.maxEntries || mc.bytes+size > mc.maxBytes {
		back := mc.order.Back()
		if back == nil {
			break
		}
		mc.removeLocked(back.Value.(*cacheEntry))
	}
	entry.storedAt = now
	entry.expiresAt = now.Add(mc.ttl)
	stored := entry
	stored.elem = mc.order.PushFront(&stored)
	mc.entries[stored.key] = &stored
	mc.bytes += size
}

func (m *cacheManager) clearModel(target string) {
	m.mu.Lock()
	delete(m.models, target)
	m.mu.Unlock()
}

func (m *cacheManager) clearAll() {
	m.mu.Lock()
	m.models = map[string]*modelCache{}
	m.mu.Unlock()
}

// setConfigs applies the configured per-model cache map: every model whose
// effective cache settings changed, or which no longer has a cache configured,
// is cleared.
func (m *cacheManager) setConfigs(configs map[string]config.ModelCache) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for target, mc := range m.models {
		next, ok := configs[target]
		if !ok || !sameCacheConfig(mc.cfg, next) {
			delete(m.models, target)
		}
	}
}

// cacheKey canonicalises a request body so whitespace, key order and streaming
// switches do not split the same cached answer into different entries. The
// stream flags are deleted because a cached response is always the complete
// non-stream body.
func cacheKey(target, path string, body []byte) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	delete(obj, "stream")
	delete(obj, "stream_options")
	canonical, err := json.Marshal(obj)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256([]byte(target + "\x00" + path + "\x00" + string(canonical)))
	return hex.EncodeToString(sum[:]), true
}

// lookupModelSetting finds a model's setting under its resolved/qualified id
// first and falls back to the id the client requested, matching how an alias
// or route can be configured on either id.
func lookupModelSetting(cfg *config.Config, qualified, requested string) (config.ModelSetting, bool) {
	if cfg == nil {
		return config.ModelSetting{}, false
	}
	if ms, ok := cfg.ModelSettings[qualified]; ok {
		return ms, true
	}
	if requested != "" && requested != qualified {
		if ms, ok := cfg.ModelSettings[requested]; ok {
			return ms, true
		}
	}
	return config.ModelSetting{}, false
}

func cacheConfigFor(cfg *config.Config, qualified, requested string) (config.ModelCache, bool) {
	if cfg == nil {
		return config.ModelCache{}, false
	}
	if ms, ok := cfg.ModelSettings[qualified]; ok && ms.Cache != nil {
		return *ms.Cache, true
	}
	if requested != "" && requested != qualified {
		if ms, ok := cfg.ModelSettings[requested]; ok && ms.Cache != nil {
			return *ms.Cache, true
		}
	}
	return config.ModelCache{}, false
}

// bodyTemperature reads the request's top-level temperature. absent is true
// when the field is missing or null; ok is false for a non-numeric value.
func bodyTemperature(body []byte) (value float64, present, ok bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return 0, false, false
	}
	raw, exists := m["temperature"]
	if !exists || string(bytes.TrimSpace(raw)) == "null" {
		return 0, false, true
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, true, false
	}
	return value, true, true
}

// chatCacheEligible decides whether a chat request may use the exact-match
// response cache: allowed by the route, non-streaming, no hidden RAG params,
// cache configured for the resolved target (or requested id), and effective
// temperature exactly zero either in the body or as the model's default.
func (s *Server) chatCacheEligible(call chatCall, qualified, requested string, body []byte) (config.ModelCache, bool) {
	if !call.CacheAllowed || call.Stream || call.HiddenParams != nil {
		return config.ModelCache{}, false
	}
	cfg := s.configSnap()
	cacheCfg, ok := cacheConfigFor(cfg, qualified, requested)
	if !ok {
		return config.ModelCache{}, false
	}
	val, present, parsed := bodyTemperature(body)
	if !parsed {
		return config.ModelCache{}, false
	}
	if present {
		if val != 0 {
			return config.ModelCache{}, false
		}
		return cacheCfg, true
	}
	ms, _ := lookupModelSetting(cfg, qualified, requested)
	if ms.Temperature == nil || *ms.Temperature != 0 {
		return config.ModelCache{}, false
	}
	return cacheCfg, true
}

// serveChatCacheHit answers a chat request from the cache after the normal
// model admission and concurrency checks. It records the hit as its own
// analytics event with zero cost and still charges tokens to per-model and
// per-key budgets, so a cache hit is visible but free.
func (s *Server) serveChatCacheHit(w http.ResponseWriter, r *http.Request, call chatCall, first candidate, entry *cacheEntry) {
	keyName := keyNameFrom(r)
	if mlimErr := s.checkModelLimit(first.id); mlimErr != nil {
		f := failChat(mlimErr)
		if mlimErr.retryAfter > 0 {
			w.Header().Set("Retry-After", retryAfter(mlimErr.retryAfter))
		}
		s.metrics.request(call.Model, f.status)
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    call.Model,
			Target:   first.id,
			Backend:  entry.backend,
			Protocol: call.Protocol,
			Status:   f.status,
			MS:       time.Since(call.Started).Milliseconds(),
			Rejected: f.status == http.StatusTooManyRequests,
		})
		writeError(w, f.status, f.typ, f.code, f.message)
		return
	}
	release, _, admitted := s.admit(first.b.Name(), first.id)
	if !admitted {
		w.Header().Set("Retry-After", "1")
		s.metrics.request(call.Model, http.StatusTooManyRequests)
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    call.Model,
			Target:   first.id,
			Backend:  entry.backend,
			Protocol: call.Protocol,
			Status:   http.StatusTooManyRequests,
			MS:       time.Since(call.Started).Milliseconds(),
			Rejected: true,
		})
		writeError(w, http.StatusTooManyRequests, "rate_limit_error", "concurrency_limit",
			"model "+call.Model+" is at its concurrency_limit; retry shortly")
		return
	}
	defer release()

	usage := entry.usage
	usage.normalize()
	if usage.Total > 0 {
		s.modelLimits.recordTokens(call.Model, usage.Total)
		if first.id != call.Model {
			s.modelLimits.recordTokens(first.id, usage.Total)
		}
		s.recordKeyTokens(r, usage.Total)
	}
	s.metrics.request(call.Model, http.StatusOK)
	s.analytics.record(usageEvent{
		Key:      keyName,
		Model:    call.Model,
		Target:   first.id,
		Backend:  entry.backend,
		Protocol: call.Protocol,
		Status:   http.StatusOK,
		MS:       time.Since(call.Started).Milliseconds(),
		Input:    usage.Input,
		Output:   usage.Output,
		Total:    usage.Total,
		CacheHit: true,
		CostUSD:  0,
	})
	slog.Info("request",
		"key", keyName,
		"model", call.Model,
		"served_as", first.id,
		"backend", entry.backend,
		"status", http.StatusOK,
		"cache", "hit",
		"ms", time.Since(call.Started).Milliseconds(),
		"in_tokens", usage.Input,
		"out_tokens", usage.Output)

	w.Header().Set("X-Modelmux-Cache", "hit")
	w.Header().Set("X-Modelmux-Backend", sanitizeHeader(entry.backend))
	ct := sanitizeHeader(entry.contentType)
	if ct == "" {
		ct = "application/json"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	status := entry.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(entry.body)
}

// monthlyBudgetConfigured reports whether any key in cfg has a monthly USD cap,
// which is what turns on current-month event retention even for shorter
// retention_days.
func monthlyBudgetConfigured(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	for _, k := range cfg.Keys {
		if k.MonthlyUSD > 0 {
			return true
		}
	}
	return false
}

// modelCacheConfigs extracts the configured per-model response caches from cfg.
func modelCacheConfigs(cfg *config.Config) map[string]config.ModelCache {
	out := map[string]config.ModelCache{}
	if cfg == nil {
		return out
	}
	for model, ms := range cfg.ModelSettings {
		if ms.Cache != nil {
			out[model] = *ms.Cache
		}
	}
	return out
}
