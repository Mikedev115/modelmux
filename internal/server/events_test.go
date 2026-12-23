package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lockedRecorder is httptest's recorder with a lock. The stream is written by
// the handler's own goroutine while the test reads what has arrived, and an
// unlocked recorder would be a data race the test run is meant to catch.
type lockedRecorder struct {
	mu  sync.Mutex
	rec *httptest.ResponseRecorder
}

func newLockedRecorder() *lockedRecorder {
	return &lockedRecorder{rec: httptest.NewRecorder()}
}

func (l *lockedRecorder) Header() http.Header { return l.rec.Header() }

func (l *lockedRecorder) WriteHeader(code int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rec.WriteHeader(code)
}

func (l *lockedRecorder) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rec.Body.Write(p)
}

// Flush is where the handler's frame becomes readable by the test; the
// recorder holds it in memory already, so there is nothing to push.
func (l *lockedRecorder) Flush() {}

func (l *lockedRecorder) body() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rec.Body.String()
}

func (l *lockedRecorder) contentType() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rec.Header().Get("Content-Type")
}

func (l *lockedRecorder) code() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rec.Code
}

// openEvents serves /hub/v1/events from its own goroutine, as a client would
// see it, and returns the handle that disconnects.
func openEvents(t *testing.T, s *Server, token string) (*lockedRecorder, context.CancelFunc, chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/hub/v1/events", nil).WithContext(ctx)
	req.Host = hubHost
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := newLockedRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Handler().ServeHTTP(rec, req)
	}()
	return rec, cancel, done
}

// freezeClock holds the clock the snapshot reads still. The snapshot carries
// the uptime in whole seconds, and a live clock would cross a second boundary
// mid-test and be a change the stream is right to report.
func freezeClock(s *Server) {
	now := time.Now()
	s.clock = func() time.Time { return now }
}

// fastEvents shortens the tick and keeps the ping out of the way, so a frame
// that arrives is a frame the stream meant to send.
func fastEvents(t *testing.T) {
	t.Helper()
	oldTick, oldPing := eventsInterval, eventsPing
	eventsInterval, eventsPing = 5*time.Millisecond, time.Hour
	t.Cleanup(func() { eventsInterval, eventsPing = oldTick, oldPing })
}

// frames is the complete frames in the body so far. A frame ends at a blank
// line, which is what the stream writes after its data.
func frames(body string) []string {
	parts := strings.Split(body, "\n\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func waitForFrames(t *testing.T, rec *lockedRecorder, want int) []string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := frames(rec.body()); len(got) >= want {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited for %d frames, body holds %q", want, rec.body())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestEventsSendsStateThenStaysQuiet is both halves of the contract: the first
// frame on connect is the state, and a hub that does not change sends nothing
// at all, however many ticks pass.
func TestEventsSendsStateThenStaysQuiet(t *testing.T) {
	s, _ := newTestServer("sesame")
	freezeClock(s)
	fastEvents(t)

	rec, cancel, done := openEvents(t, s, "sesame")

	first := waitForFrames(t, rec, 1)[0]
	if !strings.HasPrefix(first, "event: state\n") {
		t.Fatalf("first frame = %q, want it to start with event: state", first)
	}
	data, ok := strings.CutPrefix(first, "event: state\ndata: ")
	if !ok {
		t.Fatalf("first frame = %q, want one data line after the event line", first)
	}
	var snap struct {
		Machine struct {
			Version string `json:"version"`
		} `json:"machine"`
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(data), &snap); err != nil {
		t.Fatalf("the frame's data is not the state JSON: %v\n%s", err, data)
	}
	if snap.Machine.Version != "test" || len(snap.Models) != 1 || snap.Models[0].ID != "m1" {
		t.Fatalf("frame data = %s, want the hub's state", data)
	}
	if ct := rec.contentType(); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	if code := rec.code(); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}

	// Twenty ticks with nothing changed. The clock is held still, so there is
	// no legitimate change in this window.
	time.Sleep(20 * eventsInterval)
	if got := frames(rec.body()); len(got) != 1 {
		t.Fatalf("a hub that did not change sent %d frames, want 1: %q", len(got), rec.body())
	}

	// The client goes away, and the handler is what has to return.
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the handler did not return when the client disconnected")
	}
}

// A live clock advances the uptime on every tick. That alone is not a state
// change: the stream keeps one frame, still carrying the current uptime when
// something else changes.
func TestEventsIgnoresUptimeAlone(t *testing.T) {
	s, _ := newTestServer("sesame")
	fastEvents(t)
	base := time.Now()
	var ticks atomic.Int64
	s.clock = func() time.Time {
		return base.Add(time.Duration(ticks.Add(1)) * 2 * time.Second)
	}

	rec, cancel, done := openEvents(t, s, "sesame")
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("the handler did not return when the client disconnected")
		}
	}()

	first := waitForFrames(t, rec, 1)[0]
	deadline := time.Now().Add(2 * time.Second)
	for ticks.Load() < 20 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if got := ticks.Load(); got < 20 {
		t.Fatalf("only %d ticks passed, want at least 20", got)
	}
	time.Sleep(2 * eventsInterval)
	if got := frames(rec.body()); len(got) != 1 {
		t.Fatalf("a live uptime alone sent %d frames, want 1: %q", len(got), rec.body())
	}

	s.paused.Store(true)
	second := waitForFrames(t, rec, 2)[1]
	parse := func(frame string) (uptime int64, paused bool) {
		data, ok := strings.CutPrefix(frame, "event: state\ndata: ")
		if !ok {
			t.Fatalf("frame = %q, want state data", frame)
		}
		var snap struct {
			Machine struct {
				UptimeSeconds int64 `json:"uptime_s"`
			} `json:"machine"`
			Paused bool `json:"paused"`
		}
		if err := json.Unmarshal([]byte(data), &snap); err != nil {
			t.Fatalf("frame data %q: %v", data, err)
		}
		return snap.Machine.UptimeSeconds, snap.Paused
	}
	firstUp, firstPaused := parse(first)
	secondUp, secondPaused := parse(second)
	if secondUp <= firstUp || secondUp <= 0 {
		t.Fatalf("uptime_s = %d then %d, want the second frame to carry the advanced clock", firstUp, secondUp)
	}
	if firstPaused || !secondPaused {
		t.Fatalf("paused = %v then %v, want false then true", firstPaused, secondPaused)
	}
}

// TestEventsSpeaksWhenStateChanges is the other half of the same rule: the
// hash only suppresses a frame when the snapshot really is the same one.
func TestEventsSpeaksWhenStateChanges(t *testing.T) {
	s, _ := newTestServer("sesame")
	freezeClock(s)
	fastEvents(t)

	rec, cancel, done := openEvents(t, s, "sesame")
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("the handler did not return when the client disconnected")
		}
	}()

	waitForFrames(t, rec, 1)

	// Pause is part of the snapshot and atomic, so flipping it here cannot race
	// the snapshot the handler is building.
	s.paused.Store(true)

	second := waitForFrames(t, rec, 2)[1]
	if !strings.Contains(second, `"paused":true`) {
		t.Fatalf("second frame = %q, want the paused hub", second)
	}
}
