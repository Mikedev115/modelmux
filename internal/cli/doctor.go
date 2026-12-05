package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
)

// doctorBackend is one backend as doctor found it.
type doctorBackend struct {
	Name      string `json:"name"`
	Remote    bool   `json:"remote"`
	OK        bool   `json:"ok"`
	Models    int    `json:"models"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

// missingFile is a configured GGUF that is not on disk.
type missingFile struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// runDoctor is the machine check: does this configuration build the backends
// it declares, on this machine, with this environment, and does each one
// answer? validate is the file check; doctor is this one.
func runDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	probe := fs.Bool("probe", true, "ask each backend for its models")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	cfg, err := loadConfig(*path)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	warnings := cfg.Warnings()
	if warnings == nil {
		warnings = []string{}
	}
	missing := missingModelFiles(cfg)

	results := make([]doctorBackend, 0, cfg.BackendCount())
	buildErr := ""
	backends, err := hub.Build(cfg)
	if err != nil {
		buildErr = err.Error()
	} else {
		for _, b := range backends {
			r := doctorBackend{Name: b.Name(), Remote: backend.IsRemote(b), OK: true}
			if *probe {
				ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
				start := time.Now()
				list, perr := b.Models(ctx)
				cancel()
				r.LatencyMS = time.Since(start).Milliseconds()
				if perr != nil {
					r.OK = false
					r.Error = perr.Error()
				} else {
					r.Models = len(list)
				}
			}
			results = append(results, r)
		}
		for _, b := range backends {
			_ = b.Close()
		}
	}

	failed := 0
	for _, r := range results {
		if !r.OK {
			failed++
		}
	}
	healthy := buildErr == "" && failed == 0

	if !*asJSON {
		fmt.Fprintf(stdout, "%s: bind %s, %d backend(s)\n", *path, cfg.Bind, len(results))
		for _, r := range results {
			line := "backend " + r.Name
			if r.Remote {
				line += " (remote)"
			}
			switch {
			case !r.OK:
				line += ": FAILED: " + r.Error
			case !*probe:
				line += ": built"
			default:
				line += fmt.Sprintf(": ok, %d model(s), %d ms", r.Models, r.LatencyMS)
			}
			fmt.Fprintln(stdout, line)
		}
		for _, m := range missing {
			fmt.Fprintf(stdout, "warning: model file missing: %s (%s)\n", m.ID, m.Path)
		}
		for _, w := range warnings {
			fmt.Fprintf(stdout, "warning: %s\n", w)
		}
	}

	summary := buildErr
	if summary == "" && failed > 0 {
		summary = fmt.Sprintf("%d of %d backend(s) failed", failed, len(results))
	}
	if !healthy {
		if !*asJSON {
			fmt.Fprintln(stderr, "modelmux:", summary)
		} else {
			_ = json.NewEncoder(stdout).Encode(map[string]any{
				"ok":       false,
				"healthy":  false,
				"path":     *path,
				"bind":     cfg.Bind,
				"backends": results,
				"missing":  missing,
				"warnings": warnings,
				"error":    map[string]any{"code": "unhealthy", "message": summary},
			})
		}
		return exitFailed
	}
	return ok(stdout, *asJSON, map[string]any{
		"healthy":  true,
		"path":     *path,
		"bind":     cfg.Bind,
		"backends": results,
		"missing":  missing,
		"warnings": warnings,
	})
}

// missingModelFiles lists declared GGUFs that are not on disk. hub.Build drops
// such a model with only a log line, so a check that did not stat the files
// would call a hub healthy while a configured model cannot load.
func missingModelFiles(c *config.Config) []missingFile {
	out := make([]missingFile, 0)
	for _, l := range c.LlamaCPP {
		for _, m := range l.Models {
			if _, err := os.Stat(m.Path); err != nil {
				out = append(out, missingFile{ID: m.ID, Path: m.Path})
			}
		}
	}
	return out
}
