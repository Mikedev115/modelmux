package server

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Cooldown timings. A transient failure backs off from 2s, doubling per
// consecutive hit and capping at 5m; a fixed failure waits out one of the
// three set periods.
const (
	cooldownBackoffBase   = 2 * time.Second
	cooldownBackoffFactor = 2
	cooldownBackoffCap    = 5 * time.Minute
	cooldownMaxLevel      = 15

	cooldownFixedLong      = 2 * time.Minute
	cooldownFixedShort     = 5 * time.Second
	cooldownFixedTransient = 30 * time.Second
)

// failureClass is what a failed upstream response says about trying the same
// candidate again. requestScoped failures belong to one request (a bad body,
// too large a prompt), so they must never take a model out of rotation.
type failureClass struct {
	cool          bool
	backoff       bool
	fixed         time.Duration
	requestScoped bool
}

// classifyFailure maps an upstream status and body to its cooldown class.
// Text rules come first because providers often report quota and credential
// problems with a generic status; the status rules only see what the wording
// did not already explain.
func classifyFailure(status int, body string) failureClass {
	lower := strings.ToLower(body)

	switch {
	case strings.Contains(lower, "no credentials"):
		return failureClass{cool: true, fixed: cooldownFixedLong}
	case strings.Contains(lower, "request not allowed"):
		return failureClass{cool: true, fixed: cooldownFixedShort}
	case strings.Contains(lower, "improperly formed request"):
		return failureClass{cool: true, fixed: cooldownFixedLong}
	}

	for _, phrase := range []string{
		"rate limit",
		"too many requests",
		"rate_limit_exceeded",
		"tokens per minute",
		"requests per minute",
		"exceeded your current quota",
		"quota exceeded",
		"insufficient credit",
		"credit balance is too low",
		"capacity",
		"overloaded",
	} {
		if strings.Contains(lower, phrase) {
			return failureClass{cool: true, backoff: true}
		}
	}

	switch {
	case status == 401 || status == 402 || status == 403 || status == 404:
		return failureClass{cool: true, fixed: cooldownFixedLong}
	case status == 429:
		return failureClass{cool: true, backoff: true}
	case status >= 400 && status <= 499:
		return failureClass{requestScoped: true}
	default:
		return failureClass{cool: true, fixed: cooldownFixedTransient}
	}
}

// cooldownEntry is one key's state: when it may be tried again, and how many
// consecutive backoff hits put it there.
type cooldownEntry struct {
	until time.Time
	level int
}

// cooldownTable holds every candidate currently cooling. The zero key space is
// shared by callers; each table is created through newCooldownTable so now is
// set, and tests swap now for a fake clock.
type cooldownTable struct {
	mu      sync.Mutex
	entries map[string]cooldownEntry
	now     func() time.Time
}

func newCooldownTable() *cooldownTable {
	return &cooldownTable{
		entries: map[string]cooldownEntry{},
		now:     time.Now,
	}
}

func (c *cooldownTable) clock() time.Time {
	if c.now == nil {
		return time.Now()
	}
	return c.now()
}

// cooling reports whether key is still cooling and, if so, how much time is
// left. An entry whose until is not strictly after now is expired and removed.
func (c *cooldownTable) cooling(key string) (bool, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return false, 0
	}
	now := c.clock()
	if !e.until.After(now) {
		delete(c.entries, key)
		return false, 0
	}
	return true, e.until.Sub(now)
}

// record applies a classified failure to key. Classes that do not cool
// (requestScoped) are ignored. A backoff failure extends the current level and
// doubles its wait; a fixed failure replaces the entry and resets the level.
func (c *cooldownTable) record(key string, class failureClass) {
	if !class.cool {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	c.pruneLocked(now)

	if class.backoff {
		level := 1
		if e, ok := c.entries[key]; ok {
			level = e.level + 1
		}
		if level > cooldownMaxLevel {
			level = cooldownMaxLevel
		}
		c.entries[key] = cooldownEntry{
			until: now.Add(cooldownBackoffDuration(level)),
			level: level,
		}
		return
	}

	d := class.fixed
	if d <= 0 {
		d = cooldownFixedTransient
	}
	c.entries[key] = cooldownEntry{until: now.Add(d), level: 0}
}

// cooldownBackoffDuration is base * factor^(level-1), capped at 5m.
func cooldownBackoffDuration(level int) time.Duration {
	if level < 1 {
		level = 1
	}
	d := cooldownBackoffBase
	for i := 1; i < level; i++ {
		d *= cooldownBackoffFactor
		if d >= cooldownBackoffCap {
			return cooldownBackoffCap
		}
	}
	if d > cooldownBackoffCap {
		d = cooldownBackoffCap
	}
	return d
}

// pruneLocked drops every expired entry so the map stays bounded by the keys
// that failed recently rather than every key ever seen.
func (c *cooldownTable) pruneLocked(now time.Time) {
	for k, e := range c.entries {
		if !e.until.After(now) {
			delete(c.entries, k)
		}
	}
}

func (c *cooldownTable) clear(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *cooldownTable) clearAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[string]cooldownEntry{}
}

// coolingError is returned when every candidate for a model is inside a
// cooldown; retryAfter is the shortest remaining wait among them.
type coolingError struct {
	model      string
	retryAfter time.Duration
}

func (e *coolingError) Error() string {
	return fmt.Sprintf("every candidate for %s is cooling after a recent failure; retry in %ds",
		e.model, coolingRetryAfterSeconds(e.retryAfter))
}

// coolingRetryAfterSeconds rounds a wait up to whole seconds, at least 1, so
// a Retry-After header never tells the client to retry too early.
func coolingRetryAfterSeconds(d time.Duration) int {
	if d <= 0 {
		return 1
	}
	secs := d / time.Second
	if d%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		return 1
	}
	return int(secs)
}
