package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
)

// maxEntryBytes bounds one backend entry read from a file or stdin. An entry
// is a few hundred bytes; anything larger is not one.
const maxEntryBytes = 1 << 20

// probeTimeout bounds one entry's probe: a backend that has not answered in
// this long is not one to add. It is the same ceiling the page's test uses.
const probeTimeout = 8 * time.Second

// runBackends is the entry point of the backends group.
func runBackends(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: modelmux backends list|add|rm|test [flags]")
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		return runBackendsList(rest, stdout, stderr)
	case "add":
		return runBackendsAdd(rest, stdin, stdout, stderr)
	case "rm":
		return runBackendsRemove(rest, stdout, stderr)
	case "test":
		return runBackendsTest(rest, stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "modelmux backends: %q is not a subcommand (list, add, rm, test)\n", sub)
		return exitUsage
	}
}

// parseFlags reports flag.Parse's outcome as an exit code. done means the
// caller returns that code now.
func parseFlags(fs *flag.FlagSet, args []string) (code int, done bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, true
		}
		return exitUsage, true
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "modelmux %s: %q is an argument, not a flag\n", fs.Name(), fs.Arg(0))
		return exitUsage, true
	}
	return 0, false
}

// loadConfig reads the file a command works on and names why it could not.
func loadConfig(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, loadFileError(path, err)
	}
	return cfg, nil
}

// hubFor finds the hub a command talks to. The file is what says where the hub
// is, so a file that will not load is an error even before a call is made —
// unless -url names the hub outright, in which case the file is not needed to
// find it.
func hubFor(configPath, rawURL, flagToken string) (*hubClient, *config.Config, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		if rawURL == "" {
			return nil, nil, loadFileError(configPath, err)
		}
		cfg = nil
	}
	base, err := hubBase(rawURL, cfg)
	if err != nil {
		return nil, nil, err
	}
	return newHubClient(base, discoverToken(flagToken, cfg)), cfg, nil
}

// readEntry reads one backend entry in the same shape the hub's admin route
// takes: {"kind": ..., "spec": {...}}.
func readEntry(stdin io.Reader, path string) (config.Entry, error) {
	var (
		data []byte
		err  error
	)
	switch path {
	case "":
		return config.Entry{}, failUsage("an entry is needed: pass -f entry.json, or -f - to read stdin")
	case "-":
		data, err = io.ReadAll(io.LimitReader(stdin, maxEntryBytes))
	default:
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return config.Entry{}, failure{code: "bad_entry", msg: "reading the entry: " + err.Error(), exit: exitFailed}
	}
	var e config.Entry
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return config.Entry{}, failure{code: "bad_entry", msg: `the entry must be {"kind":"...","spec":{...}}: ` + err.Error(), exit: exitConfig}
	}
	if e.Kind == "" || len(e.Spec) == 0 {
		return config.Entry{}, failure{code: "bad_entry", msg: `the entry needs both "kind" and "spec"`, exit: exitConfig}
	}
	return e, nil
}

// entryName is the name a spec carries; every kind has one.
func entryName(e config.Entry) string {
	var s struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(e.Spec, &s)
	return s.Name
}

// entryDetail is the short fact a text listing shows beside the name: where an
// endpoint lives, or how many models a local one serves.
func entryDetail(e config.Entry) string {
	var s struct {
		BaseURL string            `json:"base_url"`
		Models  []json.RawMessage `json:"models"`
	}
	_ = json.Unmarshal(e.Spec, &s)
	if s.BaseURL != "" {
		return s.BaseURL
	}
	if len(s.Models) > 0 {
		return fmt.Sprintf("%d model(s)", len(s.Models))
	}
	return ""
}

// runBackendsList lists the entries the configuration file holds. It reads the
// file, not the running hub: the file is what the next start serves.
func runBackendsList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backends list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	cfg, err := loadConfig(*path)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	entries := cfg.Entries()
	if !*asJSON {
		for _, e := range entries {
			fmt.Fprintf(stdout, "%s/%s", e.Kind, entryName(e))
			if detail := entryDetail(e); detail != "" {
				fmt.Fprintf(stdout, "  %s", detail)
			}
			fmt.Fprintln(stdout)
		}
	}
	return ok(stdout, *asJSON, map[string]any{"path": *path, "backends": entries})
}

