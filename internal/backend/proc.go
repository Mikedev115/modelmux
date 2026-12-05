package backend

import (
	"os/exec"
	"sync"
	"time"
)

// execSpawn is SpawnFunc for a real llama-server.
func execSpawn(bin string, args []string) (Process, error) {
	cmd := commandFor(bin, args)
	tail := &tailWriter{}
	cmd.Stdout = tail
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &osProc{cmd: cmd, done: make(chan struct{}), tail: tail}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

type osProc struct {
	cmd  *exec.Cmd
	done chan struct{}
	tail *tailWriter
}

func (p *osProc) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	err := p.cmd.Process.Kill()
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
