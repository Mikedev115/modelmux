package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
)

// maxConfigBody bounds one backend entry from the page. An entry is a few
// hundred bytes; anything larger is not a hub.json entry.
const maxConfigBody = 1 << 20

// testTimeout bounds the probe behind the page's test button: a backend that
// has not answered in this long is not one to add.
const testTimeout = 8 * time.Second

// configView is the whole editable hub.json as the admin page reads it. It
// carries environment variable names and TLS paths only: no value is ever
// resolved or read from the environment.
type configView struct {
	Path            string                         `json:"path"`
	Bind            string                         `json:"bind"`
	TokenEnv        string                         `json:"token_env"`
	AuthMode        string                         `json:"auth_mode"`
	APIFormat       string                         `json:"api_format"`
	EnableOpenAI    bool                           `json:"enable_openai"`
	EnableAnthropic bool                           `json:"enable_anthropic"`
	CORSOrigins     []string                       `json:"cors_origins"`
	Gateway         config.GatewayConfig           `json:"gateway"`
	Logging         config.LoggingConfig           `json:"logging"`
	Rag             config.RagConfig               `json:"rag"`
	TLSCert         string                         `json:"tls_cert"`
	TLSKey          string                         `json:"tls_key"`
	AllowPlaintext  bool                           `json:"allow_plaintext"`
	Backends        []config.Entry                 `json:"backends"`
	Keys            []config.KeySpec               `json:"keys"`
	Routes          []config.Route                 `json:"routes"`
	Selectors       map[string]config.Selector     `json:"selectors"`
	ModelLimits     map[string]config.ModelLimit   `json:"model_limits"`
	ModelSettings   map[string]config.ModelSetting `json:"model_settings"`
	Defaults        configDefaults                 `json:"defaults"`
}

// providerPreset is one ready-to-use provider template offered by the page so
// the page itself carries no URLs and users only fill key_env.
type providerPreset struct {
	ID       string   `json:"id"`
	Category string   `json:"category"`
	Kind     string   `json:"kind"`
	Brand    string   `json:"brand"`
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	BaseURL  string   `json:"base_url"`
	KeyEnv   string   `json:"key_env,omitempty"`
	Remote   bool     `json:"remote"`
	Models   []string `json:"models,omitempty"`
}

