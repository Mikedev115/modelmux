package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// failingModelsBackend answers every other Backend method like its embedded
// fake but reports its model list as unreachable.
type failingModelsBackend struct{ *fakeBackend }

func (failingModelsBackend) Models(context.Context) ([]backend.ModelInfo, error) {
	return nil, errors.New("models unavailable")
}

// countingModelsBackend counts how many times its Models method is called.
type countingModelsBackend struct {
	backend.Backend
	calls int
}

func (c *countingModelsBackend) Models(ctx context.Context) ([]backend.ModelInfo, error) {
	c.calls++
	return c.Backend.Models(ctx)
}

func TestRequiredCapabilities(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "image_url block in last user message",
			body: `{"model":"q","messages":[{"role":"user","content":[{"type":"text","text":"what is this?"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`,
			want: []string{"vision"},
		},
		{
			name: "input_image block",
			body: `{"messages":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/a.png"}]}]}`,
			want: []string{"vision"},
		},
		{
			name: "image block",
			body: `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}]}`,
			want: []string{"vision"},
		},
		{
			name: "string content with data URL",
			body: `{"messages":[{"role":"user","content":"look at data:image/png;base64,AAAA"}]}`,
			want: []string{"vision"},
		},
		{
			name: "image in earlier turn then text-only user",
			body: `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},{"role":"assistant","content":"It is a cat."},{"role":"user","content":"thanks"}]}`,
			want: nil,
		},
		{
			name: "image in system message",
			body: `{"messages":[{"role":"system","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},{"role":"user","content":"describe"}]}`,
			want: nil,
		},
		{
			name: "image in assistant message",
			body: `{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`,
			want: nil,
		},
		{
			name: "text only",
			body: `{"messages":[{"role":"user","content":"hello"}]}`,
			want: nil,
		},
		{
			name: "invalid JSON",
			body: `{"messages":[`,
			want: nil,
		},
		{
			name: "missing messages",
			body: `{"model":"q"}`,
			want: nil,
		},
		{
			name: "trailing user run, first message has the image",
			body: `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},{"role":"user","content":"describe it"}]}`,
			want: []string{"vision"},
		},
		{
			name: "non-empty images array",
			body: `{"messages":[{"role":"user","content":"look","images":["AAAA"]}]}`,
			want: []string{"vision"},
		},
		{
			name: "empty images array",
			body: `{"messages":[{"role":"user","content":"look","images":[]}]}`,
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := requiredCapabilities([]byte(tc.body))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("requiredCapabilities = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFilterByCapability(t *testing.T) {
	text := &fakeBackend{
		name:   "text",
		models: []backend.ModelInfo{{ID: "text", Backend: "text", Capabilities: []string{backend.CapChat}}},
	}
	text2 := &fakeBackend{
		name:   "text2",
		models: []backend.ModelInfo{{ID: "text2", Backend: "text2", Capabilities: []string{backend.CapChat}}},
	}
	seer := &fakeBackend{
		name:   "seer",
		models: []backend.ModelInfo{{ID: "seer", Backend: "seer", Capabilities: []string{backend.CapChat, backend.CapVision}}},
	}
	seer2 := &fakeBackend{
		name:   "seer2",
		models: []backend.ModelInfo{{ID: "seer2", Backend: "seer2", Capabilities: []string{backend.CapVision}}},
	}
	broken := &failingModelsBackend{fakeBackend: &fakeBackend{name: "broken"}}
	unlisted := &fakeBackend{
		name:   "unseen",
		models: []backend.ModelInfo{{ID: "other", Backend: "unseen", Capabilities: []string{backend.CapVision}}},
	}
	cand := func(id string, b backend.Backend) candidate { return candidate{id: id, b: b} }

	tests := []struct {
		name     string
		cands    []candidate
		required []string
		want     []string
	}{
		{
			name:     "text then vision keeps vision",
			cands:    []candidate{cand("text", text), cand("seer", seer)},
			required: []string{"vision"},
			want:     []string{"seer"},
		},
		{
			name:     "vision then text keeps vision",
			cands:    []candidate{cand("seer", seer), cand("text", text)},
			required: []string{"vision"},
			want:     []string{"seer"},
		},
		{
			name:     "two vision candidates keep order",
			cands:    []candidate{cand("seer", seer), cand("seer2", seer2)},
			required: []string{"vision"},
			want:     []string{"seer", "seer2"},
		},
		{
			name:     "filtered subset keeps order",
			cands:    []candidate{cand("seer", seer), cand("text", text), cand("seer2", seer2)},
			required: []string{"vision"},
			want:     []string{"seer", "seer2"},
		},
		{
			name:     "all text only unchanged",
			cands:    []candidate{cand("text", text), cand("text2", text2)},
			required: []string{"vision"},
			want:     []string{"text", "text2"},
		},
		{
			name:     "one backend errors while another declares vision",
			cands:    []candidate{cand("broken", broken), cand("seer", seer)},
			required: []string{"vision"},
			want:     []string{"seer"},
		},
		{
			name:     "all backends error or none declare unchanged",
			cands:    []candidate{cand("broken", broken), cand("text", text)},
			required: []string{"vision"},
			want:     []string{"broken", "text"},
		},
		{
			name:     "no required capability unchanged",
			cands:    []candidate{cand("text", text), cand("seer", seer)},
			required: nil,
			want:     []string{"text", "seer"},
		},
		{
			name:     "non-vision requirement unchanged",
			cands:    []candidate{cand("text", text), cand("seer", seer)},
			required: []string{"audio"},
			want:     []string{"text", "seer"},
		},
		{
			name:     "single candidate unchanged",
			cands:    []candidate{cand("seer", seer)},
			required: []string{"vision"},
			want:     []string{"seer"},
		},
		{
			name:     "candidate missing from model list does not declare vision",
			cands:    []candidate{cand("unlisted", unlisted), cand("seer", seer)},
			required: []string{"vision"},
			want:     []string{"seer"},
		},
		{
			name:     "unknown model info alone unchanged",
			cands:    []candidate{cand("unlisted", unlisted), cand("text", text)},
			required: []string{"vision"},
			want:     []string{"unlisted", "text"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := filterByCapability(context.Background(), tc.cands, tc.required)
			gotIDs := make([]string, len(got))
			for i, c := range got {
				gotIDs[i] = c.id
			}
			if !slices.Equal(gotIDs, tc.want) {
				t.Fatalf("filterByCapability ids = %v, want %v", gotIDs, tc.want)
			}
		})
	}
}

func TestFilterByCapabilityModelsCalledOncePerBackend(t *testing.T) {
	multi := &fakeBackend{
		name: "multi",
		models: []backend.ModelInfo{
			{ID: "m-text", Backend: "multi", Capabilities: []string{backend.CapChat}},
			{ID: "m-seer", Backend: "multi", Capabilities: []string{backend.CapChat, backend.CapVision}},
		},
	}
	cb := &countingModelsBackend{Backend: multi}
	cands := []candidate{{id: "m-text", b: cb}, {id: "m-seer", b: cb}}
	got := filterByCapability(context.Background(), cands, []string{backend.CapVision})
	if len(got) != 1 || got[0].id != "m-seer" {
		t.Fatalf("filterByCapability = %v, want [m-seer]", got)
	}
	if cb.calls != 1 {
		t.Fatalf("Models called %d times for one backend, want 1", cb.calls)
	}
}

func TestVisionCapabilityRoutingHTTP(t *testing.T) {
	var calls []string
	const answer = `{"id":"chatcmpl-1","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	recorder := func(name string) func(context.Context, string, []byte) (*http.Response, error) {
		return func(_ context.Context, id string, _ []byte) (*http.Response, error) {
			calls = append(calls, name+":"+id)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(answer)),
			}, nil
		}
	}
	text := &fakeBackend{
		name:   "text",
		ids:    map[string]bool{"text": true},
		models: []backend.ModelInfo{{ID: "text", Backend: "text", Capabilities: []string{backend.CapChat}}},
		open:   recorder("text"),
	}
	seer := &fakeBackend{
		name:   "seer",
		ids:    map[string]bool{"seer": true},
		models: []backend.ModelInfo{{ID: "seer", Backend: "seer", Capabilities: []string{backend.CapChat, backend.CapVision}}},
		open:   recorder("seer"),
	}
	s := New([]backend.Backend{text, seer}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"text", "seer"}}})

	expect := func(t *testing.T, want ...string) {
		t.Helper()
		if !slices.Equal(calls, want) {
			t.Fatalf("backend calls = %v, want %v", calls, want)
		}
		calls = nil
	}

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "",
		`{"model":"q","messages":[{"role":"user","content":[{"type":"text","text":"what is this?"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("vision chat: status %d, body %s", rec.Code, rec.Body)
	}
	expect(t, "seer:seer")

	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "",
		`{"model":"q","messages":[{"role":"user","content":"hello"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("text chat: status %d, body %s", rec.Code, rec.Body)
	}
	expect(t, "text:text")

	rec = do(t, s, http.MethodPost, "/v1/chat/completions", "",
		`{"model":"q","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},{"role":"assistant","content":"a cat"},{"role":"user","content":"thanks"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("earlier image chat: status %d, body %s", rec.Code, rec.Body)
	}
	expect(t, "text:text")

	rec = do(t, s, http.MethodPost, "/v1/messages", "",
		`{"model":"q","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},{"type":"text","text":"what is this?"}]}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("anthropic vision: status %d, body %s", rec.Code, rec.Body)
	}
	expect(t, "seer:seer")
}
