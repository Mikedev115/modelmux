package server

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestClassifyFailure(t *testing.T) {
	backoff := failureClass{cool: true, backoff: true}
	longFixed := failureClass{cool: true, fixed: cooldownFixedLong}
	shortFixed := failureClass{cool: true, fixed: cooldownFixedShort}
	transient := failureClass{cool: true, fixed: cooldownFixedTransient}
	requestScoped := failureClass{requestScoped: true}

	cases := []struct {
		name   string
		status int
		body   string
		want   failureClass
	}{
		// Text rules come before status rules.
		{"400 with rate limit text backs off", 400, `{"error":{"message":"Rate Limit reached"}}`, backoff},
		{"400 generic is request scoped", 400, `{"error":"invalid field"}`, requestScoped},
		{"429 empty body backs off", 429, "", backoff},
		{"401 fixed long", 401, "", longFixed},
		{"402 fixed long", 402, "", longFixed},
		{"403 fixed long", 403, "", longFixed},
		{"404 fixed long", 404, "", longFixed},
		{"422 request scoped", 422, "", requestScoped},
		{"503 fixed transient", 503, "service unavailable", transient},
		{"500 fixed transient", 500, "internal error", transient},
		{"0 fixed transient", 0, "", transient},
		{"400 with capacity text backs off", 400, "insufficient capacity", backoff},
		{"429 with no credentials text is fixed long", 429, "No Credentials configured", longFixed},
		{"503 with request not allowed text is fixed short", 503, "Request not allowed", shortFixed},
		{"422 with improperly formed request text is fixed long", 422, "Improperly Formed Request", longFixed},
		{"no credentials beats rate limit text", 429, "no credentials; rate limit", longFixed},
		{"429 with request not allowed text is fixed short", 429, "request not allowed", shortFixed},
		{"too many requests", 400, "Too Many Requests", backoff},
		{"rate_limit_exceeded", 500, "error: rate_limit_exceeded", backoff},
		{"tokens per minute", 400, "tokens per minute limit", backoff},
		{"requests per minute", 400, "requests per minute limit", backoff},
		{"exceeded your current quota", 403, "You exceeded your current quota", backoff},
		{"quota exceeded", 403, "quota exceeded", backoff},
		{"insufficient credit", 402, "insufficient credit", backoff},
		{"credit balance is too low", 400, "Your credit balance is too low", backoff},
		{"overloaded", 503, "model is overloaded", backoff},
		{"capacity", 503, "no capacity available", backoff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyFailure(tc.status, tc.body); got != tc.want {
				t.Fatalf("classifyFailure(%d, %q) = %+v, want %+v", tc.status, tc.body, got, tc.want)
			}
		})
	}
}

func TestCoolingErrorAndRetryAfterSeconds(t *testing.T) {
	const model = "llama3.1:8b"
	cases := []struct {
		name        string
		retryAfter  time.Duration
		wantSeconds int
		wantMessage string
	}{
		{
			name:        "zero",
			retryAfter:  0,
			wantSeconds: 1,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 1s",
		},
		{
			name:        "negative",
			retryAfter:  -3 * time.Second,
			wantSeconds: 1,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 1s",
		},
		{
			name:        "sub-second rounds up",
			retryAfter:  1500 * time.Millisecond,
			wantSeconds: 2,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 2s",
		},
		{
			name:        "whole second",
			retryAfter:  2 * time.Second,
			wantSeconds: 2,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 2s",
		},
		{
			name:        "exact one second",
			retryAfter:  time.Second,
			wantSeconds: 1,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 1s",
		},
		{
			name:        "just over one second",
			retryAfter:  time.Second + time.Nanosecond,
			wantSeconds: 2,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 2s",
		},
		{
			name:        "one nanosecond",
			retryAfter:  time.Nanosecond,
			wantSeconds: 1,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 1s",
		},
		{
			name:        "five minutes",
			retryAfter:  5 * time.Minute,
			wantSeconds: 300,
			wantMessage: "every candidate for llama3.1:8b is cooling after a recent failure; retry in 300s",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := coolingRetryAfterSeconds(tc.retryAfter); got != tc.wantSeconds {
				t.Fatalf("coolingRetryAfterSeconds(%v) = %d, want %d", tc.retryAfter, got, tc.wantSeconds)
			}
			err := &coolingError{model: model, retryAfter: tc.retryAfter}
			if got := err.Error(); got != tc.wantMessage {
				t.Fatalf("Error() = %q, want %q", got, tc.wantMessage)
			}
		})
	}
}

