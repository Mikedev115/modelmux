package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/Mikedev115/modelmux/internal/config"
)

// runStatus answers what the running hub is serving right now: the machine,
// the backends and every model, from /hub/v1/state — the route the page and
// Aetox read.
func runStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file; it says where the hub is")
	rawURL := fs.String("url", "", "hub URL (default: bind from the configuration)")
	flagToken := fs.String("token", "", "bearer token (default: found from the configuration's env names)")
	asJSON := fs.Bool("json", false, "print one JSON object")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	cfg, err := optionalConfig(*path)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	client, err := clientFor(rawURL, *flagToken, cfg)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	data, err := client.state()
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	var state stateView
	if err := json.Unmarshal(data, &state); err != nil {
		return finish(stdout, stderr, *asJSON, failure{code: "hub_refused", msg: "the hub's state answer is not JSON", exit: exitFailed})
	}
	if !*asJSON {
		fmt.Fprintf(stdout, "%s %s/%s, modelmux %s, up %s\n",
			state.Machine.Hostname, state.Machine.OS, state.Machine.Arch, state.Machine.Version, uptime(state.Machine.UptimeSeconds))
		for _, b := range state.Backends {
			line := b.Name
			if b.Remote {
				line += " (remote)"
			}
			if b.BudgetMB > 0 {
				line += fmt.Sprintf(", %d/%d MB", b.UsedMB, b.BudgetMB)
			}
			if b.Problem != nil {
				line += " offline (" + b.Problem.Code + ")"
			}
			fmt.Fprintln(stdout, "backend "+line)
		}
		for _, m := range state.Models {
			line := m.ID + "  " + m.Backend
			if m.Remote {
				line += " (remote)"
			}
			if m.Loaded {
				line += " loaded"
			}
			if st := m.Status; st != nil {
				line += " " + st.Phase
				if st.Progress != nil {
					line += fmt.Sprintf(" %.0f%%", *st.Progress*100)
				}
				if st.Code != "" {
					line += " (" + st.Code + ")"
				}
			}
			fmt.Fprintln(stdout, "model "+line)
		}
	}
	return ok(stdout, *asJSON, map[string]any{"state": json.RawMessage(data)})
}

// runModels answers what a client sees: the same list /v1/models returns, with
// the ids a key may reach under the prefixes the configuration gives them.
func runModels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", defaultConfigPath(), "configuration file; it says where the hub is")
	rawURL := fs.String("url", "", "hub URL (default: bind from the configuration)")
	flagToken := fs.String("token", "", "bearer token (default: found from the configuration's env names)")
	asJSON := fs.Bool("json", false, "print one JSON object")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	cfg, err := optionalConfig(*path)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	client, err := clientFor(rawURL, *flagToken, cfg)
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	data, err := client.models()
	if err != nil {
		return finish(stdout, stderr, *asJSON, err)
	}
	var list struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return finish(stdout, stderr, *asJSON, failure{code: "hub_refused", msg: "the hub's model list is not JSON", exit: exitFailed})
	}
	if !*asJSON {
		for _, m := range list.Data {
			fmt.Fprintf(stdout, "%s  %s\n", m.ID, m.OwnedBy)
		}
	}
	return ok(stdout, *asJSON, map[string]any{"models": json.RawMessage(data)})
}

// optionalConfig reads the configuration when there is one. A hub named by
// -url needs no file, so a missing file is not an error here; a file that is
// there and does not load still is.
func optionalConfig(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		f := loadFileError(path, err)
		if f.code == "no_config_file" {
			return nil, nil
		}
		return nil, f
	}
	return cfg, nil
}

// clientFor builds the client a read command uses, from -url or the file.
func clientFor(rawURL *string, flagToken string, cfg *config.Config) (*hubClient, error) {
	base, err := hubBase(*rawURL, cfg)
	if err != nil {
		return nil, err
	}
	return newHubClient(base, discoverToken(flagToken, cfg)), nil
}

// stateView is the part of /hub/v1/state a person reads in text mode.
type stateView struct {
	Machine struct {
		Hostname      string `json:"hostname"`
		OS            string `json:"os"`
		Arch          string `json:"arch"`
		Version       string `json:"version"`
		UptimeSeconds int64  `json:"uptime_s"`
	} `json:"machine"`
	Backends []struct {
		Name     string `json:"name"`
		Remote   bool   `json:"remote"`
		BudgetMB int    `json:"budget_mb"`
		UsedMB   int    `json:"used_mb"`
		Problem  *struct {
			Code string `json:"code"`
		} `json:"problem"`
	} `json:"backends"`
	Models []struct {
		ID            string `json:"id"`
		Backend       string `json:"backend"`
		Remote        bool   `json:"remote"`
		ContextLength int    `json:"context_length"`
		Loaded        bool   `json:"loaded"`
		Status        *struct {
			Phase    string   `json:"phase"`
			Progress *float64 `json:"progress"`
			Code     string   `json:"code"`
		} `json:"status"`
	} `json:"models"`
}

// uptime is a duration a person reads at a glance.
func uptime(seconds int64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%dh%dm", seconds/3600, (seconds%3600)/60)
	default:
		return fmt.Sprintf("%dd%dh", seconds/86400, (seconds%86400)/3600)
	}
}
