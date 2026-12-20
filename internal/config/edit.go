package config

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Entry is one backend entry as the page and the CLI exchange it: the kind
// says which spec shape the rest is.
type Entry struct {
	Kind string          `json:"kind"`
	Spec json.RawMessage `json:"spec"`
}

// ErrNoSuchBackend is a delete of something the configuration does not hold.
var ErrNoSuchBackend = errors.New("no backend has that kind and name")

// ErrLastBackend refuses the delete that would leave the hub with nothing to
// serve. It has its own value so the page and the CLI can name the reason
// instead of echoing this sentence.
var ErrLastBackend = errors.New("the last backend cannot be removed: a hub with no backend cannot serve")

// Entries lists the backend entries a configuration holds, in the order the
// page shows them: kind, then the spec that kind names.
func (c *Config) Entries() []Entry {
	out := make([]Entry, 0, c.BackendCount())
	add := func(kind string, spec any) {
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		out = append(out, Entry{Kind: kind, Spec: raw})
	}
	for _, v := range c.Ollama {
		add("ollama", v)
	}
	for _, v := range c.LlamaCPP {
		add("llamacpp", v)
	}
	for _, v := range c.Nodes {
		add("node", v)
	}
	for _, v := range c.Anthropic {
		add("anthropic", v)
	}
	for _, v := range c.Google {
		add("google", v)
	}
	for _, v := range c.OpenAI {
		add("openai", v)
	}
	return out
}

// BackendCount is how many backend entries the configuration holds, whatever
// kind.
func (c *Config) BackendCount() int {
	return len(c.Ollama) + len(c.LlamaCPP) + len(c.Nodes) + len(c.Anthropic) + len(c.Google) + len(c.OpenAI)
}

// ErrNoSuchKey is a key delete by a name the configuration does not hold.
var ErrNoSuchKey = errors.New("no key has that name")

// ErrNoSuchRoute is a route delete by a model the configuration does not hold.
var ErrNoSuchRoute = errors.New("no route has that model")

// UpsertBackend writes spec into the list for its kind, replacing the entry
// with the same name if there is one. The name is the identity across kinds:
// a name another kind already uses is refused by Normalize, not here, so one
// save path judges the whole configuration.
func (c *Config) UpsertBackend(kind string, spec json.RawMessage) error {
	switch kind {
	case "ollama":
		var v OllamaSpec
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
		var v LlamaCPPSpec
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
		var v NodeSpec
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
		var v AnthropicSpec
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
		var v GoogleSpec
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
	case "openai":
		var v OpenAISpec
		if err := json.Unmarshal(spec, &v); err != nil {
			return fmt.Errorf("openai: %w", err)
		}
		for i := range c.OpenAI {
			if c.OpenAI[i].Name == v.Name {
				c.OpenAI[i] = v
				return nil
			}
		}
		c.OpenAI = append(c.OpenAI, v)
	default:
		return fmt.Errorf("%q is not a backend kind", kind)
	}
	return nil
}

