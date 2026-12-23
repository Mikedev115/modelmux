package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestStreamChatUsageChunk pins the stream_options.include_usage contract the
// hub relies on for streaming analytics: when asked, a usage chunk follows the
// stop chunk and precedes [DONE]; when not asked, no usage chunk is sent.
func TestStreamChatUsageChunk(t *testing.T) {
	f := &fake{opts: options{chatText: "ok", status: http.StatusOK}, start: time.Unix(1700000000, 0)}
	h := f.routes()

	post := func(body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("streaming chat status = %d, body %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	withUsage := post(`{"model":"fake-model","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`)
	if !strings.Contains(withUsage, `"usage":{"completion_tokens":1,"prompt_tokens":1,"total_tokens":2}`) {
		t.Fatalf("include_usage stream has no usage chunk: %s", withUsage)
	}
	if !strings.Contains(withUsage, `"choices":[]`) {
		t.Fatalf("usage chunk should carry an empty choices array: %s", withUsage)
	}
	usageAt := strings.Index(withUsage, `"usage"`)
	stopAt := strings.Index(withUsage, `"finish_reason":"stop"`)
	doneAt := strings.Index(withUsage, "data: [DONE]")
	if usageAt < stopAt || usageAt > doneAt {
		t.Fatalf("usage chunk is not between stop and [DONE]: %s", withUsage)
	}

	withoutUsage := post(`{"model":"fake-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if strings.Contains(withoutUsage, `"usage"`) {
		t.Fatalf("stream without include_usage carries a usage chunk: %s", withoutUsage)
	}
	if !strings.HasSuffix(withoutUsage, "data: [DONE]\n\n") {
		t.Fatalf("stream does not end with [DONE]: %s", withoutUsage)
	}
}
