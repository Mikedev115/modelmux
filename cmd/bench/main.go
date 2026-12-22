// Command bench measures a running hub the way a client feels it: time to the
// first token, time to the last, and what concurrency does to both. It calls
// only /v1/chat/completions, so the numbers include routing and the backend
// the hub chose — never a bypass.
//
// Tokens a second is reported only when the backend returns usage in its
// stream. A rate computed from chunk counts would mix reasoning chunks and
// empty deltas into the answer, and a number nobody can act on is worse than a
// missing one.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type result struct {
	Index      int     `json:"index"`
	OverheadMs int     `json:"overhead_ms"`
	TTFTms     float64 `json:"ttft_ms"`
	TotalMs    float64 `json:"total_ms"`
	Chunks     int     `json:"chunks"`
	Tokens     int     `json:"tokens,omitempty"`
	TokPerS    float64 `json:"tok_s,omitempty"`
	Err        string  `json:"error,omitempty"`
}

type summary struct {
	Model           string   `json:"model"`
	Requests        int      `json:"requests"`
	Concurrency     int      `json:"concurrency"`
	Errors          int      `json:"errors"`
	OverheadP50     *float64 `json:"overhead_ms_p50,omitempty"`
	OverheadP95     *float64 `json:"overhead_ms_p95,omitempty"`
	OverheadSamples int      `json:"overhead_samples"`
	TTFTP50         float64  `json:"ttft_ms_p50"`
	TTFTP95         float64  `json:"ttft_ms_p95"`
	TotalP50        float64  `json:"total_ms_p50"`
	TotalP95        float64  `json:"total_ms_p95"`
	TokPerSP50      float64  `json:"tok_s_p50,omitempty"`
	UsageSeen       int      `json:"usage_seen"`
	WallS           float64  `json:"wall_s"`
	Failures        []string `json:"failures,omitempty"`
}

func main() {
	base := flag.String("base", "http://127.0.0.1:11435", "hub base URL")
	token := flag.String("token", os.Getenv("MODELMUX_TOKEN"), "bearer token (default $MODELMUX_TOKEN)")
	model := flag.String("model", "", "model id to call (required)")
	prompt := flag.String("prompt", "Explain in one sentence why the sky is blue.", "user message")
	n := flag.Int("n", 8, "requests")
	conc := flag.Int("c", 1, "requests in flight at once")
	asJSON := flag.Bool("json", false, "one JSON object per request, then a summary")
	timeout := flag.Duration("timeout", 10*time.Minute, "per-request timeout")
	flag.Parse()

	if *model == "" {
		fmt.Fprintln(os.Stderr, "bench: -model is required")
		os.Exit(2)
	}
	if *n < 1 || *conc < 1 {
		fmt.Fprintln(os.Stderr, "bench: -n and -c must be at least 1")
		os.Exit(2)
	}
	if *conc > *n {
		*conc = *n
	}

	client := &http.Client{Timeout: *timeout}
	jobs := make(chan int)
	results := make([]result, *n)
	var wg sync.WaitGroup
	startedAll := time.Now()
	for w := 0; w < *conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = one(client, *base, *token, *model, *prompt, i)
			}
		}()
	}
	for i := 0; i < *n; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	wall := time.Since(startedAll)

	sum := summarize(*model, *conc, results, wall)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		for _, r := range results {
			_ = enc.Encode(r)
		}
		_ = enc.Encode(sum)
		return
	}
	printTable(sum)
}

