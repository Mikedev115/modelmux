package config

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestOpenAINormalizeValid(t *testing.T) {
	c, err := Load(write(t, `{"openai":[{"name":"magnitude","base_url":"http://127.0.0.1:10100/inference/v1/","key_env":"MAG_KEY","prefix":"mag:","remote":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.OpenAI) != 1 {
		t.Fatalf("openai = %+v, want one entry", c.OpenAI)
	}
	o := c.OpenAI[0]
	if o.Name != "magnitude" || o.BaseURL != "http://127.0.0.1:10100/inference/v1" ||
		o.KeyEnv != "MAG_KEY" || o.Prefix != "mag:" || !o.Remote {
		t.Fatalf("openai entry = %+v, want base_url trailing slash trimmed and fields kept", o)
	}

	// key_env is optional: a local server that accepts requests without a key
	// needs only a name and a base_url.
	local, err := Load(write(t, `{"openai":[{"name":"lmstudio","base_url":"http://127.0.0.1:1234/v1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if local.OpenAI[0].KeyEnv != "" || local.OpenAI[0].Remote {
		t.Fatalf("openai entry = %+v, want empty key_env and local", local.OpenAI[0])
	}
}

func TestOpenAINormalizeRefusals(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{
			"empty base_url",
			`{"openai":[{"name":"mag"}]}`,
			`openai "mag": base_url is empty`,
		},
		{
			"base_url without scheme",
			`{"openai":[{"name":"mag","base_url":"127.0.0.1:10100/v1"}]}`,
			`openai "mag": base_url "127.0.0.1:10100/v1" is not an http(s) URL`,
		},
		{
			"non-http scheme",
			`{"openai":[{"name":"mag","base_url":"ftp://127.0.0.1:10100/v1"}]}`,
			`openai "mag": base_url "ftp://127.0.0.1:10100/v1" is not an http(s) URL`,
		},
		{
			"bad key_env",
			`{"openai":[{"name":"mag","base_url":"http://127.0.0.1:10100/v1","key_env":"bad-name"}]}`,
			`openai "mag": key_env "bad-name" must match`,
		},
		{
			"empty name",
			`{"openai":[{"base_url":"http://127.0.0.1:10100/v1"}]}`,
			"openai entry needs a name",
		},
		{
			"name shared with ollama",
			`{"ollama":[{"name":"local"}],"openai":[{"name":"local","base_url":"http://127.0.0.1:10100/v1"}]}`,
			`backend name "local" is used by both ollama and openai`,
		},
		{
			"prefix shared with ollama",
			`{"ollama":[{"name":"local","prefix":"x:"}],"openai":[{"name":"mag","base_url":"http://127.0.0.1:10100/v1","prefix":"x:"}]}`,
			`prefix "x:" is used by both`,
		},
		{
			"bad prefix",
			`{"openai":[{"name":"mag","base_url":"http://127.0.0.1:10100/v1","prefix":"nocolon"}]}`,
			`openai "mag": prefix "nocolon" must look like`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(write(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestOpenAIRemotePrefixWarnsOnRoute(t *testing.T) {
	c, err := Load(write(t, `{"openai":[{"name":"cloud","base_url":"https://example.test/v1","prefix":"oi:","remote":true}],"routes":[{"model":"m","chain":["oi:model"],"on":["http_error"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range c.Warnings() {
		if strings.Contains(w, "may send a request off this machine") && strings.Contains(w, `"oi:model"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %v, want one naming the remote openai route candidate", c.Warnings())
	}

	local, err := Load(write(t, `{"openai":[{"name":"mag","base_url":"http://127.0.0.1:10100/v1","prefix":"oi:"}],"routes":[{"model":"m","chain":["oi:model"],"on":["http_error"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range local.Warnings() {
		if strings.Contains(w, "may send a request off this machine") {
			t.Fatalf("warnings = %v, want none for a local openai backend", local.Warnings())
		}
	}
}

func TestUpsertAndRemoveOpenAI(t *testing.T) {
	c := starter()
	if err := c.UpsertBackend("openai", json.RawMessage(`{"name":"magnitude","base_url":"http://127.0.0.1:10100/inference/v1"}`)); err != nil {
		t.Fatal(err)
	}
	if c.BackendCount() != 2 {
		t.Fatalf("BackendCount = %d, want 2", c.BackendCount())
	}
	entries := c.Entries()
	found := false
	for _, e := range entries {
		if e.Kind != "openai" {
			continue
		}
		found = true
		var spec OpenAISpec
		if err := json.Unmarshal(e.Spec, &spec); err != nil {
			t.Fatal(err)
		}
		if spec.Name != "magnitude" || spec.BaseURL != "http://127.0.0.1:10100/inference/v1" {
			t.Fatalf("openai entry spec = %+v, want the added entry", spec)
		}
	}
	if !found {
		t.Fatalf("entries = %+v, want an openai entry", entries)
	}

	// Same name replaces; a new name appends.
	if err := c.UpsertBackend("openai", json.RawMessage(`{"name":"magnitude","base_url":"http://127.0.0.1:10101/v1","prefix":"mag:"}`)); err != nil {
		t.Fatal(err)
	}
	if len(c.OpenAI) != 1 || c.OpenAI[0].BaseURL != "http://127.0.0.1:10101/v1" || c.OpenAI[0].Prefix != "mag:" {
		t.Fatalf("openai = %+v, want the entry replaced", c.OpenAI)
	}
	if err := c.UpsertBackend("openai", json.RawMessage(`{"name":"lmstudio","base_url":"http://127.0.0.1:1234/v1"}`)); err != nil {
		t.Fatal(err)
	}
	if len(c.OpenAI) != 2 || c.BackendCount() != 3 {
		t.Fatalf("openai = %+v, BackendCount = %d, want two entries and count 3", c.OpenAI, c.BackendCount())
	}

	if err := c.RemoveBackend("openai", "magnitude"); err != nil {
		t.Fatal(err)
	}
	if len(c.OpenAI) != 1 || c.OpenAI[0].Name != "lmstudio" {
		t.Fatalf("openai = %+v, want only lmstudio left", c.OpenAI)
	}
	if err := c.RemoveBackend("openai", "magnitude"); !errors.Is(err, ErrNoSuchBackend) {
		t.Fatalf("remove missing err = %v, want ErrNoSuchBackend", err)
	}

	if err := c.UpsertBackend("openai", json.RawMessage(`{"name":`)); err == nil || !strings.Contains(err.Error(), "openai") {
		t.Fatalf("broken spec err = %v, want the openai decode failure", err)
	}

	only := &Config{OpenAI: []OpenAISpec{{Name: "magnitude", BaseURL: "http://127.0.0.1:10100/inference/v1"}}}
	if err := only.RemoveBackend("openai", "magnitude"); !errors.Is(err, ErrLastBackend) {
		t.Fatalf("remove last err = %v, want ErrLastBackend", err)
	}
}