// cooldownTestClock is a fake time source so cooldown expiry is tested by
// moving time instead of sleeping.
type cooldownTestClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *cooldownTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *cooldownTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newCooldownTestTable() (*cooldownTable, *cooldownTestClock) {
	clk := &cooldownTestClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	tbl := newCooldownTable()
	tbl.now = clk.Now
	return tbl, clk
}

func TestCooldownTableBackoffSequence(t *testing.T) {
	const key = "hub-a\x00llama3.1:8b"
	steps := []struct {
		level     int
		remaining time.Duration
	}{
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{4, 16 * time.Second},
		{5, 32 * time.Second},
	}
	tbl, clk := newCooldownTestTable()
	class := classifyFailure(429, "")
	for _, st := range steps {
		tbl.record(key, class)
		ok, remaining := tbl.cooling(key)
		if !ok || remaining != st.remaining {
			t.Fatalf("level %d: cooling() = (%v, %v), want (true, %v)", st.level, ok, remaining, st.remaining)
		}
		if got := tbl.entries[key].level; got != st.level {
			t.Fatalf("level %d: entry level = %d", st.level, got)
		}
		// Time moves on, but while the entry is live the previous level stays.
		clk.Advance(time.Second)
	}
}

func TestCooldownTableBackoffCapAndClamp(t *testing.T) {
	levels := []struct {
		level int
		want  time.Duration
	}{
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{4, 16 * time.Second},
		{5, 32 * time.Second},
		{6, 64 * time.Second},
		{7, 128 * time.Second},
		{8, 256 * time.Second},
		{9, 5 * time.Minute},
		{15, 5 * time.Minute},
	}
	for _, tc := range levels {
		if got := cooldownBackoffDuration(tc.level); got != tc.want {
			t.Fatalf("cooldownBackoffDuration(%d) = %v, want %v", tc.level, got, tc.want)
		}
	}

	tbl, _ := newCooldownTestTable()
	const key = "k"
	class := failureClass{cool: true, backoff: true}
	for i := 0; i < 40; i++ {
		tbl.record(key, class)
	}
	entry := tbl.entries[key]
	if entry.level != cooldownMaxLevel {
		t.Fatalf("level after 40 records = %d, want %d", entry.level, cooldownMaxLevel)
	}
	ok, remaining := tbl.cooling(key)
	if !ok || remaining != cooldownBackoffCap {
		t.Fatalf("cooling() = (%v, %v), want (true, %v)", ok, remaining, cooldownBackoffCap)
	}
}

func TestCooldownTableBackoffRestartsAfterExpiry(t *testing.T) {
	cases := []struct {
		name       string
		checkFirst bool
	}{
		{name: "after cooling reports expired", checkFirst: true},
		{name: "direct record after expiry", checkFirst: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, clk := newCooldownTestTable()
			const key = "k"
			class := classifyFailure(429, "")
			tbl.record(key, class)
			tbl.record(key, class) // level 2, 4s
			clk.Advance(4 * time.Second)

			if tc.checkFirst {
				ok, remaining := tbl.cooling(key)
				if ok || remaining != 0 {
					t.Fatalf("cooling() at expiry = (%v, %v), want (false, 0)", ok, remaining)
				}
				if _, exists := tbl.entries[key]; exists {
					t.Fatal("expired entry was not deleted by cooling()")
				}
			}

			tbl.record(key, class)
			ok, remaining := tbl.cooling(key)
			if !ok || remaining != cooldownBackoffBase {
				t.Fatalf("cooling() after restart = (%v, %v), want (true, %v)", ok, remaining, cooldownBackoffBase)
			}
			if got := tbl.entries[key].level; got != 1 {
				t.Fatalf("level after restart = %d, want 1", got)
			}
		})
	}
}

