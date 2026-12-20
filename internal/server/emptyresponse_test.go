package server

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

type peekBody struct {
	r      io.Reader
	closes int
}

func (b *peekBody) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b *peekBody) Close() error {
	b.closes++
	return nil
}

func newPeekResponse(original string) (*http.Response, *peekBody) {
	body := &peekBody{r: strings.NewReader(original)}
	return &http.Response{StatusCode: http.StatusOK, Body: body}, body
}

func assertPeekReplay(t *testing.T, resp *http.Response, body *peekBody, original string) {
	t.Helper()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading replayed body: %v", err)
	}
	if string(got) != original {
		t.Fatalf("replayed body = %q, want exact %q", got, original)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("closing replayed body: %v", err)
	}
	if body.closes != 1 {
		t.Fatalf("original body closed %d times, want 1", body.closes)
	}
}

func TestPeekEmptyChatResponseNonStream(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		empty bool
	}{
		{"empty choices", `{"choices":[]}`, true},
		{"missing choices", `{}`, true},
		{"empty string content", `{"choices":[{"message":{"role":"assistant","content":""}}]}`, true},
		{"whitespace content", `{"choices":[{"message":{"content":"  \n\t"}}]}`, true},
		{"null content", `{"choices":[{"message":{"role":"assistant","content":null}}]}`, true},
		{"role only", `{"choices":[{"message":{"role":"assistant"}}]}`, true},
		{"empty content array", `{"choices":[{"message":{"content":[]}}]}`, true},
		{"valid string content", `{"choices":[{"message":{"role":"assistant","content":" hello "}}]}`, false},
		{"content array with block", `{"choices":[{"message":{"content":[{"type":"text","text":"hi"}]}}]}`, false},
		{"tool_calls", `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{}"}}]}}]}`, false},
		{"empty tool_calls", `{"choices":[{"message":{"content":"","tool_calls":[]}}]}`, true},
		{"function_call", `{"choices":[{"message":{"content":null,"function_call":{"name":"f","arguments":"{}"}}}]}`, false},
		{"null function_call", `{"choices":[{"message":{"content":"","function_call":null}}]}`, true},
		{"reasoning_content string", `{"choices":[{"message":{"content":"","reasoning_content":"thinking"}}]}`, false},
		{"reasoning_content array", `{"choices":[{"message":{"content":"","reasoning_content":[{"type":"text","text":"thinking"}]}}]}`, false},
		{"reasoning_content blank", `{"choices":[{"message":{"content":"","reasoning_content":"  "}}]}`, true},
		{"reasoning_content empty array", `{"choices":[{"message":{"content":"","reasoning_content":[]}}]}`, true},
		{"invalid JSON", `{"choices":[`, false},
		{"empty body", ``, false},
		{"non-object JSON", `null`, false},
		{"extra fields ignored with content", `{"id":"x","object":"chat.completion","usage":{"total_tokens":1},"choices":[{"index":0,"message":{"role":"assistant","content":"ok","extra":"ignored"}}]}`, false},
		{"extra fields ignored role only", `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","extra":"ignored"}}]}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := newPeekResponse(tc.body)
			if got := peekEmptyChatResponse(resp, false); got != tc.empty {
				t.Fatalf("peekEmptyChatResponse(%q, false) = %v, want %v", tc.body, got, tc.empty)
			}
			assertPeekReplay(t, resp, body, tc.body)
		})
	}
}

func TestPeekEmptyChatResponseNonStreamCap(t *testing.T) {
	old := maxResponseBody
	maxResponseBody = 16
	t.Cleanup(func() { maxResponseBody = old })
	original := `{"choices":[{"message":{"content":"hello"}}]}`
	resp, body := newPeekResponse(original)
	if peekEmptyChatResponse(resp, false) {
		t.Fatal("body over cap should fail open as not empty")
	}
	assertPeekReplay(t, resp, body, original)
}

type peekStreamCase struct {
	name  string
	body  string
	empty bool
}

func peekStreamCases() []peekStreamCase {
	return []peekStreamCase{
		{
			name: "role only then content delta",
			body: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n",
			empty: false,
		},
		{
			name: "role only then done",
			body: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
				"data: [DONE]\n\n",
			empty: true,
		},
		{
			name:  "empty stream",
			body:  "",
			empty: true,
		},
		{
			name: "comment event id lines then content",
			body: ": keep-alive\nevent: message\nid: 1\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n",
			empty: false,
		},
		{
			name:  "content in first chunk",
			body:  "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n",
			empty: false,
		},
		{
			name: "empty delta content then real content",
			body: "data: {\"choices\":[{\"delta\":{\"content\":\"\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"real\"}}]}\n\n",
			empty: false,
		},
		{
			name: "whitespace delta content then done",
			body: "data: {\"choices\":[{\"delta\":{\"content\":\"  \"}}]}\n\n" +
				"data: [DONE]\n\n",
			empty: true,
		},
		{
			name:  "tool_calls chunk",
			body:  "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\"}]}}]}\n\n",
			empty: false,
		},
		{
			name: "empty tool_calls chunk then done",
			body: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[]}}]}\n\n" +
				"data: [DONE]\n\n",
			empty: true,
		},
		{
			name:  "reasoning_content chunk",
			body:  "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n",
			empty: false,
		},
		{
			name:  "content array chunk",
			body:  "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"text\",\"text\":\"x\"}]}}]}\n\n",
			empty: false,
		},
		{
			name:  "function_call chunk",
			body:  "data: {\"choices\":[{\"delta\":{\"function_call\":{\"name\":\"f\"}}}]}\n\n",
			empty: false,
		},
		{
			name: "non-done trailing junk without content",
			body: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
				"data: not-json\n\n" +
				"data: {\"choices\":[{\"delta\":{}}]}\n\n" +
				"data: {\"junk\":true}\n",
			empty: true,
		},
		{
			name: "done stops before later content",
			body: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n" +
				"data: [DONE]\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"late\"}}]}\n\n",
			empty: true,
		},
		{
			name:  "crlf content delta",
			body:  "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\r\n\r\n",
			empty: false,
		},
	}
}

func TestPeekEmptyChatResponseStream(t *testing.T) {
	for _, tc := range peekStreamCases() {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := newPeekResponse(tc.body)
			if got := peekEmptyChatResponse(resp, true); got != tc.empty {
				t.Fatalf("peekEmptyChatResponse(%q, true) = %v, want %v", tc.body, got, tc.empty)
			}
			assertPeekReplay(t, resp, body, tc.body)
		})
	}
}

type peekOneByteReader struct {
	data []byte
	pos  int
}

func (r *peekOneByteReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = r.data[r.pos]
	r.pos++
	return 1, nil
}

func TestPeekEmptyChatResponseStreamByteByByte(t *testing.T) {
	for _, tc := range peekStreamCases() {
		t.Run(tc.name, func(t *testing.T) {
			body := &peekBody{r: &peekOneByteReader{data: []byte(tc.body)}}
			resp := &http.Response{StatusCode: http.StatusOK, Body: body}
			if got := peekEmptyChatResponse(resp, true); got != tc.empty {
				t.Fatalf("peekEmptyChatResponse byte-split %q = %v, want %v", tc.body, got, tc.empty)
			}
			assertPeekReplay(t, resp, body, tc.body)
		})
	}
}

func TestPeekEmptyChatResponseStreamPrefixCap(t *testing.T) {
	chunk := "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"
	var buf bytes.Buffer
	for buf.Len() <= streamPeekPrefixCap {
		buf.WriteString(chunk)
	}
	original := buf.String()
	resp, body := newPeekResponse(original)
	if peekEmptyChatResponse(resp, true) {
		t.Fatal("role-only stream past prefix cap should fail open as not empty")
	}
	assertPeekReplay(t, resp, body, original)
}

func TestPeekEmptyChatResponseNilBody(t *testing.T) {
	if peekEmptyChatResponse(nil, false) {
		t.Fatal("nil response should not be empty")
	}
	if peekEmptyChatResponse(nil, true) {
		t.Fatal("nil response should not be empty")
	}
	resp := &http.Response{StatusCode: http.StatusOK}
	if peekEmptyChatResponse(resp, false) {
		t.Fatal("nil body should not be empty")
	}
	if peekEmptyChatResponse(resp, true) {
		t.Fatal("nil body should not be empty")
	}
}
