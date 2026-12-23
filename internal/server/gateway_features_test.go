package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

func TestModelSettingsLiveDisableAliasAndDefaults(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	var lastBody string
	fb := &fakeBackend{
		name:   "gpu",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "gpu", Capabilities: []string{"chat"}}},
		open: func(ctx context.Context, id string, body []byte) (*http.Response, error) {
			lastBody = string(body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}]}`)),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig(path, cfg)

	// 1. Save model setting: disable + alias + default temperature/max_tokens + limits
	saveBody := `{"enabled":false,"aliases":["fast-m1"],"max_context":16384,"temperature":0.3,"max_tokens":512,"priority":5,"limit":{"rpm":10}}`
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/settings", "", saveBody, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("save model settings: %d %s", rec.Code, rec.Body)
	}
	// Restore fake backend because saveConfig rebuilt backends from hub.json.
	s.mu.Lock()
	s.backends = []backend.Backend{fb}
	s.mu.Unlock()

	// Disabled model is hidden from /v1/models and refused by chat + messages.
	rec = doFrom(t, s, http.MethodGet, "/v1/models", "", "", loopbackAddr)
	if strings.Contains(rec.Body.String(), `"m1"`) {
		t.Fatalf("disabled model still listed in /v1/models: %s", rec.Body)
	}
	rec = doFrom(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`, loopbackAddr)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "model_disabled") {
		t.Fatalf("disabled model chat got %d %s, want 403 model_disabled", rec.Code, rec.Body)
	}
	rec = doFrom(t, s, http.MethodPost, "/v1/messages", "", `{"model":"m1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`, loopbackAddr)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled model anthropic got %d %s, want 403", rec.Code, rec.Body)
	}

	// 2. Re-enable model and verify alias + default parameter injection.
	rec = doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/settings", "", `{"enabled":true,"aliases":["fast-m1"],"temperature":0.3,"max_tokens":512}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable: %d %s", rec.Code, rec.Body)
	}
	s.mu.Lock()
	s.backends = []backend.Backend{fb}
	s.mu.Unlock()

	rec = doFrom(t, s, http.MethodGet, "/v1/models", "", "", loopbackAddr)
	if !strings.Contains(rec.Body.String(), `"fast-m1"`) {
		t.Fatalf("alias missing from /v1/models: %s", rec.Body)
	}

	rec = doFrom(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast-m1","messages":[{"role":"user","content":"hi"}]}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("alias chat got %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(lastBody, `"temperature":0.3`) || !strings.Contains(lastBody, `"max_tokens":512`) {
		t.Fatalf("default params not injected: %s", lastBody)
	}

	// 3. Reset model settings.
	rec = doFrom(t, s, http.MethodDelete, "/hub/v1/models/m1/settings", "", "", loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset settings: %d %s", rec.Code, rec.Body)
	}
}

