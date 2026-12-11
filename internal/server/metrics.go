package server

import (
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// metrics are the counters behind /hub/v1/metrics: what finished and with
// which status, and what the concurrency cap refused. Both are keyed by model,
// the one name a client and an operator share.
type metrics struct {
	mu       sync.Mutex
	requests map[requestCount]int
	rejected map[string]int
}

type requestCount struct {
	model  string
	status int
}

func newMetrics() *metrics {
	return &metrics{requests: map[requestCount]int{}, rejected: map[string]int{}}
}

func (m *metrics) request(model string, status int) {
	m.mu.Lock()
	m.requests[requestCount{model: model, status: status}]++
	m.mu.Unlock()
}

func (m *metrics) reject(model string) {
	m.mu.Lock()
	m.rejected[model]++
	m.mu.Unlock()
}

// requestSample is one finished-request count, ready to print.
type requestSample struct {
	model  string
	status int
	n      int
}

// samples copies the counters out in a stable order, so two scrapes of an
// unchanged hub read the same text.
func (m *metrics) samples() ([]requestSample, map[string]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]requestSample, 0, len(m.requests))
	for k, n := range m.requests {
		out = append(out, requestSample{model: k.model, status: k.status, n: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].model != out[j].model {
			return out[i].model < out[j].model
		}
		return out[i].status < out[j].status
	})
	rejected := make(map[string]int, len(m.rejected))
	for k, n := range m.rejected {
		rejected[k] = n
	}
	return out, rejected
}

// labelEscaper makes a value safe inside a Prometheus label. A model id that
// comes from a node is not validated here, and a quote or a newline in one
// would otherwise end the label or the line. It runs in one pass, so the
// backslash it writes is not escaped a second time.
var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// metricsHandler is the Prometheus text an operator's scraper reads. The
// format is written by hand because the repo carries no dependency for three
// counters.
func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request) {
	requests, rejected := s.metrics.samples()
	inflight := s.gate.snapshot()

	var b strings.Builder
	b.WriteString("# HELP modelmux_requests_total Requests finished, by model and HTTP status.\n")
	b.WriteString("# TYPE modelmux_requests_total counter\n")
	for _, smp := range requests {
		b.WriteString(`modelmux_requests_total{model="`)
		b.WriteString(labelEscaper.Replace(smp.model))
		b.WriteString(`",status="`)
		b.WriteString(strconv.Itoa(smp.status))
		b.WriteString(`"} `)
		b.WriteString(strconv.Itoa(smp.n))
		b.WriteByte('\n')
	}

	b.WriteString("# HELP modelmux_concurrency_inflight Requests holding a concurrency slot, by model.\n")
	b.WriteString("# TYPE modelmux_concurrency_inflight gauge\n")
	for _, model := range sortedKeys(inflight) {
		b.WriteString(`modelmux_concurrency_inflight{model="`)
		b.WriteString(labelEscaper.Replace(model))
		b.WriteString(`"} `)
		b.WriteString(strconv.Itoa(inflight[model]))
		b.WriteByte('\n')
	}

	b.WriteString("# HELP modelmux_concurrency_rejected_total Requests refused by concurrency_limit, by model.\n")
	b.WriteString("# TYPE modelmux_concurrency_rejected_total counter\n")
	for _, model := range sortedKeys(rejected) {
		b.WriteString(`modelmux_concurrency_rejected_total{model="`)
		b.WriteString(labelEscaper.Replace(model))
		b.WriteString(`"} `)
		b.WriteString(strconv.Itoa(rejected[model]))
		b.WriteByte('\n')
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(b.String()))
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// runningModel is one model as the running route reports it: what the backend
// says about it, what the gate has counted, and what the configuration allows.
type runningModel struct {
	Model    string `json:"model"`
	Backend  string `json:"backend"`
	Loaded   bool   `json:"loaded"`
	Inflight int    `json:"inflight"`
	Limit    int    `json:"limit"`
	// IDs are the live ids this model's requests can be cancelled by, which is
	// the one thing the count cannot say; omitted when nothing is in flight.
	IDs []string `json:"ids,omitempty"`
}

// running is the answer /hub/v1/state cannot give: what is loaded, what is in
// flight right now, and the cap each model runs under.
func (s *Server) running(w http.ResponseWriter, r *http.Request) {
	list, _, errs := s.allModels(r.Context())
	for _, err := range errs {
		slog.Warn("running: backend failed", "err", err)
	}
	list = s.visible(r, list)
	out := struct {
		Running []runningModel `json:"running"`
	}{Running: make([]runningModel, 0, len(list))}
	for _, m := range list {
		out.Running = append(out.Running, runningModel{
			Model:    m.ID,
			Backend:  m.Backend,
			Loaded:   m.Loaded,
			Inflight: s.gate.inflight(gateKey(m.Backend, m.ID)),
			Limit:    s.limitFor(m.Backend, m.ID),
			IDs:      s.inflight.ids(m.ID),
		})
	}
	sort.Slice(out.Running, func(i, j int) bool {
		if out.Running[i].Backend != out.Running[j].Backend {
			return out.Running[i].Backend < out.Running[j].Backend
		}
		return out.Running[i].Model < out.Running[j].Model
	})
	writeJSON(w, out)
}