// runBackendsRemove removes one entry. A running hub that answers applies the
// removal itself through the page's route; otherwise the file is edited for
// the next start.
func runBackendsRemove(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backends rm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	offline := fs.Bool("offline", false, "write the file even when a hub is answering")
	rawURL := fs.String("url", "", "hub URL (default: bind from the configuration)")
	flagToken := fs.String("token", "", "admin bearer token (default: found from the configuration's env names)")
	kind := fs.String("kind", "", "backend kind (ollama, llamacpp, node, anthropic, google, openai)")
	name := fs.String("name", "", "backend name")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if *kind == "" || *name == "" {
		return finish(stdout, stderr, *asJSON, failUsage("both -kind and -name are needed"))
	}

	client, cfg, err := hubFor(*path, *rawURL, *flagToken)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	if !*offline && client.alive() {
		if err := client.deleteBackend(*kind, *name); err != nil {
			return finish(stdout, stderr, *asJSON, withAdminHint(err))
		}
		if !*asJSON {
			fmt.Fprintf(stdout, "removed %s/%s; the running hub applied it and rewrote %s\n", *kind, *name, *path)
		}
		return ok(stdout, *asJSON, map[string]any{
			"kind": *kind, "name": *name, "applied": "live", "restart_required": false,
		})
	}
	if cfg == nil {
		return finish(stdout, stderr, *asJSON, configMustExist(*path))
	}
	if _, err := editConfig(*path, func(c *config.Config) error { return c.RemoveBackend(*kind, *name) }); err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	restart := client.alive()
	if !*asJSON {
		fmt.Fprintf(stdout, "removed %s/%s from %s", *kind, *name, *path)
		if restart {
			fmt.Fprint(stdout, "; the running hub keeps its old configuration until it restarts")
		}
		fmt.Fprintln(stdout)
	}
	return ok(stdout, *asJSON, map[string]any{
		"kind": *kind, "name": *name, "applied": "file", "restart_required": restart,
	})
}

// editFailure names why a configuration edit was refused, in the terms a
// caller branches on.
func editFailure(err error) failure {
	switch {
	case errors.Is(err, config.ErrNoSuchBackend):
		return failure{code: "no_such_backend", msg: err.Error(), exit: exitConfig}
	case errors.Is(err, config.ErrLastBackend):
		return failure{code: "last_backend", msg: err.Error(), exit: exitConfig}
	case errors.Is(err, config.ErrNoSuchKey):
		return failure{code: "no_such_key", msg: err.Error(), exit: exitConfig}
	case errors.Is(err, config.ErrNoSuchRoute):
		return failure{code: "no_such_route", msg: err.Error(), exit: exitConfig}
	default:
		return failure{code: "invalid_config", msg: err.Error(), exit: exitConfig}
	}
}

// runBackendsAdd adds or replaces one entry. A running hub that answers
// applies the change itself through the page's route, so what it serves and
// what the file says stay the same; otherwise the file is edited for the next
// start.
func runBackendsAdd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backends add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	offline := fs.Bool("offline", false, "write the file even when a hub is answering")
	rawURL := fs.String("url", "", "hub URL (default: bind from the configuration)")
	flagToken := fs.String("token", "", "admin bearer token (default: found from the configuration's env names)")
	file := fs.String("f", "", "entry file, or - for stdin")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	entry, err := readEntry(stdin, *file)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	client, cfg, err := hubFor(*path, *rawURL, *flagToken)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	name := entryName(entry)

	if !*offline && client.alive() {
		if err := client.saveBackend(entry); err != nil {
			return finish(stdout, stderr, *asJSON, withAdminHint(err))
		}
		if !*asJSON {
			fmt.Fprintf(stdout, "added %s/%s; the running hub applied it\n", entry.Kind, name)
		}
		return ok(stdout, *asJSON, map[string]any{
			"kind": entry.Kind, "name": name, "applied": "live", "restart_required": false,
		})
	}
	if cfg == nil {
		return finish(stdout, stderr, *asJSON, configMustExist(*path))
	}
	if _, err := editConfig(*path, func(c *config.Config) error { return c.UpsertBackend(entry.Kind, entry.Spec) }); err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	restart := client.alive()
	if !*asJSON {
		fmt.Fprintf(stdout, "added %s/%s to %s", entry.Kind, name, *path)
		if restart {
			fmt.Fprint(stdout, "; the running hub keeps its old configuration until it restarts")
		}
		fmt.Fprintln(stdout)
	}
	return ok(stdout, *asJSON, map[string]any{
		"kind": entry.Kind, "name": name, "applied": "file", "restart_required": restart,
	})
}

