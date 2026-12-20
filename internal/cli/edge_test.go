package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func (c *adminCalls) deletedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.deleted)
}

func closedLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func TestExitCodesTable(t *testing.T) {
	cases := []struct {
		name         string
		setup        func(t *testing.T) (args []string, stdin string)
		want         int
		wantJSONCode string
	}{
		{
			"unknown command",
			func(t *testing.T) ([]string, string) { return []string{"no-such-command"}, "" },
			exitUsage, "",
		},
		{
			"unknown flag",
			func(t *testing.T) ([]string, string) { return []string{"validate", "-bogus"}, "" },
			exitUsage, "",
		},
		{
			"positional argument to serve",
			func(t *testing.T) ([]string, string) { return []string{"serve", "backends"}, "" },
			exitUsage, "",
		},
		{
			"missing -f",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"backends", "add", "-config", p, "-json"}, ""
			},
			exitUsage, "usage",
		},
		{
			"invalid config",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, `{"ollama":[{"name":"local"}],"nope":1}`)
				return []string{"validate", "-config", p, "-json"}, ""
			},
			exitConfig, "invalid_config",
		},
		{
			"hub auth 401",
			func(t *testing.T) ([]string, string) {
				srv := hubStateStub(t, "sesame")
				t.Cleanup(srv.Close)
				return []string{"status", "-url", srv.URL, "-token", "wrong", "-json"}, ""
			},
			exitAuth, "auth_required",
		},
		{
			"hub auth 403",
			func(t *testing.T) ([]string, string) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"error":{"message":"forbidden"}}`))
				}))
				t.Cleanup(srv.Close)
				return []string{"status", "-url", srv.URL, "-json"}, ""
			},
			exitAuth, "auth_required",
		},
		{
			"failed probe",
			func(t *testing.T) ([]string, string) {
				missing := filepath.Join(t.TempDir(), "missing.gguf")
				entry := entryJSON(t, "llamacpp", map[string]any{
					"name": "gpu", "binary": "llama-server",
					"models": []any{map[string]any{"id": "m", "path": missing, "port": 18092}},
				})
				return []string{"backends", "test", "-f", "-", "-offline", "-json"}, entry
			},
			exitFailed, "probe_failed",
		},
		{
			"unreachable hub",
			func(t *testing.T) ([]string, string) {
				return []string{"status", "-url", "http://" + closedLoopbackAddr(t), "-json"}, ""
			},
			exitFailed, "unreachable",
		},
		{
			"doctor unhealthy",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, `{"bind":"127.0.0.1:1","nodes":[{"name":"desk","base_url":"http://127.0.0.1:1"}]}`)
				return []string{"doctor", "-config", p, "-json"}, ""
			},
			exitFailed, "unhealthy",
		},
		{
			"schema ok",
			func(t *testing.T) ([]string, string) { return []string{"schema"}, "" },
			exitOK, "",
		},
		{
			"validate ok",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"validate", "-config", p, "-json"}, ""
			},
			exitOK, "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, stdin := tc.setup(t)
			code, out, stderr := runIn(stdin, args...)
			if code != tc.want {
				t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", code, tc.want, out, stderr)
			}
			if tc.wantJSONCode != "" {
				if got := errorCode(t, out); got != tc.wantJSONCode {
					t.Fatalf("error code = %q, want %q; answer=%s", got, tc.wantJSONCode, out)
				}
			}
			if tc.name == "doctor unhealthy" {
				v := decode(t, out)
				// docs/cli.md: doctor's ok is its verdict (false when unhealthy)
				// and the report still travels, which the existing
				// TestDoctorReportsAMissingModelFile also pins.
				if v["ok"] != false || v["healthy"] != false {
					t.Fatalf("doctor unhealthy answer = %s; want ok=false and healthy=false", out)
				}
			}
		})
	}
}

func TestDiscoverTokenOrderTable(t *testing.T) {
	cases := []struct {
		name                         string
		flag, tokenEnv, admin, plain string
		want                         string
	}{
		{"flag token wins", "flag", "single", "admin", "plain", "flag"},
		{"token_env wins over keys", "", "single", "admin", "plain", "single"},
		{"admin key wins over any key", "", "", "admin", "plain", "admin"},
		{"any key when others empty", "", "", "", "plain", "plain"},
		{"all empty", "", "", "", "", ""},
		{"empty token_env falls through to admin", "", "", "admin", "plain", "admin"},
		{"empty admin env falls through to any key", "", "", "", "plain", "plain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EDGE_TOKEN_ENV", tc.tokenEnv)
			t.Setenv("EDGE_ADMIN_TOKEN", tc.admin)
			t.Setenv("EDGE_PLAIN_TOKEN", tc.plain)
			cfg := &config.Config{
				TokenEnv: "EDGE_TOKEN_ENV",
				Keys: []config.KeySpec{
					{Name: "plain", TokenEnv: "EDGE_PLAIN_TOKEN"},
					{Name: "boss", TokenEnv: "EDGE_ADMIN_TOKEN", Scope: []string{"admin"}},
				},
			}
			if got := discoverToken(tc.flag, cfg); got != tc.want {
				t.Fatalf("discoverToken = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("nil config reads default token env", func(t *testing.T) {
		t.Setenv(config.DefaultTokenEnv, "default-token")
		if got := discoverToken("", nil); got != "default-token" {
			t.Fatalf("discoverToken(nil) = %q", got)
		}
	})
}

func TestHubBaseEdgeCases(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		cfg      *config.Config
		want     string
		wantExit int
		wantCode string
	}{
		{name: "url must be http", raw: "ftp://x", wantExit: exitUsage, wantCode: "usage"},
		{name: "wildcard ipv4", cfg: &config.Config{Bind: "0.0.0.0:9000"}, want: "http://127.0.0.1:9000"},
		{name: "wildcard ipv6", cfg: &config.Config{Bind: "[::]:9000"}, want: "http://127.0.0.1:9000"},
		{name: "wildcard empty host", cfg: &config.Config{Bind: ":9000"}, want: "http://127.0.0.1:9000"},
		{
			name: "tls cert selects https",
			cfg:  &config.Config{Bind: "127.0.0.1:9000", TLSCert: "c.pem", TLSKey: "k.pem"},
			want: "https://127.0.0.1:9000",
		},
		{
			name:     "invalid bind",
			cfg:      &config.Config{Bind: "127.0.0.1"},
			wantExit: exitConfig, wantCode: "invalid_config",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hubBase(tc.raw, tc.cfg)
			if tc.wantExit == 0 {
				if err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Fatalf("hubBase = %q, want %q", got, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("hubBase = %q, nil; want failure exit %d", got, tc.wantExit)
			}
			var f failure
			if !errors.As(err, &f) {
				t.Fatalf("err = %v, want failure", err)
			}
			if f.exit != tc.wantExit || f.code != tc.wantCode {
				t.Fatalf("failure = %+v, want exit %d code %q", f, tc.wantExit, tc.wantCode)
			}
		})
	}
}

func TestNewHubClientTLSByHost(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
	defer srv.Close()
	loop := newHubClient(srv.URL, "")
	tr, ok := loop.http.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil || !tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("loopback https client TLS config = %+v, want InsecureSkipVerify", tr)
	}
	if _, err := loop.state(); err != nil {
		t.Fatalf("a self-signed loopback hub was not reached: %v", err)
	}

	remote := newHubClient("https://10.0.0.5:11435", "")
	rtr, ok := remote.http.Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport is not *http.Transport")
	}
	if rtr.TLSClientConfig != nil && rtr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("non-loopback https client must not skip verification: %+v", rtr.TLSClientConfig)
	}

	plain := newHubClient("http://127.0.0.1:11435", "")
	ptr, ok := plain.http.Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport is not *http.Transport")
	}
	if ptr.TLSClientConfig != nil && ptr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("plain http loopback client set InsecureSkipVerify: %+v", ptr.TLSClientConfig)
	}
}

func TestIsLoopbackURLEdges(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"http://127.0.0.1:11435", true},
		{"https://localhost:11435", true},
		{"https://[::1]:11435", true},
		{"https://127.0.0.2:11435", true},
		{"https://10.0.0.5:11435", false},
		{"https://example.com:11435", false},
		{"not a url", false},
	}
	for _, tc := range cases {
		if got := isLoopbackURL(tc.raw); got != tc.want {
			t.Errorf("isLoopbackURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestBackendsLiveAddAndRemoveReportLive(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		srv, rec := adminStub(t, http.StatusOK, `{"ok":true}`)
		defer srv.Close()
		cfgPath := writeCfg(t, twoBackends)
		before, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		entry := entryJSON(t, "node", map[string]any{"name": "desk2", "base_url": "http://10.0.0.3:11435"})
		code, out, stderr := runIn(entry, "backends", "add", "-f", "-", "-url", srv.URL, "-config", cfgPath, "-json")
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		v := decode(t, out)
		if v["applied"] != "live" || v["restart_required"] != false || v["name"] != "desk2" {
			t.Fatalf("answer = %s", out)
		}
		if rec.savedCount() != 1 {
			t.Fatalf("admin route calls = %d, want 1", rec.savedCount())
		}
		after, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Fatal("a live add changed the local file")
		}
	})
	t.Run("rm", func(t *testing.T) {
		srv, rec := adminStub(t, http.StatusOK, `{"ok":true}`)
		defer srv.Close()
		cfgPath := writeCfg(t, twoBackends)
		before, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		code, out, stderr := run("backends", "rm", "-kind", "node", "-name", "desk", "-url", srv.URL, "-config", cfgPath, "-json")
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		v := decode(t, out)
		if v["applied"] != "live" || v["restart_required"] != false {
			t.Fatalf("answer = %s", out)
		}
		if rec.deletedCount() != 1 || rec.deletedAt(0) != "node/desk" {
			t.Fatalf("deleted = %v", rec.deleted)
		}
		after, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(before) != string(after) {
			t.Fatal("a live rm changed the local file")
		}
	})
}

func TestBackendsOfflineEditsFileWhileHubAnswers(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		srv, rec := adminStub(t, http.StatusOK, `{"ok":true}`)
		defer srv.Close()
		cfgPath := writeCfg(t, twoBackends)
		entry := entryJSON(t, "node", map[string]any{"name": "desk2", "base_url": "http://10.0.0.3:11435"})
		code, out, stderr := runIn(entry, "backends", "add", "-f", "-", "-offline", "-url", srv.URL, "-config", cfgPath, "-json")
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		v := decode(t, out)
		if v["applied"] != "file" || v["restart_required"] != true {
			t.Fatalf("answer = %s; docs/cli.md: restart_required says whether a hub was running", out)
		}
		if rec.savedCount() != 0 {
			t.Fatalf("offline add called the admin route %d times, want 0", rec.savedCount())
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Nodes) != 2 {
			t.Fatalf("nodes = %+v, want 2", cfg.Nodes)
		}
	})
	t.Run("rm", func(t *testing.T) {
		srv, rec := adminStub(t, http.StatusOK, `{"ok":true}`)
		defer srv.Close()
		cfgPath := writeCfg(t, twoBackends)
		code, out, stderr := run("backends", "rm", "-kind", "node", "-name", "desk", "-offline", "-url", srv.URL, "-config", cfgPath, "-json")
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		v := decode(t, out)
		if v["applied"] != "file" || v["restart_required"] != true {
			t.Fatalf("answer = %s", out)
		}
		if rec.deletedCount() != 0 {
			t.Fatalf("offline rm called the delete route %d times, want 0", rec.deletedCount())
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Nodes) != 0 || len(cfg.Ollama) != 1 {
			t.Fatalf("config = %+v", cfg)
		}
	})
}

// With no hub answering, the file is all there is: restart_required is false
// because nothing was running to restart (docs/cli.md says it tells the caller
// whether a hub was running).
func TestBackendsNoHubRestartRequiredIsFalse(t *testing.T) {
	for _, op := range []string{"add", "rm"} {
		t.Run(op, func(t *testing.T) {
			cfgPath := writeCfg(t, twoBackends) // bind 127.0.0.1:1: no hub answers
			var code int
			var out, stderr string
			if op == "add" {
				entry := entryJSON(t, "node", map[string]any{"name": "desk2", "base_url": "http://10.0.0.3:11435"})
				code, out, stderr = runIn(entry, "backends", "add", "-f", "-", "-config", cfgPath, "-json")
			} else {
				code, out, stderr = run("backends", "rm", "-kind", "node", "-name", "desk", "-config", cfgPath, "-json")
			}
			if code != exitOK {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			v := decode(t, out)
			if v["applied"] != "file" || v["restart_required"] != false {
				t.Fatalf("answer = %s, want applied=file restart_required=false", out)
			}
		})
	}
}

func TestBackendsAuthRefusalLeavesFileUnchanged(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		for _, op := range []string{"add", "rm"} {
			t.Run(fmt.Sprintf("%d/%s", status, op), func(t *testing.T) {
				srv, rec := adminStub(t, status, `{"error":{"message":"no credential"}}`)
				defer srv.Close()
				cfgPath := writeCfg(t, twoBackends)
				before, err := os.ReadFile(cfgPath)
				if err != nil {
					t.Fatal(err)
				}
				var code int
				var out, stderr string
				if op == "add" {
					entry := entryJSON(t, "node", map[string]any{"name": "desk2", "base_url": "http://10.0.0.3:11435"})
					code, out, stderr = runIn(entry, "backends", "add", "-f", "-", "-url", srv.URL, "-config", cfgPath, "-json")
				} else {
					code, out, stderr = run("backends", "rm", "-kind", "node", "-name", "desk", "-url", srv.URL, "-config", cfgPath, "-json")
				}
				if code != exitAuth {
					t.Fatalf("exit %d, want %d; stderr=%s", code, exitAuth, stderr)
				}
				if got := errorCode(t, out); got != "auth_required" {
					t.Fatalf("error code = %q, want auth_required; answer=%s", got, out)
				}
				if !strings.Contains(out, "-offline") {
					t.Fatalf("answer does not name -offline: %s", out)
				}
				after, err := os.ReadFile(cfgPath)
				if err != nil {
					t.Fatal(err)
				}
				if string(before) != string(after) {
					t.Fatal("a refused credential changed the config file")
				}
				if op == "add" && rec.savedCount() != 1 {
					t.Fatalf("add route calls = %d, want 1", rec.savedCount())
				}
				if op == "rm" && rec.deletedCount() != 1 {
					t.Fatalf("rm route calls = %d, want 1", rec.deletedCount())
				}
			})
		}
	}
}

func TestReadEntryStdinAndRefusals(t *testing.T) {
	entry, err := readEntry(strings.NewReader(`{"kind":"node","spec":{"name":"desk","base_url":"http://10.0.0.2:11435"}}`), "-")
	if err != nil {
		t.Fatalf("readEntry from stdin: %v", err)
	}
	if entry.Kind != "node" || !strings.Contains(string(entry.Spec), `"desk"`) {
		t.Fatalf("readEntry = %+v", entry)
	}

	cases := []struct {
		name, body string
	}{
		{"unknown JSON field", `{"kind":"ollama","spec":{"name":"x"},"extra":true}`},
		{"missing kind", `{"spec":{"name":"x"}}`},
		{"missing spec", `{"kind":"ollama"}`},
		{"not JSON", `{`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := writeCfg(t, twoBackends)
			before, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			code, out, _ := runIn(tc.body, "backends", "add", "-f", "-", "-config", cfgPath, "-json")
			if code != exitConfig {
				t.Fatalf("exit = %d, want %d; answer=%s", code, exitConfig, out)
			}
			if got := errorCode(t, out); got != "bad_entry" {
				t.Fatalf("error code = %q, want bad_entry; answer=%s", got, out)
			}
			after, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("a refused entry changed the config file")
			}
		})
	}
}

type endlessReader struct {
	b     byte
	reads int
}

func (r *endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = r.b
	}
	r.reads += len(p)
	return len(p), nil
}

func TestReadEntryBoundsStdin(t *testing.T) {
	r := &endlessReader{b: ' '}
	var out, errOut bytes.Buffer
	code := Run([]string{"backends", "add", "-f", "-", "-json"}, r, &out, &errOut)
	if code != exitConfig {
		t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", code, exitConfig, out.String(), errOut.String())
	}
	if r.reads > maxEntryBytes {
		t.Fatalf("readEntry read %d bytes from stdin, want at most %d", r.reads, maxEntryBytes)
	}
	if r.reads != maxEntryBytes {
		t.Fatalf("readEntry read %d bytes, want the %d-byte bound to be reached and stop", r.reads, maxEntryBytes)
	}
	if got := errorCode(t, out.String()); got != "bad_entry" {
		t.Fatalf("error code = %q, want bad_entry; answer=%s", got, out.String())
	}
}

func TestKeysAndRoutesReportRestartWhenHubRuns(t *testing.T) {
	newHubCfg := func(t *testing.T, extra string) string {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		t.Cleanup(srv.Close)
		bind := strings.TrimPrefix(srv.URL, "http://")
		return writeCfg(t, fmt.Sprintf(`{"bind":%q,"ollama":[{"name":"local"}]%s}`, bind, extra))
	}
	cases := []struct {
		name  string
		extra string
		args  func(path string) []string
		check func(t *testing.T, cfg *config.Config)
	}{
		{
			"keys add", "",
			func(p string) []string {
				return []string{"keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", "-config", p, "-json"}
			},
			func(t *testing.T, cfg *config.Config) {
				if len(cfg.Keys) != 1 || cfg.Keys[0].Name != "laptop" {
					t.Fatalf("keys = %+v", cfg.Keys)
				}
			},
		},
		{
			"keys rm", `,"keys":[{"name":"laptop","token_env":"LAPTOP_TOKEN"}]`,
			func(p string) []string { return []string{"keys", "rm", "-name", "laptop", "-config", p, "-json"} },
			func(t *testing.T, cfg *config.Config) {
				if len(cfg.Keys) != 0 {
					t.Fatalf("keys = %+v", cfg.Keys)
				}
			},
		},
		{
			"routes add", "",
			func(p string) []string {
				return []string{"routes", "add", "-model", "qwen", "-chain", "a,b", "-on", "start_failed", "-config", p, "-json"}
			},
			func(t *testing.T, cfg *config.Config) {
				if len(cfg.Routes) != 1 || cfg.Routes[0].Model != "qwen" {
					t.Fatalf("routes = %+v", cfg.Routes)
				}
			},
		},
		{
			"routes rm", `,"routes":[{"model":"qwen","chain":["a"],"on":["start_failed"]}]`,
			func(p string) []string { return []string{"routes", "rm", "-model", "qwen", "-config", p, "-json"} },
			func(t *testing.T, cfg *config.Config) {
				if len(cfg.Routes) != 0 {
					t.Fatalf("routes = %+v", cfg.Routes)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := newHubCfg(t, tc.extra)
			code, out, stderr := run(tc.args(path)...)
			if code != exitOK {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			v := decode(t, out)
			if v["applied"] != "file" || v["restart_required"] != true {
				t.Fatalf("answer = %s, want applied=file restart_required=true", out)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, cfg)
		})
	}
}

func TestKeysAndRoutesValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		args     func(path string) []string
		wantExit int
		wantCode string
	}{
		{
			"unknown trigger",
			func(p string) []string {
				return []string{"routes", "add", "-model", "m", "-chain", "a", "-on", "timeout", "-config", p, "-json"}
			},
			exitConfig, "invalid_config",
		},
		{
			"empty chain from whitespace",
			func(p string) []string {
				return []string{"routes", "add", "-model", "m", "-chain", " ", "-config", p, "-json"}
			},
			exitConfig, "invalid_config",
		},
		{
			"empty chain entry",
			func(p string) []string {
				return []string{"routes", "add", "-model", "m", "-chain", "a,,b", "-config", p, "-json"}
			},
			exitUsage, "usage",
		},
		{
			"keys add missing env",
			func(p string) []string {
				return []string{"keys", "add", "-name", "laptop", "-config", p, "-json"}
			},
			exitUsage, "usage",
		},
		{
			"keys add missing name",
			func(p string) []string {
				return []string{"keys", "add", "-env", "LAPTOP_TOKEN", "-config", p, "-json"}
			},
			exitUsage, "usage",
		},
		{
			"keys add unknown scope word",
			func(p string) []string {
				return []string{"keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", "-scope", "bogus", "-config", p, "-json"}
			},
			exitConfig, "invalid_config",
		},
		{
			"keys rm unknown",
			func(p string) []string {
				return []string{"keys", "rm", "-name", "nope", "-config", p, "-json"}
			},
			exitConfig, "no_such_key",
		},
		{
			"routes rm unknown",
			func(p string) []string {
				return []string{"routes", "rm", "-model", "nope", "-config", p, "-json"}
			},
			exitConfig, "no_such_route",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeCfg(t, oneBackend)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			code, out, stderr := run(tc.args(path)...)
			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", code, tc.wantExit, out, stderr)
			}
			if got := errorCode(t, out); got != tc.wantCode {
				t.Fatalf("error code = %q, want %q; answer=%s", got, tc.wantCode, out)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("a refused edit changed the config file")
			}
		})
	}
}

func TestJSONStdoutIsExactlyOneObject(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) (args []string, stdin string)
		want  int
	}{
		{
			"validate ok",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"validate", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"validate invalid",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, `{"ollama":[{"name":"local"}],"nope":1}`)
				return []string{"validate", "-config", p, "-json"}, ""
			},
			exitConfig,
		},
		{
			"validate missing file",
			func(t *testing.T) ([]string, string) {
				p := filepath.Join(t.TempDir(), "absent.json")
				return []string{"validate", "-config", p, "-json"}, ""
			},
			exitFailed,
		},
		{
			"schema",
			func(t *testing.T) ([]string, string) { return []string{"schema"}, "" },
			exitOK,
		},
		{
			"init ok",
			func(t *testing.T) ([]string, string) {
				p := filepath.Join(t.TempDir(), "hub.json")
				return []string{"init", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"init exists",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"init", "-config", p, "-json"}, ""
			},
			exitFailed,
		},
		{
			"backends list",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, twoBackends)
				return []string{"backends", "list", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"backends add offline",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, twoBackends)
				entry := entryJSON(t, "node", map[string]any{"name": "desk2", "base_url": "http://10.0.0.3:11435"})
				return []string{"backends", "add", "-f", "-", "-offline", "-config", p, "-json"}, entry
			},
			exitOK,
		},
		{
			"backends add missing -f",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, twoBackends)
				return []string{"backends", "add", "-config", p, "-json"}, ""
			},
			exitUsage,
		},
		{
			"backends rm last",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"backends", "rm", "-kind", "ollama", "-name", "local", "-config", p, "-json"}, ""
			},
			exitConfig,
		},
		{
			"backends test probe failed",
			func(t *testing.T) ([]string, string) {
				missing := filepath.Join(t.TempDir(), "missing.gguf")
				entry := entryJSON(t, "llamacpp", map[string]any{
					"name": "gpu", "binary": "llama-server",
					"models": []any{map[string]any{"id": "m", "path": missing, "port": 18093}},
				})
				return []string{"backends", "test", "-f", "-", "-offline", "-json"}, entry
			},
			exitFailed,
		},
		{
			"keys list",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"keys", "list", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"keys add",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"keys", "add", "-name", "laptop", "-env", "LAPTOP_TOKEN", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"keys rm unknown",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"keys", "rm", "-name", "nope", "-config", p, "-json"}, ""
			},
			exitConfig,
		},
		{
			"routes list",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"routes", "list", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"routes add",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"routes", "add", "-model", "qwen", "-chain", "a", "-config", p, "-json"}, ""
			},
			exitOK,
		},
		{
			"routes rm unknown",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, oneBackend)
				return []string{"routes", "rm", "-model", "nope", "-config", p, "-json"}, ""
			},
			exitConfig,
		},
		{
			"status ok",
			func(t *testing.T) ([]string, string) {
				srv := hubStateStub(t, "sesame")
				t.Cleanup(srv.Close)
				return []string{"status", "-url", srv.URL, "-token", "sesame", "-json"}, ""
			},
			exitOK,
		},
		{
			"status auth refusal",
			func(t *testing.T) ([]string, string) {
				srv := hubStateStub(t, "sesame")
				t.Cleanup(srv.Close)
				return []string{"status", "-url", srv.URL, "-token", "wrong", "-json"}, ""
			},
			exitAuth,
		},
		{
			"status unreachable",
			func(t *testing.T) ([]string, string) {
				return []string{"status", "-url", "http://" + closedLoopbackAddr(t), "-json"}, ""
			},
			exitFailed,
		},
		{
			"models ok",
			func(t *testing.T) ([]string, string) {
				srv := hubStateStub(t, "")
				t.Cleanup(srv.Close)
				return []string{"models", "-url", srv.URL, "-json"}, ""
			},
			exitOK,
		},
		{
			"doctor healthy",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, `{"bind":"127.0.0.1:1","nodes":[{"name":"desk","base_url":"http://10.0.0.2:11435"}]}`)
				return []string{"doctor", "-config", p, "-probe=false", "-json"}, ""
			},
			exitOK,
		},
		{
			"doctor unhealthy",
			func(t *testing.T) ([]string, string) {
				p := writeCfg(t, `{"bind":"127.0.0.1:1","nodes":[{"name":"desk","base_url":"http://127.0.0.1:1"}]}`)
				return []string{"doctor", "-config", p, "-json"}, ""
			},
			exitFailed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, stdin := tc.setup(t)
			code, out, stderr := runIn(stdin, args...)
			if code != tc.want {
				t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", code, tc.want, out, stderr)
			}
			dec := json.NewDecoder(strings.NewReader(out))
			var v map[string]any
			if err := dec.Decode(&v); err != nil {
				t.Fatalf("stdout is not a JSON object: %v\nstdout=%q stderr=%q", err, out, stderr)
			}
			if v == nil {
				t.Fatalf("stdout decoded to null: %q", out)
			}
			var extra any
			if err := dec.Decode(&extra); err != io.EOF {
				t.Fatalf("stdout has more than one JSON value or trailing junk: err=%v stdout=%q", err, out)
			}
		})
	}
}
