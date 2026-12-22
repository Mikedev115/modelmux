package server

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// keyBudgetError reports a refusal for one key's TPM, daily token or monthly
// USD cap. It mirrors modelLimitError so the auth layer can answer the same
// 429 shape with a precise code and Retry-After.
type keyBudgetError struct {
	key        string
	code       string
	message    string
	retryAfter time.Duration
}

func (e *keyBudgetError) Error() string { return e.message }

// keyBudgetUsage is a key's live utilization snapshot for the analytics rows.
type keyBudgetUsage struct {
	TPMUsed         int
	DailyTokensUsed int
	MonthlyUSDUsed  float64
}

type keyBudgetBucket struct {
	tpmLog   []tokenSample
	day      string
	dayTotal int
}

// keyBudgetTracker enforces per-key token and spend budgets across every
// authenticated route. Token logs and daily counters live in memory; monthly
// spend comes from analyticsStore's ledger so it survives a restart when
// events persist.
type keyBudgetTracker struct {
	mu        sync.Mutex
	buckets   map[string]*keyBudgetBucket
	analytics *analyticsStore
	now       func() time.Time
}

func newKeyBudgetTracker(analytics *analyticsStore) *keyBudgetTracker {
	return &keyBudgetTracker{
		buckets:   map[string]*keyBudgetBucket{},
		analytics: analytics,
		now:       time.Now,
	}
}

func (t *keyBudgetTracker) bucketLocked(key string, now time.Time) *keyBudgetBucket {
	b, ok := t.buckets[key]
	if !ok {
		b = &keyBudgetBucket{day: now.Format("2006-01-02")}
		t.buckets[key] = b
	}
	return b
}

func (t *keyBudgetTracker) pruneTPMLocked(b *keyBudgetBucket, now time.Time) int {
	cutoff := now.Add(-time.Minute)
	keep := b.tpmLog[:0]
	sum := 0
	for _, s := range b.tpmLog {
		if s.at.After(cutoff) {
			keep = append(keep, s)
			sum += s.tokens
		}
	}
	b.tpmLog = keep
	return sum
}

// recordTokens charges a finished request's total tokens against the key's
// 60-second TPM window and local-day counter. It runs whether or not analytics
// persistence is enabled.
func (t *keyBudgetTracker) recordTokens(keyName string, total int, now time.Time) {
	if keyName == "" || total <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.bucketLocked(keyName, now)
	today := now.Format("2006-01-02")
	if b.day != today {
		b.day = today
		b.dayTotal = 0
	}
	b.dayTotal += total
	b.tpmLog = append(b.tpmLog, tokenSample{at: now, tokens: total})
	t.pruneTPMLocked(b, now)
}

// check reports the first configured key budget that refuses this request.
// Check order is daily tokens, then TPM, then monthly USD; a refusal waits at
// least one second so Retry-After is always positive.
func (t *keyBudgetTracker) check(k Key, now time.Time) *keyBudgetError {
	if k.DailyTokens <= 0 && k.TPM <= 0 && k.MonthlyUSD <= 0 {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	b := t.bucketLocked(k.Name, now)
	today := now.Format("2006-01-02")
	if b.day != today {
		b.day = today
		b.dayTotal = 0
	}

	if k.DailyTokens > 0 && b.dayTotal >= k.DailyTokens {
		next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
		wait := next.Sub(now)
		if wait < time.Second {
			wait = time.Second
		}
		return &keyBudgetError{
			key:        k.Name,
			code:       "key_daily_tokens",
			message:    fmt.Sprintf("key %s has reached its daily token limit of %d tokens", k.Name, k.DailyTokens),
			retryAfter: wait,
		}
	}

	if k.TPM > 0 {
		used := t.pruneTPMLocked(b, now)
		if used >= k.TPM {
			wait := time.Second
			if len(b.tpmLog) > 0 {
				if rem := b.tpmLog[0].at.Add(time.Minute).Sub(now); rem > wait {
					wait = rem
				}
			}
			return &keyBudgetError{
				key:        k.Name,
				code:       "key_tpm_limit",
				message:    fmt.Sprintf("key %s has reached its %d tokens/minute limit; retry shortly", k.Name, k.TPM),
				retryAfter: wait,
			}
		}
	}

	if k.MonthlyUSD > 0 && t.analytics != nil {
		used := t.analytics.monthCost(k.Name, now)
		if used >= k.MonthlyUSD {
			next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location())
			wait := next.Sub(now)
			if wait < time.Second {
				wait = time.Second
			}
			return &keyBudgetError{
				key:        k.Name,
				code:       "key_monthly_budget",
				message:    fmt.Sprintf("key %s has reached its monthly budget of $%.2f", k.Name, k.MonthlyUSD),
				retryAfter: wait,
			}
		}
	}
	return nil
}

// recordKeyTokens charges a finished request's tokens to the authenticated key
// when the request carried one. Requests served without a key are not part of
// any key budget.
func (s *Server) recordKeyTokens(r *http.Request, total int) {
	if r == nil || total <= 0 {
		return
	}
	if e, ok := entryFrom(r.Context()); ok && e.k.Name != "" {
		s.keyBudgets.recordTokens(e.k.Name, total, s.keyBudgets.now())
	}
}

// usage returns the key's current TPM window, local-day token total and
// current-month spend.
func (t *keyBudgetTracker) usage(k Key, now time.Time) keyBudgetUsage {
	var out keyBudgetUsage
	t.mu.Lock()
	b, ok := t.buckets[k.Name]
	if ok {
		used := t.pruneTPMLocked(b, now)
		out.TPMUsed = used
		if b.day == now.Format("2006-01-02") {
			out.DailyTokensUsed = b.dayTotal
		}
	}
	t.mu.Unlock()
	if t.analytics != nil {
		out.MonthlyUSDUsed = t.analytics.monthCost(k.Name, now)
	}
	return out
}
