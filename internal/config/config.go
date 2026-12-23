// Package config loads and validates the modelmux configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Defaults a configuration may leave out.
const (
	DefaultBind         = "127.0.0.1:11435"
	DefaultTokenEnv     = "MODELMUX_TOKEN"
	DefaultIdleTimeout  = 15 * time.Minute
	DefaultStartTimeout = 2 * time.Minute
)

// Model kinds a llama.cpp model may declare. Chat is the default; the other
// two need llama-server flags the adapter adds from this field.
const (
	KindChat      = "chat"
	KindEmbedding = "embedding"
	KindRerank    = "rerank"
)

// What a model may declare it can do. Vision is not a kind: the projector is
// an operator's llama-server flag, so a model that has one says so here.
const (
	CapChat      = "chat"
	CapEmbedding = "embedding"
	CapRerank    = "rerank"
	CapVision    = "vision"
)

// ValidCapability reports whether name is a capability a model may declare.
func ValidCapability(name string) bool {
	switch name {
	case CapChat, CapEmbedding, CapRerank, CapVision:
		return true
	}
	return false
}

// modelIDRe is what a model id may be. The same rule is applied to an id a
// request carries, so an id can never arrive as a different thing than the
// key it is looked up by: no whitespace, no control character, no "..".
var modelIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)

// ValidModelID reports whether id is shaped like a model id.
func ValidModelID(id string) bool {
	return modelIDRe.MatchString(id) && !strings.Contains(id, "..")
}

// envKeyRe is what an environment variable name may be, as the C library and
// Windows both read one. A name that fails this is silently ignored by the
// child, so it is refused here instead of becoming a setting that does nothing.
var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// prefixRe is a namespace a backend's model ids carry: "desk:qwen3-4b".
// It keeps two machines that serve the same GGUF apart, and tells a reader
// where a model lives without asking the hub.
var prefixRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*:$`)

// paramPathRe is what a filter path may be: a dotted key, "stop.0" for the
// first element of an array. No bracket, quote or space, so a path can only
// name keys and indexes and never a syntax of its own.
var paramPathRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// metadataKeyRe is what a model's metadata key may be: a label written in
// hub.json and shown to clients, lowercase so two spellings cannot become two
// keys for the same fact.
var metadataKeyRe = regexp.MustCompile(`^[a-z0-9_.-]{1,32}$`)

// modelScopePrefix marks a key's scope entry as a model grant rather than a
// backend name: "model:qwen*" reaches every model id that matches, on every
// backend the same key may already use.
const modelScopePrefix = "model:"

// What one model's metadata may hold. It is copied into every /v1/models and
// state answer, so it is bounded where it is read rather than at each reader.
const (
	maxMetadataKeys = 32
	maxMetadataLen  = 256
)

// Selector strategies: how a virtual model id picks the model that answers it.
const (
	// SelectorPin always names targets[0]: the order the operator wrote is
	// the order it wants.
	SelectorPin = "pin"
	// SelectorWarm names the first target already loaded, so a request that
	// can be answered now is not made to pay for a load.
	SelectorWarm = "warm"
	// SelectorLeastBusy names the target with the fewest requests in flight.
	SelectorLeastBusy = "least_busy"
	// SelectorLatency names the target with the lowest recent latency.
	SelectorLatency = "latency"
	// SelectorRoundRobin rotates through targets in the order written.
	SelectorRoundRobin = "round_robin"
)

// Gateway API export profiles: every provider in the hub stays pooled together
// regardless of which client-facing format the gateway highlights.
const (
	APIFormatDual      = "dual"
	APIFormatOpenAI    = "openai"
	APIFormatAnthropic = "anthropic"
)

// AuthMode controls whether the gateway requires API keys or runs open on loopback.
const (
	AuthModeNone   = "none"
	AuthModeAPIKey = "api_key"
)

// FallbackPolicy controls how the gateway handles backend failures.
// Requests never leave the machine unless an explicit route declares a non-empty on list.
const (
	FallbackExplicit  = "explicit"
	FallbackLocalOnly = "local_only"
	FallbackFailFast  = "fail_fast"
)

// TokenSaver modes: trim tool results before a backend sees them.
const (
	TokenSaverOff      = "off"
	TokenSaverLossless = "lossless"
	TokenSaverSafe     = "safe"
)

// Logging levels supported by the live hub logger.
const (
	LogLevelError = "error"
	LogLevelWarn  = "warn"
	LogLevelInfo  = "info"
	LogLevelDebug = "debug"
)

// sha256HexRe matches a 64-character lowercase hex SHA-256 digest for generated API keys.
var sha256HexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ModelLimit caps traffic to one model id across all providers (local or cloud).
// Zero on any field leaves that dimension uncapped.
type ModelLimit struct {
	Concurrency int `json:"concurrency,omitempty"`
	RPM         int `json:"rpm,omitempty"`
	TPM         int `json:"tpm,omitempty"`
	DailyTokens int `json:"daily_tokens,omitempty"`
}

// ModelPricing declares what a model costs per million tokens, in USD.
type ModelPricing struct {
	InputPerMtok  float64 `json:"input_per_mtok,omitempty"`
	OutputPerMtok float64 `json:"output_per_mtok,omitempty"`
}

// ModelCache sets the response cache kept for one model. A non-nil Cache is
// what enables the cache, so its defaults are filled rather than cleared.
type ModelCache struct {
	TTL        string `json:"ttl,omitempty"`
	MaxEntries int    `json:"max_entries,omitempty"`
	MaxBytes   int64  `json:"max_bytes,omitempty"`
}

// ModelSetting holds live per-model gateway overrides across every backend kind.
type ModelSetting struct {
	Enabled     *bool         `json:"enabled,omitempty"`
	Aliases     []string      `json:"aliases,omitempty"`
	MaxContext  int           `json:"max_context,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Priority    int           `json:"priority,omitempty"`
	Pricing     *ModelPricing `json:"pricing,omitempty"`
	Cache       *ModelCache   `json:"cache,omitempty"`
}

// IsEnabled reports whether the model is active on the gateway (enabled by default).
func (m ModelSetting) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

