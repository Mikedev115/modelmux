package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Anthropic's own defaults, applied when the configuration leaves them out.
const (
	defaultAnthropicBase      = "https://api.anthropic.com"
	defaultAnthropicVersion   = "2023-06-01"
	defaultAnthropicMaxTokens = 4096
)

// Anthropic is Claude's Messages API wearing the OpenAI shape. The hub speaks
// one shape to its clients, so this adapter owns the whole translation in both
// directions — request, answer, and every streaming event. What it cannot
// carry faithfully (tool calls, image parts) is refused rather than dropped:
// an answer to a different question is worse than an error.
type Anthropic struct {
	name      string
	base      string
	token     string
	version   string
	maxTokens int
	models    []string

	client *http.Client
}

// NewAnthropic builds the adapter over the models the configuration lists.
func NewAnthropic(name, base, token, version string, maxTokens int, models []string) *Anthropic {
	if base == "" {
		base = defaultAnthropicBase
	}
	if version == "" {
		version = defaultAnthropicVersion
	}
	if maxTokens <= 0 {
		maxTokens = defaultAnthropicMaxTokens
	}
	return &Anthropic{
		name:      name,
		base:      strings.TrimRight(base, "/"),
		token:     token,
		version:   version,
		maxTokens: maxTokens,
		models:    models,
		client:    &http.Client{},
	}
}

func (a *Anthropic) Name() string { return a.name }

func (a *Anthropic) Models(context.Context) ([]ModelInfo, error) {
	out := make([]ModelInfo, 0, len(a.models))
	for _, id := range a.models {
		out = append(out, ModelInfo{ID: id, Backend: a.name, Capabilities: []string{CapChat}})
	}
	return out, nil
}

func (a *Anthropic) Has(_ context.Context, id string) (bool, error) {
	for _, m := range a.models {
		if m == id {
			return true, nil
		}
	}
	return false, nil
}

func (a *Anthropic) Close() error { return nil }

// anthropicRequest is the Messages API body this hub sends.
type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Stream      bool               `json:"stream"`
	Temperature *float64           `json:"temperature,omitempty"`
	TopP        *float64           `json:"top_p,omitempty"`
	Stop        []string           `json:"stop_sequences,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (a *Anthropic) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	payload, err := a.request(id, body)
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("x-api-key", a.token)
	hreq.Header.Set("anthropic-version", a.version)
	hreq.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := a.client.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("anthropic %q: %w", a.name, err)
	}
	if resp.StatusCode != http.StatusOK {
		return translateError(resp, "anthropic")
	}

	streaming := false
	var probe struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(payload, &probe)
	streaming = probe.Stream
	if streaming {
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Body = streamAnthropic(resp.Body, id)
		return resp, nil
	}
	return wholeAnthropic(resp, id)
}

// request turns an OpenAI chat body into a Messages body.
func (a *Anthropic) request(id string, body []byte) ([]byte, error) {
	var in openAIRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("%w: the request body is not JSON", ErrUnsupported)
	}
	if len(in.Tools) > 0 || in.ToolChoice != nil {
		return nil, fmt.Errorf("%w: tool calling is not supported through the anthropic adapter yet", ErrUnsupported)
	}

	out := anthropicRequest{
		Model:       id,
		MaxTokens:   in.MaxTokens,
		Stream:      in.Stream,
		Temperature: in.Temperature,
		TopP:        in.TopP,
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = a.maxTokens
	}
	out.Stop = stopSequences(in.Stop)

	var system []string
	for _, m := range in.Messages {
		text, err := messageText(m.Content)
		if err != nil {
			return nil, err
		}
		if m.Role == "system" {
			system = append(system, text)
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		out.Messages = append(out.Messages, anthropicMessage{Role: role, Content: text})
	}
	if len(out.Messages) == 0 {
		return nil, fmt.Errorf("%w: a request needs at least one message", ErrUnsupported)
	}
	out.System = strings.Join(system, "\n\n")
	return json.Marshal(out)
}

// messageText reads a message's content, which is a string or a list of text
// parts. Anything else — an image, an audio part — is refused, not skipped.
func messageText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("%w: a message content is neither text nor text parts", ErrUnsupported)
	}
	var out []string
	for _, p := range parts {
		if p.Type != "text" {
			return "", fmt.Errorf("%w: %q message parts are not supported through the anthropic adapter yet", ErrUnsupported, p.Type)
		}
		out = append(out, p.Text)
	}
	return strings.Join(out, ""), nil
}

// wholeAnthropic turns a complete Messages answer into a chat completion.
func wholeAnthropic(resp *http.Response, id string) (*http.Response, error) {
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	var in struct {
		ID      string `json:"id"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("anthropic %q: unreadable answer: %w", id, err)
	}
	var text strings.Builder
	for _, c := range in.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	out := chatCompletion(in.ID, id, text.String(), finishReason(in.StopReason), in.Usage.InputTokens, in.Usage.OutputTokens)
	return jsonResponse(http.StatusOK, out), nil
}

