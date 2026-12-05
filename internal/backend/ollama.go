package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ollamaTagsTTL bounds how long the model list may be reused. Every chat
// request checks Has(), and a fresh /api/tags per turn would add a round-trip
// to every call for a list that changes when someone pulls a model.
const ollamaTagsTTL = 10 * time.Second

// Ollama fronts an already-running Ollama server. The hub does not start it:
// a model pulled in Ollama is served by Ollama, and Ollama loads it on first
// use by itself.
type Ollama struct {
	name   string
	base   string
	client *http.Client

	mu      sync.Mutex
	tags    []ollamaTag
	fetched time.Time
	shows   map[string]ollamaShow
}

// NewOllama fronts the Ollama server at base.
func NewOllama(name, base string) *Ollama {
	return &Ollama{
		name:   name,
		base:   strings.TrimRight(base, "/"),
		client: &http.Client{},
		shows:  map[string]ollamaShow{},
	}
}

func (o *Ollama) Name() string { return o.name }

type ollamaTag struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Details struct {
		QuantizationLevel string `json:"quantization_level"`
	} `json:"details"`
}

type ollamaTags struct {
	Models []ollamaTag `json:"models"`
}

type ollamaShow struct {
	ModelInfo map[string]any `json:"model_info"`
}

type ollamaPS struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

// Models lists what Ollama holds, with the facts /hub/v1/state reports.
func (o *Ollama) Models(ctx context.Context) ([]ModelInfo, error) {
	tags, err := o.listTags(ctx, false)
	if err != nil {
		return nil, err
	}
	loaded := map[string]bool{}
	var ps ollamaPS
	if err := o.do(ctx, http.MethodGet, "/api/ps", nil, &ps); err == nil {
		for _, m := range ps.Models {
			loaded[m.Name] = true
			if m.Model != "" {
				loaded[m.Model] = true
			}
		}
	}
	out := make([]ModelInfo, 0, len(tags))
	for _, t := range tags {
		info := ModelInfo{
			ID:        t.Name,
			Backend:   o.name,
			Quant:     t.Details.QuantizationLevel,
			SizeBytes: t.Size,
			Loaded:    loaded[t.Name],
		}
		if s, err := o.show(ctx, t.Name); err == nil {
			info.ContextLength = s.contextLength()
		}
		out = append(out, info)
	}
	return out, nil
}

func (o *Ollama) Has(ctx context.Context, id string) (bool, error) {
	tags, err := o.listTags(ctx, false)
	if err != nil {
		return false, err
	}
	for _, t := range tags {
		if t.Name == id {
			return true, nil
		}
	}
	return false, nil
}

// OpenChat asks Ollama's own OpenAI-compatible route. Nothing from the
// client's request is copied onto this one: the body is the caller's, and the
// client's Authorization header stops at the hub.
func (o *Ollama) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	return o.client.Do(req)
}

func (o *Ollama) Close() error { return nil }

func (o *Ollama) listTags(ctx context.Context, force bool) ([]ollamaTag, error) {
	o.mu.Lock()
	if !force && len(o.tags) > 0 && time.Since(o.fetched) < ollamaTagsTTL {
		tags := o.tags
		o.mu.Unlock()
		return tags, nil
	}
	o.mu.Unlock()

	var resp ollamaTags
	if err := o.do(ctx, http.MethodGet, "/api/tags", nil, &resp); err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.tags = resp.Models
	o.fetched = time.Now()
	o.mu.Unlock()
	return resp.Models, nil
}

func (o *Ollama) show(ctx context.Context, model string) (ollamaShow, error) {
	o.mu.Lock()
	s, ok := o.shows[model]
	o.mu.Unlock()
	if ok {
		return s, nil
	}
	var resp ollamaShow
	if err := o.do(ctx, http.MethodPost, "/api/show", map[string]string{"model": model}, &resp); err != nil {
		return ollamaShow{}, err
	}
	o.mu.Lock()
	o.shows[model] = resp
	o.mu.Unlock()
	return resp, nil
}

// contextLength finds the architecture's own "<arch>.context_length" answer.
func (s ollamaShow) contextLength() int {
	for key, v := range s.ModelInfo {
		if !strings.HasSuffix(key, ".context_length") {
			continue
		}
		if n, ok := v.(float64); ok {
			return int(n)
		}
	}
	return 0
}

func (o *Ollama) do(ctx context.Context, method, path string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.base+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: %s", method, path, firstLine(resp.StatusCode, data))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

// firstLine keeps a backend's error text from carrying CR/LF or a wall of
// bytes into a log line or an error a caller sees.
func firstLine(status int, body []byte) string {
	s := strings.TrimSpace(string(body))
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	const max = 200
	if len(s) > max {
		s = s[:max] + "…"
	}
	if s == "" {
		s = http.StatusText(status)
	}
	return s
}
