package backend

import (
	"maps"
	"slices"

	"github.com/Mikedev115/modelmux/internal/config"
)

// Adopt carries the running models of old over to next, which was built from a
// newer configuration of the same entry. Saving any setting rebuilds every
// backend; without this each save would stop every loaded model and cut every
// answer in progress, for a change that had nothing to do with them.
//
// It returns the backend to serve in next's place and a function that stops
// the models the new configuration changed or dropped. ok is false when there
// is nothing to carry over and old should be closed.
func Adopt(next, old Backend) (b Backend, retire func(), ok bool) {
	n, o := llamaOf(next), llamaOf(old)
	if n == nil || o == nil || n.name != o.name {
		return nil, nil, false
	}
	retire = o.apply(n)
	if p := prefixOf(next); p != "" {
		return Prefix(o, p), retire, true
	}
	return o, retire, true
}

func llamaOf(b Backend) *LlamaCPP {
	switch v := b.(type) {
	case *LlamaCPP:
		return v
	case *prefixed:
		return llamaOf(v.Backend)
	case *prefixedReady:
		return llamaOf(v.Backend)
	}
	return nil
}

func prefixOf(b Backend) string {
	switch v := b.(type) {
	case *prefixed:
		return v.prefix
	case *prefixedReady:
		return v.prefix
	}
	return ""
}

// sameProcess reports whether a llama-server started for a is the one b asks
// for. It compares the command line itself, so a field that starts to matter
// there cannot be forgotten here.
func sameProcess(a, b *config.LlamaModel) bool {
	return slices.Equal(llamaArgs(a), llamaArgs(b)) && maps.Equal(a.Env, b.Env)
}

// apply takes over the models and limits of next, a backend that never served.
// A model whose command line is unchanged keeps its process, its requests and
// its place; the rest are replaced. The replaced processes still run until the
// returned function is called, and their successors wait for it: the two may
// share a port.
func (b *LlamaCPP) apply(next *LlamaCPP) (retire func()) {
	b.mu.Lock()
	sameBin := b.limits.Load().bin == next.limits.Load().bin
	entries := make(map[string]*entry, len(next.order))
	order := make([]*entry, 0, len(next.order))
	var kept, fresh, retired []*entry
	for _, n := range next.order {
		e := b.entries[n.id]
		if e != nil && sameBin && sameProcess(e.spec(), n.spec()) {
			e.conf.Store(n.spec())
			kept = append(kept, e)
		} else {
			e = newEntry(b, *n.spec())
			e.starting = make(chan struct{})
			fresh = append(fresh, e)
		}
		entries[e.id] = e
		order = append(order, e)
	}
	for _, e := range b.order {
		if entries[e.id] != e {
			retired = append(retired, e)
		}
	}
	b.limits.Store(next.limits.Load())
	b.entries, b.order = entries, order
	b.leaving = append(slices.Clone(b.leaving), retired...)
	// The budget may have grown, or a waiter's model may be gone.
	b.notifyRoomLocked()
	b.mu.Unlock()

	for _, e := range kept {
		// An idle model counts down from the timeout it has now.
		e.mu.Lock()
		if e.inflight <= 0 {
			e.armIdleLocked()
		}
		e.mu.Unlock()
	}

	return func() {
		for _, e := range retired {
			e.retire()
		}
		b.mu.Lock()
		b.leaving = slices.DeleteFunc(slices.Clone(b.leaving), func(e *entry) bool { return slices.Contains(retired, e) })
		b.mu.Unlock()
		for _, e := range fresh {
			e.mu.Lock()
			close(e.starting)
			e.starting = nil
			e.mu.Unlock()
		}
		b.notifyRoom()
	}
}
