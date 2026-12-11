package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
)

// maxConfigBody bounds one backend entry from the page. An entry is a few
// hundred bytes; anything larger is not a hub.json entry.
const maxConfigBody = 1 << 20

// testTimeout bounds the probe behind the page's test button: a backend that
// has not answered in this long is not one to add.
const testTimeout = 8 * time.Second

type configView struct {
	Path     string         `json:"path"`
	Bind     string         `json:"bind"`
	Backends []config.Entry `json:"backends"`
	Defaults configDefaults `json:"defaults"`
}

// configDefaults are what the form offers before anything is typed. They live
// here rather than in the page so the page carries no URL of its own.
type configDefaults struct {
	OllamaBaseURL string `json:"ollama_base_url"`
	LlamaBinary   string `json:"llamacpp_binary"`
}

// SetConfig gives the server the configuration it was started from and the
// path it came from. Without it the hub serves but cannot be edited: a write
// would have nowhere to land.
func (s *Server) SetConfig(path string, cfg *config.Config) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.cfgPath = path
	s.cfg = cfg
}

// configGet answers the page with the entries it may edit.
func (s *Server) configGet(w http.ResponseWriter, r *http.Request) {
	s.cfgMu.Lock()
	cfg, path := s.cfg, s.cfgPath
	s.cfgMu.Unlock()
	if cfg == nil {
		writeError(w, http.StatusConflict, "api_error", "no_config_file", "this hub was started without a configuration file")
		return
	}
	writeJSON(w, configView{
		Path:     path,
		Bind:     cfg.Bind,
		Backends: cfg.Entries(),
		Defaults: configDefaults{
			OllamaBaseURL: "http://127.0.0.1:11434",
			LlamaBinary:   `C:\tools\llama.cpp\llama-server.exe`,
		},
	})
}

// backendSave adds or replaces one entry and applies it. The name is the
// identity: saving a spec whose name already exists replaces that entry in
// place, whatever its kind.
func (s *Server) backendSave(w http.ResponseWriter, r *http.Request) {
	body, err := readEntry(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err = s.saveConfig(func(c *config.Config) error { return c.UpsertBackend(body.Kind, body.Spec) })
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// backendDelete removes one entry and applies the rest.
func (s *Server) backendDelete(w http.ResponseWriter, r *http.Request) {
	kind, name := r.PathValue("kind"), r.PathValue("name")
	err := s.saveConfig(func(c *config.Config) error { return c.RemoveBackend(kind, name) })
	switch {
	case errors.Is(err, config.ErrNoSuchBackend):
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_backend", err.Error())
	case errors.Is(err, config.ErrLastBackend):
		writeError(w, http.StatusBadRequest, "invalid_request_error", "last_backend", err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
	default:
		writeJSON(w, map[string]any{"ok": true})
	}
}

// backendTest answers whether an entry would work, without saving it. The
// result is a diagnosis, so a failed probe is a 200 with ok=false: the page
// shows what went wrong, which is the point of the button.
func (s *Server) backendTest(w http.ResponseWriter, r *http.Request) {
	body, err := readEntry(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()

	b, err := hub.BuildOne(body.Kind, body.Spec)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	start := time.Now()
	list, err := b.Models(ctx)
	_ = b.Close()
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ids := make([]string, 0, len(list))
	for i, m := range list {
		if i == 20 {
			break
		}
		ids = append(ids, m.ID)
	}
	out := map[string]any{
		"ok":         true,
		"latency_ms": time.Since(start).Milliseconds(),
		"count":      len(list),
		"models":     ids,
	}
	// Anthropic and Google answer from the models written in the entry, not
	// from the provider's own list: the probe proves the entry and the key in
	// this process's environment, not that the account is reachable.
	if body.Kind == "anthropic" || body.Kind == "google" {
		out["checked"] = "config"
	} else {
		out["checked"] = "models"
	}
	writeJSON(w, out)
}

// saveConfig applies one change: validate it, prove it builds backends, write
// it, then swap the live list. The new backends are built before anything is
// written, so a change that cannot work is refused while the hub still serves
// what it served a moment ago.
func (s *Server) saveConfig(mutate func(*config.Config) error) error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil || s.cfgPath == "" {
		return errors.New("this hub was started without a configuration file, so there is nothing to write")
	}
	next := cloneConfig(*s.cfg)
	if err := mutate(&next); err != nil {
		return err
	}
	if err := next.Normalize(); err != nil {
		return err
	}
	built, err := hub.Build(&next)
	if err != nil {
		return err
	}
	if err := config.Save(s.cfgPath, &next); err != nil {
		for _, b := range built {
			_ = b.Close()
		}
		return fmt.Errorf("write %s: %w", s.cfgPath, err)
	}
	s.mu.Lock()
	old := s.backends
	s.backends = built
	s.mu.Unlock()
	s.cfg = &next
	for _, b := range old {
		_ = b.Close()
	}
	return nil
}

// readEntry decodes one backend entry from the request body.
func readEntry(w http.ResponseWriter, r *http.Request) (config.Entry, error) {
	var body config.Entry
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBody))
	if err := dec.Decode(&body); err != nil {
		return body, fmt.Errorf("the entry is not valid JSON: %w", err)
	}
	return body, nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(v)
}

// cloneConfig copies a configuration deeply enough that a write cannot reach
// the slices the live server is holding.
func cloneConfig(c config.Config) config.Config {
	out := c
	out.Ollama = append([]config.OllamaSpec(nil), c.Ollama...)
	out.Nodes = append([]config.NodeSpec(nil), c.Nodes...)
	out.Anthropic = append([]config.AnthropicSpec(nil), c.Anthropic...)
	out.Google = append([]config.GoogleSpec(nil), c.Google...)
	out.LlamaCPP = append([]config.LlamaCPPSpec(nil), c.LlamaCPP...)
	for i := range out.LlamaCPP {
		out.LlamaCPP[i].Models = append([]config.LlamaModel(nil), c.LlamaCPP[i].Models...)
		for j := range out.LlamaCPP[i].Models {
			if md := c.LlamaCPP[i].Models[j].Metadata; len(md) > 0 {
				out.LlamaCPP[i].Models[j].Metadata = maps.Clone(md)
			}
		}
	}
	out.Selectors = make(map[string]config.Selector, len(c.Selectors))
	for name, sel := range c.Selectors {
		sel.Targets = append([]string(nil), sel.Targets...)
		out.Selectors[name] = sel
	}
	out.Routes = append([]config.Route(nil), c.Routes...)
	for i := range out.Routes {
		out.Routes[i].Chain = append([]string(nil), c.Routes[i].Chain...)
		out.Routes[i].On = append([]string(nil), c.Routes[i].On...)
	}
	out.Keys = append([]config.KeySpec(nil), c.Keys...)
	for i := range out.Keys {
		out.Keys[i].Scope = append([]string(nil), c.Keys[i].Scope...)
	}
	return out
}
