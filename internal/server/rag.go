package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/rag"
)

const (
	ragEmbedBatchSize = 32
	ragQueryMaxBody   = 1 << 20
	ragDefaultTopK    = 10
	ragDefaultTopN    = 5
	ragDocumentLimit  = 50
)

// setRagConfig opens the rag directory named by the configuration file's rag
// section. A relative rag.dir is relative to the directory holding hub.json, so
// moving the config directory moves its stores with it. An empty config path
// leaves no store and RAG routes answer rag_unavailable.
func (s *Server) setRagConfig(cfgPath string, cfg *config.Config) {
	var store *rag.Store
	if strings.TrimSpace(cfgPath) != "" {
		settings := cfg.RagSettings()
		dir := settings.Dir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(filepath.Dir(cfgPath), dir)
		}
		st, err := rag.Open(dir)
		if err != nil {
			slog.Warn("rag store unavailable", "dir", dir, "err", err)
		} else {
			store = st
		}
	}
	s.ragMu.Lock()
	s.ragStore = store
	s.ragMu.Unlock()
}

func (s *Server) ragStoreNow() *rag.Store {
	s.ragMu.Lock()
	defer s.ragMu.Unlock()
	return s.ragStore
}

// requireRagStore answers 503 when the hub has no configuration file to
// resolve a rag directory from, instead of letting a handler dereference nil.
func (s *Server) requireRagStore(w http.ResponseWriter) (*rag.Store, bool) {
	store := s.ragStoreNow()
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "api_error", "rag_unavailable", "RAG is unavailable because this hub has no configuration file")
		return nil, false
	}
	return store, true
}

// ragModelTarget is one resolved auxiliary model (embedding or rerank) and the
// id the backend knows it by.
type ragModelTarget struct {
	b        backend.Backend
	resolved string
}

// resolveRagModel applies the same resolve, scope, pause and remote daily
// rules as the /v1/embeddings and /v1/rerank routes. It writes its own refusal
// so every RAG path refuses a model with the same status and code.
func (s *Server) resolveRagModel(w http.ResponseWriter, r *http.Request, requested, kind string, started time.Time) (ragModelTarget, bool) {
	if !config.ValidModelID(requested) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return ragModelTarget{}, false
	}
	model := s.target(r.Context(), requested)
	if cfg := s.configSnap(); cfg != nil && cfg.IsModelDisabled(model) {
		writeError(w, http.StatusForbidden, "permission_error", "model_disabled", "model "+requested+" is disabled on this gateway")
		return ragModelTarget{}, false
	}
	b, err := s.resolve(r.Context(), model)
	if err != nil {
		if errors.Is(err, backend.ErrUnknownModel) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "model_not_found", "no backend serves model "+requested)
			return ragModelTarget{}, false
		}
		slog.Warn(kind+" resolve failed", "model", requested, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "backend_unreachable", "a backend could not be reached; see the modelmux log")
		return ragModelTarget{}, false
	}
	if k, ok := keyFrom(r.Context()); ok && !k.mayReach(b, model) {
		message := "this key may not reach the backend that serves " + requested
		if k.allows(b) {
			message = "this key may not reach model " + requested
		}
		writeError(w, http.StatusForbidden, "permission_error", "key_scope", message)
		return ragModelTarget{}, false
	}
	if s.paused.Load() && !backend.IsRemote(b) {
		s.writePaused(w, r, requested, started)
		return ragModelTarget{}, false
	}
	if backend.IsRemote(b) {
		if e, ok := entryFrom(r.Context()); ok && e.day != nil && !e.day.take() {
			writeError(w, http.StatusTooManyRequests, "rate_limit_error", "daily_limit", "this key has used its daily requests to remote backends")
			return ragModelTarget{}, false
		}
	}
	return ragModelTarget{b: b, resolved: model}, true
}

var errRagNotEmbeddingModel = errors.New("model is not an embedding model")

type ragEmbeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float64 `json:"embedding"`
	} `json:"data"`
	Usage *struct {
		PromptTokens int `json:"prompt_tokens"`
		InputTokens  int `json:"input_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
}

// ragEmbedTexts sends one OpenAI-shaped embeddings request and returns the
// vectors in input order. A wrong vector count or an empty vector is a backend
// failure rather than something to index with a silently different meaning.
func (s *Server) ragEmbedTexts(ctx context.Context, target ragModelTarget, inputs []string) ([][]float32, tokenUsage, error) {
	emb, ok := target.b.(backend.Embedder)
	if !ok {
		return nil, tokenUsage{}, errRagNotEmbeddingModel
	}
	payload, err := json.Marshal(struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}{Model: target.resolved, Input: inputs})
	if err != nil {
		return nil, tokenUsage{}, err
	}
	resp, err := emb.Embed(ctx, target.resolved, payload)
	if err != nil {
		if errors.Is(err, backend.ErrUnsupported) {
			return nil, tokenUsage{}, errRagNotEmbeddingModel
		}
		return nil, tokenUsage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, tokenUsage{}, fmt.Errorf("embedding backend answered %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		return nil, tokenUsage{}, err
	}
	var parsed ragEmbeddingResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, tokenUsage{}, fmt.Errorf("embedding response is not JSON: %w", err)
	}
	if len(parsed.Data) != len(inputs) {
		return nil, tokenUsage{}, fmt.Errorf("embedding backend returned %d vectors for %d inputs", len(parsed.Data), len(inputs))
	}
	sort.SliceStable(parsed.Data, func(i, j int) bool {
		return parsed.Data[i].Index < parsed.Data[j].Index
	})
	vectors := make([][]float32, len(inputs))
	for i, d := range parsed.Data {
		if len(d.Embedding) == 0 {
			return nil, tokenUsage{}, errors.New("embedding backend returned an empty vector")
		}
		v := make([]float32, len(d.Embedding))
		for j, x := range d.Embedding {
			v[j] = float32(x)
		}
		vectors[i] = v
	}
	var usage tokenUsage
	if parsed.Usage != nil {
		prompt := parsed.Usage.PromptTokens
		if prompt == 0 {
			prompt = parsed.Usage.InputTokens
		}
		total := parsed.Usage.TotalTokens
		if total == 0 {
			total = prompt
		}
		usage = tokenUsage{Input: prompt, Total: total}
		usage.normalize()
	}
	return vectors, usage, nil
}

func writeRagEmbedError(w http.ResponseWriter, model, failCode string, err error) {
	if errors.Is(err, errRagNotEmbeddingModel) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "not_an_embedding_model", "model "+model+" is not an embedding model")
		return
	}
	slog.Warn("rag embedding failed", "model", model, "err", err)
	writeError(w, http.StatusBadGateway, "api_error", failCode, "the embedding backend did not answer; see the modelmux log")
}

func newRagServerID(prefix string) (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

// ragSanitizeFilename rejects names carrying control characters and reduces a
// path to its base name, so a stored filename can never read as a path or
// break a line in a log or prompt.
func ragSanitizeFilename(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" || name == ".." {
		return "", false
	}
	if len(name) > 255 {
		return "", false
	}
	return name, true
}

type ragIngestRequest struct {
	File struct {
		Filename    string `json:"filename"`
		Content     string `json:"content"`
		ContentType string `json:"content_type"`
	} `json:"file"`
	IngestOptions struct {
		VectorStore struct {
			VectorStoreID     string `json:"vector_store_id"`
			CustomLLMProvider string `json:"custom_llm_provider"`
		} `json:"vector_store"`
		Embedding struct {
			Model string `json:"model"`
		} `json:"embedding"`
		Name              string `json:"name"`
		ChunkChars        int    `json:"chunk_chars"`
		ChunkOverlapChars int    `json:"chunk_overlap_chars"`
	} `json:"ingest_options"`
}

func (s *Server) ragIngest(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requireRagStore(w)
	if !ok {
		return
	}
	started := time.Now()
	settings := s.configSnap().RagSettings()
	maxFile := settings.MaxFileBytes
	if maxFile <= 0 {
		maxFile = 10 << 20
	}
	bodyLimit := maxFile*4/3 + (64 << 10)
	r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", "body_unreadable", "request body could not be read")
		return
	}
	var req ragIngestRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
		return
	}

	filename, ok := ragSanitizeFilename(req.File.Filename)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_rag_file", "file.filename is missing or not a valid filename")
		return
	}
	rawContent, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.File.Content))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_rag_file", "file.content is not valid base64")
		return
	}
	if len(rawContent) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_rag_file", "file.content is empty")
		return
	}
	if int64(len(rawContent)) > maxFile {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_rag_file", fmt.Sprintf("file is larger than max_file_bytes (%d)", maxFile))
		return
	}

	chunkChars := settings.ChunkChars
	if req.IngestOptions.ChunkChars > 0 {
		chunkChars = req.IngestOptions.ChunkChars
	}
	overlap := settings.ChunkOverlapChars
	if req.IngestOptions.ChunkOverlapChars > 0 {
		overlap = req.IngestOptions.ChunkOverlapChars
	}
	if chunkChars <= 0 {
		chunkChars = 2000
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= chunkChars {
		overlap = chunkChars - 1
	}
	texts := rag.ChunkText(string(rawContent), chunkChars, overlap)
	if len(texts) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "bad_rag_file", "file has no text to index")
		return
	}

	requestedModel := strings.TrimSpace(req.IngestOptions.Embedding.Model)
	if requestedModel == "" {
		requestedModel = strings.TrimSpace(settings.DefaultEmbeddingModel)
	}
	if requestedModel == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "embedding_model_required", "an embedding model is required; set ingest_options.embedding.model or rag.default_embedding_model")
		return
	}
	if !config.ValidModelID(requestedModel) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return
	}

	storeID := strings.TrimSpace(req.IngestOptions.VectorStore.VectorStoreID)
	if storeID != "" && (!rag.ValidStoreID(storeID) || !store.Has(storeID)) {
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+storeID)
		return
	}

	target, ok := s.resolveRagModel(w, r, requestedModel, "rag ingest", started)
	if !ok {
		return
	}
	keyName := keyNameFrom(r)
	var usage tokenUsage
	audit := func(status int) {
		usage.normalize()
		s.metrics.request(requestedModel, status)
		if usage.Total > 0 {
			s.modelLimits.recordTokens(requestedModel, usage.Total)
			if target.resolved != requestedModel {
				s.modelLimits.recordTokens(target.resolved, usage.Total)
			}
			s.recordKeyTokens(r, usage.Total)
		}
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    requestedModel,
			Target:   target.resolved,
			Backend:  target.b.Name(),
			Protocol: "rag_ingest",
			Status:   status,
			MS:       time.Since(started).Milliseconds(),
			Input:    usage.Input,
			Output:   usage.Output,
			Total:    usage.Total,
			CostUSD:  s.costFor(s.configSnap(), target.resolved, requestedModel, usage.Input, usage.Output),
			Rejected: status == http.StatusTooManyRequests,
		})
		slog.Info("request",
			"key", keyName,
			"model", requestedModel,
			"kind", "rag_ingest",
			"backend", target.b.Name(),
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"req_bytes", len(body))
	}

	vectors := make([][]float32, len(texts))
	for start := 0; start < len(texts); start += ragEmbedBatchSize {
		end := start + ragEmbedBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		vecs, u, err := s.ragEmbedTexts(r.Context(), target, texts[start:end])
		if err != nil {
			if errors.Is(err, errRagNotEmbeddingModel) {
				audit(http.StatusBadRequest)
				writeRagEmbedError(w, requestedModel, "rag_ingest_failed", err)
				return
			}
			slog.Warn("rag ingest embedding failed", "model", requestedModel, "err", err)
			audit(http.StatusBadGateway)
			writeError(w, http.StatusBadGateway, "api_error", "rag_ingest_failed", "the embedding backend did not answer; see the modelmux log")
			return
		}
		copy(vectors[start:end], vecs)
		usage.Input += u.Input
		usage.Output += u.Output
		usage.Total += u.Total
	}

	chunks := make([]rag.Chunk, len(texts))
	for i, text := range texts {
		chunks[i] = rag.Chunk{Text: text, Vector: vectors[i]}
	}
	createdNew := false
	if storeID == "" {
		name := strings.TrimSpace(req.IngestOptions.Name)
		if name == "" {
			name = filename
		}
		meta, err := store.Create(name, target.resolved)
		if err != nil {
			slog.Warn("rag store create failed", "err", err)
			audit(http.StatusBadGateway)
			writeError(w, http.StatusBadGateway, "api_error", "rag_ingest_failed", "the vector store could not be written")
			return
		}
		storeID = meta.ID
		createdNew = true
	}
	fileMeta, err := store.Append(storeID, filename, chunks)
	if err != nil {
		if createdNew {
			_ = store.Delete(storeID)
		}
		if errors.Is(err, rag.ErrNotFound) {
			audit(http.StatusNotFound)
			writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+storeID)
			return
		}
		slog.Warn("rag store append failed", "store", storeID, "err", err)
		audit(http.StatusBadGateway)
		writeError(w, http.StatusBadGateway, "api_error", "rag_ingest_failed", "the vector store could not be written")
		return
	}
	ingestID, err := newRagServerID("ingest_")
	if err != nil {
		slog.Warn("rag ingest id failed", "err", err)
		audit(http.StatusInternalServerError)
		writeError(w, http.StatusInternalServerError, "api_error", "rag_ingest_failed", "the ingest id could not be created")
		return
	}
	audit(http.StatusOK)
	writeJSON(w, struct {
		ID            string `json:"id"`
		Status        string `json:"status"`
		VectorStoreID string `json:"vector_store_id"`
		FileID        string `json:"file_id"`
		Chunks        int    `json:"chunks"`
	}{
		ID:            ingestID,
		Status:        "completed",
		VectorStoreID: storeID,
		FileID:        fileMeta.ID,
		Chunks:        fileMeta.Chunks,
	})
}

var errRagNotRerankModel = errors.New("model is not a rerank model")

type ragRerankHit struct {
	index     int
	relevance float64
}

type ragRerankResponse struct {
	Results []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	} `json:"results"`
}

// ragRerank sends a Jina-shaped rerank request to a model that implements
// backend.Ranker and returns the results sorted by relevance score descending.
func (s *Server) ragRerank(ctx context.Context, target ragModelTarget, query string, docs []string, topN int) ([]ragRerankHit, error) {
	ranker, ok := target.b.(backend.Ranker)
	if !ok {
		return nil, errRagNotRerankModel
	}
	payload, err := json.Marshal(struct {
		Model     string   `json:"model"`
		Query     string   `json:"query"`
		Documents []string `json:"documents"`
		TopN      int      `json:"top_n"`
	}{Model: target.resolved, Query: query, Documents: docs, TopN: topN})
	if err != nil {
		return nil, err
	}
	resp, err := ranker.Rerank(ctx, target.resolved, payload)
	if err != nil {
		if errors.Is(err, backend.ErrUnsupported) {
			return nil, errRagNotRerankModel
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, fmt.Errorf("rerank backend answered %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		return nil, err
	}
	var parsed ragRerankResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("rerank response is not JSON: %w", err)
	}
	hits := make([]ragRerankHit, 0, len(parsed.Results))
	for _, rr := range parsed.Results {
		if rr.Index < 0 || rr.Index >= len(docs) {
			return nil, fmt.Errorf("rerank result index %d is out of range", rr.Index)
		}
		hits = append(hits, ragRerankHit{index: rr.Index, relevance: rr.RelevanceScore})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].relevance != hits[j].relevance {
			return hits[i].relevance > hits[j].relevance
		}
		return hits[i].index < hits[j].index
	})
	return hits, nil
}

type ragSearchResult struct {
	FileID   string  `json:"file_id"`
	Filename string  `json:"filename"`
	Score    float64 `json:"score"`
	Text     string  `json:"text"`
}

type ragRerankResult struct {
	FileID         string  `json:"file_id"`
	Filename       string  `json:"filename"`
	Score          float64 `json:"score"`
	RelevanceScore float64 `json:"relevance_score"`
	Text           string  `json:"text"`
}

// ragQuery answers a chat completion with retrieved excerpts injected as
// context. The chat call itself runs through serveChat so auth, limits,
// cooldown, loading signals and analytics behave exactly like /v1/chat/completions,
// with the protocol recorded as "rag".
func (s *Server) ragQuery(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w = withOverhead(w, started)
	store, ok := s.requireRagStore(w)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, ragQueryMaxBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", "body_unreadable", "request body could not be read")
		return
	}
	var bodyMap map[string]json.RawMessage
	if err := json.Unmarshal(body, &bodyMap); err != nil || bodyMap == nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
		return
	}

	// retrieval_config is checked key by key so a filter the hub cannot honour
	// is refused instead of being ignored and silently widening the search.
	rawRC, hasRC := bodyMap["retrieval_config"]
	trimmedRC := bytes.TrimSpace(rawRC)
	if !hasRC || len(trimmedRC) == 0 || string(trimmedRC) == "null" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "vector_store_required", "retrieval_config.vector_store_id is required")
		return
	}
	var rcMap map[string]json.RawMessage
	if err := json.Unmarshal(rawRC, &rcMap); err != nil || rcMap == nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "unsupported_field", "retrieval_config must be an object")
		return
	}
	rcKeys := make([]string, 0, len(rcMap))
	for key := range rcMap {
		rcKeys = append(rcKeys, key)
	}
	sort.Strings(rcKeys)
	for _, key := range rcKeys {
		switch key {
		case "vector_store_id", "top_k", "custom_llm_provider":
		default:
			writeError(w, http.StatusBadRequest, "invalid_request_error", "unsupported_field", "retrieval_config."+key+" is not supported")
			return
		}
	}
	var vectorStoreID string
	if raw, ok := rcMap["vector_store_id"]; ok {
		if err := json.Unmarshal(raw, &vectorStoreID); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request_error", "vector_store_required", "retrieval_config.vector_store_id must be a string")
			return
		}
	}
	vectorStoreID = strings.TrimSpace(vectorStoreID)
	if vectorStoreID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "vector_store_required", "retrieval_config.vector_store_id is required")
		return
	}
	topK := 0
	if raw, ok := rcMap["top_k"]; ok {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && string(trimmed) != "null" {
			if err := json.Unmarshal(raw, &topK); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "retrieval_config.top_k must be a number")
				return
			}
		}
	}
	if topK <= 0 {
		topK = ragDefaultTopK
	}

	if !rag.ValidStoreID(vectorStoreID) || !store.Has(vectorStoreID) {
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+vectorStoreID)
		return
	}
	meta, _, err := store.Get(vectorStoreID)
	if err != nil {
		if errors.Is(err, rag.ErrNotFound) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+vectorStoreID)
			return
		}
		slog.Warn("rag query store read failed", "store", vectorStoreID, "err", err)
		writeError(w, http.StatusInternalServerError, "api_error", "rag_query_failed", "the vector store could not be read")
		return
	}

	var rerankOpt struct {
		enabled bool
		model   string
		topN    int
	}
	if raw, ok := bodyMap["rerank"]; ok {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && string(trimmed) != "null" {
			var rr struct {
				Enabled bool   `json:"enabled"`
				Model   string `json:"model"`
				TopN    int    `json:"top_n"`
			}
			if err := json.Unmarshal(raw, &rr); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "rerank must be an object")
				return
			}
			rerankOpt.enabled = rr.Enabled
			rerankOpt.model = strings.TrimSpace(rr.Model)
			rerankOpt.topN = rr.TopN
		}
	}
	if rerankOpt.enabled && rerankOpt.model == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "rerank_model_required", "rerank.model is required when rerank is enabled")
		return
	}
	if rerankOpt.topN <= 0 {
		rerankOpt.topN = ragDefaultTopN
	}

	var msgs []map[string]json.RawMessage
	if raw, ok := bodyMap["messages"]; ok {
		if err := json.Unmarshal(raw, &msgs); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_query", "messages must be a JSON array")
			return
		}
	}
	query, ok := ragLastUserText(msgs)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_query", "the last user message has no text")
		return
	}

	var chatModel string
	if raw, ok := bodyMap["model"]; ok {
		if err := json.Unmarshal(raw, &chatModel); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
			return
		}
	}
	if !config.ValidModelID(chatModel) {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model is missing or not a model id")
		return
	}
	var stream bool
	if raw, ok := bodyMap["stream"]; ok {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && string(trimmed) != "null" {
			if err := json.Unmarshal(raw, &stream); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
				return
			}
		}
	}
	if stream {
		if cfg := s.configSnap(); cfg != nil && cfg.Gateway != nil && !cfg.Gateway.StreamingEnabled() {
			writeError(w, http.StatusBadRequest, "invalid_request_error", "streaming_disabled", "streaming responses are disabled in gateway settings")
			return
		}
	}

	if meta.EmbeddingModel == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "embedding_model_required", "the vector store has no embedding model")
		return
	}
	embedTarget, ok := s.resolveRagModel(w, r, meta.EmbeddingModel, "rag query embed", started)
	if !ok {
		return
	}
	embedVecs, _, err := s.ragEmbedTexts(r.Context(), embedTarget, []string{query})
	if err != nil {
		writeRagEmbedError(w, meta.EmbeddingModel, "rag_query_failed", err)
		return
	}
	qv := make([]float64, len(embedVecs[0]))
	for i, v := range embedVecs[0] {
		qv[i] = float64(v)
	}
	matches, err := store.Search(vectorStoreID, qv, topK)
	if err != nil {
		slog.Warn("rag query search failed", "store", vectorStoreID, "err", err)
		writeError(w, http.StatusBadGateway, "api_error", "rag_query_failed", "the vector store search failed")
		return
	}

	chosen := matches
	searchHidden := make([]ragSearchResult, 0, len(matches))
	for _, m := range matches {
		searchHidden = append(searchHidden, ragSearchResult{
			FileID: m.FileID, Filename: m.Filename, Score: m.Score, Text: m.Text,
		})
	}
	hidden := map[string]any{"search_results": searchHidden}
	if rerankOpt.enabled {
		rankTarget, ok := s.resolveRagModel(w, r, rerankOpt.model, "rag rerank", started)
		if !ok {
			return
		}
		if len(matches) == 0 {
			hidden["rerank_results"] = []ragRerankResult{}
		} else {
			docs := make([]string, len(matches))
			for i, m := range matches {
				docs[i] = m.Text
			}
			hits, err := s.ragRerank(r.Context(), rankTarget, query, docs, rerankOpt.topN)
			if err != nil {
				if errors.Is(err, errRagNotRerankModel) {
					writeError(w, http.StatusBadRequest, "invalid_request_error", "not_a_rerank_model", "model "+rerankOpt.model+" is not a rerank model")
					return
				}
				slog.Warn("rag rerank failed", "model", rerankOpt.model, "err", err)
				writeError(w, http.StatusBadGateway, "api_error", "rag_rerank_failed", "the rerank backend did not answer; see the modelmux log")
				return
			}
			seen := map[int]bool{}
			reranked := make([]rag.Match, 0, len(hits))
			rerankHidden := make([]ragRerankResult, 0, len(hits))
			for _, hit := range hits {
				if len(reranked) >= rerankOpt.topN {
					break
				}
				if seen[hit.index] {
					continue
				}
				seen[hit.index] = true
				m := matches[hit.index]
				reranked = append(reranked, m)
				rerankHidden = append(rerankHidden, ragRerankResult{
					FileID: m.FileID, Filename: m.Filename, Score: hit.relevance,
					RelevanceScore: hit.relevance, Text: m.Text,
				})
			}
			chosen = reranked
			hidden["rerank_results"] = rerankHidden
		}
	}

	msgs = ragAugmentMessages(msgs, chosen)
	rawMsgs, err := json.Marshal(msgs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "api_error", "rag_query_failed", "the chat request could not be built")
		return
	}
	bodyMap["messages"] = rawMsgs
	modelRaw, err := json.Marshal(chatModel)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "api_error", "rag_query_failed", "the chat request could not be built")
		return
	}
	bodyMap["model"] = modelRaw
	delete(bodyMap, "retrieval_config")
	delete(bodyMap, "rerank")
	newBody, err := json.Marshal(bodyMap)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "api_error", "rag_query_failed", "the chat request could not be built")
		return
	}
	s.serveChat(w, r, chatCall{
		Body:         newBody,
		Model:        chatModel,
		Stream:       stream,
		Protocol:     "rag",
		Started:      started,
		HiddenParams: hidden,
		CacheAllowed: false,
	})
}

func ragRawString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 {
		return ""
	}
	_ = json.Unmarshal(raw, &s)
	return s
}

// ragLastUserText returns the text of the last user turn, accepting either a
// string or an array of text parts as OpenAI clients send.
func ragLastUserText(msgs []map[string]json.RawMessage) (string, bool) {
	idx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if ragRawString(msgs[i]["role"]) == "user" {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", false
	}
	raw, ok := msgs[idx]["content"]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		return s, s != ""
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		texts := make([]string, 0, len(parts))
		for _, p := range parts {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				texts = append(texts, p.Text)
			}
		}
		joined := strings.TrimSpace(strings.Join(texts, "\n"))
		return joined, joined != ""
	}
	return "", false
}

const ragSystemInstruction = "Answer the user's question using the following excerpts from the retrieved documents. Cite them as [n] where relevant."

func ragBuildContext(matches []rag.Match) string {
	var b strings.Builder
	for i, m := range matches {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "[%d] (%s)\n%s", i+1, m.Filename, m.Text)
	}
	return b.String()
}

func ragCloneMessage(m map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ragAugmentMessages adds the numbered excerpts to the client's first system
// message when there is one, otherwise prepends a system message, keeping
// every client message in order.
func ragAugmentMessages(msgs []map[string]json.RawMessage, matches []rag.Match) []map[string]json.RawMessage {
	block := ragBuildContext(matches)
	out := make([]map[string]json.RawMessage, len(msgs))
	copy(out, msgs)
	if len(out) > 0 && ragRawString(out[0]["role"]) == "system" {
		if block == "" {
			return out
		}
		raw := out[0]["content"]
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			var parts []json.RawMessage
			if err := json.Unmarshal(trimmed, &parts); err == nil {
				partRaw, _ := json.Marshal(map[string]string{"type": "text", "text": block})
				parts = append(parts, partRaw)
				if encoded, err := json.Marshal(parts); err == nil {
					out[0] = ragCloneMessage(out[0])
					out[0]["content"] = encoded
					return out
				}
			}
		}
		var existing string
		if len(trimmed) > 0 {
			_ = json.Unmarshal(trimmed, &existing)
		}
		if existing != "" {
			existing += "\n\n" + block
		} else {
			existing = block
		}
		if encoded, err := json.Marshal(existing); err == nil {
			out[0] = ragCloneMessage(out[0])
			out[0]["content"] = encoded
		}
		return out
	}
	systemContent := ragSystemInstruction
	if block != "" {
		systemContent += "\n\n" + block
	}
	contentRaw, _ := json.Marshal(systemContent)
	sysMsg := map[string]json.RawMessage{
		"role":    json.RawMessage(`"system"`),
		"content": contentRaw,
	}
	return append([]map[string]json.RawMessage{sysMsg}, out...)
}

type ragVectorSearchResult struct {
	FileID     string                `json:"file_id"`
	Filename   string                `json:"filename"`
	Score      float64               `json:"score"`
	Attributes map[string]any        `json:"attributes"`
	Content    []ragVectorSearchText `json:"content"`
}

type ragVectorSearchText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (s *Server) vectorStoreSearch(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requireRagStore(w)
	if !ok {
		return
	}
	started := time.Now()
	r.Body = http.MaxBytesReader(w, r.Body, ragQueryMaxBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "body_too_large", "request body is too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request_error", "body_unreadable", "request body could not be read")
		return
	}
	var req struct {
		Query             string `json:"query"`
		MaxNumResults     int    `json:"max_num_results"`
		CustomLLMProvider string `json:"custom_llm_provider"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request body is not JSON")
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_query", "query is required")
		return
	}
	maxResults := req.MaxNumResults
	if maxResults == 0 {
		maxResults = ragDefaultTopN
	}
	if maxResults < 1 {
		maxResults = 1
	}
	if maxResults > ragDocumentLimit {
		maxResults = ragDocumentLimit
	}
	id := r.PathValue("id")
	if !rag.ValidStoreID(id) || !store.Has(id) {
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+id)
		return
	}
	meta, _, err := store.Get(id)
	if err != nil {
		if errors.Is(err, rag.ErrNotFound) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+id)
			return
		}
		slog.Warn("rag search store read failed", "store", id, "err", err)
		writeError(w, http.StatusInternalServerError, "api_error", "rag_search_failed", "the vector store could not be read")
		return
	}
	if meta.EmbeddingModel == "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "embedding_model_required", "the vector store has no embedding model")
		return
	}
	target, ok := s.resolveRagModel(w, r, meta.EmbeddingModel, "rag search", started)
	if !ok {
		return
	}
	keyName := keyNameFrom(r)
	var usage tokenUsage
	audit := func(status int) {
		usage.normalize()
		s.metrics.request(meta.EmbeddingModel, status)
		if usage.Total > 0 {
			s.modelLimits.recordTokens(meta.EmbeddingModel, usage.Total)
			if target.resolved != meta.EmbeddingModel {
				s.modelLimits.recordTokens(target.resolved, usage.Total)
			}
			s.recordKeyTokens(r, usage.Total)
		}
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    meta.EmbeddingModel,
			Target:   target.resolved,
			Backend:  target.b.Name(),
			Protocol: "rag_search",
			Status:   status,
			MS:       time.Since(started).Milliseconds(),
			Input:    usage.Input,
			Output:   usage.Output,
			Total:    usage.Total,
			CostUSD:  s.costFor(s.configSnap(), target.resolved, meta.EmbeddingModel, usage.Input, usage.Output),
			Rejected: status == http.StatusTooManyRequests,
		})
		slog.Info("request",
			"key", keyName,
			"model", meta.EmbeddingModel,
			"kind", "rag_search",
			"backend", target.b.Name(),
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"req_bytes", len(body))
	}
	vecs, u, err := s.ragEmbedTexts(r.Context(), target, []string{query})
	if err != nil {
		if errors.Is(err, errRagNotEmbeddingModel) {
			audit(http.StatusBadRequest)
			writeRagEmbedError(w, meta.EmbeddingModel, "rag_search_failed", err)
			return
		}
		slog.Warn("rag search embedding failed", "model", meta.EmbeddingModel, "err", err)
		audit(http.StatusBadGateway)
		writeError(w, http.StatusBadGateway, "api_error", "rag_search_failed", "the embedding backend did not answer; see the modelmux log")
		return
	}
	usage = u
	qv := make([]float64, len(vecs[0]))
	for i, v := range vecs[0] {
		qv[i] = float64(v)
	}
	matches, err := store.Search(id, qv, maxResults)
	if err != nil {
		slog.Warn("rag search failed", "store", id, "err", err)
		audit(http.StatusBadGateway)
		writeError(w, http.StatusBadGateway, "api_error", "rag_search_failed", "the vector store search failed")
		return
	}
	data := make([]ragVectorSearchResult, 0, len(matches))
	for _, m := range matches {
		data = append(data, ragVectorSearchResult{
			FileID:     m.FileID,
			Filename:   m.Filename,
			Score:      m.Score,
			Attributes: map[string]any{},
			Content:    []ragVectorSearchText{{Type: "text", Text: m.Text}},
		})
	}
	audit(http.StatusOK)
	writeJSON(w, struct {
		Object      string                  `json:"object"`
		SearchQuery []string                `json:"search_query"`
		Data        []ragVectorSearchResult `json:"data"`
		HasMore     bool                    `json:"has_more"`
		NextPage    *string                 `json:"next_page"`
	}{
		Object:      "vector_store.search_results.page",
		SearchQuery: []string{query},
		Data:        data,
		HasMore:     false,
		NextPage:    nil,
	})
}

