package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// The two clocks the stream runs on. They are vars rather than constants so a
// test can shorten them and prove both rules without waiting out a real tick.
var (
	// eventsInterval is how often the snapshot is recomputed.
	eventsInterval = 2 * time.Second
	// eventsPing is how long the stream may stay silent before a comment line
	// goes out, so a proxy in front of the hub does not decide that an idle
	// connection is a dead one.
	eventsPing = 15 * time.Second
)

// events streams the state snapshot as server-sent events: one `state` frame
// when a client connects, then one each time the snapshot's content changes.
//
// A frame goes out only on a change, and the hash of the marshalled snapshot
// is what says whether there was one. Ticking a frame every two seconds would
// make this a poll with extra steps, and a client that redraws on every frame
// would rebuild the same page twenty thousand times a day for nothing.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "api_error", "no_stream", "this connection cannot carry a stream")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	last := ""
	// send writes the snapshot when it differs from the last one sent and
	// reports whether the connection is still there to write to.
	send := func() bool {
		out, err := s.stateSnapshot(r)
		if err != nil {
			// A backend that did not answer is named in the log; the snapshot
			// still carries every backend that did, which is more use than
			// holding a live view still because one of them is down.
			slog.Warn("events: backend failed", "err", err)
		}
		data, err := json.Marshal(out)
		if err != nil {
			slog.Warn("events: snapshot could not be encoded", "err", err)
			return true
		}
		// The uptime is a live clock, not a change: fingerprinting it would
		// send a frame every tick. The frame itself still carries it.
		stable := out
		stable.Machine.UptimeSeconds = 0
		fingerprintData, err := json.Marshal(stable)
		if err != nil {
			slog.Warn("events: snapshot could not be encoded", "err", err)
			return true
		}
		sum := sha256.Sum256(fingerprintData)
		fingerprint := hex.EncodeToString(sum[:])
		if fingerprint == last {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		last = fingerprint
		return true
	}

	if !send() {
		return
	}
	tick := time.NewTicker(eventsInterval)
	defer tick.Stop()
	ping := time.NewTicker(eventsPing)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !send() {
				return
			}
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
