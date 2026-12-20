package backend

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// Prefix wraps a backend so its model ids carry a namespace. A client sees
// "desk:qwen3-14b" and the inner backend still answers to "qwen3-14b": the
// prefix is added when ids are listed and stripped before they are used, in
// one place instead of in every adapter.
func Prefix(b Backend, prefix string) Backend {
	if prefix == "" {
		return b
	}
	p := &prefixed{Backend: b, prefix: prefix}
	// Readiness is exposed only when the inner backend can answer it: a
	// wrapper that always said "not ready" would make every streaming request
	// to a backend that loads lazily look like a cold start.
	if r, ok := b.(Readiness); ok {
		return &prefixedReady{prefixed: p, ready: r}
	}
	return p
}

type prefixed struct {
	Backend
	prefix string
}

// prefixedReady adds Readiness to prefixed only for an inner that has it.
type prefixedReady struct {
	*prefixed
	ready Readiness
}

func (p *prefixedReady) Ready(id string) bool {
	raw, ok := p.strip(id)
	if !ok {
		return false
	}
	return p.ready.Ready(raw)
}

func (p *prefixed) Models(ctx context.Context) ([]ModelInfo, error) {
	list, err := p.Backend.Models(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ModelInfo, len(list))
	for i, m := range list {
		m.ID = p.prefix + m.ID
		out[i] = m
	}
	return out, nil
}

func (p *prefixed) Has(ctx context.Context, id string) (bool, error) {
	raw, ok := p.strip(id)
	if !ok {
		return false, nil
	}
	return p.Backend.Has(ctx, raw)
}

func (p *prefixed) OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error) {
	raw, ok := p.strip(id)
	if !ok {
		return nil, ErrUnknownModel
	}
	return p.Backend.OpenChat(ctx, raw, RenameModel(body, raw))
}

// Budget forwards the inner backend's ceiling, so wrapping a backend for its
// id namespace does not hide what it holds.
func (p *prefixed) Budget() (int, int) {
	if b, ok := p.Backend.(Budgeter); ok {
		return b.Budget()
	}
	return 0, 0
}

// The optional interfaces forward through the namespace: the inner backend is
// handed the id it knows, and a passthrough body is renamed to that id the way
// OpenChat renames a chat body. Without this a prefixed entry would answer 501
// to every one of them.

func (p *prefixed) PostPath(ctx context.Context, id, path string, body []byte) (*http.Response, error) {
	inner, ok := p.Backend.(PathPoster)
	if !ok {
		return nil, ErrUnsupported
	}
	raw, ok := p.strip(id)
	if !ok {
		return nil, ErrUnknownModel
	}
	return inner.PostPath(ctx, raw, path, RenameModel(body, raw))
}

func (p *prefixed) UpstreamBase(id string) (string, bool) {
	inner, ok := p.Backend.(Upstreamer)
	if !ok {
		return "", false
	}
	if id == "" {
		return inner.UpstreamBase("")
	}
	raw, ok := p.strip(id)
	if !ok {
		return "", false
	}
	return inner.UpstreamBase(raw)
}

func (p *prefixed) Unload(id string) error {
	inner, ok := p.Backend.(Unloader)
	if !ok {
		return ErrUnsupported
	}
	raw, ok := p.strip(id)
	if !ok {
		return ErrUnknownModel
	}
	return inner.Unload(raw)
}

func (p *prefixed) Embed(ctx context.Context, id string, body []byte) (*http.Response, error) {
	inner, ok := p.Backend.(Embedder)
	if !ok {
		return nil, ErrUnsupported
	}
	raw, ok := p.strip(id)
	if !ok {
		return nil, ErrUnknownModel
	}
	return inner.Embed(ctx, raw, RenameModel(body, raw))
}

func (p *prefixed) Rerank(ctx context.Context, id string, body []byte) (*http.Response, error) {
	inner, ok := p.Backend.(Ranker)
	if !ok {
		return nil, ErrUnsupported
	}
	raw, ok := p.strip(id)
	if !ok {
		return nil, ErrUnknownModel
	}
	return inner.Rerank(ctx, raw, RenameModel(body, raw))
}

func (p *prefixed) strip(id string) (string, bool) {
	raw, ok := strings.CutPrefix(id, p.prefix)
	return raw, ok && raw != ""
}

// RenameModel sets the "model" field and leaves every other key as it was.
// A backend that validates the field would otherwise be asked for an id it
// has never heard of, and a route's second candidate would be asked for the
// name the client used rather than its own.
func RenameModel(body []byte, id string) []byte {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return body
	}
	raw, err := json.Marshal(id)
	if err != nil {
		return body
	}
	fields["model"] = raw
	out, err := json.Marshal(fields)
	if err != nil {
		return body
	}
	return out
}
