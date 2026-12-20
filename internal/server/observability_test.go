package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

// TestRunningEndpoint asks the route what the hub is doing: after one request
// the model is there, with what the backend says it holds and what the
// configuration allows.
func TestRunningEndpoint(t *testing.T) {
	s, _ := newTestServer("")
	s.SetConfig("", &config.Config{Ollama: []config.OllamaSpec{{Name: "fake", ConcurrencyLimit: 2}}})
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1"}`); rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}

	rec := do(t, s, http.MethodGet, "/hub/v1/running", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("running: %d %s", rec.Code, rec.Body)
	}
	for _, key := range []string{`"loaded":`, `"inflight":`, `"limit":`} {
		if !strings.Contains(rec.Body.String(), key) {
			t.Errorf("running body has no %s field: %s", key, rec.Body)
		}
	}
	var out struct {
		Running []struct {
			Model    string `json:"model"`
			Backend  string `json:"backend"`
			Loaded   bool   `json:"loaded"`
			Inflight int    `json:"inflight"`
			Limit    int    `json:"limit"`
		} `json:"running"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Running) != 1 {
		t.Fatalf("running = %+v, want one model", out.Running)
	}
	got := out.Running[0]
	if got.Model != "m1" || got.Backend != "fake" || !got.Loaded || got.Limit != 2 || got.Inflight != 0 {
		t.Fatalf("running = %+v", got)
	}
}

// TestMetricsEndpoint reads the counters after a request: the model and the
// status are on the line an operator's query matches.
func TestMetricsEndpoint(t *testing.T) {
	s, _ := newTestServer("")
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1"}`); rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}

	rec := do(t, s, http.MethodGet, "/hub/v1/metrics", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `modelmux_requests_total{model="m1"`) {
		t.Fatalf("metrics has no request count for m1:\n%s", body)
	}
	for _, want := range []string{
		"# TYPE modelmux_requests_total counter",
		"# TYPE modelmux_concurrency_inflight gauge",
		"# TYPE modelmux_concurrency_rejected_total counter",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics has no %q", want)
		}
	}
}

// TestLogsEndpoint drives a ring of its own, not the process logger: installing
// CaptureLogs for a test would leave the ring and the tee in place for every
// test that runs after it.
func TestLogsEndpoint(t *testing.T) {
	s, _ := newTestServer("")
	ring := newLogRing(1200)
	s.logs = ring
	logger := slog.New(newRingHandler(slog.NewTextHandler(io.Discard, nil), ring))
	logger.Info("chat failed", "model", "m1", "code", "concurrency_limit")

	rec := do(t, s, http.MethodGet, "/hub/v1/logs", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("logs: %d %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, "chat failed") || !strings.Contains(body, "m1") {
		t.Fatalf("logs = %q, want the line the ring was given", body)
	}

	for i := 0; i < 1200; i++ {
		ring.add(fmt.Sprintf("line-%04d", i))
	}
	rec = do(t, s, http.MethodGet, "/hub/v1/logs?limit=100000", "", "")
	if n := strings.Count(rec.Body.String(), "\n"); n != maxLogLimit {
		t.Fatalf("limit=100000 returned %d lines, want the cap of %d", n, maxLogLimit)
	}
	rec = do(t, s, http.MethodGet, "/hub/v1/logs?limit=3", "", "")
	body := rec.Body.String()
	if n := strings.Count(body, "\n"); n != 3 {
		t.Fatalf("limit=3 returned %d lines, want 3", n)
	}
	if !strings.Contains(body, "line-1199") || strings.Contains(body, "line-1196") {
		t.Fatalf("limit=3 = %q, want the last three lines", body)
	}
}

func TestMetricsLabelEscaper(t *testing.T) {
	in := "a\\b\"c\nd"
	want := `a\\b\"c\nd`
	if got := labelEscaper.Replace(in); got != want {
		t.Fatalf("labelEscaper(%q) = %q, want %q", in, got, want)
	}
}

func TestMetricsEmptyHubAndStableOrdering(t *testing.T) {
	empty := New(nil, "", "test")
	rec := do(t, empty, http.MethodGet, "/hub/v1/metrics", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# HELP modelmux_requests_total Requests finished, by model and HTTP status.\n",
		"# TYPE modelmux_requests_total counter\n",
		"# HELP modelmux_concurrency_inflight Requests holding a concurrency slot, by model.\n",
		"# TYPE modelmux_concurrency_inflight gauge\n",
		"# HELP modelmux_concurrency_rejected_total Requests refused by concurrency_limit, by model.\n",
		"# TYPE modelmux_concurrency_rejected_total counter\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("empty hub metrics missing %q:\n%s", want, body)
		}
	}

	s, _ := newTestServer("")
	s.metrics.request("b", 500)
	s.metrics.request("b", 200)
	s.metrics.request("a", 200)
	s.metrics.reject("z")
	s.metrics.reject("a")
	first := do(t, s, http.MethodGet, "/hub/v1/metrics", "", "").Body.String()
	second := do(t, s, http.MethodGet, "/hub/v1/metrics", "", "").Body.String()
	if first != second {
		t.Fatalf("two scrapes differ:\n%s\n---\n%s", first, second)
	}
	if strings.Index(first, `model="a"`) > strings.Index(first, `model="b"`) {
		t.Fatalf("models are not ordered a before b:\n%s", first)
	}
	if strings.Index(first, `model="b",status="200"`) > strings.Index(first, `model="b",status="500"`) {
		t.Fatalf("statuses are not ordered 200 before 500:\n%s", first)
	}

	weird := "weird\"\\\nx"
	s.metrics.request(weird, 200)
	escaped := do(t, s, http.MethodGet, "/hub/v1/metrics", "", "").Body.String()
	wantLine := `modelmux_requests_total{model="` + labelEscaper.Replace(weird) + `",status="200"} 1`
	if !strings.Contains(escaped, wantLine) {
		t.Fatalf("escaped label line %q missing:\n%s", wantLine, escaped)
	}
}
