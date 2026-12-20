// Command e2e proves the real modelmux and fake-model binaries work together
// end to end: a temp hub.json, a hub child on free loopback ports, the
// modelmux CLI against that live hub, and the HTTP surfaces a client and an
// operator use. Exit 0 means every check passed; exit 1 prints the first
// failure, the per-section counts and the tail of the hub log.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// checkFailure is one assertion that did not hold. The section is the line a
// reader looks for in the summary, what names the assertion, and got/want say
// what happened instead of it.
type checkFailure struct {
	section string
	what    string
	got     string
	want    string
}

func (f *checkFailure) Error() string {
	return fmt.Sprintf("[%s] %s: got %q, want %q", f.section, f.what, f.got, f.want)
}

type e2e struct {
	root        string
	dir         string
	ggufPath    string
	hubPath     string
	logPath     string
	logFile     *os.File
	modelmuxBin string
	fakeModel   string

	hubPort   int
	modelPort int
	base      string

	adminToken  string
	viewerToken string

	hubCmd  *exec.Cmd
	hubDone chan error

	client *http.Client

	// order fixes the summary line order; total/passed are per section name.
	order  []string
	total  map[string]int
	passed map[string]int
}

// The ports the session's fixture hub uses; this script must never bind them.
const (
	fixturePortA = 11435
	fixturePortB = 11436
)

func main() {
	os.Exit(run())
}

func run() int {
	started := time.Now()
	e, err := newE2E()
	if err != nil {
		fmt.Println("FAIL [setup]", err)
		return 1
	}
	defer os.RemoveAll(e.dir)

	if err := e.buildBinaries(); err != nil {
		return e.reportFailure(err, started)
	}
	if err := e.writeFixtures(); err != nil {
		return e.reportFailure(err, started)
	}
	if err := e.startHub(); err != nil {
		return e.reportFailure(err, started)
	}
	defer e.stopHub()

	if err := e.cliChecks(); err != nil {
		return e.reportFailure(err, started)
	}
	if err := e.httpChecks(); err != nil {
		return e.reportFailure(err, started)
	}
	if err := e.ollamaChecks(); err != nil {
		return e.reportFailure(err, started)
	}
	if err := e.opsChecks(); err != nil {
		return e.reportFailure(err, started)
	}
	if err := e.maintenanceChecks(); err != nil {
		return e.reportFailure(err, started)
	}

	e.printSummary()
	fmt.Printf("E2E PASS: %d/%d checks in %s\n", e.grandPassed(), e.grandTotal(), time.Since(started).Round(time.Millisecond))
	return 0
}

