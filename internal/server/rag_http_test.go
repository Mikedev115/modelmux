package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

func ragDo(t *testing.T, s *Server, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Host = hubHost
	req.RemoteAddr = "127.0.0.1:5555"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// ragHandbookText has three paragraphs under the 128-rune test chunk size so
// the chunk overlaps still carry each keyword into exactly one chunk.
func ragHandbookText() string {
	return "alpha " + strings.Repeat("A", 74) +
		"\n\n" + "beta " + strings.Repeat("B", 75) +
		"\n\n" + "gamma " + strings.Repeat("C", 74)
}

func ragEmbedVec(text string) []float64 {
	v := []float64{0, 0, 0}
	if strings.Contains(text, "alpha") {
		v[0] = 1
	}
	if strings.Contains(text, "beta") {
		v[1] = 1
	}
	if strings.Contains(text, "gamma") {
		v[2] = 1
	}
	if v[0] == 0 && v[1] == 0 && v[2] == 0 {
		v = []float64{0.1, 0.2, 0.3}
	}
	return v
}

func ragMakeEmbedResponse(_ string, body []byte) (*http.Response, error) {
	var req struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	data := make([]map[string]any, len(req.Input))
	for i, text := range req.Input {
		data[i] = map[string]any{"object": "embedding", "index": i, "embedding": ragEmbedVec(text)}
	}
	raw, err := json.Marshal(map[string]any{
		"object": "list",
		"model":  req.Model,
		"data":   data,
		"usage":  map[string]int{"prompt_tokens": len(req.Input) * 3, "total_tokens": len(req.Input) * 3},
	})
	if err != nil {
		return nil, err
	}
	return answer(string(raw)), nil
}

type ragFixture struct {
	t            *testing.T
	s            *Server
	backend      *embedBackend
	configPath   string
	cfg          *config.Config
	mu           sync.Mutex
	chatBodies   []string
	rerankBodies []string
	embedCalls   int
}

func ragNewFixture(t *testing.T, ragSection string) *ragFixture {
	t.Helper()
	if ragSection == "" {
		ragSection = `"rag":{"dir":"rag","default_embedding_model":"bge","chunk_chars":128,"chunk_overlap_chars":10,"max_file_bytes":1024}`
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "hub.json")
	body := `{"ollama":[{"name":"local"}],` + ragSection + `}`
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	f := &ragFixture{t: t, configPath: configPath, cfg: cfg}
	fb := &fakeBackend{
		name: "gpu",
		ids:  map[string]bool{"bge": true, "chat1": true, "rr": true},
		models: []backend.ModelInfo{
			{ID: "bge", Backend: "gpu", Capabilities: []string{backend.CapEmbedding}},
			{ID: "chat1", Backend: "gpu", Capabilities: []string{backend.CapChat}},
			{ID: "rr", Backend: "gpu", Capabilities: []string{backend.CapRerank}},
		},
	}
	eb := &embedBackend{fakeBackend: fb}
	eb.embed = func(_ context.Context, id string, body []byte) (*http.Response, error) {
		f.mu.Lock()
		f.embedCalls++
		f.mu.Unlock()
		return ragMakeEmbedResponse(id, body)
	}
	eb.rank = func(_ context.Context, id string, body []byte) (*http.Response, error) {
		f.mu.Lock()
		f.rerankBodies = append(f.rerankBodies, string(body))
		f.mu.Unlock()
		return answer(`{"model":"rr","object":"rerank","results":[{"index":2,"relevance_score":0.95},{"index":0,"relevance_score":0.6},{"index":1,"relevance_score":0.1}]}`), nil
	}
	eb.open = func(_ context.Context, id string, body []byte) (*http.Response, error) {
		f.mu.Lock()
		f.chatBodies = append(f.chatBodies, string(body))
		f.mu.Unlock()
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Stream {
			sse := "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":1,\"total_tokens\":5}}\n\ndata: [DONE]\n\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}
		return answer(`{"id":"chatcmpl-1","object":"chat.completion","model":"` + id + `","choices":[{"index":0,"message":{"role":"assistant","content":"alpha answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`), nil
	}
	s := New([]backend.Backend{eb}, "", "test")
	s.SetConfig(configPath, cfg)
	f.s = s
	f.backend = eb
	return f
}

func ragIngestPayload(filename, content, storeID, model, name string) string {
	opts := map[string]any{}
	if storeID != "" {
		opts["vector_store"] = map[string]any{"vector_store_id": storeID, "custom_llm_provider": "openai"}
	}
	if model != "" {
		opts["embedding"] = map[string]any{"model": model}
	}
	if name != "" {
		opts["name"] = name
	}
	payload := map[string]any{
		"file": map[string]any{
			"filename":     filename,
			"content":      base64.StdEncoding.EncodeToString([]byte(content)),
			"content_type": "text/markdown",
		},
		"ingest_options": opts,
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

type ragIngestResult struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	VectorStoreID string `json:"vector_store_id"`
	FileID        string `json:"file_id"`
	Chunks        int    `json:"chunks"`
}

func ragIngestOK(t *testing.T, f *ragFixture, token, body string) ragIngestResult {
	t.Helper()
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/ingest", token, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("ingest status = %d %s", rec.Code, rec.Body)
	}
	var out ragIngestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("ingest body %q: %v", rec.Body, err)
	}
	if out.Status != "completed" || !strings.HasPrefix(out.ID, "ingest_") || !strings.HasPrefix(out.VectorStoreID, "vs_") || !strings.HasPrefix(out.FileID, "file_") {
		t.Fatalf("ingest response = %+v", out)
	}
	return out
}

func ragEvents(s *Server) []usageEvent {
	s.analytics.mu.Lock()
	defer s.analytics.mu.Unlock()
	return append([]usageEvent(nil), s.analytics.events...)
}

func ragLastChatBody(t *testing.T, f *ragFixture) map[string]json.RawMessage {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.chatBodies) == 0 {
		t.Fatal("chat backend was not called")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(f.chatBodies[len(f.chatBodies)-1]), &m); err != nil {
		t.Fatalf("captured chat body: %v", err)
	}
	return m
}

