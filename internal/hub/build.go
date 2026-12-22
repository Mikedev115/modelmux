// Package hub turns a configuration into the backends a server routes to. It
// is the one place that knows how each kind in hub.json becomes a backend, so
// a start and an edit from the page cannot disagree about what an entry means.
package hub

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// Kinds are the backend entries a configuration may hold, in the order the
// page lists them.
var Kinds = []string{"ollama", "llamacpp", "node", "anthropic", "google", "openai"}

// Build turns the configuration into backends. A llama.cpp model whose file is
// not there is dropped with a warning instead of listed: a phantom entry would
// show up in every client's model picker.
func Build(cfg *config.Config) ([]backend.Backend, error) {
	var out []backend.Backend
	// One lookup over every entry in the file, handed to the backends that
	// cannot read the file themselves.
	filters := modelFilters(cfg)
	for _, o := range cfg.Ollama {
		ob := backend.NewOllama(o.Name, o.BaseURL)
		ob.SetFilters(filters)
		b := backend.Prefix(ob, o.Prefix)
		if o.Remote {
			b = backend.Remote(b)
		}
		out = append(out, b)
	}
	for _, l := range cfg.LlamaCPP {
		models := make([]config.LlamaModel, 0, len(l.Models))
		for _, m := range l.Models {
			if _, err := os.Stat(m.Path); err != nil {
				slog.Warn("model file missing, skipped", "backend", l.Name, "model", m.ID, "path", m.Path)
				continue
			}
			models = append(models, m)
		}
		if len(models) == 0 {
			slog.Warn("llamacpp backend skipped: no model file found", "backend", l.Name)
			continue
		}
		out = append(out, backend.Prefix(backend.NewLlamaCPP(l.Name, l.Binary, l.Idle(), l.Start(), l.BudgetMB, models), l.Prefix))
	}
	for _, n := range cfg.Nodes {
		token := ""
		if n.KeyEnv != "" {
			token = os.Getenv(n.KeyEnv)
			if token == "" {
				slog.Warn("node token is empty; it must accept requests without one", "node", n.Name, "env", n.KeyEnv)
			}
		}
		out = append(out, backend.Remote(backend.Prefix(backend.NewNode(n.Name, n.BaseURL, token), n.Prefix)))
	}
	for _, a := range cfg.Anthropic {
		key := os.Getenv(a.KeyEnv)
		if key == "" {
			return nil, fmt.Errorf("anthropic %q: %s is empty", a.Name, a.KeyEnv)
		}
		b := backend.NewAnthropic(a.Name, a.BaseURL, key, a.Version, a.MaxTokens, a.Models)
		out = append(out, backend.Remote(backend.Prefix(b, a.Prefix)))
	}
	for _, g := range cfg.Google {
		key := os.Getenv(g.KeyEnv)
		if key == "" {
			return nil, fmt.Errorf("google %q: %s is empty", g.Name, g.KeyEnv)
		}
		b := backend.NewGoogle(g.Name, g.BaseURL, key, g.MaxTokens, g.Models)
		out = append(out, backend.Remote(backend.Prefix(b, g.Prefix)))
	}
	for _, o := range cfg.OpenAI {
		token := ""
		if o.KeyEnv != "" {
			token = os.Getenv(o.KeyEnv)
			if token == "" {
				slog.Warn("openai key is empty; the server must accept requests without one", "backend", o.Name, "env", o.KeyEnv)
			}
		}
		ep := backend.NewOpenAIEndpoint(o.Name, o.BaseURL, token)
		if len(o.Models) > 0 {
			ep.SetModels(o.Models)
		}
		if len(o.Capabilities) > 0 {
			ep.SetCapabilities(o.Capabilities)
		}
		b := backend.Prefix(ep, o.Prefix)
		if o.Remote {
			b = backend.Remote(b)
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no backend is usable: check the model paths in the configuration")
	}
	return out, nil
}

// modelFilters answers what hub.json declares for one model id, in the shape
// backend.Ollama takes. Every model entry is searched, whatever backend owns
// it: Ollama's model list is the server's and can hold the same GGUF a
// llama.cpp entry declares, and the id — not the backend that ends up serving
// it — is what the operator wrote the filters against. Ids here are the ones
// the file names, before any backend prefix.
func modelFilters(cfg *config.Config) backend.FilterFor {
	return func(id string) ([]string, map[string]json.RawMessage, string, bool) {
		for i := range cfg.LlamaCPP {
			for j := range cfg.LlamaCPP[i].Models {
				model := &cfg.LlamaCPP[i].Models[j]
				if model.ID != id {
					continue
				}
				strip, set := model.FilterSpec()
				return strip, set, model.UseModelName, true
			}
		}
		return nil, nil, "", false
	}
}

// BuildOne builds the single backend one entry describes, with the same
// defaults and the same refusal a saved entry would get. The page uses it to
// answer "would this work" before anything is written.
func BuildOne(kind string, spec json.RawMessage) (backend.Backend, error) {
	c := &config.Config{}
	switch kind {
	case "ollama":
		var s config.OllamaSpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return nil, fmt.Errorf("ollama: %w", err)
		}
		c.Ollama = []config.OllamaSpec{s}
	case "llamacpp":
		var s config.LlamaCPPSpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return nil, fmt.Errorf("llamacpp: %w", err)
		}
		c.LlamaCPP = []config.LlamaCPPSpec{s}
	case "node":
		var s config.NodeSpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return nil, fmt.Errorf("node: %w", err)
		}
		c.Nodes = []config.NodeSpec{s}
	case "anthropic":
		var s config.AnthropicSpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return nil, fmt.Errorf("anthropic: %w", err)
		}
		c.Anthropic = []config.AnthropicSpec{s}
	case "google":
		var s config.GoogleSpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return nil, fmt.Errorf("google: %w", err)
		}
		c.Google = []config.GoogleSpec{s}
	case "openai":
		var s config.OpenAISpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return nil, fmt.Errorf("openai: %w", err)
		}
		c.OpenAI = []config.OpenAISpec{s}
	default:
		return nil, fmt.Errorf("%q is not a backend kind", kind)
	}
	if err := c.Normalize(); err != nil {
		return nil, err
	}
	list, err := Build(c)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%s entry builds no backend", kind)
	}
	return list[0], nil
}
