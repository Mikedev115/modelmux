package config

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Bind != DefaultBind {
		t.Errorf("bind = %q, want %q", c.Bind, DefaultBind)
	}
	if c.Ollama[0].BaseURL != "http://127.0.0.1:11434" {
		t.Errorf("base url = %q", c.Ollama[0].BaseURL)
	}
	if c.TokenEnv != DefaultTokenEnv {
		t.Errorf("token env = %q, want %q", c.TokenEnv, DefaultTokenEnv)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	if _, err := Load(write(t, `{"ollama":[{"name":"a"}],"nope":1}`)); err == nil {
		t.Fatal("want an error for an unknown field")
	}
}

func TestLoadRejectsDuplicateModelIDs(t *testing.T) {
	body := `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[` +
		`{"id":"m1","path":"a.gguf","port":18080},{"id":"m1","path":"b.gguf","port":18081}]}]}`
	_, err := Load(write(t, body))
	if err == nil || !strings.Contains(err.Error(), "configured twice") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRejectsDuplicatePorts(t *testing.T) {
	body := `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[` +
		`{"id":"m1","path":"a.gguf","port":18080},{"id":"m2","path":"b.gguf","port":18080}]}]}`
	_, err := Load(write(t, body))
	if err == nil || !strings.Contains(err.Error(), "port 18080") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRejectsBackendNameTwice(t *testing.T) {
	body := `{"ollama":[{"name":"x"}],"llamacpp":[{"name":"x","binary":"b","models":[` +
		`{"id":"m1","path":"a.gguf","port":18080}]}]}`
	if _, err := Load(write(t, body)); err == nil {
		t.Fatal("want an error for a backend name used twice")
	}
}

func TestTokenRefusesOpenBindWithoutToken(t *testing.T) {
	// allow_plaintext is set so this test reaches the token rule: without TLS
	// the loader refuses the bind before Token is ever asked.
	c, err := Load(write(t, `{"bind":"0.0.0.0:11435","allow_plaintext":true,"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Token(func(string) string { return "" }); err == nil {
		t.Fatal("want a refusal for a non-loopback bind with no token")
	}
	tok, err := c.Token(func(string) string { return "s3cret" })
	if err != nil || tok != "s3cret" {
		t.Fatalf("token = %q, err = %v", tok, err)
	}
}

func TestTokenAllowsLoopbackWithoutToken(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := c.Token(func(string) string { return "" })
	if err != nil || tok != "" {
		t.Fatalf("token = %q, err = %v", tok, err)
	}
}

func TestIsLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:11435", "localhost:11435", "[::1]:11435"} {
		if !IsLoopback(addr) {
			t.Errorf("%q should be loopback", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:11435", ":11435", "192.168.1.5:11435"} {
		if IsLoopback(addr) {
			t.Errorf("%q should not be loopback", addr)
		}
	}
}

func TestValidModelID(t *testing.T) {
	good := []string{"qwen3:4b", "org/model-1.2_x", "m1", "A.b:c/d@e", "Q4_K_M"}
	for _, s := range good {
		if !ValidModelID(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	bad := []string{"", " ", "a b", "a\r\nb", "../../etc/passwd", "x;id", "a/../../b", strings.Repeat("a", 129)}
	for _, s := range bad {
		if ValidModelID(s) {
			t.Errorf("%q should be refused", s)
		}
	}
}

func TestBudgetRejectsModelLargerThanBudget(t *testing.T) {
	_, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","budget_mb":8000,"models":[{"id":"big","path":"/m/big.gguf","port":18080,"ram_mb":12000}]}]}`))
	if err == nil || !strings.Contains(err.Error(), "budget_mb") {
		t.Fatalf("err = %v, want a budget_mb refusal", err)
	}
}

func TestBudgetRejectsNegativeValues(t *testing.T) {
	if _, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","budget_mb":-1,"models":[{"id":"m","path":"/m/a.gguf","port":18080}]}]}`)); err == nil || !strings.Contains(err.Error(), "budget_mb") {
		t.Fatalf("err = %v, want a budget_mb refusal", err)
	}
	if _, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[{"id":"m","path":"/m/a.gguf","port":18080,"ram_mb":-5}]}]}`)); err == nil || !strings.Contains(err.Error(), "ram_mb") {
		t.Fatalf("err = %v, want a ram_mb refusal", err)
	}
}

func TestConcurrencyLimitRejectsNegative(t *testing.T) {
	cases := []struct{ what, body string }{
		{"ollama backend", `{"ollama":[{"name":"local","concurrency_limit":-1}]}`},
		{"llamacpp backend", `{"llamacpp":[{"name":"gpu","binary":"llama-server","concurrency_limit":-1,"models":[{"id":"m","path":"/m/a.gguf","port":18080}]}]}`},
		{"llamacpp model", `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[{"id":"m","path":"/m/a.gguf","port":18080,"concurrency_limit":-2}]}]}`},
	}
	for _, tc := range cases {
		_, err := Load(write(t, tc.body))
		if err == nil || !strings.Contains(err.Error(), "concurrency_limit") {
			t.Errorf("%s: err = %v, want a concurrency_limit refusal", tc.what, err)
		}
	}
}

// TestLimitFor is the resolution the admission gate runs on: the model's own
// value, else its backend's, else 0, which the gate reads as unlimited.
func TestLimitFor(t *testing.T) {
	two := 2
	c := Config{
		LlamaCPP: []LlamaCPPSpec{{Name: "gpu", ConcurrencyLimit: 3, Models: []LlamaModel{
			{ID: "a"},
			{ID: "b", ConcurrencyLimit: &two},
			{ID: "c", ConcurrencyLimit: new(int)},
		}}},
		Ollama: []OllamaSpec{{Name: "local", ConcurrencyLimit: 4}},
	}
	cases := []struct {
		backend, model string
		want           int
	}{
		{"gpu", "a", 3},
		{"gpu", "b", 2},
		{"gpu", "c", 0},
		{"local", "anything", 4},
		{"nowhere", "a", 0},
	}
	for _, tc := range cases {
		if got := c.LimitFor(tc.backend, tc.model); got != tc.want {
			t.Errorf("LimitFor(%q, %q) = %d, want %d", tc.backend, tc.model, got, tc.want)
		}
	}
}

func TestBudgetWarningsNameModelsWithoutBudget(t *testing.T) {
	c, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[{"id":"a","path":"/m/a.gguf","port":18080},{"id":"b","path":"/m/b.gguf","port":18081}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	w := c.Warnings()
	if len(w) != 1 || !strings.Contains(w[0], "budget_mb") {
		t.Fatalf("warnings = %v, want one naming budget_mb", w)
	}
	c2, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","budget_mb":8000,"models":[{"id":"a","path":"/m/a.gguf","port":18080},{"id":"b","path":"/m/b.gguf","port":18081}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c2.Warnings(); len(got) != 0 {
		t.Fatalf("warnings with a budget = %v, want none", got)
	}
}

func TestPrefixMustLookLikeANamespace(t *testing.T) {
	if _, err := Load(write(t, `{"ollama":[{"name":"local","prefix":"desk"}]}`)); err == nil || !strings.Contains(err.Error(), "prefix") {
		t.Fatalf("err = %v, want a prefix refusal", err)
	}
	_, err := Load(write(t, `{"ollama":[{"name":"local","prefix":"a:"}],"nodes":[{"name":"desk","base_url":"http://127.0.0.1:11436","prefix":"a:"}]}`))
	if err == nil || !strings.Contains(err.Error(), "prefix") {
		t.Fatalf("err = %v, want a duplicate-prefix refusal", err)
	}
}

func TestNodeNormalize(t *testing.T) {
	c, err := Load(write(t, `{"nodes":[{"name":"desk","base_url":"http://127.0.0.1:11436/","prefix":"desk:","key_env":"DESK_TOKEN"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Nodes[0].BaseURL; got != "http://127.0.0.1:11436" {
		t.Fatalf("base_url = %q, want the trailing slash trimmed", got)
	}
	if _, err := Load(write(t, `{"nodes":[{"name":"desk","base_url":"127.0.0.1:11436"}]}`)); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("err = %v, want a base_url refusal", err)
	}
	if _, err := Load(write(t, `{"ollama":[{"name":"local"}],"nodes":[{"name":"local","base_url":"http://127.0.0.1:11436"}]}`)); err == nil || !strings.Contains(err.Error(), "is used by both") {
		t.Fatalf("err = %v, want a duplicate-name refusal", err)
	}
}

func TestTLSRefusesPlaintextBeyondLoopback(t *testing.T) {
	if _, err := Load(write(t, `{"bind":"0.0.0.0:11435","ollama":[{"name":"local"}]}`)); err == nil || !strings.Contains(err.Error(), "clear text") {
		t.Fatalf("err = %v, want a refusal naming clear text", err)
	}
	if _, err := Load(write(t, `{"bind":"0.0.0.0:11435","tls_cert":"c.pem","ollama":[{"name":"local"}]}`)); err == nil || !strings.Contains(err.Error(), "together") {
		t.Fatalf("err = %v, want cert and key refused as a pair", err)
	}
	c, err := Load(write(t, `{"bind":"0.0.0.0:11435","allow_plaintext":true,"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range c.Warnings() {
		if strings.Contains(w, "plain HTTP") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %v, want one about plain HTTP", c.Warnings())
	}
	if _, err := Load(write(t, `{"bind":"0.0.0.0:11435","tls_cert":"c.pem","tls_key":"k.pem","ollama":[{"name":"local"}]}`)); err != nil {
		t.Fatalf("cert and key together should load: %v", err)
	}
}

func TestLlamaModelKind(t *testing.T) {
	load := func(kind string) (*Config, error) {
		body := `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[` +
			`{"id":"m1","path":"a.gguf","port":18080` + kind + `}]}]}`
		return Load(write(t, body))
	}
	c, err := load("")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.LlamaCPP[0].Models[0].Kind; got != KindChat {
		t.Errorf("default kind = %q, want %q", got, KindChat)
	}
	c, err = load(`,"kind":"embedding"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.LlamaCPP[0].Models[0].Kind; got != KindEmbedding {
		t.Errorf("kind = %q, want %q", got, KindEmbedding)
	}
	if _, err := load(`,"kind":"vision"`); err == nil || !strings.Contains(err.Error(), "kind") {
		t.Fatalf("err = %v, want a refusal naming kind", err)
	}
}

