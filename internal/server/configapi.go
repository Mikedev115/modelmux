package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// backendEntry is one line of the configuration as the page edits it: the kind
// says which spec shape the rest is.
type backendEntry struct {
	Kind string          `json:"kind"`
	Spec json.RawMessage `json:"spec"`
}

type configView struct {
	Path     string         `json:"path"`
	Bind     string         `json:"bind"`
	Backends []backendEntry `json:"backends"`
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
	out := configView{
		Path:     path,
		Bind:     cfg.Bind,
		Backends: make([]backendEntry, 0),
		Defaults: configDefaults{
			OllamaBaseURL: "http://127.0.0.1:11434",
			LlamaBinary:   `C:\tools\llama.cpp\llama-server.exe`,
		},
	}
	add := func(kind string, spec any) {
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		out.Backends = append(out.Backends, backendEntry{Kind: kind, Spec: raw})
	}
	for _, v := range cfg.Ollama {
		add("ollama", v)
	}
	for _, v := range cfg.LlamaCPP {
		add("llamacpp", v)
	}
	for _, v := range cfg.Nodes {
		add("node", v)
	}
	for _, v := range cfg.Anthropic {
		add("anthropic", v)
	}
	for _, v := range cfg.Google {
		add("google", v)
	}
	writeJSON(w, out)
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
	err = s.saveConfig(func(c *config.Config) error { return upsertBackend(c, body.Kind, body.Spec) })
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// backendDelete removes one entry and applies the rest.
func (s *Server) backendDelete(w http.ResponseWriter, r *http.Request) {
	kind, name := r.PathValue("kind"), r.PathValue("name")
	err := s.saveConfig(func(c *config.Config) error { return removeBackend(c, kind, name) })
	switch {
	case errors.Is(err, errNoSuchBackend):
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_backend", err.Error())
	case errors.Is(err, errLastBackend):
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

// errNoSuchBackend is a delete of something the configuration does not hold.
var errNoSuchBackend = errors.New("no backend has that kind and name")

// errLastBackend refuses the delete that would leave the hub with nothing to
// serve. It has its own code so the page can say why in the reader's language
// instead of echoing this sentence.
var errLastBackend = errors.New("the last backend cannot be removed: a hub with no backend cannot serve")

// upsertBackend writes spec into the list for its kind, replacing the entry
// with the same name if there is one.
func upsertBackend(c *config.Config, kind string, spec json.RawMessage) error {
	switch kind {
	case "ollama":
		var v config.OllamaSpec
		if err := json.Unmarshal(spec, &v); err != nil {
			return fmt.Errorf("ollama: %w", err)
		}
		for i := range c.Ollama {
			if c.Ollama[i].Name == v.Name {
				c.Ollama[i] = v
				return nil
			}
		}
		c.Ollama = append(c.Ollama, v)
	case "llamacpp":
		var v config.LlamaCPPSpec
		if err := json.Unmarshal(spec, &v); err != nil {
			return fmt.Errorf("llamacpp: %w", err)
		}
		for i := range c.LlamaCPP {
			if c.LlamaCPP[i].Name == v.Name {
				c.LlamaCPP[i] = v
				return nil
			}
		}
		c.LlamaCPP = append(c.LlamaCPP, v)
	case "node":
		var v config.NodeSpec
		if err := json.Unmarshal(spec, &v); err != nil {
			return fmt.Errorf("node: %w", err)
		}
		for i := range c.Nodes {
			if c.Nodes[i].Name == v.Name {
				c.Nodes[i] = v
				return nil
			}
		}
		c.Nodes = append(c.Nodes, v)
	case "anthropic":
		var v config.AnthropicSpec
		if err := json.Unmarshal(spec, &v); err != nil {
			return fmt.Errorf("anthropic: %w", err)
		}
		for i := range c.Anthropic {
			if c.Anthropic[i].Name == v.Name {
				c.Anthropic[i] = v
				return nil
			}
		}
		c.Anthropic = append(c.Anthropic, v)
	case "google":
		var v config.GoogleSpec
		if err := json.Unmarshal(spec, &v); err != nil {
			return fmt.Errorf("google: %w", err)
		}
		for i := range c.Google {
			if c.Google[i].Name == v.Name {
				c.Google[i] = v
				return nil
			}
		}
		c.Google = append(c.Google, v)
	default:
		return fmt.Errorf("%q is not a backend kind", kind)
	}
	return nil
}

// removeBackend drops the entry with this kind and name. It is a refusal, not
// a silent success, when there is nothing to drop.
func removeBackend(c *config.Config, kind, name string) error {
	found := false
	switch kind {
	case "ollama":
		out := make([]config.OllamaSpec, 0, len(c.Ollama))
		for _, v := range c.Ollama {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Ollama = out
	case "llamacpp":
		out := make([]config.LlamaCPPSpec, 0, len(c.LlamaCPP))
		for _, v := range c.LlamaCPP {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.LlamaCPP = out
	case "node":
		out := make([]config.NodeSpec, 0, len(c.Nodes))
		for _, v := range c.Nodes {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Nodes = out
	case "anthropic":
		out := make([]config.AnthropicSpec, 0, len(c.Anthropic))
		for _, v := range c.Anthropic {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Anthropic = out
	case "google":
		out := make([]config.GoogleSpec, 0, len(c.Google))
		for _, v := range c.Google {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Google = out
	default:
		return fmt.Errorf("%q is not a backend kind", kind)
	}
	if !found {
		return errNoSuchBackend
	}
	if len(c.Ollama)+len(c.LlamaCPP)+len(c.Nodes)+len(c.Anthropic)+len(c.Google) == 0 {
		return errLastBackend
	}
	return nil
}

// readEntry decodes one backend entry from the request body.
func readEntry(w http.ResponseWriter, r *http.Request) (backendEntry, error) {
	var body backendEntry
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
