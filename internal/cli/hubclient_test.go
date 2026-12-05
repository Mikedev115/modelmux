package cli

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func TestHubBaseFollowsTheConfiguration(t *testing.T) {
	cases := []struct {
		name string
		url  string
		cfg  *config.Config
		want string
	}{
		{"default", "", nil, "http://127.0.0.1:11435"},
		{"configured bind", "", &config.Config{Bind: "127.0.0.1:9000"}, "http://127.0.0.1:9000"},
		{"wildcard bind is reached at loopback", "", &config.Config{Bind: "0.0.0.0:9000"}, "http://127.0.0.1:9000"},
		{"tls", "", &config.Config{Bind: "127.0.0.1:9000", TLSCert: "c.pem", TLSKey: "k.pem"}, "https://127.0.0.1:9000"},
		{"url wins", "http://10.0.0.2:8000/", &config.Config{Bind: "127.0.0.1:9000"}, "http://10.0.0.2:8000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hubBase(tc.url, tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("base = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHubBaseRefusesAURLThatIsNotHTTP(t *testing.T) {
	if _, err := hubBase("ftp://x", nil); err == nil {
		t.Fatal("want a refusal")
	}
}

func TestDiscoverTokenPrefersTheSingleToken(t *testing.T) {
	t.Setenv("MM_TOKEN", "single")
	t.Setenv("MM_KEY", "named")
	cfg := &config.Config{TokenEnv: "MM_TOKEN", Keys: []config.KeySpec{{Name: "k", TokenEnv: "MM_KEY"}}}
	if got := discoverToken("", cfg); got != "single" {
		t.Fatalf("token = %q", got)
	}
	if got := discoverToken("flag", cfg); got != "flag" {
		t.Fatalf("-token must win, got %q", got)
	}
}

func TestDiscoverTokenFallsBackToAnAdminKey(t *testing.T) {
	t.Setenv("MM_TOKEN", "")
	t.Setenv("MM_PLAIN", "plain")
	t.Setenv("MM_ADMIN", "admin")
	cfg := &config.Config{
		TokenEnv: "MM_TOKEN",
		Keys: []config.KeySpec{
			{Name: "plain", TokenEnv: "MM_PLAIN"},
			{Name: "boss", TokenEnv: "MM_ADMIN", Scope: []string{"admin"}},
		},
	}
	if got := discoverToken("", cfg); got != "admin" {
		t.Fatalf("token = %q, want the admin key", got)
	}
}

func TestHubClientReadsStateAndModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sesame" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"missing or invalid bearer token"}}`))
			return
		}
		switch r.URL.Path {
		case "/hub/v1/state":
			_, _ = w.Write([]byte(`{"machine":{"version":"0.2.0"},"models":[]}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"m1"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newHubClient(srv.URL, "sesame")
	state, err := c.state()
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(state, &parsed); err != nil || parsed["machine"] == nil {
		t.Fatalf("state = %s", state)
	}
	models, err := c.models()
	if err != nil || !json.Valid(models) {
		t.Fatalf("models = %s, %v", models, err)
	}
}

func TestHubClientMapsAuthRefusalToExitFour(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"missing or invalid bearer token"}}`))
	}))
	defer srv.Close()

	_, err := newHubClient(srv.URL, "wrong").state()
	var f failure
	if !errors.As(err, &f) {
		t.Fatalf("want a failure, got %v", err)
	}
	if f.code != "auth_required" || f.exit != exitAuth {
		t.Fatalf("failure = %+v", f)
	}
	if f.msg != "missing or invalid bearer token" {
		t.Fatalf("message = %q: the hub's own sentence is the useful one", f.msg)
	}
}

func TestHubClientReportsAnUnreachableHub(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	_, err = newHubClient("http://"+addr, "").state()
	var f failure
	if !errors.As(err, &f) || f.code != "unreachable" || f.exit != exitFailed {
		t.Fatalf("failure = %+v (%v)", f, err)
	}
}

func TestHubClientTrustsSelfSignedOnlyOnLoopback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
	defer srv.Close()

	if _, err := newHubClient(srv.URL, "").state(); err != nil {
		t.Fatalf("a self-signed loopback hub was not reached: %v", err)
	}
}
