//go:build !windows

package backend

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

// commandFor gives the child its own process group, so a signal reaches every
// process llama-server started.
func commandFor(ctx context.Context, bin string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// guardScript waits for its input to end, then kills the process group it was
// given. The signals a terminal or a service manager sends to everything at
// once are ignored: the guard must outlive the hub to be of any use.
const guardScript = `trap '' HUP INT TERM; read -r _; kill -s KILL -- "-$1"`

// guardTree leaves a small shell beside the process that takes its whole group
// down if the hub dies without stopping it: killed outright, out of memory, a
// panic. Nothing else would, and the server left behind keeps its memory and
// its port. The shell reads a pipe only this process holds open, so the kernel
// wakes it however the hub ends.
//
// release dismisses the guard once the process is gone, before its id can be
// given to another one.
func guardTree(cmd *exec.Cmd) (release func(), err error) {
	guard := exec.Command("/bin/sh", "-c", guardScript, "llama-server-guard", strconv.Itoa(cmd.Process.Pid))
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	pipe, err := guard.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := guard.Start(); err != nil {
		_ = pipe.Close()
		return nil, err
	}
	return func() {
		// Killed before Wait closes the pipe, which is what it waits for.
		_ = guard.Process.Kill()
		_ = guard.Wait()
	}, nil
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
