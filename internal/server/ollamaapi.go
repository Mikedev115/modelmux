package server

// Ollama's own API, translated onto the routes the hub already serves. A
// client written for Ollama can point at this hub and keep chatting; each
// request is translated one way, and a field this layer cannot carry is
// refused with a reason instead of being dropped in silence.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// ollamaChatBody is the union of /api/chat and /api/generate. Prompt belongs to
// generate, Messages to chat, and everything else is shared.
type ollamaChatBody struct {
	Model    string `json:"model"`
	Messages []struct {
		Role       string            `json:"role"`
		Content    string            `json:"content"`
		Images     []string          `json:"images"`
		ToolCalls  []json.RawMessage `json:"tool_calls"`
		ToolCallID string            `json:"tool_call_id"`
		ToolName   string            `json:"tool_name"`
	} `json:"messages"`
	Prompt  string          `json:"prompt"`
	System  string          `json:"system"`
	Stream  *bool           `json:"stream"`
	Format  json.RawMessage `json:"format"`
	Options map[string]any  `json:"options"`
	Tools   json.RawMessage `json:"tools"`
}

func (s *Server) ollamaVersion(w http.ResponseWriter, r *http.Request) {
	writeJSONStatus(w, http.StatusOK, map[string]string{"version": s.version})
}

func (s *Server) ollamaTags(w http.ResponseWriter, r *http.Request) {
	list, _, errs := s.allModels(r.Context())
	for _, err := range errs {
		slog.Warn("tags: backend failed", "err", err)
	}
	if n := len(s.backendList()); len(errs) == n && n > 0 {
		writeOllamaError(w, http.StatusBadGateway, "no backend could be listed; see the modelmux log")
		return
	}
	list = s.visible(r, list)
	models := make([]map[string]any, 0, len(list))
	for _, m := range list {
		models = append(models, map[string]any{
			"name": m.ID, "model": m.ID, "digest": ollamaDigest(m),
			"size":    m.SizeBytes,
			"details": map[string]any{"format": "gguf", "quantization_level": m.Quant},
		})
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"models": models})
}

// ollamaShow answers the facts an Ollama client asks for before a run: the
// details line, the capabilities, and the context length. The template is
// empty because this hub renders no prompt itself — the backend it routes to
// owns the chat template, and a second copy here could only disagree with it.
func (s *Server) ollamaShow(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeOllamaError(w, http.StatusBadRequest, "request body could not be read")
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &req); err != nil || !config.ValidModelID(req.Model) {
		writeOllamaError(w, http.StatusBadRequest, "model is missing or not a model id")
		return
	}
	// The client may know the model by a selector or an alias; the facts it
	// asks for are the chosen model's, and the answer echoes the id it sent.
	model := s.target(r.Context(), req.Model)
	list, _, _ := s.allModels(r.Context())
	list = s.visible(r, list)
	for _, m := range list {
		if m.ID != model {
			continue
		}
		writeJSONStatus(w, http.StatusOK, map[string]any{
			"model":        req.Model,
			"template":     "",
			"capabilities": m.Capabilities,
			"details": map[string]any{
				"format": "gguf", "quantization_level": m.Quant,
			},
			"model_info": map[string]any{"general.context_length": m.ContextLength},
		})
		return
	}
	writeOllamaError(w, http.StatusNotFound, "model "+req.Model+" not found")
}

