package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
)

// loadingHeader marks a stream that began before its model was resident. A
// client that reads it can say "loading" instead of waiting out a spinner with
// no explanation for it.
const loadingHeader = "X-Modelmux-Loading"

// loadingCommentEvery is how often a waiting stream repeats its comment. A var
// so a test can prove the ticker stops without spending five seconds on it.
var loadingCommentEvery = 5 * time.Second

// loadingSignal keeps a waiting stream alive. Behind the queue, a cold model can
// take tens of seconds to answer, and a client that sees a silent socket gives
// up on a request that is still coming (llama-swap issue #726).
//
// The signal is an SSE comment, not a chat chunk. A comment is what the format
// reserves for this and every correct parser drops it; a fake chunk — the other
// option, in reasoning_content — would show the client words the model never
// produced, and a client that logs or displays them cannot tell they are ours.
//
// The 200 is committed here, before the backend has said anything, because a
// status line and headers cannot be sent after the wait is over. That is why
// the outcome is reported inside the stream: a failure becomes one error event
// and [DONE], and the request log carries the status the client was actually
// told rather than the 200 still on the wire.
type loadingSignal struct {
	mu      sync.Mutex
	w       http.ResponseWriter
	flusher http.Flusher
	done    chan struct{}
	wg      sync.WaitGroup
}

// startLoading commits the 200 on w and writes the first comment, so the socket
// is not silent for even one tick. The rest follow from a goroutine until stop.
func startLoading(w http.ResponseWriter, model, backendName string) *loadingSignal {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set(loadingHeader, "1")
	// The headers are gone once the status line is out, so the backend that
	// ends up answering cannot be named here later; this names the one the wait
	// is for, and a fallback past it is in the log like any other.
	h.Set("X-Modelmux-Backend", backendName)
	w.WriteHeader(http.StatusOK)

	s := &loadingSignal{w: w, done: make(chan struct{})}
	if f, ok := w.(http.Flusher); ok {
		s.flusher = f
	}
	s.write(loadingComment(model))
	s.wg.Add(1)
	go s.tick(model)
	return s
}

// loadingComment is one SSE comment naming the model that is on its way.
func loadingComment(model string) string { return ": loading " + model + "\n\n" }

func (s *loadingSignal) tick(model string) {
	defer s.wg.Done()
	t := time.NewTicker(loadingCommentEvery)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.write(loadingComment(model))
		}
	}
}

// write is the one path to w while this signal holds it: the mutex covers the
// comments, the closing frame and the hand-off, so two goroutines never write
// one response.
func (s *loadingSignal) write(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := io.WriteString(s.w, text); err != nil {
		return
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

// stop ends the comments and joins the goroutine. It runs before the first byte
// of the answer, and the join is what makes "no comment after the answer
// begins" true rather than likely: a comment landing in the middle of the
// upstream stream is a line the client would read as part of it.
func (s *loadingSignal) stop() {
	close(s.done)
	s.wg.Wait()
}

// begin streams the backend's answer on after the comments, under the same
// mutex as the last comment, so the hand-off has one writer on both sides.
func (s *loadingSignal) begin(body io.Reader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	streamThrough(s.w, body)
}

// fail reports an outcome a status line can no longer carry. The event shape is
// the one an OpenAI stream uses for its own errors, and [DONE] closes the
// stream so a parser waiting for the terminator does not hang on it.
func (s *loadingSignal) fail(typ, code, message string) {
	var frame struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	frame.Error.Message = message
	frame.Error.Type = typ
	frame.Error.Code = code
	data, _ := json.Marshal(frame)
	s.write("data: " + string(data) + "\n\ndata: [DONE]\n\n")
}

// chatFailure is how a failed openChat is reported, in one place because it is
// heard two ways: an HTTP error before anything is written, and an SSE event
// after the loading signal has committed the 200. Two copies of this mapping
// would drift, and the stream one would be the copy nobody re-reads.
type chatFailure struct {
	status  int
	typ     string
	code    string
	message string
}

func failChat(err error) chatFailure {
	var full *concurrencyError
	var mlim *modelLimitError
	var cool *coolingError
	switch {
	case errors.Is(err, backend.ErrNoBudget):
		return chatFailure{http.StatusServiceUnavailable, "api_error", "insufficient_memory",
			"the model does not fit in this backend's memory budget; see the modelmux log"}
	case errors.Is(err, backend.ErrUnsupported):
		return chatFailure{http.StatusBadRequest, "invalid_request_error", "unsupported", err.Error()}
	case errors.As(err, &full):
		return chatFailure{http.StatusTooManyRequests, "rate_limit_error", "concurrency_limit", full.Error()}
	case errors.As(err, &mlim):
		return chatFailure{http.StatusTooManyRequests, "rate_limit_error", mlim.code, mlim.Error()}
	case errors.As(err, &cool):
		return chatFailure{http.StatusServiceUnavailable, "api_error", "backend_cooling", cool.Error()}
	default:
		return chatFailure{http.StatusBadGateway, "api_error", "backend_error",
			"the backend did not answer; see the modelmux log"}
	}
}
