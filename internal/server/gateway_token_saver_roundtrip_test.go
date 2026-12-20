package server

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func TestGatewayTokenSaverRoundTrip(t *testing.T) {
	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local"}}}
	path := writeConfig(t, cfg)
	s := hubServer(t, path, cfg, nil)

	gwBody := `{"gateway":{"request_timeout":"12s","max_retries":2,"fallback_policy":"local_only","max_concurrent":3,"streaming":true,"token_saver":"safe"}}`
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/gateway", "", gwBody, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("gateway save: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("gateway save not ok: %s", rec.Body)
	}

	routeBody := `{"model":"r1","chain":["m1"],"on":["empty_response"]}`
	rec = doFrom(t, s, http.MethodPost, "/hub/v1/routes", "", routeBody, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("route save: %d %s", rec.Code, rec.Body)
	}

	saved, err := config.Load(path)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	gw := saved.Gateway
	if gw == nil {
		t.Fatal("gateway missing after save")
	}
	if gw.TokenSaver != "safe" {
		t.Fatalf("token_saver = %q, want safe", gw.TokenSaver)
	}
	if gw.RequestTimeout != "12s" {
		t.Fatalf("request_timeout = %q, want 12s", gw.RequestTimeout)
	}
	if gw.MaxRetries != 2 {
		t.Fatalf("max_retries = %d, want 2", gw.MaxRetries)
	}
	if gw.FallbackPolicy != "local_only" {
		t.Fatalf("fallback_policy = %q, want local_only", gw.FallbackPolicy)
	}
	if gw.MaxConcurrent != 3 {
		t.Fatalf("max_concurrent = %d, want 3", gw.MaxConcurrent)
	}
	if gw.Streaming == nil || !*gw.Streaming {
		t.Fatalf("streaming = %v, want true", gw.Streaming)
	}
	var found *config.Route
	for i := range saved.Routes {
		if saved.Routes[i].Model == "r1" {
			found = &saved.Routes[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("route r1 missing after save: %+v", saved.Routes)
	}
	if !reflect.DeepEqual(found.On, []string{"empty_response"}) {
		t.Fatalf("route r1 on = %v, want [empty_response]", found.On)
	}
}