// viewOf copies a configuration into the view shape. Lists and the selector
// map are always present, even empty, so a page never has to tell "none" from
// null.
func viewOf(path string, cfg *config.Config) configView {
	keys := make([]config.KeySpec, 0, len(cfg.Keys))
	for _, k := range cfg.Keys {
		k.Scope = append([]string{}, k.Scope...)
		keys = append(keys, k)
	}
	routes := make([]config.Route, 0, len(cfg.Routes))
	for _, r := range cfg.Routes {
		r.Chain = append([]string{}, r.Chain...)
		r.On = append([]string{}, r.On...)
		routes = append(routes, r)
	}
	selectors := make(map[string]config.Selector, len(cfg.Selectors))
	for name, sel := range cfg.Selectors {
		sel.Targets = append([]string{}, sel.Targets...)
		selectors[name] = sel
	}
	modelLimits := make(map[string]config.ModelLimit, len(cfg.ModelLimits))
	for model, lim := range cfg.ModelLimits {
		modelLimits[model] = lim
	}
	modelSettings := make(map[string]config.ModelSetting, len(cfg.ModelSettings))
	for model, ms := range cfg.ModelSettings {
		ms.Aliases = append([]string(nil), ms.Aliases...)
		modelSettings[model] = ms
	}
	apiFmt := cfg.APIFormat
	if apiFmt == "" {
		apiFmt = config.APIFormatDual
	}
	cors := make([]string, 0, len(cfg.CORSOrigins))
	cors = append(cors, cfg.CORSOrigins...)

	gw := config.GatewayConfig{FallbackPolicy: config.FallbackExplicit}
	streamOn := true
	gw.Streaming = &streamOn
	if cfg.Gateway != nil {
		gw = *cfg.Gateway
		if gw.FallbackPolicy == "" {
			gw.FallbackPolicy = config.FallbackExplicit
		}
		if gw.Streaming == nil {
			gw.Streaming = &streamOn
		}
	}
	lg := config.LoggingConfig{Level: config.LogLevelInfo, RetentionDays: 30}
	trackOn := true
	lg.TrackUsage = &trackOn
	if cfg.Logging != nil {
		lg = *cfg.Logging
		if lg.Level == "" {
			lg.Level = config.LogLevelInfo
		}
		if lg.TrackUsage == nil {
			lg.TrackUsage = &trackOn
		}
	}
	return configView{
		Path:            path,
		Bind:            cfg.Bind,
		TokenEnv:        cfg.TokenEnv,
		AuthMode:        cfg.AuthMode,
		APIFormat:       apiFmt,
		EnableOpenAI:    cfg.OpenAIEnabled(),
		EnableAnthropic: cfg.AnthropicEnabled(),
		CORSOrigins:     cors,
		Gateway:         gw,
		Logging:         lg,
		Rag:             cfg.RagSettings(),
		TLSCert:         cfg.TLSCert,
		TLSKey:          cfg.TLSKey,
		AllowPlaintext:  cfg.AllowPlaintext,
		Backends:        cfg.Entries(),
		Keys:            keys,
		Routes:          routes,
		Selectors:       selectors,
		ModelLimits:     modelLimits,
		ModelSettings:   modelSettings,
		Defaults: configDefaults{
			OllamaBaseURL:    "http://127.0.0.1:11434",
			LMStudioBaseURL:  "http://127.0.0.1:1234/v1",
			LlamaBinary:      `C:\tools\llama.cpp\llama-server.exe`,
			CustomBaseURLOAI: "https://gateway.example/v1",
			CustomBaseURLAnt: "https://gateway.example",
			Presets: []providerPreset{
				{ID: "anthropic", Category: "cloud", Kind: "anthropic", Brand: "anthropic", Name: "anthropic", Label: "Anthropic", BaseURL: "https://api.anthropic.com", KeyEnv: "ANTHROPIC_API_KEY", Remote: true, Models: []string{"claude-sonnet-4-5", "claude-haiku-4-5"}},
				{ID: "openai", Category: "cloud", Kind: "openai", Brand: "openai", Name: "openai", Label: "OpenAI", BaseURL: "https://api.openai.com/v1", KeyEnv: "OPENAI_API_KEY", Remote: true},
				{ID: "google", Category: "cloud", Kind: "google", Brand: "google", Name: "google", Label: "Google Gemini", BaseURL: "https://generativelanguage.googleapis.com", KeyEnv: "GEMINI_API_KEY", Remote: true, Models: []string{"gemini-2.5-pro", "gemini-2.5-flash"}},
				{ID: "deepseek", Category: "cloud", Kind: "openai", Brand: "deepseek", Name: "deepseek", Label: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", KeyEnv: "DEEPSEEK_API_KEY", Remote: true},
				{ID: "groq", Category: "cloud", Kind: "openai", Brand: "groq", Name: "groq", Label: "Groq", BaseURL: "https://api.groq.com/openai/v1", KeyEnv: "GROQ_API_KEY", Remote: true},
				{ID: "mistral", Category: "cloud", Kind: "openai", Brand: "mistral", Name: "mistral", Label: "Mistral AI", BaseURL: "https://api.mistral.ai/v1", KeyEnv: "MISTRAL_API_KEY", Remote: true},
				{ID: "xai", Category: "cloud", Kind: "openai", Brand: "xai", Name: "xai", Label: "xAI (Grok)", BaseURL: "https://api.x.ai/v1", KeyEnv: "XAI_API_KEY", Remote: true},
				{ID: "together", Category: "cloud", Kind: "openai", Brand: "cloud", Name: "together", Label: "Together AI", BaseURL: "https://api.together.xyz/v1", KeyEnv: "TOGETHER_API_KEY", Remote: true},
				{ID: "fireworks", Category: "cloud", Kind: "openai", Brand: "cloud", Name: "fireworks", Label: "Fireworks AI", BaseURL: "https://api.fireworks.ai/inference/v1", KeyEnv: "FIREWORKS_API_KEY", Remote: true},
				{ID: "openrouter", Category: "router", Kind: "openai", Brand: "openrouter", Name: "openrouter", Label: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", KeyEnv: "OPENROUTER_API_KEY", Remote: true},
				{ID: "siliconflow", Category: "router", Kind: "openai", Brand: "cloud", Name: "siliconflow", Label: "SiliconFlow", BaseURL: "https://api.siliconflow.cn/v1", KeyEnv: "SILICONFLOW_API_KEY", Remote: true},
				{ID: "maxplus", Category: "router", Kind: "anthropic", Brand: "anthropic", Name: "maxplus", Label: "MaxPlus", BaseURL: "https://api.maxplus.me", KeyEnv: "MAXPLUS_API_KEY", Remote: true, Models: []string{"claude-sonnet-4-5"}},
				{ID: "ollama", Category: "local", Kind: "ollama", Brand: "ollama", Name: "local", Label: "Ollama", BaseURL: "http://127.0.0.1:11434", Remote: false},
				{ID: "lmstudio", Category: "local", Kind: "openai", Brand: "lmstudio", Name: "lmstudio", Label: "LM Studio", BaseURL: "http://127.0.0.1:1234/v1", Remote: false},
				{ID: "llamacpp", Category: "local", Kind: "llamacpp", Brand: "llamacpp", Name: "llamacpp", Label: "llama.cpp", BaseURL: "", Remote: false},
				{ID: "vllm", Category: "local", Kind: "openai", Brand: "vllm", Name: "vllm", Label: "vLLM", BaseURL: "http://127.0.0.1:8000/v1", Remote: false},
				{ID: "sglang", Category: "local", Kind: "openai", Brand: "sglang", Name: "sglang", Label: "SGLang", BaseURL: "http://127.0.0.1:30000/v1", Remote: false},
				{ID: "localai", Category: "local", Kind: "openai", Brand: "cloud", Name: "localai", Label: "LocalAI", BaseURL: "http://127.0.0.1:8080/v1", Remote: false},
				{ID: "node", Category: "local", Kind: "node", Brand: "node", Name: "node", Label: "modelmux Node", BaseURL: "http://127.0.0.1:11435", KeyEnv: "NODE_TOKEN", Remote: true},
			},
		},
	}
}

// configDefaults are what the form offers before anything is typed. They live
// here rather than in the page so the page carries no URL of its own.
type configDefaults struct {
	OllamaBaseURL    string           `json:"ollama_base_url"`
	LMStudioBaseURL  string           `json:"lmstudio_base_url"`
	LlamaBinary      string           `json:"llamacpp_binary"`
	CustomBaseURLOAI string           `json:"custom_base_url_openai"`
	CustomBaseURLAnt string           `json:"custom_base_url_anthropic"`
	Presets          []providerPreset `json:"presets"`
}

// SetConfig gives the server the configuration it was started from and the
// path it came from. Without it the hub serves but cannot be edited: a write
// would have nowhere to land.
func (s *Server) SetConfig(path string, cfg *config.Config) {
	s.cfgMu.Lock()
	s.cfgPath = path
	s.cfg = cfg
	s.cfgMu.Unlock()
	s.analytics.attachFile(path)
	s.reloadKeys(cfg)
	s.applyLiveConfig(cfg)
	s.setRagConfig(path, cfg)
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
	writeJSON(w, viewOf(path, cfg))
}

// writeRestartJSON is the answer a settings, key, route or selector write
// gives: saved to hub.json, and the running process keeps what it read at
// start until it is restarted. Backends stay live and answer {"ok":true}.
func writeRestartJSON(w http.ResponseWriter) {
	writeJSON(w, map[string]any{"ok": true, "restart_required": true})
}

// configDeleteError answers a delete that either removed the entry or names
// the one reason it did not.
func configDeleteError(w http.ResponseWriter, err error, notFound error, code string) {
	switch {
	case err == nil:
		writeRestartJSON(w)
	case errors.Is(err, notFound):
		writeError(w, http.StatusNotFound, "invalid_request_error", code, err.Error())
	case err != nil:
		writeSaveError(w, err)
	}
}

// settingsSave writes the listener, token, CORS, protocol, gateway and logging
// fields. The new values are validated and saved; the listener itself is opened
// once at start, so the answer says a restart is required.
func (s *Server) settingsSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Bind            string                `json:"bind"`
		TokenEnv        string                `json:"token_env"`
		AuthMode        *string               `json:"auth_mode,omitempty"`
		APIFormat       *string               `json:"api_format,omitempty"`
		EnableOpenAI    *bool                 `json:"enable_openai,omitempty"`
		EnableAnthropic *bool                 `json:"enable_anthropic,omitempty"`
		CORSOrigins     *[]string             `json:"cors_origins,omitempty"`
		Gateway         *config.GatewayConfig `json:"gateway,omitempty"`
		Logging         *config.LoggingConfig `json:"logging,omitempty"`
		TLSCert         string                `json:"tls_cert"`
		TLSKey          string                `json:"tls_key"`
		AllowPlaintext  bool                  `json:"allow_plaintext"`
	}
	if err := readJSONBody(w, r, &body, "settings"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.Bind = body.Bind
		c.TokenEnv = body.TokenEnv
		c.TLSCert = body.TLSCert
		c.TLSKey = body.TLSKey
		c.AllowPlaintext = body.AllowPlaintext
		if body.AuthMode != nil {
			c.AuthMode = strings.TrimSpace(*body.AuthMode)
		}
		if body.APIFormat != nil {
			c.APIFormat = strings.TrimSpace(*body.APIFormat)
		}
		if body.EnableOpenAI != nil {
			v := *body.EnableOpenAI
			c.EnableOpenAI = &v
		}
		if body.EnableAnthropic != nil {
			v := *body.EnableAnthropic
			c.EnableAnthropic = &v
		}
		if body.CORSOrigins != nil {
			cleaned := make([]string, 0, len(*body.CORSOrigins))
			for _, o := range *body.CORSOrigins {
				if trimmed := strings.TrimSpace(o); trimmed != "" {
					cleaned = append(cleaned, trimmed)
				}
			}
			c.CORSOrigins = cleaned
		}
		if body.Gateway != nil {
			gw := *body.Gateway
			c.Gateway = &gw
		}
		if body.Logging != nil {
			lg := *body.Logging
			c.Logging = &lg
		}
		return nil
	})
	if err != nil {
		writeSaveError(w, err)
		return
	}
	writeRestartJSON(w)
}

