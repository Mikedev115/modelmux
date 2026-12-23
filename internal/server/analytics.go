package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// tokenUsage holds input, output and total tokens extracted from a response.
type tokenUsage struct {
	Input  int
	Output int
	Total  int
}

func (u *tokenUsage) normalize() {
	if u.Total == 0 && (u.Input > 0 || u.Output > 0) {
		u.Total = u.Input + u.Output
	}
}

// usageEvent is one finished request recorded by analyticsStore and persisted
// as one JSONL line beside hub.json so metrics survive restarts.
type usageEvent struct {
	TS       int64   `json:"ts"`
	Key      string  `json:"key"`
	Model    string  `json:"model"`
	Target   string  `json:"target,omitempty"`
	Backend  string  `json:"backend,omitempty"`
	Protocol string  `json:"protocol"`
	Status   int     `json:"status"`
	MS       int64   `json:"ms"`
	Input    int     `json:"in,omitempty"`
	Output   int     `json:"out,omitempty"`
	Total    int     `json:"total,omitempty"`
	CostUSD  float64 `json:"cost_usd,omitempty"`
	CacheHit bool    `json:"cache_hit,omitempty"`
	Rejected bool    `json:"rejected,omitempty"`
}

// roundUSD keeps computed and summed dollar figures at six decimal places so a
// budget cap compared against them is not decided by float representation noise.
func roundUSD(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

// modelAlias resolves an id against one configuration snapshot the way
// Server.alias does: an alias names its model, and a llama.cpp model behind a
// namespace is qualified with prefix+id. It takes cfg directly so a lookup
// cannot mix two snapshots while a config write swaps the live one.
func modelAlias(cfg *config.Config, id string) string {
	if cfg == nil {
		return id
	}
	canonical := id
	if resolved, ok := cfg.AliasOf(id); ok {
		canonical = resolved
	}
	for i := range cfg.LlamaCPP {
		l := &cfg.LlamaCPP[i]
		if l.Prefix == "" {
			continue
		}
		for j := range l.Models {
			if l.Models[j].ID == canonical {
				return l.Prefix + canonical
			}
		}
	}
	return canonical
}

// bareModelID returns the configured llama.cpp model id behind a qualified
// prefix+id, or "" when canonical is not a prefixed llama.cpp model.
func bareModelID(cfg *config.Config, canonical string) string {
	for i := range cfg.LlamaCPP {
		l := &cfg.LlamaCPP[i]
		if l.Prefix == "" || !strings.HasPrefix(canonical, l.Prefix) {
			continue
		}
		bare := strings.TrimPrefix(canonical, l.Prefix)
		for j := range l.Models {
			if l.Models[j].ID == bare {
				return bare
			}
		}
	}
	return ""
}

// pricingFor resolves per-model pricing from cfg. The resolved target id is
// looked up first, then the requested id, exactly as before. When neither key
// matches, it tries the alias/qualified equivalents of the same model: a
// pricing block saved under the bare configured id or under an alias prices
// the qualified target, and a pricing block saved under prefix:id prices a
// bare or alias request. Price edits never rewrite a recorded event: each
// event stores its own figure.
func pricingFor(cfg *config.Config, target, requested string) *config.ModelPricing {
	if cfg == nil || len(cfg.ModelSettings) == 0 {
		return nil
	}
	exact := func(key string) *config.ModelPricing {
		if key == "" {
			return nil
		}
		if ms, ok := cfg.ModelSettings[key]; ok && ms.Pricing != nil {
			return ms.Pricing
		}
		return nil
	}
	if p := exact(target); p != nil {
		return p
	}
	if requested != "" && requested != target {
		if p := exact(requested); p != nil {
			return p
		}
	}
	canonicalTarget := modelAlias(cfg, target)
	canonicalRequested := ""
	if requested != "" {
		canonicalRequested = modelAlias(cfg, requested)
	}
	if p := exact(canonicalTarget); p != nil {
		return p
	}
	if bare := bareModelID(cfg, canonicalTarget); bare != "" {
		if p := exact(bare); p != nil {
			return p
		}
	}
	if canonicalRequested != "" {
		if p := exact(canonicalRequested); p != nil {
			return p
		}
		if bare := bareModelID(cfg, canonicalRequested); bare != "" {
			if p := exact(bare); p != nil {
				return p
			}
		}
	}
	// A pricing key can itself be an alias of the target model. Check every
	// configured pricing key in a stable order so the result does not depend
	// on map iteration.
	keys := make([]string, 0, len(cfg.ModelSettings))
	for key := range cfg.ModelSettings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		ms := cfg.ModelSettings[key]
		if ms.Pricing != nil && modelAlias(cfg, key) == canonicalTarget {
			return ms.Pricing
		}
	}
	if canonicalRequested != "" && canonicalRequested != canonicalTarget {
		for _, key := range keys {
			ms := cfg.ModelSettings[key]
			if ms.Pricing != nil && modelAlias(cfg, key) == canonicalRequested {
				return ms.Pricing
			}
		}
	}
	return nil
}

