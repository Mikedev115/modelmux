package server

import (
	"net/http"
	"strconv"
	"time"
)

// overheadHeader reports how many milliseconds the hub spent on a request
// before handing it to the selected backend. Backend load, queue and
// generation time are not part of it.
const overheadHeader = "X-Modelmux-Overhead-Ms"

// markOverhead sets the overhead header once, the first time it is known, so a
// later write cannot replace the handoff time with the end of the request.
func markOverhead(w http.ResponseWriter, started time.Time) {
	h := w.Header()
	if h.Get(overheadHeader) != "" {
		return
	}
	ms := time.Since(started).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	h.Set(overheadHeader, strconv.FormatInt(ms, 10))
}

// overheadWriter fills the overhead header when a handler writes before it
// reached a backend (an early refusal), and otherwise stays out of the way.
type overheadWriter struct {
	http.ResponseWriter
	started time.Time
}

// withOverhead wraps w so every response, including an early error, carries
// the overhead header.
func withOverhead(w http.ResponseWriter, started time.Time) http.ResponseWriter {
	return &overheadWriter{ResponseWriter: w, started: started}
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (o *overheadWriter) Unwrap() http.ResponseWriter { return o.ResponseWriter }

func (o *overheadWriter) WriteHeader(status int) {
	markOverhead(o.ResponseWriter, o.started)
	o.ResponseWriter.WriteHeader(status)
}

func (o *overheadWriter) Write(p []byte) (int, error) {
	markOverhead(o.ResponseWriter, o.started)
	return o.ResponseWriter.Write(p)
}

// Flush forwards streaming flushes. Handlers assert http.Flusher directly on
// the writer they hold, so a wrapper that only offered Unwrap would turn every
// stream into a buffered response.
func (o *overheadWriter) Flush() {
	markOverhead(o.ResponseWriter, o.started)
	if f, ok := o.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
