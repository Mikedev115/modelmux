package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// modelSettingsConfig is a minimal configuration whose llama.cpp model file
// exists, so hub.Build succeeds and the admin writes exercise the full save
// path without starting a server.
func modelSettingsConfig(t *testing.T) *config.Config {
	t.Helper()
	modelPath := filepath.Join(t.TempDir(), "m1.gguf")
	if err := os.WriteFile(modelPath, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &config.Config{
		LlamaCPP: []config.LlamaCPPSpec{{
			Name:   "gpu",
			Binary: "llama-server",
			Models: []config.LlamaModel{{ID: "m1", Path: modelPath, Port: 18101}},
		}},
	}
}

func seededSettingsServer(t *testing.T, keys []Key) (*Server, string) {
	t.Helper()
	cfg := modelSettingsConfig(t)
	cfg.Keys = []config.KeySpec{{Name: "laptop", TokenEnv: "LAPTOP_TOKEN", Scope: []string{"local"}, RPM: 5, DailyRequests: 10}}
	cfg.Routes = []config.Route{{Model: "qwen", Chain: []string{"m1"}, On: []string{"start_failed"}}}
	cfg.Selectors = map[string]config.Selector{"fast": {Strategy: config.SelectorPin, Targets: []string{"m1"}}}
	path := writeConfig(t, cfg)
	return hubServer(t, path, cfg, keys), path
}

func TestSettingsAPIAdminOnly(t *testing.T) {
	keys := []Key{
		{Name: "user", Token: "user-token"},
		{Name: "boss", Token: "boss-token", Admin: true},
	}
	cases := []struct {
		name, method, path, body string
	}{
		{"config read", http.MethodGet, "/hub/v1/config", ""},
		{"settings save", http.MethodPost, "/hub/v1/settings", `{"bind":"127.0.0.1:11435","token_env":"MODELMUX_TOKEN"}`},
		{"key save", http.MethodPost, "/hub/v1/keys", `{"name":"laptop","token_env":"LAPTOP_TOKEN","scope":["local"],"rpm":5,"daily_requests":10}`},
		{"key delete", http.MethodDelete, "/hub/v1/keys/laptop", ""},
		{"route save", http.MethodPost, "/hub/v1/routes", `{"model":"qwen","chain":["m1"],"on":["start_failed"]}`},
		{"route delete", http.MethodDelete, "/hub/v1/routes/qwen", ""},
		{"selector save", http.MethodPost, "/hub/v1/selectors", `{"name":"fast","strategy":"pin","targets":["m1"]}`},
		{"selector delete", http.MethodDelete, "/hub/v1/selectors/fast", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := seededSettingsServer(t, keys)
			if rec := doFrom(t, s, tc.method, tc.path, "", tc.body, remoteAddr); rec.Code != http.StatusUnauthorized {
				t.Fatalf("no key got %d, want 401: %s", rec.Code, rec.Body)
			}
			if rec := doFrom(t, s, tc.method, tc.path, "user-token", tc.body, remoteAddr); rec.Code != http.StatusForbidden {
				t.Fatalf("non-admin key got %d, want 403: %s", rec.Code, rec.Body)
			}
			rec := doFrom(t, s, tc.method, tc.path, "boss-token", tc.body, remoteAddr)
			if rec.Code != http.StatusOK {
				t.Fatalf("admin key got %d: %s", rec.Code, rec.Body)
			}
			if tc.method == http.MethodGet {
				return
			}
			var resp struct {
				Ok      bool `json:"ok"`
				Restart bool `json:"restart_required"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("answer is not JSON: %s", rec.Body)
			}
			if !resp.Ok || !resp.Restart {
				t.Fatalf("answer = %s, want ok and restart_required", rec.Body)
			}
		})
	}
}

func TestSettingsAPIWithoutKeysAllowsLoopbackOnly(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)
	body := `{"bind":"127.0.0.1:11435","token_env":"MODELMUX_TOKEN"}`

	if rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", remoteAddr); rec.Code != http.StatusForbidden {
		t.Fatalf("remote config read got %d, want 403", rec.Code)
	}
	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/settings", "", body, remoteAddr); rec.Code != http.StatusForbidden {
		t.Fatalf("remote settings write got %d, want 403", rec.Code)
	}
	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/settings", "", body, loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("loopback settings write got %d: %s", rec.Code, rec.Body)
	}
	if rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", loopbackAddr); rec.Code != http.StatusOK {
		t.Fatalf("loopback config read got %d: %s", rec.Code, rec.Body)
	}
	writes := []struct{ method, path, body string }{
		{http.MethodPost, "/hub/v1/keys", `{"name":"laptop","token_env":"LAPTOP_TOKEN","scope":["local","admin"]}`},
		{http.MethodDelete, "/hub/v1/keys/laptop", ""},
		{http.MethodPost, "/hub/v1/routes", `{"model":"qwen","chain":["m1"],"on":[]}`},
		{http.MethodDelete, "/hub/v1/routes/qwen", ""},
		{http.MethodPost, "/hub/v1/selectors", `{"name":"fast","strategy":"pin","targets":["m1"]}`},
		{http.MethodDelete, "/hub/v1/selectors/fast", ""},
	}
	for _, w := range writes {
		rec := doFrom(t, s, w.method, w.path, "", w.body, loopbackAddr)
		if rec.Code != http.StatusOK {
			t.Fatalf("loopback %s %s got %d: %s", w.method, w.path, rec.Code, rec.Body)
		}
		if rec := doFrom(t, s, w.method, w.path, "", w.body, remoteAddr); rec.Code != http.StatusForbidden {
			t.Fatalf("remote %s %s got %d, want 403", w.method, w.path, rec.Code)
		}
	}
}

func TestSettingsWritesRefuseInvalidConfigurationWithoutWriting(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeView := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", loopbackAddr).Body.String()

	cases := []struct {
		name, method, path, body, code string
	}{
		{"settings non-loopback without tls", http.MethodPost, "/hub/v1/settings", `{"bind":"0.0.0.0:11435","token_env":"MODELMUX_TOKEN","allow_plaintext":false}`, "invalid_config"},
		{"settings tls pair", http.MethodPost, "/hub/v1/settings", `{"bind":"127.0.0.1:11435","tls_cert":"C:/certs/hub.pem","token_env":"MODELMUX_TOKEN"}`, "invalid_config"},
		{"settings malformed json", http.MethodPost, "/hub/v1/settings", `{`, "bad_json"},
		{"key bad scope", http.MethodPost, "/hub/v1/keys", `{"name":"k2","token_env":"K2_TOKEN","scope":["nope"]}`, "invalid_config"},
		{"key empty token_env", http.MethodPost, "/hub/v1/keys", `{"name":"k2","scope":["local"]}`, "invalid_config"},
		{"key malformed json", http.MethodPost, "/hub/v1/keys", `not json`, "bad_json"},
		{"route bad trigger", http.MethodPost, "/hub/v1/routes", `{"model":"r2","chain":["m1"],"on":["timeout"]}`, "invalid_config"},
		{"route empty chain", http.MethodPost, "/hub/v1/routes", `{"model":"r2","chain":[],"on":[]}`, "invalid_config"},
		{"route bad model", http.MethodPost, "/hub/v1/routes", `{"model":"bad model","chain":["m1"]}`, "invalid_config"},
		{"route malformed json", http.MethodPost, "/hub/v1/routes", `{`, "bad_json"},
		{"selector bad strategy", http.MethodPost, "/hub/v1/selectors", `{"name":"s2","strategy":"random","targets":["m1"]}`, "invalid_config"},
		{"selector unknown target", http.MethodPost, "/hub/v1/selectors", `{"name":"s2","strategy":"pin","targets":["nope"]}`, "invalid_config"},
		{"selector collides with model", http.MethodPost, "/hub/v1/selectors", `{"name":"m1","strategy":"pin","targets":["m1"]}`, "invalid_config"},
		{"selector empty targets", http.MethodPost, "/hub/v1/selectors", `{"name":"s2","strategy":"pin"}`, "invalid_config"},
		{"selector not an object", http.MethodPost, "/hub/v1/selectors", `[]`, "bad_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doFrom(t, s, tc.method, tc.path, "", tc.body, loopbackAddr)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("got %d, want 400: %s", rec.Code, rec.Body)
			}
			var e errorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
				t.Fatalf("refusal is not JSON: %s", rec.Body)
			}
			if e.Error.Code != tc.code || e.Error.Message == "" {
				t.Fatalf("error = %+v, want code %s with a message", e.Error, tc.code)
			}
		})
	}
	for _, tc := range []struct{ path, code string }{
		{"/hub/v1/keys/ghost", "no_such_key"},
		{"/hub/v1/routes/ghost", "no_such_route"},
		{"/hub/v1/selectors/ghost", "no_such_selector"},
	} {
		rec := doFrom(t, s, http.MethodDelete, tc.path, "", "", loopbackAddr)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
			t.Fatalf("DELETE %s got %d %s, want 404 %s", tc.path, rec.Code, rec.Body, tc.code)
		}
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("a refused write changed hub.json:\n%s", after)
	}
	afterView := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", loopbackAddr).Body.String()
	if beforeView != afterView {
		t.Fatalf("a refused write changed the config view:\nbefore %s\nafter  %s", beforeView, afterView)
	}
}

func TestSettingsRoundTripAndSecretsStayOutOfResponses(t *testing.T) {
	t.Setenv("MODELMUX_TOKEN", "dummy-secret-token-value")
	t.Setenv("LAPTOP_TOKEN", "dummy-secret-key-value")
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	var bodies []string
	call := func(method, p, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := doFrom(t, s, method, p, "", body, loopbackAddr)
		bodies = append(bodies, rec.Body.String())
		if rec.Code != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, p, rec.Code, want, rec.Body)
		}
		return rec
	}
	requireRestart := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		var resp struct {
			Ok      bool `json:"ok"`
			Restart bool `json:"restart_required"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("answer is not JSON: %s", rec.Body)
		}
		if !resp.Ok || !resp.Restart {
			t.Fatalf("answer = %s, want ok and restart_required", rec.Body)
		}
	}

	// Empty lists and the selector map are present, never null, and the view
	// names the environment variable rather than a value.
	initial := call(http.MethodGet, "/hub/v1/config", "", http.StatusOK).Body.String()
	for _, want := range []string{`"keys":[]`, `"routes":[]`, `"selectors":{}`, `"token_env":"MODELMUX_TOKEN"`} {
		if !strings.Contains(initial, want) {
			t.Fatalf("empty config view = %s, want %s", initial, want)
		}
	}

	settingsBody := `{"bind":"0.0.0.0:11435","token_env":"MODELMUX_TOKEN","tls_cert":"C:/certs/hub.pem","tls_key":"C:/certs/hub-key.pem","allow_plaintext":false}`
	requireRestart(call(http.MethodPost, "/hub/v1/settings", settingsBody, http.StatusOK))
	keyBody := `{"name":"laptop","token_env":"LAPTOP_TOKEN","scope":["local","admin","model:qwen*"],"rpm":7,"daily_requests":42}`
	requireRestart(call(http.MethodPost, "/hub/v1/keys", keyBody, http.StatusOK))
	routeBody := `{"model":"primary","chain":["m1"],"on":["start_failed","http_error"]}`
	requireRestart(call(http.MethodPost, "/hub/v1/routes", routeBody, http.StatusOK))
	selectorBody := `{"name":"fast","strategy":"warm","targets":["m1"]}`
	requireRestart(call(http.MethodPost, "/hub/v1/selectors", selectorBody, http.StatusOK))

	rec := call(http.MethodGet, "/hub/v1/config", "", http.StatusOK)
	var view configView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Bind != "0.0.0.0:11435" || view.TokenEnv != "MODELMUX_TOKEN" ||
		view.TLSCert != "C:/certs/hub.pem" || view.TLSKey != "C:/certs/hub-key.pem" || view.AllowPlaintext {
		t.Fatalf("settings view = %+v", view)
	}
	if len(view.Keys) != 1 {
		t.Fatalf("keys = %+v, want one", view.Keys)
	}
	k := view.Keys[0]
	if k.Name != "laptop" || k.TokenEnv != "LAPTOP_TOKEN" || k.RPM != 7 || k.DailyRequests != 42 ||
		strings.Join(k.Scope, ",") != "local,admin,model:qwen*" {
		t.Fatalf("key = %+v", k)
	}
	if len(view.Routes) != 1 {
		t.Fatalf("routes = %+v, want one", view.Routes)
	}
	r := view.Routes[0]
	if r.Model != "primary" || strings.Join(r.Chain, ",") != "m1" || strings.Join(r.On, ",") != "start_failed,http_error" {
		t.Fatalf("route = %+v", r)
	}
	sel, ok := view.Selectors["fast"]
	if !ok || sel.Strategy != "warm" || strings.Join(sel.Targets, ",") != "m1" {
		t.Fatalf("selectors = %+v", view.Selectors)
	}

	saved, err := config.Load(path)
	if err != nil {
		t.Fatalf("hub.json no longer loads: %v", err)
	}
	if saved.Bind != "0.0.0.0:11435" || saved.TokenEnv != "MODELMUX_TOKEN" ||
		saved.TLSCert != "C:/certs/hub.pem" || saved.TLSKey != "C:/certs/hub-key.pem" {
		t.Fatalf("saved settings = %+v", saved)
	}
	if len(saved.Keys) != 1 || saved.Keys[0].TokenEnv != "LAPTOP_TOKEN" ||
		len(saved.Routes) != 1 || saved.Routes[0].Model != "primary" ||
		saved.Selectors["fast"].Strategy != config.SelectorWarm {
		t.Fatalf("saved entries = keys %+v routes %+v selectors %+v", saved.Keys, saved.Routes, saved.Selectors)
	}

	if !strings.Contains(initial, "MODELMUX_TOKEN") || !strings.Contains(rec.Body.String(), "LAPTOP_TOKEN") {
		t.Fatal("config view lost the environment variable names")
	}
	rawFile, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"dummy-secret-token-value", "dummy-secret-key-value"} {
		if strings.Contains(string(rawFile), secret) {
			t.Fatalf("hub.json contains the environment value %q", secret)
		}
		for _, body := range bodies {
			if strings.Contains(body, secret) {
				t.Fatalf("a response exposed the environment value %q: %s", secret, body)
			}
		}
	}

	for _, del := range []string{"/hub/v1/keys/laptop", "/hub/v1/routes/primary", "/hub/v1/selectors/fast"} {
		requireRestart(call(http.MethodDelete, del, "", http.StatusOK))
	}
	cleared := call(http.MethodGet, "/hub/v1/config", "", http.StatusOK).Body.String()
	for _, want := range []string{`"keys":[]`, `"routes":[]`, `"selectors":{}`} {
		if !strings.Contains(cleared, want) {
			t.Fatalf("cleared config view = %s, want %s", cleared, want)
		}
	}
	saved, err = config.Load(path)
	if err != nil {
		t.Fatalf("hub.json after deletes no longer loads: %v", err)
	}
	if len(saved.Keys) != 0 || len(saved.Routes) != 0 || len(saved.Selectors) != 0 {
		t.Fatalf("deletes left entries: keys %+v routes %+v selectors %+v", saved.Keys, saved.Routes, saved.Selectors)
	}
	for _, tc := range []struct{ path, code string }{
		{"/hub/v1/keys/laptop", "no_such_key"},
		{"/hub/v1/routes/primary", "no_such_route"},
		{"/hub/v1/selectors/fast", "no_such_selector"},
	} {
		rec := doFrom(t, s, http.MethodDelete, tc.path, "", "", loopbackAddr)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
			t.Fatalf("second DELETE %s got %d %s, want 404 %s", tc.path, rec.Code, rec.Body, tc.code)
		}
	}
	for _, secret := range []string{"dummy-secret-token-value", "dummy-secret-key-value"} {
		for _, body := range bodies {
			if strings.Contains(body, secret) {
				t.Fatalf("a response exposed the environment value %q: %s", secret, body)
			}
		}
	}
}

func TestBackendWritesKeepTheirLiveResponse(t *testing.T) {
	stub := ollamaStub(t, "m9")
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: stub.URL}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/backends", "",
		`{"kind":"ollama","spec":{"name":"second","base_url":"`+stub.URL+`"}}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("backend save got %d: %s", rec.Code, rec.Body)
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["ok"] != true || len(resp) != 1 {
		t.Fatalf("backend save answer = %s, want exactly ok:true (live swap, no restart_required)", rec.Body)
	}
}

func TestModelSettingSavePricingAndCacheRoundTripAndClear(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	// Seed a cache entry under the old (uncached) configuration so the save
	// path's cache refresh is observable even before the first request.
	s.cache.put("m1", config.ModelCache{TTL: "1m", MaxEntries: 4, MaxBytes: 4096}, cacheEntry{key: "seed", status: http.StatusOK, body: []byte(`{}`)}, time.Now())

	body := `{"pricing":{"input_per_mtok":0.25,"output_per_mtok":1.5},"cache":{"ttl":"30s","max_entries":16,"max_bytes":2048}}`
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/settings", "", body, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("modelSettingSave = %d %s", rec.Code, rec.Body)
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ms := saved.ModelSettings["m1"]
	if ms.Pricing == nil || ms.Pricing.InputPerMtok != 0.25 || ms.Pricing.OutputPerMtok != 1.5 {
		t.Fatalf("saved pricing = %+v", ms.Pricing)
	}
	if ms.Cache == nil || ms.Cache.TTL != "30s" || ms.Cache.MaxEntries != 16 || ms.Cache.MaxBytes != 2048 {
		t.Fatalf("saved cache = %+v", ms.Cache)
	}
	if e := s.cache.get("m1", "seed", time.Now()); e != nil {
		t.Fatal("modelSettingSave did not clear the model's old cache entries")
	}

	// Absent pricing/cache clears the replacement setting entirely.
	rec = doFrom(t, s, http.MethodPost, "/hub/v1/models/m1/settings", "", `{}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear modelSettingSave = %d %s", rec.Code, rec.Body)
	}
	saved, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if ms, ok := saved.ModelSettings["m1"]; ok && (ms.Pricing != nil || ms.Cache != nil) {
		t.Fatalf("cleared setting = %+v", ms)
	}
}

