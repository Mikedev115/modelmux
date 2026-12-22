package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

func TestAnthropicMessagesAdapterNonStreamAndStream(t *testing.T) {
	var lastUpstream map[string]any
	fb := &fakeBackend{
		name:   "local-ollama",
		ids:    map[string]bool{"qwen3:32b": true},
		models: []backend.ModelInfo{{ID: "qwen3:32b", Backend: "local-ollama", Loaded: true}},
		open: func(_ context.Context, _ string, body []byte) (*http.Response, error) {
			_ = json.Unmarshal(body, &lastUpstream)
			if stream, _ := lastUpstream["stream"].(bool); stream {
				sse := "data: {\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n" +
					"data: {\"choices\":[{\"delta\":{\"content\":\"Hub!\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":5,\"total_tokens\":17}}\n\n" +
					"data: [DONE]\n\n"
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			}
			ans := `{"id":"chatcmpl-1","choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":"Checking","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Bangkok\"}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":10,"total_tokens":30}}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(ans)),
			}, nil
		},
	}

	s := New([]backend.Backend{fb}, "", "test")
	s.SetKeys([]Key{{Name: "claude-cli", Token: "sk-ant-test", Scope: []string{"local"}}})

	// 1. Non-stream with x-api-key auth + system prompt + tools
	reqBody := `{"model":"qwen3:32b","max_tokens":256,"system":"Be concise.","tools":[{"name":"get_weather","description":"Weather lookup","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"Weather in Bangkok?"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(reqBody))
	req.Host = hubHost
	req.Header.Set("x-api-key", "sk-ant-test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("anthropic non-stream = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Type       string `json:"type"`
		Model      string `json:"model"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string         `json:"type"`
			Text string         `json:"text"`
			Name string         `json:"name"`
			Input map[string]any `json:"input"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Type != "message" || out.StopReason != "tool_use" || len(out.Content) != 2 || out.Content[1].Name != "get_weather" {
		t.Fatalf("anthropic response = %+v", out)
	}
	if out.Usage.InputTokens != 20 || out.Usage.OutputTokens != 10 {
		t.Fatalf("usage = %+v, want 20/10", out.Usage)
	}

	// 2. Streaming SSE translation
	streamReq := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"qwen3:32b","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"Hi"}]}`))
	streamReq.Host = hubHost
	streamReq.Header.Set("x-api-key", "sk-ant-test")
	streamRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(streamRec, streamReq)
	if streamRec.Code != http.StatusOK {
		t.Fatalf("anthropic stream = %d %s", streamRec.Code, streamRec.Body)
	}
	sseOut := streamRec.Body.String()
	for _, want := range []string{"event: message_start", "event: content_block_start", "Hello ", "Hub!", "event: message_delta", "event: message_stop"} {
		if !strings.Contains(sseOut, want) {
			t.Fatalf("stream missing %q:\n%s", want, sseOut)
		}
	}
}

func TestLiveModelLimitsAndPersistentAnalytics(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"m1"}]}`))
		case "/api/ps":
			_, _ = w.Write([]byte(`{"models":[]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"id":"c1","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":15,"completion_tokens":9,"total_tokens":24}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer stub.Close()

	cfg := &config.Config{Ollama: []config.OllamaSpec{{Name: "local", BaseURL: stub.URL}}}
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	s := hubServer(t, path, cfg, nil)

	// Set live per-model RPM=1 and verify it takes effect immediately without restart.
	rec := doFrom(t, s, http.MethodPost, "/hub/v1/limits", "", `{"model":"m1","rpm":1,"concurrency":2}`, loopbackAddr)
	if rec.Code != http.StatusOK {
		t.Fatalf("limitSave: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "restart_required") {
		t.Fatalf("limitSave should apply live without restart_required: %s", rec.Body)
	}

	// First request succeeds, second immediately hits 429 model_rpm_limit.
	r1 := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[{"role":"user","content":"one"}]}`)
	if r1.Code != http.StatusOK {
		t.Fatalf("first chat = %d %s", r1.Code, r1.Body)
	}
	r2 := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"m1","messages":[{"role":"user","content":"two"}]}`)
	if r2.Code != http.StatusTooManyRequests || !strings.Contains(r2.Body.String(), "model_rpm_limit") {
		t.Fatalf("second chat = %d %s, want 429 model_rpm_limit", r2.Code, r2.Body)
	}

	// Switch gateway API format live.
	gw := doFrom(t, s, http.MethodPost, "/hub/v1/gateway", "", `{"api_format":"anthropic"}`, loopbackAddr)
	if gw.Code != http.StatusOK {
		t.Fatalf("gatewaySave = %d %s", gw.Code, gw.Body)
	}

	// Verify analytics recorded requests, tokens, rejections, top models, and persists across reload.
	anRec := do(t, s, http.MethodGet, "/hub/v1/analytics?range=24h", "", "")
	if anRec.Code != http.StatusOK {
		t.Fatalf("analytics = %d %s", anRec.Code, anRec.Body)
	}
	var an analyticsResponse
	if err := json.Unmarshal(anRec.Body.Bytes(), &an); err != nil {
		t.Fatal(err)
	}
	if !an.Persistent || an.TotalRequests != 2 || an.SuccessRequests != 1 || an.RejectedRequests != 1 || len(an.TopModels) != 1 {
		t.Fatalf("analytics = %+v", an)
	}
	if an.Tokens.Input != 15 || an.Tokens.Output != 9 || an.Tokens.Total != 24 {
		t.Fatalf("tokens = %+v, want 15/9/24", an.Tokens)
	}

	// Reload a fresh analyticsStore from the same config path and verify persistence.
	reloaded := newAnalyticsStore()
	reloaded.attachFile(path)
	if len(reloaded.events) != 2 {
		t.Fatalf("reloaded events = %d, want 2", len(reloaded.events))
	}

	// Delete limit live and verify clean removal.
	del := doFrom(t, s, http.MethodDelete, "/hub/v1/limits/m1", "", "", loopbackAddr)
	if del.Code != http.StatusOK {
		t.Fatalf("limitDelete = %d %s", del.Code, del.Body)
	}
}
