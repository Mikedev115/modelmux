package server

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// selectorLatencyMinSamples is how many answered requests a target needs
// before latency can choose it. Below this a single cold load would look like
// the slowest model forever.
const selectorLatencyMinSamples = 5

// ewma is one target's recent latency: an exponential moving average with
// alpha 0.2 over the requests that were answered.
type ewma struct {
	avg float64
	n   int
}

// selectorState is the live runtime state of selectors: round-robin counters
// per selector name and latency estimates per resolved target id. It resets
// when the hub restarts.
type selectorState struct {
	mu  sync.Mutex
	rr  map[string]uint64
	lat map[string]*ewma
}

// selectorCandidate is one selector target that passed eligibility, with the
// canonical id, backend and priority the strategy compares.
type selectorCandidate struct {
	target   string
	id       string
	b        backend.Backend
	priority int
}

// pickTarget chooses the model a selector answers with, the size of the pool
// it chose from and a short reason for the log line.
//
// A warm selector takes a loaded target first because that request is answered
// now; a target whose backend only says it is ready comes next, because the
// process is up and just the model inside it still has to load; targets[0] last,
// because that answer never depends on what a backend can report this second.
// A pin selector always names targets[0]. The three newer strategies first drop
// targets that cannot serve this request and then keep the highest-priority
// group, so a lower-priority target is used only when every higher one is
// unavailable.
func (s *Server) pickTarget(ctx context.Context, name string, sel config.Selector) (string, int, string) {
	if len(sel.Targets) == 0 {
		// Normalize refuses an empty list; a spec built in code that skipped it
		// resolves to nothing rather than panicking on the index below.
		return "", 0, "no_targets"
	}
	switch sel.Strategy {
	case config.SelectorWarm:
		return s.pickWarmTarget(ctx, sel)
	case config.SelectorLeastBusy, config.SelectorLatency, config.SelectorRoundRobin:
		return s.pickStrategyTarget(ctx, name, sel)
	default:
		return sel.Targets[0], len(sel.Targets), "pin"
	}
}

// pickWarmTarget keeps the original warm rule unchanged: loaded target, then a
// backend that reports Ready, then targets[0]. Priority and eligibility do not
// apply to it.
func (s *Server) pickWarmTarget(ctx context.Context, sel config.Selector) (string, int, string) {
	loaded := map[string]bool{}
	list, _, _ := s.allModels(ctx)
	for _, m := range list {
		if m.Loaded {
			loaded[m.ID] = true
		}
	}
	for _, target := range sel.Targets {
		if loaded[s.alias(target)] {
			return target, len(sel.Targets), "loaded"
		}
	}
	for _, target := range sel.Targets {
		id := s.alias(target)
		b, err := s.resolve(ctx, id)
		if err != nil {
			continue
		}
		if rd, ok := b.(backend.Readiness); ok && rd.Ready(id) {
			return target, len(sel.Targets), "ready"
		}
	}
	return sel.Targets[0], len(sel.Targets), "fallback_first"
}

// pickStrategyTarget applies the eligibility rules, keeps the highest-priority
// eligible group and runs the strategy over that pool in Targets order.
func (s *Server) pickStrategyTarget(ctx context.Context, name string, sel config.Selector) (string, int, string) {
	eligible := s.selectorPool(ctx, sel)
	if len(eligible) == 0 {
		return sel.Targets[0], 0, "no_eligible_target"
	}
	pool := highestPriority(eligible)
	switch sel.Strategy {
	case config.SelectorLeastBusy:
		best := pool[0]
		bestN := s.inflight.countFor(best.id)
		for _, c := range pool[1:] {
			if n := s.inflight.countFor(c.id); n < bestN {
				best, bestN = c, n
			}
		}
		return best.target, len(pool), fmt.Sprintf("least_inflight=%d", bestN)
	case config.SelectorLatency:
		best := -1
		bestAvg := 0.0
		for i, c := range pool {
			avg, n := s.latencySample(c.id)
			if n < selectorLatencyMinSamples {
				continue
			}
			if best < 0 || avg < bestAvg {
				best, bestAvg = i, avg
			}
		}
		if best < 0 {
			return pool[0].target, len(pool), "no_latency_samples"
		}
		return pool[best].target, len(pool), fmt.Sprintf("lowest_latency_ms=%.1f", bestAvg)
	case config.SelectorRoundRobin:
		idx := s.nextRoundRobin(name, len(pool))
		return pool[idx].target, len(pool), fmt.Sprintf("round_robin_index=%d", idx)
	default:
		return pool[0].target, len(pool), "first"
	}
}

