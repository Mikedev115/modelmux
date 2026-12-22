// Command fake-model is a llama-server stand-in for tests. It answers the
// routes modelmux's llama.cpp adapter uses — /health while loading, models,
// chat with SSE, embeddings, rerank, responses — so spawn, start-up probing,
// streaming and the idle stop run against a real process, on any machine, with
// no GGUF and no GPU.
//
// It is test scaffolding: nothing under cmd/modelmux or internal refers to it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// progressTick is how often the loading progress is allowed to move.
const progressTick = 200 * time.Millisecond

// options is the whole command line. Everything else a caller passes —
// llama.cpp's -m, -c, -ngl, --embeddings and the rest — is dropped by
// parseArgs.
type options struct {
	host          string
	port          int
	load          time.Duration
	progressSteps int
	failHealth    bool
	chatText      string
	status        int
	crashAfter    time.Duration
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fake-model:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	opts, err := parseArgs(args)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(opts.host, strconv.Itoa(opts.port)))
	if err != nil {
		return err
	}
	f := &fake{opts: opts, start: time.Now()}
	srv := &http.Server{Handler: f.routes(), ReadHeaderTimeout: 5 * time.Second}

	// The only thing this program ever writes to stdout, and it means the
	// port is accepting: a wrapper that reads stdout to learn where the server
	// landed (a test, a launcher) would otherwise race the first request.
	fmt.Printf("listening %s\n", ln.Addr().String())

	if opts.crashAfter > 0 {
		time.AfterFunc(opts.crashAfter, func() { os.Exit(3) })
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-signals:
		// A stop the hub asked for: close the port, let in-flight frames
		// finish, exit 0, so a teardown test can tell this from a kill.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
		}
		return nil
	}
}

// parseArgs accepts the flags this file documents and ignores every other
// argument, value and all: the binary is put where a llama-server path goes and
// is handed llama.cpp's own command line, which must not make it fail.
func parseArgs(args []string) (options, error) {
	opts := options{host: "127.0.0.1", progressSteps: 4, chatText: "ok", status: http.StatusOK}
	takesValue := map[string]bool{
		"host": true, "port": true, "load-ms": true, "progress-steps": true,
		"chat-text": true, "status": true, "crash-after": true,
	}
	for i := 0; i < len(args); i++ {
		name := strings.TrimLeft(args[i], "-")
		value, haveValue := "", false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name, value, haveValue = name[:eq], name[eq+1:], true
		}
		if name == "fail-health" {
			opts.failHealth = true
			continue
		}
		if !takesValue[name] {
			continue
		}
		if !haveValue {
			if i+1 >= len(args) {
				return opts, fmt.Errorf("-%s needs a value", name)
			}
			i++
			value = args[i]
		}
		switch name {
		case "host":
			opts.host = value
		case "port":
			n, err := strconv.Atoi(value)
			if err != nil {
				return opts, fmt.Errorf("-port: %w", err)
			}
			opts.port = n
		case "load-ms":
			n, err := strconv.Atoi(value)
			if err != nil {
				return opts, fmt.Errorf("-load-ms: %w", err)
			}
			opts.load = time.Duration(n) * time.Millisecond
		case "progress-steps":
			n, err := strconv.Atoi(value)
			if err != nil {
				return opts, fmt.Errorf("-progress-steps: %w", err)
			}
			opts.progressSteps = n
		case "chat-text":
			opts.chatText = value
		case "status":
			n, err := strconv.Atoi(value)
			if err != nil {
				return opts, fmt.Errorf("-status: %w", err)
			}
			opts.status = n
		case "crash-after":
			d, err := time.ParseDuration(value)
			if err != nil {
				return opts, fmt.Errorf("-crash-after: %w", err)
			}
			opts.crashAfter = d
		}
	}
	return opts, nil
}

type fake struct {
	opts  options
	start time.Time
}

func (f *fake) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", f.health)
	mux.HandleFunc("GET /v1/models", f.models)
	mux.HandleFunc("POST /v1/chat/completions", f.chat)
	mux.HandleFunc("POST /v1/embeddings", f.embeddings)
	mux.HandleFunc("POST /v1/rerank", f.rerank)
	mux.HandleFunc("POST /v1/responses", f.responses)
	return mux
}