// runBackendsTest probes one entry without saving it. When a hub answers, the
// probe runs there, with the environment the hub will actually use; otherwise
// it runs here, which is the same check on this machine's environment.
func runBackendsTest(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backends test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	offline := fs.Bool("offline", false, "probe from this process even when a hub is answering")
	rawURL := fs.String("url", "", "hub URL (default: bind from the configuration)")
	flagToken := fs.String("token", "", "admin bearer token (default: found from the configuration's env names)")
	file := fs.String("f", "", "entry file, or - for stdin")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	entry, err := readEntry(stdin, *file)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	if !*offline {
		client, _, cerr := hubFor(*path, *rawURL, *flagToken)
		if cerr != nil && !isNoConfig(cerr) {
			return finish(stdout, stderr, *asJSON, cerr)
		}
		if cerr == nil && client.alive() {
			data, err := client.backendTest(entry)
			if err != nil {
				return finish(stdout, stderr, *asJSON, withAdminHint(err))
			}
			var v probeView
			if err := json.Unmarshal(data, &v); err != nil {
				return finish(stdout, stderr, *asJSON, failure{code: "hub_refused", msg: "the hub's test answer is not JSON", exit: exitFailed})
			}
			return reportProbe(entry.Kind, v, stdout, stderr, *asJSON)
		}
	}
	return reportProbe(entry.Kind, probeLocally(entry), stdout, stderr, *asJSON)
}

// probeView is what a probe answers, whether the hub ran it or this process
// did: the page's test route writes the same facts.
type probeView struct {
	OK        bool     `json:"ok"`
	Error     string   `json:"error,omitempty"`
	LatencyMS int64    `json:"latency_ms"`
	Count     int      `json:"count"`
	Models    []string `json:"models"`
	Checked   string   `json:"checked"`
}

func reportProbe(kind string, v probeView, stdout, stderr io.Writer, asJSON bool) int {
	if !v.OK {
		return finish(stdout, stderr, asJSON, failure{code: "probe_failed", msg: v.Error, exit: exitFailed})
	}
	models := v.Models
	if len(models) > 20 {
		models = models[:20]
	}
	if models == nil {
		models = []string{}
	}
	if !asJSON {
		fmt.Fprintf(stdout, "%s: ok, %d model(s) in %d ms (%s)\n", kind, v.Count, v.LatencyMS, v.Checked)
	}
	return ok(stdout, asJSON, map[string]any{
		"kind": kind, "latency_ms": v.LatencyMS, "count": v.Count, "models": models, "checked": v.Checked,
	})
}

// probeLocally builds the entry with the same code the hub's test route uses
// and asks it for its models, with this process's environment: a node's token
// and a provider's key are read here, not from a hub that may not be running.
func probeLocally(e config.Entry) probeView {
	b, err := hub.BuildOne(e.Kind, e.Spec)
	if err != nil {
		return probeView{OK: false, Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	checked := "models"
	if e.Kind == "anthropic" || e.Kind == "google" {
		// The probe proves the entry and the key in this environment; the
		// models are the ones the entry declares.
		checked = "config"
	}
	start := time.Now()
	list, err := b.Models(ctx)
	latency := time.Since(start).Milliseconds()
	_ = b.Close()
	if err != nil {
		return probeView{OK: false, Error: err.Error()}
	}
	ids := make([]string, 0, len(list))
	for i, m := range list {
		if i == 20 {
			break
		}
		ids = append(ids, m.ID)
	}
	return probeView{OK: true, LatencyMS: latency, Count: len(list), Models: ids, Checked: checked}
}

// isNoConfig reports that a command found no configuration file. A probe does
// not need one: the entry is self-contained, so a machine with no hub.json yet
// still gets a local answer.
func isNoConfig(err error) bool {
	var f failure
	return errors.As(err, &f) && f.code == "no_config_file"
}

// withAdminHint adds the next command to a credential refusal, so an agent
// reading the message knows how to supply one instead of guessing.
func withAdminHint(err error) error {
	var f failure
	if !errors.As(err, &f) || f.code != "auth_required" {
		return err
	}
	f.msg += "; the CLI needs an admin token: set the token_env or an admin key's env, pass -token, or use -offline to write the file"
	return f
}
