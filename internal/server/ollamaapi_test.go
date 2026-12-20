package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
)

func TestOllamaVersionTagsAndPS(t *testing.T) {
	fb := &fakeBackend{
		name: "fake",
		ids:  map[string]bool{"qwen3:4b": true, "bge-m3": true},
		models: []backend.ModelInfo{
			{ID: "qwen3:4b", Backend: "fake", SizeBytes: 2500000000, Quant: "Q4_K_M", Loaded: true},
			{ID: "bge-m3", Backend: "fake", SizeBytes: 1150000000},
		},
	}
	s := New([]backend.Backend{fb}, "", "test")

	rec := do(t, s, http.MethodGet, "/api/version", "", "")
	var version struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &version); err != nil || version.Version != "test" {
		t.Fatalf("version = %+v, err = %v", version, err)
	}

	rec = do(t, s, http.MethodGet, "/api/tags", "", "")
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Model   string `json:"model"`
			Digest  string `json:"digest"`
			Size    int64  `json:"size"`
			Details struct {
				QuantizationLevel string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tags); err != nil {
		t.Fatal(err)
	}
	if len(tags.Models) != 2 || tags.Models[0].Name != "qwen3:4b" || tags.Models[0].Size != 2500000000 || tags.Models[0].Details.QuantizationLevel != "Q4_K_M" {
		t.Fatalf("tags = %+v", tags)
	}
	if len(tags.Models[0].Digest) < 12 {
		// The Ollama CLI slices this field; an empty one panics it.
		t.Fatalf("digest = %q, want at least 12 characters", tags.Models[0].Digest)
		t.Fatalf("tags = %+v", tags)
	}

	rec = do(t, s, http.MethodGet, "/api/ps", "", "")
	var ps struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ps); err != nil {
		t.Fatal(err)
	}
	if len(ps.Models) != 1 || ps.Models[0].Name != "qwen3:4b" {
		t.Fatalf("ps = %+v", ps)
	}
}

func TestOllamaChatStreamsNDJSON(t *testing.T) {
	var sent map[string]any
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}},
		open: func(_ context.Context, _ string, body []byte) (*http.Response, error) {
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Errorf("translated body is not JSON: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n")),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")

	rec := do(t, s, http.MethodPost, "/api/chat", "", `{"model":"m1","messages":[{"role":"user","content":"hello"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if sent["stream"] != true {
		t.Errorf("upstream stream = %v, want true (Ollama streams by default)", sent["stream"])
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %q", lines)
	}
	var first, last map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &last); err != nil {
		t.Fatal(err)
	}
	message, _ := first["message"].(map[string]any)
	if message == nil || message["content"] != "hi" || first["done"] != false {
		t.Fatalf("first = %+v", first)
	}
	if last["done"] != true || last["done_reason"] != "stop" {
		t.Fatalf("last = %+v", last)
	}
}

func TestOllamaChatNonStreamCarriesUsage(t *testing.T) {
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")

	rec := do(t, s, http.MethodPost, "/api/chat", "", `{"model":"m1","stream":false,"messages":[{"role":"user","content":"hello"}]}`)
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Done            bool `json:"done"`
		PromptEvalCount int  `json:"prompt_eval_count"`
		EvalCount       int  `json:"eval_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Message.Content != "hi" || !out.Done || out.PromptEvalCount != 3 || out.EvalCount != 1 {
		t.Fatalf("answer = %+v", out)
	}
}

func TestOllamaGenerateMapsPrompt(t *testing.T) {
	var sent map[string]any
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}},
		open: func(_ context.Context, _ string, body []byte) (*http.Response, error) {
			_ = json.Unmarshal(body, &sent)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")

	rec := do(t, s, http.MethodPost, "/api/generate", "", `{"model":"m1","prompt":"say ok","stream":false}`)
	var out struct {
		Response string `json:"response"`
		Done     bool   `json:"done"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Response != "ok" || !out.Done {
		t.Fatalf("answer = %+v", out)
	}
	messages, _ := sent["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("upstream messages = %+v", sent["messages"])
	}
	first, _ := messages[0].(map[string]any)
	if first["role"] != "user" || first["content"] != "say ok" {
		t.Fatalf("upstream message = %+v", first)
	}
}

func TestOllamaChatTranslatesImagesAndTools(t *testing.T) {
	var lastBody string
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}},
		open: func(_ context.Context, _ string, body []byte) (*http.Response, error) {
			lastBody = string(body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)),
			}, nil
		},
	}
	s := New([]backend.Backend{fb}, "", "test")
	rec := do(t, s, http.MethodPost, "/api/chat", "", `{"model":"m1","stream":false,"messages":[{"role":"user","content":"hi","images":["AAAA"]}],"tools":[{"type":"function","function":{"name":"ping"}}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("images+tools: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(lastBody, "data:image/jpeg;base64,AAAA") {
		t.Fatalf("upstream did not receive image_url part: %s", lastBody)
	}
	if !strings.Contains(lastBody, `"tools"`) {
		t.Fatalf("upstream did not receive tools: %s", lastBody)
	}
}

func TestOllamaShowAnswersTheRunFacts(t *testing.T) {
	fb := &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"qwen3:4b": true},
		models: []backend.ModelInfo{{ID: "qwen3:4b", Backend: "fake", ContextLength: 40960, Quant: "Q4_K_M", Capabilities: []string{"chat"}}},
	}
	s := New([]backend.Backend{fb}, "", "test")
	rec := do(t, s, http.MethodPost, "/api/show", "", `{"model":"qwen3:4b"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Capabilities []string `json:"capabilities"`
		Details      struct {
			QuantizationLevel string `json:"quantization_level"`
		} `json:"details"`
		ModelInfo struct {
			ContextLength int `json:"general.context_length"`
		} `json:"model_info"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Capabilities) != 1 || out.Capabilities[0] != "chat" || out.Details.QuantizationLevel != "Q4_K_M" || out.ModelInfo.ContextLength != 40960 {
		t.Fatalf("show = %+v", out)
	}
	if rec := do(t, s, http.MethodPost, "/api/show", "", `{"model":"nope"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown model: %d", rec.Code)
	}
}