func (s *Server) ollamaPS(w http.ResponseWriter, r *http.Request) {
	list, _, _ := s.allModels(r.Context())
	list = s.visible(r, list)
	models := make([]map[string]any, 0, len(list))
	for _, m := range list {
		if !m.Loaded {
			continue
		}
		models = append(models, map[string]any{"name": m.ID, "model": m.ID, "digest": ollamaDigest(m), "size": m.SizeBytes})
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) ollamaChat(w http.ResponseWriter, r *http.Request) {
	s.ollamaChatLike(w, r, false)
}

func (s *Server) ollamaGenerate(w http.ResponseWriter, r *http.Request) {
	s.ollamaChatLike(w, r, true)
}

// ollamaChatLike is the whole of /api/chat and /api/generate: one question,
// the OpenAI body the hub already routes, and the answer written back in the
// shape the two Ollama routes use.
func (s *Server) ollamaChatLike(w http.ResponseWriter, r *http.Request, generate bool) {
	started := time.Now()
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeOllamaError(w, http.StatusRequestEntityTooLarge, "request body is too large")
			return
		}
		writeOllamaError(w, http.StatusBadRequest, "request body could not be read")
		return
	}

	var req ollamaChatBody
	if err := json.Unmarshal(body, &req); err != nil {
		writeOllamaError(w, http.StatusBadRequest, "request body is not JSON")
		return
	}
	if !config.ValidModelID(req.Model) {
		writeOllamaError(w, http.StatusBadRequest, "model is missing or not a model id")
		return
	}
	// Routing follows the model a selector or an alias names. The answer and the
	// log line keep the id the client sent: it is the one its own user is
	// looking at.
	model := s.target(r.Context(), req.Model)

	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}
	messages := make([]map[string]any, 0, len(req.Messages)+1)
	if req.System != "" {
		messages = append(messages, map[string]any{"role": "system", "content": req.System})
	}
	if generate {
		messages = append(messages, map[string]any{"role": "user", "content": req.Prompt})
	} else {
		for _, m := range req.Messages {
			msg := map[string]any{"role": m.Role}
			if len(m.Images) > 0 {
				parts := make([]map[string]any, 0, len(m.Images)+1)
				if m.Content != "" {
					parts = append(parts, map[string]any{"type": "text", "text": m.Content})
				}
				for _, img := range m.Images {
					url := img
					if !strings.HasPrefix(url, "data:") && !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
						url = "data:image/jpeg;base64," + img
					}
					parts = append(parts, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": url},
					})
				}
				msg["content"] = parts
			} else {
				msg["content"] = m.Content
			}
			if len(m.ToolCalls) > 0 {
				var calls []any
				for _, tc := range m.ToolCalls {
					var v any
					if err := json.Unmarshal(tc, &v); err == nil {
						calls = append(calls, v)
					}
				}
				if len(calls) > 0 {
					msg["tool_calls"] = calls
				}
			}
			if m.ToolCallID != "" {
				msg["tool_call_id"] = m.ToolCallID
			}
			if m.ToolName != "" {
				msg["name"] = m.ToolName
			}
			messages = append(messages, msg)
		}
	}
	payload := map[string]any{"model": model, "messages": messages, "stream": stream}
	if len(req.Tools) > 0 && strings.TrimSpace(string(req.Tools)) != "null" && strings.TrimSpace(string(req.Tools)) != "[]" {
		var tools any
		if err := json.Unmarshal(req.Tools, &tools); err == nil {
			payload["tools"] = tools
		}
	}
	for k, v := range ollamaOptions(req.Options) {
		payload[k] = v
	}
	if rf := ollamaFormat(req.Format); rf != nil {
		payload["response_format"] = rf
	}
	if stream {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}
	sent, err := json.Marshal(payload)
	if err != nil {
		writeOllamaError(w, http.StatusBadRequest, "request could not be translated")
		return
	}

	cands, err := s.chatCandidates(r, model, sent)
	if err != nil {
		switch {
		case errors.Is(err, backend.ErrUnknownModel):
			writeOllamaError(w, http.StatusNotFound, "no backend serves model "+req.Model)
		case errors.Is(err, errKeyScope):
			writeOllamaError(w, http.StatusForbidden, "this key may not reach the backend that serves "+req.Model)
		case errors.Is(err, errModelScope):
			writeOllamaError(w, http.StatusForbidden, "this key may not reach model "+req.Model)
		case errors.Is(err, errDailyLimit):
			writeOllamaError(w, http.StatusTooManyRequests, "this key has used its daily requests to remote backends")
		case errors.Is(err, errPaused):
			s.writePausedOllama(w, r, req.Model, started)
		default:
			slog.Warn("ollama resolve failed", "model", req.Model, "err", err)
			writeOllamaError(w, http.StatusBadGateway, "a backend could not be reached; see the modelmux log")
		}
		return
	}

	inflightID, ctx2, done := s.inflight.track(r.Context(), cands[0].id)
	defer done()
	r = r.WithContext(ctx2)

	resp, chosen, skipped, err := s.openChat(r, model, cands, sent)
	keyName := keyNameFrom(r)
	servedBy := ""
	if chosen.b != nil {
		servedBy = chosen.b.Name()
	}
	var usage tokenUsage
	targetID := chosen.id
	if targetID == "" {
		targetID = model
	}
	audit := func(status int) {
		usage.normalize()
		s.observeAnswered(chosen.id, status, started)
		s.metrics.request(req.Model, status)
		if usage.Total > 0 {
			s.modelLimits.recordTokens(req.Model, usage.Total)
			if chosen.id != "" && chosen.id != req.Model {
				s.modelLimits.recordTokens(chosen.id, usage.Total)
			}
			s.recordKeyTokens(r, usage.Total)
		}
		s.analytics.record(usageEvent{
			Key:      keyName,
			Model:    req.Model,
			Target:   targetID,
			Backend:  servedBy,
			Protocol: "ollama",
			Status:   status,
			MS:       time.Since(started).Milliseconds(),
			Input:    usage.Input,
			Output:   usage.Output,
			Total:    usage.Total,
			CostUSD:  s.costFor(s.configSnap(), targetID, req.Model, usage.Input, usage.Output),
			Rejected: status == http.StatusTooManyRequests,
		})
		slog.Info("request", "key", keyName, "model", req.Model, "kind", "ollama", "inflight", inflightID, "backend", servedBy, "status", status, "ms", time.Since(started).Milliseconds(), "req_bytes", len(body), "in_tokens", usage.Input, "out_tokens", usage.Output)
	}
	if err != nil {
		if errors.Is(err, backend.ErrNoBudget) {
			audit(http.StatusServiceUnavailable)
			writeOllamaError(w, http.StatusServiceUnavailable, "the model does not fit in this backend's memory budget")
			return
		}
		var full *concurrencyError
		if errors.As(err, &full) {
			w.Header().Set("Retry-After", "1")
			audit(http.StatusTooManyRequests)
			writeOllamaError(w, http.StatusTooManyRequests, full.Error())
			return
		}
		var mlim *modelLimitError
		if errors.As(err, &mlim) {
			w.Header().Set("Retry-After", retryAfterErr(err))
			audit(http.StatusTooManyRequests)
			writeOllamaError(w, http.StatusTooManyRequests, mlim.Error())
			return
		}
		var cool *coolingError
		if errors.As(err, &cool) {
			w.Header().Set("Retry-After", retryAfterErr(err))
			audit(http.StatusServiceUnavailable)
			writeOllamaError(w, http.StatusServiceUnavailable, cool.Error())
			return
		}
		slog.Warn("ollama chat failed", "model", req.Model, "skipped", skipped, "err", err)
		audit(http.StatusBadGateway)
		writeOllamaError(w, http.StatusBadGateway, "the backend did not answer; see the modelmux log")
		return
	}
	defer resp.Body.Close()
	defer func() { audit(resp.StatusCode) }()

	w.Header().Set("X-Modelmux-Backend", sanitizeHeader(chosen.b.Name()))
	if resp.StatusCode != http.StatusOK {
		writeOllamaUpstream(w, resp)
		return
	}
	if stream {
		usage = s.ollamaStream(w, resp.Body, req.Model, started, generate)
		return
	}
	usage = s.ollamaAnswer(w, resp.Body, req.Model, started, generate)
}

