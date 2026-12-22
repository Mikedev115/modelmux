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
	// filters is what the configuration declares for a model id; nil means
	// nothing does. hub.Build installs it before the backend serves.
	filters FilterFor

	tags *shelf[ollamaTag]

	mu    sync.Mutex
	shows map[string]ollamaShow
}

// NewOllama fronts the Ollama server at base.
func NewOllama(name, base string) *Ollama {
	o := &Ollama{
		name:   name,
		base:   strings.TrimRight(base, "/"),
		client: &http.Client{Transport: upstreamTransport},
		shows:  map[string]ollamaShow{},
	}
	o.tags = &shelf[ollamaTag]{ttl: ollamaTagsTTL, fetch: o.fetchTags}
	return o
}

func (o *Ollama) Name() string { return o.name }

// FilterFor answers what the configuration declares for one model id: the body
// paths to strip, the paths to set, the name to write into the body, and
// whether an entry names the id at all. Ollama's model list belongs to the
// server, not to hub.json, so this package cannot look the entry up itself;
// internal/hub builds the answer from the file and installs it, which keeps
// this package from importing the configuration type for it.
type FilterFor func(id string) (strip []string, set map[string]json.RawMessage, useName string, ok bool)

// SetFilters installs the per-model body rewrite. It is set once, by
// hub.Build, before the backend is handed to the server.
func (o *Ollama) SetFilters(f FilterFor) { o.filters = f }

type ollamaTag struct {
	Name    string `json:"name"`
	Digest  string `json:"digest"`
	Size    int64  `json:"size"`
	Details struct {
		QuantizationLevel string `json:"quantization_level"`
	} `json:"details"`
	// Capabilities arrived in newer Ollama servers; absent means the model
	// list predates them and chat is the safe reading.
	Capabilities []string `json:"capabilities"`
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
	tags, err := o.tags.get(ctx)
	if err != nil {
		return nil, err
	}
	// What is loaded and how long each context is are extras: a server that has
	// gone quiet since it listed its models must not hold the list back.
	ctx, cancel := context.WithTimeout(ctx, shelfPatience)
	defer cancel()
	if o.tags.isDown() {
		cancel()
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
			ID:           t.Name,
			Backend:      o.name,
			Digest:       t.Digest,
			Quant:        t.Details.QuantizationLevel,
			SizeBytes:    t.Size,
			Loaded:       loaded[t.Name],
			Capabilities: ollamaCapabilities(t.Capabilities),
		}
		if s, err := o.show(ctx, t.Name); err == nil {
			info.ContextLength = s.contextLength()
		}
		out = append(out, info)
	}
	return out, nil
}

func (o *Ollama) Has(ctx context.Context, id string) (bool, error) {
	tags, err := o.tags.get(ctx)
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
	body, err := o.rewriteBody(id, body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	return o.client.Do(req)
}

// PostPath forwards a path this hub does not translate to Ollama itself. The
// body is rewritten the way a chat body is, because what an id declares —
// its filters and use_model_name — rides on the id, not on the route.
func (o *Ollama) PostPath(ctx context.Context, id, path string, body []byte) (*http.Response, error) {
	body, err := o.rewriteBody(id, body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama %q: %w", o.name, err)
	}
	return resp, nil
}

// UpstreamBase answers for any id: one Ollama server serves every model it
// holds, so there is no per-model address to choose.
func (o *Ollama) UpstreamBase(string) (string, bool) { return o.base, true }

func (o *Ollama) Close() error { return nil }

// rewriteBody applies what the configuration declares for id, in the order
// docs/agents.md gives: strip, set, then the name. An id no entry names, or
// one that declares none of the three, is sent exactly as the client wrote it.
func (o *Ollama) rewriteBody(id string, body []byte) ([]byte, error) {
	if o.filters == nil {
		return body, nil
	}
	strip, set, useName, ok := o.filters(id)
	if !ok || (len(strip) == 0 && len(set) == 0 && useName == "") {
		return body, nil
	}
	out, err := ApplyRequestFilters(body, strip, set)
	if err != nil {
		return nil, fmt.Errorf("ollama %q: %w", o.name, err)
	}
	if useName != "" {
		return SetModelName(out, useName)
	}
	return out, nil
}

// ollamaCapabilities maps Ollama's vocabulary onto ours. "vision" implies
// chat: that model answers a chat request that carries an image.
func ollamaCapabilities(caps []string) []string {
	if len(caps) == 0 {
		// An Ollama older than the capabilities field served chat models
		// only, so chat is what a model without the field has always meant.
		return []string{CapChat}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(caps))
	add := func(c string) {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, c := range caps {
		switch c {
		case "completion":
			add(CapChat)
		case "embedding":
			add(CapEmbedding)
		case "vision":
			add(CapChat)
			add(CapVision)
		}
	}
	if len(out) == 0 {
		return []string{CapChat}
	}
	return out
}

// Embed maps the OpenAI embeddings shape onto Ollama's /api/embed. Ollama
// answers one vector per input in the order it received them, which is the
// index OpenAI's shape asks for.
func (o *Ollama) Embed(ctx context.Context, id string, body []byte) (*http.Response, error) {
	var req struct {
		Input      json.RawMessage `json:"input"`
		Dimensions int             `json:"dimensions"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return errorResponse(http.StatusBadRequest, "embeddings: request body is not JSON"), nil
	}
	if len(req.Input) == 0 {
		return errorResponse(http.StatusBadRequest, "embeddings: input is missing"), nil
	}
	payload := map[string]any{"model": id, "input": req.Input}
	if req.Dimensions > 0 {
		payload["dimensions"] = req.Dimensions
	}
	// The filters run on the payload this adapter builds rather than on the
	// client's body: /api/embed takes input and dimensions, so a path naming
	// another field has nothing to act on in the original.
	sent, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("ollama %q: embeddings payload: %w", o.name, err)
	}
	sent, err = o.rewriteBody(id, sent)
	if err != nil {
		return nil, err
	}
	resp, err := o.postBody(ctx, "/api/embed", sent)
	if err != nil {
		return nil, fmt.Errorf("ollama %q: %w", o.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return errorResponse(resp.StatusCode, firstLine(resp.StatusCode, raw)), nil
	}
	var out struct {
		Embeddings      [][]float32 `json:"embeddings"`
		PromptEvalCount int         `json:"prompt_eval_count"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&out); err != nil {
		return nil, fmt.Errorf("ollama %q: embeddings answer: %w", o.name, err)
	}
	data := make([]map[string]any, 0, len(out.Embeddings))
	for i, vec := range out.Embeddings {
		data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": vec})
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"object": "list",
		"model":  id,
		"data":   data,
		"usage":  map[string]int{"prompt_tokens": out.PromptEvalCount, "total_tokens": out.PromptEvalCount},
	}), nil
}

// post sends one JSON payload and hands the response back unread, so a caller
// that translates the answer can tell a refusal from a transport failure.
func (o *Ollama) post(ctx context.Context, path string, payload any) (*http.Response, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return o.postBody(ctx, path, b)
}

// postBody is post for a body already marshalled, which is what a body a
// filter rewrote is.
func (o *Ollama) postBody(ctx context.Context, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return o.client.Do(req)
}

func (o *Ollama) fetchTags(ctx context.Context) ([]ollamaTag, error) {
	var resp ollamaTags
	if err := o.do(ctx, http.MethodGet, "/api/tags", nil, &resp); err != nil {
		return nil, err
	}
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
