package server

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// A hub on a network answers as many guesses as it is asked, and a bearer key
// is only as good as the number of guesses it can survive. The guard blocks
// one address that keeps presenting a wrong key, for a short while.
const (
	authFailLimit  = 10
	authFailWindow = time.Minute
)

type failureGuard struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	entries map[string]*failures
	now     func() time.Time
}

type failures struct {
	count int
	first time.Time
	until time.Time
}

func newFailureGuard(limit int, window time.Duration) *failureGuard {
	return &failureGuard{limit: limit, window: window, entries: map[string]*failures{}, now: time.Now}
}

// blocked reports how long this address must wait. Zero means it may try.
func (g *failureGuard) blocked(addr string) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.entries[addr]
	if e == nil {
		return 0
	}
	now := g.now()
	if e.until.After(now) {
		return e.until.Sub(now)
	}
	if now.Sub(e.first) > g.window {
		delete(g.entries, addr)
	}
	return 0
}

// fail counts one wrong key and starts a block once the limit is reached.
func (g *failureGuard) fail(addr string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	e := g.entries[addr]
	if e == nil || now.Sub(e.first) > g.window {
		e = &failures{first: now}
		g.entries[addr] = e
	}
	e.count++
	if e.count >= g.limit {
		e.count = 0
		e.first = now
		e.until = now.Add(g.window)
	}
}

// succeed forgets the address's failures: one good key is enough.
func (g *failureGuard) succeed(addr string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.entries, addr)
}

// clientAddr is the address the guard counts. A proxy in front of the hub
// would make every caller look like the proxy, which is why the hub does not
// read X-Forwarded-For: the honest answer is the connection's own address.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
