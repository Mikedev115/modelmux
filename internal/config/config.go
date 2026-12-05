// Package config loads and validates the modelmux configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Defaults a configuration may leave out.
const (
	DefaultBind         = "127.0.0.1:11435"
	DefaultTokenEnv     = "MODELMUX_TOKEN"
	DefaultIdleTimeout  = 15 * time.Minute
	DefaultStartTimeout = 2 * time.Minute
)

// modelIDRe is what a model id may be. The same rule is applied to an id a
// request carries, so an id can never arrive as a different thing than the
// key it is looked up by: no whitespace, no control character, no "..".
var modelIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)

// ValidModelID reports whether id is shaped like a model id.
func ValidModelID(id string) bool {
	return modelIDRe.MatchString(id) && !strings.Contains(id, "..")
}

// prefixRe is a namespace a backend's model ids carry: "desk:qwen3-4b".
// It keeps two machines that serve the same GGUF apart, and tells a reader
// where a model lives without asking the hub.
var prefixRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*:$`)

// Config is the whole hub.json.
type Config struct {
	Bind     string         `json:"bind"`
	TokenEnv string         `json:"token_env"`
	Ollama   []OllamaSpec   `json:"ollama,omitempty"`
	LlamaCPP []LlamaCPPSpec `json:"llamacpp,omitempty"`
	Nodes    []NodeSpec     `json:"nodes,omitempty"`
	Routes   []Route        `json:"routes,omitempty"`
	Keys     []KeySpec      `json:"keys,omitempty"`

	// TLSCert and TLSKey turn the listener into HTTPS. A key over plain TCP
	// on a network is a key anyone on that network can read, so a bind
	// other machines can reach without TLS is refused unless the operator
	// writes AllowPlaintext down.
	TLSCert        string          `json:"tls_cert,omitempty"`
	TLSKey         string          `json:"tls_key,omitempty"`
	AllowPlaintext bool            `json:"allow_plaintext,omitempty"`
	Anthropic      []AnthropicSpec `json:"anthropic,omitempty"`
	Google         []GoogleSpec    `json:"google,omitempty"`
}

// AnthropicSpec is a Claude API account. Every request to it leaves this
// machine, and its key is read from the environment and never passed on to a
// client.
type AnthropicSpec struct {
	Name      string   `json:"name"`
	BaseURL   string   `json:"base_url"`
	KeyEnv    string   `json:"key_env"`
	Prefix    string   `json:"prefix"`
	Version   string   `json:"version"`
	MaxTokens int      `json:"max_tokens"`
	Models    []string `json:"models"`
}

// GoogleSpec is a Gemini API account: same rules as AnthropicSpec, and the
// same promise that its key never leaves this machine.
type GoogleSpec struct {
	Name      string   `json:"name"`
	BaseURL   string   `json:"base_url"`
	KeyEnv    string   `json:"key_env"`
	Prefix    string   `json:"prefix"`
	MaxTokens int      `json:"max_tokens"`
	Models    []string `json:"models"`
}

// KeySpec is one credential a client may present. The token itself is read
// from the environment so hub.json stays safe to copy and to paste into a
// chat; Scope names what it may reach — "local" (anything not marked
// remote), "remote", or a backend name — and an empty Scope is local only.
type KeySpec struct {
	Name     string   `json:"name"`
	TokenEnv string   `json:"token_env"`
	Scope    []string `json:"scope"`
	// RPM caps this key at that many chat requests a minute; zero is no
	// cap.
	RPM int `json:"rpm"`
	// DailyRequests caps what this key may send to backends off this
	// machine in one day; zero is no cap.
	DailyRequests int `json:"daily_requests"`
}

// Route names a model a client asks for and the candidates that serve it, in
// order. On lists what may move a request to the next candidate; an empty On
// is the default and means never — a request that leaves this machine leaves
// only because someone wrote it down here.
type Route struct {
	Model string   `json:"model"`
	Chain []string `json:"chain"`
	On    []string `json:"on"`
}

// OllamaSpec is one Ollama server the hub fronts. The hub never starts it:
// the server is already running, or it is not there and reports so.
type OllamaSpec struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Prefix  string `json:"prefix"`
	// Remote marks a server another machine runs: a key limited to local
	// models must not reach it.
	Remote bool `json:"remote"`
}

// NodeSpec is another modelmux on the network. The hub treats it as one more
// backend over the same OpenAI shape and the same /hub/v1/state, so a second
// machine needs no second protocol.
type NodeSpec struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	KeyEnv  string `json:"key_env"`
	Prefix  string `json:"prefix"`
}

// LlamaCPPSpec is one llama-server binary and the GGUF files it serves, one
// process per model, started on first use and stopped when idle.
type LlamaCPPSpec struct {
	Name         string `json:"name"`
	Binary       string `json:"binary"`
	IdleTimeout  string `json:"idle_timeout"`
	StartTimeout string `json:"start_timeout"`
	// BudgetMB caps what this backend may keep resident. Zero is no cap:
	// every configured model may be loaded at once, which is what the hub
	// did before budgets existed.
	BudgetMB int          `json:"budget_mb"`
	Prefix   string       `json:"prefix"`
	Models   []LlamaModel `json:"models"`

	idle  time.Duration
	start time.Duration
}

// LlamaModel is one GGUF file served at a fixed port.
type LlamaModel struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Port int    `json:"port"`
	Ctx  int    `json:"ctx"`
	NGL  int    `json:"ngl"`
	// RAMMB is what this model needs resident, as the operator measured it.
	// It is declared rather than detected: llama.cpp offloads part of a
	// model, so the real figure is not the file size and not what a driver
	// reports as free.
	RAMMB int      `json:"ram_mb"`
	Args  []string `json:"args,omitempty"`
}

// Idle is the parsed idle_timeout: how long a loaded model may sit with no
// request before its process is stopped.
func (s *LlamaCPPSpec) Idle() time.Duration { return s.idle }

// Start is the parsed start_timeout: how long a model may take to answer
// /health before the process is killed and the request fails.
func (s *LlamaCPPSpec) Start() time.Duration { return s.start }

// Load reads path, applies defaults and refuses a configuration that cannot
// serve requests unambiguously.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := c.Normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// Normalize applies what a configuration may leave out and refuses one that
// cannot serve requests unambiguously. Load calls it, and so does a write from
// the page: what is saved is what the next start would have loaded.
func (c *Config) Normalize() error {
	if c.Bind == "" {
		c.Bind = DefaultBind
	}
	if _, _, err := net.SplitHostPort(c.Bind); err != nil {
		return fmt.Errorf("bind %q: %w", c.Bind, err)
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return fmt.Errorf("tls_cert and tls_key must be set together")
	}
	if c.TLSCert == "" && !IsLoopback(c.Bind) && !c.AllowPlaintext {
		return fmt.Errorf("bind %q is not loopback and no tls_cert/tls_key is set: a key would travel in clear text; set allow_plaintext to accept that", c.Bind)
	}
	if c.TokenEnv == "" {
		c.TokenEnv = DefaultTokenEnv
	}

	kinds := map[string]string{}
	takeName := func(name, kind string) error {
		if name == "" {
			return fmt.Errorf("%s entry needs a name", kind)
		}
		if prev, ok := kinds[name]; ok {
			return fmt.Errorf("backend name %q is used by both %s and %s", name, prev, kind)
		}
		kinds[name] = kind
		return nil
	}

	prefixes := map[string]string{}
	takePrefix := func(kind, name, prefix string) error {
		if prefix == "" {
			return nil
		}
		if !prefixRe.MatchString(prefix) {
			return fmt.Errorf("%s %q: prefix %q must look like \"desk:\"", kind, name, prefix)
		}
		if prev, ok := prefixes[prefix]; ok {
			return fmt.Errorf("prefix %q is used by both %s and %s", prefix, prev, name)
		}
		prefixes[prefix] = kind + " " + name
		return nil
	}

	for i := range c.Ollama {
		o := &c.Ollama[i]
		if err := takeName(o.Name, "ollama"); err != nil {
			return err
		}
		if err := takePrefix("ollama", o.Name, o.Prefix); err != nil {
			return err
		}
		if o.BaseURL == "" {
			o.BaseURL = "http://127.0.0.1:11434"
		}
		o.BaseURL = strings.TrimRight(o.BaseURL, "/")
		u, err := url.Parse(o.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("ollama %q: base_url %q is not an http(s) URL", o.Name, o.BaseURL)
		}
	}

	ids := map[string]string{}
	ports := map[int]string{}
	for i := range c.LlamaCPP {
		l := &c.LlamaCPP[i]
		if err := takeName(l.Name, "llamacpp"); err != nil {
			return err
		}
		if err := takePrefix("llamacpp", l.Name, l.Prefix); err != nil {
			return err
		}
		if l.Binary == "" {
			return fmt.Errorf("llamacpp %q: binary is empty", l.Name)
		}
		var err error
		if l.idle, err = parseDuration(l.IdleTimeout, DefaultIdleTimeout); err != nil {
			return fmt.Errorf("llamacpp %q: idle_timeout: %w", l.Name, err)
		}
		if l.start, err = parseDuration(l.StartTimeout, DefaultStartTimeout); err != nil {
			return fmt.Errorf("llamacpp %q: start_timeout: %w", l.Name, err)
		}
		if l.BudgetMB < 0 {
			return fmt.Errorf("llamacpp %q: budget_mb must not be negative", l.Name)
		}
		if len(l.Models) == 0 {
			return fmt.Errorf("llamacpp %q has no models", l.Name)
		}
		for j := range l.Models {
			m := &l.Models[j]
			if !ValidModelID(m.ID) {
				return fmt.Errorf("llamacpp %q: model id %q is not a model id", l.Name, m.ID)
			}
			if prev, ok := ids[m.ID]; ok {
				return fmt.Errorf("model id %q is configured twice (%s and %s)", m.ID, prev, l.Name)
			}
			ids[m.ID] = l.Name
			if m.Path == "" {
				return fmt.Errorf("model %q: path is empty", m.ID)
			}
			if m.Port < 1 || m.Port > 65535 {
				return fmt.Errorf("model %q: port %d out of range", m.ID, m.Port)
			}
			if prev, ok := ports[m.Port]; ok {
				return fmt.Errorf("port %d is used by both %q and %q", m.Port, prev, m.ID)
			}
			ports[m.Port] = m.ID
			if m.RAMMB < 0 {
				return fmt.Errorf("model %q: ram_mb must not be negative", m.ID)
			}
			if l.BudgetMB > 0 && m.RAMMB > l.BudgetMB {
				return fmt.Errorf("llamacpp %q: model %q declares ram_mb %d, more than budget_mb %d", l.Name, m.ID, m.RAMMB, l.BudgetMB)
			}
		}
	}
	for i := range c.Nodes {
		n := &c.Nodes[i]
		if err := takeName(n.Name, "node"); err != nil {
			return err
		}
		if err := takePrefix("node", n.Name, n.Prefix); err != nil {
			return err
		}
		n.BaseURL = strings.TrimRight(n.BaseURL, "/")
		u, err := url.Parse(n.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("node %q: base_url %q is not an http(s) URL", n.Name, n.BaseURL)
		}
	}

	seenRoute := map[string]bool{}
	for i := range c.Routes {
		r := &c.Routes[i]
		if !ValidModelID(r.Model) {
			return fmt.Errorf("route: model %q is not a model id", r.Model)
		}
		if seenRoute[r.Model] {
			return fmt.Errorf("route %q is configured twice", r.Model)
		}
		seenRoute[r.Model] = true
		if len(r.Chain) == 0 {
			return fmt.Errorf("route %q: chain is empty", r.Model)
		}
		for _, cand := range r.Chain {
			if !ValidModelID(cand) {
				return fmt.Errorf("route %q: candidate %q is not a model id", r.Model, cand)
			}
		}
		for _, on := range r.On {
			if on != "start_failed" && on != "http_error" {
				return fmt.Errorf("route %q: %q is not a trigger (start_failed, http_error)", r.Model, on)
			}
		}
	}

	for i := range c.Anthropic {
		a := &c.Anthropic[i]
		if err := takeName(a.Name, "anthropic"); err != nil {
			return err
		}
		if err := takePrefix("anthropic", a.Name, a.Prefix); err != nil {
			return err
		}
		if err := checkProvider("anthropic", a.Name, a.KeyEnv, a.MaxTokens, a.Models); err != nil {
			return err
		}
	}
	for i := range c.Google {
		g := &c.Google[i]
		if err := takeName(g.Name, "google"); err != nil {
			return err
		}
		if err := takePrefix("google", g.Name, g.Prefix); err != nil {
			return err
		}
		if err := checkProvider("google", g.Name, g.KeyEnv, g.MaxTokens, g.Models); err != nil {
			return err
		}
	}

	seenKey := map[string]bool{}
	for i := range c.Keys {
		k := &c.Keys[i]
		if k.Name == "" {
			return fmt.Errorf("key entry needs a name")
		}
		if seenKey[k.Name] {
			return fmt.Errorf("key %q is configured twice", k.Name)
		}
		seenKey[k.Name] = true
		if k.TokenEnv == "" {
			return fmt.Errorf("key %q: token_env is empty", k.Name)
		}
		for _, s := range k.Scope {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("key %q: scope has an empty entry", k.Name)
			}
		}
		if k.RPM < 0 {
			return fmt.Errorf("key %q: rpm must not be negative", k.Name)
		}
		if k.DailyRequests < 0 {
			return fmt.Errorf("key %q: daily_requests must not be negative", k.Name)
		}
	}

	if len(c.Ollama) == 0 && len(c.LlamaCPP) == 0 && len(c.Nodes) == 0 && len(c.Anthropic) == 0 && len(c.Google) == 0 {
		return fmt.Errorf("no backends configured")
	}
	return nil
}

// checkProvider validates what an API-backed provider must declare whatever
// its protocol: a name, a key read from the environment, and models that are
// shaped like ids.
func checkProvider(kind, name, keyEnv string, maxTokens int, models []string) error {
	if keyEnv == "" {
		return fmt.Errorf("%s %q: key_env is empty", kind, name)
	}
	if maxTokens < 0 {
		return fmt.Errorf("%s %q: max_tokens must not be negative", kind, name)
	}
	if len(models) == 0 {
		return fmt.Errorf("%s %q has no models", kind, name)
	}
	seen := map[string]bool{}
	for _, m := range models {
		if !ValidModelID(m) {
			return fmt.Errorf("%s %q: model %q is not a model id", kind, name, m)
		}
		if seen[m] {
			return fmt.Errorf("%s %q: model %q is listed twice", kind, name, m)
		}
		seen[m] = true
	}
	return nil
}

// Warnings lists what will work but that the operator should hear at
// startup. A hub with several models and no budget_mb loads all of them at
// once, and the first sign of it is a model that fails to start.
func (c *Config) Warnings() []string {
	var out []string
	for _, l := range c.LlamaCPP {
		if len(l.Models) > 1 && l.BudgetMB == 0 {
			out = append(out, fmt.Sprintf("llamacpp %q: %d models and no budget_mb; every one of them can be resident at once", l.Name, len(l.Models)))
		}
	}

	if c.AllowPlaintext && !IsLoopback(c.Bind) {
		out = append(out, fmt.Sprintf("bind %q serves plain HTTP beyond loopback: every key travels in clear text on the network", c.Bind))
	}

	// A route that may fall back to something another machine serves is the
	// one place a prompt can leave this computer; the operator hears it at
	// startup instead of finding it on an invoice.
	var remotePrefixes []string
	for _, o := range c.Ollama {
		if o.Remote && o.Prefix != "" {
			remotePrefixes = append(remotePrefixes, o.Prefix)
		}
	}
	for _, n := range c.Nodes {
		if n.Prefix != "" {
			remotePrefixes = append(remotePrefixes, n.Prefix)
		}
	}
	for _, r := range c.Routes {
		if len(r.On) == 0 {
			continue
		}
		for _, cand := range r.Chain {
			remote := false
			for _, p := range remotePrefixes {
				if strings.HasPrefix(cand, p) {
					remote = true
					break
				}
			}
			if remote {
				out = append(out, fmt.Sprintf("route %q may send a request off this machine: %q is remote and on=%v", r.Model, cand, r.On))
				break
			}
		}
	}
	return out
}

// Token reads the bearer token from the environment. A non-loopback bind
// with no token is refused here, not at the first request: a hub reachable
// from the network must not serve without one.
func (c *Config) Token(getenv func(string) string) (string, error) {
	tok := getenv(c.TokenEnv)
	if tok == "" && !IsLoopback(c.Bind) {
		return "", fmt.Errorf("bind %q is not loopback and %s is empty: refusing to serve without a token", c.Bind, c.TokenEnv)
	}
	return tok, nil
}

// IsLoopback reports whether addr is a listen address only this machine can
// reach.
func IsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "" {
		return false // every interface
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Save writes c to path in one step: a half-written hub.json is a hub that
// does not start after the next restart.
func Save(path string, c *Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hub-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o644)
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		_ = os.Remove(name)
		return werr
	}
	return nil
}

func parseDuration(raw string, def time.Duration) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("must not be negative")
	}
	return d, nil
}