// IsEmpty reports whether all fields hold their default/unset values.
func (m ModelSetting) IsEmpty() bool {
	return m.IsEnabled() &&
		len(m.Aliases) == 0 &&
		m.MaxContext == 0 &&
		m.Temperature == nil &&
		m.MaxTokens == 0 &&
		m.Priority == 0 &&
		m.Pricing == nil &&
		m.Cache == nil
}

// GatewayConfig holds live request reliability and transport policies.
type GatewayConfig struct {
	RequestTimeout string `json:"request_timeout,omitempty"`
	MaxRetries     int    `json:"max_retries,omitempty"`
	FallbackPolicy string `json:"fallback_policy,omitempty"`
	MaxConcurrent  int    `json:"max_concurrent,omitempty"`
	Streaming      *bool  `json:"streaming,omitempty"`
	// TokenSaver trims tool results before a backend sees them; "off",
	// "lossless" (default when empty), or "safe".
	TokenSaver string `json:"token_saver,omitempty"`
}

// Timeout returns the parsed request timeout, or 0 when uncapped.
func (g *GatewayConfig) Timeout() time.Duration {
	if g == nil || strings.TrimSpace(g.RequestTimeout) == "" {
		return 0
	}
	d, err := parseDuration(g.RequestTimeout, 0)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// StreamingEnabled reports whether SSE streaming responses are allowed (default true).
func (g *GatewayConfig) StreamingEnabled() bool {
	return g == nil || g.Streaming == nil || *g.Streaming
}

// Policy returns the configured fallback policy, defaulting to explicit routes only.
func (g *GatewayConfig) Policy() string {
	if g == nil || g.FallbackPolicy == "" {
		return FallbackExplicit
	}
	return g.FallbackPolicy
}

// TokenSaverMode returns the configured token saver mode, defaulting to lossless.
func (g *GatewayConfig) TokenSaverMode() string {
	if g == nil || g.TokenSaver == "" {
		return TokenSaverLossless
	}
	return g.TokenSaver
}

// LoggingConfig controls live log verbosity and token usage telemetry.
type LoggingConfig struct {
	Level         string `json:"level,omitempty"`
	TrackUsage    *bool  `json:"track_usage,omitempty"`
	RetentionDays int    `json:"retention_days,omitempty"`
}

// LevelOrDefault returns the active log level, defaulting to info.
func (l *LoggingConfig) LevelOrDefault() string {
	if l == nil || l.Level == "" {
		return LogLevelInfo
	}
	return l.Level
}

// TrackUsageEnabled reports whether request/token analytics recording is enabled (default true).
func (l *LoggingConfig) TrackUsageEnabled() bool {
	return l == nil || l.TrackUsage == nil || *l.TrackUsage
}

// Defaults for the rag section when it or one of its fields is absent.
const (
	defaultRagDir               = "rag"
	defaultRagChunkChars        = 2000
	defaultRagChunkOverlapChars = 200
	defaultRagMaxFileBytes      = 10485760
)

// RagConfig configures retrieval over local documents: where chunks live, how
// they are cut, and which embedding model indexes them.
type RagConfig struct {
	Dir                   string `json:"dir,omitempty"`
	DefaultEmbeddingModel string `json:"default_embedding_model,omitempty"`
	ChunkChars            int    `json:"chunk_chars,omitempty"`
	ChunkOverlapChars     int    `json:"chunk_overlap_chars,omitempty"`
	MaxFileBytes          int64  `json:"max_file_bytes,omitempty"`
}

// withDefaults returns r with its zero fields replaced by the RAG defaults.
func (r RagConfig) withDefaults() RagConfig {
	if r.Dir == "" {
		r.Dir = defaultRagDir
	}
	if r.ChunkChars == 0 {
		r.ChunkChars = defaultRagChunkChars
	}
	if r.ChunkOverlapChars == 0 {
		r.ChunkOverlapChars = defaultRagChunkOverlapChars
	}
	if r.MaxFileBytes == 0 {
		r.MaxFileBytes = defaultRagMaxFileBytes
	}
	return r
}

// RagSettings returns the effective RAG configuration, defaulting every unset
// field. It is a copy, so callers cannot mutate the loaded configuration.
func (c *Config) RagSettings() RagConfig {
	var r RagConfig
	if c != nil && c.Rag != nil {
		r = *c.Rag
	}
	return r.withDefaults()
}

// Config is the whole hub.json.
type Config struct {
	Bind     string `json:"bind"`
	TokenEnv string `json:"token_env"`
	// AuthMode selects explicit "none" (loopback only) or "api_key" auth enforcement.
	AuthMode string `json:"auth_mode,omitempty"`
	// APIFormat is the gateway's default client-facing protocol profile ("dual",
	// "openai", or "anthropic"). All configured providers stay pooled in the hub.
	APIFormat string `json:"api_format,omitempty"`
	// EnableOpenAI and EnableAnthropic toggle the respective protocol endpoints live.
	EnableOpenAI    *bool          `json:"enable_openai,omitempty"`
	EnableAnthropic *bool          `json:"enable_anthropic,omitempty"`
	CORSOrigins     []string       `json:"cors_origins,omitempty"`
	Gateway         *GatewayConfig `json:"gateway,omitempty"`
	Logging         *LoggingConfig `json:"logging,omitempty"`
	// Rag configures local document retrieval; absent means the defaults.
	Rag      *RagConfig     `json:"rag,omitempty"`
	Ollama   []OllamaSpec   `json:"ollama,omitempty"`
	LlamaCPP []LlamaCPPSpec `json:"llamacpp,omitempty"`
	Nodes    []NodeSpec     `json:"nodes,omitempty"`
	Routes   []Route        `json:"routes,omitempty"`
	Keys     []KeySpec      `json:"keys,omitempty"`
	// Selectors are virtual model ids a client may ask for: a name that picks
	// one of several configured models by a strategy, instead of naming the
	// model the operator chose for it today.
	Selectors map[string]Selector `json:"selectors,omitempty"`
	// ModelLimits are live per-model rate, token and concurrency caps enforced
	// by the hub across every backend kind (local and cloud).
	ModelLimits map[string]ModelLimit `json:"model_limits,omitempty"`
	// ModelSettings are live per-model gateway settings (enable/disable, aliases,
	// context cap, default temperature/max_tokens, routing priority).
	ModelSettings map[string]ModelSetting `json:"model_settings,omitempty"`

	// TLSCert and TLSKey turn the listener into HTTPS. A key over plain TCP
	// on a network is a key anyone on that network can read, so a bind
	// other machines can reach without TLS is refused unless the operator
	// writes AllowPlaintext down.
	TLSCert        string          `json:"tls_cert,omitempty"`
	TLSKey         string          `json:"tls_key,omitempty"`
	AllowPlaintext bool            `json:"allow_plaintext,omitempty"`
	Anthropic      []AnthropicSpec `json:"anthropic,omitempty"`
	Google         []GoogleSpec    `json:"google,omitempty"`
	OpenAI         []OpenAISpec    `json:"openai,omitempty"`

	// aliasOf is every alias in the file pointing at the model id it resolves
	// to, built by Normalize. A model's own id is not in it: an id already
	// names what it resolves to.
	aliasOf map[string]string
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

// OpenAISpec is a server that speaks the OpenAI API and is already running:
// vLLM, SGLang, Magnitude, LM Studio, or an OpenAI-compatible cloud endpoint. The hub
// never starts or unloads it, and reads its models from GET {base_url}/models.
// BaseURL is the API root including the version, such as
// "http://127.0.0.1:10100/inference/v1".
type OpenAISpec struct {
	Name    string   `json:"name"`
	BaseURL string   `json:"base_url"`
	KeyEnv  string   `json:"key_env"`
	Prefix  string   `json:"prefix"`
	Remote  bool     `json:"remote"`
	Models  []string `json:"models,omitempty"`
	// Capabilities is what this server's models do; empty means chat. The
	// server's model list does not say, so an embedding or rerank server is
	// declared here.
	Capabilities []string `json:"capabilities,omitempty"`
}

// KeySpec is one credential a client may present. A key either reads its token
// from an environment variable (TokenEnv) or stores a SHA-256 digest of a
// generated key (TokenHash + KeyPrefix), so hub.json never holds a plaintext
// secret. Scope names what it may reach — "local" (anything not marked remote),
// "remote", "admin", or a backend name — and an empty Scope is local only.
type KeySpec struct {
	Name      string   `json:"name"`
	TokenEnv  string   `json:"token_env,omitempty"`
	TokenHash string   `json:"token_hash,omitempty"`
	KeyPrefix string   `json:"key_prefix,omitempty"`
	CreatedAt string   `json:"created_at,omitempty"`
	Revoked   bool     `json:"revoked,omitempty"`
	Scope     []string `json:"scope"`
	// models holds the compiled model: entries of Scope, filled by Normalize:
	// compiling on every request would put a regexp parse in the path of every
	// model a client asks for.
	models []ModelGlob
	// RPM caps this key at that many chat requests a minute; zero is no
	// cap.
	RPM int `json:"rpm"`
	// DailyRequests caps what this key may send to backends off this
	// machine in one day; zero is no cap.
	DailyRequests int `json:"daily_requests"`
	// TPM caps this key at that many tokens a minute; zero is no cap.
	TPM int `json:"tpm,omitempty"`
	// DailyTokens caps this key at that many tokens per local calendar day;
	// zero is no cap.
	DailyTokens int `json:"daily_tokens,omitempty"`
	// MonthlyUSD caps this key at that much spend per calendar month; zero is
	// no cap.
	MonthlyUSD float64 `json:"monthly_usd,omitempty"`
}

// Models is this key's compiled model: grants. It is what the server holds
// beside the scope, so a request path never compiles a pattern itself.
func (k *KeySpec) Models() []ModelGlob { return k.models }

// Selector is one virtual model id: a name a client may ask for and the
// configured models that can answer it, in the order the operator wrote.
type Selector struct {
	// Strategy is how a target is chosen: "pin" always targets[0], "warm"
	// picks the first target already loaded.
	Strategy string `json:"strategy"`
	// Targets are model ids or aliases of models this file configures, in
	// preference order.
	Targets []string `json:"targets"`
}

// ModelGlob is one compiled "model:<glob>" entry of a key's scope.
type ModelGlob struct {
	src string
	re  *regexp.Regexp
}

// Match reports whether the fully-qualified model id is this grant's.
func (g ModelGlob) Match(id string) bool { return g.re != nil && g.re.MatchString(id) }

// String is the entry as hub.json wrote it, "model:qwen*".
func (g ModelGlob) String() string { return modelScopePrefix + g.src }

// ModelGlobs compiles the model: entries of a scope and ignores the rest, so a
// caller that holds a scope and nothing else can ask what models it grants.
func ModelGlobs(scope []string) ([]ModelGlob, error) {
	var out []ModelGlob
	for _, s := range scope {
		pattern, ok := strings.CutPrefix(s, modelScopePrefix)
		if !ok {
			continue
		}
		re, err := compileModelGlob(pattern)
		if err != nil {
			return nil, fmt.Errorf("scope %q: %w", s, err)
		}
		out = append(out, ModelGlob{src: pattern, re: re})
	}
	return out, nil
}

// compileModelGlob turns a pattern into an expression anchored at both ends:
// "*" is every character but "/", "**" is every character, and everything
// else stands for itself. Anything that is neither a model-id character nor
// "*" is refused rather than matched literally, because a pattern that can
// never match an id is a grant the operator believes they wrote and did not.
func compileModelGlob(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, fmt.Errorf("the pattern is empty")
	}
	if len(pattern) > 128 {
		return nil, fmt.Errorf("the pattern is %d characters; the most is 128", len(pattern))
	}
	if strings.Contains(pattern, "..") {
		return nil, fmt.Errorf("the pattern must not hold ..")
	}
	var re strings.Builder
	re.WriteString("^")
	for i := 0; i < len(pattern); {
		if pattern[i] == '*' {
			n := 0
			for i < len(pattern) && pattern[i] == '*' {
				n++
				i++
			}
			if n == 1 {
				re.WriteString(`[^/]*`)
			} else {
				re.WriteString(`.*`)
			}
			continue
		}
		j := i
		for j < len(pattern) && pattern[j] != '*' {
			j++
		}
		literal := pattern[i:j]
		for _, r := range literal {
			if !modelGlobChar(r) {
				return nil, fmt.Errorf("the pattern holds %q, which is neither a model-id character nor *", r)
			}
		}
		re.WriteString(regexp.QuoteMeta(literal))
		i = j
	}
	re.WriteString("$")
	compiled, err := regexp.Compile(re.String())
	if err != nil {
		return nil, err
	}
	return compiled, nil
}

// modelGlobChar is what may stand for itself in a pattern: the characters a
// model id may hold.
func modelGlobChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("._:@/-", r)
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
	// ConcurrencyLimit caps requests in flight for this server's models.
	// Zero is unlimited, which is what the hub did before the field existed.
	ConcurrencyLimit int `json:"concurrency_limit,omitempty"`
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
	BudgetMB int `json:"budget_mb"`
	// ConcurrencyLimit caps requests in flight for this backend's models; a
	// model's own concurrency_limit overrides it. Zero is unlimited.
	ConcurrencyLimit int          `json:"concurrency_limit,omitempty"`
	Prefix           string       `json:"prefix"`
	Models           []LlamaModel `json:"models"`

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
	// Kind is what the model serves: chat (the default), embedding, or
	// rerank. It decides the llama-server flags and what /hub/v1/state
	// reports, so a client can pick a model that answers its request.
	Kind string `json:"kind,omitempty"`
	// Env is this model's own environment, added after the hub's: the
	// settings llama-server reads from the environment (a GPU, a cache
	// directory) are per model, and the hub's own environment is shared.
	Env map[string]string `json:"env,omitempty"`
	// CheckPath is the path the start-up wait polls instead of /health, for a
	// server that reports ready on a route of its own.
	CheckPath string `json:"check_path,omitempty"`
	// ConcurrencyLimit overrides the backend's cap for this model. Nil keeps
	// the backend's value, which may itself be 0 (unlimited), so the pointer
	// is what tells an explicit "no cap here" from an unset field.
	ConcurrencyLimit *int `json:"concurrency_limit,omitempty"`
	// Aliases are further ids that resolve to this model: a request for one is
	// served here, and a route or a key's scope may name one.
	Aliases []string `json:"aliases,omitempty"`
	// Hidden keeps the model out of /v1/models, its aliases included. It stays
	// callable by the ids it has.
	Hidden bool `json:"hidden,omitempty"`
	// UseModelName is written into the body's "model" before the call goes
	// upstream, for a server that knows the model by another name. Routing,
	// logs and metrics keep the id the client asked for.
	UseModelName string `json:"use_model_name,omitempty"`
	// Filters rewrites the request body on its way to the server.
	Filters *Filters `json:"filters,omitempty"`
	// Capabilities is what this model can do, overriding what kind says: a
	// GGUF with a projector serves vision, which kind alone cannot express.
	Capabilities []string `json:"capabilities,omitempty"`
	// IdleTimeout and StartTimeout override the backend's values for this
	// model: a 30B model loads far slower than a 3B one, and one small model
	// may be worth keeping resident where the rest are not.
	IdleTimeout  string `json:"idle_timeout,omitempty"`
	StartTimeout string `json:"start_timeout,omitempty"`
	// Protect keeps this model from being the one an over-budget start
	// evicts. Its own idle timeout still unloads it.
	Protect bool `json:"protect,omitempty"`
	// Metadata is the operator's own labels for this model — a quantisation, a
	// task, a note — shown as "meta" in /v1/models and in the state route.
	// It is deliberately never written to the log: a log line is copied into
	// tickets and into other people's terminals, and this is the one free-text
	// field in the file.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Filters is a rewrite of the request body before it reaches llama-server.
// Both lists use dotted paths: "temperature" is a top-level key, "stop.0" the
// first element of the stop array.
type Filters struct {
	// StripParams are paths removed from the body.
	StripParams []string `json:"strip_params,omitempty"`
	// SetParams are paths written into the body. A key ending in "?" is set
	// only when its path is absent, so a client that chose a value keeps it.
	SetParams map[string]json.RawMessage `json:"set_params,omitempty"`
}

// IdleFor is how long this model may sit with no request before its process
// is stopped: its own idle_timeout when it declares one, the backend's
// otherwise. 0 means it is never unloaded for being idle.
func (m *LlamaModel) IdleFor(backendDefault time.Duration) time.Duration {
	if m.IdleTimeout == "" {
		return backendDefault
	}
	d, err := parseDuration(m.IdleTimeout, 0)
	if err != nil {
		// Normalize refuses a duration it cannot parse; a spec built in code
		// that never passed it keeps the backend's value rather than none.
		return backendDefault
	}
	return d
}

// StartFor is how long this model may take to answer its check path before
// the process is killed: its own start_timeout when set, the backend's
// otherwise.
func (m *LlamaModel) StartFor(backendDefault time.Duration) time.Duration {
	if m.StartTimeout == "" {
		return backendDefault
	}
	d, err := parseDuration(m.StartTimeout, 0)
	if err != nil || d <= 0 {
		return backendDefault
	}
	return d
}

// FilterSpec is the body rewrite this model declares, copied so a caller
// applying it cannot change the configuration under the next request. Both
// are nil when the model declares none.
func (m *LlamaModel) FilterSpec() (strip []string, set map[string]json.RawMessage) {
	if m.Filters == nil {
		return nil, nil
	}
	if len(m.Filters.StripParams) > 0 {
		strip = append([]string(nil), m.Filters.StripParams...)
	}
	if len(m.Filters.SetParams) > 0 {
		set = make(map[string]json.RawMessage, len(m.Filters.SetParams))
		for k, v := range m.Filters.SetParams {
			set[k] = v
		}
	}
	return strip, set
}

// AliasOf resolves an alias to the model id it names. A model's own id
// answers false: it already is the id a lookup hands on, so there is nothing
// to redirect.
func (c *Config) AliasOf(id string) (string, bool) {
	target, ok := c.aliasOf[id]
	return target, ok
}

// SelectorNames is every selector's name, sorted, so two listings of an
// unchanged hub read the same and a test does not depend on map order.
func (c *Config) SelectorNames() []string {
	if len(c.Selectors) == 0 {
		return nil
	}
	out := make([]string, 0, len(c.Selectors))
	for name := range c.Selectors {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Idle is the parsed idle_timeout: how long a loaded model may sit with no
// request before its process is stopped.
func (s *LlamaCPPSpec) Idle() time.Duration { return s.idle }

// Start is the parsed start_timeout: how long a model may take to answer
// /health before the process is killed and the request fails.
func (s *LlamaCPPSpec) Start() time.Duration { return s.start }

// LimitFor is how many requests may be in flight for one model on one
// backend: an explicit ModelLimits concurrency cap wins first, then the model's
// own llama.cpp concurrency_limit, then its backend's, and 0 means unlimited.
func (c *Config) LimitFor(backend, model string) int {
	if lim, ok := c.ModelLimits[model]; ok && lim.Concurrency > 0 {
		return lim.Concurrency
	}
	for i := range c.LlamaCPP {
		l := &c.LlamaCPP[i]
		if l.Name != backend {
			continue
		}
		for j := range l.Models {
			if l.Models[j].ID == model && l.Models[j].ConcurrencyLimit != nil {
				return *l.Models[j].ConcurrencyLimit
			}
		}
		return l.ConcurrencyLimit
	}
	for i := range c.Ollama {
		if c.Ollama[i].Name == backend {
			return c.Ollama[i].ConcurrencyLimit
		}
	}
	return 0
}

// ModelLimitFor returns the live per-model cap for model, or a zero ModelLimit
// when none is declared.
func (c *Config) ModelLimitFor(model string) ModelLimit {
	if c == nil || len(c.ModelLimits) == 0 {
		return ModelLimit{}
	}
	return c.ModelLimits[model]
}

// ModelSettingFor returns the live per-model gateway overrides for model.
func (c *Config) ModelSettingFor(model string) ModelSetting {
	if c == nil || len(c.ModelSettings) == 0 {
		return ModelSetting{}
	}
	return c.ModelSettings[model]
}

// IsModelDisabled reports whether model has been explicitly disabled on the gateway.
func (c *Config) IsModelDisabled(model string) bool {
	if c == nil || len(c.ModelSettings) == 0 {
		return false
	}
	ms, ok := c.ModelSettings[model]
	return ok && !ms.IsEnabled()
}

// OpenAIEnabled reports whether the OpenAI-compatible endpoints are enabled.
func (c *Config) OpenAIEnabled() bool {
	if c == nil {
		return true
	}
	if c.EnableOpenAI != nil {
		return *c.EnableOpenAI
	}
	return true
}

// AnthropicEnabled reports whether the Anthropic Messages API endpoint is enabled.
func (c *Config) AnthropicEnabled() bool {
	if c == nil {
		return true
	}
	if c.EnableAnthropic != nil {
		return *c.EnableAnthropic
	}
	return true
}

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
	switch c.APIFormat {
	case "", APIFormatDual, APIFormatOpenAI, APIFormatAnthropic:
	default:
		return fmt.Errorf("api_format %q must be dual, openai, or anthropic", c.APIFormat)
	}
	switch c.AuthMode {
	case "", AuthModeNone, AuthModeAPIKey:
	default:
		return fmt.Errorf("auth_mode %q must be none or api_key", c.AuthMode)
	}
	if c.AuthMode == AuthModeNone && !IsLoopback(c.Bind) {
		return fmt.Errorf("auth_mode \"none\" is only allowed on a loopback bind, not %q", c.Bind)
	}
	for _, origin := range c.CORSOrigins {
		o := strings.TrimSpace(origin)
		if o == "" {
			return fmt.Errorf("cors_origins contains an empty entry")
		}
		if o != "*" {
			u, err := url.Parse(o)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("cors_origins %q must be * or an http(s) origin", origin)
			}
		}
	}
	if c.Gateway != nil {
		if c.Gateway.RequestTimeout != "" {
			d, err := parseDuration(c.Gateway.RequestTimeout, 0)
			if err != nil {
				return fmt.Errorf("gateway.request_timeout: %w", err)
			}
			if d < 0 {
				return fmt.Errorf("gateway.request_timeout must not be negative")
			}
		}
		if c.Gateway.MaxRetries < 0 || c.Gateway.MaxRetries > 10 {
			return fmt.Errorf("gateway.max_retries must be between 0 and 10")
		}
		switch c.Gateway.FallbackPolicy {
		case "", FallbackExplicit, FallbackLocalOnly, FallbackFailFast:
		default:
			return fmt.Errorf("gateway.fallback_policy %q must be explicit, local_only, or fail_fast", c.Gateway.FallbackPolicy)
		}
		switch c.Gateway.TokenSaver {
		case "", TokenSaverOff, TokenSaverLossless, TokenSaverSafe:
		default:
			return fmt.Errorf("gateway.token_saver %q must be off, lossless, or safe", c.Gateway.TokenSaver)
		}
		if c.Gateway.MaxConcurrent < 0 {
			return fmt.Errorf("gateway.max_concurrent must not be negative")
		}
	}
	if c.Logging != nil {
		switch c.Logging.Level {
		case "", LogLevelError, LogLevelWarn, LogLevelInfo, LogLevelDebug:
		default:
			return fmt.Errorf("logging.level %q must be error, warn, info, or debug", c.Logging.Level)
		}
		if c.Logging.RetentionDays < 0 {
			return fmt.Errorf("logging.retention_days must not be negative")
		}
	}
	if c.Rag != nil {
		*c.Rag = c.Rag.withDefaults()
		if c.Rag.ChunkChars < 128 || c.Rag.ChunkChars > 32000 {
			return fmt.Errorf("rag.chunk_chars must be between 128 and 32000")
		}
		if c.Rag.ChunkOverlapChars < 0 {
			return fmt.Errorf("rag.chunk_overlap_chars must not be negative")
		}
		if c.Rag.ChunkOverlapChars >= c.Rag.ChunkChars {
			return fmt.Errorf("rag.chunk_overlap_chars must be less than chunk_chars")
		}
		if c.Rag.MaxFileBytes < 1024 || c.Rag.MaxFileBytes > 64*1024*1024 {
			return fmt.Errorf("rag.max_file_bytes must be between 1024 and 67108864")
		}
		if c.Rag.DefaultEmbeddingModel != "" && !ValidModelID(c.Rag.DefaultEmbeddingModel) {
			return fmt.Errorf("rag.default_embedding_model %q is not a model id", c.Rag.DefaultEmbeddingModel)
		}
	}
	for model, lim := range c.ModelLimits {
		if !ValidModelID(model) {
			return fmt.Errorf("model_limits %q: not a model id", model)
		}
		if lim.Concurrency < 0 {
			return fmt.Errorf("model_limits %q: concurrency must not be negative", model)
		}
		if lim.RPM < 0 {
			return fmt.Errorf("model_limits %q: rpm must not be negative", model)
		}
		if lim.TPM < 0 {
			return fmt.Errorf("model_limits %q: tpm must not be negative", model)
		}
		if lim.DailyTokens < 0 {
			return fmt.Errorf("model_limits %q: daily_tokens must not be negative", model)
		}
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
		if o.ConcurrencyLimit < 0 {
			return fmt.Errorf("ollama %q: concurrency_limit must not be negative", o.Name)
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
	// An alias may not be any model id in the file, and a model id in a later
	// entry is not known yet while this one is read, so the two are checked
	// against each other after every id has been collected.
	aliasOf := map[string]string{}
	aliasOwner := map[string]string{}
	type aliasRef struct{ model, alias string }
	var aliases []aliasRef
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
		if l.ConcurrencyLimit < 0 {
			return fmt.Errorf("llamacpp %q: concurrency_limit must not be negative", l.Name)
		}
		if len(l.Models) == 0 {
			return fmt.Errorf("llamacpp %q has no models", l.Name)
		}
		for j := range l.Models {
			m := &l.Models[j]
			if !ValidModelID(m.ID) {
				return fmt.Errorf("llamacpp %q: model id %q is not a model id", l.Name, m.ID)
			}
			switch m.Kind {
			case "":
				m.Kind = KindChat
			case KindChat, KindEmbedding, KindRerank:
			default:
				return fmt.Errorf("model %q: kind %q must be chat, embedding or rerank", m.ID, m.Kind)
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
			if m.ConcurrencyLimit != nil && *m.ConcurrencyLimit < 0 {
				return fmt.Errorf("model %q in llamacpp %q: concurrency_limit must not be negative", m.ID, l.Name)
			}
			if l.BudgetMB > 0 && m.RAMMB > l.BudgetMB {
				return fmt.Errorf("llamacpp %q: model %q declares ram_mb %d, more than budget_mb %d", l.Name, m.ID, m.RAMMB, l.BudgetMB)
			}
			// Sorted, so the same file reports the same first bad key.
			keys := make([]string, 0, len(m.Env))
			for k := range m.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if !envKeyRe.MatchString(k) {
					return fmt.Errorf("model %q: env key %q must match %s", m.ID, k, envKeyRe)
				}
				if v := m.Env[k]; strings.ContainsRune(v, 0) || strings.ContainsAny(v, "\r\n") {
					return fmt.Errorf("model %q: env value for %q must not hold a NUL or a newline", m.ID, k)
				}
			}
			if m.CheckPath != "" {
				if !strings.HasPrefix(m.CheckPath, "/") {
					return fmt.Errorf("model %q: check_path %q must start with /", m.ID, m.CheckPath)
				}
				if strings.ContainsAny(m.CheckPath, " \t\r\n") {
					return fmt.Errorf("model %q: check_path %q must not hold whitespace", m.ID, m.CheckPath)
				}
				if strings.Contains(m.CheckPath, "..") {
					return fmt.Errorf("model %q: check_path %q must not hold ..", m.ID, m.CheckPath)
				}
			}
			for _, a := range m.Aliases {
				if !ValidModelID(a) {
					return fmt.Errorf("model %q: alias %q is not a model id", m.ID, a)
				}
				if a == m.ID {
					return fmt.Errorf("model %q: alias %q is the model's own id", m.ID, a)
				}
				if prev, ok := aliasOwner[a]; ok {
					return fmt.Errorf("model %q: alias %q is already an alias of %q", m.ID, a, prev)
				}
				aliasOwner[a] = m.ID
				aliasOf[a] = m.ID
				aliases = append(aliases, aliasRef{model: m.ID, alias: a})
			}
			if m.UseModelName != "" && !ValidModelID(m.UseModelName) {
				return fmt.Errorf("model %q: use_model_name %q is not a model id", m.ID, m.UseModelName)
			}
			if m.Filters != nil {
				for _, path := range m.Filters.StripParams {
					if path == "" {
						return fmt.Errorf("model %q: strip_params holds an empty path", m.ID)
					}
					if strings.EqualFold(path, "model") {
						return fmt.Errorf("model %q: strip_params %q must not be model: use_model_name changes the body's model", m.ID, path)
					}
					if !paramPathRe.MatchString(path) {
						return fmt.Errorf("model %q: strip_params path %q must match %s", m.ID, path, paramPathRe)
					}
				}
				// Sorted, so the same file reports the same first bad key.
				setKeys := make([]string, 0, len(m.Filters.SetParams))
				for k := range m.Filters.SetParams {
					setKeys = append(setKeys, k)
				}
				sort.Strings(setKeys)
				for _, k := range setKeys {
					// A trailing "?" means "set only when absent". It is a marker
					// on the key, not part of the path the rewrite walks.
					path := strings.TrimSuffix(k, "?")
					if path == "" {
						return fmt.Errorf("model %q: set_params key %q is empty", m.ID, k)
					}
					if strings.EqualFold(path, "model") {
						return fmt.Errorf("model %q: set_params key %q must not be model: use_model_name changes the body's model", m.ID, k)
					}
					if !paramPathRe.MatchString(path) {
						return fmt.Errorf("model %q: set_params key %q must match %s", m.ID, k, paramPathRe)
					}
				}
			}
			if err := checkCapabilities("model", m.ID, m.Capabilities); err != nil {
				return err
			}
			if m.IdleTimeout != "" {
				if _, err := parseDuration(m.IdleTimeout, 0); err != nil {
					return fmt.Errorf("model %q: idle_timeout: %w", m.ID, err)
				}
			}
			if m.StartTimeout != "" {
				d, err := parseDuration(m.StartTimeout, 0)
				if err != nil {
					return fmt.Errorf("model %q: start_timeout: %w", m.ID, err)
				}
				if d <= 0 {
					return fmt.Errorf("model %q: start_timeout must be greater than zero", m.ID)
				}
			}
			if m.Protect && m.RAMMB <= 0 {
				return fmt.Errorf("model %q: protect is set but ram_mb is 0: a model with no declared size is never counted against the budget or evicted, so protect would do nothing", m.ID)
			}
			if len(m.Metadata) > maxMetadataKeys {
				return fmt.Errorf("model %q: metadata holds %d keys; the most is %d", m.ID, len(m.Metadata), maxMetadataKeys)
			}
			// Sorted, so the same file reports the same first bad key.
			metaKeys := make([]string, 0, len(m.Metadata))
			for k := range m.Metadata {
				metaKeys = append(metaKeys, k)
			}
			sort.Strings(metaKeys)
			for _, k := range metaKeys {
				if !metadataKeyRe.MatchString(k) {
					return fmt.Errorf("model %q: metadata key %q must match %s", m.ID, k, metadataKeyRe)
				}
				v := m.Metadata[k]
				if n := utf8.RuneCountInString(v); n > maxMetadataLen {
					return fmt.Errorf("model %q: metadata value for %q is %d characters; the most is %d", m.ID, k, n, maxMetadataLen)
				}
				if strings.ContainsFunc(v, unicode.IsControl) {
					return fmt.Errorf("model %q: metadata value for %q must not hold a control character", m.ID, k)
				}
			}
		}
	}
	// Validate per-model gateway settings (aliases, context, default params, priority)
	// and merge their aliases into aliasOf so any backend's model can carry gateway aliases.
	settingModels := make([]string, 0, len(c.ModelSettings))
	for model := range c.ModelSettings {
		settingModels = append(settingModels, model)
	}
	sort.Strings(settingModels)
	for _, model := range settingModels {
		ms := c.ModelSettings[model]
		if !ValidModelID(model) {
			return fmt.Errorf("model_settings %q: not a model id", model)
		}
		if ms.MaxContext < 0 {
			return fmt.Errorf("model_settings %q: max_context must not be negative", model)
		}
		if ms.Temperature != nil && (*ms.Temperature < 0 || *ms.Temperature > 2) {
			return fmt.Errorf("model_settings %q: temperature must be between 0 and 2", model)
		}
		if ms.MaxTokens < 0 {
			return fmt.Errorf("model_settings %q: max_tokens must not be negative", model)
		}
		if ms.Pricing != nil {
			if ms.Pricing.InputPerMtok < 0 || ms.Pricing.InputPerMtok > 1_000_000 {
				return fmt.Errorf("model_settings %q: pricing.input_per_mtok must be between 0 and 1000000", model)
			}
			if ms.Pricing.OutputPerMtok < 0 || ms.Pricing.OutputPerMtok > 1_000_000 {
				return fmt.Errorf("model_settings %q: pricing.output_per_mtok must be between 0 and 1000000", model)
			}
			// Both zero declares no price at all; drop the block so an empty
			// pricing section is not kept alive and mistaken for a real one.
			if ms.Pricing.InputPerMtok == 0 && ms.Pricing.OutputPerMtok == 0 {
				ms.Pricing = nil
			}
		}
		if ms.Cache != nil {
			// Copy before filling so a refused config keeps the pointer it came
			// with instead of half-defaulted values.
			cache := *ms.Cache
			if cache.TTL == "" {
				cache.TTL = "5m"
			}
			if cache.MaxEntries == 0 {
				cache.MaxEntries = 128
			}
			if cache.MaxBytes == 0 {
				cache.MaxBytes = 8388608
			}
			d, err := parseDuration(cache.TTL, 0)
			if err != nil {
				return fmt.Errorf("model_settings %q: cache.ttl: %w", model, err)
			}
			if d < time.Second || d > 24*time.Hour {
				return fmt.Errorf("model_settings %q: cache.ttl must be between 1s and 24h", model)
			}
			if cache.MaxEntries < 1 || cache.MaxEntries > 10000 {
				return fmt.Errorf("model_settings %q: cache.max_entries must be between 1 and 10000", model)
			}
			if cache.MaxBytes < 1024 || cache.MaxBytes > 1<<30 {
				return fmt.Errorf("model_settings %q: cache.max_bytes must be between 1024 and 1073741824", model)
			}
			ms.Cache = &cache
		}
		c.ModelSettings[model] = ms
		for _, a := range ms.Aliases {
			if !ValidModelID(a) {
				return fmt.Errorf("model_settings %q: alias %q is not a model id", model, a)
			}
			if a == model {
				return fmt.Errorf("model_settings %q: alias %q is the model's own id", model, a)
			}
			if prev, ok := aliasOwner[a]; ok {
				return fmt.Errorf("model_settings %q: alias %q is already an alias of %q", model, a, prev)
			}
			aliasOwner[a] = model
			aliasOf[a] = model
			aliases = append(aliases, aliasRef{model: model, alias: a})
		}
	}
	for _, a := range aliases {
		if _, ok := ids[a.alias]; ok {
			return fmt.Errorf("model %q: alias %q is another model's id", a.model, a.alias)
		}
	}
	// Selectors wait until every id and alias is known: a target is checked
	// against the whole file, and a name is checked against both.
	selectorNames := make([]string, 0, len(c.Selectors))
	for name := range c.Selectors {
		selectorNames = append(selectorNames, name)
	}
	sort.Strings(selectorNames)
	for _, name := range selectorNames {
		sel := c.Selectors[name]
		if !ValidModelID(name) {
			return fmt.Errorf("selector %q is not a model id", name)
		}
		if owner, ok := ids[name]; ok {
			return fmt.Errorf("selector %q is also a model id (llamacpp %q), so asking for it would be ambiguous", name, owner)
		}
		if model, ok := aliasOf[name]; ok {
			return fmt.Errorf("selector %q is also an alias of model %q, so asking for it would be ambiguous", name, model)
		}
		switch sel.Strategy {
		case SelectorPin, SelectorWarm, SelectorLeastBusy, SelectorLatency, SelectorRoundRobin:
		case "":
			return fmt.Errorf("selector %q: strategy is empty; it must be %s, %s, %s, %s, or %s", name, SelectorPin, SelectorWarm, SelectorLeastBusy, SelectorLatency, SelectorRoundRobin)
		default:
			return fmt.Errorf("selector %q: strategy %q must be %s, %s, %s, %s, or %s", name, sel.Strategy, SelectorPin, SelectorWarm, SelectorLeastBusy, SelectorLatency, SelectorRoundRobin)
		}
		if len(sel.Targets) == 0 {
			return fmt.Errorf("selector %q: targets is empty", name)
		}
		var local, remote string
		for _, target := range sel.Targets {
			if !ValidModelID(target) {
				return fmt.Errorf("selector %q: target %q is not a model id", name, target)
			}
			if _, ok := ids[target]; ok {
				local = target
				continue
			}
			if model, ok := aliasOf[target]; ok {
				if _, ok := ids[model]; ok {
					local = target
				}
				continue
			}
			isRemote, ok := c.openAITarget(target)
			if !ok {
				return fmt.Errorf("selector %q: target %q is not a model id or alias this file configures; an openai entry's model needs that entry's prefix or a place in its models list", name, target)
			}
			if isRemote {
				remote = target
			} else {
				local = target
			}
		}
		// A strategy choosing between the two would send a prompt off this
		// machine because of load, which only a route's on list may allow.
		if local != "" && remote != "" {
			return fmt.Errorf("selector %q: target %q is on this machine and %q is remote; use a route with an on list to leave this machine", name, local, remote)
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
			if on != "start_failed" && on != "http_error" && on != "empty_response" {
				return fmt.Errorf("route %q: %q is not a trigger (start_failed, http_error, empty_response)", r.Model, on)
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
	for i := range c.OpenAI {
		o := &c.OpenAI[i]
		if err := takeName(o.Name, "openai"); err != nil {
			return err
		}
		if err := takePrefix("openai", o.Name, o.Prefix); err != nil {
			return err
		}
		if o.BaseURL == "" {
			return fmt.Errorf("openai %q: base_url is empty", o.Name)
		}
		o.BaseURL = strings.TrimRight(o.BaseURL, "/")
		u, err := url.Parse(o.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("openai %q: base_url %q is not an http(s) URL", o.Name, o.BaseURL)
		}
		if o.KeyEnv != "" && !envKeyRe.MatchString(o.KeyEnv) {
			return fmt.Errorf("openai %q: key_env %q must match %s", o.Name, o.KeyEnv, envKeyRe)
		}
		seenOpenAIModel := map[string]bool{}
		for _, m := range o.Models {
			if !ValidModelID(m) {
				return fmt.Errorf("openai %q: model %q is not a model id", o.Name, m)
			}
			if seenOpenAIModel[m] {
				return fmt.Errorf("openai %q: model %q is listed twice", o.Name, m)
			}
			seenOpenAIModel[m] = true
		}
		if err := checkCapabilities("openai", o.Name, o.Capabilities); err != nil {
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
		if k.TokenEnv == "" && k.TokenHash == "" {
			return fmt.Errorf("key %q: token_env is empty", k.Name)
		}
		if k.TokenHash != "" && !sha256HexRe.MatchString(k.TokenHash) {
			return fmt.Errorf("key %q: token_hash must be a 64-character lowercase hex SHA-256 digest", k.Name)
		}
		for _, s := range k.Scope {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("key %q: scope has an empty entry", k.Name)
			}
			if strings.HasPrefix(s, modelScopePrefix) {
				continue
			}
			switch s {
			case "local", "remote", "admin":
				continue
			}
			// A word that names no backend grants nothing, and a key that
			// silently reaches less than its file says is the kind of quiet
			// mistake this file refuses everywhere else.
			if _, ok := kinds[s]; !ok {
				return fmt.Errorf("key %q: scope %q is not local, remote, admin, a backend name, or a %s<glob> pattern", k.Name, s, modelScopePrefix)
			}
		}
		globs, err := ModelGlobs(k.Scope)
		if err != nil {
			// Reset first: Normalize runs again on every config write, and a
			// second pass must not append a second copy of every grant.
			k.models = nil
			return fmt.Errorf("key %q: %w", k.Name, err)
		}
		k.models = globs
		if k.RPM < 0 {
			return fmt.Errorf("key %q: rpm must not be negative", k.Name)
		}
		if k.DailyRequests < 0 {
			return fmt.Errorf("key %q: daily_requests must not be negative", k.Name)
		}
		if k.TPM < 0 {
			return fmt.Errorf("key %q: tpm must not be negative", k.Name)
		}
		if k.DailyTokens < 0 {
			return fmt.Errorf("key %q: daily_tokens must not be negative", k.Name)
		}
		if math.IsNaN(k.MonthlyUSD) || math.IsInf(k.MonthlyUSD, 0) {
			return fmt.Errorf("key %q: monthly_usd must be finite", k.Name)
		}
		if k.MonthlyUSD < 0 {
			return fmt.Errorf("key %q: monthly_usd must not be negative", k.Name)
		}
	}

	if c.BackendCount() == 0 {
		return fmt.Errorf("no backends configured")
	}
	// Assigned only once the whole file passed, so a refused config cannot be
	// left holding half a resolution map.
	c.aliasOf = aliasOf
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

// checkCapabilities refuses a capability the hub does not know or one listed
// twice, naming the entry that carries it.
func checkCapabilities(kind, name string, caps []string) error {
	seen := map[string]bool{}
	for _, capability := range caps {
		if !ValidCapability(capability) {
			return fmt.Errorf("%s %q: capability %q must be chat, embedding, rerank or vision", kind, name, capability)
		}
		if seen[capability] {
			return fmt.Errorf("%s %q: capability %q is listed twice", kind, name, capability)
		}
		seen[capability] = true
	}
	return nil
}

// openAITarget reports whether id can belong to an openai entry, and whether
// that entry is another machine. An entry that lists its models answers for
// exactly those. One that discovers them is known by its prefix alone, because
// the file cannot say what the server will list; without a prefix nothing tells
// its ids from a typo, so it matches none.
func (c *Config) openAITarget(id string) (remote, ok bool) {
	for _, o := range c.OpenAI {
		if len(o.Models) == 0 {
			if o.Prefix != "" && len(id) > len(o.Prefix) && strings.HasPrefix(id, o.Prefix) {
				return o.Remote, true
			}
			continue
		}
		for _, m := range o.Models {
			if o.Prefix+m == id {
				return o.Remote, true
			}
		}
	}
	return false, false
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
	for _, o := range c.OpenAI {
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
