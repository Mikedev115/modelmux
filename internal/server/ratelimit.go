package server

import (
	"fmt"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// limiter is a token bucket for one key: rpm tokens a minute, refilled as
// time passes, spent one per request. It is hand-written because the module
// carries no dependencies, and than a bucket is all a hub this size needs.
type limiter struct {
	mu     sync.Mutex
	rate   float64 // tokens per second
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

// newLimiter builds the bucket for a key, or nil when the key has no limit.
func newLimiter(rpm int) *limiter {
	if rpm <= 0 {
		return nil
	}
	l := &limiter{
		rate:   float64(rpm) / 60,
		burst:  float64(rpm),
		tokens: float64(rpm),
		now:    time.Now,
	}
	l.last = l.now()
	return l
}

// take spends one token and reports how long the caller must wait when there
// is none. Zero means the request may go ahead.
func (l *limiter) take() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.tokens += now.Sub(l.last).Seconds() * l.rate
	l.last = now
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	if l.tokens >= 1 {
		l.tokens--
		return 0
	}
	need := (1 - l.tokens) / l.rate
	return time.Duration(need * float64(time.Second))
}

// dayCount caps what one key may send off this machine in a local day: the
// bill for a runaway client arrives later than the mistake that caused it.
type dayCount struct {
	mu    sync.Mutex
	limit int
	day   string
	n     int
	now   func() time.Time
}

func newDayCount(limit int) *dayCount {
	if limit <= 0 {
		return nil
	}
	d := &dayCount{limit: limit, now: time.Now}
	d.day = d.now().Format("2006-01-02")
	return d
}

// take spends one of today's requests and reports whether there was one left.
func (d *dayCount) take() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	day := d.now().Format("2006-01-02")
	if day != d.day {
		d.day = day
		d.n = 0
	}
	if d.n >= d.limit {
		return false
	}
	d.n++
	return true
}

// used returns today's count without spending one.
func (d *dayCount) used() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	day := d.now().Format("2006-01-02")
	if day != d.day {
		return 0
	}
	return d.n
}

// modelLimitError reports a per-model RPM, TPM, or daily token refusal.
type modelLimitError struct {
	model      string
	code       string
	message    string
	retryAfter time.Duration
}

func (e *modelLimitError) Error() string { return e.message }

type tokenSample struct {
	at     time.Time
	tokens int
}

type modelBucket struct {
	rpmCap   int
	rpm      *limiter
	tpmLog   []tokenSample
	day      string
	dayTotal int
}

// modelLimiter enforces live per-model RPM, TPM, and daily token caps across
// every provider kind. Caps are passed on each check from the live config so
// UI edits take effect on the very next request without restarting the hub.
type modelLimiter struct {
	mu      sync.Mutex
	buckets map[string]*modelBucket
	now     func() time.Time
}

func newModelLimiter() *modelLimiter {
	return &modelLimiter{
		buckets: map[string]*modelBucket{},
		now:     time.Now,
	}
}

func (ml *modelLimiter) clear() {
	ml.mu.Lock()
	ml.buckets = map[string]*modelBucket{}
	ml.mu.Unlock()
}

func (ml *modelLimiter) bucketLocked(model string) *modelBucket {
	b, ok := ml.buckets[model]
	if !ok {
		b = &modelBucket{day: ml.now().Format("2006-01-02")}
		ml.buckets[model] = b
	}
	return b
}

func (ml *modelLimiter) pruneTPMLocked(b *modelBucket, now time.Time) int {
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

// check admits one request for model under lim, returning a modelLimitError
// when RPM, TPM, or DailyTokens has been reached.
func (ml *modelLimiter) check(model string, lim config.ModelLimit) *modelLimitError {
	if lim.RPM <= 0 && lim.TPM <= 0 && lim.DailyTokens <= 0 {
		return nil
	}
	ml.mu.Lock()
	defer ml.mu.Unlock()

	now := ml.now()
	b := ml.bucketLocked(model)
	today := now.Format("2006-01-02")
	if b.day != today {
		b.day = today
		b.dayTotal = 0
	}

	if lim.DailyTokens > 0 && b.dayTotal >= lim.DailyTokens {
		return &modelLimitError{
			model:      model,
			code:       "model_daily_tokens",
			message:    fmt.Sprintf("%s has reached its daily token limit of %d tokens", model, lim.DailyTokens),
			retryAfter: 60 * time.Second,
		}
	}

	if lim.TPM > 0 {
		used := ml.pruneTPMLocked(b, now)
		if used >= lim.TPM {
			wait := time.Second
			if len(b.tpmLog) > 0 {
				if rem := b.tpmLog[0].at.Add(time.Minute).Sub(now); rem > wait {
					wait = rem
				}
			}
			return &modelLimitError{
				model:      model,
				code:       "model_tpm_limit",
				message:    fmt.Sprintf("%s has reached its %d tokens/minute limit; retry shortly", model, lim.TPM),
				retryAfter: wait,
			}
		}
	}

	if lim.RPM > 0 {
		if b.rpm == nil || b.rpmCap != lim.RPM {
			b.rpm = newLimiter(lim.RPM)
			b.rpm.now = ml.now
			b.rpm.last = now
			b.rpmCap = lim.RPM
		}
		if wait := b.rpm.take(); wait > 0 {
			return &modelLimitError{
				model:      model,
				code:       "model_rpm_limit",
				message:    fmt.Sprintf("%s has reached its %d requests/minute limit; retry shortly", model, lim.RPM),
				retryAfter: wait,
			}
		}
	}
	return nil
}

// recordTokens charges actual input+output tokens spent by a completed request
// against the model's TPM sliding window and daily token counter.
func (ml *modelLimiter) recordTokens(model string, totalTokens int) {
	if totalTokens <= 0 {
		return
	}
	ml.mu.Lock()
	defer ml.mu.Unlock()
	now := ml.now()
	b := ml.bucketLocked(model)
	today := now.Format("2006-01-02")
	if b.day != today {
		b.day = today
		b.dayTotal = 0
	}
	b.dayTotal += totalTokens
	b.tpmLog = append(b.tpmLog, tokenSample{at: now, tokens: totalTokens})
	ml.pruneTPMLocked(b, now)
}

// modelLimitUsage is the live utilization snapshot shown beside each model.
type modelLimitUsage struct {
	TPMUsed   int `json:"tpm_used,omitempty"`
	DailyUsed int `json:"daily_used,omitempty"`
}

func (ml *modelLimiter) usage(model string) modelLimitUsage {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	b, ok := ml.buckets[model]
	if !ok {
		return modelLimitUsage{}
	}
	now := ml.now()
	today := now.Format("2006-01-02")
	daily := b.dayTotal
	if b.day != today {
		daily = 0
	}
	return modelLimitUsage{
		TPMUsed:   ml.pruneTPMLocked(b, now),
		DailyUsed: daily,
	}
}
