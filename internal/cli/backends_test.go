package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

func runIn(stdin string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// entryJSON is one backend entry as a caller would write it.
func entryJSON(t *testing.T, kind string, spec any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"kind": kind, "spec": spec})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// adminCalls records what a stubbed hub was asked to do.
type adminCalls struct {
	mu        sync.Mutex
	saved     [][]byte
	deleted   []string
	testReply string
}

func (c *adminCalls) savedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.saved)
}

func (c *adminCalls) deletedAt(i int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deleted[i]
}

// adminStub is a hub that answers healthz and records the admin calls. code
// and answer are what the write routes reply with; a test that wants a failure
// diagnosis from the test route sets rec.testReply first.
func adminStub(t *testing.T, code int, answer string) (*httptest.Server, *adminCalls) {
	t.Helper()
	rec := &adminCalls{}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/hub/v1/backends", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.saved = append(rec.saved, body)
		rec.mu.Unlock()
		w.WriteHeader(code)
		_, _ = w.Write([]byte(answer))
	})
	mux.HandleFunc("/hub/v1/backends/{kind}/{name}", func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.deleted = append(rec.deleted, r.PathValue("kind")+"/"+r.PathValue("name"))
		rec.mu.Unlock()
		w.WriteHeader(code)
		_, _ = w.Write([]byte(answer))
	})
	mux.HandleFunc("/hub/v1/backends/test", func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		reply := rec.testReply
		rec.mu.Unlock()
		if reply == "" {
			reply = `{"ok":true,"latency_ms":3,"count":1,"models":["m"],"checked":"models"}`
		}
		_, _ = w.Write([]byte(reply))
	})
	return httptest.NewServer(mux), rec
}

const twoBackends = `{"bind":"127.0.0.1:1","ollama":[{"name":"local"}],
	"nodes":[{"name":"desk","base_url":"http://10.0.0.2:11435"}]}`

func TestBackendsAddLiveAppliesThroughTheHub(t *testing.T) {
	srv, rec := adminStub(t, http.StatusOK, `{"ok":true}`)
	defer srv.Close()
	cfgPath := filepath.Join(t.TempDir(), "hub.json")

	entry := entryJSON(t, "node", map[string]any{"name": "desk", "base_url": "http://10.0.0.2:11435"})
	code, out, stderr := runIn(entry, "backends", "add", "-f", "-", "-url", srv.URL, "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["applied"] != "live" || v["name"] != "desk" {
		t.Fatalf("answer = %s", out)
	}
	if rec.savedCount() != 1 {
		t.Fatalf("the hub was not asked: %d calls", rec.savedCount())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatal("a live add wrote the local file as well")
	}
}