// selectorPool is the selector's targets that may answer this request, in
// Targets order: resolvable, reachable by the calling key, not paused when
// local, and not cooling under the same key the chat admission path uses.
func (s *Server) selectorPool(ctx context.Context, sel config.Selector) []selectorCandidate {
	cfg := s.configSnap()
	paused := s.paused.Load()
	k, hasKey := keyFrom(ctx)
	out := make([]selectorCandidate, 0, len(sel.Targets))
	for _, target := range sel.Targets {
		id := s.alias(target)
		b, err := s.resolve(ctx, id)
		if err != nil {
			continue
		}
		if hasKey && !k.mayReach(b, id) {
			continue
		}
		if paused && !backend.IsRemote(b) {
			continue
		}
		if s.cooldown != nil && s.cooldown.active(gateKey(b.Name(), id)) {
			continue
		}
		out = append(out, selectorCandidate{
			target:   target,
			id:       id,
			b:        b,
			priority: selectorTargetPriority(cfg, id, target),
		})
	}
	return out
}

// selectorTargetPriority reads model_settings.<id>.priority for a target. The
// qualified id (after alias/prefix, what IsModelDisabled and the rest of the
// gateway check) is looked up first; the configured target id is the fallback
// for a setting written against the unqualified name.
func selectorTargetPriority(cfg *config.Config, qualified, target string) int {
	if cfg == nil || len(cfg.ModelSettings) == 0 {
		return 0
	}
	if ms, ok := cfg.ModelSettings[qualified]; ok {
		return ms.Priority
	}
	if ms, ok := cfg.ModelSettings[target]; ok {
		return ms.Priority
	}
	return 0
}

// highestPriority keeps only the targets in the highest priority group,
// preserving their order in the selector.
func highestPriority(pool []selectorCandidate) []selectorCandidate {
	best := pool[0].priority
	for _, c := range pool[1:] {
		if c.priority > best {
			best = c.priority
		}
	}
	out := make([]selectorCandidate, 0, len(pool))
	for _, c := range pool {
		if c.priority == best {
			out = append(out, c)
		}
	}
	return out
}

// nextRoundRobin advances the named selector's counter and returns the index
// into a pool of n targets.
func (s *Server) nextRoundRobin(name string, n int) int {
	st := &s.selState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.rr == nil {
		st.rr = map[string]uint64{}
	}
	c := st.rr[name]
	st.rr[name] = c + 1
	return int(c % uint64(n))
}

// observeLatency feeds one answered request's elapsed time into the target's
// EWMA. alpha is 0.2; the first sample seeds the average.
func (s *Server) observeLatency(targetID string, ms float64) {
	if targetID == "" {
		return
	}
	if ms < 0 {
		ms = 0
	}
	st := &s.selState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.lat == nil {
		st.lat = map[string]*ewma{}
	}
	e := st.lat[targetID]
	if e == nil {
		e = &ewma{}
		st.lat[targetID] = e
	}
	if e.n == 0 {
		e.avg = ms
	} else {
		e.avg = 0.8*e.avg + 0.2*ms
	}
	e.n++
}

// latencySample returns the target's EWMA and sample count.
func (s *Server) latencySample(targetID string) (float64, int) {
	st := &s.selState
	st.mu.Lock()
	defer st.mu.Unlock()
	e := st.lat[targetID]
	if e == nil {
		return 0, 0
	}
	return e.avg, e.n
}

// observeAnswered records latency only for a request the chosen backend
// answered successfully; refusals and upstream errors must not feed the
// selector's latency estimate.
func (s *Server) observeAnswered(targetID string, status int, started time.Time) {
	if targetID == "" || status < 200 || status >= 300 {
		return
	}
	s.observeLatency(targetID, float64(time.Since(started).Milliseconds()))
}

// countFor is how many requests for model are in flight right now, without
// changing the registry's existing tracking.
func (i *inflightRegistry) countFor(model string) int {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	n := 0
	for _, e := range i.live {
		if e.model == model {
			n++
		}
	}
	return n
}

// active reports whether key is cooling right now without pruning expired
// entries, so selector eligibility can read the table without side effects.
func (c *cooldownTable) active(key string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	return ok && e.until.After(c.clock())
}
