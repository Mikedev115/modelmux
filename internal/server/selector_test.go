package server

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// selectorSettingsHub is grantModels plus selectors and, optionally,
// model_settings, so priority tests use the same fake backend as the selector
// contract tests.
func selectorSettingsHub(t *testing.T, selectors, settings string) (*Server, *fakeBackend, *[]string) {
	t.Helper()
	s, fb, opened := grantHub(t)
	body := strings.TrimSuffix(grantModels, "}") + `,"selectors":` + selectors
	if settings != "" {
		body += `,"model_settings":` + settings
	}
	body += "}"
	s.SetConfig("", grantConfig(t, body))
	return s, fb, opened
}

// pin and warm keep their old rules and never consult priority.
func TestSelectorPinAndWarmIgnorePriority(t *testing.T) {
	s, fb, opened := selectorSettingsHub(t,
		`{"pin":{"strategy":"pin","targets":["llama3","qwen3-4b"]},"warm":{"strategy":"warm","targets":["llama3","qwen3-4b"]}}`,
		`{"llama3":{"priority":1},"qwen3-4b":{"priority":9}}`)
	for i := range fb.models {
		fb.models[i].Loaded = fb.models[i].ID == "qwen3-4b"
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"pin","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("pin: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"warm","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("warm: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(*opened, ","); got != "llama3,qwen3-4b" {
		t.Fatalf("opened = %s, want pin llama3 then warm qwen3-4b", got)
	}
}

// Priority selects within the new strategies: the higher-priority target wins
// while it is eligible, and the lower-priority one answers once it is cooling.
func TestSelectorPriorityHigherWinsAndFallsBackWhenCooling(t *testing.T) {
	s, _, opened := selectorSettingsHub(t,
		`{"fast":{"strategy":"least_busy","targets":["llama3","qwen3-4b"]}}`,
		`{"llama3":{"priority":1},"qwen3-4b":{"priority":5}}`)
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 1 || (*opened)[0] != "qwen3-4b" {
		t.Fatalf("opened = %v, want the higher-priority qwen3-4b", *opened)
	}
	s.cooldown.record(gateKey("gpu", "qwen3-4b"), failureClass{cool: true, fixed: time.Minute})
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("second: %d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 2 || (*opened)[1] != "llama3" {
		t.Fatalf("opened = %v, want lower-priority llama3 while qwen3-4b is cooling", *opened)
	}
}

// A paused local high-priority target drops out while a remote low-priority
// target stays eligible, so the lower-priority target is used.
func TestSelectorPriorityFallsBackToRemoteWhenLocalPaused(t *testing.T) {
	localOpened := 0
	localFb := &fakeBackend{
		name:   "local",
		ids:    map[string]bool{"llama3": true},
		models: []backend.ModelInfo{{ID: "llama3", Backend: "local"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			localOpened++
			return answer(`{"choices":[{"message":{"content":"local"}}]}`), nil
		},
	}
	var remoteOpened []string
	remoteFb := &fakeBackend{
		name:   "remote",
		ids:    map[string]bool{"qwen3-4b": true},
		models: []backend.ModelInfo{{ID: "qwen3-4b", Backend: "remote"}},
		open: func(_ context.Context, id string, _ []byte) (*http.Response, error) {
			remoteOpened = append(remoteOpened, id)
			return answer(`{"choices":[{"message":{"content":"remote"}}]}`), nil
		},
	}
	s := New([]backend.Backend{localFb, backend.Remote(remoteFb)}, "", "test")
	s.SetConfig("", grantConfig(t, `{"llamacpp":[{"name":"local","binary":"llama-server","models":[`+
		`{"id":"llama3","path":"l.gguf","port":18101},`+
		`{"id":"qwen3-4b","path":"q.gguf","port":18102}]}],`+
		`"selectors":{"fast":{"strategy":"least_busy","targets":["llama3","qwen3-4b"]}},`+
		`"model_settings":{"llama3":{"priority":9},"qwen3-4b":{"priority":1}}}`))
	s.paused.Store(true)
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("paused selector: %d %s", rec.Code, rec.Body)
	}
	if localOpened != 0 {
		t.Fatalf("local high-priority target was called %d times while paused", localOpened)
	}
	if len(remoteOpened) != 1 || remoteOpened[0] != "qwen3-4b" {
		t.Fatalf("remote opened = %v, want qwen3-4b", remoteOpened)
	}
}

// least_busy takes the target with fewer requests in flight and breaks a tie
// by selector target order.
func TestSelectorLeastBusyPicksFewerInflight(t *testing.T) {
	s, fb, _ := selectorHub(t, `{"fast":{"strategy":"least_busy","targets":["llama3","qwen3-4b"]}}`)
	var mu sync.Mutex
	var opened []string
	entered := make(chan struct{})
	release := make(chan struct{})
	var blockOnce sync.Once
	fb.open = func(_ context.Context, id string, _ []byte) (*http.Response, error) {
		mu.Lock()
		opened = append(opened, id)
		mu.Unlock()
		if id == "llama3" {
			blockOnce.Do(func() {
				close(entered)
				<-release
			})
		}
		return answer(`{"choices":[{"message":{"content":"ok"}}]}`), nil
	}

	firstDone := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"llama3","messages":[]}`))
		req.Host = hubHost
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		firstDone <- rec.Code
	}()
	<-entered
	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`)
	close(release)
	firstCode := <-firstDone
	if rec.Code != http.StatusOK || firstCode != http.StatusOK {
		t.Fatalf("fast = %d, held llama3 = %d, want both 200", rec.Code, firstCode)
	}
	mu.Lock()
	got := append([]string(nil), opened...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "llama3" || got[1] != "qwen3-4b" {
		t.Fatalf("opened = %v, want held llama3 then least-busy qwen3-4b", got)
	}

	sel, _ := s.selector("fast")
	chosen, _, reason := s.pickTarget(context.Background(), "fast", sel)
	if chosen != "llama3" || reason != "least_inflight=0" {
		t.Fatalf("tie = %q (%s), want first target llama3 with 0 inflight", chosen, reason)
	}
}