func TestKeyGenerateAndKeySaveAcceptBudgets(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/keys/generate", "",
		`{"name":"budgeted","scope":["local","admin"],"rpm":10,"tpm":12000,"daily_tokens":50000,"monthly_usd":12.5}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("keyGenerate = %d %s", rec.Code, rec.Body)
	}
	var gen struct {
		Ok     bool           `json:"ok"`
		Key    string         `json:"key"`
		Record config.KeySpec `json:"record"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gen); err != nil {
		t.Fatal(err)
	}
	if !gen.Ok || !strings.HasPrefix(gen.Key, "mmx_live_") {
		t.Fatalf("generate response = %+v", gen)
	}
	if gen.Record.TPM != 12000 || gen.Record.DailyTokens != 50000 || gen.Record.MonthlyUSD != 12.5 {
		t.Fatalf("generated record budgets = tpm %d daily %d usd %v", gen.Record.TPM, gen.Record.DailyTokens, gen.Record.MonthlyUSD)
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, k := range saved.Keys {
		if k.Name == "budgeted" {
			found = true
			if k.TPM != 12000 || k.DailyTokens != 50000 || k.MonthlyUSD != 12.5 {
				t.Fatalf("saved generated key budgets = %+v", k)
			}
		}
	}
	if !found {
		t.Fatal("generated key missing from hub.json")
	}

	rec = doFrom(t, s, http.MethodPost, "/hub/v1/keys", gen.Key,
		`{"name":"laptop","token_env":"LAPTOP_TOKEN","scope":["local"],"tpm":1000,"daily_tokens":2000,"monthly_usd":3.5}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("keySave = %d %s", rec.Code, rec.Body)
	}
	saved, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, k := range saved.Keys {
		if k.Name == "laptop" {
			found = true
			if k.TPM != 1000 || k.DailyTokens != 2000 || k.MonthlyUSD != 3.5 {
				t.Fatalf("saved keySave budgets = %+v", k)
			}
		}
	}
	if !found {
		t.Fatal("keySave key missing from hub.json")
	}
}

func TestAnalyticsKeyRowsCarryBudgetAndCostFields(t *testing.T) {
	cfg := &config.Config{ModelSettings: map[string]config.ModelSetting{
		"m1": {Pricing: &config.ModelPricing{InputPerMtok: 1000, OutputPerMtok: 2000}},
	}}
	s := budgetServer(t, Key{Name: "laptop", Token: "k1", TPM: 1000, DailyTokens: 5000, MonthlyUSD: 10}, cfg, budgetChatBackend(3, 2))

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", chatBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d %s", rec.Code, rec.Body)
	}
	anRec := do(t, s, http.MethodGet, "/hub/v1/analytics?range=24h", "k1", "")
	if anRec.Code != http.StatusOK {
		t.Fatalf("analytics = %d %s", anRec.Code, anRec.Body)
	}
	var an analyticsResponse
	if err := json.Unmarshal(anRec.Body.Bytes(), &an); err != nil {
		t.Fatal(err)
	}
	if an.CostUSD != 0.007 || an.CacheHits != 0 || len(an.Keys) != 1 {
		t.Fatalf("analytics totals = %+v", an)
	}
	row := an.Keys[0]
	if row.Name != "laptop" || row.Requests != 1 || row.TotalTokens != 5 || row.CostUSD != 0.007 {
		t.Fatalf("key row basics = %+v", row)
	}
	if row.TPMLimit != 1000 || row.TPMUsed != 5 || row.DailyTokensLimit != 5000 || row.DailyTokensUsed != 5 ||
		row.MonthlyUSDLimit != 10 || row.MonthlyUSDUsed != 0.007 {
		t.Fatalf("key row budgets = %+v", row)
	}
}

func TestGatewaySaveRagRoundTripAndInvalidBound(t *testing.T) {
	cfg := modelSettingsConfig(t)
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	body := `{"rag":{"dir":"docs","default_embedding_model":"bge","chunk_chars":512,"chunk_overlap_chars":32,"max_file_bytes":4096}}`
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/gateway", "", body, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("gatewaySave rag = %d %s", rec.Code, rec.Body)
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Rag == nil || saved.Rag.Dir != "docs" || saved.Rag.DefaultEmbeddingModel != "bge" ||
		saved.Rag.ChunkChars != 512 || saved.Rag.ChunkOverlapChars != 32 || saved.Rag.MaxFileBytes != 4096 {
		t.Fatalf("saved rag = %+v", saved.Rag)
	}

	bad := doFrom(t, s, http.MethodPost, "/hub/v1/gateway", "", `{"rag":{"chunk_chars":64}}`, loopbackAddr)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid rag bound = %d %s, want 400", bad.Code, bad.Body)
	}
	if msg := errorCode(t, bad); msg.Code != "invalid_config" {
		t.Fatalf("invalid rag code = %+v, want invalid_config", msg)
	}
	saved, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Rag == nil || saved.Rag.Dir != "docs" || saved.Rag.ChunkChars != 512 {
		t.Fatalf("invalid rag write changed the saved config: %+v", saved.Rag)
	}
}

func TestConfigViewIncludesEffectiveRagSettings(t *testing.T) {
	readView := func(t *testing.T, cfg *config.Config) config.RagConfig {
		t.Helper()
		path := writeConfig(t, cfg)
		s := hubServer(t, path, cfg, nil)
		rec := doFrom(t, s, http.MethodGet, "/hub/v1/config", "", "", loopbackAddr)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /hub/v1/config = %d %s", rec.Code, rec.Body)
		}
		var view struct {
			Rag *config.RagConfig `json:"rag"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if view.Rag == nil {
			t.Fatalf("config view has no rag object: %s", rec.Body)
		}
		return *view.Rag
	}

	t.Run("defaults when hub.json has no rag block", func(t *testing.T) {
		got := readView(t, modelSettingsConfig(t))
		want := config.RagConfig{Dir: "rag", ChunkChars: 2000, ChunkOverlapChars: 200, MaxFileBytes: 10485760}
		if got != want {
			t.Fatalf("rag = %+v, want %+v", got, want)
		}
	})

	t.Run("configured values", func(t *testing.T) {
		cfg := modelSettingsConfig(t)
		cfg.Rag = &config.RagConfig{Dir: "docs", DefaultEmbeddingModel: "nomic-embed-text", ChunkChars: 1500, ChunkOverlapChars: 100, MaxFileBytes: 2097152}
		got := readView(t, cfg)
		want := config.RagConfig{Dir: "docs", DefaultEmbeddingModel: "nomic-embed-text", ChunkChars: 1500, ChunkOverlapChars: 100, MaxFileBytes: 2097152}
		if got != want {
			t.Fatalf("rag = %+v, want %+v", got, want)
		}
	})
}