func TestRagIngestSearchQueryAndAdminFlow(t *testing.T) {
	f := ragNewFixture(t, "")
	store := ragIngestOK(t, f, "", ragIngestPayload("handbook.md", ragHandbookText(), "", "", "company-docs"))
	if store.Chunks != 3 {
		t.Fatalf("ingest chunks = %d, want 3 (store %s)", store.Chunks, store.VectorStoreID)
	}

	// Admin list shows one store with one file and its chunk count.
	rec := ragDo(t, f.s, http.MethodGet, "/hub/v1/rag/stores", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stores: %d %s", rec.Code, rec.Body)
	}
	var list struct {
		Stores []struct {
			ID             string `json:"id"`
			Name           string `json:"name"`
			EmbeddingModel string `json:"embedding_model"`
			Files          int    `json:"files"`
			Chunks         int    `json:"chunks"`
			Bytes          int64  `json:"bytes"`
			CreatedAt      string `json:"created_at"`
			UpdatedAt      string `json:"updated_at"`
		} `json:"stores"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Stores) != 1 || list.Stores[0].ID != store.VectorStoreID || list.Stores[0].Name != "company-docs" ||
		list.Stores[0].EmbeddingModel != "bge" || list.Stores[0].Files != 1 || list.Stores[0].Chunks != 3 || list.Stores[0].Bytes <= 0 {
		t.Fatalf("stores = %+v", list.Stores)
	}
	if _, err := time.Parse(time.RFC3339, list.Stores[0].CreatedAt); err != nil {
		t.Fatalf("created_at %q: %v", list.Stores[0].CreatedAt, err)
	}

	// Admin detail carries the file row.
	rec = ragDo(t, f.s, http.MethodGet, "/hub/v1/rag/stores/"+store.VectorStoreID, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("store detail: %d %s", rec.Code, rec.Body)
	}
	var detail struct {
		ID    string `json:"id"`
		Files []struct {
			ID        string `json:"id"`
			Filename  string `json:"filename"`
			Bytes     int64  `json:"bytes"`
			Chunks    int    `json:"chunks"`
			CreatedAt string `json:"created_at"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != store.VectorStoreID || len(detail.Files) != 1 || detail.Files[0].ID != store.FileID ||
		detail.Files[0].Filename != "handbook.md" || detail.Files[0].Chunks != 3 {
		t.Fatalf("detail = %+v", detail)
	}

	// Vector store search returns ranked hits in the OpenAI page shape.
	rec = ragDo(t, f.s, http.MethodPost, "/v1/vector_stores/"+store.VectorStoreID+"/search", "",
		`{"query":"find alpha","max_num_results":2,"custom_llm_provider":"openai"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	var page struct {
		Object      string   `json:"object"`
		SearchQuery []string `json:"search_query"`
		Data        []struct {
			FileID     string         `json:"file_id"`
			Filename   string         `json:"filename"`
			Score      float64        `json:"score"`
			Attributes map[string]any `json:"attributes"`
			Content    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"data"`
		HasMore  bool    `json:"has_more"`
		NextPage *string `json:"next_page"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Object != "vector_store.search_results.page" || len(page.SearchQuery) != 1 || page.SearchQuery[0] != "find alpha" {
		t.Fatalf("page = %+v", page)
	}
	if len(page.Data) != 2 || page.Data[0].Filename != "handbook.md" || page.Data[0].FileID != store.FileID {
		t.Fatalf("search data = %+v", page.Data)
	}
	if !strings.Contains(page.Data[0].Content[0].Text, "alpha") || page.Data[0].Content[0].Type != "text" {
		t.Fatalf("top hit content = %+v", page.Data[0].Content)
	}
	if page.Data[0].Score <= page.Data[1].Score {
		t.Fatalf("hits not ranked by score: %+v", page.Data)
	}
	if page.Data[0].Attributes == nil || page.HasMore || page.NextPage != nil {
		t.Fatalf("page metadata = %+v", page)
	}

	// Non-stream RAG query injects context and returns hidden params.
	queryBody := `{"model":"chat1","temperature":0.2,"messages":[{"role":"user","content":"What does the alpha entry say?"}],` +
		`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `","top_k":3,"custom_llm_provider":"openai"}}`
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", queryBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("rag query: %d %s", rec.Code, rec.Body)
	}
	var chatOut struct {
		Choices []json.RawMessage `json:"choices"`
		Hidden  struct {
			SearchResults []struct {
				FileID   string  `json:"file_id"`
				Filename string  `json:"filename"`
				Score    float64 `json:"score"`
				Text     string  `json:"text"`
			} `json:"search_results"`
			RerankResults []json.RawMessage `json:"rerank_results"`
		} `json:"_hidden_params"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chatOut); err != nil {
		t.Fatalf("rag query body %q: %v", rec.Body, err)
	}
	if len(chatOut.Choices) != 1 || len(chatOut.Hidden.SearchResults) != 3 || chatOut.Hidden.RerankResults != nil {
		t.Fatalf("rag query body = %s", rec.Body)
	}
	if chatOut.Hidden.SearchResults[0].FileID != store.FileID || chatOut.Hidden.SearchResults[0].Filename != "handbook.md" ||
		!strings.Contains(chatOut.Hidden.SearchResults[0].Text, "alpha") || chatOut.Hidden.SearchResults[0].Score <= chatOut.Hidden.SearchResults[1].Score {
		t.Fatalf("hidden search_results = %+v", chatOut.Hidden.SearchResults)
	}
	sent := ragLastChatBody(t, f)
	if _, ok := sent["retrieval_config"]; ok {
		t.Fatalf("retrieval_config leaked to chat backend: %s", sent["retrieval_config"])
	}
	if _, ok := sent["rerank"]; ok {
		t.Fatalf("rerank leaked to chat backend: %s", sent["rerank"])
	}
	if string(sent["model"]) != `"chat1"` || string(sent["temperature"]) != "0.2" {
		t.Fatalf("chat model/temperature = %s / %s", sent["model"], sent["temperature"])
	}
	var sentMsgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(sent["messages"], &sentMsgs); err != nil {
		t.Fatalf("sent messages: %v", err)
	}
	if len(sentMsgs) != 2 || sentMsgs[0].Role != "system" || sentMsgs[1].Role != "user" {
		t.Fatalf("sent messages = %+v", sentMsgs)
	}
	var sysText string
	if err := json.Unmarshal(sentMsgs[0].Content, &sysText); err != nil {
		t.Fatalf("system content: %v", err)
	}
	if !strings.Contains(sysText, "[1] (handbook.md)\n") || !strings.Contains(sysText, "alpha") || !strings.Contains(sysText, "excerpts") {
		t.Fatalf("system content = %q", sysText)
	}

	// Rerank reorders and keeps only top_n documents.
	rerankBody := `{"model":"chat1","messages":[{"role":"user","content":"What does the alpha entry say?"}],` +
		`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `","top_k":3},` +
		`"rerank":{"enabled":true,"model":"rr","top_n":2}}`
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", rerankBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("rerank query: %d %s", rec.Code, rec.Body)
	}
	var rerankOut struct {
		Hidden struct {
			SearchResults []struct {
				Text string `json:"text"`
			} `json:"search_results"`
			RerankResults []struct {
				FileID         string  `json:"file_id"`
				Filename       string  `json:"filename"`
				Score          float64 `json:"score"`
				RelevanceScore float64 `json:"relevance_score"`
				Text           string  `json:"text"`
			} `json:"rerank_results"`
		} `json:"_hidden_params"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rerankOut); err != nil {
		t.Fatalf("rerank body %q: %v", rec.Body, err)
	}
	if len(rerankOut.Hidden.SearchResults) != 3 || len(rerankOut.Hidden.RerankResults) != 2 {
		t.Fatalf("rerank hidden = %s", rec.Body)
	}
	if !strings.Contains(rerankOut.Hidden.RerankResults[0].Text, "gamma") || !strings.Contains(rerankOut.Hidden.RerankResults[1].Text, "alpha") {
		t.Fatalf("rerank order = %+v", rerankOut.Hidden.RerankResults)
	}
	if rerankOut.Hidden.RerankResults[0].RelevanceScore != 0.95 || rerankOut.Hidden.RerankResults[0].Score != 0.95 {
		t.Fatalf("rerank scores = %+v", rerankOut.Hidden.RerankResults[0])
	}
	for _, rr := range rerankOut.Hidden.RerankResults {
		if strings.Contains(rr.Text, "beta") {
			t.Fatalf("rerank kept a document outside top_n: %+v", rr)
		}
	}
	rerankSent := ragLastChatBody(t, f)
	var rerankMsgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(rerankSent["messages"], &rerankMsgs); err != nil {
		t.Fatal(err)
	}
	var rerankSys string
	_ = json.Unmarshal(rerankMsgs[0].Content, &rerankSys)
	if strings.Contains(rerankSys, "beta") || !strings.Contains(rerankSys, "gamma") {
		t.Fatalf("rerank context kept the wrong excerpts: %q", rerankSys)
	}
	if strings.Index(rerankSys, "gamma") > strings.Index(rerankSys, "alpha") {
		t.Fatalf("rerank context order not gamma then alpha: %q", rerankSys)
	}
	f.mu.Lock()
	if len(f.rerankBodies) != 1 {
		f.mu.Unlock()
		t.Fatalf("rerank calls = %d, want 1", len(f.rerankBodies))
	}
	var rerankReq struct {
		Model     string   `json:"model"`
		Query     string   `json:"query"`
		Documents []string `json:"documents"`
		TopN      int      `json:"top_n"`
	}
	if err := json.Unmarshal([]byte(f.rerankBodies[0]), &rerankReq); err != nil {
		f.mu.Unlock()
		t.Fatal(err)
	}
	f.mu.Unlock()
	if rerankReq.Model != "rr" || rerankReq.Query != "What does the alpha entry say?" || len(rerankReq.Documents) != 3 || rerankReq.TopN != 2 {
		t.Fatalf("rerank request = %+v", rerankReq)
	}

	// Streaming RAG query is plain SSE without hidden params.
	streamBody := `{"model":"chat1","stream":true,"messages":[{"role":"user","content":"alpha"}],` +
		`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `"}}`
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", streamBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("stream query: %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("stream content-type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "data:") || strings.Contains(rec.Body.String(), "_hidden_params") {
		t.Fatalf("stream body = %q", rec.Body)
	}
	streamSent := ragLastChatBody(t, f)
	if string(streamSent["stream"]) != "true" {
		t.Fatalf("stream flag = %s", streamSent["stream"])
	}

	// Analytics has one event per protocol.
	events := ragEvents(f.s)
	seen := map[string]int{}
	for _, ev := range events {
		if ev.Status == http.StatusOK {
			seen[ev.Protocol]++
		}
	}
	if seen["rag_ingest"] != 1 || seen["rag_search"] != 1 || seen["rag"] != 3 {
		t.Fatalf("analytics protocols = %v (events %+v)", seen, events)
	}
	for _, ev := range events {
		switch ev.Protocol {
		case "rag_ingest":
			if ev.Model != "bge" || ev.Backend != "gpu" || ev.Input != 9 || ev.Total != 9 {
				t.Fatalf("rag_ingest event = %+v", ev)
			}
		case "rag_search":
			if ev.Model != "bge" || ev.Backend != "gpu" || ev.Input != 3 || ev.Total != 3 {
				t.Fatalf("rag_search event = %+v", ev)
			}
		case "rag":
			if ev.Model != "chat1" || ev.Backend != "gpu" || ev.Input == 0 || ev.Output == 0 || ev.Total == 0 {
				t.Fatalf("rag event = %+v", ev)
			}
		}
	}

	// Delete removes the store and its detail answers 404.
	rec = ragDo(t, f.s, http.MethodDelete, "/hub/v1/rag/stores/"+store.VectorStoreID, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":"`+store.VectorStoreID+`"`) {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	rec = ragDo(t, f.s, http.MethodGet, "/hub/v1/rag/stores/"+store.VectorStoreID, "", "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
		t.Fatalf("detail after delete: %d %s", rec.Code, rec.Body)
	}
	rec = ragDo(t, f.s, http.MethodGet, "/hub/v1/rag/stores", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stores":[]`) {
		t.Fatalf("list after delete: %d %s", rec.Code, rec.Body)
	}
	rec = ragDo(t, f.s, http.MethodPost, "/v1/vector_stores/"+store.VectorStoreID+"/search", "", `{"query":"alpha"}`)
	if rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
		t.Fatalf("search after delete: %d %s", rec.Code, rec.Body)
	}
}

func TestRagQueryAugmentsExistingSystemMessage(t *testing.T) {
	f := ragNewFixture(t, "")
	store := ragIngestOK(t, f, "", ragIngestPayload("handbook.md", ragHandbookText(), "", "bge", "docs"))

	bodyString := `{"model":"chat1","messages":[{"role":"system","content":"You are terse."},{"role":"user","content":"alpha"}],` +
		`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `"}}`
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", bodyString)
	if rec.Code != http.StatusOK {
		t.Fatalf("query: %d %s", rec.Code, rec.Body)
	}
	sent := ragLastChatBody(t, f)
	var msgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(sent["messages"], &msgs); err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[1].Role != "user" {
		t.Fatalf("messages = %+v", msgs)
	}
	var sys string
	_ = json.Unmarshal(msgs[0].Content, &sys)
	if !strings.HasPrefix(sys, "You are terse.\n\n") || !strings.Contains(sys, "[1] (handbook.md)\n") {
		t.Fatalf("augmented system content = %q", sys)
	}

	bodyArray := `{"model":"chat1","messages":[{"role":"system","content":[{"type":"text","text":"You are terse."}]},{"role":"user","content":[{"type":"text","text":"alpha"}]}],` +
		`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `"}}`
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "", bodyArray)
	if rec.Code != http.StatusOK {
		t.Fatalf("array query: %d %s", rec.Code, rec.Body)
	}
	sent = ragLastChatBody(t, f)
	if err := json.Unmarshal(sent["messages"], &msgs); err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("array messages = %d", len(msgs))
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(msgs[0].Content, &parts); err != nil {
		t.Fatalf("system content parts: %v", err)
	}
	if len(parts) != 2 || parts[0].Text != "You are terse." || parts[1].Type != "text" || !strings.Contains(parts[1].Text, "[1] (handbook.md)\n") {
		t.Fatalf("system parts = %+v", parts)
	}
}

func TestRagBadFilesAndValidation(t *testing.T) {
	f := ragNewFixture(t, "")
	badBodies := []struct {
		name string
		body string
	}{
		{"bad base64", `{"file":{"filename":"x.md","content":"@@@not-base64@@@"},"ingest_options":{"embedding":{"model":"bge"}}}`},
		{"too large", ragIngestPayload("big.md", strings.Repeat("x", 2048), "", "bge", "big")},
		{"empty file", `{"file":{"filename":"empty.md","content":""},"ingest_options":{"embedding":{"model":"bge"}}}`},
		{"control filename", ragIngestPayload("bad\r\nname.md", "hello", "", "bge", "")},
		{"blank filename", ragIngestPayload("   ", "hello", "", "bge", "")},
	}
	for _, tc := range badBodies {
		t.Run(tc.name, func(t *testing.T) {
			rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/ingest", "", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d %s, want 400", rec.Code, rec.Body)
			}
			if e := errorCode(t, rec); e.Type != "invalid_request_error" || e.Code != "bad_rag_file" || e.Message == "" {
				t.Fatalf("refusal = %+v", e)
			}
		})
	}
	if got := f.s.ragStoreNow().List(); len(got) != 0 {
		t.Fatalf("failed ingests left stores: %+v", got)
	}

	// Path separators are reduced to the basename, not stored as a path.
	ok := ragIngestOK(t, f, "", ragIngestPayload("dir/sub/handbook.md", "alpha text", "", "bge", ""))
	meta, _, err := f.s.ragStoreNow().Get(ok.VectorStoreID)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Files) != 1 || meta.Files[0].Filename != "handbook.md" {
		t.Fatalf("stored filename = %+v", meta.Files)
	}

	// Missing embedding model when the config has no default.
	noDefault := ragNewFixture(t, `"rag":{"dir":"rag","chunk_chars":128,"chunk_overlap_chars":10}`)
	rec := ragDo(t, noDefault.s, http.MethodPost, "/v1/rag/ingest", "", ragIngestPayload("a.md", "alpha", "", "", "docs"))
	if rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "embedding_model_required" {
		t.Fatalf("missing embedding model: %d %s", rec.Code, rec.Body)
	}

	// Embedding failure leaves no store behind.
	fail := ragNewFixture(t, "")
	fail.backend.embed = func(context.Context, string, []byte) (*http.Response, error) {
		return nil, errors.New("embedding backend down")
	}
	rec = ragDo(t, fail.s, http.MethodPost, "/v1/rag/ingest", "", ragIngestPayload("a.md", "alpha", "", "bge", "docs"))
	if rec.Code != http.StatusBadGateway || errorCode(t, rec).Code != "rag_ingest_failed" {
		t.Fatalf("embedding failure: %d %s", rec.Code, rec.Body)
	}
	if got := fail.s.ragStoreNow().List(); len(got) != 0 {
		t.Fatalf("failed embed left stores: %+v", got)
	}

	// Model without Embedder implementation is refused with 400.
	plainF := ragNewFixture(t, "")
	plain := &fakeBackend{
		name:   "plain",
		ids:    map[string]bool{"bge": true},
		models: []backend.ModelInfo{{ID: "bge", Backend: "plain"}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			return nil, errors.New("unexpected chat")
		},
	}
	plainS := New([]backend.Backend{plain}, "", "test")
	plainS.SetConfig(plainF.configPath, plainF.cfg)
	rec = ragDo(t, plainS, http.MethodPost, "/v1/rag/ingest", "", ragIngestPayload("a.md", "alpha", "", "bge", "docs"))
	if rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "not_an_embedding_model" {
		t.Fatalf("not an embedding model: %d %s", rec.Code, rec.Body)
	}
}

