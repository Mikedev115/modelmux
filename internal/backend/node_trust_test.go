package backend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func stateServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hub/v1/state" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestNodeChecksWhatItRepeats(t *testing.T) {
	ts := stateServer(t, `{"models":[
		{"id":"good","context_length":8192,"size_bytes":1073741824},
		{"id":"<script>alert(1)</script>","context_length":8192},
		{"id":"huge-ctx","context_length":999999999,"size_bytes":-5},
		{"id":"long-quant","context_length":0,"quant":"`+strings.Repeat("q", 100)+`"}
	]}`)

	n := NewNode("desk", ts.URL, "")
	list, err := n.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("models = %+v, want the invalid id dropped", list)
	}
	if list[0].ID != "good" || list[0].ContextLength != 8192 || list[0].SizeBytes != 1073741824 {
		t.Fatalf("good model = %+v", list[0])
	}
	if list[1].ContextLength != maxNodeContext {
		t.Fatalf("context = %d, want it clamped to %d", list[1].ContextLength, maxNodeContext)
	}
	if list[1].SizeBytes != 0 {
		t.Fatalf("size = %d, want the negative size clamped to 0", list[1].SizeBytes)
	}
	if len(list[2].Quant) > 24 {
		t.Fatalf("quant = %q, want it cut to 24 bytes", list[2].Quant)
	}
}

func TestNodeCapsHowManyModelsItAccepts(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"models":[`)
	for i := 0; i < maxNodeModels+50; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"id":"m`)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`"}`)
	}
	b.WriteString(`]}`)

	ts := stateServer(t, b.String())
	n := NewNode("desk", ts.URL, "")
	list, err := n.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != maxNodeModels {
		t.Fatalf("models = %d, want the list capped at %d", len(list), maxNodeModels)
	}
}
