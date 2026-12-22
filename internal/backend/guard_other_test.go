//go:build !windows

package backend

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const guardHubEnv = "MODELMUX_TEST_GUARD_HUB"

// TestGuardHubHelper is the hub that TestKilledHubLeavesNoModelBehind kills. Its
// model is a wrapper script, so the process that must die is a grandchild.
func TestGuardHubHelper(t *testing.T) {
	pidFile := os.Getenv(guardHubEnv)
	if pidFile == "" {
		t.Skip("run by TestKilledHubLeavesNoModelBehind")
	}
	if _, err := execSpawn("/bin/sh", []string{"-c", `sleep 60 & echo "$$ $!" > "$0"; wait`, pidFile}, os.Environ()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if b, _ := os.ReadFile(pidFile); strings.HasSuffix(string(b), "\n") {
			fmt.Printf("pids %s", b)
			time.Sleep(time.Minute)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the script never started")
}

func TestKilledHubLeavesNoModelBehind(t *testing.T) {
	hub := exec.Command(os.Args[0], "-test.run=^TestGuardHubHelper$", "-test.v")
	hub.Env = append(os.Environ(), guardHubEnv+"="+t.TempDir()+"/pids")
	out, err := hub.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	var script, model int
	for sc := bufio.NewScanner(out); script == 0 && sc.Scan(); {
		_, _ = fmt.Sscanf(sc.Text(), "pids %d %d", &script, &model)
	}
	_ = hub.Process.Kill()
	_ = hub.Wait()
	if script <= 0 || model <= 0 {
		t.Fatal("the helper did not report its processes")
	}
	t.Cleanup(func() { _ = syscall.Kill(-script, syscall.SIGKILL) })
	waitFor(t, func() bool { return gone(model) && gone(script) }, 5*time.Second)
}

// gone counts a zombie as gone: whether an orphan is reaped is up to the
// machine's init, and a container's may never do it.
func gone(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return true
	}
	st, err := exec.Command("ps", "-o", "stat=", "-p", fmt.Sprint(pid)).Output()
	return err != nil || strings.HasPrefix(strings.TrimSpace(string(st)), "Z")
}

// A guard left behind by a model that stopped normally would one day kill
// whatever process group got its number.
func TestGuardLeavesWithItsProcess(t *testing.T) {
	cmd := commandFor(t.Context(), "sleep", []string{"60"})
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = forceKill(cmd); _ = cmd.Wait() }()
	release, err := guardTree(cmd)
	if err != nil {
		t.Fatal(err)
	}
	release()
	time.Sleep(200 * time.Millisecond)
	if err := syscall.Kill(cmd.Process.Pid, 0); err != nil {
		t.Fatal("releasing the guard killed the process it was guarding")
	}
}
