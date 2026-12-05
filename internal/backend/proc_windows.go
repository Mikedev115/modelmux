//go:build windows

package backend

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps a spawned llama-server from flashing a console window
// when the hub runs from a shortcut or another program.
const createNoWindow = 0x08000000

func commandFor(bin string, args []string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}