// A per-model environment reaches llama-server, and a check_path is polled as
// a URL path: a name the child would silently ignore and a path that walks
// out of the server are refused where the model id can be named.
func TestLlamaModelEnvAndCheckPath(t *testing.T) {
	load := func(model string) (*Config, error) {
		body := `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[` + model + `}]}]}`
		return Load(write(t, body))
	}
	const base = `{"id":"m1","path":"a.gguf","port":18080`

	bad := []struct{ name, extra, want string }{
		{"env key", `,"env":{"BAD KEY":"x"}`, "env key"},
		{"env newline", `,"env":{"CUDA_VISIBLE_DEVICES":"0\n1"}`, "newline"},
		{"check_path no slash", `,"check_path":"ready"`, "start with /"},
		{"check_path dotdot", `,"check_path":"/../etc/passwd"`, "must not hold .."},
		{"check_path space", `,"check_path":"/re ady"`, "whitespace"},
	}
	for _, tc := range bad {
		_, err := load(base + tc.extra)
		if err == nil {
			t.Fatalf("%s: want a refusal", tc.name)
		}
		if !strings.Contains(err.Error(), `"m1"`) || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want the model id and %q", tc.name, err, tc.want)
		}
	}

	c, err := load(base + `,"env":{"CUDA_VISIBLE_DEVICES":"0","LLAMA_CACHE":"D:\\cache"},"check_path":"/ready"`)
	if err != nil {
		t.Fatal(err)
	}
	m := c.LlamaCPP[0].Models[0]
	if m.Env["CUDA_VISIBLE_DEVICES"] != "0" || m.Env["LLAMA_CACHE"] != `D:\cache` || m.CheckPath != "/ready" {
		t.Fatalf("model = %+v", m)
	}
}

// A model may declare every per-model field at once, and a load keeps what it
// says: the parsed overrides, the filters, and the capabilities it replaced.
func TestLlamaModelRichFields(t *testing.T) {
	body := `{"llamacpp":[{"name":"gpu","binary":"llama-server","budget_mb":16000,"models":[` +
		`{"id":"qwen3-14b-q4","path":"a.gguf","port":18080,"ram_mb":12000,` +
		`"aliases":["qwen","fast"],"hidden":true,"use_model_name":"qwen3-14b",` +
		`"filters":{"strip_params":["temperature","stop.0"],"set_params":{"top_p":0.9,"seed?":7}},` +
		`"capabilities":["chat","vision"],"idle_timeout":"90s","start_timeout":"5m","protect":true},` +
		`{"id":"plain","path":"b.gguf","port":18081}]}]}`
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	m := c.LlamaCPP[0].Models[0]
	if len(m.Aliases) != 2 || m.Aliases[0] != "qwen" || m.Aliases[1] != "fast" {
		t.Errorf("aliases = %v", m.Aliases)
	}
	if !m.Hidden || m.UseModelName != "qwen3-14b" || !m.Protect {
		t.Errorf("hidden=%v use_model_name=%q protect=%v", m.Hidden, m.UseModelName, m.Protect)
	}
	if len(m.Capabilities) != 2 || m.Capabilities[1] != CapVision {
		t.Errorf("capabilities = %v", m.Capabilities)
	}
	if got := m.IdleFor(time.Hour); got != 90*time.Second {
		t.Errorf("idle = %s, want 90s", got)
	}
	if got := m.StartFor(time.Hour); got != 5*time.Minute {
		t.Errorf("start = %s, want 5m", got)
	}
	strip, set := m.FilterSpec()
	if len(strip) != 2 || strip[0] != "temperature" || strip[1] != "stop.0" {
		t.Errorf("strip = %v", strip)
	}
	if string(set["top_p"]) != "0.9" || string(set["seed?"]) != "7" || len(set) != 2 {
		t.Errorf("set = %v", set)
	}

	// A model that declares none of them keeps the backend's values and has
	// no body rewrite.
	p := c.LlamaCPP[0].Models[1]
	if got := p.IdleFor(time.Hour); got != time.Hour {
		t.Errorf("plain idle = %s, want the backend's hour", got)
	}
	if got := p.StartFor(time.Minute); got != time.Minute {
		t.Errorf("plain start = %s, want the backend's minute", got)
	}
	if s, v := p.FilterSpec(); s != nil || v != nil {
		t.Errorf("plain filters = %v %v, want none", s, v)
	}

	// What Save writes is what Load reads back: the page edits a model through
	// this path, so a field lost here is a field lost on the next save.
	back := filepath.Join(t.TempDir(), "saved.json")
	if err := Save(back, c); err != nil {
		t.Fatal(err)
	}
	again, err := Load(back)
	if err != nil {
		t.Fatalf("a saved config must load again: %v", err)
	}
	if _, ok := again.AliasOf("qwen"); !ok {
		t.Error("alias lost on save")
	}
	if strip, set := again.LlamaCPP[0].Models[0].FilterSpec(); len(strip) != 2 || string(set["seed?"]) != "7" {
		t.Errorf("filters lost on save: %v %v", strip, set)
	}
	if !again.LlamaCPP[0].Models[0].Protect {
		t.Error("protect lost on save")
	}
}