func TestRagQueryValidationAndUnknownStore(t *testing.T) {
	f := ragNewFixture(t, "")
	store := ragIngestOK(t, f, "", ragIngestPayload("handbook.md", ragHandbookText(), "", "bge", "docs"))

	query := func(opts string) *httptest.ResponseRecorder {
		return ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "",
			`{"model":"chat1","messages":[{"role":"user","content":"alpha"}],`+opts+`}`)
	}
	if rec := query(`"retrieval_config":{"retrieval_filter":{"file_id":"x"},"vector_store_id":"` + store.VectorStoreID + `"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("retrieval_filter status = %d %s", rec.Code, rec.Body)
	} else if e := errorCode(t, rec); e.Code != "unsupported_field" || !strings.Contains(e.Message, "retrieval_filter") {
		t.Fatalf("retrieval_filter error = %+v", e)
	} else {
		_ = rec
	}
	if rec := query(`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `","unknown":1}`); rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "unsupported_field" {
		t.Fatalf("unknown retrieval_config key: %d %s", rec.Code, rec.Body)
	}
	if rec := query(`"retrieval_config":{}`); rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "vector_store_required" {
		t.Fatalf("missing vector_store_id: %d %s", rec.Code, rec.Body)
	}
	if rec := query(`"retrieval_config":{"vector_store_id":"vs_000000000000"}`); rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
		t.Fatalf("unknown store: %d %s", rec.Code, rec.Body)
	}
	if rec := query(`"retrieval_config":{"vector_store_id":"not-a-store"}`); rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
		t.Fatalf("bad store id: %d %s", rec.Code, rec.Body)
	}
	if rec := query(`"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `"},"rerank":{"enabled":true}`); rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "rerank_model_required" {
		t.Fatalf("rerank_model_required: %d %s", rec.Code, rec.Body)
	}
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "",
		`{"model":"chat1","messages":[{"role":"user","content":"  "}],"retrieval_config":{"vector_store_id":"`+store.VectorStoreID+`"}}`)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "invalid_query" {
		t.Fatalf("invalid query: %d %s", rec.Code, rec.Body)
	}
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "",
		`{"model":"chat1","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"x"}}]}],"retrieval_config":{"vector_store_id":"`+store.VectorStoreID+`"}}`)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "invalid_query" {
		t.Fatalf("non-text query parts: %d %s", rec.Code, rec.Body)
	}

	// Search endpoint validation.
	if rec := ragDo(t, f.s, http.MethodPost, "/v1/vector_stores/"+store.VectorStoreID+"/search", "", `{"query":""}`); rec.Code != http.StatusBadRequest || errorCode(t, rec).Code != "invalid_query" {
		t.Fatalf("search missing query: %d %s", rec.Code, rec.Body)
	}
	if rec := ragDo(t, f.s, http.MethodPost, "/v1/vector_stores/vs_000000000000/search", "", `{"query":"alpha"}`); rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
		t.Fatalf("search unknown store: %d %s", rec.Code, rec.Body)
	}

	// Ingest to an unknown store is a 404 too.
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/ingest", "", ragIngestPayload("a.md", "alpha", "vs_000000000000", "bge", ""))
	if rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
		t.Fatalf("ingest unknown store: %d %s", rec.Code, rec.Body)
	}
	// Admin detail and delete validate the id shape before touching files.
	for _, tc := range []struct {
		method string
		id     string
	}{{http.MethodGet, "not-a-store"}, {http.MethodGet, "vs_000000000000"}, {http.MethodDelete, "not-a-store"}, {http.MethodDelete, "vs_000000000000"}} {
		rec := ragDo(t, f.s, tc.method, "/hub/v1/rag/stores/"+tc.id, "", "")
		if rec.Code != http.StatusNotFound || errorCode(t, rec).Code != "no_such_store" {
			t.Fatalf("%s %s: %d %s", tc.method, tc.id, rec.Code, rec.Body)
		}
	}
}

