package backend

import (
	"context"
	"net/http"
)

// Remote marks a backend that does not live on this machine: another modelmux
// on the network, or an API behind a key. A request sent to it leaves this
// computer, so a key limited to local models must not reach it.
//
// It is a wrapper rather than a method on Backend because most backends are
// local and should not have to say so.
func Remote(b Backend) Backend {
	r := remote{b}
	// Readiness rides only when the inner backend can answer it: a wrapper
	// always returning false would make every streaming request to a lazily
	// loading backend emit the loading signal.
	if rd, ok := b.(Readiness); ok {
		return &remoteReady{remote: r, ready: rd}
	}
	return r
}

type remote struct{ Backend }

// remoteReady adds Readiness to remote only for an inner that has it.
type remoteReady struct {
	remote
	ready Readiness
}

func (r *remoteReady) Ready(id string) bool { return r.ready.Ready(id) }

func (remote) IsRemote() bool { return true }

// Budget forwards the inner backend's ceiling through the marker.
func (r remote) Budget() (int, int) {
	if b, ok := r.Backend.(Budgeter); ok {
		return b.Budget()
	}
	return 0, 0
}

// The optional interfaces forward through the marker, so marking a backend as
// remote does not cost it what it can do. One it cannot do answers
// ErrUnsupported / false, which is what the hub reports as 501 either way.

func (r remote) PostPath(ctx context.Context, id, path string, body []byte) (*http.Response, error) {
	b, ok := r.Backend.(PathPoster)
	if !ok {
		return nil, ErrUnsupported
	}
	return b.PostPath(ctx, id, path, body)
}

func (r remote) UpstreamBase(id string) (string, bool) {
	b, ok := r.Backend.(Upstreamer)
	if !ok {
		return "", false
	}
	return b.UpstreamBase(id)
}

func (r remote) Unload(id string) error {
	b, ok := r.Backend.(Unloader)
	if !ok {
		return ErrUnsupported
	}
	return b.Unload(id)
}

func (r remote) Embed(ctx context.Context, id string, body []byte) (*http.Response, error) {
	b, ok := r.Backend.(Embedder)
	if !ok {
		return nil, ErrUnsupported
	}
	return b.Embed(ctx, id, body)
}

func (r remote) Rerank(ctx context.Context, id string, body []byte) (*http.Response, error) {
	b, ok := r.Backend.(Ranker)
	if !ok {
		return nil, ErrUnsupported
	}
	return b.Rerank(ctx, id, body)
}

// IsRemote reports whether a request to b leaves this machine.
func IsRemote(b Backend) bool {
	r, ok := b.(interface{ IsRemote() bool })
	return ok && r.IsRemote()
}
