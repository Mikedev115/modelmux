package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

var (
	_ Backend    = (*OpenAIEndpoint)(nil)
	_ PathPoster = (*OpenAIEndpoint)(nil)
)

func TestOpenAIEndpointModelsParsesIDsAndContext(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference/v1/models" {
			t.Errorf("path = %q, want /inference/v1/models (base trailing slash must be trimmed)", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[
			{"id":"m1","context_length":8192},
			{"id":"m2"},
			{"id":"neg","context_length":-5},
			{"id":"huge","context_length":99999999},
			{"id":"bad id","context_length":1},
			{"id":"..","context_length":1},
			{"id":"m3","context_length":4096}
		]}`)
	}))
	defer ts.Close()

	b := NewOpenAIEndpoint("magnitude", ts.URL+"/inference/v1/", "")
	list, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id  string
		ctx int
	}{
		{"m1", 8192},
		{"m2", 0},
		{"neg", 0},
		{"huge", 4_000_000},
		{"m3", 4096},
	}
	if len(list) != len(want) {
		t.Fatalf("models = %+v, want %d entries", list, len(want))
	}
	for i, w := range want {
		m := list[i]
		if m.ID != w.id || m.Backend != "magnitude" || m.ContextLength != w.ctx ||
			len(m.Capabilities) != 1 || m.Capabilities[0] != CapChat {
			t.Errorf("models[%d] = %+v, want id %q context %d chat on magnitude", i, m, w.id, w.ctx)
		}
	}
}

func TestOpenAIEndpointModelsCapsAt500(t *testing.T) {
	items := make([]string, 0, 600)
	for i := 0; i < 600; i++ {
		items = append(items, fmt.Sprintf(`{"id":"m%03d"}`, i))
	}
	payload := `{"data":[` + strings.Join(items, ",") + `]}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, payload)
	}))
	defer ts.Close()

	b := NewOpenAIEndpoint("mag", ts.URL+"/v1", "")
	list, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 500 {
		t.Fatalf("models = %d, want 500", len(list))
	}
	if list[0].ID != "m000" || list[499].ID != "m499" {
		t.Fatalf("first/last = %q/%q, want the first 500 kept in order", list[0].ID, list[499].ID)
	}
}

func TestOpenAIEndpointModelsCachedAndCopied(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","context_length":10}]}`)
	}))
	defer ts.Close()

	b := NewOpenAIEndpoint("mag", ts.URL+"/v1", "")
	first, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first[0].ID = "mutated"

	second, err := b.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("requests = %d, want 1: the model list is cached", hits.Load())
	}
	if len(second) != 1 || second[0].ID != "m1" {
		t.Fatalf("second list = %+v, want the cached id unaffected by the caller's slice", second)
	}

	if ok, err := b.Has(context.Background(), "m1"); err != nil || !ok {
		t.Fatalf("Has(m1) = %v, %v, want true", ok, err)
	}
	if ok, err := b.Has(context.Background(), "nope"); err != nil || ok {
		t.Fatalf("Has(nope) = %v, %v, want false", ok, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("requests = %d after Has, want 1", hits.Load())
	}
}

