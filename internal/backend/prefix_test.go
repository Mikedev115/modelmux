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

type optionalCall struct {
	id   string
	path string
	body []byte
}

// fullStub implements every optional interface a backend can carry, so a
// wrapper's forwarding can be checked one interface at a time.
type fullStub struct {
	*stubBackend
	embeds, reranks, posts []optionalCall
	unloads, readyIDs      []string
	upstreamIDs            []string
	ready                  bool
	used, total            int
}

func okTestResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("{}")),
	}
}

func (f *fullStub) Embed(_ context.Context, id string, body []byte) (*http.Response, error) {
	f.embeds = append(f.embeds, optionalCall{id: id, body: append([]byte(nil), body...)})
	return okTestResponse(), nil
}

func (f *fullStub) Rerank(_ context.Context, id string, body []byte) (*http.Response, error) {
	f.reranks = append(f.reranks, optionalCall{id: id, body: append([]byte(nil), body...)})
	return okTestResponse(), nil
}

func (f *fullStub) PostPath(_ context.Context, id, path string, body []byte) (*http.Response, error) {
	f.posts = append(f.posts, optionalCall{id: id, path: path, body: append([]byte(nil), body...)})
	return okTestResponse(), nil
}

func (f *fullStub) Unload(id string) error {
	f.unloads = append(f.unloads, id)
	return nil
}

func (f *fullStub) Ready(id string) bool {
	f.readyIDs = append(f.readyIDs, id)
	return f.ready
}

func (f *fullStub) Budget() (int, int) { return f.used, f.total }

func (f *fullStub) UpstreamBase(id string) (string, bool) {
	f.upstreamIDs = append(f.upstreamIDs, id)
	return "http://127.0.0.1:18080", true
}

func TestPrefixForwardsEmbedRerankReadinessAndBudget(t *testing.T) {
	inner := &fullStub{
		stubBackend: &stubBackend{models: []ModelInfo{{ID: "m1"}}},
		ready:       true,
		used:        300,
		total:       1000,
	}
	p := Prefix(inner, "desk:")

	emb, ok := p.(Embedder)
	if !ok {
		t.Fatal("a prefixed backend does not expose Embedder")
	}
	resp, err := emb.Embed(context.Background(), "desk:m1", []byte(`{"model":"desk:m1","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(inner.embeds) != 1 || inner.embeds[0].id != "m1" {
		t.Fatalf("inner embeds = %+v, want one call with the stripped id m1", inner.embeds)
	}
	if !strings.Contains(string(inner.embeds[0].body), `"model":"m1"`) || !strings.Contains(string(inner.embeds[0].body), `"input":"hi"`) {
		t.Fatalf("inner embed body = %s, want the model renamed and the rest kept", inner.embeds[0].body)
	}

	rank, ok := p.(Ranker)
	if !ok {
		t.Fatal("a prefixed backend does not expose Ranker")
	}
	resp, err = rank.Rerank(context.Background(), "desk:m1", []byte(`{"model":"desk:m1","query":"q","documents":["a"]}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(inner.reranks) != 1 || inner.reranks[0].id != "m1" ||
		!strings.Contains(string(inner.reranks[0].body), `"model":"m1"`) ||
		!strings.Contains(string(inner.reranks[0].body), `"query":"q"`) {
		t.Fatalf("inner reranks = %+v, want one call with stripped id and renamed model", inner.reranks)
	}

	rd, ok := p.(Readiness)
	if !ok {
		t.Fatal("a prefixed backend over a Readiness inner does not expose Readiness")
	}
	if !rd.Ready("desk:m1") {
		t.Fatal("Ready(desk:m1) = false, want the inner's true")
	}
	if len(inner.readyIDs) != 1 || inner.readyIDs[0] != "m1" {
		t.Fatalf("inner Ready ids = %q, want the stripped id m1", inner.readyIDs)
	}
	if rd.Ready("m1") {
		t.Fatal("Ready(m1) = true, want false for an unprefixed id")
	}
	if rd.Ready("desk:") {
		t.Fatal("Ready(desk:) = true, want false for an empty stripped id")
	}
	inner.ready = false
	if rd.Ready("desk:m1") {
		t.Fatal("Ready forwarded the inner's false as true")
	}

	bud, ok := p.(Budgeter)
	if !ok {
		t.Fatal("a prefixed backend does not expose Budgeter")
	}
	if used, total := bud.Budget(); used != 300 || total != 1000 {
		t.Fatalf("Budget = %d/%d, want 300/1000 forwarded", used, total)
	}
}

func TestPrefixMissingOptionalsAnswerUnsupportedOrFalse(t *testing.T) {
	plain := Prefix(&stubBackend{}, "desk:")

	if _, ok := plain.(Readiness); ok {
		t.Fatal("a prefixed backend exposes Readiness over an inner that does not implement it")
	}
	emb, ok := plain.(Embedder)
	if !ok {
		t.Fatal("a prefixed backend does not expose Embedder")
	}
	if _, err := emb.Embed(context.Background(), "desk:m1", []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Embed through a non-embedding inner = %v, want ErrUnsupported", err)
	}
	rank, ok := plain.(Ranker)
	if !ok {
		t.Fatal("a prefixed backend does not expose Ranker")
	}
	if _, err := rank.Rerank(context.Background(), "desk:m1", []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Rerank through a non-reranking inner = %v, want ErrUnsupported", err)
	}
	bud, ok := plain.(Budgeter)
	if !ok {
		t.Fatal("a prefixed backend does not expose Budgeter")
	}
	if used, total := bud.Budget(); used != 0 || total != 0 {
		t.Fatalf("Budget = %d/%d, want 0/0 when the inner has none", used, total)
	}
	up, ok := plain.(Upstreamer)
	if !ok {
		t.Fatal("a prefixed backend does not expose Upstreamer")
	}
	if _, ok := up.UpstreamBase("desk:m1"); ok {
		t.Fatal("UpstreamBase = ok through an inner without Upstreamer")
	}
	un, ok := plain.(Unloader)
	if !ok {
		t.Fatal("a prefixed backend does not expose Unloader")
	}
	if err := un.Unload("desk:m1"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Unload through an inner without Unloader = %v, want ErrUnsupported", err)
	}
	post, ok := plain.(PathPoster)
	if !ok {
		t.Fatal("a prefixed backend does not expose PathPoster")
	}
	if _, err := post.PostPath(context.Background(), "desk:m1", "/v1/responses", []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("PostPath through an inner without PathPoster = %v, want ErrUnsupported", err)
	}
}
