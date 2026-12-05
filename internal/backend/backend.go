// Package backend is one kind of model server the hub fronts: an Ollama
// server that is already running, or llama-server processes the hub starts
// and stops itself.
package backend

import (
	"context"
	"errors"
	"net/http"
)

// ErrUnknownModel means no backend serves the requested id.
var ErrUnknownModel = errors.New("unknown model")

// ModelInfo is what a backend knows about one model, with no path and no
// secret in it: /v1/models and /hub/v1/state are built from this shape.
type ModelInfo struct {
	ID            string `json:"id"`
	Backend       string `json:"backend"`
	ContextLength int    `json:"context_length,omitempty"`
	Quant         string `json:"quant,omitempty"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	Loaded        bool   `json:"loaded"`
}

// Backend serves chat completions for the ids it reports.
type Backend interface {
	Name() string
	Models(ctx context.Context) ([]ModelInfo, error)
	// Has reports whether id is served here. The error is set when the
	// backend itself could not answer, so the caller can tell "no such
	// model" from "server is down".
	Has(ctx context.Context, id string) (bool, error)
	OpenChat(ctx context.Context, id string, body []byte) (*http.Response, error)
	Close() error
}