type ragStoreRow struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	EmbeddingModel string `json:"embedding_model"`
	Files          int    `json:"files"`
	Chunks         int    `json:"chunks"`
	Bytes          int64  `json:"bytes"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type ragFileRow struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	Bytes     int64  `json:"bytes"`
	Chunks    int    `json:"chunks"`
	CreatedAt string `json:"created_at"`
}

type ragStoreDetail struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	EmbeddingModel string       `json:"embedding_model"`
	Files          []ragFileRow `json:"files"`
	Chunks         int          `json:"chunks"`
	Bytes          int64        `json:"bytes"`
	CreatedAt      string       `json:"created_at"`
	UpdatedAt      string       `json:"updated_at"`
}

func ragRFC3339(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func (s *Server) ragStores(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requireRagStore(w)
	if !ok {
		return
	}
	metas := store.List()
	rows := make([]ragStoreRow, 0, len(metas))
	for _, m := range metas {
		rows = append(rows, ragStoreRow{
			ID:             m.ID,
			Name:           m.Name,
			EmbeddingModel: m.EmbeddingModel,
			Files:          len(m.Files),
			Chunks:         m.Chunks,
			Bytes:          m.Bytes,
			CreatedAt:      ragRFC3339(m.CreatedAt),
			UpdatedAt:      ragRFC3339(m.UpdatedAt),
		})
	}
	writeJSON(w, struct {
		Stores []ragStoreRow `json:"stores"`
	}{Stores: rows})
}

func (s *Server) ragStoreGet(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requireRagStore(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !rag.ValidStoreID(id) {
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+id)
		return
	}
	meta, _, err := store.Get(id)
	if err != nil {
		if errors.Is(err, rag.ErrNotFound) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+id)
			return
		}
		slog.Warn("rag store read failed", "store", id, "err", err)
		writeError(w, http.StatusInternalServerError, "api_error", "rag_store_failed", "the vector store could not be read")
		return
	}
	files := make([]ragFileRow, 0, len(meta.Files))
	for _, f := range meta.Files {
		files = append(files, ragFileRow{
			ID:        f.ID,
			Filename:  f.Filename,
			Bytes:     f.Bytes,
			Chunks:    f.Chunks,
			CreatedAt: ragRFC3339(f.CreatedAt),
		})
	}
	writeJSON(w, ragStoreDetail{
		ID:             meta.ID,
		Name:           meta.Name,
		EmbeddingModel: meta.EmbeddingModel,
		Files:          files,
		Chunks:         meta.Chunks,
		Bytes:          meta.Bytes,
		CreatedAt:      ragRFC3339(meta.CreatedAt),
		UpdatedAt:      ragRFC3339(meta.UpdatedAt),
	})
}

func (s *Server) ragStoreDelete(w http.ResponseWriter, r *http.Request) {
	store, ok := s.requireRagStore(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !rag.ValidStoreID(id) {
		writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+id)
		return
	}
	if err := store.Delete(id); err != nil {
		if errors.Is(err, rag.ErrNotFound) {
			writeError(w, http.StatusNotFound, "invalid_request_error", "no_such_store", "no vector store with id "+id)
			return
		}
		slog.Warn("rag store delete failed", "store", id, "err", err)
		writeError(w, http.StatusInternalServerError, "api_error", "rag_delete_failed", "the vector store could not be deleted")
		return
	}
	writeJSON(w, struct {
		Deleted string `json:"deleted"`
	}{Deleted: id})
}
