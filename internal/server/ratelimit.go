package server

import (
	"sync"
	"time"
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
