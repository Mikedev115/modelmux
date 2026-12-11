package backend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// sleepEnv makes this test binary into a long-lived child, so Stop has a real
// process to take down instead of a fake.
const sleepEnv = "MODELMUX_TEST_SLEEP"

func TestMain(m *testing.M) {
	if os.Getenv(sleepEnv) == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A per-model environment is appended to the hub's, sorted by key; a model
// without one sees exactly the hub's environment.
func TestLlamaCPPModelEnvFollowsInherited(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	withEnv := testModel(t, "m1")
	withEnv.Port = portOf(t, ts.URL)
	withEnv.Env = map[string]string{"ZZZ_LAST": "2", "AAA_FIRST": "1"}
	plain := testModel(t, "m2")
	plain.Port = withEnv.Port

	var mu sync.Mutex
	var seen [][]string
	b := NewLlamaCPP("gpu", "llama-server", time.Minute, 2*time.Second, 0, []config.LlamaModel{withEnv, plain})
	b.spawn = func(_ string, _ []string, env []string) (Process, error) {
		mu.Lock()
		seen = append(seen, env)
		mu.Unlock()
		return newFakeProc(), nil
	}
	call := func(id string) {
		resp, err := b.OpenChat(context.Background(), id, []byte(`{}`))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	call("m1")
	call("m2")

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("spawn calls = %d, want 2", len(seen))
	}
	want := append(os.Environ(), "AAA_FIRST=1", "ZZZ_LAST=2")
	if !slices.Equal(seen[0], want) {
		t.Fatalf("env = %q, want the inherited environment then AAA_FIRST=1, ZZZ_LAST=2", seen[0])
	}
	if !slices.Equal(seen[1], os.Environ()) {
		t.Fatalf("env without a model entry = %q, want the inherited environment only", seen[1])
	}
}

// A server that reports ready on its own route still counts as started:
// /health answers 404 here and only check_path answers 200.
func TestLlamaCPPStartUsesCheckPath(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ready" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	m := testModel(t, "m1")
	m.Port = portOf(t, ts.URL)
	m.CheckPath = "/ready"
	b := NewLlamaCPP("gpu", "llama-server", time.Minute, 2*time.Second, 0, []config.LlamaModel{m})
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }
	if _, err := b.entries["m1"].startProcess(); err != nil {
		t.Fatalf("startProcess: %v", err)
	}
}

// Stop gives the process its grace and then takes the whole tree down, inside
// the window a caller can wait for.
func TestStopTakesDownTheProcess(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), sleepEnv+"=1")
	p, err := execSpawn(self, nil, env)
	if err != nil {
		t.Fatal(err)
	}
	grace := 200 * time.Millisecond
	started := time.Now()
	if err := p.Stop(grace); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if d := time.Since(started); d > grace+6*time.Second {
		t.Fatalf("Stop took %s, want at most %s", d, grace+6*time.Second)
	}
	select {
	case <-p.Exited():
	default:
		t.Fatal("Exited is not closed after Stop")
	}
}

// The job is set up once at startup; a second call must not panic, and a
// runner where the process already belongs to a job may refuse it.
func TestSetupTreeCleanupTwice(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a job object is a Windows mechanism; the other platforms signal the process group")
	}
	if err := SetupTreeCleanup(); err != nil {
		t.Logf("first call: %v", err)
	}
	if err := SetupTreeCleanup(); err != nil {
		t.Logf("second call: %v", err)
	}
}
