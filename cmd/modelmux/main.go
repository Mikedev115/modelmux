// Command modelmux is a hub: one OpenAI-shaped endpoint in front of the model
// servers on this machine. internal/cli holds the commands; this file only
// hands it the process.
package main

import (
	"os"

	"github.com/Mikedev115/modelmux/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