// costFor prices a finished request from the per-model pricing in cfg.
func costFor(cfg *config.Config, target, requested string, in, out int) float64 {
	pricing := pricingFor(cfg, target, requested)
	if pricing == nil || (pricing.InputPerMtok == 0 && pricing.OutputPerMtok == 0) {
		return 0
	}
	v := float64(in)/1e6*pricing.InputPerMtok + float64(out)/1e6*pricing.OutputPerMtok
	return roundUSD(v)
}

// costFor prices a finished request against the given config snapshot using
// the same alias and prefix qualification semantics as Server.alias.
func (s *Server) costFor(cfg *config.Config, target, requested string, in, out int) float64 {
	return costFor(cfg, target, requested, in, out)
}

// maxAnalyticsEvents caps memory retention for the in-process ring while
// keeping at least 30 days of typical single-hub history without unbounded RAM.
const maxAnalyticsEvents = 50000

// analyticsStore tracks request, key, model and token usage in memory and
// optionally appends each event to a sibling JSONL file beside hub.json.
type analyticsStore struct {
	mu            sync.Mutex
	path          string
	events        []usageEvent
	now           func() time.Time
	enabled       atomic.Bool
	retentionDays atomic.Int64
	// keepCurrentMonth keeps every event in the current local calendar month
	// even when retention_days is shorter, so restarting the hub can still
	// rebuild the month spend ledger a monthly key budget is checked against.
	keepCurrentMonth atomic.Bool
	// monthly holds per calendar month (YYYY-MM, local time) per key USD spend.
	monthly map[string]map[string]float64
}

func newAnalyticsStore() *analyticsStore {
	a := &analyticsStore{now: time.Now, monthly: map[string]map[string]float64{}}
	a.enabled.Store(true)
	a.retentionDays.Store(30)
	return a
}

// configure applies live telemetry settings and prunes expired events.
func (a *analyticsStore) configure(enabled bool, retentionDays int) {
	a.enabled.Store(enabled)
	if retentionDays < 0 {
		retentionDays = 0
	}
	a.retentionDays.Store(int64(retentionDays))
	a.mu.Lock()
	a.pruneLocked()
	a.mu.Unlock()
}

func (a *analyticsStore) setKeepCurrentMonth(keep bool) {
	a.keepCurrentMonth.Store(keep)
	a.mu.Lock()
	a.pruneLocked()
	a.mu.Unlock()
}

func (a *analyticsStore) pruneLocked() {
	days := a.retentionDays.Load()
	if days <= 0 || len(a.events) == 0 {
		return
	}
	now := a.now()
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour).Unix()
	if a.keepCurrentMonth.Load() {
		monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Unix()
		if monthStart < cutoff {
			cutoff = monthStart
		}
	}
	keep := a.events[:0]
	for _, ev := range a.events {
		if ev.TS >= cutoff {
			keep = append(keep, ev)
		}
	}
	a.events = keep
}

// clear removes in-memory analytics events and truncates the sibling JSONL file.
func (a *analyticsStore) clear() {
	a.mu.Lock()
	a.events = nil
	a.monthly = map[string]map[string]float64{}
	path := a.path
	a.mu.Unlock()
	if path != "" {
		_ = os.Truncate(path, 0)
	}
}

// attachFile points the store at <cfgDir>/<base>.metrics.jsonl and loads any
// prior records so dashboard counts survive process restarts.
func (a *analyticsStore) attachFile(cfgPath string) {
	if strings.TrimSpace(cfgPath) == "" {
		return
	}
	ext := filepath.Ext(cfgPath)
	metricsPath := strings.TrimSuffix(cfgPath, ext) + ".metrics.jsonl"

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.path == metricsPath {
		return
	}
	a.path = metricsPath

	f, err := os.Open(metricsPath)
	if err != nil {
		return
	}
	defer f.Close()

	var loaded []usageEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev usageEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		loaded = append(loaded, ev)
		if len(loaded) > maxAnalyticsEvents {
			loaded = loaded[len(loaded)-maxAnalyticsEvents:]
		}
	}
	if len(loaded) > 0 {
		a.events = append(loaded, a.events...)
		if len(a.events) > maxAnalyticsEvents {
			a.events = a.events[len(a.events)-maxAnalyticsEvents:]
		}
	}
	a.rebuildLedgerLocked()
}

