package backend

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Routing asks every backend on every request which models it has, so one
// server that does not answer is paid for by requests that have nothing to do
// with it. These bound that price.
const (
	// connectTimeout bounds one TCP connect. Left to the operating system an
	// address nobody holds costs 21 seconds on Windows and longer on Linux.
	connectTimeout = 5 * time.Second
	// shelfPatience is how long a caller waits for a server that was fine the
	// last time it was asked.
	shelfPatience = 3 * time.Second
	// shelfPatienceDown is how long a caller waits for one that was not. A
	// server that is back answers a model list well inside it.
	shelfPatienceDown = 250 * time.Millisecond
	// shelfRetry is how long a failure stands before the server is asked again.
	shelfRetry = 2 * time.Second
	// shelfFetchLimit ends a fetch on a server that accepted and went quiet.
	shelfFetchLimit = 15 * time.Second
)

// upstreamTransport is shared by the adapters whose address the operator
// typed: a machine on the network that may be switched off.
var upstreamTransport = func() http.RoundTripper {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	t = t.Clone()
	t.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	return t
}()

// shelf is the model list of a server on the other side of a connection,
// remembered for ttl. One fetch runs at a time, apart from the requests that
// want it: they share its answer, and one that stops waiting does not end it
// for the others or for the next.
type shelf[T any] struct {
	ttl   time.Duration
	fetch func(context.Context) ([]T, error)

	mu       sync.Mutex
	items    []T
	fetched  time.Time // when items arrived; zero when there are none to use
	err      error     // what the last finished fetch failed with
	failedAt time.Time
	down     bool // the last answer was a failure, or somebody gave up waiting
	flight   chan struct{}
	started  time.Time
}

func (s *shelf[T]) get(ctx context.Context) ([]T, error) {
	s.mu.Lock()
	if !s.fetched.IsZero() && time.Since(s.fetched) < s.ttl {
		defer s.mu.Unlock()
		return slices.Clone(s.items), nil
	}
	if s.flight == nil {
		if s.err != nil && time.Since(s.failedAt) < shelfRetry {
			defer s.mu.Unlock()
			return nil, s.err
		}
		s.flight, s.started = make(chan struct{}), time.Now()
		go s.run(s.flight)
	}
	flight := s.flight
	patience := shelfPatience
	if s.down {
		patience = shelfPatienceDown
	}
	// Counted from when the fetch began, so a queue of requests does not pay
	// the wait one after another.
	wait := time.Until(s.started.Add(patience))
	s.mu.Unlock()

	var giveUp <-chan time.Time
	if _, ok := ctx.Deadline(); !ok {
		// A caller with a deadline of its own is testing this one server and
		// has said how long it will wait.
		t := time.NewTimer(max(wait, 0))
		defer t.Stop()
		giveUp = t.C
	}
	select {
	case <-flight:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.err != nil {
			return nil, s.err
		}
		return slices.Clone(s.items), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-giveUp:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = true
	if s.err != nil {
		return nil, s.err
	}
	if !s.fetched.IsZero() {
		// Slow is not gone: a server busy loading a model still has the models
		// it had a moment ago. The fetch under way settles which one it is.
		return slices.Clone(s.items), nil
	}
	return nil, fmt.Errorf("%w within %s", errNoAnswer, patience)
}

func (s *shelf[T]) run(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), shelfFetchLimit)
	defer cancel()
	items, err := s.fetch(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.items, s.fetched, s.err, s.failedAt, s.down = nil, time.Time{}, err, time.Now(), true
	} else {
		s.items, s.fetched, s.err, s.down = items, time.Now(), nil, false
	}
	s.flight = nil
	close(done)
}

// isDown reports whether the server was not answering when last asked.
func (s *shelf[T]) isDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.down
}

// forget makes the next get ask again.
func (s *shelf[T]) forget() {
	s.mu.Lock()
	s.fetched = time.Time{}
	s.mu.Unlock()
}