// AliasOf resolves an alias and nothing else: an id already names itself, so
// a lookup by id answers false and the caller keeps the id it was given.
func TestAliasOf(t *testing.T) {
	body := `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[` +
		`{"id":"qwen3-14b-q4","path":"a.gguf","port":18080,"aliases":["qwen","fast"]},` +
		`{"id":"bge","path":"b.gguf","port":18081}]}]}`
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"qwen", "fast"} {
		if got, ok := c.AliasOf(alias); !ok || got != "qwen3-14b-q4" {
			t.Errorf("AliasOf(%q) = %q, %v", alias, got, ok)
		}
	}
	if got, ok := c.AliasOf("bge"); ok {
		t.Errorf("AliasOf(%q) = %q, %v; a model id is not an alias", "bge", got, ok)
	}
	if got, ok := c.AliasOf("nope"); ok {
		t.Errorf("AliasOf(%q) = %q, %v", "nope", got, ok)
	}
}

// Every per-model field is checked where the model can be named, and the
// message says which model and which field.
func TestLlamaModelNewFieldsRefused(t *testing.T) {
	load := func(models string) (*Config, error) {
		return Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[`+models+`]}]}`))
	}
	const base = `{"id":"m1","path":"a.gguf","port":18080,"ram_mb":1000`
	bad := []struct{ name, models, want string }{
		{"alias shape", base + `,"aliases":["bad id"]}`, "alias \"bad id\" is not a model id"},
		{"alias is own id", base + `,"aliases":["m1"]}`, "alias \"m1\" is the model's own id"},
		{"alias listed twice", base + `,"aliases":["q","q"]}`, "already an alias"},
		{"alias is another id", base + `,"aliases":["m2"]},{"id":"m2","path":"b.gguf","port":18081}`, "alias \"m2\" is another model's id"},
		{"use_model_name shape", base + `,"use_model_name":"a b"}`, "use_model_name"},
		{"strip empty path", base + `,"filters":{"strip_params":[""]}}`, "empty path"},
		{"strip model", base + `,"filters":{"strip_params":["Model"]}}`, "must not be model"},
		{"strip path shape", base + `,"filters":{"strip_params":["a b"]}}`, "strip_params path"},
		{"set model", base + `,"filters":{"set_params":{"model":1}}}`, "must not be model"},
		{"set path shape", base + `,"filters":{"set_params":{"a b":1}}}`, "set_params key"},
		{"set empty key", base + `,"filters":{"set_params":{"?":1}}}`, "is empty"},
		{"capability name", base + `,"capabilities":["tools"]}`, "must be chat, embedding, rerank or vision"},
		{"capability twice", base + `,"capabilities":["chat","chat"]}`, "listed twice"},
		{"protect without ram_mb", `{"id":"m1","path":"a.gguf","port":18080,"protect":true}`, "ram_mb"},
		{"negative idle", base + `,"idle_timeout":"-1s"}`, "idle_timeout"},
		{"unparsable idle", base + `,"idle_timeout":"soon"}`, "idle_timeout"},
		{"zero start", base + `,"start_timeout":"0s"}`, "greater than zero"},
		{"metadata key shape", base + `,"metadata":{"Quant":"Q4"}}`, "metadata key"},
		{"metadata value long", base + `,"metadata":{"note":"` + strings.Repeat("x", maxMetadataLen+1) + `"}}`, "the most is 256"},
		{"metadata control", base + `,"metadata":{"note":"a\tb"}}`, "control character"},
	}
	for _, tc := range bad {
		_, err := load(tc.models)
		if err == nil {
			t.Fatalf("%s: want a refusal", tc.name)
		}
		if !strings.Contains(err.Error(), `"m1"`) || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want the model id and %q", tc.name, err, tc.want)
		}
	}
}

// The glob rule a model: grant follows: "*" is every character but "/", "**"
// is every character, everything else stands for itself, and the pattern is
// anchored at both ends so a grant cannot match more than it spells.
func TestModelGlobRule(t *testing.T) {
	cases := []struct {
		pattern, id string
		want        bool
	}{
		{"qwen*", "qwen3-4b", true},
		{"qwen*", "qwen3/4b", false},
		{"qwen*", "llama3", false},
		{"*", "qwen3-4b", true},
		{"*", "desk/qwen", false},
		{"desk/*", "desk/qwen", true},
		{"desk/*", "desk/a/b", false},
		{"desk/**", "desk/qwen", true},
		{"desk/**", "desk/a/b", true},
		{"desk/**", "gpu/qwen", false},
		{"desk/qwen", "desk/qwen", true},
		{"qwen", "qwen3", false},
		{"qwen3-4b", "qwen3-4b", true},
		{"qwen3-4b", "qwen3-4b2", false},
	}
	for _, tc := range cases {
		globs, err := ModelGlobs([]string{"model:" + tc.pattern})
		if err != nil {
			t.Fatalf("%q: %v", tc.pattern, err)
		}
		if len(globs) != 1 {
			t.Fatalf("%q: %d globs", tc.pattern, len(globs))
		}
		if got := globs[0].Match(tc.id); got != tc.want {
			t.Errorf("%q against %q = %v, want %v", tc.pattern, tc.id, got, tc.want)
		}
		if globs[0].String() != "model:"+tc.pattern {
			t.Errorf("String() = %q", globs[0].String())
		}
	}
	// A pattern is refused where it can never match an id, rather than being
	// matched literally and becoming a grant the operator believes in.
	for _, pattern := range []string{"", "a b", "qwen?", "a[0]", `a\b`, "a..b", strings.Repeat("a", 129)} {
		if _, err := ModelGlobs([]string{"model:" + pattern}); err == nil {
			t.Errorf("%q: want a refusal", pattern)
		}
	}
}

// A model: grant is compiled where the file is read, and the compiled form is
// what the server holds.
func TestKeyScopeModelGrantCompiled(t *testing.T) {
	body := `{"ollama":[{"name":"local"}],"keys":[{"name":"phone","token_env":"PHONE_TOKEN",` +
		`"scope":["local","model:qwen*","model:desk/**"]}]}`
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	globs := c.Keys[0].Models()
	if len(globs) != 2 {
		t.Fatalf("%d globs, want 2", len(globs))
	}
	if !globs[0].Match("qwen3-4b") || globs[0].Match("llama3") {
		t.Errorf("qwen* = %v", globs[0])
	}
	if !globs[1].Match("desk/qwen") || !globs[1].Match("desk/a/b") {
		t.Errorf("desk/** = %v", globs[1])
	}
	// A key with no model: entry carries none, which is what keeps its reach
	// exactly what the backend scope says.
	if _, err := Load(write(t, `{"ollama":[{"name":"local"}],"keys":[{"name":"phone","token_env":"T","scope":["local"]}]}`)); err != nil {
		t.Fatal(err)
	}
}

// A malformed pattern is refused where the key is named, so the operator
// reads which key to fix.
func TestKeyScopeModelGrantRefused(t *testing.T) {
	cases := []struct{ name, pattern, want string }{
		{"empty", "", "the pattern is empty"},
		{"space", "a b", "neither a model-id character"},
		{"question", "qwen?", "neither a model-id character"},
		{"parentheses", "qwen(3)", "neither a model-id character"},
		{"dotdot", "a..b", ".."},
		{"too long", strings.Repeat("a", 129), "128"},
	}
	for _, tc := range cases {
		body := `{"ollama":[{"name":"local"}],"keys":[{"name":"phone","token_env":"T","scope":["model:` + tc.pattern + `"]}]}`
		_, err := Load(write(t, body))
		if err == nil {
			t.Fatalf("%s: want a refusal", tc.name)
		}
		if !strings.Contains(err.Error(), `key "phone"`) || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want the key name and %q", tc.name, err, tc.want)
		}
	}
}

// A scope word that names no backend grants nothing, so the file is refused
// rather than loaded into a key that reaches less than it says.
func TestKeyScopeUnknownWordRefused(t *testing.T) {
	body := `{"ollama":[{"name":"local"}],"keys":[{"name":"phone","token_env":"T",` +
		`"scope":["model:qwen*","bogus"]}]}`
	_, err := Load(write(t, body))
	if err == nil {
		t.Fatal("want a refusal for a scope word that is nothing")
	}
	if !strings.Contains(err.Error(), `key "phone"`) || !strings.Contains(err.Error(), `"bogus"`) {
		t.Fatalf("err = %v", err)
	}
	if _, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"b","models":[`+
		`{"id":"m1","path":"a.gguf","port":18101}]}],"keys":[{"name":"phone","token_env":"T","scope":["gpu"]}]}`)); err != nil {
		t.Fatalf("a backend name in scope must be accepted: %v", err)
	}
}

