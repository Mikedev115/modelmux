package config

import (
	"os"
	"path/filepath"
	"testing"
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
