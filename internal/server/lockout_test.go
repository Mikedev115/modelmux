package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func adminHashKey(token string) config.KeySpec {
	return config.KeySpec{Name: "root", TokenHash: SHA256Hex(token), KeyPrefix: "mmx_live_x", Scope: []string{"local", "admin"}}
}

func TestWritesThatWouldLockTheOperatorOutAreRefused(t *testing.T) {
	cases := []struct {
		name               string
		seed               func(*config.Config)
		token              string
		method, path, body string
	}{
		{"first key without admin", nil, "", "POST", "/hub/v1/keys/generate", `{"name":"laptop","scope":["local"]}`},
		{"first environment key without admin", nil, "", "POST", "/hub/v1/keys", `{"name":"laptop","token_env":"LAPTOP_TOKEN","scope":["local"]}`},
		{"api_key mode with no keys", nil, "", "POST", "/hub/v1/auth-mode", `{"auth_mode":"api_key"}`},
		{"settings with api_key and no keys", nil, "", "POST", "/hub/v1/settings", `{"bind":"127.0.0.1:11435","token_env":"MODELMUX_TOKEN","auth_mode":"api_key"}`},
		{"revoke the only admin", func(c *config.Config) { c.Keys = []config.KeySpec{adminHashKey("tok")} }, "tok", "POST", "/hub/v1/keys/root/revoke", `{"revoked":true}`},
		{"delete the only admin in api_key mode", func(c *config.Config) {
			c.AuthMode = config.AuthModeAPIKey
			c.Keys = []config.KeySpec{adminHashKey("tok")}
		}, "tok", "DELETE", "/hub/v1/keys/root", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := modelSettingsConfig(t)
			if tc.seed != nil {
				tc.seed(cfg)
			}
			path := writeConfig(t, cfg)
			s := hubServer(t, path, cfg, nil)
			before, _ := os.ReadFile(path)
			rec := doFrom(t, s, tc.method, tc.path, tc.token, tc.body, loopbackAddr)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"no_admin_key"`) {
				t.Fatalf("got %d %s, want 409 no_admin_key", rec.Code, rec.Body)
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Fatal("the refused write reached hub.json")
			}
			if rec := doFrom(t, s, "GET", "/hub/v1/config", tc.token, "", loopbackAddr); rec.Code != http.StatusOK {
				t.Fatalf("the operator lost the hub anyway: %d", rec.Code)
			}
		})
	}
}

// The way in: an admin key first, then client keys without admin, then
// enforcement — and the operator can manage the hub after every step.
func TestAdminKeyFirstThenClientKeys(t *testing.T) {
	cfg := modelSettingsConfig(t)
	s := hubServer(t, writeConfig(t, cfg), cfg, nil)
	rec := doFrom(t, s, "POST", "/hub/v1/keys/generate", "", `{"name":"root","scope":["local","admin"]}`, loopbackAddr)
	var gen struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gen); err != nil || gen.Key == "" {
		t.Fatalf("generate: %d %s", rec.Code, rec.Body)
	}
	for _, step := range []struct{ path, body string }{
		{"/hub/v1/keys/generate", `{"name":"laptop","scope":["local"]}`},
		{"/hub/v1/auth-mode", `{"auth_mode":"api_key"}`},
		{"/hub/v1/keys/laptop/revoke", `{"revoked":true}`},
	} {
		if rec := doFrom(t, s, "POST", step.path, gen.Key, step.body, loopbackAddr); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", step.path, rec.Code, rec.Body)
		}
	}
}

// auth_mode "none" ignores keys, so a client key there locks nobody out.
func TestClientKeyIsAllowedWhileAuthIsExplicitlyOff(t *testing.T) {
	cfg := modelSettingsConfig(t)
	cfg.AuthMode = config.AuthModeNone
	s := hubServer(t, writeConfig(t, cfg), cfg, nil)
	if rec := doFrom(t, s, "POST", "/hub/v1/keys/generate", "", `{"name":"laptop","scope":["local"]}`, loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	if rec := doFrom(t, s, "GET", "/hub/v1/config", "", "", loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("config after: %d", rec.Code)
	}
}
