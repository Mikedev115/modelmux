package backend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type stubBackend struct {
	models  []ModelInfo
	gotID   string
	gotBody []byte
}

func (s *stubBackend) Name() string { return "stub" }

func (s *stubBackend) Models(context.Context) ([]ModelInfo, error) { return s.models, nil }

func (s *stubBackend) Has(_ context.Context, id string) (bool, error) {
	for _, m := range s.models {
		if m.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (s *stubBackend) OpenChat(_ context.Context, id string, body []byte) (*http.Response, error) {
	s.gotID, s.gotBody = id, body
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("{}")),
		Header:     http.Header{},
	}, nil
}

func (s *stubBackend) Close() error { return nil }

func TestPrefixAddsAndStripsModelIDs(t *testing.T) {
	inner := &stubBackend{models: []ModelInfo{{ID: "m1", Backend: "stub"}}}
	p := Prefix(inner, "desk:")

	list, err := p.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "desk:m1" {
		t.Fatalf("models = %+v, want desk:m1", list)
	}
	if ok, _ := p.Has(context.Background(), "desk:m1"); !ok {
		t.Fatal("the prefixed id should be served")
	}
	if ok, _ := p.Has(context.Background(), "m1"); ok {
		t.Fatal("the bare id belongs to no prefixed backend")
	}
	if ok, _ := p.Has(context.Background(), "desk:"); ok {
		t.Fatal("an empty model id is not a model")
	}

	body := []byte(`{"model":"desk:m1","messages":[{"role":"user","content":"hi"}]}`)
	if _, err := p.OpenChat(context.Background(), "desk:m1", body); err != nil {
		t.Fatal(err)
	}
	if inner.gotID != "m1" {
		t.Fatalf("inner id = %q, want m1", inner.gotID)
	}
	if !strings.Contains(string(inner.gotBody), `"model":"m1"`) || !strings.Contains(string(inner.gotBody), `"content":"hi"`) {
		t.Fatalf("inner body = %s, want the model renamed and everything else kept", inner.gotBody)
	}
}

func TestPrefixIsIdentityWhenEmpty(t *testing.T) {
	inner := &stubBackend{}
	if got := Prefix(inner, ""); got != Backend(inner) {
		t.Fatal("an empty prefix must leave the backend unwrapped")
	}
}

// forwardStub implements the optional interfaces the namespace has to carry
// through, recording the id it was handed.
type forwardStub struct {
	*stubBackend
	postID, postPath string
	postBody         []byte
	unloaded         string
}

func (f *forwardStub) PostPath(_ context.Context, id, path string, body []byte) (*http.Response, error) {
	f.postID, f.postPath, f.postBody = id, path, body
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

func (f *forwardStub) UpstreamBase(string) (string, bool) { return "http://127.0.0.1:18080", true }

func (f *forwardStub) Unload(id string) error {
	f.unloaded = id
	return nil
}

// A prefix names ids a client sees, so the optional interfaces are handed the
// inner id and a passthrough body is renamed to it. Wrapping must not make a
// backend look able to do what the inner one cannot.
func TestPrefixForwardsPassthroughAndUnload(t *testing.T) {
	inner := &forwardStub{stubBackend: &stubBackend{models: []ModelInfo{{ID: "m1"}}}}
	p := Prefix(inner, "desk:")

	resp, err := p.(PathPoster).PostPath(context.Background(), "desk:m1", "/v1/responses", []byte(`{"model":"desk:m1"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if inner.postID != "m1" || inner.postPath != "/v1/responses" {
		t.Fatalf("inner saw id %q path %q, want m1 /v1/responses", inner.postID, inner.postPath)
	}
	if !strings.Contains(string(inner.postBody), `"model":"m1"`) {
		t.Fatalf("inner body = %s, want the bare id", inner.postBody)
	}
	if err := p.(Unloader).Unload("desk:m1"); err != nil || inner.unloaded != "m1" {
		t.Fatalf("unload = %v, inner saw %q", err, inner.unloaded)
	}
	if base, ok := p.(Upstreamer).UpstreamBase("desk:m1"); !ok || base != "http://127.0.0.1:18080" {
		t.Fatalf("UpstreamBase = %q, %v", base, ok)
	}

	plain := Prefix(&stubBackend{}, "desk:")
	if err := plain.(Unloader).Unload("desk:m1"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unload through a backend that cannot = %v, want ErrUnsupported", err)
	}
}
