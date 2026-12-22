// Package backend is one kind of model server the hub fronts: an Ollama
// server that is already running, or llama-server processes the hub starts
// and stops itself.
package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// ErrUnknownModel means no backend serves the requested id.
var ErrUnknownModel = errors.New("unknown model")

// ErrNoBudget means starting this model would exceed the memory the backend
// may hold, or everything holding memory is busy. The request is refused
// instead of starting a process the machine cannot fit.
var ErrNoBudget = errors.New("memory budget exceeded")

// ModelInfo is what a backend knows about one model, with no path and no
// secret in it: /v1/models and /hub/v1/state are built from this shape.
type ModelInfo struct {
	ID            string `json:"id"`
	Backend       string `json:"backend"`
	ContextLength int    `json:"context_length,omitempty"`
	Quant         string `json:"quant,omitempty"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	// Digest is what a client shows as the model's version id. Ollama and a
	// node have one; a backend with no stored digest leaves it empty.
	Digest string `json:"digest,omitempty"`
	Loaded bool   `json:"loaded"`
	// Capabilities says what a model answers, so a client or the page can
	// pick a chat model without sending a request and reading the refusal.
	// An empty list means the backend did not say.
	Capabilities []string `json:"capabilities,omitempty"`
	// Status is set while a model is on its way in or out, or after a start
	// that failed. Only a backend that runs its own processes knows it.
	Status *ModelStatus `json:"status,omitempty"`
}

// Capabilities a model may report. "vision" rides along with "chat": a
// vision model answers chat requests that carry images.
const (
	CapChat      = "chat"
	CapEmbedding = "embedding"
	CapRerank    = "rerank"
	CapVision    = "vision"
)

// ErrUnsupported means an adapter cannot carry part of a request — tool
// calls, image parts — without changing what it means. The hub answers 400
// instead of sending on a request whose answer would be to a different
// question.
var ErrUnsupported = errors.New("unsupported request")

// maxResponseBytes bounds what an adapter reads from a provider before it has
// to say the answer is too large.
const maxResponseBytes = 32 << 20

// Budgeter is a backend holding a declared memory ceiling. The state route
// reports it so the owner can see what is resident before asking for another
// model.
type Budgeter interface {
	Budget() (usedMB, totalMB int)
}

// Embedder serves /v1/embeddings. A backend that does not implement it is
// answered with 501 rather than a translated guess.
type Embedder interface {
	Embed(ctx context.Context, id string, body []byte) (*http.Response, error)
}

// Ranker serves /v1/rerank in the shape llama.cpp answers: a Jina request
// (model, query, documents, top_n) and a Jina answer (results of index and
// relevance_score). A server with another answer, such as SGLang's bare array,
// is translated in its adapter: two shapes on one route make every client guess.
type Ranker interface {
	Rerank(ctx context.Context, id string, body []byte) (*http.Response, error)
}

// PathPoster forwards one path to a backend without translating the request or
// the answer. It exists for the endpoints the hub passes through untouched —
// /v1/responses today — because a shape the hub does not speak is better
// relayed than guessed at. A backend that does not implement it is answered
// 501 rather than with a translation nobody asked for.
type PathPoster interface {
	// PostPath POSTs body to path and hands the answer back unread. path is a
	// route the hub chose, never one a client supplied.
	PostPath(ctx context.Context, id, path string, body []byte) (*http.Response, error)
}

// Upstreamer is a backend that knows the address of the server behind it, for
// the raw debugging proxy. id names the model whose server is wanted; a
// backend with a single base URL ignores it. The second result is false when
// there is no such address (a cloud provider) or the id is not one of its own.
//
// UpstreamBase reads configuration and process state only: it must never start
// or wake a model, because the proxy exists to look at a server as it is.
type Upstreamer interface {
	UpstreamBase(id string) (string, bool)
}

// Unloader stops one model's process on purpose, freeing what it holds now
// instead of at the idle timeout. ErrUnknownModel is the answer when this
// backend has no loaded process for the id.
type Unloader interface {
	Unload(id string) error
}

// errorResponse is a backend's refusal in the hub's own error shape, so a
// caller reads one object whichever layer said no.
func errorResponse(status int, message string) *http.Response {
	body, _ := json.Marshal(map[string]any{"error": map[string]any{
		"message": message,
		"type":    "api_error",
		"code":    nil,
	}})
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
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
