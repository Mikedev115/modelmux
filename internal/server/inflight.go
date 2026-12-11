package server

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// inflightRegistry is the operator's handle on what the hub is doing right
// now: one entry per request already dispatched to a backend, and a cancel
// that stops exactly one of them instead of the whole hub.
//
// Only the model-dispatched routes register. The admin routes and /upstream
// are the operator's own calls, and a request the hub cannot cancel is worse
// than one it never offered to: cancelling a config write halfway through
// would leave hub.json half saved, and an Ollama-native request is relayed
// under a shape this registry does not own.
type inflightRegistry struct {
	seq atomic.Int64

	mu   sync.Mutex
	live map[string]inflightEntry
}

type inflightEntry struct {
	model  string
	seq    int64
	cancel context.CancelFunc
}

func newInflight() *inflightRegistry {
	return &inflightRegistry{live: map[string]inflightEntry{}}
}

// idSafe keeps a model id inside one URL path segment. A model id may carry a
// "/" (a prefix is only restricted to letters, digits and a colon, but a node
// is free in what it serves), and the cancel route addresses one segment, so
// an id built straight from it would be an id nobody could cancel.
var idSafe = strings.NewReplacer("/", "_", `\`, "_")

// track registers one dispatched request and returns the id an operator
// cancels it by, the context the backend call must use, and the release.
//
// done is idempotent, because a handler defers it and an error path may reach
// the end twice; the second call must not delete an entry a later request has
// since taken, and it must not run the cancel twice.
func (i *inflightRegistry) track(parent context.Context, model string) (string, context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	n := i.seq.Add(1)
	id := idSafe.Replace(model) + "-" + strconv.FormatInt(n, 10)

	i.mu.Lock()
	i.live[id] = inflightEntry{model: model, seq: n, cancel: cancel}
	i.mu.Unlock()

	var once sync.Once
	done := func() {
		once.Do(func() {
			i.mu.Lock()
			delete(i.live, id)
			i.mu.Unlock()
			cancel()
		})
	}
	return id, ctx, done
}

// cancel aborts the request with that id and forgets it, so an id names one
// request once: a second cancel is a 404 rather than a second abort of
// whatever arrived next. It reports whether there was such a request.
func (i *inflightRegistry) cancel(id string) bool {
	i.mu.Lock()
	e, ok := i.live[id]
	if ok {
		delete(i.live, id)
	}
	i.mu.Unlock()
	if !ok {
		return false
	}
	// Outside the lock: cancelling runs the context's own callbacks, and the
	// request's deferred done takes this lock as it returns.
	e.cancel()
	return true
}

// count is how many requests are registered right now.
func (i *inflightRegistry) count() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.live)
}

// ids is the live ids of one model, oldest first, so the running route can
// name the request an operator would cancel without a second listing route.
func (i *inflightRegistry) ids(model string) []string {
	type pair struct {
		id  string
		seq int64
	}
	i.mu.Lock()
	pairs := make([]pair, 0, len(i.live))
	for id, e := range i.live {
		if e.model == model {
			pairs = append(pairs, pair{id: id, seq: e.seq})
		}
	}
	i.mu.Unlock()
	sort.Slice(pairs, func(a, b int) bool { return pairs[a].seq < pairs[b].seq })
	out := make([]string, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, p.id)
	}
	return out
}

// inflightCancel stops one dispatched request. The backend call is made with
// the context this cancels, so the upstream connection closes, the concurrency
// slot is released, and the client sees the error the handler already gives a
// failed backend rather than a stream that stops without explanation.
func (s *Server) inflightCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.inflight.cancel(id) {
		writeError(w, http.StatusNotFound, "invalid_request_error", "inflight_not_found",
			"no request is in flight under that id: it finished, it was already cancelled, or the hub has restarted since it started")
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]string{"cancelled": id})
}
