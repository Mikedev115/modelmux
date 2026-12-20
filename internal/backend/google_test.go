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

func googleSent(t *testing.T, g *Google, body string) map[string]any {
	t.Helper()
	raw, _, err := g.request([]byte(body))
	if err != nil {
		t.Fatalf("request(%s): %v", body, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("payload %s: %v", raw, err)
	}
	return out
}

func TestGoogleRefusesToolsAndToolChoice(t *testing.T) {
	g := NewGoogle("gemini", "http://127.0.0.1:1", "k", 0, []string{"m"})
	for _, body := range []string{
		`{"tools":[{"function_declarations":[{"name":"f"}]}],"messages":[{"role":"user","content":"hi"}]}`,
		`{"tool_choice":"auto","messages":[{"role":"user","content":"hi"}]}`,
		`{"tool_choice":{"type":"function","function":{"name":"f"}},"messages":[{"role":"user","content":"hi"}]}`,
	} {
		if _, _, err := g.request([]byte(body)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("request(%s) err = %v, want ErrUnsupported", body, err)
		}
	}
}

func TestGoogleMessagesSystemInstructionAndRoles(t *testing.T) {
	g := NewGoogle("gemini", "http://127.0.0.1:1", "k", 0, []string{"m"})
	sent := googleSent(t, g, `{"messages":[{"role":"system","content":"first"},{"role":"system","content":"second"},{"role":"user","content":"hi"},{"role":"assistant","content":"hello"},{"role":"tool","content":"odd"}]}`)
	sys, ok := sent["systemInstruction"].(map[string]any)
	if !ok {
		t.Fatalf("systemInstruction = %v, want an object", sent["systemInstruction"])
	}
	parts := sys["parts"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["text"] != "first\n\nsecond" {
		t.Fatalf("systemInstruction = %v, want system messages joined with a blank line", sys)
	}
	contents := sent["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("contents = %v, want three turns", contents)
	}
	var roles []string
	for _, c := range contents {
		roles = append(roles, c.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "user,model,user" {
		t.Errorf("roles = %v, want assistant mapped to model and any other role to user", roles)
	}

	// Text parts join in order, and non-text parts are refused.
	joined := googleSent(t, g, `{"messages":[{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]}`)
	text := joined["contents"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"]
	if text != "ab" {
		t.Errorf("joined text = %v, want ab", text)
	}
	for _, body := range []string{
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.invalid/x.png"}}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"audio","audio":{"data":"x"}}]}]}`,
	} {
		if _, _, err := g.request([]byte(body)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("request(%s) err = %v, want ErrUnsupported", body, err)
		}
	}
	for _, body := range []string{`{}`, `{"messages":[]}`, `{"messages":[{"role":"system","content":"s"}]}`} {
		if _, _, err := g.request([]byte(body)); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "at least one message") {
			t.Errorf("request(%s) err = %v, want ErrUnsupported about a message", body, err)
		}
	}

	// No system message means no systemInstruction field.
	plain := googleSent(t, g, `{"messages":[{"role":"user","content":"hi"}]}`)
	if _, ok := plain["systemInstruction"]; ok {
		t.Errorf("systemInstruction = %v, want it absent without a system message", plain["systemInstruction"])
	}
}

func TestGoogleGenerationConfig(t *testing.T) {
	g := NewGoogle("gemini", "http://127.0.0.1:1", "k", 0, []string{"m"})
	cfgOf := func(sent map[string]any) map[string]any {
		t.Helper()
		cfg, ok := sent["generationConfig"].(map[string]any)
		if !ok {
			t.Fatalf("generationConfig = %v, want an object", sent["generationConfig"])
		}
		return cfg
	}

	cfg := cfgOf(googleSent(t, g, `{"messages":[{"role":"user","content":"hi"}]}`))
	if cfg["maxOutputTokens"] != float64(defaultGoogleMaxTokens) {
		t.Errorf("maxOutputTokens = %v, want %d", cfg["maxOutputTokens"], defaultGoogleMaxTokens)
	}
	if _, ok := cfg["stopSequences"]; ok {
		t.Errorf("stopSequences = %v, want it absent when stop is not set", cfg["stopSequences"])
	}

	custom := NewGoogle("gemini", "http://127.0.0.1:1", "k", 2048, []string{"m"})
	if got := cfgOf(googleSent(t, custom, `{"messages":[{"role":"user","content":"hi"}]}`))["maxOutputTokens"]; got != float64(2048) {
		t.Errorf("maxOutputTokens = %v, want the constructor default 2048", got)
	}

	cfg = cfgOf(googleSent(t, g, `{"max_tokens":77,"temperature":0.2,"top_p":0.9,"stop":["a","b"],"messages":[{"role":"user","content":"hi"}]}`))
	if cfg["maxOutputTokens"] != float64(77) || cfg["temperature"] != float64(0.2) || cfg["topP"] != float64(0.9) {
		t.Errorf("generationConfig = %v, want max_tokens/temperature/top_p mapped", cfg)
	}
	stops := cfg["stopSequences"].([]any)
	if len(stops) != 2 || stops[0] != "a" || stops[1] != "b" {
		t.Errorf("stopSequences = %v, want the stop list", stops)
	}
	cfg = cfgOf(googleSent(t, g, `{"stop":"one","messages":[{"role":"user","content":"hi"}]}`))
	stops = cfg["stopSequences"].([]any)
	if len(stops) != 1 || stops[0] != "one" {
		t.Errorf("stopSequences = %v, want a single stop string as a one-item list", stops)
	}
}

func TestGoogleFinishReasonMappingAndUsage(t *testing.T) {
	cases := map[string]string{
		"MAX_TOKENS":         "length",
		"SAFETY":             "content_filter",
		"RECITATION":         "content_filter",
		"BLOCKLIST":          "content_filter",
		"PROHIBITED_CONTENT": "content_filter",
		"STOP":               "stop",
		"":                   "stop",
		"OTHER":              "stop",
	}
	for in, want := range cases {
		if got := googleFinish(in); got != want {
			t.Errorf("googleFinish(%q) = %q, want %q", in, got, want)
		}
	}

	read := func(body string) map[string]any {
		t.Helper()
		resp, err := wholeGoogle(&http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, "gemini-m")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("answer %s: %v", raw, err)
		}
		return out
	}

	out := read(`{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":7,"totalTokenCount":999}}`)
	choice := out["choices"].([]any)[0].(map[string]any)
	if choice["finish_reason"] != "length" {
		t.Errorf("finish_reason = %v, want length", choice["finish_reason"])
	}
	if msg := choice["message"].(map[string]any); msg["content"] != "hi" || msg["role"] != "assistant" {
		t.Errorf("message = %v", msg)
	}
	usage := out["usage"].(map[string]any)
	if usage["prompt_tokens"] != float64(11) || usage["completion_tokens"] != float64(7) || usage["total_tokens"] != float64(18) {
		t.Errorf("usage = %v, want prompt 11 completion 7 total 18", usage)
	}
	if out["model"] != "gemini-m" {
		t.Errorf("model = %v, want gemini-m", out["model"])
	}

	empty := read(`{"candidates":[]}`)
	if empty["choices"].([]any)[0].(map[string]any)["finish_reason"] != "stop" {
		t.Errorf("no candidates finish_reason = %v, want stop", empty["choices"])
	}
}

// The adapter does not translate or refuse Gemini functionCall response parts;
// this pins what it does today: the part is dropped and the answer is empty
// with the finish reason's mapping. Request-side tool calling is refused above.
func TestGoogleFunctionCallPartIsDroppedToday(t *testing.T) {
	resp, err := wholeGoogle(&http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":{"x":1}}}]},"finishReason":"STOP"}]}`)),
	}, "gemini-m")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Choices) != 1 || out.Choices[0].Message.Content != "" || out.Choices[0].FinishReason != "stop" {
		t.Fatalf("answer = %s, want the functionCall part dropped", raw)
	}
}

func TestGoogleStreamFinishLengthAndDONE(t *testing.T) {
	var sawQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"candidates":[{"content":{"parts":[{"text":"A"}]}}]}`,
			``,
			`data: not-json`,
			``,
			`data: {"candidates":[{"content":{"parts":[{"text":"B"}]},"finishReason":"MAX_TOKENS"}]}`,
			``,
		}, "\n"))
	}))
	defer ts.Close()

	g := NewGoogle("gemini", ts.URL, "k", 0, []string{"m"})
	resp, err := g.OpenChat(context.Background(), "m", []byte(`{"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(sawQuery, "alt=sse") {
		t.Errorf("query = %q, want alt=sse", sawQuery)
	}
	chunks, done := splitSSE(t, string(raw))
	if !done {
		t.Fatalf("stream did not end with [DONE]: %s", raw)
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want two text chunks and one finish chunk: %s", len(chunks), raw)
	}
	var text strings.Builder
	for _, c := range chunks {
		choice := c["choices"].([]any)[0].(map[string]any)
		if delta := choice["delta"].(map[string]any); delta["content"] != nil {
			text.WriteString(delta["content"].(string))
		}
	}
	if text.String() != "AB" {
		t.Errorf("streamed text = %q, want AB", text.String())
	}
	last := chunks[2]["choices"].([]any)[0].(map[string]any)
	if last["finish_reason"] != "length" {
		t.Errorf("finish_reason = %v, want MAX_TOKENS mapped to length", last["finish_reason"])
	}
}

