package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

func budgetChatBackend(input, output int) *fakeBackend {
	total := input + output
	body := fmt.Sprintf(`{"id":"c1","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, input, output, total)
	return &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake", Capabilities: []string{backend.CapChat}}},
		open: func(_ context.Context, _ string, _ []byte) (*http.Response, error) {
			return answer(body), nil
		},
	}
}

func budgetServer(t *testing.T, key Key, cfg *config.Config, fb *fakeBackend) *Server {
	t.Helper()
	if cfg == nil {
		cfg = &config.Config{}
	}
	s := New([]backend.Backend{fb}, "", "test")
	s.SetKeys([]Key{key})
	s.SetConfig("", cfg)
	return s
}

func chatBody() string {
	return `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`
}

func TestKeyBudgetTPMWindowBlocksThenAdmits(t *testing.T) {
	store := newAnalyticsStore()
	tr := newKeyBudgetTracker(store)
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	key := Key{Name: "laptop", TPM: 100}
	tr.recordTokens("laptop", 100, base)
	if tr.recordTokens("laptop", 0, base); len(tr.buckets["laptop"].tpmLog) != 1 {
		t.Fatal("non-positive token count changed the TPM window")
	}
	err := tr.check(key, base)
	if err == nil || err.code != "key_tpm_limit" || err.retryAfter < time.Second {
		t.Fatalf("check at limit = %+v, want key_tpm_limit with retry >= 1s", err)
	}
	if err := tr.check(key, base.Add(59*time.Second)); err == nil {
		t.Fatal("TPM window admitted 59s after the sample")
	}
	if err := tr.check(key, base.Add(60*time.Second)); err != nil {
		t.Fatalf("TPM window still blocked after 60s: %+v", err)
	}
}

func TestKeyBudgetDailyTokensResetsAtLocalMidnight(t *testing.T) {
	store := newAnalyticsStore()
	tr := newKeyBudgetTracker(store)
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	key := Key{Name: "laptop", DailyTokens: 50}
	tr.recordTokens("laptop", 50, base)
	err := tr.check(key, base.Add(5*time.Minute))
	if err == nil || err.code != "key_daily_tokens" || err.retryAfter < time.Second {
		t.Fatalf("daily check = %+v, want key_daily_tokens", err)
	}
	midnight := time.Date(2026, 12, 22, 0, 0, 0, 0, time.Local)
	if err := tr.check(key, midnight); err != nil {
		t.Fatalf("daily tokens still blocked at local midnight: %+v", err)
	}
	if u := tr.usage(Key{Name: "laptop"}, midnight); u.DailyTokensUsed != 0 {
		t.Fatalf("daily used at midnight = %d, want 0", u.DailyTokensUsed)
	}
}

func TestKeyBudgetMonthlyUSDAndCheckOrder(t *testing.T) {
	store := newAnalyticsStore()
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	store.now = func() time.Time { return base }
	store.record(usageEvent{TS: base.Unix(), Key: "laptop", Target: "m1", CostUSD: 12.5})
	tr := newKeyBudgetTracker(store)
	key := Key{Name: "laptop", DailyTokens: 1, TPM: 1, MonthlyUSD: 12.5}
	tr.recordTokens("laptop", 1, base)
	// Daily is checked before TPM and monthly.
	err := tr.check(key, base)
	if err == nil || err.code != "key_daily_tokens" {
		t.Fatalf("check order = %+v, want daily first", err)
	}
	key.DailyTokens = 0
	err = tr.check(key, base)
	if err == nil || err.code != "key_tpm_limit" {
		t.Fatalf("check order = %+v, want TPM before monthly", err)
	}
	key.TPM = 0
	err = tr.check(key, base)
	if err == nil || err.code != "key_monthly_budget" || err.retryAfter < time.Second {
		t.Fatalf("monthly check = %+v, want key_monthly_budget", err)
	}
	// Next local month resets the ledger lookup.
	nextMonth := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	if err := tr.check(key, nextMonth); err != nil {
		t.Fatalf("monthly budget still blocked next month: %+v", err)
	}
}

func TestKeyBudgetHTTPTPMEnforcesAndReleases(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	s := budgetServer(t, Key{Name: "laptop", Token: "k1", TPM: 10}, nil, budgetChatBackend(4, 2))
	s.keyBudgets.now = func() time.Time { return now }
	s.analytics.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over TPM got %d %s, want 429", rec.Code, rec.Body)
	}
	if msg := errorCode(t, rec); msg.Type != "rate_limit_error" || msg.Code != "key_tpm_limit" {
		t.Fatalf("error = %+v, want rate_limit_error/key_tpm_limit", msg)
	}
	if rec.Header().Get("Retry-After") == "" || rec.Header().Get("Retry-After") == "0" {
		t.Fatalf("Retry-After = %q, want >= 1", rec.Header().Get("Retry-After"))
	}
	now = now.Add(60 * time.Second)
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody()); rec.Code != http.StatusOK {
		t.Fatalf("after 60s got %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestKeyBudgetHTTPDailyTokensResetsAtMidnight(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	s := budgetServer(t, Key{Name: "laptop", Token: "k1", DailyTokens: 5}, nil, budgetChatBackend(3, 2))
	s.keyBudgets.now = func() time.Time { return now }
	s.analytics.now = func() time.Time { return now }

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody()); rec.Code != http.StatusOK {
		t.Fatalf("first request: %d %s", rec.Code, rec.Body)
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over daily tokens got %d %s, want 429", rec.Code, rec.Body)
	}
	if msg := errorCode(t, rec); msg.Type != "rate_limit_error" || msg.Code != "key_daily_tokens" {
		t.Fatalf("error = %+v, want rate_limit_error/key_daily_tokens", msg)
	}
	if rec.Header().Get("Retry-After") == "" || rec.Header().Get("Retry-After") == "0" {
		t.Fatalf("Retry-After = %q, want >= 1", rec.Header().Get("Retry-After"))
	}
	now = time.Date(2026, 12, 22, 0, 0, 0, 0, time.Local)
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody()); rec.Code != http.StatusOK {
		t.Fatalf("after midnight got %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestKeyBudgetHTTPMonthlyUSDAndNextMonthReset(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	cfg := &config.Config{ModelSettings: map[string]config.ModelSetting{
		"m1": {Pricing: &config.ModelPricing{InputPerMtok: 1_000_000}},
	}}
	s := budgetServer(t, Key{Name: "laptop", Token: "k1", MonthlyUSD: 3}, cfg, budgetChatBackend(3, 0))
	s.keyBudgets.now = func() time.Time { return now }
	s.analytics.now = func() time.Time { return now }

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody()); rec.Code != http.StatusOK {
		t.Fatalf("first request: %d %s", rec.Code, rec.Body)
	}
	if got := s.analytics.monthCost("laptop", now); got != 3 {
		t.Fatalf("monthCost = %v, want 3", got)
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over monthly budget got %d %s, want 429", rec.Code, rec.Body)
	}
	if msg := errorCode(t, rec); msg.Type != "rate_limit_error" || msg.Code != "key_monthly_budget" {
		t.Fatalf("error = %+v, want rate_limit_error/key_monthly_budget", msg)
	}
	if rec.Header().Get("Retry-After") == "" || rec.Header().Get("Retry-After") == "0" {
		t.Fatalf("Retry-After = %q, want >= 1", rec.Header().Get("Retry-After"))
	}

	now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody()); rec.Code != http.StatusOK {
		t.Fatalf("next month got %d %s, want 200", rec.Code, rec.Body)
	}
	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec).Code != "key_monthly_budget" {
		t.Fatalf("second next-month request = %d %s, want 429 key_monthly_budget", rec.Code, rec.Body)
	}
}

func TestKeyBudgetTrackUsageOffStillBlocksMonthly(t *testing.T) {
	track := false
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	cfg := &config.Config{
		Logging: &config.LoggingConfig{TrackUsage: &track},
		ModelSettings: map[string]config.ModelSetting{
			"m1": {Pricing: &config.ModelPricing{InputPerMtok: 1_000_000}},
		},
	}
	s := budgetServer(t, Key{Name: "laptop", Token: "k1", MonthlyUSD: 3}, cfg, budgetChatBackend(3, 0))
	s.keyBudgets.now = func() time.Time { return now }
	s.analytics.now = func() time.Time { return now }

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody()); rec.Code != http.StatusOK {
		t.Fatalf("first request: %d %s", rec.Code, rec.Body)
	}
	s.analytics.mu.Lock()
	n := len(s.analytics.events)
	s.analytics.mu.Unlock()
	if n != 0 {
		t.Fatalf("track_usage off kept %d events, want 0", n)
	}
	if got := s.analytics.monthCost("laptop", now); got != 3 {
		t.Fatalf("monthCost with tracking off = %v, want 3", got)
	}
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec).Code != "key_monthly_budget" {
		t.Fatalf("second request = %d %s, want 429 key_monthly_budget", rec.Code, rec.Body)
	}
}

func TestAnalyticsRestartReloadsMonthSpendFromJSONL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.json")
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)

	a := newAnalyticsStore()
	a.now = func() time.Time { return now }
	a.attachFile(path)
	a.record(usageEvent{Key: "laptop", Target: "m1", CostUSD: 2.5})
	a.mu.Lock()
	pathSet := a.path
	a.mu.Unlock()
	if pathSet == "" {
		t.Fatal("analytics path not attached")
	}

	b := newAnalyticsStore()
	b.now = func() time.Time { return now }
	b.attachFile(path)
	if got := b.monthCost("laptop", now); got != 2.5 {
		t.Fatalf("reloaded monthCost = %v, want 2.5", got)
	}
	tr := newKeyBudgetTracker(b)
	if err := tr.check(Key{Name: "laptop", MonthlyUSD: 2.5}, now); err == nil || err.code != "key_monthly_budget" {
		t.Fatalf("restart check = %+v, want key_monthly_budget", err)
	}
}

func TestAnalyticsRetentionKeepsCurrentMonthForMonthlyBudget(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	store := newAnalyticsStore()
	store.now = func() time.Time { return now }
	store.record(usageEvent{TS: time.Date(2026, 11, 15, 12, 0, 0, 0, time.Local).Unix(), Key: "laptop", CostUSD: 1})
	store.record(usageEvent{TS: time.Date(2026, 12, 2, 12, 0, 0, 0, time.Local).Unix(), Key: "laptop", CostUSD: 2})
	store.record(usageEvent{TS: now.Unix(), Key: "laptop", CostUSD: 3})

	store.setKeepCurrentMonth(true)
	store.configure(true, 1)
	store.mu.Lock()
	kept := len(store.events)
	store.mu.Unlock()
	if kept != 2 {
		t.Fatalf("kept %d events with keepCurrentMonth, want 2 (Nov pruned, Dec 2 and Dec 21 kept)", kept)
	}
	if got := store.monthCost("laptop", now); got != 5 {
		t.Fatalf("monthCost after retention = %v, want 5", got)
	}

	store.setKeepCurrentMonth(false)
	store.configure(true, 1)
	store.mu.Lock()
	kept = len(store.events)
	store.mu.Unlock()
	if kept != 1 {
		t.Fatalf("kept %d events without keepCurrentMonth, want 1", kept)
	}
}

func TestUsageEventOldJSONLWithoutNewFieldsLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.json")
	line := `{"ts":1766200000,"key":"laptop","model":"m1","protocol":"openai","status":200,"ms":12,"in":3,"out":4,"total":7}` + "\n"
	if err := os.WriteFile(strings.TrimSuffix(path, ".json")+".metrics.jsonl", []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newAnalyticsStore()
	store.attachFile(path)
	if len(store.events) != 1 {
		t.Fatalf("loaded %d events, want 1", len(store.events))
	}
	ev := store.events[0]
	if ev.Target != "" || ev.CostUSD != 0 || ev.CacheHit {
		t.Fatalf("new fields on legacy line = %+v, want zero values", ev)
	}
}

func TestCostForPricingLookupAndRounding(t *testing.T) {
	cfg := &config.Config{ModelSettings: map[string]config.ModelSetting{
		"m1":    {Pricing: &config.ModelPricing{InputPerMtok: 2, OutputPerMtok: 4}},
		"alias": {Pricing: &config.ModelPricing{InputPerMtok: 10, OutputPerMtok: 20}},
		"free":  {Pricing: &config.ModelPricing{}},
	}}
	if got := costFor(cfg, "m1", "alias", 1_000_000, 500_000); got != 4 {
		t.Fatalf("target pricing cost = %v, want 4", got)
	}
	if got := costFor(cfg, "missing", "alias", 1_000_000, 500_000); got != 20 {
		t.Fatalf("fallback requested pricing cost = %v, want 20", got)
	}
	if got := costFor(cfg, "free", "m1", 1_000_000, 1_000_000); got != 0 {
		t.Fatalf("free pricing cost = %v, want 0", got)
	}
	if got := costFor(nil, "m1", "m1", 100, 100); got != 0 {
		t.Fatalf("nil config cost = %v, want 0", got)
	}
	roundCfg := &config.Config{ModelSettings: map[string]config.ModelSetting{
		"m1": {Pricing: &config.ModelPricing{InputPerMtok: 1.5, OutputPerMtok: 1.5}},
	}}
	if got := costFor(roundCfg, "m1", "m1", 1, 1); got != 0.000003 {
		t.Fatalf("rounded cost = %v, want 0.000003", got)
	}
}
