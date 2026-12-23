package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// runPath handles `modelmux path add|remove [folder]`: put the folder this
// modelmux.exe sits in (or the one named) on or off the user's PATH, so
// `modelmux` answers in any terminal opened afterwards. The Windows installer
// runs it after copying the files and the uninstaller runs it before removing
// them; a person who unpacked a zip can run it by hand.
//
// The installer does not edit PATH itself: NSIS's registry strings stop at
// 1024 characters and PowerShell's SetEnvironmentVariable expands %VARS%,
// each of which corrupts a PATH (the same two ways Aetox CLI's installer
// learned to avoid). Only the user's PATH is touched — never the machine's,
// and no elevation is asked for.
func runPath(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	var rest []string
	for _, a := range args {
		switch a {
		case "-json":
			asJSON = true
		case "-h", "-help", "--help":
			fmt.Fprintln(stderr, pathUsage)
			return exitOK
		default:
			if strings.HasPrefix(a, "-") {
				return finish(stdout, stderr, asJSON, failUsage("modelmux path: unknown flag %q", a))
			}
			rest = append(rest, a)
		}
	}

	if len(rest) < 1 || len(rest) > 2 {
		fmt.Fprintln(stderr, pathUsage)
		return exitUsage
	}
	op := strings.ToLower(rest[0])
	if op != "add" && op != "remove" {
		fmt.Fprintln(stderr, pathUsage)
		return exitUsage
	}

	var dir string
	if len(rest) == 2 {
		dir = rest[1]
	} else {
		exe, err := os.Executable()
		if err != nil {
			return finish(stdout, stderr, asJSON, failure{code: "failed", msg: "finding this modelmux.exe: " + err.Error(), exit: exitFailed})
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		dir = filepath.Dir(exe)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}

	changed, err := editUserPath(dir, op == "add")
	if err != nil {
		return finish(stdout, stderr, asJSON, failure{code: "failed", msg: "editing the user PATH: " + err.Error(), exit: exitFailed})
	}
	if !asJSON {
		switch {
		case op == "add" && changed:
			fmt.Fprintf(stdout, "added %s to the user PATH — open a new terminal and run modelmux\n", dir)
		case op == "add":
			fmt.Fprintf(stdout, "%s is already on the user PATH\n", dir)
		case changed:
			fmt.Fprintf(stdout, "removed %s from the user PATH\n", dir)
		default:
			fmt.Fprintf(stdout, "%s is not on the user PATH\n", dir)
		}
	}
	return ok(stdout, asJSON, map[string]any{
		"action":  op,
		"folder":  dir,
		"changed": changed,
	})
}

const pathUsage = "usage: modelmux path add|remove [folder] [-json]"

// editUserPath is the platform half; a var so a test can drive the command
// without touching the machine's real PATH.
var editUserPath = platformEditUserPath

// pathWith is raw — a PATH value as stored, %VARS% unexpanded — with dir
// removed wherever it appears (case and a trailing slash ignored) and, for
// add, put back once at the end. Empty entries are dropped; every other entry
// keeps its place and its spelling.
func pathWith(raw, dir string, add bool) string {
	norm := func(s string) string {
		return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), `\/`))
	}
	want := norm(dir)
	var keep []string
	for _, e := range strings.Split(raw, ";") {
		if strings.TrimSpace(e) == "" || norm(e) == want {
			continue
		}
		keep = append(keep, e)
	}
	if add {
		keep = append(keep, dir)
	}
	return strings.Join(keep, ";")
}
