package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
)

// failure is a command's refusal: a code a machine branches on, a sentence a
// person reads, and the exit code the process leaves behind.
type failure struct {
	code string
	msg  string
	exit int
}

func (f failure) Error() string { return f.msg }

func failUsage(format string, args ...any) failure {
	return failure{code: "usage", msg: fmt.Sprintf(format, args...), exit: exitUsage}
}

// loadFileError names why a configuration file could not be read: a missing
// file is not an invalid configuration, and an agent fixes the two differently.
func loadFileError(path string, err error) failure {
	if errors.Is(err, iofs.ErrNotExist) {
		return failure{code: "no_config_file", msg: fmt.Sprintf("%s: no such file", path), exit: exitFailed}
	}
	return failure{code: "invalid_config", msg: err.Error(), exit: exitConfig}
}

// ok prints the one object a machine asked for. A text-mode command has
// already written its lines; body is the JSON answer without "ok".
func ok(stdout io.Writer, asJSON bool, body map[string]any) int {
	if !asJSON {
		return exitOK
	}
	out := make(map[string]any, len(body)+1)
	for k, v := range body {
		out[k] = v
	}
	out["ok"] = true
	_ = json.NewEncoder(stdout).Encode(out)
	return exitOK
}

// finish prints a refusal in the shape the caller asked for and returns its
// exit code. JSON goes to stdout so one stream carries the whole answer; text
// goes to stderr, where a person looks for it.
func finish(stdout, stderr io.Writer, asJSON bool, err error) int {
	if err == nil {
		return exitOK
	}
	var f failure
	if !errors.As(err, &f) {
		f = failure{code: "failed", msg: err.Error(), exit: exitFailed}
	}
	if asJSON {
		_ = json.NewEncoder(stdout).Encode(map[string]any{
			"ok": false,
			"error": map[string]any{
				"code":    f.code,
				"message": f.msg,
			},
		})
	} else {
		fmt.Fprintln(stderr, "modelmux:", f.msg)
	}
	return f.exit
}

// configMustExist is the failure of a command that has nothing to work on.
func configMustExist(path string) failure {
	return failure{code: "no_config_file", msg: fmt.Sprintf("%s: no such file; run \"modelmux init\" first", path), exit: exitFailed}
}
