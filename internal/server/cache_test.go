package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

const cacheChatResponse = `{"id":"chatcmpl-1","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

func TestCacheKeyCanonicalization(t *testing.T) {
	a := []byte(`{"model":"m1","temperature":0,"messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":true}}`)
	b := []byte("{\n  \"messages\": [{\"content\": \"hi\", \"role\": \"user\"}],\n  \"temperature\": 0,\n  \"model\": \"m1\"\n}")
	ka, ok := cacheKey("m1", "/v1/chat/completions", a)
	if !ok {
		t.Fatal("canonical key failed on body a")
	}
	kb, ok := cacheKey("m1", "/v1/chat/completions", b)
	if !ok {
		t.Fatal("canonical key failed on body b")
	}
	if ka != kb {
		t.Fatalf("keys differ for equivalent bodies: %s != %s", ka, kb)
	}
	if other, ok := cacheKey("m2", "/v1/chat/completions", b); !ok || other == ka {
		t.Fatal("target model did not change the key")
	}
	if other, ok := cacheKey("m1", "/v1/embeddings", b); !ok || other == ka {
		t.Fatal("path did not change the key")
	}
	c := []byte(`{"model":"m1","temperature":0,"messages":[{"role":"user","content":"bye"}]}`)
	if kc, ok := cacheKey("m1", "/v1/chat/completions", c); !ok || kc == ka {
		t.Fatal("different message did not change the key")
	}
	if _, ok := cacheKey("m1", "/v1/chat/completions", []byte("not json")); ok {
		t.Fatal("invalid JSON produced a cache key")
	}
	if _, ok := cacheKey("m1", "/v1/chat/completions", []byte(`[1,2]`)); ok {
		t.Fatal("non-object JSON produced a cache key")
	}
}

func TestCacheTTLExpiry(t *testing.T) {
	m := newCacheManager()
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	cfg := config.ModelCache{TTL: "10s", MaxEntries: 4, MaxBytes: 1024}
	m.put("m1", cfg, cacheEntry{key: "k", status: http.StatusOK, body: []byte(`{}`)}, base)
	if e := m.get("m1", "k", base.Add(5*time.Second)); e == nil || string(e.body) != `{}` {
		t.Fatalf("entry before TTL = %+v, want hit", e)
	}
	if e := m.get("m1", "k", base.Add(10*time.Second)); e != nil {
		t.Fatalf("entry at TTL = %+v, want expired miss", e)
	}
	if e := m.get("m1", "k", base.Add(11*time.Second)); e != nil {
		t.Fatalf("expired entry still present: %+v", e)
	}
}

func TestCacheLRUEvictionByEntriesAndBytes(t *testing.T) {
	m := newCacheManager()
	base := time.Now()
	cfg := config.ModelCache{TTL: "1m", MaxEntries: 2, MaxBytes: 4096}
	m.put("m1", cfg, cacheEntry{key: "a", status: http.StatusOK, body: []byte(`{"a":1}`)}, base)
	m.put("m1", cfg, cacheEntry{key: "b", status: http.StatusOK, body: []byte(`{"b":1}`)}, base)
	if m.get("m1", "a", base) == nil {
		t.Fatal("a missing before eviction")
	}
	m.put("m1", cfg, cacheEntry{key: "c", status: http.StatusOK, body: []byte(`{"c":1}`)}, base)
	if m.get("m1", "b", base) != nil {
		t.Fatal("LRU entry b survived eviction")
	}
	if m.get("m1", "a", base) == nil || m.get("m1", "c", base) == nil {
		t.Fatal("recent entries a/c missing after eviction")
	}

	byteCfg := config.ModelCache{TTL: "1m", MaxEntries: 10, MaxBytes: 1024}
	large := strings.Repeat("x", 600)
	m.put("m2", byteCfg, cacheEntry{key: "one", status: http.StatusOK, body: []byte(large)}, base)
	m.put("m2", byteCfg, cacheEntry{key: "two", status: http.StatusOK, body: []byte(strings.Repeat("y", 400))}, base)
	m.put("m2", byteCfg, cacheEntry{key: "three", status: http.StatusOK, body: []byte(strings.Repeat("z", 300))}, base)
	if m.get("m2", "one", base) != nil {
		t.Fatal("oldest entry survived byte-cap eviction")
	}
	if m.get("m2", "two", base) == nil || m.get("m2", "three", base) == nil {
		t.Fatal("byte-cap eviction dropped the wrong entries")
	}
	tooBig := strings.Repeat("q", 2000)
	m.put("m3", config.ModelCache{TTL: "1m", MaxEntries: 5, MaxBytes: 1024}, cacheEntry{key: "big", status: http.StatusOK, body: []byte(tooBig)}, base)
	if m.get("m3", "big", base) != nil {
		t.Fatal("body larger than max_bytes was stored")
	}
}

func TestCacheClearModelClearAllAndSetConfigs(t *testing.T) {
	m := newCacheManager()
	base := time.Now()
	cfg1 := config.ModelCache{TTL: "1m", MaxEntries: 4, MaxBytes: 4096}
	m.put("m1", cfg1, cacheEntry{key: "k", status: http.StatusOK, body: []byte(`{}`)}, base)
	m.put("m2", cfg1, cacheEntry{key: "k", status: http.StatusOK, body: []byte(`{}`)}, base)
	m.clearModel("m1")
	if m.get("m1", "k", base) != nil || m.get("m2", "k", base) == nil {
		t.Fatal("clearModel removed the wrong cache")
	}
	m.clearAll()
	if m.get("m2", "k", base) != nil {
		t.Fatal("clearAll left an entry")
	}

	m.put("m1", cfg1, cacheEntry{key: "k", status: http.StatusOK, body: []byte(`{}`)}, base)
	m.put("m2", cfg1, cacheEntry{key: "k", status: http.StatusOK, body: []byte(`{}`)}, base)
	cfg2 := config.ModelCache{TTL: "2m", MaxEntries: 4, MaxBytes: 4096}
	m.setConfigs(map[string]config.ModelCache{"m1": cfg1, "m2": cfg2})
	if m.get("m1", "k", base) == nil {
		t.Fatal("unchanged model cache was cleared")
	}
	if m.get("m2", "k", base) != nil {
		t.Fatal("changed model cache was not cleared")
	}
	m.setConfigs(map[string]config.ModelCache{"m1": cfg1})
	if m.get("m1", "k", base) == nil {
		t.Fatal("kept model cache was cleared when another was removed")
	}
	m.setConfigs(map[string]config.ModelCache{})
	if m.get("m1", "k", base) != nil {
		t.Fatal("removed model cache was not cleared")
	}
}

func cacheSettingsConfig(settings map[string]config.ModelSetting) *config.Config {
	return &config.Config{ModelSettings: settings}
}

func TestChatCacheHitAndBypassRules(t *testing.T) {
	openCalls := 0
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Capabilities: []string{backend.CapChat}}},
		open: func(_ context.Context, _ string, body []byte) (*http.Response, error) {
			openCalls++
			if strings.Contains(string(body), `"stream":true`) {
				sse := "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n"
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			}
			return answer(cacheChatResponse), nil
		},
	}
	cfg := cacheSettingsConfig(map[string]config.ModelSetting{
		"m1": {
			Cache:   &config.ModelCache{TTL: "1m", MaxEntries: 10, MaxBytes: 4096},
			Pricing: &config.ModelPricing{InputPerMtok: 1000, OutputPerMtok: 2000},
		},
	})
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig("", cfg)

	body := `{"model":"m1","temperature":0,"messages":[{"role":"user","content":"hi"}]}`
	rec1 := do(t, s, http.MethodPost, "/v1/chat/completions", "", body)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first chat = %d %s", rec1.Code, rec1.Body)
	}
	if got := rec1.Header().Get("X-Modelmux-Cache"); got != "miss" {
		t.Fatalf("first X-Modelmux-Cache = %q, want miss", got)
	}
	if openCalls != 1 {
		t.Fatalf("open calls after first = %d, want 1", openCalls)
	}
	rec2 := do(t, s, http.MethodPost, "/v1/chat/completions", "", body)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second chat = %d %s", rec2.Code, rec2.Body)
	}
	if got := rec2.Header().Get("X-Modelmux-Cache"); got != "hit" {
		t.Fatalf("second X-Modelmux-Cache = %q, want hit", got)
	}
	if got := rec2.Header().Get("X-Modelmux-Backend"); got != "fake" {
		t.Fatalf("second X-Modelmux-Backend = %q, want fake", got)
	}
	if rec2.Body.String() != rec1.Body.String() {
		t.Fatalf("hit body = %q, want %q", rec2.Body.String(), rec1.Body.String())
	}
	if openCalls != 1 {
		t.Fatalf("backend called on cache hit: calls = %d", openCalls)
	}

	hot := `{"model":"m1","temperature":0.5,"messages":[{"role":"user","content":"hi"}]}`
	rec3 := do(t, s, http.MethodPost, "/v1/chat/completions", "", hot)
	if rec3.Code != http.StatusOK {
		t.Fatalf("hot chat = %d %s", rec3.Code, rec3.Body)
	}
	if rec3.Header().Get("X-Modelmux-Cache") != "" || openCalls != 2 {
		t.Fatalf("temperature 0.5 bypass: header %q calls %d", rec3.Header().Get("X-Modelmux-Cache"), openCalls)
	}
	stream := `{"model":"m1","temperature":0,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	rec4 := do(t, s, http.MethodPost, "/v1/chat/completions", "", stream)
	if rec4.Code != http.StatusOK {
		t.Fatalf("stream chat = %d %s", rec4.Code, rec4.Body)
	}
	if rec4.Header().Get("X-Modelmux-Cache") != "" || openCalls != 3 {
		t.Fatalf("stream bypass: header %q calls %d", rec4.Header().Get("X-Modelmux-Cache"), openCalls)
	}

	s.analytics.mu.Lock()
	events := append([]usageEvent(nil), s.analytics.events...)
	s.analytics.mu.Unlock()
	if len(events) != 4 {
		t.Fatalf("events = %d, want 4: %+v", len(events), events)
	}
	if events[1].CacheHit != true || events[1].CostUSD != 0 || events[1].Target != "m1" ||
		events[1].Input != 3 || events[1].Output != 2 || events[1].Total != 5 ||
		events[1].Protocol != "openai" || events[1].Status != http.StatusOK {
		t.Fatalf("cache hit event = %+v", events[1])
	}
	if events[0].CacheHit || events[0].CostUSD != 0.007 {
		t.Fatalf("miss event = %+v, want cost 0.007", events[0])
	}

	anRec := do(t, s, http.MethodGet, "/hub/v1/analytics?range=24h", "", "")
	if anRec.Code != http.StatusOK {
		t.Fatalf("analytics = %d %s", anRec.Code, anRec.Body)
	}
	var an analyticsResponse
	if err := json.Unmarshal(anRec.Body.Bytes(), &an); err != nil {
		t.Fatal(err)
	}
	if an.CacheHits != 1 || an.CostUSD != 0.017 {
		t.Fatalf("analytics cache_hits=%d cost_usd=%v, want 1 / 0.017", an.CacheHits, an.CostUSD)
	}
	if len(an.TopModels) != 1 || an.TopModels[0].CostUSD != 0.017 {
		t.Fatalf("top_models = %+v, want cost 0.017", an.TopModels)
	}
	var raw struct {
		CostUSD  *float64         `json:"cost_usd"`
		CacheHit *int             `json:"cache_hits"`
		Series   []map[string]any `json:"series"`
		TopModel []map[string]any `json:"top_models"`
		Keys     []map[string]any `json:"keys"`
	}
	if err := json.Unmarshal(anRec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw.CostUSD == nil || raw.CacheHit == nil {
		t.Fatalf("top-level cost_usd/cache_hits missing: %s", anRec.Body)
	}
	for _, bucket := range raw.Series {
		if _, ok := bucket["cost_usd"]; !ok {
			t.Fatalf("series bucket missing cost_usd: %+v", bucket)
		}
	}
	if len(raw.TopModel) != 1 || raw.TopModel[0]["cost_usd"] == nil {
		t.Fatalf("top_models row missing cost_usd: %+v", raw.TopModel)
	}
	for _, row := range raw.Keys {
		for _, field := range []string{"cost_usd", "tpm_limit", "tpm_used", "daily_tokens_limit", "daily_tokens_used", "monthly_usd_limit", "monthly_usd_used"} {
			if _, ok := row[field]; !ok {
				t.Fatalf("keys row missing %s: %+v", field, row)
			}
		}
	}
}

func TestChatCacheDefaultTemperatureZeroAndUnsetBypass(t *testing.T) {
	openCalls := 0
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Capabilities: []string{backend.CapChat}}},
		open: func(_ context.Context, _ string, _ []byte) (*http.Response, error) {
			openCalls++
			return answer(cacheChatResponse), nil
		},
	}
	zero := 0.0
	cfg := cacheSettingsConfig(map[string]config.ModelSetting{
		"m1": {Cache: &config.ModelCache{TTL: "1m", MaxEntries: 10, MaxBytes: 4096}, Temperature: &zero},
	})
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig("", cfg)
	body := `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`
	rec1 := do(t, s, http.MethodPost, "/v1/chat/completions", "", body)
	if rec1.Code != http.StatusOK || rec1.Header().Get("X-Modelmux-Cache") != "miss" {
		t.Fatalf("default-temp first = %d cache=%q", rec1.Code, rec1.Header().Get("X-Modelmux-Cache"))
	}
	rec2 := do(t, s, http.MethodPost, "/v1/chat/completions", "", body)
	if rec2.Code != http.StatusOK || rec2.Header().Get("X-Modelmux-Cache") != "hit" || openCalls != 1 {
		t.Fatalf("default-temp second = %d cache=%q calls=%d", rec2.Code, rec2.Header().Get("X-Modelmux-Cache"), openCalls)
	}

	// No cache configured: both requests reach the backend and set no cache header.
	uncached := New([]backend.Backend{fb}, "", "test")
	uncached.SetConfig("", &config.Config{})
	for i := 0; i < 2; i++ {
		rec := do(t, uncached, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","temperature":0,"messages":[{"role":"user","content":"hi"}]}`)
		if rec.Code != http.StatusOK || rec.Header().Get("X-Modelmux-Cache") != "" {
			t.Fatalf("uncached %d = %d cache=%q", i, rec.Code, rec.Header().Get("X-Modelmux-Cache"))
		}
	}
	if openCalls != 3 {
		t.Fatalf("uncached backend calls = %d, want 3 total", openCalls)
	}
}