func TestGoogleUpstreamErrorTranslation(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantMsg string
	}{
		{"json", http.StatusForbidden, `{"error":{"code":403,"message":"API key not valid","status":"PERMISSION_DENIED"}}`, "API key not valid"},
		{"plain text", http.StatusBadGateway, "  oops  ", "oops"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotKey string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotKey = r.Header.Get("x-goog-api-key")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer ts.Close()

			g := NewGoogle("gemini", ts.URL, "g-key", 0, []string{"m"})
			resp, err := g.OpenChat(context.Background(), "m", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if gotKey != "g-key" {
				t.Errorf("x-goog-api-key = %q, want g-key", gotKey)
			}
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
			if out.Error.Message != tc.wantMsg || out.Error.Type != "google_error" || out.Error.Code != "google_error" {
				t.Fatalf("error = %+v, want hub error shape carrying %q", out.Error, tc.wantMsg)
			}
		})
	}
}

func TestGoogleRefusesNonJSONBody(t *testing.T) {
	g := NewGoogle("gemini", "http://127.0.0.1:1", "k", 0, []string{"m"})
	for _, body := range []string{"", "not json", `[]`, `42`} {
		if _, _, err := g.request([]byte(body)); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "not JSON") {
			t.Errorf("body %q: err = %v, want ErrUnsupported saying not JSON", body, err)
		}
	}
}
