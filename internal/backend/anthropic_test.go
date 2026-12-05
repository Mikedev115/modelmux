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
