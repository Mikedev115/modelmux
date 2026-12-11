//go:build !windows

package backend

import (
	"context"
	"os/exec"
	"syscall"
)

// commandFor gives the child its own process group, so a signal reaches every
// process llama-server started and none of them survives the hub as an orphan
// holding VRAM and a port.
func commandFor(ctx context.Context, bin string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// gracefulSignal asks the whole group to shut down, so llama-server can unload
// its model and close its port instead of being torn down.
func gracefulSignal(cmd *exec.Cmd) error { return signalTree(cmd, syscall.SIGTERM) }

// forceKill takes the whole group down, including a grandchild the graceful
// signal did not reach.
func forceKill(cmd *exec.Cmd) error { return signalTree(cmd, syscall.SIGKILL) }

// signalTree targets the group the child leads, falling back to the single pid
// when the group is already gone. A pid of zero or less is never signalled:
// kill(0) and kill(-0) reach this process's own group.
func signalTree(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, sig); err == nil {
		return nil
	}
	return syscall.Kill(pid, sig)
}