// ollamaStream writes one NDJSON object per delta, which is what an Ollama
// client reads: done stays false until the last object carries the totals.
func (s *Server) ollamaStream(w http.ResponseWriter, body io.Reader, model string, started time.Time, generate bool) tokenUsage {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	write := func(v any) bool {
		if err := enc.Encode(v); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 8<<20)
	var usage tokenUsage
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if chunk.Usage != nil {
			if chunk.Usage.PromptTokens > 0 {
				usage.Input = chunk.Usage.PromptTokens
			}
			if chunk.Usage.CompletionTokens > 0 {
				usage.Output = chunk.Usage.CompletionTokens
			}
			if chunk.Usage.TotalTokens > 0 {
				usage.Total = chunk.Usage.TotalTokens
			}
			usage.normalize()
		}
		for _, ch := range chunk.Choices {
			text := ch.Delta.Content
			if text == "" && ch.Delta.Reasoning == "" {
				continue
			}
			item := map[string]any{"model": model, "created_at": ollamaTime(started), "done": false}
			if generate {
				item["response"] = text
				if ch.Delta.Reasoning != "" {
					item["thinking"] = ch.Delta.Reasoning
				}
			} else {
				message := map[string]any{"role": "assistant", "content": text}
				if ch.Delta.Reasoning != "" {
					message["thinking"] = ch.Delta.Reasoning
				}
				item["message"] = message
			}
			if !write(item) {
				return usage
			}
		}
	}
	final := map[string]any{
		"model": model, "created_at": ollamaTime(started), "done": true,
		"done_reason": "stop", "total_duration": time.Since(started).Nanoseconds(),
	}
	if generate {
		final["response"] = ""
	} else {
		final["message"] = map[string]any{"role": "assistant", "content": ""}
	}
	if usage.Input > 0 {
		final["prompt_eval_count"] = usage.Input
	}
	if usage.Output > 0 {
		final["eval_count"] = usage.Output
	}
	_ = write(final)
	return usage
}

