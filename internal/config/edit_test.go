package config

import (
	"encoding/json"
	"errors"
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
