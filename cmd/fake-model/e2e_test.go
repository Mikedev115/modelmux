package main_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// buildFake compiles this command once per test and returns the binary. The
// test's working directory is the package directory, so "." is cmd/fake-model.
func buildFake(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go is not on PATH, cannot build the fake: %v", err)
	}
	name := "fake-model"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build fake-model: %v\n%s", err, out)
	}
	return bin
}

// syncBuffer collects a child's stderr while the test may be reading it; a
// plain bytes.Buffer races between exec's copier and the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startFake runs the binary and returns its address, read from the one line it
// prints on stdout, plus the process so a caller can stop it.
func startFake(t *testing.T, bin string, args ...string) (addr string, cmd *exec.Cmd) {
	t.Helper()
	cmd = exec.Command(bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake-model: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return awaitListening(t, stdout, stderr), cmd
}

// awaitListening is the 5s bound on the startup line: a server that never says
// where it listens must fail the test, not hang it.
func awaitListening(t *testing.T, r io.Reader, stderr *syncBuffer) string {
	t.Helper()
	type result struct {
		addr string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if rest, ok := strings.CutPrefix(sc.Text(), "listening "); ok {
				ch <- result{addr: rest}
				return
			}
		}
		ch <- result{err: fmt.Errorf("stdout ended without a listening line (%v)", sc.Err())}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("%v; stderr: %s", res.err, stderr.String())
		}
		return res.addr
	case <-time.After(5 * time.Second):
		t.Fatalf("no listening line within 5s; stderr: %s", stderr.String())
		return ""
	}
}

func getBody(t *testing.T, client *http.Client, method, url string, body string) (int, []byte, http.Header) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, url, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, url, err)
	}
	return resp.StatusCode, out, resp.Header
}