// RemoveBackend drops the entry with this kind and name. It is a refusal, not
// a silent success, when there is nothing to drop.
func (c *Config) RemoveBackend(kind, name string) error {
	found := false
	switch kind {
	case "ollama":
		out := make([]OllamaSpec, 0, len(c.Ollama))
		for _, v := range c.Ollama {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Ollama = out
	case "llamacpp":
		out := make([]LlamaCPPSpec, 0, len(c.LlamaCPP))
		for _, v := range c.LlamaCPP {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.LlamaCPP = out
	case "node":
		out := make([]NodeSpec, 0, len(c.Nodes))
		for _, v := range c.Nodes {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Nodes = out
	case "anthropic":
		out := make([]AnthropicSpec, 0, len(c.Anthropic))
		for _, v := range c.Anthropic {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Anthropic = out
	case "google":
		out := make([]GoogleSpec, 0, len(c.Google))
		for _, v := range c.Google {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.Google = out
	case "openai":
		out := make([]OpenAISpec, 0, len(c.OpenAI))
		for _, v := range c.OpenAI {
			if v.Name == name {
				found = true
				continue
			}
			out = append(out, v)
		}
		c.OpenAI = out
	default:
		return ErrNoSuchBackend
	}
	if !found {
		return ErrNoSuchBackend
	}
	if c.BackendCount() == 0 {
		return ErrLastBackend
	}
	return nil
}

// UpsertKey writes k into the key list, replacing the key with the same name.
// A duplicate name under a different token_env is a replacement, which is how
// a rotation is written down.
func (c *Config) UpsertKey(k KeySpec) {
	for i := range c.Keys {
		if c.Keys[i].Name == k.Name {
			c.Keys[i] = k
			return
		}
	}
	c.Keys = append(c.Keys, k)
}

// RemoveKey drops the key with this name.
func (c *Config) RemoveKey(name string) error {
	out := make([]KeySpec, 0, len(c.Keys))
	found := false
	for _, k := range c.Keys {
		if k.Name == name {
			found = true
			continue
		}
		out = append(out, k)
	}
	if !found {
		return ErrNoSuchKey
	}
	c.Keys = out
	return nil
}

// UpsertRoute writes r into the route list, replacing the route for the same
// model.
func (c *Config) UpsertRoute(r Route) {
	for i := range c.Routes {
		if c.Routes[i].Model == r.Model {
			c.Routes[i] = r
			return
		}
	}
	c.Routes = append(c.Routes, r)
}

// RemoveRoute drops the route for this model.
func (c *Config) RemoveRoute(model string) error {
	out := make([]Route, 0, len(c.Routes))
	found := false
	for _, r := range c.Routes {
		if r.Model == model {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return ErrNoSuchRoute
	}
	c.Routes = out
	return nil
}

// ErrNoSuchSelector is a selector delete by a name the configuration does not
// hold.
var ErrNoSuchSelector = errors.New("no selector has that name")

// UpsertSelector writes sel as the selector named name, replacing the entry
// with the same name. The name is checked by Normalize against the model ids
// and aliases the file declares, so the whole save path judges it in one
// place.
func (c *Config) UpsertSelector(name string, sel Selector) {
	if c.Selectors == nil {
		c.Selectors = map[string]Selector{}
	}
	c.Selectors[name] = sel
}

// RemoveSelector drops the selector with this name.
func (c *Config) RemoveSelector(name string) error {
	if _, ok := c.Selectors[name]; !ok {
		return ErrNoSuchSelector
	}
	delete(c.Selectors, name)
	return nil
}

// ErrNoSuchLimit is a model limit delete for a model that has no declared cap.
var ErrNoSuchLimit = errors.New("no limit is configured for that model")

// UpsertModelLimit writes lim for model. An all-zero limit removes the entry
// so hub.json does not keep empty placeholders.
func (c *Config) UpsertModelLimit(model string, lim ModelLimit) {
	if lim.Concurrency == 0 && lim.RPM == 0 && lim.TPM == 0 && lim.DailyTokens == 0 {
		delete(c.ModelLimits, model)
		return
	}
	if c.ModelLimits == nil {
		c.ModelLimits = map[string]ModelLimit{}
	}
	c.ModelLimits[model] = lim
}

// RemoveModelLimit drops the limit for model.
func (c *Config) RemoveModelLimit(model string) error {
	if _, ok := c.ModelLimits[model]; !ok {
		return ErrNoSuchLimit
	}
	delete(c.ModelLimits, model)
	return nil
}

// ErrNoSuchModelSetting is a model setting delete for a model with no overrides.
var ErrNoSuchModelSetting = errors.New("no settings are configured for that model")

// UpsertModelSetting writes ms for model. An all-default setting removes the entry
// so hub.json stays compact.
func (c *Config) UpsertModelSetting(model string, ms ModelSetting) {
	if ms.IsEmpty() {
		delete(c.ModelSettings, model)
		return
	}
	if c.ModelSettings == nil {
		c.ModelSettings = map[string]ModelSetting{}
	}
	c.ModelSettings[model] = ms
}

// RemoveModelSetting drops the overrides for model.
func (c *Config) RemoveModelSetting(model string) error {
	if _, ok := c.ModelSettings[model]; !ok {
		return ErrNoSuchModelSetting
	}
	delete(c.ModelSettings, model)
	return nil
}

// SetKeyRevoked toggles the revoked flag on an existing key by name.
func (c *Config) SetKeyRevoked(name string, revoked bool) error {
	for i := range c.Keys {
		if c.Keys[i].Name == name {
			c.Keys[i].Revoked = revoked
			return nil
		}
	}
	return ErrNoSuchKey
}
