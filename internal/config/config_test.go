package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
