package backend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOllamaModelsAndChat(t *testing.T) {
	var sawAuth []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3:4b","size":2500000000,"details":{"quantization_level":"Q4_K_M"}}]}`)
		case "/api/ps":
			_, _ = io.WriteString(w, `{"models":[{"name":"qwen3:4b"}]}`)
		case "/api/show":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["model"] != "qwen3:4b" {
				t.Errorf("show asked for %q", req["model"])
			}
			_, _ = io.WriteString(w, `{"model_info":{"qwen3.context_length":40960}}`)
		case "/v1/chat/completions":
			sawAuth = append(sawAuth, r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[]}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	o := NewOllama("local", ts.URL)
	models, err := o.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 {
		t.Fatalf("models = %d, want 1", len(models))
	}
	m := models[0]
	if m.ContextLength != 40960 || m.Quant != "Q4_K_M" || !m.Loaded || m.SizeBytes != 2500000000 {
		t.Errorf("model = %+v", m)
	}

	resp, err := o.OpenChat(context.Background(), "qwen3:4b", []byte(`{"model":"qwen3:4b"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "data:") {
		t.Errorf("body = %q", body)
	}
	if len(sawAuth) != 1 || sawAuth[0] != "" {
		t.Errorf("backend saw Authorization %q, want none", sawAuth)
	}
}

func TestOllamaHasUnknownModel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"models":[]}`)
	}))
	defer ts.Close()
	o := NewOllama("local", ts.URL)
	ok, err := o.Has(context.Background(), "nope")
	if err != nil || ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
}

func TestOllamaDownIsAnError(t *testing.T) {
	o := NewOllama("local", "http://127.0.0.1:1")
	if _, err := o.Has(context.Background(), "qwen3:4b"); err == nil {
		t.Fatal("want an error when the server is not there")
	}
}