// envCheck reports whether an environment variable name is set in the hub's
// process environment. It returns only a boolean, never the secret value.
func (s *Server) envCheck(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		writeJSON(w, map[string]any{"name": "", "found": false})
		return
	}
	found := strings.TrimSpace(os.Getenv(name)) != ""
	writeJSON(w, map[string]any{"name": name, "found": found})
}

// configExport returns the current sanitized hub.json for download/backup.
func (s *Server) configExport(w http.ResponseWriter, r *http.Request) {
	s.cfgMu.Lock()
	cfg := s.cfg
	s.cfgMu.Unlock()
	if cfg == nil {
		writeError(w, http.StatusConflict, "api_error", "no_config_file", "this hub was started without a configuration file")
		return
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "api_error", "encode_failed", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="hub.json"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(append(data, '\n'))
}

// configImport validates and applies an uploaded hub.json atomically.
func (s *Server) configImport(w http.ResponseWriter, r *http.Request) {
	var imported config.Config
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&imported); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", "the imported config is not valid hub.json: "+err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		*c = imported
		return nil
	})
	if err != nil {
		writeSaveError(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "restart_required": true})
}

// authModeSave switches between No-Auth (loopback only) and API Key mode live.
func (s *Server) authModeSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AuthMode string `json:"auth_mode"`
	}
	if err := readJSONBody(w, r, &body, "auth_mode"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.AuthMode = strings.TrimSpace(body.AuthMode)
		return nil
	})
	if err != nil {
		writeSaveError(w, err)
		return
	}
	if strings.TrimSpace(body.AuthMode) == config.AuthModeNone && s.authRequired() {
		// Saved, but this listener still reaches past the machine, so the key
		// stays required until the next start.
		writeRestartJSON(w)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// keyGenerate mints a cryptographically random API key, stores only its
// SHA-256 hash and non-secret prefix in hub.json, activates it immediately in
// memory, and returns the raw key once for the operator to copy.
func (s *Server) keyGenerate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name          string   `json:"name"`
		Scope         []string `json:"scope"`
		RPM           int      `json:"rpm"`
		DailyRequests int      `json:"daily_requests"`
		TPM           int      `json:"tpm"`
		DailyTokens   int      `json:"daily_tokens"`
		MonthlyUSD    float64  `json:"monthly_usd"`
	}
	if err := readJSONBody(w, r, &body, "key"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", "key name is required")
		return
	}
	var rnd [24]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		writeError(w, http.StatusInternalServerError, "api_error", "rand_failed", "failed to generate random key")
		return
	}
	rawKey := "mmx_live_" + hex.EncodeToString(rnd[:])
	prefix := rawKey[:15] + "••••" + rawKey[len(rawKey)-4:]
	record := config.KeySpec{
		Name:          name,
		TokenHash:     SHA256Hex(rawKey),
		KeyPrefix:     prefix,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Revoked:       false,
		Scope:         body.Scope,
		RPM:           body.RPM,
		DailyRequests: body.DailyRequests,
		TPM:           body.TPM,
		DailyTokens:   body.DailyTokens,
		MonthlyUSD:    body.MonthlyUSD,
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.UpsertKey(record)
		return nil
	})
	if err != nil {
		writeSaveError(w, err)
		return
	}
	writeJSON(w, map[string]any{
		"ok":     true,
		"key":    rawKey,
		"record": record,
	})
}

