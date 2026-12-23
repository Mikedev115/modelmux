package config

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func starter() *Config {
	return &Config{Ollama: []OllamaSpec{{Name: "local"}}}
}

func TestUpsertBackendReplacesTheSameName(t *testing.T) {
	c := starter()
	spec := json.RawMessage(`{"name":"local","base_url":"http://10.0.0.5:11434"}`)
	if err := c.UpsertBackend("ollama", spec); err != nil {
		t.Fatal(err)
	}
	if len(c.Ollama) != 1 {
		t.Fatalf("want one ollama entry, got %d", len(c.Ollama))
	}
	if c.Ollama[0].BaseURL != "http://10.0.0.5:11434" {
		t.Fatalf("entry was not replaced: %+v", c.Ollama[0])
	}
}

func TestUpsertBackendAppendsAnUnknownName(t *testing.T) {
	c := starter()
	spec := json.RawMessage(`{"name":"desk","base_url":"http://10.0.0.5:11434"}`)
	if err := c.UpsertBackend("ollama", spec); err != nil {
		t.Fatal(err)
	}
	if len(c.Ollama) != 2 {
		t.Fatalf("want two entries, got %d", len(c.Ollama))
	}
}

func TestUpsertBackendRefusesAnUnknownKind(t *testing.T) {
	err := starter().UpsertBackend("lmstudio", json.RawMessage(`{"name":"x"}`))
	if err == nil {
		t.Fatal("want a refusal for an unknown kind")
	}
}

func TestUpsertBackendRefusesABrokenSpec(t *testing.T) {
	err := starter().UpsertBackend("ollama", json.RawMessage(`{"name":`))
	if err == nil {
		t.Fatal("want a refusal for JSON that does not decode")
	}
}

func TestRemoveBackendRefusesTheLastOne(t *testing.T) {
	err := starter().RemoveBackend("ollama", "local")
	if !errors.Is(err, ErrLastBackend) {
		t.Fatalf("want ErrLastBackend, got %v", err)
	}
}

func TestRemoveBackendRefusesAnUnknownEntry(t *testing.T) {
	err := starter().RemoveBackend("node", "desk")
	if !errors.Is(err, ErrNoSuchBackend) {
		t.Fatalf("want ErrNoSuchBackend, got %v", err)
	}
}

func TestRemoveBackendDropsOnlyThatEntry(t *testing.T) {
	c := starter()
	c.LlamaCPP = []LlamaCPPSpec{{Name: "gpu", Binary: "llama-server", Models: []LlamaModel{{ID: "m", Path: "m.gguf", Port: 18080}}}}
	if err := c.RemoveBackend("ollama", "local"); err != nil {
		t.Fatal(err)
	}
	if len(c.Ollama) != 0 || len(c.LlamaCPP) != 1 {
		t.Fatalf("want the ollama entry gone and llamacpp kept, got %+v", c)
	}
}

func TestUpsertKeyReplacesTheSameName(t *testing.T) {
	c := starter()
	c.UpsertKey(KeySpec{Name: "laptop", TokenEnv: "LAPTOP"})
	c.UpsertKey(KeySpec{Name: "laptop", TokenEnv: "LAPTOP2", RPM: 5})
	if len(c.Keys) != 1 {
		t.Fatalf("want one key, got %d", len(c.Keys))
	}
	if c.Keys[0].TokenEnv != "LAPTOP2" || c.Keys[0].RPM != 5 {
		t.Fatalf("key was not replaced: %+v", c.Keys[0])
	}
}

func TestRemoveKeyRefusesAnUnknownName(t *testing.T) {
	err := starter().RemoveKey("laptop")
	if !errors.Is(err, ErrNoSuchKey) {
		t.Fatalf("want ErrNoSuchKey, got %v", err)
	}
}

func TestRemoveKeyDropsTheEntry(t *testing.T) {
	c := starter()
	c.Keys = []KeySpec{{Name: "laptop", TokenEnv: "LAPTOP"}}
	if err := c.RemoveKey("laptop"); err != nil {
		t.Fatal(err)
	}
	if len(c.Keys) != 0 {
		t.Fatalf("want no keys, got %d", len(c.Keys))
	}
}

