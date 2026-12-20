package server

import (
	"fmt"
	"io"
	"strings"
	"sync"
)

// gate is admission control for one model on one backend. A llama-server
// queues a request it has no slot for, and every client in that queue waits
// out its own timeout; the gate refuses the ones over the cap instead, so the
// caller hears "not now" from the hub rather than a read timeout after the
// backend has already given up on it.
type gate struct {
	mu sync.Mutex
	n  map[string]int
}

func newGate() *gate { return &gate{n: map[string]int{}} }

// gateKey names one model on one backend. The NUL is what keeps ("a", "b\x00c")
// from being the same key as ("a\x00b", "c").
func gateKey(backend, model string) string { return backend + "\x00" + model }

// acquire takes one slot for key unless limit is positive and already reached.
// A limit of 0 (or less) admits everything and still counts, so the running
// route can report what is in flight on an uncapped model.
//
// The release is idempotent: an ordinary request releases twice — once from
// the handler's deferred release and once when the upstream body is closed —
// and a release that ran twice would hand the slot to a second request while
// the first still holds it.
func (g *gate) acquire(key string, limit int) (release func(), admitted bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if limit > 0 && g.n[key] >= limit {
		return nil, false
	}
	g.n[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if g.n[key] > 0 {
				g.n[key]--
			}
			g.mu.Unlock()
		})
	}, true
}

// inflight is how many requests hold a slot right now.
func (g *gate) inflight(key string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.n[key]
}

// snapshot is the in-flight count per model id, summed over the backends that
// serve it: a metrics label has room for one name, and a hub never serves one
// id from two backends at once in the same listing.
func (g *gate) snapshot() map[string]int {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string]int{}
	for key, n := range g.n {
		_, model, ok := strings.Cut(key, "\x00")
		if !ok || model == "" {
			continue
		}
		out[model] += n
	}
	return out
}

// releaseOnClose releases the slot when the upstream body is closed, which is
// the moment the backend is done with this request. Closing is not optional:
// every handler defers it, and a stream ends when the client goes away.
type releaseOnClose struct {
	io.ReadCloser
	release func()
}

func (r releaseOnClose) Close() error {
	err := r.ReadCloser.Close()
	r.release()
	return err
}

// concurrencyError says a model already has its configured number of requests
// in flight. It is not a backend failure: a retry a second later is expected to
// be served.
type concurrencyError struct {
	backend, model string
	limit          int
}

func (e *concurrencyError) Error() string {
	return fmt.Sprintf("%s on backend %s is at its concurrency_limit of %d; retry shortly", e.model, e.backend, e.limit)
}

// admit takes one slot for model on backend. The cap is read from the live
// configuration on every request, so an edit from the page applies without a
// restart.
func (s *Server) admit(backendName, model string) (release func(), limit int, admitted bool) {
	limit = s.limitFor(backendName, model)
	release, admitted = s.gate.acquire(gateKey(backendName, model), limit)
	if !admitted {
		s.metrics.reject(model)
		return nil, limit, false
	}
	return release, limit, true
}

// limitFor is the configured cap for one model on one backend; 0 is unlimited.
func (s *Server) limitFor(backendName, model string) int {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return 0
	}
	return s.cfg.LimitFor(backendName, model)
}

// checkModelLimit enforces live per-model RPM, TPM and daily token limits read
// from the current configuration.
func (s *Server) checkModelLimit(model string) *modelLimitError {
	s.cfgMu.Lock()
	cfg := s.cfg
	s.cfgMu.Unlock()
	if cfg == nil {
		return nil
	}
	lim := cfg.ModelLimitFor(model)
	if err := s.modelLimits.check(model, lim); err != nil {
		s.metrics.reject(model)
		return err
	}
	return nil
}