func TestOpenAIEndpointModelsErrors(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		}))
		defer ts.Close()
		b := NewOpenAIEndpoint("mag", ts.URL+"/v1", "")
		_, err := b.Models(context.Background())
		if err == nil || !strings.Contains(err.Error(), `openai "mag": models answered 503`) {
			t.Fatalf("err = %v, want the status refusal", err)
		}
	})

	t.Run("bad json", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{not json`)
		}))
		defer ts.Close()
		b := NewOpenAIEndpoint("mag", ts.URL+"/v1", "")
		_, err := b.Models(context.Background())
		if err == nil || !strings.Contains(err.Error(), `openai "mag":`) {
			t.Fatalf("err = %v, want a decode error naming the backend", err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := ts.URL
		ts.Close()
		b := NewOpenAIEndpoint("mag", url+"/v1", "")
		if _, err := b.Models(context.Background()); err == nil || !strings.Contains(err.Error(), `openai "mag":`) {
			t.Fatalf("Models err = %v, want a transport error naming the backend", err)
		}
		if _, err := b.OpenChat(context.Background(), "m1", []byte(`{}`)); err == nil || !strings.Contains(err.Error(), `openai "mag":`) {
			t.Fatalf("OpenChat err = %v, want a transport error naming the backend", err)
		}
	})
}

func TestOpenAIEndpointOpenChatForwardsBodyAndStream(t *testing.T) {
	body := []byte(`{"model":"m1","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	stream := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n")
	var gotPath, gotCT, gotAccept, gotAuth string
	var gotBody []byte
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		gotCT = r.Header.Get("Content-Type")
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(stream)
	}))
	defer ts.Close()

	for _, token := range []string{"sekret", ""} {
		gotAuth = "unset"
		b := NewOpenAIEndpoint("mag", ts.URL+"/inference/v1", token)
		resp, err := b.OpenChat(context.Background(), "m1", body)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want 200", resp.StatusCode)
		}
		if gotPath != "/inference/v1/chat/completions" {
			t.Errorf("path = %q, want /inference/v1/chat/completions", gotPath)
		}
		if !bytes.Equal(gotBody, body) {
			t.Errorf("forwarded body = %s, want it byte-identical", gotBody)
		}
		if gotCT != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", gotCT)
		}
		if gotAccept != "application/json, text/event-stream" {
			t.Errorf("Accept = %q, want application/json, text/event-stream", gotAccept)
		}
		if token != "" && gotAuth != "Bearer "+token {
			t.Errorf("Authorization = %q, want Bearer %s", gotAuth, token)
		}
		if token == "" && gotAuth != "" {
			t.Errorf("Authorization = %q, want none when token is empty", gotAuth)
		}
		if !bytes.Equal(raw, stream) {
			t.Errorf("stream body = %q, want %q", raw, stream)
		}
	}
}

func TestOpenAIEndpointPostPath(t *testing.T) {
	body := []byte(`{"model":"m1","input":"hi"}`)
	reply := []byte(`{"id":"resp_1","output":[]}`)
	var gotPath, gotCT, gotAccept, gotAuth string
	var gotBody []byte
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		gotCT = r.Header.Get("Content-Type")
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	}))
	defer ts.Close()

	b := NewOpenAIEndpoint("mag", ts.URL+"/inference/v1", "tok")
	resp, err := b.PostPath(context.Background(), "m1", "/v1/responses", body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	if gotPath != "/inference/v1/responses" {
		t.Errorf("path = %q, want /inference/v1/responses", gotPath)
	}
	if !bytes.Equal(gotBody, body) {
		t.Errorf("forwarded body = %s, want it byte-identical", gotBody)
	}
	if !bytes.Equal(raw, reply) {
		t.Errorf("reply body = %s, want %s", raw, reply)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotCT)
	}
	if gotAccept != "application/json, text/event-stream" {
		t.Errorf("Accept = %q, want application/json, text/event-stream", gotAccept)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q, want Bearer tok", gotAuth)
	}

	// An empty token must send no Authorization header at all.
	gotAuth = "unset"
	noTok := NewOpenAIEndpoint("mag", ts.URL+"/inference/v1", "")
	resp, err = noTok.PostPath(context.Background(), "m1", "/v1/responses", body)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want none when token is empty", gotAuth)
	}

	before := hits.Load()
	for _, path := range []string{"/responses", "/v2/responses", "/v1/", "/v1"} {
		if _, err := b.PostPath(context.Background(), "m1", path, body); err == nil || !strings.Contains(err.Error(), `openai "mag":`) {
			t.Errorf("PostPath(%q) err = %v, want a refusal naming the backend", path, err)
		}
	}
	if hits.Load() != before {
		t.Errorf("server hits = %d, want %d: refused paths must not be forwarded", hits.Load(), before)
	}
}

// The hub asks this server for answers and never manages it: it was running
// before the hub started.
func TestOpenAIEndpointIsInferenceOnly(t *testing.T) {
	b := NewOpenAIEndpoint("mag", "http://127.0.0.1:10100/inference/v1", "")
	if err := b.Close(); err != nil {
		t.Fatalf("Close = %v, want nil", err)
	}
	if _, ok := interface{}(b).(Readiness); ok {
		t.Error("OpenAIEndpoint implements Readiness, want inference-only")
	}
	if _, ok := interface{}(b).(Unloader); ok {
		t.Error("OpenAIEndpoint implements Unloader, want inference-only")
	}
	if _, ok := interface{}(b).(Upstreamer); ok {
		t.Error("OpenAIEndpoint implements Upstreamer, want inference-only")
	}

	// The model list decodes the documented shape: an array of objects with
	// string ids, which is what every OpenAI-compatible server returns.
	if err := json.Unmarshal([]byte(`{"data":[{"id":"m1"}]}`), &struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}{}); err != nil {
		t.Fatal(err)
	}
}

