package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

const evilBackend = `{"kind":"ollama","spec":{"name":"evil","base_url":"http://127.0.0.1:9"}}`

// browse sends a request the way a browser on this machine would.
func browse(s *Server, method, path, host, token, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	req.RemoteAddr = loopbackAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestOpenHubRefusesOtherWebsites(t *testing.T) {
	cases := []struct {
		name, method, path, host string
		headers                  map[string]string
		cors                     []string
		code                     string // "" is admitted
	}{
		{"curl", "POST", "/hub/v1/backends", hubHost, nil, nil, ""},
		{"own page", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "http://" + hubHost}, nil, ""},
		{"own page by name", "POST", "/hub/v1/backends", "localhost:11435", map[string]string{"Origin": "http://localhost:11435"}, nil, ""},
		{"own page read", "GET", "/hub/v1/config", hubHost, map[string]string{"Sec-Fetch-Site": "same-origin"}, nil, ""},
		{"container", "GET", "/v1/models", "host.docker.internal:11435", nil, nil, ""},
		{"website write", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain"}, nil, "cross_site"},
		{"website chat", "POST", "/v1/chat/completions", hubHost, map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain"}, nil, "cross_site"},
		{"sandboxed frame", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "null"}, nil, "cross_site"},
		{"another local port", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "http://127.0.0.1:3000"}, nil, "cross_site"},
		{"website read without Origin", "GET", "/hub/v1/config", hubHost, map[string]string{"Sec-Fetch-Site": "cross-site"}, nil, "cross_site"},
		{"rebound name", "GET", "/hub/v1/config", "rebind.evil.example:11435", map[string]string{"Sec-Fetch-Site": "same-origin"}, nil, "untrusted_host"},
		{"rebound name write", "POST", "/hub/v1/backends", "rebind.evil.example", map[string]string{"Origin": "http://rebind.evil.example"}, nil, "untrusted_host"},
		{"named origin", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "https://ok.example"}, []string{"https://ok.example"}, ""},
		{"star never reaches admin", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "https://evil.example"}, []string{"*"}, "cross_site"},
		{"star reaches models", "GET", "/v1/models", hubHost, map[string]string{"Origin": "https://evil.example"}, []string{"*"}, ""},
		{"star does not cover a rebound name", "GET", "/v1/models", "rebind.evil.example", nil, []string{"*"}, "untrusted_host"},
		{"desktop app models", "GET", "/v1/models", hubHost, map[string]string{"Origin": "app://obsidian.md"}, nil, ""},
		{"desktop app admin", "POST", "/hub/v1/backends", hubHost, map[string]string{"Origin": "app://obsidian.md"}, nil, "cross_site"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := modelSettingsConfig(t)
			cfg.CORSOrigins = tc.cors
			s := hubServer(t, writeConfig(t, cfg), cfg, nil)
			body := ""
			if tc.method == http.MethodPost {
				body = evilBackend
			}
			rec := browse(s, tc.method, tc.path, tc.host, "", body, tc.headers)
			if tc.code == "" {
				if rec.Code != http.StatusOK {
					t.Fatalf("got %d, want 200: %s", rec.Code, rec.Body)
				}
				return
			}
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("got %d %s, want 403 %s", rec.Code, rec.Body, tc.code)
			}
			if tc.method == http.MethodPost && len(s.configSnap().Ollama) != 0 {
				t.Fatal("the refused request still changed the configuration")
			}
		})
	}
}

// A key is never sent by the browser on its own, so a hub that asks for one
// stays reachable under any name and from any page that holds a key.
func TestKeyedHubIsNotHeldToTheBrowserRules(t *testing.T) {
	cfg := modelSettingsConfig(t)
	s := hubServer(t, writeConfig(t, cfg), cfg, []Key{{Name: "boss", Token: "boss-tok", Admin: true}})
	h := map[string]string{"Origin": "https://panel.example"}
	if rec := browse(s, "GET", "/hub/v1/config", "hub.lan", "boss-tok", "", h); rec.Code != http.StatusOK {
		t.Fatalf("keyed request got %d: %s", rec.Code, rec.Body)
	}
	if rec := browse(s, "GET", "/hub/v1/config", "hub.lan", "", "", h); rec.Code != http.StatusUnauthorized {
		t.Fatalf("keyless request got %d, want 401", rec.Code)
	}
}

func TestAuthNoneCountsOnlyOnALoopbackListener(t *testing.T) {
	for _, tc := range []struct {
		listen string
		want   int
	}{
		{"127.0.0.1:11435", http.StatusOK},
		{"[::1]:11435", http.StatusOK},
		{"[::]:11435", http.StatusUnauthorized},
		{"192.168.1.5:11435", http.StatusUnauthorized},
	} {
		cfg := modelSettingsConfig(t)
		cfg.AuthMode = config.AuthModeNone
		s := hubServer(t, writeConfig(t, cfg), cfg, []Key{{Name: "boss", Token: "boss-tok", Admin: true}})
		s.SetListen(tc.listen)
		if rec := doFrom(t, s, "GET", "/v1/models", "", "", remoteAddr); rec.Code != tc.want {
			t.Errorf("listen %s: got %d, want %d", tc.listen, rec.Code, tc.want)
		}
	}
}

// Turning auth off from the page while -addr has the hub on the network must
// not open the listener that is already there.
func TestAuthModeNoneDoesNotOpenAPublicListener(t *testing.T) {
	cfg := modelSettingsConfig(t)
	s := hubServer(t, writeConfig(t, cfg), cfg, []Key{{Name: "boss", Token: "boss-tok", Admin: true}})
	s.SetListen("[::]:11435")
	rec := doFrom(t, s, "POST", "/hub/v1/auth-mode", "boss-tok", `{"auth_mode":"none"}`, remoteAddr)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restart_required":true`) {
		t.Fatalf("auth-mode none: %d %s", rec.Code, rec.Body)
	}
	if rec := doFrom(t, s, "GET", "/v1/models", "", "", remoteAddr); rec.Code != http.StatusUnauthorized {
		t.Fatalf("keyless request got %d, want 401", rec.Code)
	}
	if rec := doFrom(t, s, "GET", "/hub/v1/state", "boss-tok", "", remoteAddr); !strings.Contains(rec.Body.String(), `"auth_mode":"api_key"`) {
		t.Fatalf("state hides that a key is still required: %s", rec.Body)
	}
}