const selectorModels = `"llamacpp":[{"name":"gpu","binary":"b","models":[` +
	`{"id":"qwen3-4b","path":"a.gguf","port":18101},` +
	`{"id":"llama3","path":"b.gguf","port":18102,"aliases":["llama"]}]}]`

func TestSelectorsLoad(t *testing.T) {
	body := `{` + selectorModels + `,` +
		`"selectors":{"fast":{"strategy":"pin","targets":["qwen3-4b"]},` +
		`"any":{"strategy":"warm","targets":["llama","qwen3-4b"]}}}`
	c, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	names := c.SelectorNames()
	if len(names) != 2 || names[0] != "any" || names[1] != "fast" {
		t.Fatalf("selectors = %v", names)
	}
	if got := c.Selectors["any"]; got.Strategy != SelectorWarm || len(got.Targets) != 2 || got.Targets[0] != "llama" {
		t.Fatalf("any = %+v", got)
	}
}

func TestSelectorsRefused(t *testing.T) {
	cases := []struct{ name, selectors, want string }{
		{"model id collision", `{"qwen3-4b":{"strategy":"pin","targets":["qwen3-4b"]}}`, "also a model id"},
		{"alias collision", `{"llama":{"strategy":"pin","targets":["qwen3-4b"]}}`, "also an alias"},
		{"bad name", `{"bad name":{"strategy":"pin","targets":["qwen3-4b"]}}`, "is not a model id"},
		{"no strategy", `{"fast":{"targets":["qwen3-4b"]}}`, "strategy is empty"},
		{"unknown strategy", `{"fast":{"strategy":"random","targets":["qwen3-4b"]}}`, "must be pin, warm, least_busy, latency, or round_robin"},
		{"unknown strategy variant", `{"fast":{"strategy":"roundrobin","targets":["qwen3-4b"]}}`, "must be pin, warm, least_busy, latency, or round_robin"},
		{"no targets", `{"fast":{"strategy":"pin"}}`, "targets is empty"},
		{"unknown target", `{"fast":{"strategy":"pin","targets":["nope"]}}`, "not a model id or alias"},
		{"bad target", `{"fast":{"strategy":"pin","targets":["a b"]}}`, "is not a model id"},
	}
	for _, tc := range cases {
		_, err := Load(write(t, `{`+selectorModels+`,"selectors":`+tc.selectors+`}`))
		if err == nil {
			t.Fatalf("%s: want a refusal", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

// Metadata is bounded where it is read, and the answer names the model whose
// entry is wrong.
// The three routing strategies the config accepts beyond pin and warm are
// validated here; routing itself lives elsewhere.
func TestSelectorNewStrategiesAccepted(t *testing.T) {
	for _, strategy := range []string{SelectorLeastBusy, SelectorLatency, SelectorRoundRobin} {
		body := `{` + selectorModels + `,"selectors":{"fast":{"strategy":"` + strategy + `","targets":["qwen3-4b"]}}}`
		c, err := Load(write(t, body))
		if err != nil {
			t.Fatalf("%s: %v", strategy, err)
		}
		if got := c.Selectors["fast"].Strategy; got != strategy {
			t.Fatalf("strategy = %q, want %q", got, strategy)
		}
	}
}

func TestLlamaModelMetadataBounds(t *testing.T) {
	const head = `{"llamacpp":[{"name":"gpu","binary":"b","models":[{"id":"m1","path":"a.gguf","port":18101,"metadata":{`
	load := func(meta string) (*Config, error) {
		return Load(write(t, head+meta+`}}]}]}`))
	}
	c, err := load(`"quant":"Q4_K_M","note":"` + strings.Repeat("x", maxMetadataLen) + `"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.LlamaCPP[0].Models[0].Metadata["quant"]; got != "Q4_K_M" {
		t.Fatalf("quant = %q", got)
	}

	var many []string
	for i := 0; i <= maxMetadataKeys; i++ {
		many = append(many, fmt.Sprintf(`"k%d":"v"`, i))
	}
	_, err = load(strings.Join(many, ","))
	if err == nil || !strings.Contains(err.Error(), `model "m1"`) || !strings.Contains(err.Error(), "32") {
		t.Fatalf("err = %v, want the model id and the key ceiling", err)
	}
}

// ValidModelID edge cases around the regexp and the ".." rule. A model id is
// looked up as a map key and has to arrive as the same string a client asked
// for, so its shape is pinned at both ends.
func TestValidModelIDEdges(t *testing.T) {
	cases := []struct {
		name string
		id   string
		want bool
	}{
		{"one character", "a", true},
		{"128 characters", strings.Repeat("a", 128), true},
		{"129 characters", strings.Repeat("a", 129), false},
		{"empty", "", false},
		{"leading dash", "-a", false},
		{"leading dot", ".a", false},
		{"leading colon", ":a", false},
		{"all allowed tail characters", "a._:/@-", true},
		{"dot in the middle", "a.b", true},
		{"thai characters", "คิวเวน", false},
		{"thai mixed with ascii", "qwen-คิว", false},
		{"space", "a b", false},
		{"tab", "a\tb", false},
		{"newline", "a\nb", false},
		{"dotdot", "qwen..3", false},
		{"trailing dotdot", "qwen..", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidModelID(tc.id); got != tc.want {
				t.Fatalf("ValidModelID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

// ModelGlobs compiles only model: entries; everything else in a scope belongs
// to another check. String writes the entry back so recompiling the string
// yields the same matches.
func TestModelGlobEdges(t *testing.T) {
	globs, err := ModelGlobs([]string{"local", "model:qwen*", "remote", "model:desk/**"})
	if err != nil {
		t.Fatal(err)
	}
	if len(globs) != 2 {
		t.Fatalf("ModelGlobs returned %d globs, want 2", len(globs))
	}
	if globs[0].String() != "model:qwen*" || globs[1].String() != "model:desk/**" {
		t.Fatalf("String() = %q, %q", globs[0].String(), globs[1].String())
	}
	if !globs[0].Match("qwen3-14b") || globs[0].Match("desk/qwen3-14b") {
		t.Errorf("* must not cross /: %v", globs[0])
	}
	if !globs[1].Match("desk/a/b") || globs[1].Match("gpu/desk/a") {
		t.Errorf("** must cross /: %v", globs[1])
	}
	if none, err := ModelGlobs([]string{"local", "remote"}); err != nil || len(none) != 0 {
		t.Fatalf("non-model entries = %v, %v; want no globs and no error", none, err)
	}

	for _, pattern := range []string{"qwen*", "desk/**", "*", "**"} {
		gb, err := ModelGlobs([]string{"model:" + pattern})
		if err != nil {
			t.Fatal(err)
		}
		again, err := ModelGlobs([]string{gb[0].String()})
		if err != nil {
			t.Fatalf("%q round-trip: %v", pattern, err)
		}
		for _, id := range []string{"qwen3-14b", "desk/qwen3-14b", "gpu/qwen3-14b"} {
			if again[0].Match(id) != gb[0].Match(id) {
				t.Errorf("%q round-trip changed Match(%q)", pattern, id)
			}
		}
	}

	bad := []struct {
		name, pattern, want string
	}{
		{"empty", "", "empty"},
		{"question mark", "qwen?", "neither a model-id character"},
		{"128 allowed", strings.Repeat("a", 128), ""},
		{"129 too long", strings.Repeat("a", 129), "128"},
		{"dotdot", "a..b", ".."},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ModelGlobs([]string{"model:" + tc.pattern})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("ModelGlobs(%q) = %v, want ok", tc.pattern, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ModelGlobs(%q) err = %v, want %q", tc.pattern, err, tc.want)
			}
		})
	}
}

func TestLimitForEdgeCases(t *testing.T) {
	two := 2
	zero := 0
	c := Config{
		LlamaCPP: []LlamaCPPSpec{{Name: "gpu", ConcurrencyLimit: 5, Models: []LlamaModel{
			{ID: "backend-cap"},
			{ID: "override", ConcurrencyLimit: &two},
			{ID: "explicit-zero", ConcurrencyLimit: &zero},
		}}},
		Ollama: []OllamaSpec{{Name: "local", ConcurrencyLimit: 7}},
	}
	cases := []struct {
		backend, model string
		want           int
	}{
		{"gpu", "backend-cap", 5},
		{"gpu", "override", 2},
		{"gpu", "explicit-zero", 0},
		{"local", "anything", 7},
		{"unknown", "override", 0},
	}
	for _, tc := range cases {
		if got := c.LimitFor(tc.backend, tc.model); got != tc.want {
			t.Errorf("LimitFor(%q, %q) = %d, want %d", tc.backend, tc.model, got, tc.want)
		}
	}
}

func TestNormalizeIsIdempotentForModelGlobsAndAliases(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}],"keys":[{"name":"phone","token_env":"PHONE_TOKEN","scope":["model:*"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(c.Keys[0].Models()); got != 1 {
		t.Fatalf("Models() before second Normalize = %d, want 1", got)
	}
	if err := c.Normalize(); err != nil {
		t.Fatalf("second Normalize: %v", err)
	}
	if got := len(c.Keys[0].Models()); got != 1 {
		t.Fatalf("Models() after second Normalize = %d, want 1", got)
	}
	if !c.Keys[0].Models()[0].Match("qwen3-14b") {
		t.Errorf("compiled grant lost its match after Normalize")
	}

	body := `{"llamacpp":[{"name":"gpu","binary":"b","models":[` +
		`{"id":"m1","path":"a.gguf","port":18080,"aliases":["old"]}]}]}`
	ac, err := Load(write(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if target, ok := ac.AliasOf("old"); !ok || target != "m1" {
		t.Fatalf("AliasOf(old) = %q, %v", target, ok)
	}
	ac.LlamaCPP[0].Models[0].Aliases = []string{"new"}
	if err := ac.Normalize(); err != nil {
		t.Fatalf("Normalize after alias change: %v", err)
	}
	if _, ok := ac.AliasOf("old"); ok {
		t.Error("old alias still resolves after aliases changed and Normalize rebuilt aliasOf")
	}
	if target, ok := ac.AliasOf("new"); !ok || target != "m1" {
		t.Errorf("AliasOf(new) = %q, %v; want m1, true", target, ok)
	}
}

func TestLlamaModelMetadataBoundsEdges(t *testing.T) {
	const head = `{"llamacpp":[{"name":"gpu","binary":"b","models":[{"id":"m1","path":"a.gguf","port":18080,"metadata":{`
	load := func(meta string) (*Config, error) {
		return Load(write(t, head+meta+`}}]}]}`))
	}

	var pairs32, pairs33 []string
	for i := 0; i < maxMetadataKeys; i++ {
		pairs32 = append(pairs32, fmt.Sprintf(`"k%d":"v"`, i))
	}
	pairs33 = append(pairs33, pairs32...)
	pairs33 = append(pairs33, fmt.Sprintf(`"k%d":"v"`, maxMetadataKeys))

	thai256 := strings.Repeat("ก", maxMetadataLen)
	thai257 := thai256 + "ก"
	cases := []struct {
		name, meta, wantErr string
	}{
		{"32 keys", strings.Join(pairs32, ","), ""},
		{"33 keys", strings.Join(pairs33, ","), "the most is 32"},
		{"256 thai runes", `"note":"` + thai256 + `"`, ""},
		{"257 thai runes", `"note":"` + thai257 + `"`, "the most is 256"},
		{"control character", `"note":"a\u0001b"`, "control character"},
		{"uppercase key", `"Quant":"Q4_K_M"`, "metadata key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := load(tc.meta)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Load = %v, want ok", err)
				}
				if tc.name == "32 keys" && len(c.LlamaCPP[0].Models[0].Metadata) != maxMetadataKeys {
					t.Errorf("metadata len = %d, want %d", len(c.LlamaCPP[0].Models[0].Metadata), maxMetadataKeys)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), `model "m1"`) {
				t.Fatalf("Load err = %v, want model \"m1\" and %q", err, tc.wantErr)
			}
		})
	}
}

func TestIsLoopbackEdgeCases(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:11435", true},
		{"localhost:11435", true},
		{"127.0.0.2:11435", true},
		{"[::1]:11435", true},
		{":11435", false},
		{"0.0.0.0:11435", false},
		{"127.0.0.1", false},
	}
	for _, tc := range cases {
		if got := IsLoopback(tc.addr); got != tc.want {
			t.Errorf("IsLoopback(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestTokenEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		env     string
		want    string
		wantErr bool
	}{
		{"loopback empty token", Config{Bind: "127.0.0.1:11435", TokenEnv: "MM_TOKEN"}, "", "", false},
		{"loopback token", Config{Bind: "127.0.0.1:11435", TokenEnv: "MM_TOKEN"}, "s3cret", "s3cret", false},
		{"non-loopback empty token", Config{Bind: "0.0.0.0:11435", TokenEnv: "MM_TOKEN"}, "", "", true},
		{"non-loopback token", Config{Bind: "0.0.0.0:11435", TokenEnv: "MM_TOKEN"}, "s3cret", "s3cret", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.cfg.Token(func(string) string { return tc.env })
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "refusing to serve without a token") {
					t.Fatalf("Token err = %v, want refusal", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("Token = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestWarningsEdgeCases(t *testing.T) {
	t.Run("multiple models without budget", func(t *testing.T) {
		c, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"b","models":[{"id":"a","path":"a.gguf","port":18080},{"id":"b","path":"b.gguf","port":18081}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		w := c.Warnings()
		if len(w) != 1 || !strings.Contains(w[0], "budget_mb") || !strings.Contains(w[0], "2 models") {
			t.Fatalf("warnings = %v", w)
		}
	})
	t.Run("allow_plaintext beyond loopback", func(t *testing.T) {
		c, err := Load(write(t, `{"bind":"0.0.0.0:11435","allow_plaintext":true,"ollama":[{"name":"local"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		w := c.Warnings()
		if len(w) != 1 || !strings.Contains(w[0], "plain HTTP") || !strings.Contains(w[0], "clear text") {
			t.Fatalf("warnings = %v", w)
		}
	})
	t.Run("route with on touching remote prefix", func(t *testing.T) {
		body := `{"nodes":[{"name":"desk","base_url":"http://10.0.0.2:11435","prefix":"desk:"}],` +
			`"routes":[{"model":"qwen","chain":["local/qwen","desk:qwen3"],"on":["start_failed"]}]}`
		c, err := Load(write(t, body))
		if err != nil {
			t.Fatal(err)
		}
		w := c.Warnings()
		if len(w) != 1 || !strings.Contains(w[0], `route "qwen"`) || !strings.Contains(w[0], `"desk:qwen3"`) || !strings.Contains(w[0], "start_failed") {
			t.Fatalf("warnings = %v", w)
		}
	})
	t.Run("route with empty on does not warn", func(t *testing.T) {
		body := `{"nodes":[{"name":"desk","base_url":"http://10.0.0.2:11435","prefix":"desk:"}],` +
			`"routes":[{"model":"qwen","chain":["desk:qwen3"]}]}`
		c, err := Load(write(t, body))
		if err != nil {
			t.Fatal(err)
		}
		if w := c.Warnings(); len(w) != 0 {
			t.Fatalf("warnings = %v, want none", w)
		}
	})
}

func TestNormalizeRefusalsEdgeCases(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{
			"duplicate prefix across kinds",
			`{"ollama":[{"name":"local","prefix":"x:"}],"llamacpp":[{"name":"gpu","binary":"b","prefix":"x:","models":[{"id":"m","path":"a.gguf","port":18080}]}]}`,
			`prefix "x:" is used by both`,
		},
		{
			"duplicate backend name across kinds",
			`{"ollama":[{"name":"same"}],"nodes":[{"name":"same","base_url":"http://127.0.0.1:11435"}]}`,
			`backend name "same" is used by both ollama and node`,
		},
		{
			"tls_cert without tls_key",
			`{"bind":"0.0.0.0:11435","tls_cert":"c.pem","ollama":[{"name":"local"}]}`,
			"tls_cert and tls_key must be set together",
		},
		{
			"tls_key without tls_cert",
			`{"bind":"0.0.0.0:11435","tls_key":"k.pem","ollama":[{"name":"local"}]}`,
			"tls_cert and tls_key must be set together",
		},
		{
			"non-loopback without TLS",
			`{"bind":"0.0.0.0:11435","ollama":[{"name":"local"}]}`,
			"not loopback and no tls_cert/tls_key",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(write(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want %q", err, tc.want)
			}
		})
	}
	c, err := Load(write(t, `{"bind":"0.0.0.0:11435","allow_plaintext":true,"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatalf("allow_plaintext must let a non-loopback bind load: %v", err)
	}
	if !c.AllowPlaintext {
		t.Fatal("allow_plaintext lost")
	}
}

func TestNormalizeAPIFormatAndModelLimits(t *testing.T) {
	c, err := Load(write(t, `{"api_format":"anthropic","model_limits":{"qwen3:32b":{"concurrency":2,"rpm":30,"tpm":120000,"daily_tokens":500000}},"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatalf("valid api_format + model_limits failed: %v", err)
	}
	if c.APIFormat != APIFormatAnthropic {
		t.Fatalf("api_format = %q, want anthropic", c.APIFormat)
	}
	if got := c.LimitFor("local", "qwen3:32b"); got != 2 {
		t.Fatalf("LimitFor = %d, want 2 from model_limits", got)
	}
	for _, tc := range []struct {
		name, body, want string
	}{
		{"bad api_format", `{"api_format":"grpc","ollama":[{"name":"local"}]}`, "api_format"},
		{"bad model id", `{"model_limits":{"bad model":{"rpm":1}},"ollama":[{"name":"local"}]}`, "not a model id"},
		{"negative concurrency", `{"model_limits":{"m1":{"concurrency":-1}},"ollama":[{"name":"local"}]}`, "concurrency"},
		{"negative rpm", `{"model_limits":{"m1":{"rpm":-1}},"ollama":[{"name":"local"}]}`, "rpm"},
		{"negative tpm", `{"model_limits":{"m1":{"tpm":-1}},"ollama":[{"name":"local"}]}`, "tpm"},
		{"negative daily_tokens", `{"model_limits":{"m1":{"daily_tokens":-1}},"ollama":[{"name":"local"}]}`, "daily_tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Load(write(t, tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRagDefaultsAbsent(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Rag != nil {
		t.Fatalf("rag = %+v, want nil when the section is absent", c.Rag)
	}
	want := RagConfig{Dir: "rag", ChunkChars: 2000, ChunkOverlapChars: 200, MaxFileBytes: 10485760}
	if got := c.RagSettings(); got != want {
		t.Fatalf("RagSettings = %+v, want %+v", got, want)
	}
	if got := (*Config)(nil).RagSettings(); got != want {
		t.Fatalf("nil Config RagSettings = %+v, want %+v", got, want)
	}
}

func TestRagDefaultsFilled(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}],"rag":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := RagConfig{Dir: "rag", ChunkChars: 2000, ChunkOverlapChars: 200, MaxFileBytes: 10485760}
	if c.Rag == nil || *c.Rag != want {
		t.Fatalf("rag = %+v, want %+v", c.Rag, want)
	}
	if got := c.RagSettings(); got != want {
		t.Fatalf("RagSettings = %+v, want %+v", got, want)
	}
}

func TestRagSettingsIsACopy(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}],"rag":{"dir":"docs","chunk_chars":500,"chunk_overlap_chars":50}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := c.RagSettings()
	got.Dir = "elsewhere"
	got.ChunkChars = 1
	if c.Rag.Dir != "docs" || c.Rag.ChunkChars != 500 {
		t.Fatalf("RagSettings aliases the config: rag = %+v", c.Rag)
	}
}

func TestRagValidBounds(t *testing.T) {
	cases := []struct {
		name string
		body string
		want RagConfig
	}{
		{
			"lower chunk bound",
			`{"chunk_chars":128,"chunk_overlap_chars":16}`,
			RagConfig{Dir: "rag", ChunkChars: 128, ChunkOverlapChars: 16, MaxFileBytes: 10485760},
		},
		{
			"upper chunk and file bounds",
			`{"dir":"docs","default_embedding_model":"nomic-embed-text","chunk_chars":32000,"chunk_overlap_chars":200,"max_file_bytes":67108864}`,
			RagConfig{Dir: "docs", DefaultEmbeddingModel: "nomic-embed-text", ChunkChars: 32000, ChunkOverlapChars: 200, MaxFileBytes: 67108864},
		},
		{
			"lower file bound",
			`{"max_file_bytes":1024}`,
			RagConfig{Dir: "rag", ChunkChars: 2000, ChunkOverlapChars: 200, MaxFileBytes: 1024},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(write(t, `{"ollama":[{"name":"local"}],"rag":`+tc.body+`}`))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.RagSettings(); got != tc.want {
				t.Fatalf("RagSettings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRagRefusals(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"chunk_chars too small", `{"chunk_chars":127,"chunk_overlap_chars":10}`, "rag.chunk_chars must be between 128 and 32000"},
		{"chunk_chars too large", `{"chunk_chars":32001}`, "rag.chunk_chars must be between 128 and 32000"},
		{"negative overlap", `{"chunk_overlap_chars":-1}`, "rag.chunk_overlap_chars must not be negative"},
		{"overlap not below chunk_chars", `{"chunk_chars":500,"chunk_overlap_chars":500}`, "rag.chunk_overlap_chars must be less than chunk_chars"},
		{"max_file_bytes too small", `{"max_file_bytes":1023}`, "rag.max_file_bytes must be between 1024 and 67108864"},
		{"max_file_bytes too large", `{"max_file_bytes":67108865}`, "rag.max_file_bytes must be between 1024 and 67108864"},
		{"bad embedding model", `{"default_embedding_model":"bad model"}`, "rag.default_embedding_model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(write(t, `{"ollama":[{"name":"local"}],"rag":`+tc.body+`}`))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestModelPricingBounds(t *testing.T) {
	load := func(settings string) (*Config, error) {
		return Load(write(t, `{"ollama":[{"name":"local"}],"model_settings":`+settings+`}`))
	}
	c, err := load(`{"m":{"pricing":{"input_per_mtok":0.5,"output_per_mtok":2}}}`)
	if err != nil {
		t.Fatal(err)
	}
	p := c.ModelSettingFor("m").Pricing
	if p == nil || p.InputPerMtok != 0.5 || p.OutputPerMtok != 2 {
		t.Fatalf("pricing = %+v, want 0.5 and 2", p)
	}

	c, err = load(`{"m":{"pricing":{"input_per_mtok":1000000,"output_per_mtok":0}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if p := c.ModelSettingFor("m").Pricing; p == nil || p.InputPerMtok != 1000000 {
		t.Fatalf("pricing at the upper bound = %+v, want it kept", p)
	}

	c, err = load(`{"m":{"pricing":{"input_per_mtok":0,"output_per_mtok":0}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if p := c.ModelSettingFor("m").Pricing; p != nil {
		t.Fatalf("all-zero pricing = %+v, want nil", p)
	}

	for _, tc := range []struct{ name, pricing, want string }{
		{"negative input", `{"input_per_mtok":-0.01}`, `model_settings "m": pricing.input_per_mtok must be between 0 and 1000000`},
		{"input too large", `{"input_per_mtok":1000000.01}`, `model_settings "m": pricing.input_per_mtok must be between 0 and 1000000`},
		{"negative output", `{"output_per_mtok":-1}`, `model_settings "m": pricing.output_per_mtok must be between 0 and 1000000`},
		{"output too large", `{"output_per_mtok":1000001}`, `model_settings "m": pricing.output_per_mtok must be between 0 and 1000000`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(`{"m":{"pricing":` + tc.pricing + `}}`)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestModelCacheDefaultsAndBounds(t *testing.T) {
	load := func(settings string) (*Config, error) {
		return Load(write(t, `{"ollama":[{"name":"local"}],"model_settings":`+settings+`}`))
	}
	c, err := load(`{"m":{"cache":{}}}`)
	if err != nil {
		t.Fatal(err)
	}
	got := c.ModelSettingFor("m").Cache
	if got == nil || got.TTL != "5m" || got.MaxEntries != 128 || got.MaxBytes != 8388608 {
		t.Fatalf("cache defaults = %+v, want 5m, 128, 8388608", got)
	}

	c, err = load(`{"m":{"cache":{"ttl":"1s","max_entries":1,"max_bytes":1024}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ModelSettingFor("m").Cache; got == nil || got.TTL != "1s" || got.MaxEntries != 1 || got.MaxBytes != 1024 {
		t.Fatalf("cache lower bounds = %+v", got)
	}
	c, err = load(`{"m":{"cache":{"ttl":"24h","max_entries":10000,"max_bytes":1073741824}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ModelSettingFor("m").Cache; got == nil || got.TTL != "24h" || got.MaxEntries != 10000 || got.MaxBytes != 1073741824 {
		t.Fatalf("cache upper bounds = %+v", got)
	}

	for _, tc := range []struct{ name, cache, want string }{
		{"ttl below 1s", `{"ttl":"999ms"}`, `model_settings "m": cache.ttl must be between 1s and 24h`},
		{"ttl above 24h", `{"ttl":"25h"}`, `model_settings "m": cache.ttl must be between 1s and 24h`},
		{"ttl unparseable", `{"ttl":"soon"}`, `model_settings "m": cache.ttl`},
		{"ttl negative", `{"ttl":"-1m"}`, `model_settings "m": cache.ttl: must not be negative`},
		{"negative max_entries", `{"max_entries":-1}`, `model_settings "m": cache.max_entries must be between 1 and 10000`},
		{"max_entries too large", `{"max_entries":10001}`, `model_settings "m": cache.max_entries must be between 1 and 10000`},
		{"max_bytes too small", `{"max_bytes":1023}`, `model_settings "m": cache.max_bytes must be between 1024 and 1073741824`},
		{"max_bytes too large", `{"max_bytes":1073741825}`, `model_settings "m": cache.max_bytes must be between 1024 and 1073741824`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(`{"m":{"cache":` + tc.cache + `}}`)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestModelSettingIsEmptyWithPricingAndCache(t *testing.T) {
	if !(ModelSetting{}).IsEmpty() {
		t.Fatal("zero ModelSetting should be empty")
	}
	for _, ms := range []ModelSetting{
		{Pricing: &ModelPricing{}},
		{Pricing: &ModelPricing{InputPerMtok: 1}},
		{Cache: &ModelCache{}},
		{Cache: &ModelCache{TTL: "1m"}},
	} {
		if ms.IsEmpty() {
			t.Errorf("ModelSetting %+v reported empty; pricing/cache presence is a setting", ms)
		}
	}
}

func TestModelSettingPricingAndCacheJSONRoundTrip(t *testing.T) {
	ms := ModelSetting{
		Pricing: &ModelPricing{InputPerMtok: 0.25, OutputPerMtok: 1.5},
		Cache:   &ModelCache{TTL: "2m", MaxEntries: 64, MaxBytes: 4096},
	}
	data, err := json.Marshal(ms)
	if err != nil {
		t.Fatal(err)
	}
	var got ModelSetting
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Pricing == nil || *got.Pricing != *ms.Pricing {
		t.Fatalf("pricing round trip = %+v, want %+v", got.Pricing, ms.Pricing)
	}
	if got.Cache == nil || *got.Cache != *ms.Cache {
		t.Fatalf("cache round trip = %+v, want %+v", got.Cache, ms.Cache)
	}
}

func TestKeyBudgetFieldsRoundTrip(t *testing.T) {
	k := KeySpec{Name: "laptop", TokenEnv: "LAPTOP", Scope: []string{"local"}, TPM: 120000, DailyTokens: 2500000, MonthlyUSD: 12.5}
	data, err := json.Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	var got KeySpec
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.TPM != k.TPM || got.DailyTokens != k.DailyTokens || got.MonthlyUSD != k.MonthlyUSD {
		t.Fatalf("budgets round trip = tpm %d daily %d usd %v, want %d, %d, %v", got.TPM, got.DailyTokens, got.MonthlyUSD, k.TPM, k.DailyTokens, k.MonthlyUSD)
	}

	raw, err := json.Marshal(KeySpec{Name: "plain", TokenEnv: "PLAIN"})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"tpm"`, `"daily_tokens"`, `"monthly_usd"`} {
		if strings.Contains(string(raw), field) {
			t.Errorf("zero budget wrote %s into %s", field, raw)
		}
	}

	c, err := Load(write(t, `{"ollama":[{"name":"local"}],"keys":[{"name":"laptop","token_env":"LAPTOP","scope":["local"],"tpm":1000,"daily_tokens":5000,"monthly_usd":12.5}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if key := c.Keys[0]; key.TPM != 1000 || key.DailyTokens != 5000 || key.MonthlyUSD != 12.5 {
		t.Fatalf("loaded key budgets = tpm %d daily %d usd %v", key.TPM, key.DailyTokens, key.MonthlyUSD)
	}
}

func TestKeyBudgetFieldsRefused(t *testing.T) {
	const prefix = `{"ollama":[{"name":"local"}],"keys":[{"name":"laptop","token_env":"LAPTOP","scope":["local"],`
	for _, tc := range []struct{ name, fields, want string }{
		{"negative tpm", `"tpm":-1`, `key "laptop": tpm must not be negative`},
		{"negative daily_tokens", `"daily_tokens":-1`, `key "laptop": daily_tokens must not be negative`},
		{"negative monthly_usd", `"monthly_usd":-0.01`, `key "laptop": monthly_usd must not be negative`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(write(t, prefix+tc.fields+`}]}`))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want %q", err, tc.want)
			}
		})
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		c := &Config{Ollama: []OllamaSpec{{Name: "local"}}, Keys: []KeySpec{{Name: "laptop", TokenEnv: "LAPTOP", MonthlyUSD: v}}}
		err := c.Normalize()
		if err == nil || !strings.Contains(err.Error(), `key "laptop": monthly_usd must be finite`) {
			t.Fatalf("Normalize monthly_usd=%v err = %v, want a finiteness refusal", v, err)
		}
	}
}

// A server that lists its own models is known to the file by its prefix; one
// with a models list answers for exactly those ids.
func TestSelectorsAcceptOpenAITargets(t *testing.T) {
	const entries = `"openai":[` +
		`{"name":"gpu1","base_url":"http://127.0.0.1:8001/v1","prefix":"gpu1:"},` +
		`{"name":"gpu2","base_url":"http://127.0.0.1:8002/v1","prefix":"gpu2:"},` +
		`{"name":"lan1","base_url":"http://10.0.0.5:8000/v1","prefix":"lan1:","remote":true},` +
		`{"name":"lan2","base_url":"http://10.0.0.6:8000/v1","prefix":"lan2:","remote":true},` +
		`{"name":"pinned","base_url":"http://127.0.0.1:8003/v1","prefix":"p:","models":["m1"]},` +
		`{"name":"bare","base_url":"http://127.0.0.1:8004/v1"},` +
		`{"name":"barepinned","base_url":"http://127.0.0.1:8005/v1","models":["org/m2"]}]`
	cases := []struct{ name, targets, want string }{
		{"two discovered servers", `["gpu1:Qwen/Qwen3-0.6B","gpu2:Qwen/Qwen3-0.6B"]`, ""},
		{"with a llamacpp model", `["qwen3-4b","llama","gpu1:Qwen/Qwen3-0.6B"]`, ""},
		{"declared models", `["p:m1","org/m2"]`, ""},
		{"all remote", `["lan1:m","lan2:m"]`, ""},
		{"not in the models list", `["p:nope"]`, "not a model id or alias"},
		{"prefix with no model", `["gpu1:"]`, "not a model id"},
		{"discovered without a prefix", `["Qwen/Qwen3-0.6B"]`, "needs that entry's prefix"},
		{"local and remote", `["gpu1:m","lan1:m"]`, "use a route with an on list"},
		{"llamacpp alias and remote", `["llama","lan1:m"]`, "use a route with an on list"},
	}
	for _, tc := range cases {
		_, err := Load(write(t, `{`+selectorModels+`,`+entries+`,"selectors":{"big":{"strategy":"least_busy","targets":`+tc.targets+`}}}`))
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestOpenAICapabilities(t *testing.T) {
	load := func(caps string) (*Config, error) {
		return Load(write(t, `{"openai":[{"name":"vllm","base_url":"http://127.0.0.1:8000/v1","capabilities":`+caps+`}]}`))
	}
	c, err := load(`["embedding"]`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.OpenAI[0].Capabilities; len(got) != 1 || got[0] != CapEmbedding {
		t.Fatalf("capabilities = %v", got)
	}
	for caps, want := range map[string]string{
		`["tools"]`:       `openai "vllm": capability "tools" must be`,
		`["chat","chat"]`: `listed twice`,
	} {
		if _, err := load(caps); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", caps, err, want)
		}
	}
}