// latency ignores targets with fewer than five samples, then picks the lowest
// EWMA; with no measured target it takes the first in target order.
func TestSelectorLatencyNeedsFiveSamplesAndPicksLowest(t *testing.T) {
	s, _, _ := selectorHub(t, `{"fast":{"strategy":"latency","targets":["llama3","qwen3-4b"]}}`)
	for i := 0; i < selectorLatencyMinSamples-1; i++ {
		s.observeLatency("llama3", 10)
	}
	for i := 0; i < selectorLatencyMinSamples; i++ {
		s.observeLatency("qwen3-4b", 100)
	}
	sel, _ := s.selector("fast")
	if chosen, _, _ := s.pickTarget(context.Background(), "fast", sel); chosen != "qwen3-4b" {
		t.Fatalf("with llama3 under 5 samples chose %q, want measured qwen3-4b", chosen)
	}
	s.observeLatency("llama3", 10)
	if chosen, _, _ := s.pickTarget(context.Background(), "fast", sel); chosen != "llama3" {
		t.Fatalf("with both measured chose %q, want lower-EWMA llama3", chosen)
	}

	s.observeLatency("x", 100)
	s.observeLatency("x", 200)
	if avg, n := s.latencySample("x"); n != 2 || math.Abs(avg-120) > 1e-9 {
		t.Fatalf("EWMA = %.6f over %d samples, want 120 over 2", avg, n)
	}

	fresh, _, _ := selectorHub(t, `{"fresh":{"strategy":"latency","targets":["llama3","qwen3-4b"]}}`)
	fsel, _ := fresh.selector("fresh")
	if chosen, _, reason := fresh.pickTarget(context.Background(), "fresh", fsel); chosen != "llama3" || reason != "no_latency_samples" {
		t.Fatalf("no samples chose %q (%s), want first target llama3", chosen, reason)
	}
}

