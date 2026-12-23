package backend

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"sync"
	"time"
)

// execSpawn is SpawnFunc for a real llama-server.
func execSpawn(bin string, args, env []string) (Process, error) {
	// The context exists only to give exec a Cancel hook; Stop never cancels
	// it, because cancelling starts WaitDelay at once (see Stop).
	ctx, cancel := context.WithCancel(context.Background())
	cmd := commandFor(ctx, bin, args)
	cmd.Env = env
	// Cancel runs when the context is cancelled; signalling the tree rather
	// than calling Process.Kill lets llama-server unload the model and exit
	// instead of being cut off mid-write.
	cmd.Cancel = func() error { return gracefulSignal(cmd) }
	// A grandchild that inherited stdout/stderr keeps Wait blocked long after
	// the server is gone; without WaitDelay the entry never sees Exited.
	cmd.WaitDelay = 10 * time.Second
	tail := &tailWriter{}
	cmd.Stdout = tail
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	release, err := guardTree(cmd)
	if err != nil {
		// The model still serves; it only loses its cleanup after a hub crash.
		slog.Warn("llama-server will outlive this hub if the hub is killed", "error", err)
		release = func() {}
	}
	p := &osProc{cmd: cmd, done: make(chan struct{}), tail: tail, cancel: cancel}
	go func() {
		_ = cmd.Wait()
		release()
		// Wait has returned, so the watcher goroutine is gone and this cannot
		// reach Cancel on a process that already exited.
		cancel()
		close(p.done)
	}()
	return p, nil
}

type osProc struct {
	cmd    *exec.Cmd
	done   chan struct{}
	tail   *tailWriter
	cancel func()
}

// Stop asks the process to exit, gives it grace to do so, then kills what is
// left of its tree. It returns an error only when the tree survives the forced
// kill: a server that had already exited was stopped.
func (p *osProc) Stop(grace time.Duration) error {
	if p.cmd.Process == nil {
		return nil
	}
	// Not p.cancel(): cancelling the context starts WaitDelay immediately,
	// which closes the pipes and caps the grace window to whatever is left of
	// it instead of the grace this call was given.
	_ = gracefulSignal(p.cmd)
	select {
	case <-p.done:
		return nil
	case <-time.After(grace):
	}
	_ = forceKill(p.cmd)
	select {
	case <-p.done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("process %d is still running after a forced kill", p.cmd.Process.Pid)
	}
}

// Kill is the close-time stop: no grace, because the hub is going away and a
// process left behind holds VRAM and a port nothing will reclaim.
func (p *osProc) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	err := forceKill(p.cmd)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
	}
	return err
}

func (p *osProc) Exited() <-chan struct{} { return p.done }

func (p *osProc) Tail() string { return p.tail.String() }

// tailWriter keeps the last 4 KiB a process printed, for the error a failed
// start reports.
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	t.mu.Unlock()
	return len(p), nil
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
