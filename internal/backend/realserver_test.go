package backend

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// TestRealLlamaServerServesAndUnloadsWhenIdle is the end-to-end test the README
// promises: a real llama-server starts, answers one streamed generation, and is
// stopped by the idle timeout.
//
// It skips unless both variables name a binary and weights, because a checkout
// has neither, and a test that needs a multi-gigabyte GGUF to pass is one
// everybody learns to skip anyway.
func TestRealLlamaServerServesAndUnloadsWhenIdle(t *testing.T) {
	bin := os.Getenv("MODELMUX_LLAMA_SERVER")
	gguf := os.Getenv("MODELMUX_GGUF")
	if bin == "" || gguf == "" {
		t.Skip("set MODELMUX_LLAMA_SERVER and MODELMUX_GGUF to run against a real server")
	}
	const idle = 2 * time.Second
	port := freePort(t)
	b := NewLlamaCPP("real", bin, idle, 10*time.Second, 0, []config.LlamaModel{{
		ID: "e2e", Path: gguf, Port: port, Ctx: 512,
	}})
	defer b.Close()

	body := []byte(`{"model":"e2e","stream":true,"max_tokens":16,"messages":[{"role":"user","content":"Reply with the single word ok."}]}`)
	resp, err := b.OpenChat(context.Background(), "e2e", body)
	if err != nil {
		t.Fatalf("chat against a real llama-server: %v", err)
	}
	answer, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read the stream: %v", readErr)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat answered %s: %s", resp.Status, answer)
	}
	if len(answer) == 0 || !strings.Contains(string(answer), "data:") {
		t.Fatalf("the answer is not a stream: %q", answer)
	}

	// Closing the answer is what starts the idle timer, so the wait begins
	// here. The port must stop accepting once the process is gone; polling
	// rather than one look, because the stop is graceful and takes a moment.
	time.Sleep(idle + time.Second)
	deadline := time.Now().Add(20 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 250*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("llama-server still listens on port %d well past idle_timeout %s: the idle stop did not run", port, idle)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// freePort asks the kernel for a port and gives it back. The gap before
// llama-server binds it is a race a test can live with.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
