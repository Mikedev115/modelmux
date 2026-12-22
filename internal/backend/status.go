package backend

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"time"
)

// ModelStatus says what a model that is not simply idle or loaded is doing, or
// why its last start did not work. Loaded alone cannot tell a model that takes
// a minute to start from one that never will.
type ModelStatus struct {
	// Phase is waiting (for memory another model holds), loading, stopping, or
	// failed. A failed model is started again by the next request for it.
	Phase string `json:"phase"`
	// Progress is a fraction of the load. It is set only when the model server
	// reports one; stock llama-server does not.
	Progress *float64 `json:"progress,omitempty"`
	// ElapsedMS is the time spent in the phase; absent for failed.
	ElapsedMS int64 `json:"elapsed_ms,omitempty"`
	// LastLoadMS is how long this model took to load the last time it did.
	LastLoadMS int64 `json:"last_load_ms,omitempty"`
	// Code is why it failed: port_busy, no_memory, exited, crashed, timeout or
	// start_failed.
	Code string `json:"code,omitempty"`
	// Detail is the error itself. It can name paths on this machine.
	Detail string `json:"detail,omitempty"`
}

const (
	phaseWaiting  = "waiting"
	phaseLoading  = "loading"
	phaseStopping = "stopping"
	phaseFailed   = "failed"
)

var (
	errPortHeld     = errors.New("held by another program")
	errExitedEarly  = errors.New("exited while loading")
	errStartTimeout = errors.New("not ready in time")
	errNoAnswer     = errors.New("no answer to a model list request")
)

// enterLocked starts a phase, with mu held. "" is no phase: idle or loaded.
func (e *entry) enterLocked(phase string) {
	e.phase, e.phaseAt, e.progress = phase, time.Now(), nil
}

// startedLocked records how a start ended, with mu held.
func (e *entry) startedLocked(err error) {
	took := time.Since(e.phaseAt)
	e.enterLocked("")
	switch {
	case err == nil:
		e.lastLoad = took
		e.failCode, e.failDetail = "", ""
	case errors.Is(err, errRetired), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// The request went away while it waited; nothing is wrong with the model.
	default:
		e.failCode, e.failDetail = startFailure(err), err.Error()
	}
}

func startFailure(err error) string {
	switch {
	case errors.Is(err, errPortHeld):
		return "port_busy"
	case errors.Is(err, ErrNoBudget):
		return "no_memory"
	case errors.Is(err, errExitedEarly):
		return "exited"
	case errors.Is(err, errStartTimeout):
		return "timeout"
	}
	return "start_failed"
}

// statusLocked is what the state route shows, with mu held; nil when loaded
// says it all.
func (e *entry) statusLocked() *ModelStatus {
	switch {
	case e.phase != "":
		return &ModelStatus{
			Phase:      e.phase,
			Progress:   e.progress,
			ElapsedMS:  max(time.Since(e.phaseAt).Milliseconds(), 1),
			LastLoadMS: e.lastLoad.Milliseconds(),
		}
	case e.proc == nil && e.failCode != "":
		return &ModelStatus{Phase: phaseFailed, Code: e.failCode, Detail: e.failDetail}
	}
	return nil
}

// Unreachable names why a backend could not be asked for its models, in a word
// a page can translate: timeout, refused, dns, unauthorized or error.
func Unreachable(err error) string {
	var dns *net.DNSError
	var timed interface{ Timeout() bool }
	switch {
	case errors.As(err, &dns):
		return "dns"
	// 10061 is what Windows calls a refused connection; Go keeps its own
	// ECONNREFUSED there, which the network never returns.
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.Errno(10061)):
		return "refused"
	case errors.Is(err, errNoAnswer), errors.As(err, &timed) && timed.Timeout():
		return "timeout"
	case strings.Contains(err.Error(), "answered 401"), strings.Contains(err.Error(), "answered 403"):
		return "unauthorized"
	}
	return "error"
}