func TestEmbeddingsAndRerankCacheHit(t *testing.T) {
	embedCalls, rankCalls := 0, 0
	eb := &embedBackend{
		fakeBackend: &fakeBackend{
			name:   "fake",
			ids:    map[string]bool{"m1": true},
			models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Capabilities: []string{backend.CapEmbedding, backend.CapRerank}}},
		},
		embed: func(_ context.Context, _ string, _ []byte) (*http.Response, error) {
			embedCalls++
			return answer(`{"object":"list","model":"m1","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":4,"total_tokens":4}}`), nil
		},
		rank: func(_ context.Context, _ string, _ []byte) (*http.Response, error) {
			rankCalls++
			return answer(`{"model":"m1","object":"rerank","results":[{"index":0,"relevance_score":0.9}],"usage":{"prompt_tokens":2,"total_tokens":2}}`), nil
		},
	}
	cfg := cacheSettingsConfig(map[string]config.ModelSetting{
		"m1": {Cache: &config.ModelCache{TTL: "1m", MaxEntries: 10, MaxBytes: 4096}},
	})
	s := New([]backend.Backend{eb}, "", "test")
	s.SetConfig("", cfg)

	embBody := `{"model":"m1","input":"hello"}`
	emb1 := do(t, s, http.MethodPost, "/v1/embeddings", "", embBody)
	if emb1.Code != http.StatusOK || emb1.Header().Get("X-Modelmux-Cache") != "miss" {
		t.Fatalf("embeddings first = %d cache=%q", emb1.Code, emb1.Header().Get("X-Modelmux-Cache"))
	}
	emb2 := do(t, s, http.MethodPost, "/v1/embeddings", "", embBody)
	if emb2.Code != http.StatusOK || emb2.Header().Get("X-Modelmux-Cache") != "hit" || emb2.Body.String() != emb1.Body.String() {
		t.Fatalf("embeddings second = %d cache=%q body=%s", emb2.Code, emb2.Header().Get("X-Modelmux-Cache"), emb2.Body)
	}
	if embedCalls != 1 {
		t.Fatalf("embed backend calls = %d, want 1", embedCalls)
	}

	rankBody := `{"model":"m1","query":"q","documents":["a"]}`
	rk1 := do(t, s, http.MethodPost, "/v1/rerank", "", rankBody)
	if rk1.Code != http.StatusOK || rk1.Header().Get("X-Modelmux-Cache") != "miss" {
		t.Fatalf("rerank first = %d cache=%q", rk1.Code, rk1.Header().Get("X-Modelmux-Cache"))
	}
	rk2 := do(t, s, http.MethodPost, "/v1/rerank", "", rankBody)
	if rk2.Code != http.StatusOK || rk2.Header().Get("X-Modelmux-Cache") != "hit" || rk2.Body.String() != rk1.Body.String() {
		t.Fatalf("rerank second = %d cache=%q body=%s", rk2.Code, rk2.Header().Get("X-Modelmux-Cache"), rk2.Body)
	}
	if rankCalls != 1 {
		t.Fatalf("rerank backend calls = %d, want 1", rankCalls)
	}

	s.analytics.mu.Lock()
	events := append([]usageEvent(nil), s.analytics.events...)
	s.analytics.mu.Unlock()
	hits := map[string]int{}
	for _, ev := range events {
		if ev.CacheHit {
			hits[ev.Protocol]++
			if ev.CostUSD != 0 {
				t.Fatalf("cache hit event cost = %v, want 0: %+v", ev.CostUSD, ev)
			}
		}
	}
	if hits["embeddings"] != 1 || hits["rerank"] != 1 {
		t.Fatalf("cache hit protocols = %v, want one embeddings and one rerank", hits)
	}
}