// round_robin rotates through the eligible target order and wraps.
func TestSelectorRoundRobinAlternates(t *testing.T) {
	s, _, opened := selectorHub(t, `{"fast":{"strategy":"round_robin","targets":["llama3","qwen3-4b"]}}`)
	for i := 0; i < 4; i++ {
		if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`); rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if got := strings.Join(*opened, ","); got != "llama3,qwen3-4b,llama3,qwen3-4b" {
		t.Fatalf("opened = %s, want alternating targets", got)
	}
}

// A key's model grant clips the selector pool before priority and strategy
// run, so a forbidden target can never be chosen; a key with no matching grant
// is refused before any backend is called.
func TestSelectorKeyGrantClipsEligiblePool(t *testing.T) {
	s, _, opened := selectorSettingsHub(t,
		`{"fast":{"strategy":"round_robin","targets":["llama3","qwen3-4b"]}}`,
		`{"llama3":{"priority":9},"qwen3-4b":{"priority":1}}`)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", ModelGlobs: grantGlobs(t, "model:qwen*")}})
	for i := 0; i < 2; i++ {
		rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"fast","messages":[]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if got := strings.Join(*opened, ","); got != "qwen3-4b,qwen3-4b" {
		t.Fatalf("opened = %s, want only qwen3-4b for a qwen grant", got)
	}

	s2, _, opened2 := selectorHub(t, `{"fast":{"strategy":"least_busy","targets":["llama3","qwen3-4b"]}}`)
	s2.SetKeys([]Key{{Name: "phone", Token: "k1", ModelGlobs: grantGlobs(t, "model:other*")}})
	rec := do(t, s2, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"fast","messages":[]}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no-grant key: %d %s, want 403", rec.Code, rec.Body)
	}
	if len(*opened2) != 0 {
		t.Fatalf("backend called for a key without a grant: %v", *opened2)
	}
}

// Nothing eligible falls back to targets[0], which then meets the normal
// cooling/pause refusal from the chat path.
func TestSelectorFallbackWhenNoEligible(t *testing.T) {
	s, _, _ := selectorSettingsHub(t,
		`{"fast":{"strategy":"round_robin","targets":["llama3","qwen3-4b"]}}`,
		`{"qwen3-4b":{"priority":9}}`)
	s.cooldown.record(gateKey("gpu", "llama3"), failureClass{cool: true, fixed: time.Minute})
	s.cooldown.record(gateKey("gpu", "qwen3-4b"), failureClass{cool: true, fixed: time.Minute})
	sel, _ := s.selector("fast")
	chosen, pool, reason := s.pickTarget(context.Background(), "fast", sel)
	if chosen != "llama3" || pool != 0 || reason != "no_eligible_target" {
		t.Fatalf("all cooling = %q pool %d (%s), want targets[0] llama3 fallback", chosen, pool, reason)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast","messages":[]}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("all cooling request: %d %s, want 503", rec.Code, rec.Body)
	}
	s.cooldown.clearAll()
	s.paused.Store(true)
	chosen, pool, reason = s.pickTarget(context.Background(), "fast", sel)
	if chosen != "llama3" || pool != 0 || reason != "no_eligible_target" {
		t.Fatalf("paused = %q pool %d (%s), want targets[0] llama3 fallback", chosen, pool, reason)
	}
}

// A refusal (4xx) does not feed latency, while an answered request does.
func TestSelectorLatencyIgnoresRefusals(t *testing.T) {
	s, fb, _ := selectorHub(t, `{"fast":{"strategy":"latency","targets":["llama3","qwen3-4b"]}}`)
	fb.open = func(context.Context, string, []byte) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"bad"}}`)),
		}, nil
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"llama3","messages":[]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("refusal request: %d %s, want 400", rec.Code, rec.Body)
	}
	if _, n := s.latencySample("llama3"); n != 0 {
		t.Fatalf("4xx recorded %d latency samples, want 0", n)
	}
	fb.open = func(context.Context, string, []byte) (*http.Response, error) {
		return answer(`{"choices":[]}`), nil
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"llama3","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("answered request: %d %s, want 200", rec.Code, rec.Body)
	}
	if _, n := s.latencySample("llama3"); n != 1 {
		t.Fatalf("answered request recorded %d samples, want 1", n)
	}
}

// Priority looks at the qualified id first, then falls back to the configured
// target id.
func TestSelectorTargetPriorityQualifiedThenUnqualified(t *testing.T) {
	both := &config.Config{ModelSettings: map[string]config.ModelSetting{
		"pfx:llama3": {Priority: 7},
		"llama3":     {Priority: 2},
	}}
	if got := selectorTargetPriority(both, "pfx:llama3", "llama3"); got != 7 {
		t.Fatalf("qualified priority = %d, want 7", got)
	}
	unqualified := &config.Config{ModelSettings: map[string]config.ModelSetting{
		"llama3": {Priority: 2},
	}}
	if got := selectorTargetPriority(unqualified, "pfx:llama3", "llama3"); got != 2 {
		t.Fatalf("fallback priority = %d, want 2", got)
	}
}