func chatCompletion(upstreamID, model, text, finish string, promptTokens, completionTokens int) any {
	return struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		Model   string `json:"model"`
		Choices []struct {
			Index   int `json:"index"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}{
		ID:      completionID(upstreamID),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []struct {
			Index   int `json:"index"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		}{{Index: 0, Message: struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}{Role: "assistant", Content: text}, FinishReason: finish}},
		Usage: struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		}{PromptTokens: promptTokens, CompletionTokens: completionTokens, TotalTokens: promptTokens + completionTokens},
	}
}

// finishReason maps stop reasons onto the OpenAI vocabulary.
func finishReason(anthropic string) string {
	switch anthropic {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "":
		return "stop"
	default:
		return "stop"
	}
}

func completionID(upstream string) string {
	if upstream == "" {
		return "chatcmpl-modelmux"
	}
	return "chatcmpl-" + upstream
}

func jsonResponse(status int, v any) *http.Response {
	raw, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(raw)),
	}
}

// translateError turns an upstream error into the shape a client already
// knows how to read.
func translateError(resp *http.Response, who string) (*http.Response, error) {
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	message := strings.TrimSpace(string(raw))
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &e); err == nil && e.Error.Message != "" {
		message = e.Error.Message
	}
	out, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    who + "_error",
			"code":    who + "_error",
		},
	})
	return &http.Response{
		StatusCode: resp.StatusCode,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(out)),
	}, nil
}

// streamAnthropic rewrites the Messages event stream into chat chunks as it
// arrives. A client disconnecting closes the pipe, which ends the goroutine
// and the upstream body with it.
func streamAnthropic(src io.ReadCloser, model string) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		defer src.Close()
		defer pw.Close()
		sc := bufio.NewScanner(src)
		sc.Buffer(make([]byte, 64*1024), maxResponseBytes)
		id := completionID("")
		finish := ""
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var ev struct {
				Type    string `json:"type"`
				Message struct {
					ID string `json:"id"`
				} `json:"message"`
				Delta struct {
					Text       string `json:"text"`
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				continue
			}
			switch ev.Type {
			case "message_start":
				id = completionID(ev.Message.ID)
			case "content_block_delta":
				if ev.Delta.Text != "" {
					if err := writeChunk(pw, id, model, ev.Delta.Text, nil); err != nil {
						return
					}
				}
			case "message_delta":
				if ev.Delta.StopReason != "" {
					finish = finishReason(ev.Delta.StopReason)
				}
			case "error":
				raw, _ := json.Marshal(map[string]any{
					"error": map[string]any{"message": ev.Error.Message, "type": "anthropic_error"},
				})
				_, _ = fmt.Fprintf(pw, "data: %s\n\n", raw)
				_, _ = io.WriteString(pw, "data: [DONE]\n\n")
				return
			case "message_stop":
				stop := finish
				if stop == "" {
					stop = "stop"
				}
				_ = writeChunk(pw, id, model, "", &stop)
				_, _ = io.WriteString(pw, "data: [DONE]\n\n")
				return
			}
		}
	}()
	return pr
}

func writeChunk(w io.Writer, id, model, text string, finish *string) error {
	delta := map[string]any{}
	if text != "" {
		delta["content"] = text
	}
	chunk := struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		Model   string `json:"model"`
		Choices []struct {
			Index        int            `json:"index"`
			Delta        map[string]any `json:"delta"`
			FinishReason *string        `json:"finish_reason"`
		} `json:"choices"`
	}{
		ID:      id,
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []struct {
			Index        int            `json:"index"`
			Delta        map[string]any `json:"delta"`
			FinishReason *string        `json:"finish_reason"`
		}{{Index: 0, Delta: delta, FinishReason: finish}},
	}
	raw, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", raw)
	return err
}