func TestCacheInvalidatedBySettingsAndMaintenance(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	openCalls := 0
	fb := &fakeBackend{
		name:   "gpu",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "gpu", Capabilities: []string{backend.CapChat}}},
		open: func(_ context.Context, _ string, _ []byte) (*http.Response, error) {
			openCalls++
			return answer(cacheChatResponse), nil
		},
	}
	restore := func(s *Server) {
		s.mu.Lock()
		s.backends = []backend.Backend{fb}
		s.mu.Unlock()
	}
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig(path, cfg)

	saveCache := func(cacheJSON string) {
		t.Helper()
		body := `{"cache":` + cacheJSON + `}`
		rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/settings", "", body, loopbackAddr)
		if rec.Code != http.StatusOK {
			t.Fatalf("modelSettingSave = %d %s", rec.Code, rec.Body)
		}
		restore(s)
	}
	chat := func() *httptest.ResponseRecorder {
		t.Helper()
		return do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","temperature":0,"messages":[{"role":"user","content":"hi"}]}`)
	}

	saveCache(`{"ttl":"1m","max_entries":4,"max_bytes":4096}`)
	if rec := chat(); rec.Code != http.StatusOK || rec.Header().Get("X-Modelmux-Cache") != "miss" {
		t.Fatalf("first chat = %d cache=%q", rec.Code, rec.Header().Get("X-Modelmux-Cache"))
	}
	if rec := chat(); rec.Header().Get("X-Modelmux-Cache") != "hit" || openCalls != 1 {
		t.Fatalf("second chat cache=%q calls=%d", rec.Header().Get("X-Modelmux-Cache"), openCalls)
	}

	// Saving the same effective cache config keeps the entries.
	saveCache(`{"ttl":"1m","max_entries":4,"max_bytes":4096}`)
	if rec := chat(); rec.Header().Get("X-Modelmux-Cache") != "hit" || openCalls != 1 {
		t.Fatalf("same settings cleared cache: cache=%q calls=%d", rec.Header().Get("X-Modelmux-Cache"), openCalls)
	}

	// Changing TTL clears the model's cache.
	saveCache(`{"ttl":"2m","max_entries":4,"max_bytes":4096}`)
	if rec := chat(); rec.Header().Get("X-Modelmux-Cache") != "miss" || openCalls != 2 {
		t.Fatalf("changed settings did not clear cache: cache=%q calls=%d", rec.Header().Get("X-Modelmux-Cache"), openCalls)
	}
	if rec := chat(); rec.Header().Get("X-Modelmux-Cache") != "hit" {
		t.Fatalf("cache did not refill after setting change: %q", rec.Header().Get("X-Modelmux-Cache"))
	}

	// maintenance/clear-cache clears response cache entries.
	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/maintenance/clear-cache", "", "", loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("clear-cache = %d %s", rec.Code, rec.Body)
	}
	if rec := chat(); rec.Header().Get("X-Modelmux-Cache") != "miss" || openCalls != 3 {
		t.Fatalf("clear-cache did not clear entries: cache=%q calls=%d", rec.Header().Get("X-Modelmux-Cache"), openCalls)
	}

	// Deleting the model setting removes its cache config; requests bypass.
	rec := doFrom(t, s, http.MethodDelete, "/hub/v1/models/m1/settings", "", "", loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("modelSettingDelete = %d %s", rec.Code, rec.Body)
	}
	restore(s)
	if rec := chat(); rec.Header().Get("X-Modelmux-Cache") != "" || openCalls != 4 {
		t.Fatalf("cache config removal: cache=%q calls=%d", rec.Header().Get("X-Modelmux-Cache"), openCalls)
	}
}

