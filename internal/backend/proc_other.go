//go:build !windows

package backend

import "os/exec"

func commandFor(bin string, args []string) *exec.Cmd {
	return exec.Command(bin, args...)
}
