package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnthropicRequestShapeAndAnswer(t *testing.T) {
	var sent map[string]any
	var hdr http.Header
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","content":[{"type":"text","text":"hi there"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	}))
	defer ts.Close()

	a := NewAnthropic("claude", ts.URL, "sk-test", "", 0, []string{"claude-sonnet-4-5"})
	resp, err := a.OpenChat(context.Background(), "claude-sonnet-4-5", []byte(`{"model":"claude-sonnet-4-5","max_tokens":100,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if got := hdr.Get("x-api-key"); got != "sk-test" {
		t.Fatalf("x-api-key = %q, want the key the adapter was built with", got)
	}
	if hdr.Get("anthropic-version") == "" {
		t.Fatal("anthropic-version is required by the Messages API")
	}
	if got := sent["system"]; got != "be brief" {
		t.Fatalf("system = %v, want the system message lifted out of messages", got)
	}
	if got := sent["max_tokens"]; got != float64(100) {
		t.Fatalf("max_tokens = %v, want the client's value", got)
	}
	msgs, ok := sent["messages"].([]any)
	if !ok || len(msgs) != 1 {
		t.Fatalf("messages = %v, want the system message removed", sent["messages"])
	}
	if m := msgs[0].(map[string]any); m["role"] != "user" || m["content"] != "hi" {
		t.Fatalf("message = %v", m)
	}
	body := string(raw)
	for _, want := range []string{`"content":"hi there"`, `"finish_reason":"stop"`, `"total_tokens":5`, `"prompt_tokens":3`} {
		if !strings.Contains(body, want) {
			t.Fatalf("answer = %s, want %s", body, want)
		}
	}
}

func TestAnthropicStreamBecomesChatChunks(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"id":"msg_2"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"text":"Hel"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"text":"lo"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n"))
	}))
	defer ts.Close()

	a := NewAnthropic("claude", ts.URL, "sk-test", "", 0, []string{"m"})
	resp, err := a.OpenChat(context.Background(), "m", []byte(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	body := string(raw)
	for _, want := range []string{`"content":"Hel"`, `"content":"lo"`, `"finish_reason":"stop"`, "data: [DONE]", "chat.completion.chunk"} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream = %s, want %s", body, want)
		}
	}
}

func TestAnthropicRefusesToolCalls(t *testing.T) {
	a := NewAnthropic("claude", "http://127.0.0.1:1", "sk-test", "", 0, []string{"m"})
	_, err := a.OpenChat(context.Background(), "m", []byte(`{"model":"m","tools":[{"type":"function"}],"messages":[{"role":"user","content":"hi"}]}`))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestAnthropicDefaultsMaxTokens(t *testing.T) {
	payload, err := NewAnthropic("claude", "", "k", "", 0, []string{"m"}).request("m", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(payload, &sent); err != nil {
		t.Fatal(err)
	}
	if got := sent["max_tokens"]; got != float64(defaultAnthropicMaxTokens) {
		t.Fatalf("max_tokens = %v, want the adapter default", got)
	}
}

func anthropicSent(t *testing.T, a *Anthropic, body string) anthropicRequest {
	t.Helper()
	raw, err := a.request("m", []byte(body))
	if err != nil {
		t.Fatalf("request(%s): %v", body, err)
	}
	var out anthropicRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("payload %s: %v", raw, err)
	}
	return out
}

func TestAnthropicRefusesToolsAndToolChoice(t *testing.T) {
	a := NewAnthropic("claude", "http://127.0.0.1:1", "sk-test", "", 0, []string{"m"})
	bodies := []string{
		`{"tools":[{"type":"function","function":{"name":"f"}}],"messages":[{"role":"user","content":"hi"}]}`,
		`{"tool_choice":"auto","messages":[{"role":"user","content":"hi"}]}`,
		`{"tool_choice":{"type":"function","function":{"name":"f"}},"messages":[{"role":"user","content":"hi"}]}`,
	}
	for _, body := range bodies {
		if _, err := a.request("m", []byte(body)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("request(%s) err = %v, want ErrUnsupported", body, err)
		}
	}
}

func TestAnthropicMessageContentParts(t *testing.T) {
	a := NewAnthropic("claude", "http://127.0.0.1:1", "sk-test", "", 0, []string{"m"})
	got := anthropicSent(t, a, `{"messages":[{"role":"user","content":[{"type":"text","text":"one "},{"type":"text","text":"two"}]}]}`)
	if len(got.Messages) != 1 || got.Messages[0].Content != "one two" {
		t.Fatalf("messages = %+v, want text parts joined", got.Messages)
	}

	refused := []struct {
		name string
		body string
		want string
	}{
		{"image_url", `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.invalid/x.png"}}]}]}`, "image_url"},
		{"image", `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64"}}]}]}`, "image"},
		{"audio", `{"messages":[{"role":"user","content":[{"type":"audio","audio":{"data":"x"}}]}]}`, "audio"},
		{"scalar content", `{"messages":[{"role":"user","content":123}]}`, "neither text nor text parts"},
	}
	for _, tc := range refused {
		_, err := a.request("m", []byte(tc.body))
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want ErrUnsupported naming %q", tc.name, err, tc.want)
		}
	}
}