func TestCacheHitCountsTokensButZeroCostAgainstKeyBudgets(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	cfg := cacheSettingsConfig(map[string]config.ModelSetting{
		"m1": {
			Cache:       &config.ModelCache{TTL: "1m", MaxEntries: 10, MaxBytes: 4096},
			Temperature: func() *float64 { v := 0.0; return &v }(),
			Pricing:     &config.ModelPricing{InputPerMtok: 1000},
		},
	})
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Capabilities: []string{backend.CapChat}}},
		open: func(_ context.Context, _ string, _ []byte) (*http.Response, error) {
			return answer(cacheChatResponse), nil
		},
	}
	s := budgetServer(t, Key{Name: "laptop", Token: "k1", TPM: 1000, MonthlyUSD: 10}, cfg, fb)
	s.keyBudgets.now = func() time.Time { return now }
	s.analytics.now = func() time.Time { return now }

	body := `{"model":"m1","temperature":0,"messages":[{"role":"user","content":"hi"}]}`
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", body); rec.Code != http.StatusOK {
		t.Fatalf("first chat = %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", body); rec.Code != http.StatusOK || rec.Header().Get("X-Modelmux-Cache") != "hit" {
		t.Fatalf("second chat = %d cache=%q", rec.Code, rec.Header().Get("X-Modelmux-Cache"))
	}
	if got := s.analytics.monthCost("laptop", now); got != 0.003 {
		t.Fatalf("monthCost after cache hit = %v, want only the first request's 0.003", got)
	}
	u := s.keyBudgets.usage(Key{Name: "laptop"}, now)
	if u.TPMUsed != 10 || u.DailyTokensUsed != 10 {
		t.Fatalf("key token usage after cache hit = %+v, want 10 tokens counted for both requests", u)
	}
}
