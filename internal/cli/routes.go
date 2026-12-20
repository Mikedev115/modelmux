package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Mikedev115/modelmux/internal/config"
)

// runRoutes is the route group: which candidates serve a model name a client
// asks for, and what may move a request to the next one.
func runRoutes(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: modelmux routes list|add|rm [flags]")
		return exitUsage
	}
	switch args[0] {
	case "list":
		return runRoutesList(args[1:], stdout, stderr)
	case "add":
		return runRoutesAdd(args[1:], stdout, stderr)
	case "rm":
		return runRoutesRemove(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "modelmux routes: %q is not a subcommand (list, add, rm)\n", args[0])
		return exitUsage
	}
}

func runRoutesList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("routes list", flag.ContinueOnError)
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
	routes := routeViews(cfg)
	if !*asJSON {
		for _, r := range routes {
			fmt.Fprintf(stdout, "%s -> %s", r.Model, strings.Join(r.Chain, ", "))
			if len(r.On) == 0 {
				fmt.Fprint(stdout, "  (no fallback)")
			} else {
				fmt.Fprintf(stdout, "  (on %s)", strings.Join(r.On, ", "))
			}
			fmt.Fprintln(stdout)
		}
	}
	return ok(stdout, *asJSON, map[string]any{"path": *path, "routes": routes})
}

func runRoutesAdd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("routes add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	model := fs.String("model", "", "the model id a client asks for")
	chain := fs.String("chain", "", "comma list of candidate model ids, in order")
	on := fs.String("on", "", "comma list of triggers: start_failed, http_error, empty_response; empty means never")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if *model == "" || *chain == "" {
		return finish(stdout, stderr, *asJSON, failUsage("both -model and -chain are needed"))
	}
	chainList, err := splitList(*chain)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	onList, err := splitList(*on)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}

	route := config.Route{Model: *model, Chain: chainList, On: onList}
	cfg, err := editConfig(*path, func(c *config.Config) error {
		c.UpsertRoute(route)
		return nil
	})
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	restart := hubRunning(cfg)
	if !*asJSON {
		fmt.Fprintf(stdout, "added route %s to %s", *model, *path)
		if len(onList) == 0 {
			fmt.Fprint(stdout, "; it never falls back")
		}
		if restart {
			fmt.Fprint(stdout, "; the running hub reads routes when it starts, so restart it")
		}
		fmt.Fprintln(stdout)
	}
	return ok(stdout, *asJSON, map[string]any{
		"model": *model, "chain": chainList, "on": onList, "applied": "file", "restart_required": restart,
	})
}

func runRoutesRemove(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("routes rm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	model := fs.String("model", "", "the model id the route is for")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if *model == "" {
		return finish(stdout, stderr, *asJSON, failUsage("-model is needed"))
	}

	cfg, err := editConfig(*path, func(c *config.Config) error { return c.RemoveRoute(*model) })
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	restart := hubRunning(cfg)
	if !*asJSON {
		fmt.Fprintf(stdout, "removed route %s from %s", *model, *path)
		if restart {
			fmt.Fprint(stdout, "; the running hub keeps routing it until it restarts")
		}
		fmt.Fprintln(stdout)
	}
	return ok(stdout, *asJSON, map[string]any{
		"model": *model, "applied": "file", "restart_required": restart,
	})
}

// routeViews lists routes with empty lists rather than null.
func routeViews(c *config.Config) []config.Route {
	out := make([]config.Route, 0, len(c.Routes))
	for _, r := range c.Routes {
		if r.Chain == nil {
			r.Chain = []string{}
		}
		if r.On == nil {
			r.On = []string{}
		}
		out = append(out, r)
	}
	return out
}
