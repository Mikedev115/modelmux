package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

const oneBackend = `{"bind":"127.0.0.1:1","ollama":[{"name":"local"}]}`

func TestKeysAddWritesTheFile(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, stderr := run("keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN",
		"-scope", "local,admin", "-rpm", "30", "-daily", "500", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["applied"] != "file" || v["restart_required"] != false || v["env"] != "LAPTOP_TOKEN" {
		t.Fatalf("answer = %s", out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Keys) != 1 {
		t.Fatalf("keys = %+v", cfg.Keys)
	}
	k := cfg.Keys[0]
	if k.Name != "laptop" || k.TokenEnv != "LAPTOP_TOKEN" || k.RPM != 30 || k.DailyRequests != 500 {
		t.Fatalf("key = %+v", k)
	}
	if strings.Join(k.Scope, ",") != "local,admin" {
		t.Fatalf("scope = %v", k.Scope)
	}
}

func TestKeysAddReplacesTheSameName(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	if code, _, stderr := run("keys", "add", "-name", "laptop", "-env", "OLD_TOKEN", "-config", cfgPath); code != exitOK {
		t.Fatalf("first add: %s", stderr)
	}
	if code, _, stderr := run("keys", "add", "-name", "laptop", "-env", "NEW_TOKEN", "-config", cfgPath); code != exitOK {
		t.Fatalf("second add: %s", stderr)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Keys) != 1 || cfg.Keys[0].TokenEnv != "NEW_TOKEN" {
		t.Fatalf("keys = %+v", cfg.Keys)
	}
}

func TestKeysAddNeedsNameAndEnv(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, _, _ := run("keys", "add", "-name", "laptop", "-config", cfgPath)
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
}

func TestKeysAddSaysRestartWhenTheHubRuns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	bind := strings.TrimPrefix(srv.URL, "http://")
	cfgPath := writeCfg(t, fmt.Sprintf(`{"bind":%q,"ollama":[{"name":"local"}]}`, bind))

	code, out, stderr := run("keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if v := decode(t, out); v["restart_required"] != true {
		t.Fatalf("a key added to a running hub must say it needs a restart: %s", out)
	}
}

func TestKeysListAnswersWithAList(t *testing.T) {
	cfgPath := writeCfg(t, `{"bind":"127.0.0.1:1","ollama":[{"name":"local"}],
		"keys":[{"name":"laptop","token_env":"LAPTOP_TOKEN","scope":["local"],"rpm":10}]}`)
	code, out, stderr := run("keys", "list", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	keys, ok := v["keys"].([]any)
	if !ok || len(keys) != 1 {
		t.Fatalf("keys = %v", v["keys"])
	}
	k := keys[0].(map[string]any)
	if _, ok := k["scope"].([]any); !ok {
		t.Fatalf("scope is not a list: %v", k["scope"])
	}
	if code, text, _ := run("keys", "list", "-config", cfgPath); code != exitOK || !strings.Contains(text, "laptop  env=LAPTOP_TOKEN  scope=local  rpm=10") {
		t.Fatalf("text listing = %q", text)
	}
}

func TestKeysRemoveRefusesAnUnknownName(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, _ := run("keys", "rm", "-name", "laptop", "-config", cfgPath, "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "no_such_key" {
		t.Fatalf("answer = %s", out)
	}
}

func TestRoutesAddListRemove(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, stderr := run("routes", "add", "-model", "qwen3-14b",
		"-chain", "gpu:qwen3-14b-q4,desk:qwen3-14b-q4,claude:claude-sonnet-4-5",
		"-on", "start_failed,http_error", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["applied"] != "file" || v["model"] != "qwen3-14b" {
		t.Fatalf("answer = %s", out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 1 || len(cfg.Routes[0].Chain) != 3 || len(cfg.Routes[0].On) != 2 {
		t.Fatalf("routes = %+v", cfg.Routes)
	}

	code, out, _ = run("routes", "list", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("list exit %d", code)
	}
	list := decode(t, out)["routes"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["model"] != "qwen3-14b" {
		t.Fatalf("routes = %v", list)
	}

	code, _, stderr = run("routes", "rm", "-model", "qwen3-14b", "-config", cfgPath)
	if code != exitOK {
		t.Fatalf("rm exit %d: %s", code, stderr)
	}
	cfg, err = config.Load(cfgPath)
	if err != nil || len(cfg.Routes) != 0 {
		t.Fatalf("routes after rm = %+v, %v", cfg, err)
	}
}

func TestRoutesAddReplacesTheSameModel(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	if code, _, stderr := run("routes", "add", "-model", "m", "-chain", "a", "-config", cfgPath); code != exitOK {
		t.Fatalf("%s", stderr)
	}
	if code, _, stderr := run("routes", "add", "-model", "m", "-chain", "a,b", "-config", cfgPath); code != exitOK {
		t.Fatalf("%s", stderr)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 1 || len(cfg.Routes[0].Chain) != 2 {
		t.Fatalf("routes = %+v", cfg.Routes)
	}
}

func TestRoutesAddRefusesAnUnknownTrigger(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, _ := run("routes", "add", "-model", "m", "-chain", "a", "-on", "timeout", "-config", cfgPath, "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "invalid_config" {
		t.Fatalf("answer = %s", out)
	}
}

func TestRoutesAddRefusesAnEmptyChainEntry(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, _, _ := run("routes", "add", "-model", "m", "-chain", "a,,b", "-config", cfgPath)
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
}

func TestRoutesRemoveRefusesAnUnknownModel(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, _ := run("routes", "rm", "-model", "nope", "-config", cfgPath, "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "no_such_route" {
		t.Fatalf("answer = %s", out)
	}
}
