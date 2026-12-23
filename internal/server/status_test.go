package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
)

// statusFake is a backend whose models or whose silence the test chooses.
type statusFake struct {
	backend.Backend
	name string
	list []backend.ModelInfo
	err  error
	wait time.Duration
}

func (f *statusFake) Name() string { return f.name }
func (f *statusFake) Models(context.Context) ([]backend.ModelInfo, error) {
	time.Sleep(f.wait)
	return f.list, f.err
}

// Why something is down is for everyone; the error itself can name an address
// or a path, and goes to an admin only.
func TestStateSaysWhatIsWrongAndKeepsDetailsForAdmins(t *testing.T) {
	cfg := modelSettingsConfig(t)
	s := hubServer(t, writeConfig(t, cfg), cfg, nil)
	const secret = "10.1.2.3"
	s.mu.Lock()
	s.backends = []backend.Backend{
		&statusFake{name: "empty"},
		&statusFake{name: "far", err: errors.New("dial " + secret)},
		&statusFake{name: "gpu", list: []backend.ModelInfo{{ID: "m", Backend: "gpu",
			Status: &backend.ModelStatus{Phase: "failed", Code: "port_busy", Detail: "at " + secret}}}},
	}
	s.mu.Unlock()
	read := func(remoteAddr string) (string, stateBody) {
		t.Helper()
		rec := doFrom(t, s, "GET", "/hub/v1/state", "", "", remoteAddr)
		if rec.Code != http.StatusOK {
			t.Fatalf("state: %d %s", rec.Code, rec.Body)
		}
		var out stateBody
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return rec.Body.String(), out
	}
	raw, out := read(loopbackAddr)
	if !out.Backends[0].Online || out.Backends[0].Problem != nil {
		t.Errorf("a server with no models reads as %+v, want online", out.Backends[0])
	}
	if out.Backends[1].Online || out.Backends[1].Problem == nil || out.Backends[1].Problem.Code != "error" {
		t.Errorf("a failing server reads as %+v", out.Backends[1])
	}
	if out.Models[0].Status == nil || out.Models[0].Status.Code != "port_busy" || strings.Count(raw, secret) != 2 {
		t.Errorf("the admin was not told everything: %s", raw)
	}
	raw, out = read("192.0.2.7:4000")
	if out.Models[0].Status == nil || out.Backends[1].Problem == nil {
		t.Errorf("another caller was not told what is wrong: %s", raw)
	}
	if strings.Contains(raw, secret) {
		t.Errorf("another caller was shown the error itself: %s", raw)
	}
}

func TestBackendsAreListedAtTheSameTime(t *testing.T) {
	cfg := modelSettingsConfig(t)
	s := hubServer(t, writeConfig(t, cfg), cfg, nil)
	const wait = 400 * time.Millisecond
	s.mu.Lock()
	s.backends = nil
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		s.backends = append(s.backends, &statusFake{name: name, wait: wait, list: []backend.ModelInfo{{ID: "same", Backend: name}}})
	}
	s.mu.Unlock()
	start := time.Now()
	list, conflicts, _ := s.allModels(t.Context())
	if took := time.Since(start); took > 3*wait {
		t.Errorf("five backends took %v, want about %v", took, wait)
	}
	if len(list) != 1 || list[0].Backend != "a" || len(conflicts) != 4 {
		t.Errorf("list = %+v with %d conflicts, want the first backend to keep the id", list, len(conflicts))
	}
}
