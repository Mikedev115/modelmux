package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/Mikedev115/modelmux/internal/config"
)

// runValidate answers whether a configuration would start, without starting
// anything and without reading any secret: it is the file check, and doctor is
// the machine check.
func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modelmux validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file to check")
	asJSON := fs.Bool("json", false, "print one JSON object")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: modelmux validate [-config hub.json] [-json]")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	cfg, err := config.Load(*path)
	if err != nil {
		return finish(stdout, stderr, *asJSON, loadFileError(*path, err))
	}
	warnings := cfg.Warnings()
	if warnings == nil {
		warnings = []string{}
	}
	if !*asJSON {
		fmt.Fprintf(stdout, "%s: ok\n", *path)
		for _, w := range warnings {
			fmt.Fprintf(stdout, "warning: %s\n", w)
		}
	}
	return ok(stdout, *asJSON, map[string]any{
		"path":     *path,
		"bind":     cfg.Bind,
		"backends": cfg.BackendCount(),
		"warnings": warnings,
	})
}
