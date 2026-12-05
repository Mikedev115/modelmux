package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hubStateStub answers healthz, state and models for a token, with the shapes
// the real hub sends.
func hubStateStub(t *testing.T, token string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"missing or invalid bearer token"}}`))
			return
		}
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/hub/v1/state":
			_, _ = w.Write([]byte(`{"machine":{"hostname":"desk","os":"windows","arch":"amd64","version":"0.2.0","uptime_s":65},` +
				`"backends":[{"name":"local","budget_mb":24000,"used_mb":12000}],` +
				`"models":[{"id":"m1","backend":"local","loaded":true}]}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"m1","object":"model","owned_by":"local"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestStatusReadsTheState(t *testing.T) {
	srv := hubStateStub(t, "sesame")
	defer srv.Close()

	code, out, stderr := run("status", "-url", srv.URL, "-token", "sesame", "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	state, ok := v["state"].(map[string]any)
	if !ok || state["machine"].(map[string]any)["hostname"] != "desk" {
		t.Fatalf("answer = %s", out)
	}

	code, text, _ := run("status", "-url", srv.URL, "-token", "sesame")
	if code != exitOK {
		t.Fatalf("text mode exit %d", code)
	}
	for _, want := range []string{"desk windows/amd64", "modelmux 0.2.0", "up 1m", "backend local, 12000/24000 MB", "model m1  local loaded"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text mode is missing %q:\n%s", want, text)
		}
	}
}

func TestStatusFindsTheHubAndTokenFromTheConfig(t *testing.T) {
	srv := hubStateStub(t, "sesame")
	defer srv.Close()
	t.Setenv("MM_TOKEN", "sesame")
	bind := strings.TrimPrefix(srv.URL, "http://")
	cfgPath := writeCfg(t, fmt.Sprintf(`{"bind":%q,"token_env":"MM_TOKEN","ollama":[{"name":"local"}]}`, bind))

	code, out, stderr := run("status", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if v := decode(t, out); v["ok"] != true {
		t.Fatalf("answer = %s", out)
	}
}

func TestStatusMapsAWrongTokenToExitFour(t *testing.T) {
	srv := hubStateStub(t, "sesame")
	defer srv.Close()
	code, out, _ := run("status", "-url", srv.URL, "-token", "wrong", "-json")
	if code != exitAuth {
		t.Fatalf("exit %d, want %d", code, exitAuth)
	}
	if errorCode(t, out) != "auth_required" {
		t.Fatalf("answer = %s", out)
	}
}

func TestStatusNeedsNoConfigWhenTheURLIsGiven(t *testing.T) {
	srv := hubStateStub(t, "")
	defer srv.Close()
	missing := strings.TrimSuffix(writeCfg(t, `{"bind":"127.0.0.1:1","ollama":[{"name":"local"}]}`), "hub.json") + "absent.json"
	code, _, stderr := run("status", "-url", srv.URL, "-config", missing, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
}

func TestModelsReadsTheClientList(t *testing.T) {
	srv := hubStateStub(t, "")
	defer srv.Close()
	code, out, stderr := run("models", "-url", srv.URL, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	data := v["models"].(map[string]any)["data"].([]any)
	if len(data) != 1 || data[0].(map[string]any)["id"] != "m1" {
		t.Fatalf("models = %v", v["models"])
	}
	code, text, _ := run("models", "-url", srv.URL)
	if code != exitOK || !strings.Contains(text, "m1  local") {
		t.Fatalf("text = %q", text)
	}
}