func newE2E() (*e2e, error) {
	root, err := findRepoRoot()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "modelmux-e2e-*")
	if err != nil {
		return nil, fmt.Errorf("temp dir: %w", err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("temp dir path: %w", err)
	}
	return &e2e{
		root:    root,
		dir:     abs,
		hubPath: filepath.Join(abs, "hub.json"),
		logPath: filepath.Join(abs, "hub.log"),
		order:   []string{"build", "setup", "hub", "cli", "http", "ollama", "ops", "maintenance"},
		total:   map[string]int{},
		passed:  map[string]int{},
		client:  &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// findRepoRoot walks up from the working directory to the module root, so the
// command works from the repo root or any folder inside it.
func findRepoRoot() (string, error) {
	start, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := start
	for {
		if st, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !st.IsDir() {
			if st2, err := os.Stat(filepath.Join(dir, "cmd", "modelmux")); err == nil && st2.IsDir() {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod + cmd/modelmux above %s; run from the modelmux repo", start)
		}
		dir = parent
	}
}

// check records one assertion. On success it counts toward the section; on
// failure it returns the detail the top level prints.
func (e *e2e) check(section, what string, ok bool, got, want string) error {
	e.total[section]++
	if ok {
		e.passed[section]++
		return nil
	}
	return &checkFailure{section: section, what: what, got: got, want: want}
}

// fail records a failed assertion that had no meaningful "got" comparison.
func (e *e2e) fail(section, what, got, want string) error {
	e.total[section]++
	return &checkFailure{section: section, what: what, got: got, want: want}
}

func (e *e2e) grandTotal() int {
	n := 0
	for _, v := range e.total {
		n += v
	}
	return n
}

func (e *e2e) grandPassed() int {
	n := 0
	for _, v := range e.passed {
		n += v
	}
	return n
}

func (e *e2e) printSummary() {
	for _, sec := range e.order {
		if e.total[sec] == 0 {
			continue
		}
		fmt.Printf("%s: %d/%d checks passed\n", sec, e.passed[sec], e.total[sec])
	}
}

func (e *e2e) reportFailure(err error, started time.Time) int {
	fmt.Println()
	var cf *checkFailure
	if errors.As(err, &cf) {
		fmt.Printf("FAIL [%s] %s\n", cf.section, cf.what)
		fmt.Printf("  got:  %s\n", clip(cf.got, 2000))
		fmt.Printf("  want: %s\n", clip(cf.want, 1000))
	} else {
		fmt.Printf("FAIL %v\n", err)
	}
	e.printSummary()
	fmt.Printf("E2E FAIL after %s\n", time.Since(started).Round(time.Millisecond))
	e.printHubLogTail(20)
	return 1
}

func (e *e2e) printHubLogTail(n int) {
	if e.logPath == "" {
		return
	}
	data, err := os.ReadFile(e.logPath)
	if err != nil {
		fmt.Printf("--- hub log unavailable: %v ---\n", err)
		return
	}
	text := strings.TrimRight(string(data), "\r\n")
	if text == "" {
		fmt.Println("--- hub log is empty ---")
		return
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	fmt.Printf("--- hub log (last %d lines) ---\n", len(lines))
	for _, line := range lines {
		fmt.Println(line)
	}
	fmt.Println("--- end hub log ---")
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}

// cleanEnvNames are removed from the inherited environment before a child
// starts, so the fixture's tokens come only from what this script sets (a
// parent shell holding them would otherwise leak into the no-token check).
var cleanEnvNames = []string{"E2E_ADMIN_TOKEN", "E2E_VIEWER_TOKEN", "MODELMUX_TOKEN", "MODELMUX_CONFIG"}

// buildEnv returns the current environment minus the names above and any name
// in extra, then appends extra. Names are matched case-insensitively because
// Windows environment names are.
func buildEnv(extra ...string) []string {
	dropped := append([]string(nil), cleanEnvNames...)
	for _, kv := range extra {
		name, _, _ := strings.Cut(kv, "=")
		dropped = append(dropped, name)
	}
	out := make([]string, 0, len(os.Environ())+len(extra))
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		skip := false
		for _, d := range dropped {
			if strings.EqualFold(name, d) {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

// freePort hands out an unused loopback port, never one of the fixture hub's.
func freePort() (int, error) {
	for i := 0; i < 30; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if port == fixturePortA || port == fixturePortB {
			continue
		}
		return port, nil
	}
	return 0, fmt.Errorf("could not allocate a loopback port outside %d/%d", fixturePortA, fixturePortB)
}

func randomToken(prefix string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func (e *e2e) buildBinaries() error {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	e.modelmuxBin = filepath.Join(e.dir, "modelmux"+exe)
	e.fakeModel = filepath.Join(e.dir, "fake-model"+exe)
	builds := []struct {
		pkg string
		out string
	}{
		{"./cmd/modelmux", e.modelmuxBin},
		{"./cmd/fake-model", e.fakeModel},
	}
	for _, b := range builds {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		cmd := exec.CommandContext(ctx, "go", "build", "-o", b.out, b.pkg)
		cmd.Dir = e.root
		out, err := cmd.CombinedOutput()
		cancel()
		got := ""
		if err != nil {
			got = fmt.Sprintf("%v: %s", err, clip(strings.TrimSpace(string(out)), 1500))
		}
		if cerr := e.check("build", "go build "+b.pkg, err == nil, got, "exit 0"); cerr != nil {
			return cerr
		}
	}
	return nil
}

func (e *e2e) writeFixtures() error {
	const sec = "setup"

	admin, err := randomToken("adm_")
	if err != nil {
		return e.fail(sec, "generate admin token", err.Error(), "random bytes")
	}
	viewer, err := randomToken("view_")
	if err != nil {
		return e.fail(sec, "generate viewer token", err.Error(), "random bytes")
	}
	e.adminToken, e.viewerToken = admin, viewer

	e.ggufPath = filepath.Join(e.dir, "ignored.gguf")
	if err := os.WriteFile(e.ggufPath, []byte("GGUF e2e fixture\n"), 0o600); err != nil {
		return e.fail(sec, "write ignored.gguf", err.Error(), "a non-empty file")
	}
	st, err := os.Stat(e.ggufPath)
	if cerr := e.check(sec, "temp GGUF is non-empty", err == nil && st.Size() > 0, fmt.Sprintf("err=%v", err), "size > 0"); cerr != nil {
		return cerr
	}

	hubPort, err := freePort()
	if err != nil {
		return e.fail(sec, "allocate free hub port", err.Error(), "a free loopback port")
	}
	modelPort, err := freePort()
	if err != nil {
		return e.fail(sec, "allocate free model port", err.Error(), "a free loopback port")
	}
	for modelPort == hubPort {
		modelPort, err = freePort()
		if err != nil {
			return e.fail(sec, "allocate free model port", err.Error(), "a free loopback port")
		}
	}
	e.hubPort, e.modelPort = hubPort, modelPort
	e.base = fmt.Sprintf("http://127.0.0.1:%d", hubPort)

	cfg := map[string]any{
		"bind":      fmt.Sprintf("127.0.0.1:%d", hubPort),
		"token_env": "E2E_ADMIN_TOKEN",
		"keys": []any{
			map[string]any{"name": "viewer", "token_env": "E2E_VIEWER_TOKEN", "scope": []string{"local"}},
		},
		"llamacpp": []any{
			map[string]any{
				"name":              "gpu",
				"binary":            e.fakeModel,
				"prefix":            "gpu:",
				"idle_timeout":      "2s",
				"start_timeout":     "20s",
				"budget_mb":         8000,
				"concurrency_limit": 4,
				"models": []any{
					map[string]any{
						"id":                "qwen3-4b",
						"path":              e.ggufPath,
						"port":              modelPort,
						"ram_mb":            4000,
						"kind":              "chat",
						"aliases":           []string{"qwen"},
						"env":               map[string]string{"E2E": "1"},
						"concurrency_limit": 1,
						"metadata":          map[string]string{"note": "e2e"},
					},
				},
			},
		},
		"routes": []any{
			map[string]any{"model": "qwen3-4b", "chain": []string{"gpu:qwen3-4b"}, "on": []string{"start_failed"}},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return e.fail(sec, "encode hub.json", err.Error(), "valid JSON")
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(e.hubPath, raw, 0o600); err != nil {
		return e.fail(sec, "write hub.json", err.Error(), "the file on disk")
	}
	if cerr := e.check(sec, "hub.json written with free ports", true, "", ""); cerr != nil {
		return cerr
	}
	return nil
}

func (e *e2e) startHub() error {
	const sec = "hub"
	lf, err := os.Create(e.logPath)
	if err != nil {
		return e.fail(sec, "create hub.log", err.Error(), "a writable file")
	}
	cmd := exec.Command(e.modelmuxBin, "-config", e.hubPath)
	cmd.Dir = e.dir
	cmd.Env = buildEnv("E2E_ADMIN_TOKEN="+e.adminToken, "E2E_VIEWER_TOKEN="+e.viewerToken)
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		_ = lf.Close()
		return e.fail(sec, "start hub child", err.Error(), "the hub process running")
	}
	e.logFile = lf
	e.hubCmd = cmd
	e.hubDone = make(chan error, 1)
	go func() { e.hubDone <- cmd.Wait() }()

	probe := &http.Client{Timeout: 1 * time.Second}
	deadline := time.Now().Add(20 * time.Second)
	last := "no response yet"
	for {
		select {
		case werr := <-e.hubDone:
			// Wait was consumed here, so stopHub must not wait again.
			e.hubCmd = nil
			got := "hub exited before /healthz answered; last probe: " + last
			if werr != nil {
				got += "; wait: " + werr.Error()
			}
			return e.fail(sec, "GET /healthz answers 200 within 20s", got, "200")
		default:
		}
		resp, err := probe.Get(e.base + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return e.check(sec, "GET /healthz answers 200 within 20s", true, "", "")
			}
			last = fmt.Sprintf("status %d body %q", resp.StatusCode, strings.TrimSpace(string(body)))
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return e.fail(sec, "GET /healthz answers 200 within 20s", last, "200")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (e *e2e) stopHub() {
	if e.hubCmd != nil {
		if e.hubCmd.Process != nil {
			_ = e.hubCmd.Process.Kill()
		}
		select {
		case <-e.hubDone:
		case <-time.After(5 * time.Second):
		}
		e.hubCmd = nil
	}
	if e.logFile != nil {
		_ = e.logFile.Close()
		e.logFile = nil
	}
}

type cliResult struct {
	stdout string
	stderr string
	code   int
}

// runCLI executes the built modelmux binary with a cleaned environment plus
// env, stdin when non-empty, and turns its exit status into code.
func (e *e2e) runCLI(env []string, stdin string, args ...string) (cliResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.modelmuxBin, args...)
	cmd.Dir = e.root
	cmd.Env = buildEnv(env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	res := cliResult{stdout: out.String(), stderr: errb.String()}
	if err == nil {
		return res, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.code = ee.ExitCode()
		return res, nil
	}
	return res, err
}

func cliGot(r cliResult) string {
	return fmt.Sprintf("exit=%d stdout=%s stderr=%s",
		r.code, clip(strings.TrimSpace(r.stdout), 600), clip(strings.TrimSpace(r.stderr), 400))
}

func decodeJSON(data []byte, v any) error {
	return json.NewDecoder(bytes.NewReader(data)).Decode(v)
}

// configView is GET /hub/v1/config's shape, narrowed to the entries the
// checks read.
type configView struct {
	Path     string `json:"path"`
	Bind     string `json:"bind"`
	Backends []struct {
		Kind string          `json:"kind"`
		Spec json.RawMessage `json:"spec"`
	} `json:"backends"`
}

func (c configView) findSpec(kind, name string) (json.RawMessage, bool) {
	for _, b := range c.Backends {
		if b.Kind != kind {
			continue
		}
		var n struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(b.Spec, &n) == nil && n.Name == name {
			return b.Spec, true
		}
	}
	return nil, false
}

type modelSpecView struct {
	ID               string            `json:"id"`
	Kind             string            `json:"kind"`
	Aliases          []string          `json:"aliases"`
	Env              map[string]string `json:"env"`
	Metadata         map[string]string `json:"metadata"`
	ConcurrencyLimit *int              `json:"concurrency_limit"`
}

type llamaSpecView struct {
	Name             string          `json:"name"`
	Prefix           string          `json:"prefix"`
	IdleTimeout      string          `json:"idle_timeout"`
	StartTimeout     string          `json:"start_timeout"`
	BudgetMB         int             `json:"budget_mb"`
	ConcurrencyLimit int             `json:"concurrency_limit"`
	Models           []modelSpecView `json:"models"`
}

func findModel(spec llamaSpecView, id string) (modelSpecView, bool) {
	for _, m := range spec.Models {
		if m.ID == id {
			return m, true
		}
	}
	return modelSpecView{}, false
}

func (c configView) llamaModel(backend, model string) (modelSpecView, bool) {
	raw, ok := c.findSpec("llamacpp", backend)
	if !ok {
		return modelSpecView{}, false
	}
	var spec llamaSpecView
	if json.Unmarshal(raw, &spec) != nil {
		return modelSpecView{}, false
	}
	return findModel(spec, model)
}

type backendEditResult struct {
	OK              bool   `json:"ok"`
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Applied         string `json:"applied"`
	RestartRequired *bool  `json:"restart_required"`
}

func (e *e2e) cliChecks() error {
	const sec = "cli"
	adminEnv := []string{"E2E_ADMIN_TOKEN=" + e.adminToken}

	// validate -config hub.json -json
	r, err := e.runCLI(nil, "", "validate", "-config", e.hubPath, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux validate", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "validate exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var val struct {
		OK       bool `json:"ok"`
		Backends int  `json:"backends"`
	}
	valErr := decodeJSON([]byte(r.stdout), &val)
	if cerr := e.check(sec, "validate -json reports ok with one backend",
		valErr == nil && val.OK && val.Backends == 1, cliGot(r), `{"ok":true,"backends":1}`); cerr != nil {
		return cerr
	}

	// status with the admin token
	r, err = e.runCLI(adminEnv, "", "status", "-config", e.hubPath, "-url", e.base, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux status", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "status with admin token exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var st struct {
		OK    bool `json:"ok"`
		State struct {
			Machine struct {
				Version string `json:"version"`
			} `json:"machine"`
			Models []struct {
				ID     string `json:"id"`
				Loaded bool   `json:"loaded"`
			} `json:"models"`
		} `json:"state"`
	}
	stErr := decodeJSON([]byte(r.stdout), &st)
	statusIDs := make([]string, 0, len(st.State.Models))
	for _, m := range st.State.Models {
		statusIDs = append(statusIDs, m.ID)
	}
	if cerr := e.check(sec, "status -json parses with machine version and gpu:qwen3-4b in state",
		stErr == nil && st.OK && st.State.Machine.Version != "" && slices.Contains(statusIDs, "gpu:qwen3-4b"),
		fmt.Sprintf("decode=%v stdout=%s", stErr, clip(strings.TrimSpace(r.stdout), 800)),
		`ok:true, state.machine.version, state.models containing gpu:qwen3-4b`); cerr != nil {
		return cerr
	}

	// status without any token -> exit 4
	r, err = e.runCLI(nil, "", "status", "-config", e.hubPath, "-url", e.base, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux status without token", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "status without token exits 4", r.code == 4, cliGot(r), "exit 4"); cerr != nil {
		return cerr
	}
	var authEnv struct {
		OK    bool `json:"ok"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	authErr := decodeJSON([]byte(r.stdout), &authEnv)
	if cerr := e.check(sec, "status without token reports error code auth_required",
		authErr == nil && !authEnv.OK && authEnv.Error.Code == "auth_required",
		cliGot(r), `{"ok":false,"error":{"code":"auth_required"}}`); cerr != nil {
		return cerr
	}

	// models -json lists the prefixed id and its alias
	r, err = e.runCLI(adminEnv, "", "models", "-config", e.hubPath, "-url", e.base, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux models", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "models -json exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var ml struct {
		OK     bool `json:"ok"`
		Models struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		} `json:"models"`
	}
	mlErr := decodeJSON([]byte(r.stdout), &ml)
	modelIDs := make([]string, 0, len(ml.Models.Data))
	for _, m := range ml.Models.Data {
		modelIDs = append(modelIDs, m.ID)
	}
	if cerr := e.check(sec, "models -json lists gpu:qwen3-4b",
		mlErr == nil && ml.OK && slices.Contains(modelIDs, "gpu:qwen3-4b"),
		fmt.Sprintf("decode=%v ids=%v", mlErr, modelIDs), `ids containing "gpu:qwen3-4b"`); cerr != nil {
		return cerr
	}
	if cerr := e.check(sec, "models -json lists alias qwen",
		slices.Contains(modelIDs, "qwen"), fmt.Sprintf("ids=%v", modelIDs), `ids containing "qwen"`); cerr != nil {
		return cerr
	}

	// doctor -probe=true against the live configuration
	r, err = e.runCLI(nil, "", "doctor", "-config", e.hubPath, "-probe=true", "-json")
	if err != nil {
		return e.fail(sec, "run modelmux doctor", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "doctor -probe=true exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var doc struct {
		OK       bool `json:"ok"`
		Healthy  bool `json:"healthy"`
		Backends []struct {
			Name   string `json:"name"`
			OK     bool   `json:"ok"`
			Models int    `json:"models"`
		} `json:"backends"`
	}
	docErr := decodeJSON([]byte(r.stdout), &doc)
	docOK := false
	docModels := -1
	for _, b := range doc.Backends {
		if b.Name == "gpu" {
			docOK = b.OK
			docModels = b.Models
		}
	}
	if cerr := e.check(sec, "doctor reports healthy with probed backend gpu (1 model)",
		docErr == nil && doc.OK && doc.Healthy && docOK && docModels == 1,
		fmt.Sprintf("decode=%v stdout=%s stderr=%s", docErr, clip(strings.TrimSpace(r.stdout), 800), clip(strings.TrimSpace(r.stderr), 400)),
		`healthy:true, backends[gpu].ok:true, models:1`); cerr != nil {
		return cerr
	}

	// live edit: backends add an unreachable ollama entry
	extraEntry := `{"kind":"ollama","spec":{"name":"extra","base_url":"http://127.0.0.1:1"}}`
	r, err = e.runCLI(adminEnv, extraEntry, "backends", "add", "-f", "-", "-config", e.hubPath, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux backends add extra", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "backends add extra exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var addRes backendEditResult
	addErr := decodeJSON([]byte(r.stdout), &addRes)
	if cerr := e.check(sec, "backends add extra is applied:live",
		addErr == nil && addRes.OK && addRes.Applied == "live" && addRes.RestartRequired != nil && !*addRes.RestartRequired,
		cliGot(r), `{"ok":true,"applied":"live","restart_required":false}`); cerr != nil {
		return cerr
	}

	res, err := e.request(sec, "GET /hub/v1/config after add extra", http.MethodGet, "/hub/v1/config", e.adminToken, "")
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "GET /hub/v1/config after add answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), "200"); cerr != nil {
		return cerr
	}
	var cv configView
	cvErr := decodeJSON(res.body, &cv)
	_, hasExtra := cv.findSpec("ollama", "extra")
	if cerr := e.check(sec, "hub config contains ollama extra after add", cvErr == nil && hasExtra,
		fmt.Sprintf("decode=%v body=%s", cvErr, clip(string(res.body), 800)), `an ollama backend named "extra"`); cerr != nil {
		return cerr
	}

	// live edit: backends rm extra
	r, err = e.runCLI(adminEnv, "", "backends", "rm", "-kind", "ollama", "-name", "extra", "-config", e.hubPath, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux backends rm extra", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "backends rm extra exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var rmRes backendEditResult
	rmErr := decodeJSON([]byte(r.stdout), &rmRes)
	if cerr := e.check(sec, "backends rm extra is applied:live",
		rmErr == nil && rmRes.OK && rmRes.Applied == "live" && rmRes.RestartRequired != nil && !*rmRes.RestartRequired,
		cliGot(r), `{"ok":true,"applied":"live","restart_required":false}`); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "GET /hub/v1/config after rm extra", http.MethodGet, "/hub/v1/config", e.adminToken, "")
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "GET /hub/v1/config after rm answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d", res.status), "200"); cerr != nil {
		return cerr
	}
	var cv2 configView
	cv2Err := decodeJSON(res.body, &cv2)
	_, stillExtra := cv2.findSpec("ollama", "extra")
	if cerr := e.check(sec, "hub config no longer contains extra", cv2Err == nil && !stillExtra,
		fmt.Sprintf("decode=%v body=%s", cv2Err, clip(string(res.body), 800)), "no ollama backend named extra"); cerr != nil {
		return cerr
	}
	gpuModel, gpuOK := cv2.llamaModel("gpu", "qwen3-4b")
	if cerr := e.check(sec, "live config keeps gpu aliases/env/metadata untouched after live edits",
		gpuOK && slices.Equal(gpuModel.Aliases, []string{"qwen"}) && gpuModel.Env["E2E"] == "1" && gpuModel.Metadata["note"] == "e2e",
		fmt.Sprintf("found=%v aliases=%v env=%v metadata=%v", gpuOK, gpuModel.Aliases, gpuModel.Env, gpuModel.Metadata),
		`aliases ["qwen"], env {"E2E":"1"}, metadata {"note":"e2e"}`); cerr != nil {
		return cerr
	}
	limitText := "nil"
	if gpuModel.ConcurrencyLimit != nil {
		limitText = fmt.Sprint(*gpuModel.ConcurrencyLimit)
	}
	if cerr := e.check(sec, "live config keeps gpu model concurrency_limit 1",
		gpuOK && gpuModel.ConcurrencyLimit != nil && *gpuModel.ConcurrencyLimit == 1,
		"concurrency_limit="+limitText, "1"); cerr != nil {
		return cerr
	}

	// file-only edit: routes add while the hub runs -> applied:file, restart_required:true
	r, err = e.runCLI(nil, "", "routes", "add", "-model", "extra-model", "-chain", "gpu:qwen3-4b", "-on", "http_error", "-config", e.hubPath, "-json")
	if err != nil {
		return e.fail(sec, "run modelmux routes add extra-model", err.Error(), "the CLI to start")
	}
	if cerr := e.check(sec, "routes add exits 0", r.code == 0, cliGot(r), "exit 0"); cerr != nil {
		return cerr
	}
	var routeRes struct {
		OK              bool     `json:"ok"`
		Model           string   `json:"model"`
		Chain           []string `json:"chain"`
		On              []string `json:"on"`
		Applied         string   `json:"applied"`
		RestartRequired bool     `json:"restart_required"`
	}
	rrErr := decodeJSON([]byte(r.stdout), &routeRes)
	if cerr := e.check(sec, "routes add reports applied:file and restart_required:true",
		rrErr == nil && routeRes.OK && routeRes.Model == "extra-model" && routeRes.Applied == "file" &&
			routeRes.RestartRequired && slices.Equal(routeRes.Chain, []string{"gpu:qwen3-4b"}) && slices.Equal(routeRes.On, []string{"http_error"}),
		cliGot(r), `{"ok":true,"model":"extra-model","chain":["gpu:qwen3-4b"],"on":["http_error"],"applied":"file","restart_required":true}`); cerr != nil {
		return cerr
	}

	raw, err := os.ReadFile(e.hubPath)
	if err != nil {
		return e.fail(sec, "read hub.json after routes add", err.Error(), "the configuration file")
	}
	var disk struct {
		Routes []struct {
			Model string   `json:"model"`
			Chain []string `json:"chain"`
			On    []string `json:"on"`
		} `json:"routes"`
		LlamaCPP []llamaSpecView `json:"llamacpp"`
		Keys     []struct {
			Name     string   `json:"name"`
			TokenEnv string   `json:"token_env"`
			Scope    []string `json:"scope"`
		} `json:"keys"`
	}
	diskErr := decodeJSON(raw, &disk)
	foundNew, foundOrig := false, false
	for _, rt := range disk.Routes {
		switch rt.Model {
		case "extra-model":
			foundNew = slices.Equal(rt.Chain, []string{"gpu:qwen3-4b"}) && slices.Equal(rt.On, []string{"http_error"})
		case "qwen3-4b":
			foundOrig = slices.Equal(rt.Chain, []string{"gpu:qwen3-4b"}) && slices.Equal(rt.On, []string{"start_failed"})
		}
	}
	if cerr := e.check(sec, "hub.json on disk gains route extra-model", diskErr == nil && foundNew,
		fmt.Sprintf("decode=%v routes=%v", diskErr, disk.Routes), `route model extra-model chain [gpu:qwen3-4b] on [http_error]`); cerr != nil {
		return cerr
	}
	if cerr := e.check(sec, "hub.json on disk keeps the original qwen3-4b route", foundOrig,
		fmt.Sprintf("routes=%v", disk.Routes), `route model qwen3-4b chain [gpu:qwen3-4b] on [start_failed]`); cerr != nil {
		return cerr
	}
	diskGPU := false
	for _, l := range disk.LlamaCPP {
		if l.Name != "gpu" {
			continue
		}
		if m, ok := findModel(l, "qwen3-4b"); ok {
			diskGPU = slices.Equal(m.Aliases, []string{"qwen"}) && m.Env["E2E"] == "1" && m.Metadata["note"] == "e2e"
		}
	}
	if cerr := e.check(sec, "hub.json on disk keeps gpu aliases/env/metadata untouched", diskGPU,
		fmt.Sprintf("llamacpp=%+v", disk.LlamaCPP), `aliases ["qwen"], env {"E2E":"1"}, metadata {"note":"e2e"}`); cerr != nil {
		return cerr
	}
	return nil
}

type httpResult struct {
	status int
	header http.Header
	body   []byte
}

// do carries out one HTTP request against the hub child. Every caller reads
// the whole body: the streaming answer ends after [DONE], so reading to EOF
// cannot hang on an open stream.
func (e *e2e) do(method, path, token, body string) (*httpResult, error) {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.base+path, rdr)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return &httpResult{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

func (e *e2e) request(section, what, method, path, token, body string) (*httpResult, error) {
	res, err := e.do(method, path, token, body)
	if err != nil {
		return nil, e.fail(section, what, err.Error(), "an HTTP response")
	}
	return res, nil
}

// chatAnswer is the non-streaming OpenAI answer shape the checks read.
type chatAnswer struct {
	Choices []struct {
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func chatContent(body []byte) (string, bool) {
	var a chatAnswer
	if json.Unmarshal(body, &a) != nil || len(a.Choices) == 0 {
		return "", false
	}
	return a.Choices[0].Message.Content, true
}

func chatRequest(model string, stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"hello"}]}`, model, stream)
}

func (e *e2e) httpChecks() error {
	const sec = "http"
	admin := e.adminToken

	// GET /v1/models without a token -> 401 whose body names modelmux
	res, err := e.request(sec, "GET /v1/models without token", http.MethodGet, "/v1/models", "", "")
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "GET /v1/models without token answers 401", res.status == http.StatusUnauthorized,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), "401"); cerr != nil {
		return cerr
	}
	var apiErr struct {
		Src   string `json:"src"`
		Error struct {
			Type string `json:"type"`
			Code string `json:"code"`
		} `json:"error"`
	}
	aeErr := decodeJSON(res.body, &apiErr)
	if cerr := e.check(sec, "401 body is a modelmux error (src=modelmux, code=invalid_token)",
		aeErr == nil && apiErr.Src == "modelmux" && apiErr.Error.Code == "invalid_token",
		fmt.Sprintf("decode=%v body=%s", aeErr, clip(string(res.body), 400)),
		`{"src":"modelmux","error":{"code":"invalid_token",...}}`); cerr != nil {
		return cerr
	}

	// GET /v1/models with the admin token lists the model and its alias
	res, err = e.request(sec, "GET /v1/models with admin token", http.MethodGet, "/v1/models", admin, "")
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "GET /v1/models with admin token answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), "200"); cerr != nil {
		return cerr
	}
	var list struct {
		Data []struct {
			ID      string            `json:"id"`
			OwnedBy string            `json:"owned_by"`
			Meta    map[string]string `json:"meta"`
		} `json:"data"`
	}
	listErr := decodeJSON(res.body, &list)
	listed := make([]string, 0, len(list.Data))
	for _, m := range list.Data {
		listed = append(listed, m.ID)
	}
	if cerr := e.check(sec, "/v1/models lists gpu:qwen3-4b",
		listErr == nil && slices.Contains(listed, "gpu:qwen3-4b"),
		fmt.Sprintf("decode=%v ids=%v", listErr, listed), `ids containing "gpu:qwen3-4b"`); cerr != nil {
		return cerr
	}
	if cerr := e.check(sec, "/v1/models lists alias qwen", slices.Contains(listed, "qwen"),
		fmt.Sprintf("ids=%v", listed), `ids containing "qwen"`); cerr != nil {
		return cerr
	}

	// The non-admin viewer key may read models but not edit the hub
	res, err = e.request(sec, "GET /v1/models with viewer token", http.MethodGet, "/v1/models", e.viewerToken, "")
	if err != nil {
		return err
	}
	viewerList := make([]string, 0, len(list.Data))
	{
		var vl struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if decodeJSON(res.body, &vl) == nil {
			for _, m := range vl.Data {
				viewerList = append(viewerList, m.ID)
			}
		}
	}
	if cerr := e.check(sec, "viewer key lists gpu:qwen3-4b",
		res.status == http.StatusOK && slices.Contains(viewerList, "gpu:qwen3-4b"),
		fmt.Sprintf("status %d ids=%v body=%s", res.status, viewerList, clip(string(res.body), 400)), `200 containing "gpu:qwen3-4b"`); cerr != nil {
		return cerr
	}
	res, err = e.request(sec, "POST /hub/v1/pause with viewer token", http.MethodPost, "/hub/v1/pause", e.viewerToken, "")
	if err != nil {
		return err
	}
	var notAdmin struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	naErr := decodeJSON(res.body, &notAdmin)
	if cerr := e.check(sec, "viewer key is refused on admin route (403 not_admin)",
		res.status == http.StatusForbidden && naErr == nil && notAdmin.Error.Code == "not_admin",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)),
		`403 {"error":{"code":"not_admin",...}}`); cerr != nil {
		return cerr
	}

	// First request that needs the model: cold streaming chat
	res, err = e.request(sec, "POST /v1/chat/completions stream (cold)", http.MethodPost, "/v1/chat/completions", admin, chatRequest("qwen3-4b", true))
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "cold streaming chat answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 500)), "200"); cerr != nil {
		return cerr
	}
	if cerr := e.check(sec, "cold streaming chat sets X-Modelmux-Loading: 1", res.header.Get("X-Modelmux-Loading") == "1",
		fmt.Sprintf("X-Modelmux-Loading=%q", res.header.Get("X-Modelmux-Loading")), `"1"`); cerr != nil {
		return cerr
	}
	if cerr := e.check(sec, "cold streaming chat names backend gpu in X-Modelmux-Backend", res.header.Get("X-Modelmux-Backend") == "gpu",
		fmt.Sprintf("X-Modelmux-Backend=%q", res.header.Get("X-Modelmux-Backend")), `"gpu"`); cerr != nil {
		return cerr
	}
	streamText := string(res.body)
	firstData := strings.Index(streamText, "data:")
	commentAt := strings.Index(streamText, ": loading ")
	firstLine, _, _ := strings.Cut(streamText, "\n")
	commentOK := strings.HasPrefix(streamText, ": loading ") && commentAt >= 0 &&
		(firstData == -1 || commentAt < firstData) && strings.Contains(firstLine, "qwen3-4b")
	if cerr := e.check(sec, "cold stream opens with a : loading qwen3-4b comment before the first data: line", commentOK,
		fmt.Sprintf("first line %q (comment at %d, first data: at %d)", clip(firstLine, 120), commentAt, firstData),
		`body starts with ": loading <model>" and it precedes the first data: line`); cerr != nil {
		return cerr
	}
	var deltas strings.Builder
	sawDone := false
	for _, line := range strings.Split(streamText, "\n") {
		line = strings.TrimRight(line, "\r")
		payload, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		if strings.TrimSpace(payload) == "[DONE]" {
			sawDone = true
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(payload), &chunk) == nil {
			for _, c := range chunk.Choices {
				deltas.WriteString(c.Delta.Content)
			}
		}
	}
	if cerr := e.check(sec, "cold stream carries non-empty delta content", deltas.Len() > 0,
		fmt.Sprintf("collected content %q", deltas.String()), "non-empty choices[].delta.content"); cerr != nil {
		return cerr
	}
	tail := streamText
	if len(tail) > 80 {
		tail = tail[len(tail)-80:]
	}
	if cerr := e.check(sec, "cold stream ends with data: [DONE]",
		sawDone && strings.HasSuffix(strings.TrimRight(streamText, "\r\n"), "data: [DONE]"),
		fmt.Sprintf("sawDone=%v tail=%q", sawDone, tail), "stream ends with data: [DONE]"); cerr != nil {
		return cerr
	}

	// Warm non-stream request right after: no loading header, content present
	res, err = e.request(sec, "POST /v1/chat/completions stream=false (warm)", http.MethodPost, "/v1/chat/completions", admin, chatRequest("qwen3-4b", false))
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "warm non-stream chat answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 500)), "200"); cerr != nil {
		return cerr
	}
	if cerr := e.check(sec, "warm non-stream chat has no X-Modelmux-Loading header", res.header.Get("X-Modelmux-Loading") == "",
		fmt.Sprintf("X-Modelmux-Loading=%q", res.header.Get("X-Modelmux-Loading")), "absent or empty"); cerr != nil {
		return cerr
	}
	warmContent, warmOK := chatContent(res.body)
	if cerr := e.check(sec, "warm non-stream chat has non-empty choices[0].message.content", warmOK && warmContent != "",
		fmt.Sprintf("content=%q body=%s", warmContent, clip(string(res.body), 400)), "non-empty content"); cerr != nil {
		return cerr
	}

	// Alias resolution
	res, err = e.request(sec, "POST /v1/chat/completions with alias qwen", http.MethodPost, "/v1/chat/completions", admin, chatRequest("qwen", false))
	if err != nil {
		return err
	}
	aliasContent, aliasOK := chatContent(res.body)
	if cerr := e.check(sec, "alias qwen answers 200 with content",
		res.status == http.StatusOK && aliasOK && aliasContent != "",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)), "200 with non-empty content"); cerr != nil {
		return cerr
	}

	// Prefixed id
	res, err = e.request(sec, "POST /v1/chat/completions with gpu:qwen3-4b", http.MethodPost, "/v1/chat/completions", admin, chatRequest("gpu:qwen3-4b", false))
	if err != nil {
		return err
	}
	prefixContent, prefixOK := chatContent(res.body)
	if cerr := e.check(sec, "prefixed id gpu:qwen3-4b answers 200 with content",
		res.status == http.StatusOK && prefixOK && prefixContent != "",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)), "200 with non-empty content"); cerr != nil {
		return cerr
	}

	// Embeddings, rerank and responses pass through to the same model
	res, err = e.request(sec, "POST /v1/embeddings", http.MethodPost, "/v1/embeddings", admin, `{"model":"gpu:qwen3-4b","input":"x"}`)
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "POST /v1/embeddings answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)), "200"); cerr != nil {
		return cerr
	}
	var emb struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	embErr := decodeJSON(res.body, &emb)
	if cerr := e.check(sec, "embeddings response carries a vector", embErr == nil && len(emb.Data) > 0 && len(emb.Data[0].Embedding) > 0,
		fmt.Sprintf("decode=%v body=%s", embErr, clip(string(res.body), 400)), "data[0].embedding non-empty"); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "POST /v1/rerank", http.MethodPost, "/v1/rerank", admin, `{"model":"gpu:qwen3-4b","query":"q","documents":["a","b"]}`)
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "POST /v1/rerank answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)), "200"); cerr != nil {
		return cerr
	}
	var rank struct {
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"results"`
	}
	rankErr := decodeJSON(res.body, &rank)
	if cerr := e.check(sec, "rerank response carries one result per document", rankErr == nil && len(rank.Results) == 2,
		fmt.Sprintf("decode=%v body=%s", rankErr, clip(string(res.body), 400)), "results length 2"); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "POST /v1/responses", http.MethodPost, "/v1/responses", admin, `{"model":"gpu:qwen3-4b","input":"hi"}`)
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "POST /v1/responses answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)), "200"); cerr != nil {
		return cerr
	}
	var rresp struct {
		ID         string `json:"id"`
		OutputText string `json:"output_text"`
	}
	rrespErr := decodeJSON(res.body, &rresp)
	if cerr := e.check(sec, "responses body carries id and output_text", rrespErr == nil && rresp.ID != "" && rresp.OutputText != "",
		fmt.Sprintf("decode=%v body=%s", rrespErr, clip(string(res.body), 400)), "id and output_text non-empty"); cerr != nil {
		return cerr
	}
	return nil
}

func (e *e2e) ollamaChecks() error {
	const sec = "ollama"
	admin := e.adminToken

	res, err := e.request(sec, "POST /api/chat", http.MethodPost, "/api/chat", admin,
		`{"model":"qwen3-4b","messages":[{"role":"user","content":"hi"}],"stream":false}`)
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "POST /api/chat answers 200", res.status == http.StatusOK,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)), "200"); cerr != nil {
		return cerr
	}
	var oc struct {
		Model   string `json:"model"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		Done bool `json:"done"`
	}
	ocErr := decodeJSON(res.body, &oc)
	if cerr := e.check(sec, "/api/chat carries message.content", ocErr == nil && oc.Message.Content != "" && oc.Done,
		fmt.Sprintf("decode=%v body=%s", ocErr, clip(string(res.body), 400)), `{"message":{"content":"..."},"done":true}`); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "GET /api/tags", http.MethodGet, "/api/tags", admin, "")
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "GET /api/tags answers 200 and lists gpu:qwen3-4b",
		res.status == http.StatusOK && strings.Contains(string(res.body), `"gpu:qwen3-4b"`),
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 500)), `200 with model "gpu:qwen3-4b"`); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "GET /api/version", http.MethodGet, "/api/version", admin, "")
	if err != nil {
		return err
	}
	var ver struct {
		Version string `json:"version"`
	}
	verErr := decodeJSON(res.body, &ver)
	if cerr := e.check(sec, "GET /api/version answers 200 with a version",
		res.status == http.StatusOK && verErr == nil && ver.Version != "",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), `200 {"version":"..."}`); cerr != nil {
		return cerr
	}
	return nil
}
func (e *e2e) opsChecks() error {
	const sec = "ops"
	admin := e.adminToken

	res, err := e.request(sec, "GET /hub/v1/metrics", http.MethodGet, "/hub/v1/metrics", admin, "")
	if err != nil {
		return err
	}
	if cerr := e.check(sec, "GET /hub/v1/metrics answers 200 with modelmux_requests_total for qwen3-4b",
		res.status == http.StatusOK && strings.Contains(string(res.body), `modelmux_requests_total{model="qwen3-4b"`),
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 800)),
		`200 with modelmux_requests_total{model="qwen3-4b"...}`); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "GET /hub/v1/logs?limit=3", http.MethodGet, "/hub/v1/logs?limit=3", admin, "")
	if err != nil {
		return err
	}
	logText := strings.TrimRight(string(res.body), "\r\n")
	logLines := 0
	if logText != "" {
		logLines = len(strings.Split(logText, "\n"))
	}
	if cerr := e.check(sec, "GET /hub/v1/logs?limit=3 answers 200 with at most 3 lines",
		res.status == http.StatusOK && logLines >= 1 && logLines <= 3,
		fmt.Sprintf("status %d lines=%d body=%s", res.status, logLines, clip(logText, 400)), "200 with 1..3 lines"); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "GET /hub/v1/running", http.MethodGet, "/hub/v1/running", admin, "")
	if err != nil {
		return err
	}
	var running struct {
		Running []struct {
			Model   string `json:"model"`
			Backend string `json:"backend"`
			Loaded  bool   `json:"loaded"`
		} `json:"running"`
	}
	runningErr := decodeJSON(res.body, &running)
	runningHit := false
	for _, m := range running.Running {
		if m.Model == "gpu:qwen3-4b" {
			runningHit = true
		}
	}
	if cerr := e.check(sec, "GET /hub/v1/running answers 200 JSON naming gpu:qwen3-4b",
		res.status == http.StatusOK && runningErr == nil && runningHit,
		fmt.Sprintf("status %d decode=%v body=%s", res.status, runningErr, clip(string(res.body), 500)),
		`200 {"running":[{... "model":"gpu:qwen3-4b" ...}]}`); cerr != nil {
		return cerr
	}

	return e.eventsCheck(sec)
}