func (s *Server) ollamaAnswer(w http.ResponseWriter, body io.Reader, model string, started time.Time, generate bool) tokenUsage {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBody))
	if err != nil {
		writeOllamaError(w, http.StatusBadGateway, "the backend answer could not be read")
		return tokenUsage{}
	}
	var up struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				Reasoning string `json:"reasoning"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &up); err != nil || len(up.Choices) == 0 {
		writeOllamaError(w, http.StatusBadGateway, "the backend answered a shape this route cannot translate")
		return tokenUsage{}
	}
	content, thinking := up.Choices[0].Message.Content, up.Choices[0].Message.Reasoning
	reason := "stop"
	if up.Choices[0].FinishReason == "length" {
		reason = "length"
	}
	out := map[string]any{
		"model": model, "created_at": ollamaTime(started), "done": true,
		"done_reason": reason, "total_duration": time.Since(started).Nanoseconds(),
	}
	if generate {
		out["response"] = content
		if thinking != "" {
			out["thinking"] = thinking
		}
	} else {
		message := map[string]any{"role": "assistant", "content": content}
		if thinking != "" {
			message["thinking"] = thinking
		}
		out["message"] = message
	}
	var usage tokenUsage
	if up.Usage != nil {
		out["prompt_eval_count"] = up.Usage.PromptTokens
		out["eval_count"] = up.Usage.CompletionTokens
		usage = tokenUsage{Input: up.Usage.PromptTokens, Output: up.Usage.CompletionTokens, Total: up.Usage.TotalTokens}
		usage.normalize()
	}
	writeJSONStatus(w, http.StatusOK, out)
	return usage
}

// ollamaOptions maps the sampling options both APIs share. Runtime options
// such as num_ctx or num_thread are the backend's business and have no field
// on the OpenAI shape, so they stay out of this translation.
func ollamaOptions(opts map[string]any) map[string]any {
	out := map[string]any{}
	pairs := map[string]string{
		"temperature": "temperature", "top_p": "top_p", "seed": "seed",
		"num_predict": "max_tokens", "presence_penalty": "presence_penalty",
		"frequency_penalty": "frequency_penalty",
	}
	for from, to := range pairs {
		if v, ok := opts[from]; ok {
			out[to] = v
		}
	}
	if v, ok := opts["stop"]; ok {
		out["stop"] = v
	}
	return out
}

// ollamaFormat carries Ollama's "json" or JSON-schema format onto OpenAI's
// response_format. A schema is an object; the bare string "json" asks for any
// JSON object.
func ollamaFormat(format json.RawMessage) map[string]any {
	if len(format) == 0 {
		return nil
	}
	var text string
	if json.Unmarshal(format, &text) == nil {
		if text == "json" {
			return map[string]any{"type": "json_object"}
		}
		return nil
	}
	var schema map[string]any
	if json.Unmarshal(format, &schema) == nil {
		return map[string]any{"type": "json_schema", "json_schema": map[string]any{"schema": schema}}
	}
	return nil
}

// ollamaDigest is the version id an Ollama client prints and slices. A backend
// that stores no digest gets a stable id derived from what this hub knows —
// never a content hash it did not compute — so the client has a string where
// its own table expects one.
func ollamaDigest(m backend.ModelInfo) string {
	if len(m.Digest) >= 12 {
		return m.Digest
	}
	sum := sha256.Sum256([]byte(m.Backend + "\x00" + m.ID + "\x00" + strconv.FormatInt(m.SizeBytes, 10)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func ollamaTime(start time.Time) string {
	return start.UTC().Format(time.RFC3339Nano)
}

func writeOllamaError(w http.ResponseWriter, status int, message string) {
	writeJSONStatus(w, status, map[string]string{"error": message})
}

// writeOllamaUpstream turns a backend's refusal into the one object an Ollama
// client reads: {"error": "…"}.
func writeOllamaUpstream(w http.ResponseWriter, resp *http.Response) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	message := ""
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		message = e.Error.Message
	}
	if message == "" {
		message = strings.TrimSpace(string(raw))
	}
	if message == "" {
		message = resp.Status
	}
	if len(message) > 300 {
		message = message[:300]
	}
	writeJSONStatus(w, resp.StatusCode, map[string]string{"error": message})
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