// health answers the path the hub polls before it sends a request: 503 with a
// progress fraction while the model "loads", then 200. The shape is what
// backend.probeProgress reads, so the start-up wait is exercised for real.
func (f *fake) health(w http.ResponseWriter, r *http.Request) {
	if f.opts.failHealth {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"progress": 0, "message": "loading"})
		return
	}
	elapsed := time.Since(f.start)
	if f.opts.load <= 0 || elapsed >= f.opts.load {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"progress": f.progress(elapsed),
		"message":  "loading",
	})
}

// progress is a fraction in [0,1) that moves once per progressTick and holds
// at the last of progressSteps values, which is what a loading bar looks like.
func (f *fake) progress(elapsed time.Duration) float64 {
	steps := f.opts.progressSteps
	if steps < 1 {
		steps = 1
	}
	step := int(elapsed / progressTick)
	if step > steps-1 {
		step = steps - 1
	}
	return float64(step) / float64(steps)
}

func (f *fake) models(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data": []any{map[string]any{
			"id":       "fake-model",
			"object":   "model",
			"created":  f.start.Unix(),
			"owned_by": "fake-model",
		}},
	})
}

func (f *fake) chat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Stream        bool `json:"stream"`
		StreamOptions *struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(body, &req)

	// A failing status is how a test reaches the hub's error path without
	// killing the process.
	if f.opts.status != http.StatusOK {
		writeJSON(w, f.opts.status, map[string]any{"error": map[string]any{
			"message": "fake-model was told to answer " + strconv.Itoa(f.opts.status),
			"type":    "fake_model",
			"code":    f.opts.status,
		}})
		return
	}
	if req.Stream {
		includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
		f.streamChat(w, includeUsage)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      "chatcmpl-fake",
		"object":  "chat.completion",
		"created": f.start.Unix(),
		"model":   "fake-model",
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": f.opts.chatText},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
	})
}

// streamChat writes the SSE frames a llama-server sends: chunks, an optional
// final usage chunk when stream_options.include_usage asked for it, then the
// terminator. Each frame is flushed, so a reader that stops at [DONE] does not
// wait for a closing connection.
func (f *fake) streamChat(w http.ResponseWriter, includeUsage bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush, _ := w.(http.Flusher)

	frame := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", b)
		if flush != nil {
			flush.Flush()
		}
	}
	chunk := func(delta any, finish any) map[string]any {
		return map[string]any{
			"id":      "chatcmpl-fake",
			"object":  "chat.completion.chunk",
			"created": f.start.Unix(),
			"model":   "fake-model",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		}
	}
	frame(chunk(map[string]any{"role": "assistant"}, nil))
	frame(chunk(map[string]any{"content": f.opts.chatText}, nil))
	frame(chunk(map[string]any{}, "stop"))
	if includeUsage {
		frame(map[string]any{
			"id":      "chatcmpl-fake",
			"object":  "chat.completion.chunk",
			"created": f.start.Unix(),
			"model":   "fake-model",
			"choices": []any{},
			"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flush != nil {
		flush.Flush()
	}
}

func (f *fake) embeddings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data": []any{map[string]any{
			"object":    "embedding",
			"index":     0,
			"embedding": []float64{0.1, 0.2, 0.3, 0.4},
		}},
		"model": "fake-model",
		"usage": map[string]any{"prompt_tokens": 1, "total_tokens": 1},
	})
}

// rerank answers in the Jina shape llama-server's reranking mode returns.
func (f *fake) rerank(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Documents []string `json:"documents"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(body, &req)

	results := make([]any, 0, len(req.Documents))
	for i, doc := range req.Documents {
		score := 0.9 - 0.1*float64(i)
		if score < 0.01 {
			score = 0.01
		}
		results = append(results, map[string]any{
			"index":           i,
			"relevance_score": score,
			"document":        map[string]any{"text": doc},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"model":   "fake-model",
		"results": results,
		"usage":   map[string]any{"prompt_tokens": len(req.Documents), "total_tokens": len(req.Documents)},
	})
}

func (f *fake) responses(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         "resp_fake-model",
		"object":     "response",
		"created_at": f.start.Unix(),
		"status":     "completed",
		"model":      "fake-model",
		"output": []any{map[string]any{
			"type":    "message",
			"id":      "msg_fake-model",
			"role":    "assistant",
			"status":  "completed",
			"content": []any{map[string]any{"type": "output_text", "text": f.opts.chatText}},
		}},
		"output_text": f.opts.chatText,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