func TestCooldownTableFixed(t *testing.T) {
	cases := []struct {
		name  string
		class failureClass
		want  time.Duration
	}{
		{name: "long", class: classifyFailure(401, ""), want: 2 * time.Minute},
		{name: "short", class: classifyFailure(400, "request not allowed"), want: 5 * time.Second},
		{name: "transient", class: classifyFailure(503, ""), want: 30 * time.Second},
		{name: "zero fixed falls back to transient", class: failureClass{cool: true}, want: 30 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, _ := newCooldownTestTable()
			const key = "k"
			tbl.record(key, tc.class)
			ok, remaining := tbl.cooling(key)
			if !ok || remaining != tc.want {
				t.Fatalf("cooling() = (%v, %v), want (true, %v)", ok, remaining, tc.want)
			}
			if got := tbl.entries[key].level; got != 0 {
				t.Fatalf("level = %d, want 0", got)
			}
		})
	}
}

func TestCooldownTableFixedResetsBackoffLevel(t *testing.T) {
	tbl, _ := newCooldownTestTable()
	const key = "k"
	backoff := classifyFailure(429, "")
	tbl.record(key, backoff)
	tbl.record(key, backoff)
	if got := tbl.entries[key].level; got != 2 {
		t.Fatalf("level before fixed = %d, want 2", got)
	}

	fixed := classifyFailure(401, "")
	tbl.record(key, fixed)
	ok, remaining := tbl.cooling(key)
	if !ok || remaining != 2*time.Minute {
		t.Fatalf("cooling() after fixed = (%v, %v), want (true, 2m)", ok, remaining)
	}
	if got := tbl.entries[key].level; got != 0 {
		t.Fatalf("level after fixed = %d, want 0", got)
	}

	tbl.record(key, backoff)
	ok, remaining = tbl.cooling(key)
	if !ok || remaining != cooldownBackoffBase {
		t.Fatalf("cooling() after fixed then backoff = (%v, %v), want (true, %v)", ok, remaining, cooldownBackoffBase)
	}
	if got := tbl.entries[key].level; got != 1 {
		t.Fatalf("level after fixed then backoff = %d, want 1", got)
	}
}

func TestCooldownTableIgnoresRequestScoped(t *testing.T) {
	cases := []struct {
		name  string
		class failureClass
	}{
		{name: "400 generic", class: classifyFailure(400, "invalid field")},
		{name: "422", class: classifyFailure(422, "")},
		{name: "zero class", class: failureClass{}},
		{name: "explicit request scoped", class: failureClass{requestScoped: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, _ := newCooldownTestTable()
			const key = "k"
			tbl.record(key, tc.class)
			if ok, remaining := tbl.cooling(key); ok || remaining != 0 {
				t.Fatalf("cooling() = (%v, %v), want (false, 0)", ok, remaining)
			}
			if len(tbl.entries) != 0 {
				t.Fatalf("entries = %d, want 0", len(tbl.entries))
			}
		})
	}

	t.Run("leaves an existing cooldown untouched", func(t *testing.T) {
		tbl, _ := newCooldownTestTable()
		const key = "k"
		tbl.record(key, classifyFailure(429, ""))
		tbl.record(key, classifyFailure(400, "invalid field"))
		ok, remaining := tbl.cooling(key)
		if !ok || remaining != 2*time.Second {
			t.Fatalf("cooling() = (%v, %v), want (true, 2s)", ok, remaining)
		}
		if got := tbl.entries[key].level; got != 1 {
			t.Fatalf("level = %d, want 1", got)
		}
	})
}

