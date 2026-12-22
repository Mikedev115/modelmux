package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// tokenSaverHTTPNoise is a tool result long enough for lossless
// normalization to apply: ANSI colour codes around a word, then trailing
// spaces. Its normalized form is the same text without the escapes or spaces.
var (
	tokenSaverHTTPNoise      = strings.Repeat("Compiling module\n", 25) + "\x1b[31mERROR\x1b[0m   "
	tokenSaverHTTPNormalized = strings.Repeat("Compiling module\n", 25) + "ERROR"
)

// newTokenSaverServer builds a hub whose one backend captures the exact body
// it receives, with a configuration setting the given token saver mode.
func newTokenSaverServer(t *testing.T, mode string) (*Server, *[]byte) {
	t.Helper()
	cfg := &config.Config{
		Ollama:  []config.OllamaSpec{{Name: "fake"}},
		Gateway: &config.GatewayConfig{TokenSaver: mode},
	}
	path := writeConfig(t, cfg)
	var captured []byte
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}},
		open: func(_ context.Context, _ string, body []byte) (*http.Response, error) {
			captured = append([]byte(nil), body...)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig(path, cfg)
	return s, &captured
}

func tokenSaverPost(t *testing.T, s *Server, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Host = hubHost
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// tokenSaverOpenAIChatBody is the canonical OpenAI shape with a bash tool
// call and its noisy tool result.
func tokenSaverOpenAIChatBody(t *testing.T, noise string) []byte {
	t.Helper()
	return tokenSaverTestMarshal(t, map[string]any{
		"model":  "m1",
		"stream": false,
		"messages": []any{
			tokenSaverTestAssistantCall("c1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "c1",
				"content":      noise,
			},
		},
	})
}

func TestTokenSaverOpenAIChatHTTP(t *testing.T) {
	s, captured := newTokenSaverServer(t, config.TokenSaverLossless)
	body := tokenSaverOpenAIChatBody(t, tokenSaverHTTPNoise)
	if !bytes.Contains(body, []byte(`\u001b`)) {
		t.Fatalf("fixture body has no escaped ESC to strip: %s", body)
	}

	rec := tokenSaverPost(t, s, "/v1/chat/completions", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	up := *captured
	if len(up) == 0 {
		t.Fatal("backend received no body")
	}
	if !json.Valid(up) {
		t.Fatalf("upstream body is not valid JSON: %s", up)
	}
	if bytes.Contains(up, []byte("\x1b")) {
		t.Fatal("upstream body kept the raw ESC byte")
	}
	if bytes.Contains(up, []byte(`\u001b`)) {
		t.Fatalf("upstream body kept the ESC escape: %s", up)
	}

	var out struct {
		Messages []struct {
			Role       string `json:"role"`
			Content    string `json:"content"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(up, &out); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	if len(out.Messages) != 2 || out.Messages[1].Role != "tool" || out.Messages[1].ToolCallID != "c1" {
		t.Fatalf("upstream messages = %+v", out.Messages)
	}
	if out.Messages[1].Content != tokenSaverHTTPNormalized {
		t.Fatalf("tool content = %q, want %q", out.Messages[1].Content, tokenSaverHTTPNormalized)
	}
}

func TestTokenSaverHeaderOffSkipsNormalization(t *testing.T) {
	s, captured := newTokenSaverServer(t, config.TokenSaverLossless)
	body := tokenSaverOpenAIChatBody(t, tokenSaverHTTPNoise)

	tests := []struct {
		name   string
		header string
		value  string
	}{
		{"off", "X-Modelmux-Token-Saver", "off"},
		{"trimmed uppercase", "X-Modelmux-Token-Saver", " OFF "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			*captured = nil
			rec := tokenSaverPost(t, s, "/v1/chat/completions", body, map[string]string{tc.header: tc.value})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d %s", rec.Code, rec.Body)
			}
			if !bytes.Equal(*captured, body) {
				t.Fatalf("upstream body changed despite %s: %s", tc.header, *captured)
			}
		})
	}
}

func TestTokenSaverConfigOffSkipsNormalization(t *testing.T) {
	s, captured := newTokenSaverServer(t, config.TokenSaverOff)
	body := tokenSaverOpenAIChatBody(t, tokenSaverHTTPNoise)

	rec := tokenSaverPost(t, s, "/v1/chat/completions", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if !bytes.Equal(*captured, body) {
		t.Fatalf("upstream body changed with token_saver off: %s", *captured)
	}
}

func TestTokenSaverAnthropicMessagesHTTP(t *testing.T) {
	s, captured := newTokenSaverServer(t, config.TokenSaverLossless)
	body := tokenSaverTestMarshal(t, map[string]any{
		"model":      "m1",
		"max_tokens": 128,
		"stream":     false,
		"messages": []any{
			map[string]any{"role": "user", "content": "run bash"},
			map[string]any{
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "tool_use", "id": "tu1", "name": "bash", "input": map[string]any{}},
				},
			},
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "tu1", "content": tokenSaverHTTPNoise},
				},
			},
		},
	})

	rec := tokenSaverPost(t, s, "/v1/messages", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	up := *captured
	if !json.Valid(up) {
		t.Fatalf("upstream body is not valid JSON: %s", up)
	}
	if bytes.Contains(up, []byte(`\u001b`)) {
		t.Fatalf("upstream body kept the ESC escape: %s", up)
	}

	var out struct {
		Messages []struct {
			Role       string `json:"role"`
			Content    string `json:"content"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(up, &out); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	found := false
	for _, m := range out.Messages {
		if m.Role != "tool" {
			continue
		}
		found = true
		if m.ToolCallID != "tu1" {
			t.Fatalf("tool_call_id = %q, want tu1", m.ToolCallID)
		}
		if m.Content != tokenSaverHTTPNormalized {
			t.Fatalf("tool content = %q, want %q", m.Content, tokenSaverHTTPNormalized)
		}
	}
	if !found {
		t.Fatalf("no tool message reached upstream: %+v", out.Messages)
	}
}

func TestTokenSaverOllamaChatBridgeHTTP(t *testing.T) {
	s, captured := newTokenSaverServer(t, config.TokenSaverLossless)
	untouchedNoise := strings.Repeat("Z", 420) + "\x1b[31mred\x1b[0m   "
	body := tokenSaverTestMarshal(t, map[string]any{
		"model":  "m1",
		"stream": false,
		"messages": []any{
			map[string]any{"role": "user", "content": "run bash"},
			map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []any{
					map[string]any{
						"id":   "c1",
						"type": "function",
						"function": map[string]any{
							"name":      "bash",
							"arguments": "{}",
						},
					},
				},
			},
			map[string]any{"role": "tool", "tool_name": "bash", "content": tokenSaverHTTPNoise},
			map[string]any{"role": "tool", "content": untouchedNoise},
		},
	})

	rec := tokenSaverPost(t, s, "/api/chat", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	up := *captured
	if !json.Valid(up) {
		t.Fatalf("upstream body is not valid JSON: %s", up)
	}

	var out struct {
		Messages []struct {
			Role       string `json:"role"`
			Content    string `json:"content"`
			Name       string `json:"name"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(up, &out); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	if len(out.Messages) != 4 {
		t.Fatalf("upstream has %d messages, want 4: %+v", len(out.Messages), out.Messages)
	}
	named := out.Messages[2]
	if named.Role != "tool" || named.Name != "bash" || named.ToolCallID != "" {
		t.Fatalf("named tool message = %+v", named)
	}
	if named.Content != tokenSaverHTTPNormalized {
		t.Fatalf("named tool content = %q, want %q", named.Content, tokenSaverHTTPNormalized)
	}
	anonymous := out.Messages[3]
	if anonymous.Role != "tool" || anonymous.Name != "" || anonymous.ToolCallID != "" {
		t.Fatalf("anonymous tool message = %+v", anonymous)
	}
	if anonymous.Content != untouchedNoise {
		t.Fatalf("anonymous tool content changed: got %q want %q", anonymous.Content, untouchedNoise)
	}
}
