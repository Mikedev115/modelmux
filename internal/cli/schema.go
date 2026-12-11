package cli

import (
	"flag"
	"fmt"
	"io"

	"github.com/Mikedev115/modelmux/internal/config"
)

// runSchema prints the shape hub.json accepts. It reads no file and no
// environment: the answer describes the format this build reads, so it is the
// same on a machine that has never run a hub.
//
// -json is accepted and implied — the output is JSON either way — so a caller
// that writes it out of habit is not refused here.
func runSchema(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modelmux schema", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Bool("json", true, "print JSON (implied: the output is JSON)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: modelmux schema [-json]")
	}
	if code, done := parseFlags(fs, args); done {
		return code
	}
	data, err := config.JSONSchema()
	if err != nil {
		return finish(stdout, stderr, false, failure{code: "failed", msg: err.Error(), exit: exitFailed})
	}
	_, _ = stdout.Write(data)
	return exitOK
}
