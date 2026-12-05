package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestNodeListsChatsAndCaches(t *testing.T) {
	var stateHits atomic.Int32
	var gotAuth, gotModel string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hub/v1/state":
			stateHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"machine":{"hostname":"node1"},"models":[{"id":"qwen3-4b","backend":"gpu","context_length":8192,"loaded":true}]}`)
		case "/v1/chat/completions":
			gotAuth = r.Header.Get("Authorization")
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotModel = body.Model
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	n := NewNode("desk", ts.URL, "secret")
	list, err := n.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "qwen3-4b" || list[0].Backend != "desk" || list[0].ContextLength != 8192 || !list[0].Loaded {
		t.Fatalf("models = %+v", list)
	}
	if ok, err := n.Has(context.Background(), "qwen3-4b"); err != nil || !ok {
		t.Fatalf("has = %v, %v", ok, err)
	}
	if ok, _ := n.Has(context.Background(), "nope"); ok {
		t.Fatal("an id the node does not serve must not be claimed")
	}
	if hits := stateHits.Load(); hits != 1 {
		t.Fatalf("state hits = %d, want 1: the list is cached", hits)
	}

	resp, err := n.OpenChat(context.Background(), "qwen3-4b", []byte(`{"model":"qwen3-4b"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if gotAuth != "Bearer secret" {
		t.Fatalf("authorization = %q, want the node's token", gotAuth)
	}
	if gotModel != "qwen3-4b" {
		t.Fatalf("model = %q, want the body passed through", gotModel)
	}
}

func TestNodeFallsBackToModelsRoute(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"a","object":"model","owned_by":"gpu"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	n := NewNode("old", ts.URL, "")
	list, err := n.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "a" || list[0].Backend != "old" {
		t.Fatalf("models = %+v", list)
	}
}
