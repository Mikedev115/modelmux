package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Mikedev115/modelmux/internal/config"
)

// runInit writes the smallest configuration a hub can start from: this
// machine's Ollama at its default address. It is the quickstart in one
// command, and the file it writes is loaded back before it is reported as
// written, so what a caller hears has been proven to load.
func runInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modelmux init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file to write")
	bind := fs.String("bind", config.DefaultBind, "listen address")
	force := fs.Bool("force", false, "write over an existing file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: modelmux init [-config hub.json] [-bind host:port] [-force] [-json]")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	cfg := &config.Config{
		Bind:     *bind,
		TokenEnv: config.DefaultTokenEnv,
		Ollama:   []config.OllamaSpec{{Name: "local"}},
	}
	// Normalize is what a start would do to this file; doing it before the
	// write means a bind that cannot serve is refused with no file left at
	// all, instead of one that only fails at the next start.
	if err := cfg.Normalize(); err != nil {
		return finish(stdout, stderr, *asJSON, failure{code: "invalid_config", msg: err.Error(), exit: exitConfig})
	}
	if _, err := os.Stat(*path); err == nil && !*force {
		return finish(stdout, stderr, *asJSON, failure{
			code: "exists",
			msg:  *path + " already exists; pass -force to write over it",
			exit: exitFailed,
		})
	}
	if err := config.Save(*path, cfg); err != nil {
		return finish(stdout, stderr, *asJSON, failure{code: "write_failed", msg: err.Error(), exit: exitFailed})
	}
	written, err := config.Load(*path)
	if err != nil {
		return finish(stdout, stderr, *asJSON, failure{code: "write_failed", msg: "wrote " + *path + " but it does not load back: " + err.Error(), exit: exitFailed})
	}

	if !*asJSON {
		fmt.Fprintf(stdout, "wrote %s\n", *path)
		fmt.Fprintf(stdout, "start it:   modelmux -config %s\n", *path)
		fmt.Fprintf(stdout, "client URL: http://%s/v1\n", written.Bind)
	}
	return ok(stdout, *asJSON, map[string]any{
		"path":     *path,
		"bind":     written.Bind,
		"backends": written.BackendCount(),
	})
}
