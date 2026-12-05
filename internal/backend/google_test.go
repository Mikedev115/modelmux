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

func TestGoogleRequestShapeAndAnswer(t *testing.T) {
	var sent map[string]any
	var hdr http.Header
	var path string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		path = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"hello from gemini"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":3,"totalTokenCount":7}}`)
	}))
	defer ts.Close()

	g := NewGoogle("gemini", ts.URL, "g-key", 0, []string{"gemini-2.5-pro"})
	resp, err := g.OpenChat(context.Background(), "gemini-2.5-pro", []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"},{"role":"assistant","content":"hello"},{"role":"user","content":"again"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if !strings.HasSuffix(path, ":generateContent") {
		t.Fatalf("path = %q, want the generateContent route", path)
	}
	if got := hdr.Get("x-goog-api-key"); got != "g-key" {
		t.Fatalf("x-goog-api-key = %q", got)
	}
	sys, ok := sent["systemInstruction"].(map[string]any)
	if !ok {
		t.Fatalf("systemInstruction = %v, want the system message lifted out", sent["systemInstruction"])
	}
	parts := sys["parts"].([]any)
	if parts[0].(map[string]any)["text"] != "be brief" {
		t.Fatalf("systemInstruction = %v", sys)
	}
	contents := sent["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("contents = %v, want three turns without the system message", contents)
	}
	roles := []string{}
	for _, c := range contents {
		roles = append(roles, c.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "user,model,user" {
		t.Fatalf("roles = %v, want assistant mapped to model", roles)
	}
	cfg := sent["generationConfig"].(map[string]any)
	if cfg["maxOutputTokens"] != float64(defaultGoogleMaxTokens) {
		t.Fatalf("generationConfig = %v, want the adapter default", cfg)
	}

	body := string(raw)
	for _, want := range []string{`"content":"hello from gemini"`, `"finish_reason":"stop"`, `"prompt_tokens":4`, `"total_tokens":7`} {
		if !strings.Contains(body, want) {
			t.Fatalf("answer = %s, want %s", body, want)
		}
	}
}

func TestGoogleStreamBecomesChatChunks(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "alt=sse") {
			t.Errorf("query = %q, want alt=sse", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"candidates":[{"content":{"parts":[{"text":"Hel"}],"role":"model"}}]}`,
			``,
			`data: {"candidates":[{"content":{"parts":[{"text":"lo"}],"role":"model"},"finishReason":"STOP"}]}`,
			``,
		}, "\n"))
	}))
	defer ts.Close()

	g := NewGoogle("gemini", ts.URL, "g-key", 0, []string{"m"})
	resp, err := g.OpenChat(context.Background(), "m", []byte(`{"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	body := string(raw)
	for _, want := range []string{`"content":"Hel"`, `"content":"lo"`, `"finish_reason":"stop"`, "data: [DONE]"} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream = %s, want %s", body, want)
		}
	}
}

func TestGoogleRefusesToolCalls(t *testing.T) {
	g := NewGoogle("gemini", "http://127.0.0.1:1", "g-key", 0, []string{"m"})
	_, err := g.OpenChat(context.Background(), "m", []byte(`{"tools":[{"type":"function"}],"messages":[{"role":"user","content":"hi"}]}`))
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}
