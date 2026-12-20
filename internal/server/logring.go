package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// logLines is how many lines the hub keeps: enough for the last few requests
// and the failure that caused them, small enough that a hub serving for weeks
// does not grow.
const logLines = 1000

// defaultLogLimit and maxLogLimit bound one read of the tail.
const (
	defaultLogLimit = 200
	maxLogLimit     = 1000
)

// logRing is a bounded buffer of formatted log lines. It is written by the
// logger and read by the logs route at the same time, so every access is under
// the mutex.
type logRing struct {
	mu    sync.Mutex
	lines []string
	next  int
	full  bool
}

func newLogRing(size int) *logRing {
	if size < 1 {
		size = 1
	}
	return &logRing{lines: make([]string, size)}
}

func (l *logRing) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines[l.next] = line
	l.next = (l.next + 1) % len(l.lines)
	if l.next == 0 {
		l.full = true
	}
}

func (l *logRing) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.lines {
		l.lines[i] = ""
	}
	l.next = 0
	l.full = false
}

// tail is at most n lines, oldest first.
func (l *logRing) tail(n int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := l.next
	if l.full {
		total = len(l.lines)
	}
	if n > total {
		n = total
	}
	if n <= 0 {
		return nil
	}
	start := l.next - n
	if start < 0 {
		start += len(l.lines)
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, l.lines[(start+i)%len(l.lines)])
	}
	return out
}

// liveLogs is the ring CaptureLogs installed. A server reads it unless a test
// gave that server a ring of its own.
var liveLogs atomic.Pointer[logRing]

// liveLogLevel controls the process stderr logger level dynamically from Settings.
var liveLogLevel = new(slog.LevelVar)

// SetLogLevel updates the process logger level immediately without restart.
func SetLogLevel(level string) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		liveLogLevel.Set(slog.LevelDebug)
	case "warn", "warning":
		liveLogLevel.Set(slog.LevelWarn)
	case "error":
		liveLogLevel.Set(slog.LevelError)
	default:
		liveLogLevel.Set(slog.LevelInfo)
	}
}

// CaptureLogs keeps the process's log tail in a bounded ring so /hub/v1/logs
// can answer with it. The ring is the tee: it feeds the ring and a terminal
// handler that writes to stderr, which is where the handler it replaces wrote
// anyway.
func CaptureLogs() {
	if liveLogs.Load() != nil {
		return
	}
	ring := newLogRing(logLines)
	slog.SetDefault(slog.New(newRingHandler(stderrHandler(), ring)))
	liveLogs.Store(ring)
}

// stderrHandler is the end of the chain, and it must never be the handler the
// process already had. That one is Go's log-backed default: it writes through
// log.Output, which looks up log.Default() — this ring again — and relocks the
// mutex log.Output is already holding. The first line logged after CaptureLogs
// then dies with "all goroutines are asleep - deadlock!", before the hub binds.
// Info is the level because nothing in the hub sets another.
func stderrHandler() slog.Handler {
	return slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: liveLogLevel})
}

// logSink turns each record the text handler writes into one ring line. The
// text handler writes a whole record in one Write under its own lock, so a
// derived handler (With, WithGroup) sharing this sink cannot interleave two
// records into one line.
type logSink struct{ ring *logRing }

func (s logSink) Write(p []byte) (int, error) {
	s.ring.add(strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}

// ringHandler feeds the ring and the handler the process was started with.
type ringHandler struct {
	next slog.Handler
	text slog.Handler
}

func newRingHandler(next slog.Handler, ring *logRing) *ringHandler {
	return &ringHandler{next: next, text: slog.NewTextHandler(logSink{ring: ring}, nil)}
}

// Enabled is true for every level: the ring is what an operator reads to find
// out why a request failed, and a handler the process filters out is the one
// they will want.
func (h *ringHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *ringHandler) Handle(ctx context.Context, r slog.Record) error {
	rec := r.Clone()
	// The ring is a tail, not an archive: the line's place in the file is the
	// time, and repeating a timestamp in every line only eats width.
	rec.Time = time.Time{}
	_ = h.text.Handle(ctx, rec)
	return h.next.Handle(ctx, r)
}

func (h *ringHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &ringHandler{next: h.next.WithAttrs(as), text: h.text.WithAttrs(as)}
}

func (h *ringHandler) WithGroup(name string) slog.Handler {
	return &ringHandler{next: h.next.WithGroup(name), text: h.text.WithGroup(name)}
}

// requestLog is where a request line is written: the process logger, which
// carries the ring CaptureLogs installed, or the ring a test pointed this server
// at — so a line written under test is the line /hub/v1/logs would have shown.
// Without that seam a handler's own line could land nowhere a test can read.
func (s *Server) requestLog() *slog.Logger {
	if s.logs == nil {
		return slog.Default()
	}
	return slog.New(newRingHandler(slog.NewTextHandler(io.Discard, nil), s.logs))
}

// logsHandler is the tail of the hub log as text: what every request line and
// every warning said, in the order it said it.
func (s *Server) logsHandler(w http.ResponseWriter, r *http.Request) {
	ring := s.logs
	if ring == nil {
		ring = liveLogs.Load()
	}
	limit := defaultLogLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxLogLimit {
		limit = maxLogLimit
	}
	var b strings.Builder
	if ring != nil {
		for _, line := range ring.tail(limit) {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(b.String()))
}
