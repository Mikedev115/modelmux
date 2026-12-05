package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func decode(t *testing.T, out string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, out)
	}
	return v
}

func errorCode(t *testing.T, out string) string {
	t.Helper()
	v := decode(t, out)
	errObj, ok := v["error"].(map[string]any)
	if !ok {
		t.Fatalf("no error object: %s", out)
	}
	return errObj["code"].(string)
}

func TestInitWritesAConfigThatLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	code, out, stderr := run("init", "-config", path, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["ok"] != true || v["path"] != path {
		t.Fatalf("answer = %s", out)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("the file init wrote does not load: %v", err)
	}
	if cfg.Bind != config.DefaultBind || len(cfg.Ollama) != 1 || cfg.Ollama[0].Name != "local" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestInitRefusesAnExistingFileWithoutForce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	if code, _, _ := run("init", "-config", path); code != exitOK {
		t.Fatalf("first init exit %d", code)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	code, out, _ := run("init", "-config", path, "-json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d", code, exitFailed)
	}
	if errorCode(t, out) != "exists" {
		t.Fatalf("answer = %s", out)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a refused init changed the file")
	}
}

func TestInitForceWritesOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run("init", "-config", path, "-force"); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("the forced file does not load: %v", err)
	}
}

func TestInitRefusesANonLoopbackBindWithoutTLS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	code, out, _ := run("init", "-config", path, "-bind", "0.0.0.0:11435", "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "invalid_config" {
		t.Fatalf("answer = %s", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a refused init left a file behind")
	}
}

func TestValidateAcceptsWhatInitWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	if code, _, _ := run("init", "-config", path); code != exitOK {
		t.Fatal("init failed")
	}
	code, out, stderr := run("validate", "-config", path, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["ok"] != true || v["warnings"] == nil {
		t.Fatalf("warnings must be an empty list, not null: %s", out)
	}
}

func TestValidateNamesAMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	code, out, _ := run("validate", "-config", path, "-json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d", code, exitFailed)
	}
	if errorCode(t, out) != "no_config_file" {
		t.Fatalf("answer = %s", out)
	}
}

func TestValidateRefusesABrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(path, []byte(`{"ollama":[{"name":"local"}],"nope":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run("validate", "-config", path, "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "invalid_config" {
		t.Fatalf("answer = %s", out)
	}
}

func TestValidatePrintsWarnings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	body := `{"llamacpp":[{"name":"gpu","binary":"x","models":[
		{"id":"a","path":"a.gguf","port":18080},
		{"id":"b","path":"b.gguf","port":18081}]}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run("validate", "-config", path, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, out)
	}
	v := decode(t, out)
	warnings, ok := v["warnings"].([]any)
	if !ok || len(warnings) != 1 {
		t.Fatalf("warnings = %v", v["warnings"])
	}
	if !strings.Contains(warnings[0].(string), "budget_mb") {
		t.Fatalf("warning = %v", warnings[0])
	}
}
