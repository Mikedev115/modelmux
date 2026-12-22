//go:build windows

package backend

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// createNoWindow keeps a spawned llama-server from flashing a console window
// when the hub runs from a shortcut or another program.
const createNoWindow = 0x08000000

func commandFor(ctx context.Context, bin string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}

// guardTree has nothing to do: the job from SetupTreeCleanup already ends every
// spawned process with the hub.
func guardTree(*exec.Cmd) (release func(), err error) { return func() {}, nil }

// gracefulSignal asks taskkill to close the process and its children without
// /f. A console program can refuse, which is why Stop falls back to forceKill.
func gracefulSignal(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return taskkillTree(cmd.Process.Pid, false)
}

// forceKill takes the whole tree down, including a grandchild the graceful
// close did not reach.
func forceKill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return taskkillTree(cmd.Process.Pid, true)
}

// taskkillTree runs taskkill with an argument list and never through a shell:
// the pid is a number and nothing in the list can be read as a second command.
func taskkillTree(pid int, force bool) error {
	if pid <= 0 {
		return nil
	}
	args := []string{"/t", "/pid", strconv.Itoa(pid)}
	if force {
		args = []string{"/f", "/t", "/pid", strconv.Itoa(pid)}
	}
	out, err := exec.Command("taskkill", args...).CombinedOutput()
	if err == nil {
		return nil
	}
	// taskkill exits 128 when the process it was pointed at is already gone,
	// which for a teardown is success.
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 128 {
		return nil
	}
	return fmt.Errorf("taskkill %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
}
