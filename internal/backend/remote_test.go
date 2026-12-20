package backend

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRemoteForwardsOptionalInterfaces(t *testing.T) {
	inner := &fullStub{
		stubBackend: &stubBackend{models: []ModelInfo{{ID: "m1"}}},
		ready:       true,
		used:        300,
		total:       1000,
	}
	r := Remote(inner)
	if !IsRemote(r) {
		t.Fatal("Remote(...) does not report IsRemote")
	}
	if !r.(interface{ IsRemote() bool }).IsRemote() {
		t.Fatal("the wrapper's own IsRemote() is false")
	}

	emb, ok := r.(Embedder)
	if !ok {
		t.Fatal("a remote wrapper does not expose Embedder")
	}
	body := []byte(`{"model":"m1","input":"hi"}`)
	resp, err := emb.Embed(context.Background(), "m1", body)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(inner.embeds) != 1 || inner.embeds[0].id != "m1" || string(inner.embeds[0].body) != string(body) {
		t.Fatalf("inner embeds = %+v, want the id and body forwarded untouched", inner.embeds)
	}

	rank, ok := r.(Ranker)
	if !ok {
		t.Fatal("a remote wrapper does not expose Ranker")
	}
	rankBody := []byte(`{"model":"m1","query":"q","documents":["a"]}`)
	resp, err = rank.Rerank(context.Background(), "m1", rankBody)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(inner.reranks) != 1 || inner.reranks[0].id != "m1" || string(inner.reranks[0].body) != string(rankBody) {
		t.Fatalf("inner reranks = %+v, want untouched", inner.reranks)
	}

	rd, ok := r.(Readiness)
	if !ok {
		t.Fatal("a remote wrapper over a Readiness inner does not expose Readiness")
	}
	if !rd.Ready("m1") {
		t.Fatal("Ready(m1) = false, want the inner's true")
	}
	if len(inner.readyIDs) != 1 || inner.readyIDs[0] != "m1" {
		t.Fatalf("inner Ready ids = %q, want m1", inner.readyIDs)
	}
	inner.ready = false
	if rd.Ready("m1") {
		t.Fatal("Ready forwarded the inner's false as true")
	}

	bud, ok := r.(Budgeter)
	if !ok {
		t.Fatal("a remote wrapper does not expose Budgeter")
	}
	if used, total := bud.Budget(); used != 300 || total != 1000 {
		t.Fatalf("Budget = %d/%d, want 300/1000 forwarded", used, total)
	}

	post, ok := r.(PathPoster)
	if !ok {
		t.Fatal("a remote wrapper does not expose PathPoster")
	}
	postBody := []byte(`{"model":"m1","input":"hi"}`)
	resp, err = post.PostPath(context.Background(), "m1", "/v1/responses", postBody)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(inner.posts) != 1 || inner.posts[0].id != "m1" || inner.posts[0].path != "/v1/responses" || string(inner.posts[0].body) != string(postBody) {
		t.Fatalf("inner posts = %+v, want id/path/body untouched", inner.posts)
	}

	up, ok := r.(Upstreamer)
	if !ok {
		t.Fatal("a remote wrapper does not expose Upstreamer")
	}
	if base, ok := up.UpstreamBase("m1"); !ok || base != "http://127.0.0.1:18080" || len(inner.upstreamIDs) != 1 || inner.upstreamIDs[0] != "m1" {
		t.Fatalf("UpstreamBase = %q, %v with inner ids %q, want forwarded", base, ok, inner.upstreamIDs)
	}

	un, ok := r.(Unloader)
	if !ok {
		t.Fatal("a remote wrapper does not expose Unloader")
	}
	if err := un.Unload("m1"); err != nil || len(inner.unloads) != 1 || inner.unloads[0] != "m1" {
		t.Fatalf("Unload = %v with inner ids %q, want m1 forwarded", err, inner.unloads)
	}
}

