package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

const prefixedChatResponse = `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

// prefixedCostServer serves one llama.cpp model behind the "gpu:" prefix with
// its alias "qwen", so a request can name the qualified id, the bare configured
// id or the alias while the config snapshot carries pricing under any of them.
func prefixedCostServer(t *testing.T, settings map[string]config.ModelSetting) *Server {
	t.Helper()
	fb := &fakeBackend{
		name:   "gpu",
		ids:    map[string]bool{"qwen3-4b": true},
		models: []backend.ModelInfo{{ID: "qwen3-4b", Backend: "gpu"}},
		open: func(_ context.Context, id string, body []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(prefixedChatResponse)),
			}, nil
		},
	}
	cfg := &config.Config{
		LlamaCPP: []config.LlamaCPPSpec{{
			Name:   "gpu",
			Binary: "b",
			Prefix: "gpu:",
			Models: []config.LlamaModel{{ID: "qwen3-4b", Path: "x.gguf", Port: 18080, Aliases: []string{"qwen"}}},
		}},
		ModelSettings: settings,
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	s := New([]backend.Backend{backend.Prefix(fb, "gpu:")}, "", "test")
	s.SetConfig("", cfg)
	return s
}

func TestChatCostForPrefixedModelPricingKeysAndAliases(t *testing.T) {
	pricing := &config.ModelPricing{InputPerMtok: 500, OutputPerMtok: 1000}
	keys := []string{"gpu:qwen3-4b", "qwen3-4b", "qwen"}
	requests := []string{"gpu:qwen3-4b", "qwen3-4b", "qwen"}
	for _, key := range keys {
		for _, requested := range requests {
			t.Run("pricing_"+key+"/request_"+requested, func(t *testing.T) {
				s := prefixedCostServer(t, map[string]config.ModelSetting{
					key: {Pricing: pricing},
				})
				body := `{"model":"` + requested + `","messages":[{"role":"user","content":"hi"}]}`
				rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", body)
				if rec.Code != http.StatusOK {
					t.Fatalf("chat = %d %s", rec.Code, rec.Body)
				}
				s.analytics.mu.Lock()
				events := append([]usageEvent(nil), s.analytics.events...)
				s.analytics.mu.Unlock()
				if len(events) != 1 {
					t.Fatalf("recorded %d events, want 1: %+v", len(events), events)
				}
				ev := events[0]
				if ev.Model != requested || ev.Target != "gpu:qwen3-4b" {
					t.Fatalf("event model/target = %q/%q, want %q/gpu:qwen3-4b", ev.Model, ev.Target, requested)
				}
				if ev.Input != 1 || ev.Output != 1 {
					t.Fatalf("event tokens = %d/%d, want 1/1", ev.Input, ev.Output)
				}
				// Pricing 500/1000 per million tokens with 1 in / 1 out is
				// 0.0005 + 0.001 = 0.0015.
				if ev.CostUSD != 0.0015 {
					t.Fatalf("event cost_usd = %v, want 0.0015", ev.CostUSD)
				}

				rec = do(t, s, http.MethodGet, "/hub/v1/analytics", "", "")
				if rec.Code != http.StatusOK {
					t.Fatalf("analytics = %d %s", rec.Code, rec.Body)
				}
				var an struct {
					CostUSD   float64 `json:"cost_usd"`
					TopModels []struct {
						CostUSD float64 `json:"cost_usd"`
					} `json:"top_models"`
					Keys []struct {
						CostUSD float64 `json:"cost_usd"`
					} `json:"keys"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &an); err != nil {
					t.Fatalf("analytics JSON: %v", err)
				}
				if an.CostUSD != 0.0015 {
					t.Fatalf("analytics cost_usd = %v, want 0.0015", an.CostUSD)
				}
				if len(an.TopModels) != 1 || an.TopModels[0].CostUSD != 0.0015 {
					t.Fatalf("top_models = %+v, want one row at 0.0015", an.TopModels)
				}
				if len(an.Keys) != 1 || an.Keys[0].CostUSD != 0.0015 {
					t.Fatalf("keys = %+v, want one row at 0.0015", an.Keys)
				}
			})
		}
	}
}

func TestCostForPrefixedPricingEquivalenceAndTargetFirst(t *testing.T) {
	pricing := &config.ModelPricing{InputPerMtok: 500, OutputPerMtok: 1000}
	for _, key := range []string{"gpu:qwen3-4b", "qwen3-4b", "qwen"} {
		cfg := &config.Config{
			LlamaCPP: []config.LlamaCPPSpec{{
				Name:   "gpu",
				Binary: "b",
				Prefix: "gpu:",
				Models: []config.LlamaModel{{ID: "qwen3-4b", Path: "x.gguf", Port: 18080, Aliases: []string{"qwen"}}},
			}},
			ModelSettings: map[string]config.ModelSetting{key: {Pricing: pricing}},
		}
		if err := cfg.Normalize(); err != nil {
			t.Fatalf("normalize: %v", err)
		}
		for _, pair := range [][2]string{
			{"gpu:qwen3-4b", "gpu:qwen3-4b"},
			{"gpu:qwen3-4b", "qwen3-4b"},
			{"gpu:qwen3-4b", "qwen"},
			{"qwen3-4b", "qwen"},
		} {
			if got := costFor(cfg, pair[0], pair[1], 1, 1); got != 0.0015 {
				t.Fatalf("pricing key %q, target %q, requested %q: cost = %v, want 0.0015", key, pair[0], pair[1], got)
			}
		}
	}

	// Target pricing still wins over pricing under the requested alias.
	cfg := &config.Config{
		LlamaCPP: []config.LlamaCPPSpec{{
			Name:   "gpu",
			Binary: "b",
			Prefix: "gpu:",
			Models: []config.LlamaModel{{ID: "qwen3-4b", Path: "x.gguf", Port: 18080, Aliases: []string{"qwen"}}},
		}},
		ModelSettings: map[string]config.ModelSetting{
			"gpu:qwen3-4b": {Pricing: &config.ModelPricing{InputPerMtok: 500, OutputPerMtok: 1000}},
			"qwen":         {Pricing: &config.ModelPricing{InputPerMtok: 9000, OutputPerMtok: 9000}},
		},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if got := costFor(cfg, "gpu:qwen3-4b", "qwen", 1, 1); got != 0.0015 {
		t.Fatalf("target-first cost = %v, want 0.0015 from the target pricing", got)
	}
}
