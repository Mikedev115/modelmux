package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorAcceptsALocalModel(t *testing.T) {
	dir := t.TempDir()
	gguf := filepath.Join(dir, "m.gguf")
	if err := os.WriteFile(gguf, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := writeCfg(t, fmt.Sprintf(`{"bind":"127.0.0.1:1","llamacpp":[{"name":"gpu","binary":"llama-server","models":[{"id":"m","path":%q,"port":18095}]}]}`, gguf))

	code, out, stderr := run("doctor", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s\n%s", code, stderr, out)
	}
	v := decode(t, out)
	if v["healthy"] != true {
		t.Fatalf("answer = %s", out)
	}
	backends := v["backends"].([]any)
	if len(backends) != 1 || backends[0].(map[string]any)["models"].(float64) != 1 {
		t.Fatalf("backends = %v", v["backends"])
	}
}

func TestDoctorReportsAMissingModelFile(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "gone.gguf")
	cfgPath := writeCfg(t, fmt.Sprintf(`{"bind":"127.0.0.1:1","llamacpp":[{"name":"gpu","binary":"llama-server","models":[{"id":"gone","path":%q,"port":18096}]}]}`, missingPath))

	code, out, _ := run("doctor", "-config", cfgPath, "-json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d", code, exitFailed)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("doctor's answer is not JSON: %v\n%s", err, out)
	}
	if v["ok"] != false || v["healthy"] != false {
		t.Fatalf("answer = %s", out)
	}
	missing := v["missing"].([]any)
	if len(missing) != 1 || missing[0].(map[string]any)["id"] != "gone" {
		t.Fatalf("missing = %v", v["missing"])
	}
	if !strings.Contains(v["error"].(map[string]any)["message"].(string), "no backend is usable") {
		t.Fatalf("error = %v", v["error"])
	}
}

func TestDoctorReportsADeadBackend(t *testing.T) {
	cfgPath := writeCfg(t, `{"bind":"127.0.0.1:1","nodes":[{"name":"desk","base_url":"http://127.0.0.1:1"}]}`)
	code, out, _ := run("doctor", "-config", cfgPath, "-json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d", code, exitFailed)
	}
	v := decode(t, out)
	backends := v["backends"].([]any)
	if len(backends) != 1 || backends[0].(map[string]any)["ok"] != false {
		t.Fatalf("backends = %v", v["backends"])
	}
	if !strings.Contains(backends[0].(map[string]any)["error"].(string), "127.0.0.1:1") {
		t.Fatalf("error = %v", backends[0])
	}
}

func TestDoctorWithoutProbeChecksTheBuildOnly(t *testing.T) {
	cfgPath := writeCfg(t, `{"bind":"127.0.0.1:1","nodes":[{"name":"desk","base_url":"http://127.0.0.1:1"}]}`)
	code, out, stderr := run("doctor", "-config", cfgPath, "-probe=false", "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if v := decode(t, out); v["healthy"] != true {
		t.Fatalf("answer = %s", out)
	}
}

func TestDoctorCarriesTheWarnings(t *testing.T) {
	dir := t.TempDir()
	body := fmt.Sprintf(`{"bind":"127.0.0.1:1","llamacpp":[{"name":"gpu","binary":"x","models":[
		{"id":"a","path":%q,"port":18097},
		{"id":"b","path":%q,"port":18098}]}]}`, filepath.Join(dir, "a.gguf"), filepath.Join(dir, "b.gguf"))
	for _, name := range []string{"a.gguf", "b.gguf"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("gguf"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := writeCfg(t, body)
	code, out, _ := run("doctor", "-config", cfgPath, "-probe=false", "-json")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	warnings := decode(t, out)["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "budget_mb") {
		t.Fatalf("warnings = %v", warnings)
	}
}
