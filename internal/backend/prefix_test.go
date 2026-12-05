package backend

import (
	"context"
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
