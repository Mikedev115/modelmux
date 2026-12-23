package cli

import (
	"flag"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/Mikedev115/modelmux/internal/config"
)

// runKeys is the key group: one credential per client, whose token lives in
// the environment. Keys are read when the hub starts, so a change made while
// it runs says so instead of pretending to be live.
func runKeys(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: modelmux keys list|add|rm [flags]")
		return exitUsage
	}
	switch args[0] {
	case "list":
		return runKeysList(args[1:], stdout, stderr)
	case "add":
		return runKeysAdd(args[1:], stdout, stderr)
	case "rm":
		return runKeysRemove(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "modelmux keys: %q is not a subcommand (list, add, rm)\n", args[0])
		return exitUsage
	}
}

func runKeysList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keys list", flag.ContinueOnError)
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
	keys := keyViews(cfg)
	if !*asJSON {
		for _, k := range keys {
			fmt.Fprintf(stdout, "%s  env=%s", k.Name, k.TokenEnv)
			if len(k.Scope) > 0 {
				fmt.Fprintf(stdout, "  scope=%s", strings.Join(k.Scope, ","))
			}
			if k.RPM > 0 {
				fmt.Fprintf(stdout, "  rpm=%d", k.RPM)
			}
			if k.DailyRequests > 0 {
				fmt.Fprintf(stdout, "  daily=%d", k.DailyRequests)
			}
			if k.TPM > 0 {
				fmt.Fprintf(stdout, "  tpm=%d", k.TPM)
			}
			if k.DailyTokens > 0 {
				fmt.Fprintf(stdout, "  daily_tokens=%d", k.DailyTokens)
			}
			if k.MonthlyUSD > 0 {
				fmt.Fprintf(stdout, "  monthly_usd=%s", strconv.FormatFloat(k.MonthlyUSD, 'f', -1, 64))
			}
			fmt.Fprintln(stdout)
		}
	}
	return ok(stdout, *asJSON, map[string]any{"path": *path, "keys": keys})
}

func runKeysAdd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keys add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	name := fs.String("name", "", "key name")
	env := fs.String("env", "", "environment variable holding the token")
	scope := fs.String("scope", "", "comma list: local, remote, admin, backend names, or model:<glob>")
	rpm := fs.Int("rpm", 0, "chat requests a minute; 0 is no cap")
	daily := fs.Int("daily", 0, "requests a day to backends off this machine; 0 is no cap")
	tpm := fs.Int("tpm", 0, "tokens a minute; 0 is no cap")
	dailyTokens := fs.Int("daily-tokens", 0, "tokens a day; 0 is no cap")
	monthlyUSD := fs.Float64("monthly-usd", 0, "USD a month; 0 is no cap")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if *name == "" || *env == "" {
		return finish(stdout, stderr, *asJSON, failUsage("both -name and -env are needed"))
	}
	if *tpm < 0 {
		return finish(stdout, stderr, *asJSON, failUsage("-tpm must not be negative"))
	}
	if *dailyTokens < 0 {
		return finish(stdout, stderr, *asJSON, failUsage("-daily-tokens must not be negative"))
	}
	if math.IsNaN(*monthlyUSD) || math.IsInf(*monthlyUSD, 0) || *monthlyUSD < 0 {
		return finish(stdout, stderr, *asJSON, failUsage("-monthly-usd must be a finite number, 0 or more"))
	}
	scopeList, err := splitList(*scope)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}

	spec := config.KeySpec{
		Name: *name, TokenEnv: *env, Scope: scopeList,
		RPM: *rpm, DailyRequests: *daily,
		TPM: *tpm, DailyTokens: *dailyTokens, MonthlyUSD: *monthlyUSD,
	}
	cfg, err := editConfig(*path, func(c *config.Config) error {
		c.UpsertKey(spec)
		return nil
	})
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	restart := hubRunning(cfg)
	if !*asJSON {
		fmt.Fprintf(stdout, "added key %s to %s", *name, *path)
		if restart {
			fmt.Fprintf(stdout, "; the running hub reads %s when it starts, so restart it", *env)
		} else {
			fmt.Fprintf(stdout, "; the hub reads %s when it starts", *env)
		}
		fmt.Fprintln(stdout)
	}
	return ok(stdout, *asJSON, map[string]any{
		"name": *name, "env": *env, "applied": "file", "restart_required": restart,
	})
}

func runKeysRemove(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keys rm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file")
	asJSON := fs.Bool("json", false, "print one JSON object")
	name := fs.String("name", "", "key name")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if *name == "" {
		return finish(stdout, stderr, *asJSON, failUsage("-name is needed"))
	}

	cfg, err := editConfig(*path, func(c *config.Config) error { return c.RemoveKey(*name) })
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	restart := hubRunning(cfg)
	if !*asJSON {
		fmt.Fprintf(stdout, "removed key %s from %s", *name, *path)
		if restart {
			fmt.Fprint(stdout, "; the running hub keeps accepting it until it restarts")
		}
		fmt.Fprintln(stdout)
	}
	return ok(stdout, *asJSON, map[string]any{
		"name": *name, "applied": "file", "restart_required": restart,
	})
}

// keyViews lists keys with an empty scope as a list rather than null.
func keyViews(c *config.Config) []config.KeySpec {
	out := make([]config.KeySpec, 0, len(c.Keys))
	for _, k := range c.Keys {
		if k.Scope == nil {
			k.Scope = []string{}
		}
		out = append(out, k)
	}
	return out
}

// splitList reads "a,b,c" into its entries and refuses a blank one, which
// would otherwise be dropped or refused later with a less useful message.
func splitList(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			return nil, failUsage("%q has an empty entry", raw)
		}
		out = append(out, p)
	}
	return out, nil
}