func TestRagKeyModelGrantsCoverEmbeddingAndChat(t *testing.T) {
	f := ragNewFixture(t, "")
	f.s.SetKeys([]Key{
		{Name: "full", Token: "kfull", Admin: true},
		{Name: "chat-only", Token: "kchat", ModelGlobs: grantGlobs(t, "model:chat1")},
		{Name: "embed-only", Token: "kbge", ModelGlobs: grantGlobs(t, "model:bge")},
	})
	store := ragIngestOK(t, f, "kfull", ragIngestPayload("handbook.md", ragHandbookText(), "", "bge", "docs"))

	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/ingest", "kchat", ragIngestPayload("b.md", "beta text", store.VectorStoreID, "bge", ""))
	if rec.Code != http.StatusForbidden || errorCode(t, rec).Code != "key_scope" {
		t.Fatalf("ingest without embedding grant: %d %s", rec.Code, rec.Body)
	}
	query := `{"model":"chat1","messages":[{"role":"user","content":"alpha"}],"retrieval_config":{"vector_store_id":"` + store.VectorStoreID + `"}}`
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "kchat", query)
	if rec.Code != http.StatusForbidden || errorCode(t, rec).Code != "key_scope" {
		t.Fatalf("query without embedding grant: %d %s", rec.Code, rec.Body)
	}
	f.mu.Lock()
	chatBefore := len(f.chatBodies)
	f.mu.Unlock()
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "kbge", query)
	if rec.Code != http.StatusForbidden || errorCode(t, rec).Code != "key_scope" {
		t.Fatalf("query without chat grant: %d %s", rec.Code, rec.Body)
	}
	f.mu.Lock()
	chatAfter := len(f.chatBodies)
	f.mu.Unlock()
	if chatAfter != chatBefore {
		t.Fatalf("chat backend was called %d times for a key denied chat", chatAfter-chatBefore)
	}
	rec = ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "kfull", query)
	if rec.Code != http.StatusOK {
		t.Fatalf("full key query: %d %s", rec.Code, rec.Body)
	}
}