func TestBackendsAddWritesTheFileWhenNoHubAnswers(t *testing.T) {
	cfgPath := writeCfg(t, twoBackends)
	entry := entryJSON(t, "ollama", map[string]any{"name": "cloud", "base_url": "http://10.0.0.9:11434", "remote": true})

	code, out, stderr := runIn(entry, "backends", "add", "-f", "-", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["applied"] != "file" || v["restart_required"] != false {
		t.Fatalf("answer = %s", out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Ollama) != 2 || cfg.Ollama[1].Name != "cloud" || !cfg.Ollama[1].Remote {
		t.Fatalf("ollama entries = %+v", cfg.Ollama)
	}
}

func TestBackendsAddAuthRefusalLeavesTheFileAlone(t *testing.T) {
	srv, _ := adminStub(t, http.StatusUnauthorized, `{"error":{"message":"missing or invalid bearer token"}}`)
	defer srv.Close()
	cfgPath := writeCfg(t, twoBackends)
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	entry := entryJSON(t, "node", map[string]any{"name": "desk2", "base_url": "http://10.0.0.3:11435"})
	code, out, _ := runIn(entry, "backends", "add", "-f", "-", "-url", srv.URL, "-config", cfgPath, "-json")
	if code != exitAuth {
		t.Fatalf("exit %d, want %d", code, exitAuth)
	}
	if errorCode(t, out) != "auth_required" {
		t.Fatalf("answer = %s", out)
	}
	if !strings.Contains(out, "-offline") {
		t.Fatalf("the refusal does not say how to write the file instead: %s", out)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a refused live add changed the file")
	}
}

func TestBackendsAddRefusesABadEntryWithoutWriting(t *testing.T) {
	cfgPath := writeCfg(t, twoBackends)
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	code, out, _ := runIn(`{"kind":"ollama"}`, "backends", "add", "-f", "-", "-config", cfgPath, "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "bad_entry" {
		t.Fatalf("answer = %s", out)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a refused entry changed the file")
	}
}

func TestBackendsListAnswersFromTheFile(t *testing.T) {
	cfgPath := writeCfg(t, twoBackends)
	code, out, stderr := run("backends", "list", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	list, ok := v["backends"].([]any)
	if !ok || len(list) != 2 {
		t.Fatalf("backends = %v", v["backends"])
	}
	first := list[0].(map[string]any)
	if first["kind"] != "ollama" || first["spec"].(map[string]any)["name"] != "local" {
		t.Fatalf("first entry = %v", first)
	}

	code, out, _ = run("backends", "list", "-config", cfgPath)
	if code != exitOK || !strings.Contains(out, "ollama/local") || !strings.Contains(out, "node/desk  http://10.0.0.2:11435") {
		t.Fatalf("text listing = %q", out)
	}
}

func TestBackendsRemoveLive(t *testing.T) {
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
	if v["applied"] != "live" {
		t.Fatalf("answer = %s", out)
	}
	if got := rec.deletedAt(0); got != "node/desk" {
		t.Fatalf("the hub was asked to delete %q", got)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a live remove wrote the local file as well")
	}
}

func TestBackendsRemoveWritesTheFileWhenNoHubAnswers(t *testing.T) {
	cfgPath := writeCfg(t, twoBackends)
	code, out, stderr := run("backends", "rm", "-kind", "node", "-name", "desk", "-config", cfgPath, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if v := decode(t, out); v["applied"] != "file" {
		t.Fatalf("answer = %s", out)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Nodes) != 0 || len(cfg.Ollama) != 1 {
		t.Fatalf("config after remove = %+v", cfg)
	}
}

func TestBackendsRemoveRefusesTheLastBackend(t *testing.T) {
	cfgPath := writeCfg(t, `{"bind":"127.0.0.1:1","ollama":[{"name":"local"}]}`)
	code, out, _ := run("backends", "rm", "-kind", "ollama", "-name", "local", "-config", cfgPath, "-json")
	if code != exitConfig {
		t.Fatalf("exit %d, want %d", code, exitConfig)
	}
	if errorCode(t, out) != "last_backend" {
		t.Fatalf("answer = %s", out)
	}
	if cfg, err := config.Load(cfgPath); err != nil || len(cfg.Ollama) != 1 {
		t.Fatalf("the refused remove changed the file: %+v, %v", cfg, err)
	}
}

func TestBackendsTestProbesLocally(t *testing.T) {
	dir := t.TempDir()
	gguf := filepath.Join(dir, "m.gguf")
	if err := os.WriteFile(gguf, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := entryJSON(t, "llamacpp", map[string]any{
		"name":   "gpu",
		"binary": "llama-server",
		"models": []any{map[string]any{"id": "m", "path": gguf, "port": 18090}},
	})
	code, out, stderr := runIn(entry, "backends", "test", "-f", "-", "-offline", "-config", filepath.Join(dir, "hub.json"), "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	v := decode(t, out)
	if v["ok"] != true || v["count"].(float64) != 1 || v["checked"] != "models" {
		t.Fatalf("answer = %s", out)
	}
	if models := v["models"].([]any); len(models) != 1 || models[0] != "m" {
		t.Fatalf("models = %v", v["models"])
	}
}

func TestBackendsTestReportsAnEntryThatCannotBuild(t *testing.T) {
	entry := entryJSON(t, "llamacpp", map[string]any{
		"name":   "gpu",
		"binary": "llama-server",
		"models": []any{map[string]any{"id": "m", "path": filepath.Join(t.TempDir(), "missing.gguf"), "port": 18091}},
	})
	code, out, _ := runIn(entry, "backends", "test", "-f", "-", "-offline", "-json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d", code, exitFailed)
	}
	if errorCode(t, out) != "probe_failed" {
		t.Fatalf("answer = %s", out)
	}
}

func TestBackendsTestNeedsNoConfigFile(t *testing.T) {
	dir := t.TempDir()
	gguf := filepath.Join(dir, "m.gguf")
	if err := os.WriteFile(gguf, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := entryJSON(t, "llamacpp", map[string]any{
		"name":   "gpu",
		"binary": "llama-server",
		"models": []any{map[string]any{"id": "m", "path": gguf, "port": 18092}},
	})
	missingCfg := filepath.Join(dir, "no-hub.json")
	code, out, stderr := runIn(entry, "backends", "test", "-f", "-", "-config", missingCfg, "-json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if v := decode(t, out); v["ok"] != true || v["count"].(float64) != 1 {
		t.Fatalf("answer = %s", out)
	}
}

func TestBackendsTestReportsTheHubsDiagnosis(t *testing.T) {
	srv, rec := adminStub(t, http.StatusOK, `{"ok":true}`)
	defer srv.Close()
	rec.testReply = `{"ok":false,"error":"dial tcp 10.0.0.2:11435: connection refused"}`

	entry := entryJSON(t, "node", map[string]any{"name": "desk", "base_url": "http://10.0.0.2:11435"})
	code, out, _ := runIn(entry, "backends", "test", "-f", "-", "-url", srv.URL, "-json")
	if code != exitFailed {
		t.Fatalf("exit %d, want %d", code, exitFailed)
	}
	if errorCode(t, out) != "probe_failed" || !strings.Contains(out, "connection refused") {
		t.Fatalf("answer = %s", out)
	}
}