func TestAnthropicSystemMessagesAndEmptyMessages(t *testing.T) {
	a := NewAnthropic("claude", "http://127.0.0.1:1", "sk-test", "", 0, []string{"m"})
	got := anthropicSent(t, a, `{"messages":[{"role":"system","content":"first"},{"role":"user","content":"hi"},{"role":"system","content":"second"}]}`)
	if got.System != "first\n\nsecond" {
		t.Errorf("system = %q, want multiple system messages joined with blank line", got.System)
	}
	if len(got.Messages) != 1 || got.Messages[0].Role != "user" || got.Messages[0].Content != "hi" {
		t.Errorf("messages = %+v, want only the user turn", got.Messages)
	}

	for _, body := range []string{
		`{}`,
		`{"messages":[]}`,
		`{"messages":[{"role":"system","content":"only a system message"}]}`,
	} {
		_, err := a.request("m", []byte(body))
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "at least one message") {
			t.Errorf("request(%s) err = %v, want ErrUnsupported about a message", body, err)
		}
	}
}

func TestAnthropicFinishReasonMapping(t *testing.T) {
	cases := map[string]string{
		"":              "stop",
		"end_turn":      "stop",
		"stop_sequence": "stop",
		"max_tokens":    "length",
		"tool_use":      "tool_calls",
		"weird":         "stop",
	}
	for in, want := range cases {
		if got := finishReason(in); got != want {
			t.Errorf("finishReason(%q) = %q, want %q", in, got, want)
		}
	}

	resp, err := wholeAnthropic(&http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"id":"msg_1","content":[{"type":"text","text":"x"}],"stop_reason":"tool_use","usage":{}}`)),
	}, "m")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(raw), `"finish_reason":"tool_calls"`) {
		t.Fatalf("answer = %s, want tool_use mapped to tool_calls", raw)
	}
}

func TestAnthropicStreamChunksDONEAndFinish(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"id":"msg_9"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"text":"Hel"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"text":"lo"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n"))
	}))
	defer ts.Close()

	a := NewAnthropic("claude", ts.URL, "sk-test", "", 0, []string{"m"})
	resp, err := a.OpenChat(context.Background(), "m", []byte(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	chunks, done := splitSSE(t, string(raw))
	if !done {
		t.Fatalf("stream did not end with [DONE]: %s", raw)
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3: %s", len(chunks), raw)
	}
	var text strings.Builder
	for _, c := range chunks {
		if c["id"] != "chatcmpl-msg_9" || c["model"] != "m" || c["object"] != "chat.completion.chunk" {
			t.Errorf("chunk = %v", c)
		}
		choice := c["choices"].([]any)[0].(map[string]any)
		delta := choice["delta"].(map[string]any)
		if s, ok := delta["content"].(string); ok {
			text.WriteString(s)
		}
	}
	if text.String() != "Hello" {
		t.Errorf("streamed text = %q, want Hello", text.String())
	}
	last := chunks[2]["choices"].([]any)[0].(map[string]any)
	if last["finish_reason"] != "length" {
		t.Errorf("finish_reason = %v, want max_tokens mapped to length", last["finish_reason"])
	}
}

func TestAnthropicStreamErrorEvent(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"error\",\"error\":{\"message\":\"overloaded\"}}\n\n")
	}))
	defer ts.Close()

	a := NewAnthropic("claude", ts.URL, "sk-test", "", 0, []string{"m"})
	resp, err := a.OpenChat(context.Background(), "m", []byte(`{"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	frames, done := splitSSE(t, string(raw))
	if !done || len(frames) != 1 {
		t.Fatalf("frames = %v, done = %v, want one error frame and [DONE]", frames, done)
	}
	errObj, ok := frames[0]["error"].(map[string]any)
	if !ok || errObj["message"] != "overloaded" || errObj["type"] != "anthropic_error" {
		t.Fatalf("error frame = %v, want the upstream error message", frames[0])
	}
}

func TestAnthropicUpstreamErrorTranslation(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantMsg string
	}{
		{"json", http.StatusTooManyRequests, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, "slow down"},
		{"plain text", http.StatusBadGateway, "  bad gateway  ", "bad gateway"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer ts.Close()

			a := NewAnthropic("claude", ts.URL, "sk-test", "", 0, []string{"m"})
			resp, err := a.OpenChat(context.Background(), "m", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", ct)
			}
			var out struct {
				Error struct {
					Message string `json:"message"`
					Type    string `json:"type"`
					Code    string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("error body %s: %v", raw, err)
			}
			if out.Error.Message != tc.wantMsg || out.Error.Type != "anthropic_error" || out.Error.Code != "anthropic_error" {
				t.Fatalf("error = %+v, want hub error shape carrying %q", out.Error, tc.wantMsg)
			}
		})
	}
}