func TestUpsertRouteReplacesTheSameModel(t *testing.T) {
	c := starter()
	c.UpsertRoute(Route{Model: "qwen", Chain: []string{"a"}})
	c.UpsertRoute(Route{Model: "qwen", Chain: []string{"a", "b"}})
	if len(c.Routes) != 1 {
		t.Fatalf("want one route, got %d", len(c.Routes))
	}
	if len(c.Routes[0].Chain) != 2 {
		t.Fatalf("route was not replaced: %+v", c.Routes[0])
	}
}

func TestRemoveRouteRefusesAnUnknownModel(t *testing.T) {
	err := starter().RemoveRoute("qwen")
	if !errors.Is(err, ErrNoSuchRoute) {
		t.Fatalf("want ErrNoSuchRoute, got %v", err)
	}
}

// UpsertBackend only looks inside the list for its own kind. A name another
// kind already uses is appended and then refused by Normalize, not replaced:
// this pins the actual contract (internal/server/configapi.go:68-70 and
// docs/cli.md say "whatever its kind", which is not what the code does).
func TestUpsertBackendSameNameOtherKindRefusedByNormalize(t *testing.T) {
	c := starter()
	err := c.UpsertBackend("node", json.RawMessage(`{"name":"local","base_url":"http://10.0.0.2:11435"}`))
	if err != nil {
		t.Fatalf("UpsertBackend returned %v; it appends and leaves the clash to Normalize", err)
	}
	if len(c.Ollama) != 1 || len(c.Nodes) != 1 {
		t.Fatalf("after cross-kind upsert: ollama=%d nodes=%d, want 1 and 1", len(c.Ollama), len(c.Nodes))
	}
	err = c.Normalize()
	if err == nil || !strings.Contains(err.Error(), `backend name "local" is used by both ollama and node`) {
		t.Fatalf("Normalize err = %v, want the duplicate-name refusal", err)
	}
}

func TestRemoveBackendSentinels(t *testing.T) {
	cases := []struct {
		name        string
		cfg         *Config
		kind, entry string
		want        error
	}{
		{"unknown kind", starter(), "lmstudio", "x", ErrNoSuchBackend},
		{"unknown name", starter(), "node", "desk", ErrNoSuchBackend},
		{"last backend", starter(), "ollama", "local", ErrLastBackend},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.RemoveBackend(tc.kind, tc.entry); !errors.Is(err, tc.want) {
				t.Fatalf("RemoveBackend(%q, %q) = %v, want %v", tc.kind, tc.entry, err, tc.want)
			}
		})
	}
}

func TestRemoveKeyAndRouteSentinels(t *testing.T) {
	if err := starter().RemoveKey("missing"); !errors.Is(err, ErrNoSuchKey) {
		t.Fatalf("RemoveKey = %v, want ErrNoSuchKey", err)
	}
	if err := starter().RemoveRoute("missing"); !errors.Is(err, ErrNoSuchRoute) {
		t.Fatalf("RemoveRoute = %v, want ErrNoSuchRoute", err)
	}
	if err := starter().RemoveSelector("missing"); !errors.Is(err, ErrNoSuchSelector) {
		t.Fatalf("RemoveSelector = %v, want ErrNoSuchSelector", err)
	}
}

func TestUpsertSelectorReplacesTheSameName(t *testing.T) {
	c := starter()
	c.UpsertSelector("fast", Selector{Strategy: SelectorPin, Targets: []string{"m1"}})
	c.UpsertSelector("fast", Selector{Strategy: SelectorWarm, Targets: []string{"m1", "m2"}})
	if len(c.Selectors) != 1 {
		t.Fatalf("want one selector, got %d", len(c.Selectors))
	}
	got := c.Selectors["fast"]
	if got.Strategy != SelectorWarm || len(got.Targets) != 2 {
		t.Fatalf("selector was not replaced: %+v", got)
	}
}

