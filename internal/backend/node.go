package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// maxNodeFacts bounds what one node may answer with; a state page is a few
// kilobytes, and a node that streams forever must not hold the hub.
const maxNodeFacts = 8 << 20

// A node is another machine and its answer is data from outside: what it says
// about an id, a size or a context length is checked before this hub repeats
// it to a client or a page.
const (
	maxNodeModels  = 500
	maxNodeContext = 4_000_000
	maxNodeBytes   = 1 << 40
)

// Node is another modelmux on the network. The hub reaches it over the same
// routes it serves — /v1 for chat, /hub/v1/state for the facts a router wants
// before it routes — so a second machine needs no second protocol.
//
// The model list is cached for a few seconds: resolution asks every backend
// on every request, and a round trip per candidate would be paid by the
// client on the hot path.
type Node struct {
	name  string
	base  string
	token string

	client *http.Client
	ttl    time.Duration

	mu      sync.Mutex
	cached  []ModelInfo
	fetched time.Time
}

// NewNode builds the client for one node. token is the bearer sent to both
// routes; an empty token means the node asks for none.
func NewNode(name, baseURL, token string) *Node {
	return &Node{
		name:   name,
		base:   baseURL,
		token:  token,
		client: &http.Client{},
		ttl:    5 * time.Second,
	}
}

func (n *Node) Name() string { return n.name }

func (n *Node) Models(ctx context.Context) ([]ModelInfo, error) { return n.list(ctx) }

func (n *Node) Has(ctx context.Context, id string) (bool, error) {
	list, err := n.list(ctx)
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

func (n *Node) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	n.authorize(req)
	resp, err := n.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", n.name, err)
	}
	return resp, nil
}

func (n *Node) Close() error { return nil }

func (n *Node) authorize(req *http.Request) {
	if n.token != "" {
		req.Header.Set("Authorization", "Bearer "+n.token)
	}
}

func (n *Node) list(ctx context.Context) ([]ModelInfo, error) {
	n.mu.Lock()
	if n.cached != nil && time.Since(n.fetched) < n.ttl {
		out := append([]ModelInfo(nil), n.cached...)
		n.mu.Unlock()
		return out, nil
	}
	n.mu.Unlock()

	list, err := n.state(ctx)
	if err != nil {
		// A node older than the state route still lists its models the
		// OpenAI way; the facts beyond the id are simply missing.
		list, err = n.models(ctx)
		if err != nil {
			return nil, err
		}
	}
	n.mu.Lock()
	n.cached, n.fetched = list, time.Now()
	n.mu.Unlock()
	return list, nil
}

func (n *Node) state(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.base+"/hub/v1/state", nil)
	if err != nil {
		return nil, err
	}
	n.authorize(req)
	resp, err := n.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", n.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node %q: state answered %s", n.name, resp.Status)
	}
	var out struct {
		Models []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
			Quant         string `json:"quant"`
			SizeBytes     int64  `json:"size_bytes"`
			Loaded        bool   `json:"loaded"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxNodeFacts)).Decode(&out); err != nil {
		return nil, fmt.Errorf("node %q: %w", n.name, err)
	}
	list := make([]ModelInfo, 0, len(out.Models))
	var skipped int
	for _, m := range out.Models {
		if len(list) >= maxNodeModels {
			break
		}
		if !config.ValidModelID(m.ID) {
			skipped++
			continue
		}
		list = append(list, ModelInfo{
			ID:            m.ID,
			Backend:       n.name,
			ContextLength: clamp(m.ContextLength, 0, maxNodeContext),
			Quant:         clampString(m.Quant, 24),
			SizeBytes:     clamp64(m.SizeBytes, 0, maxNodeBytes),
			Loaded:        m.Loaded,
		})
	}
	if skipped > 0 {
		slog.Warn("node listed ids that are not model ids; skipped", "node", n.name, "count", skipped)
	}
	return list, nil
}

func (n *Node) models(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.base+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	n.authorize(req)
	resp, err := n.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", n.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("node %q: models answered %s", n.name, resp.Status)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxNodeFacts)).Decode(&out); err != nil {
		return nil, fmt.Errorf("node %q: %w", n.name, err)
	}
	list := make([]ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		if len(list) >= maxNodeModels {
			break
		}
		if !config.ValidModelID(m.ID) {
			continue
		}
		list = append(list, ModelInfo{ID: m.ID, Backend: n.name})
	}
	return list, nil
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clamp64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampString(v string, max int) string {
	if len(v) > max {
		return v[:max]
	}
	return v
}
