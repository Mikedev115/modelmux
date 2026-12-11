package config

import (
	"fmt"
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
		{"unknown strategy", `{"fast":{"strategy":"random","targets":["qwen3-4b"]}}`, "pin or warm"},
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