func TestFakeModelServes(t *testing.T) {
	bin := buildFake(t)
	addr, _ := startFake(t, bin, "--port", "0", "--load-ms", "1000", "--progress-steps", "2", "-m", "ignored.gguf", "-c", "512", "-ngl", "99", "--jinja")
	base := "http://" + addr
	client := &http.Client{Timeout: 3 * time.Second}

	// /health reports loading before it reports ready, which is the contract
	// backend startProcess polls.
	deadline := time.Now().Add(5 * time.Second)
	sawLoading := false
	var lastStatus int
	var lastBody []byte
	for {
		status, body, _ := getBody(t, client, http.MethodGet, base+"/health", "")
		lastStatus, lastBody = status, body
		if status == http.StatusOK {
			break
		}
		var loading struct {
			Progress *float64 `json:"progress"`
			Message  string   `json:"message"`
		}
		if err := json.Unmarshal(body, &loading); err != nil {
			t.Fatalf("/health answered %d with a body that is not JSON: %s", status, body)
		}
		if loading.Progress == nil || loading.Message != "loading" {
			t.Fatalf("/health 503 does not carry a progress and a message: %s", body)
		}
		sawLoading = true
		if time.Now().After(deadline) {
			t.Fatalf("/health still %d after 5s: %s", status, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawLoading {
		t.Fatal("/health went straight to ready with -load-ms 1000; the loading path was not exercised")
	}
	var ready map[string]any
	if err := json.Unmarshal(lastBody, &ready); err != nil || ready["status"] != "ok" {
		t.Fatalf("/health 200 body = %d %s, want {\"status\":\"ok\"}", lastStatus, lastBody)
	}

	status, body, _ := getBody(t, client, http.MethodGet, base+"/v1/models", "")
	if status != http.StatusOK || !strings.Contains(string(body), `"fake-model"`) {
		t.Fatalf("/v1/models = %d %s", status, body)
	}

	// A streaming chat: SSE frames, the configured text, then [DONE].
	status, body, header := getBody(t, client, http.MethodPost, base+"/v1/chat/completions",
		`{"model":"fake-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK {
		t.Fatalf("streaming chat = %d %s", status, body)
	}
	if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("streaming chat Content-Type = %q, want text/event-stream", ct)
	}
	text := string(body)
	if !strings.HasSuffix(text, "data: [DONE]\n\n") {
		t.Fatalf("streaming chat does not end with data: [DONE]: %q", text)
	}
	frames := strings.Split(strings.TrimSuffix(text, "data: [DONE]\n\n"), "\n\n")
	chunks := 0
	for _, frame := range frames {
		payload, ok := strings.CutPrefix(frame, "data: ")
		if !ok {
			continue
		}
		var chunk struct {
			Object  string `json:"object"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("SSE frame is not JSON: %q: %v", payload, err)
		}
		if chunk.Object != "chat.completion.chunk" {
			t.Fatalf("SSE frame object = %q, want chat.completion.chunk", chunk.Object)
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content == "ok" {
				chunks++
			}
		}
	}
	if chunks != 1 {
		t.Fatalf("SSE carried the chat text in %d frames, want 1: %q", chunks, text)
	}

	// Non-stream chat, and the shapes the other order paths read.
	status, body, _ = getBody(t, client, http.MethodPost, base+"/v1/chat/completions",
		`{"model":"fake-model","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusOK || !strings.Contains(string(body), `"object":"chat.completion"`) || !strings.Contains(string(body), `"content":"ok"`) {
		t.Fatalf("non-stream chat = %d %s", status, body)
	}
	status, body, _ = getBody(t, client, http.MethodPost, base+"/v1/embeddings", `{"model":"fake-model","input":"hi"}`)
	if status != http.StatusOK || !strings.Contains(string(body), `"embedding"`) {
		t.Fatalf("/v1/embeddings = %d %s", status, body)
	}
	status, body, _ = getBody(t, client, http.MethodPost, base+"/v1/rerank", `{"model":"fake-model","query":"q","documents":["a","b"]}`)
	if status != http.StatusOK || !strings.Contains(string(body), `"relevance_score"`) || !strings.Contains(string(body), `"results"`) {
		t.Fatalf("/v1/rerank = %d %s", status, body)
	}
	status, body, _ = getBody(t, client, http.MethodPost, base+"/v1/responses", `{"model":"fake-model","input":"hi"}`)
	if status != http.StatusOK || !strings.Contains(string(body), `"id"`) {
		t.Fatalf("/v1/responses = %d %s", status, body)
	}
}

// TestFakeModelCrashAfter pins the exit code the crash switch promises: a test
// that wants a server dying mid-life can rely on 3, not on a timeout.
func TestFakeModelCrashAfter(t *testing.T) {
	bin := buildFake(t)
	cmd := exec.Command(bin, "--port", "0", "-crash-after", "300ms")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake-model: %v", err)
	}
	_ = awaitListening(t, stdout, stderr)
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("fake-model -crash-after 300ms exited with %v, want exit status 3", err)
	}
	if exit.ExitCode() != 3 {
		t.Fatalf("fake-model -crash-after 300ms exit code = %d, want 3", exit.ExitCode())
	}
}

// TestLlamaCPPStartsWithFakeModel is the end-to-end proof the README admits is
// missing: backend.LlamaCPP spawns a real process, waits for its health, streams
// a chat through it, and stops it on the idle timer.
func TestLlamaCPPStartsWithFakeModel(t *testing.T) {
	bin := buildFake(t)
	port := freePort(t)
	const idle = 300 * time.Millisecond

	b := backend.NewLlamaCPP("fake", bin, idle, 10*time.Second, 0, []config.LlamaModel{{
		ID:   "fake-model",
		Path: "ignored.gguf",
		Port: port,
	}})
	t.Cleanup(func() { _ = b.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	started := time.Now()
	resp, err := b.OpenChat(ctx, "fake-model", []byte(`{"model":"fake-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("OpenChat: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read chat body: %v", err)
	}
	spawned := time.Since(started)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat status = %d, body %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"content":"ok"`) {
		t.Fatalf("chat body does not carry the fake's text: %s", body)
	}
	if !strings.Contains(string(body), "[DONE]") {
		t.Fatalf("chat body has no [DONE]: %s", body)
	}

	// Nothing is in flight now, so the idle timer fires and the backend stops
	// the process it started. The port going quiet is the observable proof.
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	waitForClosed(t, addr, idle+stopWindow+2*time.Second)
	t.Logf("spawn+health+chat took %s; port %s closed after the %s idle stop", spawned.Round(time.Millisecond), addr, idle)
}

// stopWindow is how long the backend's idle stop may take beyond the idle
// timer: Stop gives the process stopGrace (5s) to exit on its own before it is
// killed, and on Windows that whole grace passes, because the graceful half is
// taskkill without /f and a console process with no window cannot act on it.
var stopWindow = func() time.Duration {
	if runtime.GOOS == "windows" {
		return 5 * time.Second
	}
	return 0
}()

func waitForClosed(t *testing.T, addr string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("%s still accepting connections %s after the idle stop", addr, within)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// freePort is a port nothing is listening on right now; the kernel hands it
// out again when the fake binds it.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}
