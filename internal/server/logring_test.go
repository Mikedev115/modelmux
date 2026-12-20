package server

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// captureLogsChildEnv re-enters this test as the child process. The child is a
// fresh test binary, so it still carries the handler Go starts a program with:
// the log-backed default, which is the one CaptureLogs must not reuse.
const captureLogsChildEnv = "MODELMUX_TEST_CAPTURE_LOGS_CHILD"

// captureLogsMarker is the one line the child logs after CaptureLogs.
const captureLogsMarker = "first-line-after-capture-logs"

// TestCaptureLogsDoesNotDeadlock is the regression test for a startup hang:
// CaptureLogs used to tee onto the handler it replaced. That handler is Go's
// log-backed default, so a record reached log.Output, which looks up
// log.Default() — the logger wrapping the same ring — and relocks the mutex
// log.Output already holds. The first line after CaptureLogs then died with
// "fatal error: all goroutines are asleep - deadlock!", before the listener
// bound. Unit tests missed it because they hand the ring a TextHandler(io.Discard)
// sink. This runs the real thing in a subprocess: it must log one line and exit 0
// within twenty seconds. A race-instrumented test binary starts slowly on
// Windows, so the deadline leaves room for startup; a real deadlock still aborts
// the child immediately with the runtime's deadlock dump.
func TestCaptureLogsDoesNotDeadlock(t *testing.T) {
	if os.Getenv(captureLogsChildEnv) == "1" {
		CaptureLogs()
		slog.Info(captureLogsMarker)
		ring := liveLogs.Load()
		if ring == nil {
			fmt.Fprintln(os.Stderr, "CaptureLogs installed no ring")
			os.Exit(3)
		}
		if !strings.Contains(strings.Join(ring.tail(4), "\n"), captureLogsMarker) {
			fmt.Fprintln(os.Stderr, "the ring did not keep the line that was logged")
			os.Exit(4)
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCaptureLogsDoesNotDeadlock$", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), captureLogsChildEnv+"=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		t.Fatalf("CaptureLogs then one line did not finish in 20s; the ring still reaches the handler it replaced:\n%s", head(out.String(), 2000))
	case err != nil:
		hint := ""
		if strings.Contains(out.String(), "all goroutines are asleep - deadlock!") {
			hint = " (the log-backed default handler was reused: log.Output relocked the mutex CaptureLogs' ring already held)"
		}
		t.Fatalf("one line logged after CaptureLogs killed the process: %v%s\n%s", err, hint, head(out.String(), 2000))
	case !strings.Contains(out.String(), captureLogsMarker):
		t.Fatalf("the child exited without writing the line to stderr, so it proved nothing:\n%s", head(out.String(), 2000))
	}
}

// head keeps a failure message readable: the deadlock dump is long and its
// first line is the one that names the cause.
func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…"
}

func TestLogsLimitEdges(t *testing.T) {
	s, _ := newTestServer("")
	ring := newLogRing(1200)
	s.logs = ring
	for i := 0; i < 1200; i++ {
		ring.add(fmt.Sprintf("line-%04d", i))
	}

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{"missing uses default", "", defaultLogLimit},
		{"zero uses default", "?limit=0", defaultLogLimit},
		{"negative uses default", "?limit=-1", defaultLogLimit},
		{"non-numeric uses default", "?limit=abc", defaultLogLimit},
		{"above cap", "?limit=100000", maxLogLimit},
		{"small limit", "?limit=3", 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := do(t, s, http.MethodGet, "/hub/v1/logs"+c.query, "", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("logs: %d %s", rec.Code, rec.Body)
			}
			body := rec.Body.String()
			if got := strings.Count(body, "\n"); got != c.want {
				t.Fatalf("returned %d lines, want %d", got, c.want)
			}
			if !strings.Contains(body, "line-1199") {
				t.Fatalf("tail does not end at the newest line: %q", body)
			}
		})
	}

	rec := do(t, s, http.MethodGet, "/hub/v1/logs", "", "")
	body := rec.Body.String()
	if !strings.Contains(body, "line-1000") || strings.Contains(body, "line-0999") {
		t.Fatalf("default tail is not the last 200 lines: %q", body)
	}
}

func TestLogRingZeroAndWrapOrder(t *testing.T) {
	r := newLogRing(0)
	r.add("a")
	r.add("b")
	if got := r.tail(10); len(got) != 1 || got[0] != "b" {
		t.Fatalf("newLogRing(0) tail = %q, want [b]", got)
	}
	if got := r.tail(0); got != nil {
		t.Fatalf("tail(0) = %q, want nil", got)
	}

	r4 := newLogRing(4)
	for i := 1; i <= 6; i++ {
		r4.add(fmt.Sprintf("%d", i))
	}
	if got := strings.Join(r4.tail(3), ","); got != "4,5,6" {
		t.Fatalf("wrapped tail(3) = %q, want 4,5,6", got)
	}
	if got := strings.Join(r4.tail(4), ","); got != "3,4,5,6" {
		t.Fatalf("wrapped tail(4) = %q, want 3,4,5,6", got)
	}
	if got := strings.Join(r4.tail(10), ","); got != "3,4,5,6" {
		t.Fatalf("wrapped tail(10) = %q, want 3,4,5,6", got)
	}

	r5 := newLogRing(5)
	r5.add("x")
	r5.add("y")
	if got := strings.Join(r5.tail(5), ","); got != "x,y" {
		t.Fatalf("partly filled tail = %q, want x,y", got)
	}
}

func TestCaptureLogsTwiceIsIdempotent(t *testing.T) {
	oldLogger, oldRing := slog.Default(), liveLogs.Load()
	liveLogs.Store(nil)
	t.Cleanup(func() {
		slog.SetDefault(oldLogger)
		liveLogs.Store(oldRing)
	})

	CaptureLogs()
	ring := liveLogs.Load()
	if ring == nil {
		t.Fatal("CaptureLogs installed no ring")
	}
	logger := slog.Default()
	CaptureLogs()
	if liveLogs.Load() != ring {
		t.Fatal("second CaptureLogs replaced the ring")
	}
	if slog.Default() != logger {
		t.Fatal("second CaptureLogs replaced the logger")
	}
	slog.Info("capture-twice-marker")
	if lines := strings.Join(ring.tail(5), "\n"); !strings.Contains(lines, "capture-twice-marker") {
		t.Fatalf("the installed ring did not keep a line: %q", lines)
	}
}
