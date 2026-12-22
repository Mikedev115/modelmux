package backend

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func timed(f func()) time.Duration { t := time.Now(); f(); return time.Since(t) }

// A machine that is switched off used to cost every request the whole connect
// timeout, whichever backend the request was for.
func TestADeadServerCostsOneWait(t *testing.T) {
	var asked atomic.Int32
	s := &shelf[string]{ttl: time.Minute, fetch: func(ctx context.Context) ([]string, error) {
		asked.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	// Several requests arriving together share the first wait.
	first := timed(func() {
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				if _, err := s.get(context.Background()); err == nil || !strings.Contains(err.Error(), "no answer") {
					t.Errorf("err = %v, want no answer", err)
				}
			})
		}
		wg.Wait()
	})
	if first > shelfPatience+2*time.Second {
		t.Errorf("the first wait took %v, want about %v", first, shelfPatience)
	}
	if later := timed(func() {
		for range 20 {
			_, _ = s.get(context.Background())
		}
	}); later > time.Second {
		t.Errorf("20 later requests took %v, want them answered at once", later)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the server was asked %d times at once, want 1", n)
	}
}

func TestAServerThatComesBackIsUsedAgain(t *testing.T) {
	var up atomic.Bool
	s := &shelf[string]{ttl: time.Minute, fetch: func(context.Context) ([]string, error) {
		if !up.Load() {
			return nil, errors.New("connection refused")
		}
		return []string{"m1"}, nil
	}}
	if _, err := s.get(context.Background()); err == nil || !s.isDown() {
		t.Fatalf("err = %v, down = %v", err, s.isDown())
	}
	up.Store(true)
	if _, err := s.get(context.Background()); err == nil {
		t.Fatal("the failure was not remembered at all")
	}
	s.mu.Lock()
	s.failedAt = time.Now().Add(-shelfRetry)
	s.mu.Unlock()
	got, err := s.get(context.Background())
	if err != nil || len(got) != 1 || s.isDown() {
		t.Fatalf("got %v, %v, down = %v", got, err, s.isDown())
	}
}

// Ollama answers slowly while it loads a model. Its models are still there.
func TestASlowServerKeepsItsList(t *testing.T) {
	release := make(chan struct{})
	var slow atomic.Bool
	s := &shelf[string]{ttl: time.Minute, fetch: func(context.Context) ([]string, error) {
		if slow.Load() {
			<-release
		}
		return []string{"m1"}, nil
	}}
	if _, err := s.get(context.Background()); err != nil {
		t.Fatal(err)
	}
	slow.Store(true)
	s.mu.Lock()
	s.fetched = time.Now().Add(-time.Hour)
	s.down = true // skips the long first wait
	s.mu.Unlock()
	got, err := s.get(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v, want the list it had", got, err)
	}
	close(release)
}

// One client hanging up must not fail the others waiting on the same fetch.
func TestACancelledCallerDoesNotEndTheFetch(t *testing.T) {
	release := make(chan struct{})
	s := &shelf[string]{ttl: time.Minute, fetch: func(ctx context.Context) ([]string, error) {
		select {
		case <-release:
			return []string{"m1"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.get(gone); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	close(release)
	if got, err := s.get(context.Background()); err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
}