// eventsCheck holds one SSE connection open just long enough to read the
// first `event: state` frame and its data JSON, then closes it.
func (e *e2e) eventsCheck(sec string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+"/hub/v1/events", nil)
	if err != nil {
		return e.fail(sec, "build GET /hub/v1/events request", err.Error(), "a request")
	}
	req.Header.Set("Authorization", "Bearer "+e.adminToken)
	client := &http.Client{}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return e.fail(sec, "GET /hub/v1/events", err.Error(), "200 text/event-stream")
	}
	defer resp.Body.Close()
	if cerr := e.check(sec, "GET /hub/v1/events answers 200", resp.StatusCode == http.StatusOK,
		fmt.Sprintf("status %d", resp.StatusCode), "200"); cerr != nil {
		return cerr
	}
	ct := resp.Header.Get("Content-Type")
	if cerr := e.check(sec, "events Content-Type is text/event-stream", strings.HasPrefix(ct, "text/event-stream"),
		ct, "text/event-stream"); cerr != nil {
		return cerr
	}
	reader := bufio.NewReader(resp.Body)
	eventName := ""
	dataLine := ""
	for {
		line, rerr := reader.ReadString('\n')
		if rerr != nil {
			return e.fail(sec, "read one event: state frame from /hub/v1/events",
				fmt.Sprintf("read ended: %v (event=%q data=%q)", rerr, eventName, clip(dataLine, 200)),
				"event: state followed by data: {...}")
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if name, ok := strings.CutPrefix(trimmed, "event:"); ok {
			eventName = strings.TrimSpace(name)
			continue
		}
		if payload, ok := strings.CutPrefix(trimmed, "data:"); ok && eventName == "state" {
			dataLine = strings.TrimSpace(payload)
			break
		}
		if trimmed == "" {
			eventName = ""
		}
	}
	elapsed := time.Since(started)
	if cerr := e.check(sec, "first state frame arrives within 2s", elapsed <= 2*time.Second,
		elapsed.Round(time.Millisecond).String(), "<= 2s"); cerr != nil {
		return cerr
	}
	var frame struct {
		Machine json.RawMessage `json:"machine"`
		Models  json.RawMessage `json:"models"`
	}
	frameErr := decodeJSON([]byte(dataLine), &frame)
	if cerr := e.check(sec, "state frame data is JSON with machine and models",
		frameErr == nil && len(frame.Machine) > 0 && string(frame.Models) != "" && string(frame.Models) != "null",
		fmt.Sprintf("decode=%v data=%s", frameErr, clip(dataLine, 400)),
		`{"machine":{...},"models":[...]}`); cerr != nil {
		return cerr
	}
	return nil
}

