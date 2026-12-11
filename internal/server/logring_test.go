package server

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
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
// within five seconds.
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

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCaptureLogsDoesNotDeadlock$", "-test.timeout=30s")
	cmd.Env = append(os.Environ(), captureLogsChildEnv+"=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		t.Fatalf("CaptureLogs then one line did not finish in 5s; the ring still reaches the handler it replaced:\n%s", head(out.String(), 2000))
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
