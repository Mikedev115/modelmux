// Command ui-fixture runs a disposable modelmux hub for clicking through the
// web UI: it builds modelmux and the fake model into a temp directory, writes
// a hub.json with auth, two llama.cpp models, an unreachable ollama backend
// and a route, then supervises the hub until interrupted.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const (
	bindAddr     = "127.0.0.1:11436"
	adminToken   = "ui-root-token"
	viewerToken  = "ui-viewer-token"
	adminTokenV  = "MODELMUX_UI_TOKEN"
	viewerTokenV = "UI_VIEWER_TOKEN"
)

type fixtureKey struct {
	Name     string   `json:"name"`
	TokenEnv string   `json:"token_env"`
	Scope    []string `json:"scope"`
}

type fixtureModel struct {
	ID               string            `json:"id"`
	Path             string            `json:"path"`
	Port             int               `json:"port"`
	RAMMB            int               `json:"ram_mb"`
	Kind             string            `json:"kind"`
	Aliases          []string          `json:"aliases,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	ConcurrencyLimit *int              `json:"concurrency_limit,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
}

type fixtureLlamaCPP struct {
	Name             string         `json:"name"`
	Binary           string         `json:"binary"`
	Prefix           string         `json:"prefix"`
	IdleTimeout      string         `json:"idle_timeout"`
	StartTimeout     string         `json:"start_timeout"`
	BudgetMB         int            `json:"budget_mb"`
	ConcurrencyLimit int            `json:"concurrency_limit"`
	Models           []fixtureModel `json:"models"`
}

type fixtureOllama struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
}

type fixtureRoute struct {
	Model string   `json:"model"`
	Chain []string `json:"chain"`
	On    []string `json:"on"`
}

type fixtureConfig struct {
	Bind     string            `json:"bind"`
	TokenEnv string            `json:"token_env"`
	Keys     []fixtureKey      `json:"keys"`
	LlamaCPP []fixtureLlamaCPP `json:"llamacpp"`
	Ollama   []fixtureOllama   `json:"ollama"`
	Routes   []fixtureRoute    `json:"routes"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ui-fixture:", err)
		os.Exit(1)
	}
}

func run() error {
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("working directory: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "modelmux-ui-*")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	fakeBin := filepath.Join(tmpDir, exeName("fake-model"))
	if err := buildBinary(root, fakeBin, "./cmd/fake-model"); err != nil {
		return err
	}
	muxBin := filepath.Join(tmpDir, exeName("modelmux"))
	if err := buildBinary(root, muxBin, "./cmd/modelmux"); err != nil {
		return err
	}

	ggufPath := filepath.Join(tmpDir, "ignored.gguf")
	if err := os.WriteFile(ggufPath, []byte("GGUF\x00modelmux ui fixture\n"), 0o644); err != nil {
		return fmt.Errorf("write model file: %w", err)
	}

	absFake, err := filepath.Abs(fakeBin)
	if err != nil {
		return fmt.Errorf("model binary path: %w", err)
	}
	absGguf, err := filepath.Abs(ggufPath)
	if err != nil {
		return fmt.Errorf("model file path: %w", err)
	}

	port1, port2, err := twoFreePorts()
	if err != nil {
		return err
	}

	modelLimit := 1
	cfg := fixtureConfig{
		Bind:     bindAddr,
		TokenEnv: adminTokenV,
		Keys: []fixtureKey{
			{Name: "viewer", TokenEnv: viewerTokenV, Scope: []string{"local"}},
		},
		LlamaCPP: []fixtureLlamaCPP{
			{
				Name:             "gpu",
				Binary:           absFake,
				Prefix:           "gpu:",
				IdleTimeout:      "30m",
				StartTimeout:     "20s",
				BudgetMB:         8000,
				ConcurrencyLimit: 2,
				Models: []fixtureModel{
					{
						ID:               "qwen3-4b",
						Path:             absGguf,
						Port:             port1,
						RAMMB:            4000,
						Kind:             "chat",
						Aliases:          []string{"qwen", "fast"},
						Env:              map[string]string{"UI_FIXTURE": "1"},
						ConcurrencyLimit: &modelLimit,
						Metadata:         map[string]string{"quant": "Q4_K_M", "note": "ui fixture"},
					},
					{
						ID:    "embed-1",
						Path:  absGguf,
						Port:  port2,
						RAMMB: 1000,
						Kind:  "embedding",
					},
				},
			},
		},
		Ollama: []fixtureOllama{
			{Name: "local", BaseURL: "http://127.0.0.1:1"},
		},
		Routes: []fixtureRoute{
			{Model: "qwen3-4b", Chain: []string{"gpu:qwen3-4b"}, On: []string{"start_failed"}},
		},
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode hub.json: %w", err)
	}
	data = append(data, '\n')
	hubPath := filepath.Join(tmpDir, "hub.json")
	if err := os.WriteFile(hubPath, data, 0o644); err != nil {
		return fmt.Errorf("write hub.json: %w", err)
	}
	absHub, err := filepath.Abs(hubPath)
	if err != nil {
		return fmt.Errorf("config path: %w", err)
	}

	cmd := exec.Command(muxBin, "-config", absHub)
	cmd.Dir = root
	cmd.Env = withEnv(os.Environ(), map[string]string{
		adminTokenV:  adminToken,
		viewerTokenV: viewerToken,
	})
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start modelmux: %w", err)
	}

	fmt.Printf("ui-fixture: http://%s (admin token %s, viewer token %s)\n", bindAddr, adminToken, viewerToken)

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-waitCh:
		if err != nil {
			return fmt.Errorf("modelmux exited: %w", err)
		}
		return errors.New("modelmux exited before shutdown was requested")
	case <-sigCh:
		// Kill rather than signal so the same path works on Windows.
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			fmt.Fprintln(os.Stderr, "ui-fixture: kill modelmux:", err)
		}
		<-waitCh
		return nil
	}
}

// buildBinary compiles one command into out, reporting the compiler output on
// failure so a broken tree is visible in the launcher's stderr.
func buildBinary(root, out, pkg string) error {
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Dir = root
	msg, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go build %s: %w\n%s", pkg, err, strings.TrimSpace(string(msg)))
	}
	return nil
}

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

// twoFreePorts reserves two distinct loopback ports by holding both listeners
// open until both ports are known; sequential probe-and-close could hand back
// the same port twice.
func twoFreePorts() (int, int, error) {
	l1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, 0, fmt.Errorf("reserve first port: %w", err)
	}
	defer l1.Close()
	l2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, 0, fmt.Errorf("reserve second port: %w", err)
	}
	defer l2.Close()
	p1, ok := l1.Addr().(*net.TCPAddr)
	if !ok {
		return 0, 0, fmt.Errorf("first port: unexpected address %T", l1.Addr())
	}
	p2, ok := l2.Addr().(*net.TCPAddr)
	if !ok {
		return 0, 0, fmt.Errorf("second port: unexpected address %T", l2.Addr())
	}
	return p1.Port, p2.Port, nil
}

// withEnv returns base with the override keys replaced rather than duplicated.
func withEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if _, ok := overrides[key]; ok {
			continue
		}
		out = append(out, kv)
	}
	for key, val := range overrides {
		out = append(out, key+"="+val)
	}
	return out
}