func TestGeneratedKeysLiveActivationRevokeAndAuthMode(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	// Generate key from loopback admin.
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/keys/generate", "", `{"name":"laptop-gen","scope":["local","admin"],"rpm":60}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("generate key: %d %s", rec.Code, rec.Body)
	}
	var genResp struct {
		Ok     bool           `json:"ok"`
		Key    string         `json:"key"`
		Record config.KeySpec `json:"record"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genResp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(genResp.Key, "mmx_live_") || genResp.Record.TokenHash == "" || genResp.Record.KeyPrefix == "" {
		t.Fatalf("unexpected generate response: %+v", genResp)
	}
	// Plaintext key must never appear in GET /hub/v1/config.
	cfgRec := doFrom(t, s, http.MethodGet, "/hub/v1/config", genResp.Key, "", remoteAddr)
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("generated admin key should authenticate immediately, got %d: %s", cfgRec.Code, cfgRec.Body)
	}
	if strings.Contains(cfgRec.Body.String(), genResp.Key) {
		t.Fatalf("plaintext key leaked in /hub/v1/config")
	}

	// A second admin key: revoking the only one is refused.
	s.mu.Lock()
	s.keys = append(s.keys, keyEntry{k: Key{Name: "boss", Token: "boss-tok", Admin: true}})
	s.mu.Unlock()
	s.defaultToken = "boss-tok"

	// Revoke the generated key -> immediately rejected.
	revRec := doFrom(t, s, http.MethodPost, "/hub/v1/keys/laptop-gen/revoke", genResp.Key, `{"revoked":true}`, remoteAddr)
	if revRec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", revRec.Code, revRec.Body)
	}
	denied := doFrom(t, s, http.MethodGet, "/v1/models", genResp.Key, "", remoteAddr)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key got %d, want 401", denied.Code)
	}

	// Switch to auth_mode=none on loopback -> unauthenticated loopback succeeds.
	modeRec := doFrom(t, s, http.MethodPost, "/hub/v1/auth-mode", "boss-tok", `{"auth_mode":"none"}`, loopbackAddr)
	if modeRec.Code != http.StatusOK {
		t.Fatalf("auth-mode none: %d %s", modeRec.Code, modeRec.Body)
	}
	openRec := doFrom(t, s, http.MethodGet, "/hub/v1/state", "", "", loopbackAddr)
	if openRec.Code != http.StatusOK {
		t.Fatalf("state under auth_mode=none got %d: %s", openRec.Code, openRec.Body)
	}
}

func TestGatewayProtocolsCORSStreamingEnvCheckAndMaintenance(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	fb := &fakeBackend{
		name:   "gpu",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "gpu", Capabilities: []string{"chat"}}},
		open: func(ctx context.Context, id string, body []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"}}]}`)),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig(path, cfg)

	// 1. LM Studio preset must be included in defaults.presets.
	cfgRec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", loopbackAddr)
	if !strings.Contains(cfgRec.Body.String(), `"id":"lmstudio"`) || !strings.Contains(cfgRec.Body.String(), `127.0.0.1:1234/v1`) {
		t.Fatalf("lmstudio preset missing from /hub/v1/config: %s", cfgRec.Body)
	}
	// The Backends page builds its vLLM and SGLang cards from these.
	for _, want := range []string{
		`"id":"vllm","category":"local","kind":"openai","brand":"vllm"`, `127.0.0.1:8000/v1`,
		`"id":"sglang","category":"local","kind":"openai","brand":"sglang"`, `127.0.0.1:30000/v1`,
	} {
		if !strings.Contains(cfgRec.Body.String(), want) {
			t.Errorf("/hub/v1/config has no %s", want)
		}
	}

	// 2. Env check never leaks secret value.
	t.Setenv("TEST_MUX_SECRET_VAR", "super-secret-value-123")
	envRec := doFrom(t, s, http.MethodGet, "/hub/v1/env-check?name=TEST_MUX_SECRET_VAR", "", "", loopbackAddr)
	if envRec.Code != http.StatusOK || !strings.Contains(envRec.Body.String(), `"found":true`) || strings.Contains(envRec.Body.String(), "super-secret-value-123") {
		t.Fatalf("env-check unexpected: %d %s", envRec.Code, envRec.Body)
	}

	// 3. Configure CORS + disable streaming + disable Anthropic live.
	gwBody := `{"enable_openai":true,"enable_anthropic":false,"cors_origins":["https://app.example.com"],"gateway":{"request_timeout":"30s","max_retries":1,"fallback_policy":"local_only","max_concurrent":4,"streaming":false},"logging":{"level":"debug","track_usage":false,"retention_days":7}}`
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/gateway", "", gwBody, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("gateway save: %d %s", rec.Code, rec.Body)
	}
	s.mu.Lock()
	s.backends = []backend.Backend{fb}
	s.mu.Unlock()

	// CORS preflight works live.
	req := httptest.NewRequest(http.MethodOptions, "/v1/models", nil)
	req.Host = hubHost
	req.RemoteAddr = loopbackAddr
	req.Header.Set("Origin", "https://app.example.com")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("CORS preflight got %d ACAO=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}

	// Disabled Anthropic endpoint refuses.
	antRec := doFrom(t, s, http.MethodPost, "/v1/messages", "", `{"model":"m1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`, loopbackAddr)
	if antRec.Code != http.StatusForbidden {
		t.Fatalf("disabled anthropic got %d, want 403", antRec.Code)
	}

	// Disabled streaming refuses stream:true.
	strRec := doFrom(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`, loopbackAddr)
	if strRec.Code != http.StatusBadRequest || !strings.Contains(strRec.Body.String(), "streaming_disabled") {
		t.Fatalf("disabled streaming got %d %s, want 400 streaming_disabled", strRec.Code, strRec.Body)
	}

	// Export + Import + Clear Logs + Clear Cache.
	expRec := doFrom(t, s, http.MethodGet, "/hub/v1/config/export", "", "", loopbackAddr)
	if expRec.Code != http.StatusOK || !strings.Contains(expRec.Body.String(), `"cors_origins"`) {
		t.Fatalf("export got %d %s", expRec.Code, expRec.Body)
	}
	impRec := doFrom(t, s, http.MethodPost, "/hub/v1/config/import", "", expRec.Body.String(), loopbackAddr)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import got %d %s", impRec.Code, impRec.Body)
	}
	if cl := doFrom(t, s, http.MethodPost, "/hub/v1/maintenance/clear-logs", "", "", loopbackAddr); cl.Code != http.StatusOK {
		t.Fatalf("clear-logs got %d", cl.Code)
	}
	if cc := doFrom(t, s, http.MethodPost, "/hub/v1/maintenance/clear-cache", "", `{"clear_analytics":true}`, loopbackAddr); cc.Code != http.StatusOK {
		t.Fatalf("clear-cache got %d", cc.Code)
	}
}