// keyRevoke toggles the revoked state of a key live without restart.
func (s *Server) keyRevoke(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body struct {
		Revoked bool `json:"revoked"`
	}
	if err := readJSONBody(w, r, &body, "revoke"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		return c.SetKeyRevoked(name, body.Revoked)
	})
	switch {
	case err == nil:
		writeJSON(w, map[string]any{"ok": true, "revoked": body.Revoked})
	case errors.Is(err, config.ErrNoSuchKey):
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_key", err.Error())
	default:
		writeSaveError(w, err)
	}
}

// modelSettingSave updates live per-model settings (enable/disable, aliases,
// context cap, default temperature/max_tokens, routing priority) and optional
// limits in one atomic write without restart.
func (s *Server) modelSettingSave(w http.ResponseWriter, r *http.Request) {
	model := r.PathValue("id")
	if !config.ValidModelID(model) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", "model is missing or not a model id")
		return
	}
	var body struct {
		Enabled     *bool                `json:"enabled,omitempty"`
		Aliases     []string             `json:"aliases,omitempty"`
		MaxContext  int                  `json:"max_context,omitempty"`
		Temperature *float64             `json:"temperature,omitempty"`
		MaxTokens   int                  `json:"max_tokens,omitempty"`
		Priority    int                  `json:"priority,omitempty"`
		Pricing     *config.ModelPricing `json:"pricing,omitempty"`
		Cache       *config.ModelCache   `json:"cache,omitempty"`
		Limit       *config.ModelLimit   `json:"limit,omitempty"`
	}
	if err := readJSONBody(w, r, &body, "model_setting"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		ms := config.ModelSetting{
			Enabled:     body.Enabled,
			Aliases:     body.Aliases,
			MaxContext:  body.MaxContext,
			Temperature: body.Temperature,
			MaxTokens:   body.MaxTokens,
			Priority:    body.Priority,
			Pricing:     body.Pricing,
			Cache:       body.Cache,
		}
		if ms.Enabled != nil && *ms.Enabled {
			// Normalize explicit true to nil so default-enabled stays compact.
			ms.Enabled = nil
		}
		c.UpsertModelSetting(model, ms)
		if body.Limit != nil {
			c.UpsertModelLimit(model, *body.Limit)
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// modelSettingDelete resets a model's overrides and limits back to defaults live.
func (s *Server) modelSettingDelete(w http.ResponseWriter, r *http.Request) {
	model := r.PathValue("id")
	if !config.ValidModelID(model) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", "model is missing or not a model id")
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		delete(c.ModelSettings, model)
		delete(c.ModelLimits, model)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// maintenanceClearLogs clears the in-memory hub log ring.
func (s *Server) maintenanceClearLogs(w http.ResponseWriter, r *http.Request) {
	ring := s.logs
	if ring == nil {
		ring = liveLogs.Load()
	}
	if ring != nil {
		ring.clear()
	}
	writeJSON(w, map[string]any{"ok": true})
}

// maintenanceClearCache resets transient conflict, rate-limit, and optionally analytics caches.
func (s *Server) maintenanceClearCache(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClearAnalytics bool `json:"clear_analytics"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBody)).Decode(&body)

	s.conflictMu.Lock()
	s.reported = map[string]bool{}
	s.conflictMu.Unlock()
	s.modelLimits.clear()
	s.cache.clearAll()
	if body.ClearAnalytics {
		s.analytics.clear()
	}
	writeJSON(w, map[string]any{"ok": true})
}

// keySave adds or replaces one KeySpec, with token_env an environment
// variable name only. The secret is read from that variable when the hub
// starts, never through this route.
func (s *Server) keySave(w http.ResponseWriter, r *http.Request) {
	var body config.KeySpec
	if err := readJSONBody(w, r, &body, "key"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.UpsertKey(body)
		return nil
	})
	if err != nil {
		writeSaveError(w, err)
		return
	}
	writeRestartJSON(w)
}

// keyDelete drops the key with this name.
func (s *Server) keyDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	err := s.saveConfig(func(c *config.Config) error { return c.RemoveKey(name) })
	configDeleteError(w, err, config.ErrNoSuchKey, "no_such_key")
}

// routeSave adds or replaces the route for one model.
func (s *Server) routeSave(w http.ResponseWriter, r *http.Request) {
	var body config.Route
	if err := readJSONBody(w, r, &body, "route"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.UpsertRoute(body)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeRestartJSON(w)
}

// routeDelete drops the route for this model.
func (s *Server) routeDelete(w http.ResponseWriter, r *http.Request) {
	model := r.PathValue("model")
	err := s.saveConfig(func(c *config.Config) error { return c.RemoveRoute(model) })
	configDeleteError(w, err, config.ErrNoSuchRoute, "no_such_route")
}

// selectorSave adds or replaces one selector. The selector's name is the key
// of the Config.Selectors map, so it travels beside the Selector fields.
func (s *Server) selectorSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string   `json:"name"`
		Strategy string   `json:"strategy"`
		Targets  []string `json:"targets"`
	}
	if err := readJSONBody(w, r, &body, "selector"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.UpsertSelector(body.Name, config.Selector{Strategy: body.Strategy, Targets: body.Targets})
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeRestartJSON(w)
}

// selectorDelete drops the selector with this name.
func (s *Server) selectorDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	err := s.saveConfig(func(c *config.Config) error { return c.RemoveSelector(name) })
	configDeleteError(w, err, config.ErrNoSuchSelector, "no_such_selector")
}

// gatewaySave writes live gateway settings (API format, protocol toggles, CORS,
// gateway reliability, and logging/telemetry) and applies them without restart.
func (s *Server) gatewaySave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIFormat       *string               `json:"api_format,omitempty"`
		EnableOpenAI    *bool                 `json:"enable_openai,omitempty"`
		EnableAnthropic *bool                 `json:"enable_anthropic,omitempty"`
		CORSOrigins     *[]string             `json:"cors_origins,omitempty"`
		Gateway         *config.GatewayConfig `json:"gateway,omitempty"`
		Logging         *config.LoggingConfig `json:"logging,omitempty"`
		Rag             *config.RagConfig     `json:"rag,omitempty"`
	}
	if err := readJSONBody(w, r, &body, "gateway"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		if body.APIFormat != nil {
			c.APIFormat = strings.TrimSpace(*body.APIFormat)
		}
		if body.EnableOpenAI != nil {
			v := *body.EnableOpenAI
			c.EnableOpenAI = &v
		}
		if body.EnableAnthropic != nil {
			v := *body.EnableAnthropic
			c.EnableAnthropic = &v
		}
		if body.CORSOrigins != nil {
			cleaned := make([]string, 0, len(*body.CORSOrigins))
			for _, o := range *body.CORSOrigins {
				if trimmed := strings.TrimSpace(o); trimmed != "" {
					cleaned = append(cleaned, trimmed)
				}
			}
			c.CORSOrigins = cleaned
		}
		if body.Gateway != nil {
			gw := *body.Gateway
			c.Gateway = &gw
		}
		if body.Logging != nil {
			lg := *body.Logging
			c.Logging = &lg
		}
		if body.Rag != nil {
			ragCfg := *body.Rag
			c.Rag = &ragCfg
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// limitSave sets live per-model concurrency, RPM, TPM and daily token limits
// and enforces them immediately on the next request without restarting.
func (s *Server) limitSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model       string `json:"model"`
		Concurrency int    `json:"concurrency"`
		RPM         int    `json:"rpm"`
		TPM         int    `json:"tpm"`
		DailyTokens int    `json:"daily_tokens"`
	}
	if err := readJSONBody(w, r, &body, "limit"); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_json", err.Error())
		return
	}
	if !config.ValidModelID(body.Model) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", "model is missing or not a model id")
		return
	}
	err := s.saveConfig(func(c *config.Config) error {
		c.UpsertModelLimit(body.Model, config.ModelLimit{
			Concurrency: body.Concurrency,
			RPM:         body.RPM,
			TPM:         body.TPM,
			DailyTokens: body.DailyTokens,
		})
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// limitDelete removes the per-model limit for model and takes effect live.
func (s *Server) limitDelete(w http.ResponseWriter, r *http.Request) {
	model := r.PathValue("model")
	err := s.saveConfig(func(c *config.Config) error { return c.RemoveModelLimit(model) })
	switch {
	case err == nil:
		writeJSON(w, map[string]any{"ok": true})
	case errors.Is(err, config.ErrNoSuchLimit):
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_limit", err.Error())
	default:
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
	}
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
		if i == 200 {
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

// saveConfig is the one path every admin configuration write takes: settings,
// keys, routes, selectors and backends. It validates the change, proves it
// builds backends, writes it, then swaps the live list. The new backends are
// built before anything is written, so a change that cannot work is refused
// while the hub still serves what it served a moment ago.
//
// A loaded model the change does not touch keeps its process and its requests.
// The ones it does touch are stopped after the lock is released: every request
// reads the configuration, and none should wait for another model to exit.
func (s *Server) saveConfig(mutate func(*config.Config) error) error {
	stop, err := s.swapConfig(mutate)
	if err != nil {
		return err
	}
	stop()
	return nil
}

// swapConfig is saveConfig up to the moment the new configuration serves. It
// returns what stops the processes the old one leaves behind.
func (s *Server) swapConfig(mutate func(*config.Config) error) (stop func(), err error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil || s.cfgPath == "" {
		return nil, errors.New("this hub was started without a configuration file, so there is nothing to write")
	}
	next := cloneConfig(*s.cfg)
	if err := mutate(&next); err != nil {
		return nil, err
	}
	if err := next.Normalize(); err != nil {
		return nil, err
	}
	if err := s.checkAdminLeft(s.cfg, &next); err != nil {
		return nil, err
	}
	built, err := hub.Build(&next)
	if err != nil {
		return nil, err
	}
	if err := config.Save(s.cfgPath, &next); err != nil {
		for _, b := range built {
			_ = b.Close()
		}
		return nil, fmt.Errorf("write %s: %w", s.cfgPath, err)
	}
	var retire []func()
	for _, o := range s.backendList() {
		i := slices.IndexFunc(built, func(n backend.Backend) bool { return n.Name() == o.Name() })
		if i >= 0 {
			if kept, stopChanged, ok := backend.Adopt(built[i], o); ok {
				built[i] = kept
				retire = append(retire, stopChanged)
				continue
			}
		}
		retire = append(retire, func() { _ = o.Close() })
	}
	s.mu.Lock()
	s.backends = built
	s.routes = append([]config.Route(nil), next.Routes...)
	s.mu.Unlock()
	s.cooldown.clearAll()
	s.cfg = &next
	s.applyLiveConfig(&next)
	s.reloadKeys(&next)
	s.setRagConfig(s.cfgPath, &next)
	return func() {
		for _, f := range retire {
			f()
		}
	}, nil
}

// readJSONBody decodes one admin write body under the 1 MiB configuration
// cap. Unknown fields are ignored, as they are on a backend entry.
func readJSONBody(w http.ResponseWriter, r *http.Request, v any, what string) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBody))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("the %s is not valid JSON: %w", what, err)
	}
	return nil
}

// readEntry decodes one backend entry from the request body.
func readEntry(w http.ResponseWriter, r *http.Request) (config.Entry, error) {
	var body config.Entry
	err := readJSONBody(w, r, &body, "entry")
	return body, err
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
	out.OpenAI = append([]config.OpenAISpec(nil), c.OpenAI...)
	for i := range out.OpenAI {
		out.OpenAI[i].Models = append([]string(nil), c.OpenAI[i].Models...)
		out.OpenAI[i].Capabilities = append([]string(nil), c.OpenAI[i].Capabilities...)
	}
	if len(c.CORSOrigins) > 0 {
		out.CORSOrigins = append([]string(nil), c.CORSOrigins...)
	}
	if c.EnableOpenAI != nil {
		v := *c.EnableOpenAI
		out.EnableOpenAI = &v
	}
	if c.EnableAnthropic != nil {
		v := *c.EnableAnthropic
		out.EnableAnthropic = &v
	}
	if c.Gateway != nil {
		gw := *c.Gateway
		if c.Gateway.Streaming != nil {
			v := *c.Gateway.Streaming
			gw.Streaming = &v
		}
		out.Gateway = &gw
	}
	if c.Logging != nil {
		lg := *c.Logging
		if c.Logging.TrackUsage != nil {
			v := *c.Logging.TrackUsage
			lg.TrackUsage = &v
		}
		out.Logging = &lg
	}
	if c.Rag != nil {
		ragCfg := *c.Rag
		out.Rag = &ragCfg
	}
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
	if len(c.ModelLimits) > 0 {
		out.ModelLimits = make(map[string]config.ModelLimit, len(c.ModelLimits))
		for k, v := range c.ModelLimits {
			out.ModelLimits[k] = v
		}
	}
	if len(c.ModelSettings) > 0 {
		out.ModelSettings = make(map[string]config.ModelSetting, len(c.ModelSettings))
		for k, v := range c.ModelSettings {
			vCopy := v
			vCopy.Aliases = append([]string(nil), v.Aliases...)
			if v.Enabled != nil {
				b := *v.Enabled
				vCopy.Enabled = &b
			}
			if v.Temperature != nil {
				f := *v.Temperature
				vCopy.Temperature = &f
			}
			if v.Pricing != nil {
				p := *v.Pricing
				vCopy.Pricing = &p
			}
			if v.Cache != nil {
				cacheCfg := *v.Cache
				vCopy.Cache = &cacheCfg
			}
			out.ModelSettings[k] = vCopy
		}
	}
	return out
}
