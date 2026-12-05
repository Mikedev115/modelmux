// Package config loads and validates the modelmux configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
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

// Config is the whole hub.json.
type Config struct {
	Bind     string         `json:"bind"`
	TokenEnv string         `json:"token_env"`
	Ollama   []OllamaSpec   `json:"ollama"`
	LlamaCPP []LlamaCPPSpec `json:"llamacpp"`
}

// OllamaSpec is one Ollama server the hub fronts. The hub never starts it:
// the server is already running, or it is not there and reports so.
type OllamaSpec struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
}

// LlamaCPPSpec is one llama-server binary and the GGUF files it serves, one
// process per model, started on first use and stopped when idle.
type LlamaCPPSpec struct {
	Name         string       `json:"name"`
	Binary       string       `json:"binary"`
	IdleTimeout  string       `json:"idle_timeout"`
	StartTimeout string       `json:"start_timeout"`
	Models       []LlamaModel `json:"models"`

	idle  time.Duration
	start time.Duration
}

// LlamaModel is one GGUF file served at a fixed port.
type LlamaModel struct {
	ID   string   `json:"id"`
	Path string   `json:"path"`
	Port int      `json:"port"`
	Ctx  int      `json:"ctx"`
	NGL  int      `json:"ngl"`
	Args []string `json:"args"`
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
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Config) normalize() error {
	if c.Bind == "" {
		c.Bind = DefaultBind
	}
	if _, _, err := net.SplitHostPort(c.Bind); err != nil {
		return fmt.Errorf("bind %q: %w", c.Bind, err)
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

	for i := range c.Ollama {
		o := &c.Ollama[i]
		if err := takeName(o.Name, "ollama"); err != nil {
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
		}
	}
	if len(c.Ollama) == 0 && len(c.LlamaCPP) == 0 {
		return fmt.Errorf("no backends configured")
	}
	return nil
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
