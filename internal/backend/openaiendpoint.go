package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// What one OpenAI-compatible server may answer with for its model list, and
// what the hub repeats from it. A server that streams forever must not hold
// the hub, and an id, count or context length is the server's word, not ours.
const (
	maxOpenAIModels  = 500
	maxOpenAIContext = 4_000_000
	maxOpenAIFacts   = 8 << 20
)

// OpenAIEndpoint is a server that speaks the OpenAI API and is already
// running: Magnitude, LM Studio, vLLM, or an OpenAI-compatible cloud endpoint.
// The hub never starts, stops or unloads it; it reads GET {base}/models and
// forwards chat and pass-through requests to the configured API root.
//
// The model list is cached for a few seconds: resolution asks every backend
// on every request, and a round trip per candidate would be paid by the
// client on the hot path.
type OpenAIEndpoint struct {
	name     string
	base     string
	token    string
	declared []string

	client *http.Client
	ttl    time.Duration

	mu      sync.Mutex
	cached  []ModelInfo
	fetched time.Time
}

// SetModels pins this endpoint to a declared list of model ids instead of
// polling GET {base}/models, for custom gateways whose /models shelf is empty
// or filtered to a subset the operator picked.
func (o *OpenAIEndpoint) SetModels(models []string) {
	o.mu.Lock()
	o.declared = append([]string(nil), models...)
	o.cached = nil
	o.mu.Unlock()
}

// NewOpenAIEndpoint builds the client for one OpenAI-compatible server.
// baseURL is the API root including the version (".../v1"); token is the
// bearer sent when non-empty.
func NewOpenAIEndpoint(name, baseURL, token string) *OpenAIEndpoint {
	return &OpenAIEndpoint{
		name:   name,
		base:   strings.TrimRight(baseURL, "/"),
		token:  token,
		client: &http.Client{},
		ttl:    5 * time.Second,
	}
}

func (o *OpenAIEndpoint) Name() string { return o.name }

func (o *OpenAIEndpoint) Models(ctx context.Context) ([]ModelInfo, error) { return o.list(ctx) }

func (o *OpenAIEndpoint) Has(ctx context.Context, id string) (bool, error) {
	list, err := o.list(ctx)
	if err != nil {
		return false, err
	}
	for _, m := range list {
		if m.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// OpenChat forwards the body exactly as it arrived; an OpenAI-compatible
// server already speaks the hub's shape.
func (o *OpenAIEndpoint) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	o.authorize(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai %q: %w", o.name, err)
	}
	return resp, nil
}

// PostPath forwards a hub /v1 route to the server's matching route, dropping
// the hub's /v1 version segment because the configured base already ends in
// it: "/v1/responses" becomes base+"/responses". Any other path is refused
// rather than guessed at.
func (o *OpenAIEndpoint) PostPath(ctx context.Context, id, path string, body []byte) (*http.Response, error) {
	rest, ok := strings.CutPrefix(path, "/v1/")
	if !ok || rest == "" {
		return nil, fmt.Errorf("openai %q: path %q is not under /v1/", o.name, path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/"+rest, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	o.authorize(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai %q: %w", o.name, err)
	}
	return resp, nil
}

func (o *OpenAIEndpoint) Close() error { return nil }

func (o *OpenAIEndpoint) authorize(req *http.Request) {
	if o.token != "" {
		req.Header.Set("Authorization", "Bearer "+o.token)
	}
}

func (o *OpenAIEndpoint) list(ctx context.Context) ([]ModelInfo, error) {
	o.mu.Lock()
	if len(o.declared) > 0 {
		out := make([]ModelInfo, 0, len(o.declared))
		for _, id := range o.declared {
			out = append(out, ModelInfo{
				ID:           id,
				Backend:      o.name,
				Capabilities: []string{CapChat},
			})
		}
		o.mu.Unlock()
		return out, nil
	}
	if o.cached != nil && time.Since(o.fetched) < o.ttl {
		out := append([]ModelInfo(nil), o.cached...)
		o.mu.Unlock()
		return out, nil
	}
	o.mu.Unlock()

	list, err := o.fetchModels(ctx)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.cached, o.fetched = list, time.Now()
	out := append([]ModelInfo(nil), list...)
	o.mu.Unlock()
	return out, nil
}

func (o *OpenAIEndpoint) fetchModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+"/models", nil)
	if err != nil {
		return nil, err
	}
	o.authorize(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai %q: %w", o.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai %q: models answered %s", o.name, resp.Status)
	}
	var out struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxOpenAIFacts)).Decode(&out); err != nil {
		return nil, fmt.Errorf("openai %q: %w", o.name, err)
	}
	list := make([]ModelInfo, 0, len(out.Data))
	var skipped int
	for _, m := range out.Data {
		if len(list) >= maxOpenAIModels {
			break
		}
		if !config.ValidModelID(m.ID) {
			skipped++
			continue
		}
		list = append(list, ModelInfo{
			ID:            m.ID,
			Backend:       o.name,
			ContextLength: clamp(m.ContextLength, 0, maxOpenAIContext),
			Capabilities:  []string{CapChat},
		})
	}
	if skipped > 0 {
		slog.Warn("openai listed ids that are not model ids; skipped", "backend", o.name, "count", skipped)
	}
	return list, nil
}