func TestRemoveSelectorDropsTheEntry(t *testing.T) {
	c := starter()
	c.Selectors = map[string]Selector{"fast": {Strategy: SelectorPin, Targets: []string{"m1"}}}
	if err := c.RemoveSelector("fast"); err != nil {
		t.Fatal(err)
	}
	if len(c.Selectors) != 0 {
		t.Fatalf("want no selectors, got %d", len(c.Selectors))
	}
}

// A failed Normalize runs a map of aliases locally and only assigns it once
// the whole file passed; AliasOf must not see a half-built map.
func TestNormalizeFailureLeavesAliasOfUntouched(t *testing.T) {
	t.Run("fresh config has no aliases after refusal", func(t *testing.T) {
		c := &Config{
			LlamaCPP: []LlamaCPPSpec{{
				Name:   "gpu",
				Binary: "b",
				Models: []LlamaModel{{ID: "m1", Path: "a.gguf", Port: 18080, Aliases: []string{"qwen"}}},
			}},
			Routes: []Route{{Model: "r", Chain: []string{"m1"}, On: []string{"timeout"}}},
		}
		err := c.Normalize()
		if err == nil || !strings.Contains(err.Error(), "not a trigger") {
			t.Fatalf("Normalize err = %v, want an invalid trigger refusal after the aliases were read", err)
		}
		if target, ok := c.AliasOf("qwen"); ok {
			t.Fatalf("AliasOf(qwen) = %q, true after a refused Normalize; want false", target)
		}
	})

	t.Run("previous map stays, new alias not added", func(t *testing.T) {
		c, err := Load(write(t, `{"llamacpp":[{"name":"gpu","binary":"b","models":[`+
			`{"id":"m1","path":"a.gguf","port":18080,"aliases":["qwen"]}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		c.LlamaCPP[0].Models[0].Aliases = []string{"qwen", "fresh"}
		c.Routes = []Route{{Model: "r", Chain: []string{"m1"}, On: []string{"timeout"}}}
		if err := c.Normalize(); err == nil || !strings.Contains(err.Error(), "not a trigger") {
			t.Fatalf("Normalize err = %v, want an invalid trigger refusal", err)
		}
		if target, ok := c.AliasOf("qwen"); !ok || target != "m1" {
			t.Fatalf("AliasOf(qwen) = %q, %v; previous resolution should stay", target, ok)
		}
		if target, ok := c.AliasOf("fresh"); ok {
			t.Fatalf("AliasOf(fresh) = %q, true; refused Normalize leaked a half-built alias map", target)
		}
	})
}

func TestUpsertModelSettingKeepsPricingAndCache(t *testing.T) {
	c := starter()
	ms := ModelSetting{
		Pricing: &ModelPricing{InputPerMtok: 0.25, OutputPerMtok: 1},
		Cache:   &ModelCache{TTL: "2m", MaxEntries: 64, MaxBytes: 4096},
	}
	c.UpsertModelSetting("m", ms)
	got, ok := c.ModelSettings["m"]
	if !ok {
		t.Fatal("model setting was not stored")
	}
	if got.Pricing == nil || *got.Pricing != *ms.Pricing {
		t.Fatalf("pricing = %+v, want %+v", got.Pricing, ms.Pricing)
	}
	if got.Cache == nil || *got.Cache != *ms.Cache {
		t.Fatalf("cache = %+v, want %+v", got.Cache, ms.Cache)
	}
	c.UpsertModelSetting("m", ModelSetting{})
	if _, ok := c.ModelSettings["m"]; ok {
		t.Fatal("an empty setting should remove the entry")
	}
}

func TestUpsertKeyKeepsBudgets(t *testing.T) {
	c := starter()
	c.UpsertKey(KeySpec{Name: "laptop", TokenEnv: "LAPTOP", TPM: 1000, DailyTokens: 5000, MonthlyUSD: 9.5})
	if len(c.Keys) != 1 || c.Keys[0].TPM != 1000 || c.Keys[0].DailyTokens != 5000 || c.Keys[0].MonthlyUSD != 9.5 {
		t.Fatalf("key budgets lost: %+v", c.Keys)
	}
}
