package backend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Google's defaults, applied when the configuration leaves them out.
const (
	defaultGoogleBase      = "https://generativelanguage.googleapis.com"
	defaultGoogleMaxTokens = 4096
)

// Google is Gemini's generateContent API wearing the OpenAI shape. Like the
// Anthropic adapter it translates both directions itself, and refuses what it
// cannot carry faithfully rather than answering something else.
type Google struct {
	name      string
	base      string
	token     string
	maxTokens int
	models    []string

	client *http.Client
}

// NewGoogle builds the adapter over the models the configuration lists.
func NewGoogle(name, base, token string, maxTokens int, models []string) *Google {
	if base == "" {
		base = defaultGoogleBase
	}
	if maxTokens <= 0 {
		maxTokens = defaultGoogleMaxTokens
	}
	return &Google{
		name:      name,
		base:      strings.TrimRight(base, "/"),
		token:     token,
		maxTokens: maxTokens,
		models:    models,
		client:    &http.Client{},
	}
}

func (g *Google) Name() string { return g.name }

func (g *Google) Models(context.Context) ([]ModelInfo, error) {
	out := make([]ModelInfo, 0, len(g.models))
	for _, id := range g.models {
		out = append(out, ModelInfo{ID: id, Backend: g.name, Capabilities: []string{CapChat}})
	}
	return out, nil
}

func (g *Google) Has(_ context.Context, id string) (bool, error) {
	for _, m := range g.models {
		if m == id {
			return true, nil
		}
	}
	return false, nil
}

func (g *Google) Close() error { return nil }

type googleRequest struct {
	SystemInstruction *googleContent  `json:"systemInstruction,omitempty"`
	Contents          []googleContent `json:"contents"`
	GenerationConfig  *googleConfig   `json:"generationConfig,omitempty"`
}

type googleContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []googlePart `json:"parts"`
}

type googlePart struct {
	Text string `json:"text"`
}

type googleConfig struct {
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	Temperature     *float64 `json:"temperature,omitempty"`
	TopP            *float64 `json:"topP,omitempty"`
	StopSequences   []string `json:"stopSequences,omitempty"`
}

func (g *Google) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	payload, in, err := g.request(body)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", g.base, url.PathEscape(id))
	if in.Stream {
		endpoint = fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse", g.base, url.PathEscape(id))
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("x-goog-api-key", g.token)
	hreq.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := g.client.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("google %q: %w", g.name, err)
	}
	if resp.StatusCode != http.StatusOK {
		return translateError(resp, "google")
	}
	if in.Stream {
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Body = streamGoogle(resp.Body, id)
		return resp, nil
	}
	return wholeGoogle(resp, id)
}

// request turns an OpenAI chat body into a generateContent body.
func (g *Google) request(body []byte) ([]byte, openAIRequest, error) {
	var in openAIRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, in, fmt.Errorf("%w: the request body is not JSON", ErrUnsupported)
	}
	if len(in.Tools) > 0 || in.ToolChoice != nil {
		return nil, in, fmt.Errorf("%w: tool calling is not supported through the google adapter yet", ErrUnsupported)
	}

	out := googleRequest{
		GenerationConfig: &googleConfig{
			MaxOutputTokens: in.MaxTokens,
			Temperature:     in.Temperature,
			TopP:            in.TopP,
			StopSequences:   stopSequences(in.Stop),
		},
	}
	if out.GenerationConfig.MaxOutputTokens <= 0 {
		out.GenerationConfig.MaxOutputTokens = g.maxTokens
	}

	var system []string
	for _, m := range in.Messages {
		text, err := messageText(m.Content)
		if err != nil {
			return nil, in, err
		}
		if m.Role == "system" {
			system = append(system, text)
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		out.Contents = append(out.Contents, googleContent{Role: role, Parts: []googlePart{{Text: text}}})
	}
	if len(out.Contents) == 0 {
		return nil, in, fmt.Errorf("%w: a request needs at least one message", ErrUnsupported)
	}
	if len(system) > 0 {
		out.SystemInstruction = &googleContent{Parts: []googlePart{{Text: strings.Join(system, "\n\n")}}}
	}
	payload, err := json.Marshal(out)
	return payload, in, err
}

type googleResponse struct {
	Candidates []struct {
		Content struct {
			Parts []googlePart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

func (r googleResponse) text() string {
	var out strings.Builder
	for _, c := range r.Candidates {
		for _, p := range c.Content.Parts {
			out.WriteString(p.Text)
		}
	}
	return out.String()
}

func (r googleResponse) finish() string {
	if len(r.Candidates) == 0 {
		return "stop"
	}
	return googleFinish(r.Candidates[0].FinishReason)
}

func googleFinish(reason string) string {
	switch reason {
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT":
		return "content_filter"
	default:
		return "stop"
	}
}

func wholeGoogle(resp *http.Response, id string) (*http.Response, error) {
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	var in googleResponse
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("google %q: unreadable answer: %w", id, err)
	}
	out := chatCompletion("", id, in.text(), in.finish(), in.UsageMetadata.PromptTokenCount, in.UsageMetadata.CandidatesTokenCount)
	return jsonResponse(http.StatusOK, out), nil
}

// streamGoogle rewrites the alt=sse frames into chat chunks as they arrive.
func streamGoogle(src io.ReadCloser, model string) io.ReadCloser {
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
			var frame googleResponse
			if err := json.Unmarshal([]byte(data), &frame); err != nil {
				continue
			}
			if text := frame.text(); text != "" {
				if err := writeChunk(pw, id, model, text, nil); err != nil {
					return
				}
			}
			if len(frame.Candidates) > 0 && frame.Candidates[0].FinishReason != "" {
				finish = googleFinish(frame.Candidates[0].FinishReason)
			}
		}
		stop := finish
		if stop == "" {
			stop = "stop"
		}
		_ = writeChunk(pw, id, model, "", &stop)
		_, _ = fmt.Fprintf(pw, "data: [DONE]\n\n")
	}()
	return pr
}
