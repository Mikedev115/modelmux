package cli

import (
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func TestKeysAddBudgetFlags(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, stderr := run("keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN",
		"-tpm", "120000", "-daily-tokens", "2500000", "-monthly-usd", "12.5",
		"-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["applied"] != "file" || v["name"] != "laptop" || v["env"] != "LAPTOP_TOKEN" {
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
	if k.TPM != 120000 || k.DailyTokens != 2500000 || k.MonthlyUSD != 12.5 {
		t.Fatalf("budgets = tpm %d daily_tokens %d monthly_usd %v", k.TPM, k.DailyTokens, k.MonthlyUSD)
	}
}

func TestKeysAddBudgetDefaultsAreZero(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	if code, _, stderr := run("keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", "-config", cfgPath); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	k := cfg.Keys[0]
	if k.TPM != 0 || k.DailyTokens != 0 || k.MonthlyUSD != 0 {
		t.Fatalf("budgets = tpm %d daily_tokens %d monthly_usd %v, want zero", k.TPM, k.DailyTokens, k.MonthlyUSD)
	}
}

func TestKeysAddRefusesBadBudgets(t *testing.T) {
	for _, tc := range []struct {
		name     string
		flag     string
		val      string
		want     string
		prefixed bool
	}{
		{"negative tpm", "-tpm", "-1", "-tpm must not be negative", true},
		{"negative daily tokens", "-daily-tokens", "-5", "-daily-tokens must not be negative", true},
		{"negative monthly usd", "-monthly-usd", "-0.01", "-monthly-usd must be a finite number, 0 or more", true},
		{"nan monthly usd", "-monthly-usd", "NaN", "-monthly-usd must be a finite number, 0 or more", true},
		{"inf monthly usd", "-monthly-usd", "Inf", "-monthly-usd must be a finite number, 0 or more", true},
		{"non-numeric tpm", "-tpm", "lots", "invalid value", false},
		{"non-numeric daily tokens", "-daily-tokens", "half", "invalid value", false},
		{"non-numeric monthly usd", "-monthly-usd", "cheap", "invalid value", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := writeCfg(t, oneBackend)
			code, out, stderr := run("keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", tc.flag, tc.val, "-config", cfgPath)
			if code == exitOK {
				t.Fatalf("exit 0, want a refusal")
			}
			if out != "" {
				t.Fatalf("text refusal wrote stdout: %q", out)
			}
			if tc.prefixed && !strings.Contains(stderr, "modelmux: "+tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr, "modelmux: "+tc.want)
			}
			if !tc.prefixed && !strings.Contains(stderr, tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr, tc.want)
			}
			cfg, err := config.Load(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Keys) != 0 {
				t.Fatalf("a refused add changed the config: %+v", cfg.Keys)
			}
		})
	}
}

func TestKeysAddRefusesBadBudgetInJSON(t *testing.T) {
	cfgPath := writeCfg(t, oneBackend)
	code, out, _ := run("keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", "-tpm", "-1", "-config", cfgPath, "-json")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
	if errorCode(t, out) != "usage" {
		t.Fatalf("answer = %s", out)
	}
}

func TestKeysListShowsBudgetsOnlyWhenSet(t *testing.T) {
	cfgPath := writeCfg(t, `{"bind":"127.0.0.1:1","ollama":[{"name":"local"}],
		"keys":[
			{"name":"capped","token_env":"CAPPED_TOKEN","scope":["local"],"rpm":10,"daily_requests":20,"tpm":120000,"daily_tokens":2500000,"monthly_usd":12.5},
			{"name":"plain","token_env":"PLAIN_TOKEN","scope":["local"]}
		]}`)
	code, text, stderr := run("keys", "list", "-config", cfgPath)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %q", lines)
	}
	if lines[0] != "capped  env=CAPPED_TOKEN  scope=local  rpm=10  daily=20  tpm=120000  daily_tokens=2500000  monthly_usd=12.5" {
		t.Fatalf("capped line = %q", lines[0])
	}
	if lines[1] != "plain  env=PLAIN_TOKEN  scope=local" {
		t.Fatalf("plain line = %q", lines[1])
	}

	code, out, stderr := run("keys", "list", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("json exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["ok"] != true {
		t.Fatalf("answer = %s", out)
	}
	keys := v["keys"].([]any)
	if len(keys) != 2 {
		t.Fatalf("keys = %v", keys)
	}
	capped := keys[0].(map[string]any)
	if capped["tpm"] != float64(120000) || capped["daily_tokens"] != float64(2500000) || capped["monthly_usd"] != float64(12.5) {
		t.Fatalf("capped JSON = %v", capped)
	}
	plain := keys[1].(map[string]any)
	for _, field := range []string{"tpm", "daily_tokens", "monthly_usd"} {
		if _, ok := plain[field]; ok {
			t.Errorf("zero %s was written into the plain key: %v", field, plain)
		}
	}
}
