// Package cli is the modelmux command line: the hub itself, and the
// configuration commands a person or an agent drives it with.
//
// Every command answers a machine as well as a person: -json puts one object
// on stdout, errors leave the process with a code from this file, and nothing
// else is written to stdout, so a caller can read the answer without parsing
// a log.
package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Version is what -version prints and what /hub/v1/state reports.
const Version = "0.4.0"

// Exit codes. A caller branches on these instead of on the message.
const (
	exitOK     = 0
	exitFailed = 1 // the command ran and did not succeed: unreachable hub, probe failed, write failed
	exitUsage  = 2 // the command line itself is wrong
	exitConfig = 3 // the configuration is invalid
	exitAuth   = 4 // the hub refused the credential
)

// defaultConfigPath is the file a command reads when -config is absent.
func defaultConfigPath() string {
	if p := os.Getenv("MODELMUX_CONFIG"); p != "" {
		return p
	}
	return "hub.json"
}

// Run carries out one command line and returns the process exit code. stdin
// is what -f - reads: an agent can pipe one entry in without a file.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, rest := args[0], args[1:]
		switch cmd {
		case "serve":
			return runServe(rest, stdout, stderr)
		case "init":
			return runInit(rest, stdout, stderr)
		case "validate":
			return runValidate(rest, stdout, stderr)
		case "schema":
			return runSchema(rest, stdout, stderr)
		case "backends":
			return runBackends(rest, stdin, stdout, stderr)
		case "keys":
			return runKeys(rest, stdout, stderr)
		case "routes":
			return runRoutes(rest, stdout, stderr)
		case "status":
			return runStatus(rest, stdout, stderr)
		case "models":
			return runModels(rest, stdout, stderr)
		case "doctor":
			return runDoctor(rest, stdout, stderr)
		case "path":
			return runPath(rest, stdout, stderr)
		case "version":
			fmt.Fprintln(stdout, "modelmux", Version)
			return exitOK
		case "help":
			usage(stdout)
			return exitOK
		default:
			fmt.Fprintf(stderr, "modelmux: %q is not a command\n", cmd)
			fmt.Fprintln(stderr, "run \"modelmux help\" for the command list")
			return exitUsage
		}
	}
	return runServe(args, stdout, stderr)
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `modelmux - one OpenAI-shaped endpoint in front of every model server on this machine

usage:
  modelmux [serve] [flags]     start the hub (the default when no command is given)
  modelmux init [flags]        write a starter configuration
  modelmux validate [flags]    check a configuration file
  modelmux schema              the JSON Schema of hub.json
  modelmux backends list       list the configured backends
  modelmux backends add        add or replace one backend entry
  modelmux backends rm         remove one backend entry
  modelmux backends test       probe one entry without saving it
  modelmux keys list|add|rm    the credentials a client may present
  modelmux routes list|add|rm  which backends serve a model name
  modelmux status              what the running hub serves right now
  modelmux models              the model ids a client sees
  modelmux doctor              can this machine serve this configuration?
  modelmux path add|remove     put this modelmux folder on/off the user PATH (Windows)
  modelmux version             print the version
  modelmux help                print this text

serve flags:
  -config path   configuration file (default $MODELMUX_CONFIG or hub.json)
  -addr host:port  listen address; overrides bind in the configuration
  -version       print the version and exit

init flags: -config path, -bind host:port, -force, -json
validate flags: -config path, -json
schema always prints JSON; its -json flag is accepted and implied
backends flags: -config path, -json; add/rm take -offline to write the file
  instead of letting a running hub apply the change, and -url/-token to reach
  a hub that is not the one the file describes
keys and routes are read when the hub starts: their commands write the file
  and report restart_required when a hub is answering
status, models and doctor take -url/-token to reach a hub that is not the one
  the file describes; doctor also takes -probe=false to check only the build`)
}
