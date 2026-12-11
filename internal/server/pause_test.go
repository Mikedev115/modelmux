package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// resident is one model's process as a llama.cpp backend holds it. Pause
// reaches it only through Unload, so what the test asserts is that the process
// stopped — not a number the test handed the handler.
type resident struct{ running bool }

// pausableFake is the llama.cpp kind as pause meets it: it owns its models'
// processes, lists each one's Loaded from that state, and Unload stops one.
type pausableFake struct {
	*fakeBackend
	mu    sync.Mutex
	procs map[string]*resident
}

func (p *pausableFake) Models(context.Context) ([]backend.ModelInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]backend.ModelInfo, 0, len(p.procs))
	for id, proc := range p.procs {
		out = append(out, backend.ModelInfo{ID: id, Backend: p.name, Loaded: proc.running})
	}
	return out, nil
}

func (p *pausableFake) Unload(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	proc := p.procs[id]
	if proc == nil || !proc.running {
		return backend.ErrUnknownModel
	}
	proc.running = false
	return nil
}

func (p *pausableFake) running(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.procs[id] != nil && p.procs[id].running
}

// pause refuses the model on this machine and resume brings it back, and the
// state route says which of the two the hub is in.
func TestPauseRefusesLocalChatAndResumeRestoresIt(t *testing.T) {
	s, _ := newTestServer("")

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/pause", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	// Nothing was resident, so the exact answer carries a zero count.
	if got := strings.TrimSpace(rec.Body.String()); got != `{"paused":true,"unloaded":0}` {
		t.Fatalf("pause answered %s", got)
	}

	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("chat while paused: %d %s, want 503", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"code":"paused"`) {
		t.Fatalf("chat refusal = %s, want code paused", body)
	}
	if !strings.Contains(body, "POST /hub/v1/resume") {
		t.Fatalf("chat refusal = %s, want the command that unblocks it", body)
	}

	if rec := do(t, s, http.MethodGet, "/hub/v1/state", "", ""); !strings.Contains(rec.Body.String(), `"paused":true`) {
		t.Fatalf("state while paused = %s", rec.Body)
	}

	rec = doFrom(t, s, http.MethodPost, "/hub/v1/resume", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"paused":false}` {
		t.Fatalf("resume answered %s", got)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`); rec.Code != http.StatusOK {
		t.Fatalf("chat after resume: %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(t, s, http.MethodGet, "/hub/v1/state", "", ""); !strings.Contains(rec.Body.String(), `"paused":false`) {
		t.Fatalf("state after resume = %s", rec.Body)
	}
}

// A paused refusal is a request the hub answered, so it writes the one line
// every request writes: it returns before any backend is called, which is where
// the ordinary request line sits, so without the helper the refusal an operator
// most needs during maintenance would be in no log at all.
func TestPausedRefusalIsLogged(t *testing.T) {
	s, _ := newTestServer("")
	ring := newLogRing(64)
	s.logs = ring

	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/pause", "", "", "127.0.0.1:5555"); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("chat while paused: %d %s, want 503", rec.Code, rec.Body)
	}

	lines := ring.tail(64)
	for _, line := range lines {
		if strings.Contains(line, "msg=request") &&
			strings.Contains(line, "status=503") &&
			strings.Contains(line, "code=paused") &&
			strings.Contains(line, "model=m1") {
			return
		}
	}
	t.Fatalf("the paused refusal wrote no request line; the ring holds:\n%s", strings.Join(lines, "\n"))
}

// The same refusal is a request the counters must hold: a 503 an operator
// cannot see in modelmux_requests_total is a refusal that never happened.
func TestPausedRefusalCountsInMetrics(t *testing.T) {
	s, _ := newTestServer("")

	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/pause", "", "", "127.0.0.1:5555"); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("chat while paused: %d %s, want 503", rec.Code, rec.Body)
	}

	rec := do(t, s, http.MethodGet, "/hub/v1/metrics", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: %d %s", rec.Code, rec.Body)
	}
	want := `modelmux_requests_total{model="m1",status="503"} 1`
	if body := rec.Body.String(); !strings.Contains(body, want) {
		t.Fatalf("metrics has no %q:\n%s", want, body)
	}
}

// A pause stops what is resident and counts only that: a model with no process
// has nothing to stop, and a second pause has nothing left either.
func TestPauseUnloadsResidentModelsAndCountsThem(t *testing.T) {
	ll := &pausableFake{
		fakeBackend: &fakeBackend{name: "gpu", ids: map[string]bool{"a": true, "b": true, "c": true}},
		procs: map[string]*resident{
			"a": {running: true},
			"b": {running: true},
			"c": {running: false},
		},
	}
	s := New([]backend.Backend{ll}, "", "test")

	rec := doFrom(t, s, http.MethodPost, "/hub/v1/pause", "", "", "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Paused   bool `json:"paused"`
		Unloaded int  `json:"unloaded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Paused || out.Unloaded != 2 {
		t.Fatalf("pause answered %+v, want paused with 2 unloaded", out)
	}
	if ll.running("a") || ll.running("b") {
		t.Fatal("a resident process is still running after pause")
	}

	rec = doFrom(t, s, http.MethodPost, "/hub/v1/pause", "", "", "127.0.0.1:5555")
	if !strings.Contains(rec.Body.String(), `"unloaded":0`) {
		t.Fatalf("second pause = %s, want nothing left to stop", rec.Body)
	}
}

// Pause is maintenance for this machine only: a node and a cloud provider keep
// answering, and a route whose local first choice is paused still reaches its
// declared backup.
func TestPausedHubStillServesCloudAndNode(t *testing.T) {
	s, fb := newTestServer("")
	node := &fakeBackend{
		name:   "desk",
		ids:    map[string]bool{"n1": true},
		models: []backend.ModelInfo{{ID: "n1", Backend: "desk"}},
		open:   fb.open,
	}
	s.mu.Lock()
	s.backends = append(s.backends, backend.Remote(node))
	s.mu.Unlock()

	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/pause", "", "", "127.0.0.1:5555"); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}

	// The local model is refused...
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("local chat while paused: %d %s, want 503", rec.Code, rec.Body)
	}
	// ...and the node still answers, because it is not this machine's memory.
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"n1","stream":true}`); rec.Code != http.StatusOK {
		t.Fatalf("node chat while paused: %d %s, want 200", rec.Code, rec.Body)
	}

	// A route that names the local model first and the node as its backup still
	// serves: refusing the whole chain would make a pause on this machine an
	// outage for a client that declared somewhere else to go.
	s.SetRoutes([]config.Route{{Model: "m1", Chain: []string{"m1", "n1"}, On: []string{"start_failed"}}})
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("routed chat while paused: %d %s, want the backup to answer", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("X-Modelmux-Backend"); got != "desk" {
		t.Fatalf("served by %q, want the node", got)
	}

	// Resume puts the local model back in front of the same route.
	if rec := doFrom(t, s, http.MethodPost, "/hub/v1/resume", "", "", "127.0.0.1:5555"); rec.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","stream":true}`)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Modelmux-Backend") != "fake" {
		t.Fatalf("after resume: %d %s, backend %q", rec.Code, rec.Body, rec.Header().Get("X-Modelmux-Backend"))
	}
}