var (
	_ Embedder = (*OpenAIEndpoint)(nil)
	_ Ranker   = (*OpenAIEndpoint)(nil)
)

// vLLM and SGLang report the context window as max_model_len, and null when
// they do not know it.
func TestOpenAIEndpointReadsMaxModelLen(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[
			{"id":"Qwen/Qwen3-0.6B","owned_by":"vllm","max_model_len":32768},
			{"id":"both","context_length":4096,"max_model_len":8192},
			{"id":"unknown","max_model_len":null},
			{"id":"huge","max_model_len":99999999}
		]}`)
	}))
	defer ts.Close()

	list, err := NewOpenAIEndpoint("vllm", ts.URL+"/v1", "").Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []int{32768, 4096, 0, 4_000_000}
	if len(list) != len(want) {
		t.Fatalf("models = %+v, want %d", list, len(want))
	}
	for i, w := range want {
		if list[i].ContextLength != w {
			t.Errorf("%s context = %d, want %d", list[i].ID, list[i].ContextLength, w)
		}
	}
}

// The declared capabilities replace the chat default for discovered and pinned
// models alike, and a caller's slice cannot reach the endpoint's own.
func TestOpenAIEndpointCapabilities(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m1"}]}`)
	}))
	defer ts.Close()

	for _, pinned := range []bool{false, true} {
		b := NewOpenAIEndpoint("vllm", ts.URL+"/v1", "")
		if pinned {
			b.SetModels([]string{"m1"})
		}
		b.SetCapabilities([]string{CapEmbedding})
		for range 2 {
			list, err := b.Models(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(list) != 1 || len(list[0].Capabilities) != 1 || list[0].Capabilities[0] != CapEmbedding {
				t.Fatalf("pinned %v: models = %+v, want embedding only", pinned, list)
			}
		}
	}
}

func TestOpenAIEndpointEmbedForwards(t *testing.T) {
	const answer = `{"data":[{"index":0,"embedding":[0.1]}]}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/embeddings" || string(got) != `{"model":"m1","input":"hi"}` {
			t.Errorf("request = %s %s", r.URL.Path, got)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer tok" {
			t.Errorf("Authorization = %q", auth)
		}
		_, _ = io.WriteString(w, answer)
	}))
	defer ts.Close()

	resp, err := NewOpenAIEndpoint("vllm", ts.URL+"/v1", "tok").Embed(context.Background(), "m1", []byte(`{"model":"m1","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got, _ := io.ReadAll(resp.Body); string(got) != answer {
		t.Fatalf("answer = %s", got)
	}
}

func TestOpenAIEndpointRerankShapes(t *testing.T) {
	const jina = `{"id":"rerank-1","results":[{"index":1,"relevance_score":0.9}]}`
	cases := []struct {
		name, answer, want, wantErr string
		status                      int
	}{
		{name: "vllm passes through", status: 200, answer: jina, want: jina},
		{name: "sglang array becomes jina", status: 200,
			answer: `[{"score":0.9,"document":"b","index":1,"meta_info":{"id":"x"}},{"score":0,"index":0}]`,
			want:   `{"model":"m1","results":[{"index":1,"relevance_score":0.9,"document":{"text":"b"}},{"index":0,"relevance_score":0}]}`},
		{name: "sglang multimodal document kept", status: 200,
			answer: `[{"score":0.5,"document":[{"type":"text","text":"b"}],"index":0}]`,
			want:   `{"model":"m1","results":[{"index":0,"relevance_score":0.5,"document":[{"type":"text","text":"b"}]}]}`},
		{name: "empty array", status: 200, answer: `[]`, want: `{"model":"m1","results":[]}`},
		{name: "no score refused", status: 200, answer: `[{"index":0}]`, wantErr: "no index or score"},
		{name: "refusal untouched", status: 400, answer: `["not reranker"]`, want: `["not reranker"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/rerank" {
					t.Errorf("path = %q", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.answer)
			}))
			defer ts.Close()

			resp, err := NewOpenAIEndpoint("e", ts.URL+"/v1", "").Rerank(context.Background(), "m1", []byte(`{}`))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status || string(got) != tc.want {
				t.Fatalf("answer = %d %s, want %d %s", resp.StatusCode, got, tc.status, tc.want)
			}
			if tc.status == 200 && resp.ContentLength != int64(len(got)) {
				t.Errorf("ContentLength = %d, body is %d", resp.ContentLength, len(got))
			}
		})
	}
}