func (e *e2e) maintenanceChecks() error {
	const sec = "maintenance"
	admin := e.adminToken
	chatBody := `{"model":"qwen3-4b","stream":false,"messages":[{"role":"user","content":"hello"}]}`

	// Pause stops local service: chat is refused with 503 code paused
	res, err := e.request(sec, "POST /hub/v1/pause", http.MethodPost, "/hub/v1/pause", admin, "")
	if err != nil {
		return err
	}
	var pv struct {
		Paused   bool `json:"paused"`
		Unloaded int  `json:"unloaded"`
	}
	pvErr := decodeJSON(res.body, &pv)
	if cerr := e.check(sec, "POST /hub/v1/pause answers 200 with paused true",
		res.status == http.StatusOK && pvErr == nil && pv.Paused,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), `200 {"paused":true,...}`); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "POST /v1/chat/completions while paused", http.MethodPost, "/v1/chat/completions", admin, chatBody)
	if err != nil {
		return err
	}
	var pe struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	peErr := decodeJSON(res.body, &pe)
	if cerr := e.check(sec, "chat while paused answers 503 with code paused",
		res.status == http.StatusServiceUnavailable && peErr == nil && pe.Error.Code == "paused",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)),
		`503 {"error":{"code":"paused",...}}`); cerr != nil {
		return cerr
	}

	res, err = e.request(sec, "POST /hub/v1/resume", http.MethodPost, "/hub/v1/resume", admin, "")
	if err != nil {
		return err
	}
	var rv struct {
		Paused bool `json:"paused"`
	}
	rvErr := decodeJSON(res.body, &rv)
	if cerr := e.check(sec, "POST /hub/v1/resume answers 200 with paused false",
		res.status == http.StatusOK && rvErr == nil && !rv.Paused,
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), `200 {"paused":false}`); cerr != nil {
		return cerr
	}

	// After resume the model is cold again; the request loads it and answers
	res, err = e.request(sec, "POST /v1/chat/completions after resume", http.MethodPost, "/v1/chat/completions", admin, chatBody)
	if err != nil {
		return err
	}
	content, okContent := chatContent(res.body)
	if cerr := e.check(sec, "chat after resume answers 200 with content",
		res.status == http.StatusOK && okContent && content != "",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)),
		"200 with non-empty choices[0].message.content"); cerr != nil {
		return cerr
	}

	// Unload the warm model: first call 200, second 404 not_loaded
	unloadPath := "/hub/v1/models/" + url.PathEscape("gpu:qwen3-4b") + "/unload"
	res, err = e.request(sec, "POST /hub/v1/models/{id}/unload (first)", http.MethodPost, unloadPath, admin, "")
	if err != nil {
		return err
	}
	var uv struct {
		Unloaded string `json:"unloaded"`
	}
	uvErr := decodeJSON(res.body, &uv)
	if cerr := e.check(sec, "first unload answers 200 with unloaded id",
		res.status == http.StatusOK && uvErr == nil && uv.Unloaded != "",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)), `200 {"unloaded":"gpu:qwen3-4b"}`); cerr != nil {
		return cerr
	}
	res, err = e.request(sec, "POST /hub/v1/models/{id}/unload (second)", http.MethodPost, unloadPath, admin, "")
	if err != nil {
		return err
	}
	var ue struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	ueErr := decodeJSON(res.body, &ue)
	if cerr := e.check(sec, "second unload answers 404 not_loaded",
		res.status == http.StatusNotFound && ueErr == nil && ue.Error.Code == "not_loaded",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 300)),
		`404 {"error":{"code":"not_loaded",...}}`); cerr != nil {
		return cerr
	}

	// Idle stop: load the model again, then poll /hub/v1/state until its
	// loaded flag clears (idle_timeout is 2s; Windows adds the 5s stop grace).
	res, err = e.request(sec, "POST /v1/chat/completions to load before idle stop", http.MethodPost, "/v1/chat/completions", admin, chatBody)
	if err != nil {
		return err
	}
	content, okContent = chatContent(res.body)
	if cerr := e.check(sec, "chat before idle stop answers 200 with content",
		res.status == http.StatusOK && okContent && content != "",
		fmt.Sprintf("status %d body=%s", res.status, clip(string(res.body), 400)),
		"200 with non-empty content"); cerr != nil {
		return cerr
	}

	t0 := time.Now()
	const idleWait = 15 * time.Second
	deadline := t0.Add(idleWait)
	unloaded := false
	sawLoaded := false
	detail := "no poll ran"
	for {
		resp, derr := e.do(http.MethodGet, "/hub/v1/state", admin, "")
		if derr != nil {
			detail = "state request: " + derr.Error()
		} else if resp.status != http.StatusOK {
			detail = fmt.Sprintf("state answered %d", resp.status)
		} else {
			var st struct {
				Models []struct {
					ID     string `json:"id"`
					Loaded bool   `json:"loaded"`
				} `json:"models"`
			}
			if jerr := decodeJSON(resp.body, &st); jerr != nil {
				detail = "state is not JSON: " + jerr.Error()
			} else {
				found := false
				loaded := false
				for _, m := range st.Models {
					if m.ID == "gpu:qwen3-4b" {
						found = true
						loaded = m.Loaded
					}
				}
				switch {
				case !found:
					detail = "state has no model gpu:qwen3-4b"
				case loaded:
					sawLoaded = true
					detail = "model still loaded"
				default:
					unloaded = true
				}
			}
		}
		if unloaded || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	elapsed := time.Since(t0)
	if cerr := e.check(sec, "idle stop clears models[gpu:qwen3-4b].loaded within 15s",
		unloaded,
		fmt.Sprintf("unloaded=%v sawLoaded=%v elapsed=%s detail=%s", unloaded, sawLoaded, elapsed.Round(time.Millisecond), detail),
		"state models[gpu:qwen3-4b].loaded becomes false (idle_timeout 2s)"); cerr != nil {
		return cerr
	}
	return nil
}
