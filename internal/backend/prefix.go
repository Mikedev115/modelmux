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
	return &prefixed{Backend: b, prefix: prefix}
}

type prefixed struct {
	Backend
	prefix string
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