func TestRagPausedLocalReturns503(t *testing.T) {
	f := ragNewFixture(t, "")
	store := ragIngestOK(t, f, "", ragIngestPayload("handbook.md", ragHandbookText(), "", "bge", "docs"))
	f.s.paused.Store(true)
	rec := ragDo(t, f.s, http.MethodPost, "/v1/rag/query", "",
		`{"model":"chat1","messages":[{"role":"user","content":"alpha"}],"retrieval_config":{"vector_store_id":"`+store.VectorStoreID+`"}}`)
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec).Code != "paused" {
		t.Fatalf("paused query: %d %s", rec.Code, rec.Body)
	}
	rec = ragDo(t, f.s, http.MethodPost, "/v1/vector_stores/"+store.VectorStoreID+"/search", "", `{"query":"alpha"}`)
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec).Code != "paused" {
		t.Fatalf("paused search: %d %s", rec.Code, rec.Body)
	}
}

func TestRagStorePersistsAcrossSetConfigReload(t *testing.T) {
	f := ragNewFixture(t, "")
	store := ragIngestOK(t, f, "", ragIngestPayload("handbook.md", ragHandbookText(), "", "bge", "docs"))
	files, err := filepath.Glob(filepath.Join(filepath.Dir(f.configPath), "rag", "vs_*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("rag dir files = %v, err = %v", files, err)
	}

	s2 := New([]backend.Backend{f.backend}, "", "test")
	s2.SetConfig(f.configPath, f.cfg)
	rec := ragDo(t, s2, http.MethodGet, "/hub/v1/rag/stores", "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), store.VectorStoreID) {
		t.Fatalf("stores after reload: %d %s", rec.Code, rec.Body)
	}
	rec = ragDo(t, s2, http.MethodPost, "/v1/rag/query", "",
		`{"model":"chat1","messages":[{"role":"user","content":"alpha"}],"retrieval_config":{"vector_store_id":"`+store.VectorStoreID+`"}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "_hidden_params") {
		t.Fatalf("query after reload: %d %s", rec.Code, rec.Body)
	}
}

func TestRagUnavailableWithoutConfigFile(t *testing.T) {
	f := ragNewFixture(t, "")
	s := New([]backend.Backend{f.backend}, "", "test")
	cases := []struct {
		method, path, body string
	}{
		{http.MethodGet, "/hub/v1/rag/stores", ""},
		{http.MethodPost, "/v1/rag/ingest", `{}`},
		{http.MethodPost, "/v1/rag/query", `{}`},
		{http.MethodPost, "/v1/vector_stores/vs_000000000000/search", `{"query":"x"}`},
		{http.MethodGet, "/hub/v1/rag/stores/vs_000000000000", ""},
		{http.MethodDelete, "/hub/v1/rag/stores/vs_000000000000", ""},
	}
	for _, tc := range cases {
		rec := ragDo(t, s, tc.method, tc.path, "", tc.body)
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec).Code != "rag_unavailable" {
			t.Fatalf("%s %s: %d %s, want 503 rag_unavailable", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
}

func TestRagIngestBatchesEmbeddings(t *testing.T) {
	f := ragNewFixture(t, `"rag":{"dir":"rag","default_embedding_model":"bge","chunk_chars":128,"chunk_overlap_chars":10,"max_file_bytes":65536}`)
	var mu sync.Mutex
	var batches []int
	f.backend.embed = func(_ context.Context, id string, body []byte) (*http.Response, error) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		mu.Lock()
		batches = append(batches, len(req.Input))
		mu.Unlock()
		return ragMakeEmbedResponse(id, body)
	}
	var b strings.Builder
	for i := 0; i < 40; i++ {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "alpha paragraph %02d %s", i, strings.Repeat("x", 180))
	}
	store := ragIngestOK(t, f, "", ragIngestPayload("big.md", b.String(), "", "bge", "batched"))
	if store.Chunks <= 32 {
		t.Fatalf("chunks = %d, want more than one batch", store.Chunks)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(batches) < 2 {
		t.Fatalf("embed batches = %v, want multiple", batches)
	}
	total := 0
	for _, n := range batches {
		if n < 1 || n > ragEmbedBatchSize {
			t.Fatalf("batch size %d outside 1..%d: %v", n, ragEmbedBatchSize, batches)
		}
		total += n
	}
	if total != store.Chunks {
		t.Fatalf("embedded %d inputs for %d stored chunks", total, store.Chunks)
	}
}