func TestAnthropicMaxTokensCustomAndOverride(t *testing.T) {
	custom := NewAnthropic("claude", "http://127.0.0.1:1", "k", "", 1234, []string{"m"})
	if got := anthropicSent(t, custom, `{"messages":[{"role":"user","content":"hi"}]}`).MaxTokens; got != 1234 {
		t.Fatalf("max_tokens = %d, want the constructor default 1234", got)
	}
	if got := anthropicSent(t, custom, `{"max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`).MaxTokens; got != 50 {
		t.Fatalf("max_tokens = %d, want the request override 50", got)
	}
	def := NewAnthropic("claude", "http://127.0.0.1:1", "k", "", 0, []string{"m"})
	if got := anthropicSent(t, def, `{"messages":[{"role":"user","content":"hi"}]}`).MaxTokens; got != defaultAnthropicMaxTokens {
		t.Fatalf("max_tokens = %d, want %d", got, defaultAnthropicMaxTokens)
	}
}

func TestAnthropicRefusesNonJSONBody(t *testing.T) {
	a := NewAnthropic("claude", "http://127.0.0.1:1", "k", "", 0, []string{"m"})
	for _, body := range []string{"", "not json", `[]`, `42`} {
		if _, err := a.OpenChat(context.Background(), "m", []byte(body)); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "not JSON") {
			t.Errorf("body %q: err = %v, want ErrUnsupported saying not JSON", body, err)
		}
	}
}

func splitSSE(t *testing.T, body string) (chunks []map[string]any, done bool) {
	t.Helper()
	text := strings.TrimRight(body, "\n")
	if text == "" {
		return nil, false
	}
	for _, frame := range strings.Split(text, "\n\n") {
		if frame == "" {
			continue
		}
		payload, ok := strings.CutPrefix(frame, "data: ")
		if !ok {
			t.Fatalf("SSE frame %q has no data: prefix", frame)
		}
		if payload == "[DONE]" {
			done = true
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(payload), &m); err != nil {
			t.Fatalf("SSE data %q: %v", payload, err)
		}
		chunks = append(chunks, m)
	}
	return chunks, done
}