// rebuildLedgerLocked derives the month spend ledger from the events held in
// memory, which is called after loading the JSONL file so restart keeps the
// current month's budget count.
func (a *analyticsStore) rebuildLedgerLocked() {
	a.monthly = map[string]map[string]float64{}
	for _, ev := range a.events {
		a.addLedgerLocked(ev)
	}
}

func (a *analyticsStore) addLedgerLocked(ev usageEvent) {
	if ev.CostUSD == 0 {
		return
	}
	if a.monthly == nil {
		a.monthly = map[string]map[string]float64{}
	}
	key := ev.Key
	if key == "" {
		key = "open"
	}
	month := time.Unix(ev.TS, 0).Format("2006-01")
	m := a.monthly[month]
	if m == nil {
		m = map[string]float64{}
		a.monthly[month] = m
	}
	m[key] += ev.CostUSD
}

// monthCost is the USD spend recorded for key in the local calendar month of now.
func (a *analyticsStore) monthCost(key string, now time.Time) float64 {
	if key == "" {
		key = "open"
	}
	month := now.Format("2006-01")
	a.mu.Lock()
	defer a.mu.Unlock()
	return roundUSD(a.monthly[month][key])
}

// record appends one finished request to memory and (when configured) disk.
// The monthly spend ledger is updated even when tracking is off: a monthly key
// budget must still stop a live request when analytics persistence is disabled.
func (a *analyticsStore) record(ev usageEvent) {
	if ev.TS == 0 {
		ev.TS = a.now().Unix()
	}
	if ev.Total == 0 && (ev.Input > 0 || ev.Output > 0) {
		ev.Total = ev.Input + ev.Output
	}
	if ev.Key == "" {
		ev.Key = "open"
	}
	if ev.Protocol == "" {
		ev.Protocol = "openai"
	}

	a.mu.Lock()
	a.addLedgerLocked(ev)
	if !a.enabled.Load() {
		a.mu.Unlock()
		return
	}
	a.events = append(a.events, ev)
	a.pruneLocked()
	if len(a.events) > maxAnalyticsEvents {
		a.events = a.events[len(a.events)-maxAnalyticsEvents:]
	}
	path := a.path
	a.mu.Unlock()

	if path == "" {
		return
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	line = append(line, '\n')
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		slog.Warn("analytics write failed", "path", path, "err", err)
		return
	}
	_, _ = f.Write(line)
	_ = f.Close()
}

// analyticsResponse is what GET /hub/v1/analytics returns for the dashboard.
type analyticsResponse struct {
	Range            string               `json:"range"`
	Persistent       bool                 `json:"persistent"`
	KeysConfigured   int                  `json:"keys_configured"`
	ActiveKeysUsed   int                  `json:"active_keys_used"`
	TotalRequests    int                  `json:"total_requests"`
	SuccessRequests  int                  `json:"success_requests"`
	RejectedRequests int                  `json:"rejected_requests"`
	CacheHits        int                  `json:"cache_hits"`
	CostUSD          float64              `json:"cost_usd"`
	Tokens           analyticsTokenTotals `json:"tokens"`
	TopModels        []analyticsModelRow  `json:"top_models"`
	Keys             []analyticsKeyRow    `json:"keys"`
	Series           []analyticsBucket    `json:"series"`
	Protocols        map[string]int       `json:"protocols"`
}

type analyticsTokenTotals struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
	Total  int64 `json:"total"`
}

type analyticsModelRow struct {
	Model        string  `json:"model"`
	Backend      string  `json:"backend"`
	Requests     int     `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	TotalTokens  int64   `json:"total_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	AvgMS        int64   `json:"avg_ms"`
	SharePct     float64 `json:"share_pct"`
}

