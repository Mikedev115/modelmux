// Package server is the HTTP surface: OpenAI-shaped routes for clients, and
// one state route for the machine's owner.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// maxRequestBody bounds a chat body before the handler parses it; a var so a
// test can prove the refusal without allocating 64 MiB.
var maxRequestBody int64 = 64 << 20

const maxResponseBody = 32 << 20

// Server routes requests to the backend that serves the requested model.
type Server struct {
	backends []backend.Backend
	token    string
	version  string
	started  time.Time
}

// New builds the server. An empty token means the hub is reachable only from
// this machine (main refuses to start otherwise).
func New(backends []backend.Backend, token, version string) *Server {
	return &Server{
		backends: backends,
		token:    token,
		version:  version,
		started:  time.Now(),
	}
}

// Handler is the whole route table.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/models", s.auth(s.models))
	mux.HandleFunc("GET /hub/v1/state", s.auth(s.state))
	mux.HandleFunc("POST /v1/chat/completions", s.auth(s.chat))
	return mux
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// auth compares the token in constant time. The refusal says nothing about
// which part was wrong, so a caller learns only that it is not admitted.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			next(w, r)
			return
		}
		got := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if len(got) <= len(prefix) || !strings.EqualFold(got[:len(prefix)], prefix) ||
			subtle.ConstantTimeCompare([]byte(got[len(prefix):]), []byte(s.token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "authentication_error", "invalid_token", "missing or invalid bearer token")
			return
		}
		next(w, r)
	}
}

type modelEntry struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	list, errs := s.allModels(r.Context())
	for _, err := range errs {
		slog.Warn("models: backend failed", "err", err)
	}
	if len(errs) == len(s.backends) && len(s.backends) > 0 {
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "no backend could be listed; see the modelmux log")
		return
	}
	out := struct {
		Object string       `json:"object"`
		Data   []modelEntry `json:"data"`
	}{Object: "list", Data: make([]modelEntry, 0, len(list))}
	for _, m := range list {
		out.Data = append(out.Data, modelEntry{ID: m.ID, Object: "model", OwnedBy: m.Backend})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(out)
}

type machineInfo struct {
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_s"`
}

type modelState struct {
	ID            string `json:"id"`
	Backend       string `json:"backend"`
	ContextLength int    `json:"context_length,omitempty"`
	Quant         string `json:"quant,omitempty"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	Loaded        bool   `json:"loaded"`
}

// state is the one route Aetox reads to fill in facts it would otherwise ask
// the user for. It carries no token, no path and no secret: model ids, counts
// and sizes only.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	list, errs := s.allModels(r.Context())
	for _, err := range errs {
		slog.Warn("state: backend failed", "err", err)
	}
	hostname, _ := os.Hostname()
	out := struct {
		Machine machineInfo  `json:"machine"`
		Models  []modelState `json:"models"`
	}{
		Machine: machineInfo{
			Hostname:      hostname,
			OS:            runtime.GOOS,
			Arch:          runtime.GOARCH,
			Version:       s.version,
			UptimeSeconds: int64(time.Since(s.started).Seconds()),
		},
		Models: make([]modelState, 0, len(list)),
	}

	for _, m := range list {
		ms := modelState{
			ID:            m.ID,
			Backend:       m.Backend,
			ContextLength: m.ContextLength,
			Quant:         m.Quant,
			SizeBytes:     m.SizeBytes,
			Loaded:        m.Loaded,
		}
		out.Models = append(out.Models, ms)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", "body_unreadable", "request body could not be read")
		return
	}

	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
		return
	}
	// The id is a lookup key and a log field; it is checked before either use
	// so no request can shape it into something else.
	if !config.ValidModelID(req.Model) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return
	}

	b, err := s.resolve(r.Context(), req.Model)
	if err != nil {
		if errors.Is(err, backend.ErrUnknownModel) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+req.Model)
			return
		}
		slog.Warn("resolve failed", "model", req.Model, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
		return
	}

	resp, err := b.OpenChat(r.Context(), req.Model, body)
	if err != nil {
		slog.Warn("chat failed", "model", req.Model, "backend", b.Name(), "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_error", "the backend did not answer; see the modelmux log")
		return
	}
	defer resp.Body.Close()

	if ct := sanitizeHeader(resp.Header.Get("Content-Type")); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
		return
	}

	slog.Info("chat", "model", req.Model, "backend", b.Name(), "stream", req.Stream, "bytes", len(body))
	w.WriteHeader(http.StatusOK)
	if req.Stream {
		streamThrough(w, resp.Body)
		return
	}
	s.forward(w, resp.Body)
}

// forward copies a non-streaming answer in one piece.
//
// tok_per_sec is deliberately not reported: the only span this layer can
// time is the whole request, which includes the model's load and prefill,
// and a rate mixing load with decode is a number nobody can act on. It goes
// back in when a backend reports its own generation timing.
func (s *Server) forward(w http.ResponseWriter, body io.Reader) {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBody))
	if err != nil {
		// The status line is already out; the client gets a short body and
		// the reason goes to the log.
		slog.Warn("read response failed", "err", err)
		return
	}
	_, _ = w.Write(data)
}

// streamThrough copies server-sent events as they arrive instead of waiting
// for the whole answer.
func streamThrough(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Server) resolve(ctx context.Context, id string) (backend.Backend, error) {
	var firstErr error
	for _, b := range s.backends {
		ok, err := b.Has(ctx, id)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", b.Name(), err)
			}
			continue
		}
		if ok {
			return b, nil
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, backend.ErrUnknownModel
}

// allModels asks every backend, keeping the ones that answered and the errors
// of the ones that did not, so a single dead server does not blank the list.
func (s *Server) allModels(ctx context.Context) ([]backend.ModelInfo, []error) {
	var out []backend.ModelInfo
	var errs []error
	seen := map[string]bool{}
	for _, b := range s.backends {
		list, err := b.Models(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.Name(), err))
			continue
		}
		for _, m := range list {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	return out, errs
}

// sanitizeHeader drops CR and LF from a value a backend supplied before it
// becomes a response header on our side.
func sanitizeHeader(v string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(v)
}

func writeError(w http.ResponseWriter, status int, typ, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    typ,
			"code":    code,
		},
	})
}