func one(client *http.Client, base, token, model, prompt string, index int) result {
	body, err := json.Marshal(map[string]any{
		"model":          model,
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
		"messages":       []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return result{Index: index, OverheadMs: -1, Err: err.Error()}
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		strings.TrimRight(base, "/")+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return result{Index: index, OverheadMs: -1, Err: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return result{Index: index, OverheadMs: -1, Err: err.Error()}
	}
	defer resp.Body.Close()
	overhead := parseOverhead(resp.Header.Get("X-Modelmux-Overhead-Ms"))
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return result{Index: index, OverheadMs: overhead, Err: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))}
	}

	var ttft time.Duration
	var chunks, tokens int
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if chunk.Usage != nil && chunk.Usage.CompletionTokens > 0 {
			tokens = chunk.Usage.CompletionTokens
		}
		delta := ""
		if len(chunk.Choices) > 0 {
			delta = chunk.Choices[0].Delta.Content + chunk.Choices[0].Delta.Reasoning
		}
		if delta == "" {
			continue
		}
		if chunks == 0 {
			ttft = time.Since(started)
		}
		chunks++
	}
	total := time.Since(started)

	r := result{Index: index, OverheadMs: overhead, TTFTms: ms(ttft), TotalMs: ms(total), Chunks: chunks, Tokens: tokens}
	if tokens > 0 && total > ttft {
		r.TokPerS = float64(tokens) / (total - ttft).Seconds()
	}
	return r
}

func summarize(model string, conc int, results []result, wall time.Duration) summary {
	out := summary{Model: model, Requests: len(results), Concurrency: conc, WallS: math.Round(wall.Seconds()*100) / 100}
	var ttfts, totals, rates, overheads []float64
	for _, r := range results {
		if r.Err != "" {
			out.Errors++
			if len(out.Failures) < 5 {
				out.Failures = append(out.Failures, r.Err)
			}
			continue
		}
		if r.TTFTms > 0 {
			ttfts = append(ttfts, r.TTFTms)
		}
		totals = append(totals, r.TotalMs)
		if r.TokPerS > 0 {
			rates = append(rates, r.TokPerS)
		}
		if r.OverheadMs >= 0 {
			overheads = append(overheads, float64(r.OverheadMs))
		}
	}
	out.TTFTP50, out.TTFTP95 = pct(ttfts, 50), pct(ttfts, 95)
	out.TotalP50, out.TotalP95 = pct(totals, 50), pct(totals, 95)
	out.TokPerSP50 = pct(rates, 50)
	out.UsageSeen = len(rates)
	out.OverheadSamples = len(overheads)
	if len(overheads) > 0 {
		p50 := pct(overheads, 50)
		p95 := pct(overheads, 95)
		out.OverheadP50, out.OverheadP95 = &p50, &p95
	}
	return out
}

// parseOverhead turns the hub's X-Modelmux-Overhead-Ms header into
// milliseconds. A missing, unparsable or negative value is -1: the request
// still counts, it just has no overhead sample.
func parseOverhead(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return -1
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

func pct(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s) {
		i = len(s) - 1
	}
	return math.Round(s[i]*10) / 10
}

func printTable(s summary) {
	fmt.Printf("model %s · %d requests · concurrency %d · wall %.2fs\n", s.Model, s.Requests, s.Concurrency, s.WallS)
	fmt.Printf("ttft ms   p50 %8.1f   p95 %8.1f\n", s.TTFTP50, s.TTFTP95)
	fmt.Printf("total ms  p50 %8.1f   p95 %8.1f\n", s.TotalP50, s.TotalP95)
	if s.OverheadSamples > 0 && s.OverheadP50 != nil && s.OverheadP95 != nil {
		fmt.Printf("overhead ms p50 %8.1f  p95 %8.1f   (%d samples)\n", *s.OverheadP50, *s.OverheadP95, s.OverheadSamples)
	}
	if s.UsageSeen > 0 {
		fmt.Printf("tok/s     p50 %8.1f   (%d/%d answers reported usage)\n", s.TokPerSP50, s.UsageSeen, s.Requests)
	} else {
		fmt.Println("tok/s     not reported: no answer carried usage")
	}
	fmt.Printf("errors    %d\n", s.Errors)
	for _, f := range s.Failures {
		fmt.Println("  " + f)
	}
}

func ms(d time.Duration) float64 {
	return math.Round(float64(d.Microseconds())/100) / 10
}
