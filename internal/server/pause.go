package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
)

// pausedMessage is what a client is told while the hub is paused. The code is
// for a program and the sentence for the person who has to unblock the hub, so
// the command that does it is written out rather than described.
const pausedMessage = "this hub is paused for maintenance; POST /hub/v1/resume to start serving local models again"

// errPaused is the refusal a paused hub gives a request that has nowhere but a
// local backend to go.
var errPaused = errors.New(pausedMessage)

// pause stops serving the models on this machine without stopping the hub:
// every resident llama.cpp process is stopped now, and a request that would
// have to start one is refused until resume.
//
// Cloud and node candidates keep answering on purpose. A paused hub must not
// silently spend money, and a backup provider is declared to answer when the
// local model cannot — refusing it would turn maintenance on this machine into
// an outage on every client that has a route to one.
func (s *Server) pause(w http.ResponseWriter, r *http.Request) {
	// Set before the unload: the other order leaves a window in which a request
	// starts a model that the pause is about to stop.
	s.paused.Store(true)
	unloaded := s.unloadResident(r.Context())
	slog.Info("hub paused", "unloaded", unloaded)
	writeJSON(w, pauseAnswer{Paused: true, Unloaded: unloaded})
}

// resume clears the flag. Nothing is started here: a model is loaded by the
// first request for it, as it always was.
func (s *Server) resume(w http.ResponseWriter, _ *http.Request) {
	s.paused.Store(false)
	slog.Info("hub resumed")
	writeJSON(w, resumeAnswer{Paused: false})
}

// pauseAnswer is what pause reports: the flag, and how many processes the
// pause actually stopped — a model that was not resident was not stopped, so
// the count is never the number of configured models.
type pauseAnswer struct {
	Paused   bool `json:"paused"`
	Unloaded int  `json:"unloaded"`
}

type resumeAnswer struct {
	Paused bool `json:"paused"`
}

// unloadResident stops every model on this machine that is holding a process
// right now and answers how many stopped. Only a backend that owns its
// processes can do it: Ollama and a node answer ErrUnsupported, which is the
// same rule POST /hub/v1/models/{id}/unload applies.
func (s *Server) unloadResident(ctx context.Context) int {
	stopped := 0
	for _, b := range s.backendList() {
		if backend.IsRemote(b) {
			continue
		}
		u, ok := b.(backend.Unloader)
		if !ok {
			continue
		}
		list, err := b.Models(ctx)
		if err != nil {
			slog.Warn("pause: models could not be listed", "backend", b.Name(), "err", err)
			continue
		}
		for _, m := range list {
			if !m.Loaded {
				continue
			}
			if err := u.Unload(m.ID); err != nil {
				slog.Warn("pause: model could not be stopped", "backend", b.Name(), "model", m.ID, "err", err)
				continue
			}
			stopped++
		}
	}
	return stopped
}

// writePaused is the 503 a paused hub answers the OpenAI-shaped routes: a code a
// caller branches on, and not a 502 that reads like a broken backend.
func (s *Server) writePaused(w http.ResponseWriter, r *http.Request, model string, started time.Time) {
	s.pausedRefusal(w, r, model, started, func(w http.ResponseWriter) {
		writeError(w, http.StatusServiceUnavailable, "api_error", "paused", pausedMessage)
	})
}

// writePausedOllama is the same refusal in the shape an Ollama client reads:
// one object whose error carries the sentence that unblocks the hub.
func (s *Server) writePausedOllama(w http.ResponseWriter, r *http.Request, model string, started time.Time) {
	s.pausedRefusal(w, r, model, started, func(w http.ResponseWriter) {
		writeOllamaError(w, http.StatusServiceUnavailable, pausedMessage)
	})
}

// pausedRefusal is the accounting every paused path shares, done where the
// response is written because a paused refusal never reaches a backend: each
// handler writes its request line after the backend call, so a path that only
// returned early would leave the refusal in neither /hub/v1/logs nor
// modelmux_requests_total — the two places an operator looks during
// maintenance. The model id is recorded; no prompt content is.
func (s *Server) pausedRefusal(w http.ResponseWriter, r *http.Request, model string, started time.Time, write func(http.ResponseWriter)) {
	keyName := "open"
	if e, ok := entryFrom(r.Context()); ok {
		keyName = e.k.Name
	}
	s.metrics.request(model, http.StatusServiceUnavailable)
	s.requestLog().Info("request",
		"key", keyName,
		"model", model,
		"status", http.StatusServiceUnavailable,
		"code", "paused",
		"ms", time.Since(started).Milliseconds())
	write(w)
}