func TestRemoteMissingOptionalsAnswerUnsupportedOrFalse(t *testing.T) {
	plain := Remote(&stubBackend{})

	if _, ok := plain.(Readiness); ok {
		t.Fatal("a remote wrapper exposes Readiness over an inner that does not implement it")
	}
	emb, ok := plain.(Embedder)
	if !ok {
		t.Fatal("a remote wrapper does not expose Embedder")
	}
	if _, err := emb.Embed(context.Background(), "m1", []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Embed through a non-embedding inner = %v, want ErrUnsupported", err)
	}
	rank, ok := plain.(Ranker)
	if !ok {
		t.Fatal("a remote wrapper does not expose Ranker")
	}
	if _, err := rank.Rerank(context.Background(), "m1", []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Rerank through a non-reranking inner = %v, want ErrUnsupported", err)
	}
	bud, ok := plain.(Budgeter)
	if !ok {
		t.Fatal("a remote wrapper does not expose Budgeter")
	}
	if used, total := bud.Budget(); used != 0 || total != 0 {
		t.Fatalf("Budget = %d/%d, want 0/0 when the inner has none", used, total)
	}
	post, ok := plain.(PathPoster)
	if !ok {
		t.Fatal("a remote wrapper does not expose PathPoster")
	}
	if _, err := post.PostPath(context.Background(), "m1", "/v1/responses", []byte(`{}`)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("PostPath through an inner without PathPoster = %v, want ErrUnsupported", err)
	}
	up, ok := plain.(Upstreamer)
	if !ok {
		t.Fatal("a remote wrapper does not expose Upstreamer")
	}
	if _, ok := up.UpstreamBase("m1"); ok {
		t.Fatal("UpstreamBase = ok through an inner without Upstreamer")
	}
	un, ok := plain.(Unloader)
	if !ok {
		t.Fatal("a remote wrapper does not expose Unloader")
	}
	if err := un.Unload("m1"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Unload through an inner without Unloader = %v, want ErrUnsupported", err)
	}
}

func TestWrappersReadinessBothOrders(t *testing.T) {
	inner := &fullStub{
		stubBackend: &stubBackend{models: []ModelInfo{{ID: "m1"}}},
		ready:       true,
		used:        300,
		total:       1000,
	}
	orders := []struct {
		name string
		b    Backend
	}{
		{"Remote(Prefix)", Remote(Prefix(inner, "desk:"))},
		{"Prefix(Remote)", Prefix(Remote(inner), "desk:")},
	}
	for _, tc := range orders {
		t.Run(tc.name, func(t *testing.T) {
			rd, ok := tc.b.(Readiness)
			if !ok {
				t.Fatalf("%s does not expose Readiness over a readiness-aware inner", tc.name)
			}
			inner.ready = true
			inner.readyIDs = nil
			if !rd.Ready("desk:m1") {
				t.Fatalf("%s Ready(desk:m1) = false, want true", tc.name)
			}
			if len(inner.readyIDs) != 1 || inner.readyIDs[0] != "m1" {
				t.Fatalf("%s: inner Ready saw %q, want the stripped id m1", tc.name, inner.readyIDs)
			}
			if rd.Ready("m1") {
				t.Fatalf("%s Ready(m1) = true, want false for an unprefixed id", tc.name)
			}

			emb, ok := tc.b.(Embedder)
			if !ok {
				t.Fatalf("%s does not expose Embedder", tc.name)
			}
			inner.embeds = nil
			resp, err := emb.Embed(context.Background(), "desk:m1", []byte(`{"model":"desk:m1","input":"hi"}`))
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if len(inner.embeds) != 1 || inner.embeds[0].id != "m1" || !strings.Contains(string(inner.embeds[0].body), `"model":"m1"`) {
				t.Fatalf("%s: inner embeds = %+v, want stripped id and renamed body", tc.name, inner.embeds)
			}

			un, ok := tc.b.(Unloader)
			if !ok {
				t.Fatalf("%s does not expose Unloader", tc.name)
			}
			inner.unloads = nil
			if err := un.Unload("desk:m1"); err != nil || len(inner.unloads) != 1 || inner.unloads[0] != "m1" {
				t.Fatalf("%s Unload = %v, inner saw %q, want m1", tc.name, err, inner.unloads)
			}
		})
	}

	for _, b := range []Backend{
		Remote(Prefix(&stubBackend{}, "desk:")),
		Prefix(Remote(&stubBackend{}), "desk:"),
	} {
		if _, ok := b.(Readiness); ok {
			t.Fatal("a wrapper exposes Readiness over an inner that does not implement it")
		}
	}
	if got := Remote(Prefix(&stubBackend{}, "")); got == nil {
		t.Fatal("Remote(Prefix(b, \"\")) returned nil")
	}
}