func TestCooldownTableCoolingShrinksAndExpires(t *testing.T) {
	cases := []struct {
		name       string
		elapsed    time.Duration
		wantCool   bool
		wantRemain time.Duration
	}{
		{name: "start", elapsed: 0, wantCool: true, wantRemain: 30 * time.Second},
		{name: "after 10s", elapsed: 10 * time.Second, wantCool: true, wantRemain: 20 * time.Second},
		{name: "after 20s", elapsed: 20 * time.Second, wantCool: true, wantRemain: 10 * time.Second},
		{name: "one nanosecond before expiry", elapsed: 30*time.Second - time.Nanosecond, wantCool: true, wantRemain: time.Nanosecond},
		{name: "at expiry", elapsed: 30 * time.Second, wantCool: false, wantRemain: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl, clk := newCooldownTestTable()
			const key = "k"
			tbl.record(key, classifyFailure(503, ""))
			if tc.elapsed > 0 {
				clk.Advance(tc.elapsed)
			}
			ok, remaining := tbl.cooling(key)
			if ok != tc.wantCool || remaining != tc.wantRemain {
				t.Fatalf("cooling() = (%v, %v), want (%v, %v)", ok, remaining, tc.wantCool, tc.wantRemain)
			}
			if !tc.wantCool {
				if _, exists := tbl.entries[key]; exists {
					t.Fatal("expired entry was not deleted")
				}
			}
		})
	}
}

func TestCooldownTableClearAndClearAll(t *testing.T) {
	tbl, _ := newCooldownTestTable()
	tbl.record("a", classifyFailure(503, ""))
	tbl.record("b", classifyFailure(429, ""))

	tbl.clear("a")
	if ok, _ := tbl.cooling("a"); ok {
		t.Fatal("a still cooling after clear")
	}
	if ok, remaining := tbl.cooling("b"); !ok || remaining != 2*time.Second {
		t.Fatalf("b cooling() = (%v, %v), want (true, 2s)", ok, remaining)
	}
	tbl.clear("missing")

	tbl.clearAll()
	if len(tbl.entries) != 0 {
		t.Fatalf("entries = %d after clearAll, want 0", len(tbl.entries))
	}
	if ok, _ := tbl.cooling("b"); ok {
		t.Fatal("b still cooling after clearAll")
	}

	tbl.record("b", classifyFailure(429, ""))
	if got := tbl.entries["b"].level; got != 1 {
		t.Fatalf("level after clearAll then record = %d, want 1", got)
	}
}

func TestCooldownTablePrunesExpiredOnRecord(t *testing.T) {
	tbl, clk := newCooldownTestTable()
	tbl.record("short", classifyFailure(503, "")) // 30s
	tbl.record("long", classifyFailure(401, ""))  // 2m
	clk.Advance(31 * time.Second)
	tbl.record("fresh", classifyFailure(503, ""))

	if len(tbl.entries) != 2 {
		t.Fatalf("entries = %d, want 2 (long and fresh)", len(tbl.entries))
	}
	if _, ok := tbl.entries["short"]; ok {
		t.Fatal("expired entry short was not pruned on record")
	}
	if _, ok := tbl.entries["long"]; !ok {
		t.Fatal("live entry long was pruned on record")
	}
	if _, ok := tbl.entries["fresh"]; !ok {
		t.Fatal("new entry fresh missing")
	}
}

func TestCooldownTableConcurrentUse(t *testing.T) {
	tbl := newCooldownTable()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("k%d", i%4)
			for j := 0; j < 500; j++ {
				class := classifyFailure(429, "")
				tbl.record(key, class)
				tbl.cooling(key)
				if j%10 == 0 {
					tbl.clear(key)
				}
			}
			tbl.clearAll()
		}(i)
	}
	wg.Wait()
}