type analyticsKeyRow struct {
	Name             string  `json:"name"`
	TokenEnv         string  `json:"token_env,omitempty"`
	TopProtocol      string  `json:"top_protocol"`
	Requests         int     `json:"requests"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	RPMLimit         int     `json:"rpm_limit,omitempty"`
	DailyLimit       int     `json:"daily_limit,omitempty"`
	DailyUsed        int     `json:"daily_used,omitempty"`
	TPMLimit         int     `json:"tpm_limit"`
	TPMUsed          int     `json:"tpm_used"`
	DailyTokensLimit int     `json:"daily_tokens_limit"`
	DailyTokensUsed  int     `json:"daily_tokens_used"`
	MonthlyUSDLimit  float64 `json:"monthly_usd_limit"`
	MonthlyUSDUsed   float64 `json:"monthly_usd_used"`
	Rejected         int     `json:"rejected,omitempty"`
}

type analyticsBucket struct {
	Label        string  `json:"label"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	TotalTokens  int64   `json:"total_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	Requests     int     `json:"requests"`
}

func (s *Server) analyticsHandler(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	switch rng {
	case "24h", "7d", "30d", "all":
	default:
		rng = "7d"
	}

	now := s.analytics.now()
	var cutoff int64
	var bucketCount int
	var bucketDur time.Duration
	var labelFmt string
	switch rng {
	case "24h":
		cutoff = now.Add(-24 * time.Hour).Unix()
		bucketCount = 8
		bucketDur = 3 * time.Hour
		labelFmt = "15:04"
	case "7d":
		cutoff = now.Add(-7 * 24 * time.Hour).Unix()
		bucketCount = 7
		bucketDur = 24 * time.Hour
		labelFmt = "01/02"
	case "30d":
		cutoff = now.Add(-30 * 24 * time.Hour).Unix()
		bucketCount = 6
		bucketDur = 5 * 24 * time.Hour
		labelFmt = "01/02"
	default:
		cutoff = 0
		bucketCount = 7
		bucketDur = 24 * time.Hour
		labelFmt = "01/02"
	}

	s.analytics.mu.Lock()
	events := append([]usageEvent(nil), s.analytics.events...)
	persistent := s.analytics.path != ""
	s.analytics.mu.Unlock()

	type modelAgg struct {
		backend string
		reqs    int
		inTok   int64
		outTok  int64
		totTok  int64
		cost    float64
		sumMS   int64
	}
	type keyAgg struct {
		reqs     int
		inTok    int64
		outTok   int64
		totTok   int64
		cost     float64
		rejected int
		protos   map[string]int
	}

	models := map[string]*modelAgg{}
	keys := map[string]*keyAgg{}
	protocols := map[string]int{}

	series := make([]analyticsBucket, bucketCount)
	seriesStart := now.Add(-time.Duration(bucketCount) * bucketDur)
	for i := 0; i < bucketCount; i++ {
		series[i].Label = seriesStart.Add(time.Duration(i+1) * bucketDur).Format(labelFmt)
	}

	out := analyticsResponse{
		Range:      rng,
		Persistent: persistent,
		Protocols:  protocols,
		Series:     series,
	}

	for _, ev := range events {
		if cutoff > 0 && ev.TS < cutoff {
			continue
		}
		out.TotalRequests++
		if ev.Status >= 200 && ev.Status < 300 {
			out.SuccessRequests++
		}
		if ev.Rejected || ev.Status == http.StatusTooManyRequests {
			out.RejectedRequests++
		}
		out.Tokens.Input += int64(ev.Input)
		out.Tokens.Output += int64(ev.Output)
		out.Tokens.Total += int64(ev.Total)
		out.CostUSD += ev.CostUSD
		if ev.CacheHit {
			out.CacheHits++
		}
		protocols[ev.Protocol]++

		if ev.Model != "" {
			ma, ok := models[ev.Model]
			if !ok {
				ma = &modelAgg{backend: ev.Backend}
				models[ev.Model] = ma
			}
			if ma.backend == "" && ev.Backend != "" {
				ma.backend = ev.Backend
			}
			ma.reqs++
			ma.inTok += int64(ev.Input)
			ma.outTok += int64(ev.Output)
			ma.totTok += int64(ev.Total)
			ma.cost += ev.CostUSD
			ma.sumMS += ev.MS
		}

		ka, ok := keys[ev.Key]
		if !ok {
			ka = &keyAgg{protos: map[string]int{}}
			keys[ev.Key] = ka
		}
		ka.reqs++
		ka.inTok += int64(ev.Input)
		ka.outTok += int64(ev.Output)
		ka.totTok += int64(ev.Total)
		ka.cost += ev.CostUSD
		if ev.Rejected || ev.Status == http.StatusTooManyRequests {
			ka.rejected++
		}
		ka.protos[ev.Protocol]++

		evTime := time.Unix(ev.TS, 0)
		if !evTime.Before(seriesStart) {
			idx := int(evTime.Sub(seriesStart) / bucketDur)
			if idx >= bucketCount {
				idx = bucketCount - 1
			}
			if idx >= 0 {
				series[idx].Requests++
				series[idx].InputTokens += int64(ev.Input)
				series[idx].OutputTokens += int64(ev.Output)
				series[idx].TotalTokens += int64(ev.Total)
				series[idx].CostUSD += ev.CostUSD
			}
		}
	}

	// Build Top Models sorted by requests desc, then total tokens desc.
	out.TopModels = make([]analyticsModelRow, 0, len(models))
	for name, ma := range models {
		avgMS := int64(0)
		if ma.reqs > 0 {
			avgMS = ma.sumMS / int64(ma.reqs)
		}
		share := 0.0
		if out.TotalRequests > 0 {
			share = float64(ma.reqs) * 100 / float64(out.TotalRequests)
		}
		out.TopModels = append(out.TopModels, analyticsModelRow{
			Model:        name,
			Backend:      ma.backend,
			Requests:     ma.reqs,
			InputTokens:  ma.inTok,
			OutputTokens: ma.outTok,
			TotalTokens:  ma.totTok,
			CostUSD:      roundUSD(ma.cost),
			AvgMS:        avgMS,
			SharePct:     share,
		})
	}
	sort.Slice(out.TopModels, func(i, j int) bool {
		if out.TopModels[i].Requests != out.TopModels[j].Requests {
			return out.TopModels[i].Requests > out.TopModels[j].Requests
		}
		if out.TopModels[i].TotalTokens != out.TopModels[j].TotalTokens {
			return out.TopModels[i].TotalTokens > out.TopModels[j].TotalTokens
		}
		return out.TopModels[i].Model < out.TopModels[j].Model
	})

	// Enrich configured keys with live RPM/daily caps and usage.
	s.cfgMu.Lock()
	cfg := s.cfg
	s.cfgMu.Unlock()

	type keyMetaInfo struct {
		tokenEnv        string
		rpm             int
		dailyLimit      int
		dailyUsed       int
		tpmLimit        int
		tpmUsed         int
		dailyTokensCap  int
		dailyTokensUsed int
		monthlyUSDCap   float64
		monthlyUSDUsed  float64
	}
	keyMeta := map[string]*keyMetaInfo{}
	if cfg != nil {
		out.KeysConfigured = len(cfg.Keys)
		for _, k := range cfg.Keys {
			m := &keyMetaInfo{
				tokenEnv:       k.TokenEnv,
				rpm:            k.RPM,
				dailyLimit:     k.DailyRequests,
				tpmLimit:       k.TPM,
				dailyTokensCap: k.DailyTokens,
				monthlyUSDCap:  k.MonthlyUSD,
			}
			u := s.keyBudgets.usage(Key{Name: k.Name}, now)
			m.tpmUsed = u.TPMUsed
			m.dailyTokensUsed = u.DailyTokensUsed
			m.monthlyUSDUsed = u.MonthlyUSDUsed
			keyMeta[k.Name] = m
		}
	}
	s.mu.RLock()
	for _, ke := range s.keys {
		m := keyMeta[ke.k.Name]
		if m == nil {
			m = &keyMetaInfo{}
			keyMeta[ke.k.Name] = m
		}
		m.rpm = ke.k.RPM
		m.dailyLimit = ke.k.DailyRequests
		m.dailyUsed = ke.day.used()
		m.tpmLimit = ke.k.TPM
		m.dailyTokensCap = ke.k.DailyTokens
		m.monthlyUSDCap = ke.k.MonthlyUSD
		u := s.keyBudgets.usage(ke.k, now)
		m.tpmUsed = u.TPMUsed
		m.dailyTokensUsed = u.DailyTokensUsed
		m.monthlyUSDUsed = u.MonthlyUSDUsed
	}
	if out.KeysConfigured == 0 && len(s.keys) > 0 {
		out.KeysConfigured = len(s.keys)
	}
	s.mu.RUnlock()

	out.ActiveKeysUsed = len(keys)
	out.CostUSD = roundUSD(out.CostUSD)
	for i := range series {
		series[i].CostUSD = roundUSD(series[i].CostUSD)
	}
	out.Keys = make([]analyticsKeyRow, 0, len(keys))
	for name, ka := range keys {
		topProto := "openai"
		topN := -1
		for p, n := range ka.protos {
			if n > topN {
				topProto = p
				topN = n
			}
		}
		meta := keyMeta[name]
		if meta == nil {
			meta = &keyMetaInfo{}
		}
		out.Keys = append(out.Keys, analyticsKeyRow{
			Name:             name,
			TokenEnv:         meta.tokenEnv,
			TopProtocol:      topProto,
			Requests:         ka.reqs,
			InputTokens:      ka.inTok,
			OutputTokens:     ka.outTok,
			TotalTokens:      ka.totTok,
			CostUSD:          roundUSD(ka.cost),
			RPMLimit:         meta.rpm,
			DailyLimit:       meta.dailyLimit,
			DailyUsed:        meta.dailyUsed,
			TPMLimit:         meta.tpmLimit,
			TPMUsed:          meta.tpmUsed,
			DailyTokensLimit: meta.dailyTokensCap,
			DailyTokensUsed:  meta.dailyTokensUsed,
			MonthlyUSDLimit:  meta.monthlyUSDCap,
			MonthlyUSDUsed:   roundUSD(meta.monthlyUSDUsed),
			Rejected:         ka.rejected,
		})
	}
	sort.Slice(out.Keys, func(i, j int) bool {
		if out.Keys[i].Requests != out.Keys[j].Requests {
			return out.Keys[i].Requests > out.Keys[j].Requests
		}
		return out.Keys[i].Name < out.Keys[j].Name
	})

	writeJSON(w, out)
}

// extractJSONUsage parses token usage from OpenAI, Anthropic, or Ollama JSON bodies.
func extractJSONUsage(raw []byte) tokenUsage {
	var body struct {
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
			InputTokens      int `json:"input_tokens"`
			OutputTokens     int `json:"output_tokens"`
		} `json:"usage"`
		PromptEvalCount int `json:"prompt_eval_count"`
		EvalCount       int `json:"eval_count"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return tokenUsage{}
	}
	var u tokenUsage
	if body.Usage != nil {
		u.Input = body.Usage.PromptTokens
		if u.Input == 0 {
			u.Input = body.Usage.InputTokens
		}
		u.Output = body.Usage.CompletionTokens
		if u.Output == 0 {
			u.Output = body.Usage.OutputTokens
		}
		u.Total = body.Usage.TotalTokens
	}
	if u.Input == 0 && body.PromptEvalCount > 0 {
		u.Input = body.PromptEvalCount
	}
	if u.Output == 0 && body.EvalCount > 0 {
		u.Output = body.EvalCount
	}
	u.normalize()
	return u
}

