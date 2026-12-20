package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSaveWritesWhatLoadReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.json")
	cfg := &Config{
		Ollama: []OllamaSpec{{Name: "local"}},
		Keys:   []KeySpec{{Name: "boss", TokenEnv: "BOSS_TOKEN", Scope: []string{"admin"}}},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("the file Save wrote does not load: %v", err)
	}
	if got.Bind != DefaultBind {
		t.Fatalf("bind = %q, want the default %q", got.Bind, DefaultBind)
	}
	if len(got.Ollama) != 1 || got.Ollama[0].BaseURL != "http://127.0.0.1:11434" {
		t.Fatalf("ollama = %+v, want the default base_url kept", got.Ollama)
	}
	if len(got.Keys) != 1 || got.Keys[0].TokenEnv != "BOSS_TOKEN" {
		t.Fatalf("keys = %+v, want the entry back unchanged", got.Keys)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("left %v behind, want only hub.json: a temp file would confuse the next start", names)
	}
}

func TestNormalizeIsWhatLoadApplies(t *testing.T) {
	cfg := &Config{LlamaCPP: []LlamaCPPSpec{{
		Name:   "gpu",
		Binary: "llama-server",
		Models: []LlamaModel{{ID: "m1", Path: "m1.gguf", Port: 18080}},
	}}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if cfg.LlamaCPP[0].Idle() != DefaultIdleTimeout || cfg.LlamaCPP[0].Start() != DefaultStartTimeout {
		t.Fatalf("defaults not applied: idle=%s start=%s", cfg.LlamaCPP[0].Idle(), cfg.LlamaCPP[0].Start())
	}
}

func TestSaveLoadRoundTripRichConfig(t *testing.T) {
	two := 2
	orig := &Config{
		Bind:           "0.0.0.0:11435",
		TokenEnv:       "CUSTOM_TOKEN",
		TLSCert:        "cert.pem",
		TLSKey:         "key.pem",
		AllowPlaintext: true,
		Ollama: []OllamaSpec{{
			Name:             "local",
			BaseURL:          "http://127.0.0.1:11434/",
			Prefix:           "loc:",
			ConcurrencyLimit: 3,
		}},
		LlamaCPP: []LlamaCPPSpec{{
			Name:             "gpu",
			Binary:           "llama-server",
			IdleTimeout:      "20m",
			StartTimeout:     "3m",
			BudgetMB:         24000,
			ConcurrencyLimit: 4,
			Prefix:           "gpu:",
			Models: []LlamaModel{{
				ID:               "qwen3-14b-q4",
				Path:             "/models/qwen3-14b-q4_k_m.gguf",
				Port:             18080,
				Ctx:              16384,
				NGL:              99,
				RAMMB:            12000,
				Args:             []string{"--flash-attn", "--no-mmap"},
				Kind:             KindChat,
				Env:              map[string]string{"CUDA_VISIBLE_DEVICES": "0", "LLAMA_CACHE": "/cache"},
				CheckPath:        "/ready",
				ConcurrencyLimit: &two,
				Aliases:          []string{"qwen", "fast"},
				Hidden:           true,
				UseModelName:     "qwen3-14b",
				Filters: &Filters{
					StripParams: []string{"temperature", "stop.0"},
					SetParams: map[string]json.RawMessage{
						"top_p": json.RawMessage(`0.9`),
						"seed?": json.RawMessage(`7`),
					},
				},
				Capabilities: []string{CapChat, CapVision},
				IdleTimeout:  "90s",
				StartTimeout: "5m",
				Protect:      true,
				Metadata:     map[string]string{"quant": "Q4_K_M", "note": "vision model"},
			}},
		}},
		Nodes: []NodeSpec{{
			Name:    "desk",
			BaseURL: "http://10.0.0.2:11435/",
			KeyEnv:  "DESK_TOKEN",
			Prefix:  "desk:",
		}},
		Anthropic: []AnthropicSpec{{
			Name:      "claude",
			BaseURL:   "https://api.anthropic.com/",
			KeyEnv:    "ANTHROPIC_API_KEY",
			Prefix:    "claude:",
			Version:   "2023-06-01",
			MaxTokens: 4096,
			Models:    []string{"claude-sonnet-4-5"},
		}},
		Google: []GoogleSpec{{
			Name:      "gemini",
			BaseURL:   "https://generativelanguage.googleapis.com/",
			KeyEnv:    "GEMINI_API_KEY",
			Prefix:    "gemini:",
			MaxTokens: 2048,
			Models:    []string{"gemini-2.5-pro"},
		}},
		Routes: []Route{{
			Model: "qwen3-14b",
			Chain: []string{"gpu:qwen3-14b-q4", "desk:qwen3-14b-q4"},
			On:    []string{"start_failed", "http_error"},
		}},
		Keys: []KeySpec{{
			Name:          "laptop",
			TokenEnv:      "LAPTOP_TOKEN",
			Scope:         []string{"local", "model:qwen*"},
			RPM:           30,
			DailyRequests: 500,
		}},
		Selectors: map[string]Selector{
			"quick": {Strategy: SelectorPin, Targets: []string{"qwen", "qwen3-14b-q4"}},
		},
	}
	if err := orig.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := Save(path, orig); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}

	if got.Bind != orig.Bind || got.TokenEnv != orig.TokenEnv ||
		got.TLSCert != orig.TLSCert || got.TLSKey != orig.TLSKey ||
		got.AllowPlaintext != orig.AllowPlaintext {
		t.Fatalf("top-level fields lost: bind=%q token_env=%q tls_cert=%q tls_key=%q allow_plaintext=%v",
			got.Bind, got.TokenEnv, got.TLSCert, got.TLSKey, got.AllowPlaintext)
	}
	if !reflect.DeepEqual(got.Selectors, orig.Selectors) {
		t.Errorf("selectors = %+v, want %+v", got.Selectors, orig.Selectors)
	}
	if !reflect.DeepEqual(got.Routes, orig.Routes) {
		t.Errorf("routes = %+v, want %+v", got.Routes, orig.Routes)
	}
	if !reflect.DeepEqual(got.Ollama, orig.Ollama) {
		t.Errorf("ollama = %+v, want %+v", got.Ollama, orig.Ollama)
	}
	if !reflect.DeepEqual(got.Nodes, orig.Nodes) {
		t.Errorf("nodes = %+v, want %+v", got.Nodes, orig.Nodes)
	}
	if !reflect.DeepEqual(got.Anthropic, orig.Anthropic) {
		t.Errorf("anthropic = %+v, want %+v", got.Anthropic, orig.Anthropic)
	}
	if !reflect.DeepEqual(got.Google, orig.Google) {
		t.Errorf("google = %+v, want %+v", got.Google, orig.Google)
	}

	if len(got.Keys) != 1 {
		t.Fatalf("keys = %+v, want 1", got.Keys)
	}
	gk := got.Keys[0]
	if gk.Name != "laptop" || gk.TokenEnv != "LAPTOP_TOKEN" || gk.RPM != 30 || gk.DailyRequests != 500 ||
		!reflect.DeepEqual(gk.Scope, []string{"local", "model:qwen*"}) {
		t.Errorf("key = %+v", gk)
	}
	if len(gk.Models()) != 1 || gk.Models()[0].String() != "model:qwen*" || !gk.Models()[0].Match("qwen3-14b") {
		t.Errorf("key models = %v", gk.Models())
	}

	if len(got.LlamaCPP) != 1 {
		t.Fatalf("llamacpp = %+v, want 1", got.LlamaCPP)
	}
	gl := got.LlamaCPP[0]
	if gl.Name != "gpu" || gl.Binary != "llama-server" || gl.IdleTimeout != "20m" || gl.StartTimeout != "3m" ||
		gl.BudgetMB != 24000 || gl.ConcurrencyLimit != 4 || gl.Prefix != "gpu:" ||
		gl.Idle() != 20*time.Minute || gl.Start() != 3*time.Minute {
		t.Errorf("llamacpp backend = %+v (idle=%s start=%s)", gl, gl.Idle(), gl.Start())
	}
	if len(gl.Models) != 1 {
		t.Fatalf("models = %+v, want 1", gl.Models)
	}
	m := gl.Models[0]
	if m.ID != "qwen3-14b-q4" || m.Path != "/models/qwen3-14b-q4_k_m.gguf" || m.Port != 18080 ||
		m.Ctx != 16384 || m.NGL != 99 || m.RAMMB != 12000 || m.Kind != KindChat ||
		m.CheckPath != "/ready" || !m.Hidden || m.UseModelName != "qwen3-14b" ||
		!m.Protect || m.IdleTimeout != "90s" || m.StartTimeout != "5m" {
		t.Errorf("model = %+v", m)
	}
	if !reflect.DeepEqual(m.Args, []string{"--flash-attn", "--no-mmap"}) ||
		!reflect.DeepEqual(m.Env, map[string]string{"CUDA_VISIBLE_DEVICES": "0", "LLAMA_CACHE": "/cache"}) ||
		!reflect.DeepEqual(m.Aliases, []string{"qwen", "fast"}) ||
		!reflect.DeepEqual(m.Capabilities, []string{CapChat, CapVision}) ||
		!reflect.DeepEqual(m.Metadata, map[string]string{"quant": "Q4_K_M", "note": "vision model"}) {
		t.Errorf("model collections lost: args=%v env=%v aliases=%v caps=%v meta=%v",
			m.Args, m.Env, m.Aliases, m.Capabilities, m.Metadata)
	}
	if m.ConcurrencyLimit == nil || *m.ConcurrencyLimit != 2 {
		t.Errorf("model concurrency_limit = %v, want 2", m.ConcurrencyLimit)
	}
	if m.IdleFor(time.Hour) != 90*time.Second || m.StartFor(time.Hour) != 5*time.Minute {
		t.Errorf("model timeouts = %s / %s", m.IdleFor(time.Hour), m.StartFor(time.Hour))
	}
	strip, set := m.FilterSpec()
	if !reflect.DeepEqual(strip, []string{"temperature", "stop.0"}) ||
		len(set) != 2 || string(set["top_p"]) != "0.9" || string(set["seed?"]) != "7" {
		t.Errorf("filters = %v %v", strip, set)
	}
	for _, alias := range []string{"qwen", "fast"} {
		if target, ok := got.AliasOf(alias); !ok || target != "qwen3-14b-q4" {
			t.Errorf("AliasOf(%q) = %q, %v", alias, target, ok)
		}
	}
}

func TestSaveMissingParentDirectoryLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "missing", "hub.json")
	cfg := &Config{Ollama: []OllamaSpec{{Name: "local"}}}
	if err := Save(target, cfg); err == nil {
		t.Fatal("Save into a missing directory returned nil")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target stat = %v, want not exist", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("Save left %v behind; no .hub-*.json temp should exist", names)
	}
}