// sseUsageSniffer wraps an SSE stream Reader and inspects each "data: {...}"
// line on the fly without buffering the full response, capturing the final
// usage object whenever the backend emits one.
type sseUsageSniffer struct {
	r     io.Reader
	tail  []byte
	usage tokenUsage
}

func newSSEUsageSniffer(r io.Reader) *sseUsageSniffer {
	return &sseUsageSniffer{r: r}
}

func (s *sseUsageSniffer) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.feed(p[:n])
	}
	if err == io.EOF && len(s.tail) > 0 {
		s.inspectLine(s.tail)
		s.tail = nil
	}
	return n, err
}

func (s *sseUsageSniffer) feed(chunk []byte) {
	data := append(s.tail, chunk...)
	for {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			break
		}
		s.inspectLine(data[:nl])
		data = data[nl+1:]
	}
	// Cap partial line buffer so a huge non-SSE payload cannot grow unbounded.
	if len(data) > 64*1024 {
		data = nil
	}
	s.tail = append(s.tail[:0], data...)
}

func (s *sseUsageSniffer) inspectLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	if bytes.HasPrefix(line, []byte("data:")) {
		line = bytes.TrimSpace(line[5:])
	}
	if len(line) == 0 || line[0] != '{' || !bytes.Contains(line, []byte(`"usage"`)) {
		return
	}
	u := extractJSONUsage(line)
	if u.Input > 0 {
		s.usage.Input = u.Input
	}
	if u.Output > 0 {
		s.usage.Output = u.Output
	}
	if u.Total > 0 {
		s.usage.Total = u.Total
	}
	s.usage.normalize()
}

// ensureIncludeUsage adds stream_options.include_usage=true onto an OpenAI
// streaming request when absent so OpenAI/Ollama/llama.cpp backends emit token
// usage on the final chunk for accurate analytics and TPM enforcement.
func ensureIncludeUsage(body []byte) []byte {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	if _, exists := m["stream_options"]; exists {
		return body
	}
	m["stream_options"] = map[string]any{"include_usage": true}
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}
