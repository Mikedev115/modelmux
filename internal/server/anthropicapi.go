package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// Anthropic Messages API adapter (POST /v1/messages).
// Every provider pooled inside the hub (Ollama, llama.cpp, Anthropic, Google,
// OpenAI, remote modelmux nodes) is reachable through this single endpoint:
// inbound Anthropic requests are converted into the hub's canonical OpenAI
// request shape, routed through the exact same scope/limit/fallback pipeline,
// and translated back to Anthropic Messages JSON or SSE events.

type anthropicRequest struct {
	Model         string             `json:"model"`
	MaxTokens     int                `json:"max_tokens"`
	System        json.RawMessage    `json:"system"`
	Messages      []anthropicMessage `json:"messages"`
	Stream        bool               `json:"stream"`
	Temperature   *float64           `json:"temperature"`
	TopP          *float64           `json:"top_p"`
	StopSequences []string           `json:"stop_sequences"`
	Tools         []anthropicTool    `json:"tools"`
	ToolChoice    json.RawMessage    `json:"tool_choice"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type anthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	Source    *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
		URL       string `json:"url"`
	} `json:"source,omitempty"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func (s *Server) anthropicMessages(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w = withOverhead(w, started)
	if cfg := s.configSnap(); cfg != nil && !cfg.AnthropicEnabled() {
		writeAnthropicError(w, http.StatusForbidden, "permission_error", "Anthropic Messages API endpoint is disabled in gateway settings")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeAnthropicError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "request body is too large")
			return
		}
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "request body could not be read")
		return
	}

	var req anthropicRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "request body is not JSON")
		return
	}
	if !config.ValidModelID(req.Model) {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "model is missing or not a model id")
		return
	}
	if req.Stream {
		if cfg := s.configSnap(); cfg != nil && cfg.Gateway != nil && !cfg.Gateway.StreamingEnabled() {
			writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "streaming responses are disabled in gateway settings")
			return
		}
	}

	model := s.target(r.Context(), req.Model)
	oaiPayload, err := anthropicToOpenAI(&req, model)
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	oaiPayload = s.applyModelDefaults(model, oaiPayload)

	cands, err := s.chatCandidates(r, model, oaiPayload)
	if err != nil {
		switch {
		case errors.Is(err, errModelDisabled):
			writeAnthropicError(w, http.StatusForbidden, "permission_error", "model "+req.Model+" is disabled on this gateway")
		case errors.Is(err, backend.ErrUnknownModel):
			writeAnthropicError(w, http.StatusNotFound, "not_found_error", "no backend serves model "+req.Model)
		case errors.Is(err, errKeyScope):
			writeAnthropicError(w, http.StatusForbidden, "permission_error", "this key may not reach the backend that serves "+req.Model)
		case errors.Is(err, errModelScope):
			writeAnthropicError(w, http.StatusForbidden, "permission_error", "this key may not reach model "+req.Model)
		case errors.Is(err, errDailyLimit):
			writeAnthropicError(w, http.StatusTooManyRequests, "rate_limit_error", "this key has used its daily requests to remote backends")
		case errors.Is(err, errPaused):
			s.metrics.request(req.Model, http.StatusServiceUnavailable)
			s.analytics.record(usageEvent{Key: keyNameFrom(r), Model: req.Model, Target: model, Protocol: "anthropic", Status: http.StatusServiceUnavailable, MS: time.Since(started).Milliseconds()})
			w.Header().Set("Retry-After", "30")
			writeAnthropicError(w, http.StatusServiceUnavailable, "overloaded_error", "the hub is paused")
		default:
			slog.Warn("anthropic resolve failed", "model", req.Model, "err", err)
			writeAnthropicError(w, http.StatusBadGateway, "api_error", "a backend could not be reached; see the modelmux log")
		}
		return
	}

	inflightID, ctx2, done := s.inflight.track(r.Context(), cands[0].id)
	defer done()
	r = r.WithContext(ctx2)

	if req.Stream {
		oaiPayload = ensureIncludeUsage(oaiPayload)
	}
	markOverhead(w, started)
	resp, chosen, skipped, err := s.openChat(r, model, cands, oaiPayload)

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
	audit := func(status int, rejected bool) {
		usage.normalize()
		if !rejected {
			s.observeAnswered(chosen.id, status, started)
		}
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
			Protocol: "anthropic",
			Status:   status,
			MS:       time.Since(started).Milliseconds(),
			Input:    usage.Input,
			Output:   usage.Output,
			Total:    usage.Total,
			CostUSD:  s.costFor(s.configSnap(), targetID, req.Model, usage.Input, usage.Output),
			Rejected: rejected,
		})
		slog.Info("request",
			"key", keyName,
			"model", req.Model,
			"kind", "anthropic",
			"inflight", inflightID,
			"served_as", chosen.id,
			"backend", servedBy,
			"status", status,
			"ms", time.Since(started).Milliseconds(),
			"in_tokens", usage.Input,
			"out_tokens", usage.Output)
	}

	if err != nil {
		f := failChat(err)
		audit(f.status, f.status == http.StatusTooManyRequests)
		if f.status == http.StatusTooManyRequests || f.code == "backend_cooling" {
			w.Header().Set("Retry-After", retryAfterErr(err))
		}
		if f.status == http.StatusBadGateway {
			slog.Warn("anthropic chat failed", "model", req.Model, "skipped", skipped, "err", err)
		}
		writeAnthropicError(w, f.status, f.typ, f.message)
		return
	}
	defer resp.Body.Close()

	if len(skipped) > 0 {
		slog.Info("route fell back", "model", req.Model, "chosen", chosen.id, "backend", servedBy, "skipped", skipped)
	}
	w.Header().Set("X-Modelmux-Backend", sanitizeHeader(servedBy))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if resp.StatusCode != http.StatusOK {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		audit(resp.StatusCode, resp.StatusCode == http.StatusTooManyRequests)
		msg := strings.TrimSpace(string(rawErr))
		if msg == "" {
			msg = "upstream backend returned HTTP " + fmt.Sprint(resp.StatusCode)
		}
		writeAnthropicError(w, resp.StatusCode, "api_error", msg)
		return
	}

	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		usage = streamOpenAIToAnthropic(w, resp.Body, req.Model)
		audit(http.StatusOK, false)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		audit(http.StatusBadGateway, false)
		writeAnthropicError(w, http.StatusBadGateway, "api_error", "failed reading backend response")
		return
	}
	if int64(len(raw)) > maxResponseBody {
		audit(http.StatusBadGateway, false)
		writeAnthropicError(w, http.StatusBadGateway, "api_error", "backend response exceeded size limit")
		return
	}
	ans, u, err := openAIToAnthropicJSON(raw, req.Model)
	if err != nil {
		audit(http.StatusBadGateway, false)
		writeAnthropicError(w, http.StatusBadGateway, "api_error", "backend response could not be translated")
		return
	}
	usage = u
	audit(http.StatusOK, false)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ans)
}

func anthropicToOpenAI(req *anthropicRequest, targetModel string) ([]byte, error) {
	messages := make([]map[string]any, 0, len(req.Messages)+1)
	if len(req.System) > 0 && strings.TrimSpace(string(req.System)) != "null" {
		if sysText := extractAnthropicText(req.System); sysText != "" {
			messages = append(messages, map[string]any{"role": "system", "content": sysText})
		}
	}

	for _, m := range req.Messages {
		role := m.Role
		if role == "" {
			role = "user"
		}
		rawContent := strings.TrimSpace(string(m.Content))
		if rawContent == "" || rawContent == "null" {
			messages = append(messages, map[string]any{"role": role, "content": ""})
			continue
		}
		// Simple string content
		if rawContent[0] == '"' {
			var s string
			if err := json.Unmarshal(m.Content, &s); err != nil {
				return nil, fmt.Errorf("invalid message content: %w", err)
			}
			messages = append(messages, map[string]any{"role": role, "content": s})
			continue
		}

		var blocks []anthropicBlock
		if err := json.Unmarshal(m.Content, &blocks); err != nil {
			return nil, fmt.Errorf("invalid content blocks: %w", err)
		}

		var textParts []string
		var multiParts []map[string]any
		hasImage := false
		var toolCalls []map[string]any
		var toolResults []map[string]any

		for _, blk := range blocks {
			switch blk.Type {
			case "text":
				textParts = append(textParts, blk.Text)
				multiParts = append(multiParts, map[string]any{"type": "text", "text": blk.Text})
			case "image":
				if blk.Source != nil {
					hasImage = true
					imgURL := blk.Source.URL
					if blk.Source.Type == "base64" && blk.Source.Data != "" {
						mt := blk.Source.MediaType
						if mt == "" {
							mt = "image/png"
						}
						imgURL = "data:" + mt + ";base64," + blk.Source.Data
					}
					if imgURL != "" {
						multiParts = append(multiParts, map[string]any{
							"type":      "image_url",
							"image_url": map[string]any{"url": imgURL},
						})
					}
				}
			case "tool_use":
				args := "{}"
				if len(blk.Input) > 0 {
					args = string(blk.Input)
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   blk.ID,
					"type": "function",
					"function": map[string]any{
						"name":      blk.Name,
						"arguments": args,
					},
				})
			case "tool_result":
				toolResults = append(toolResults, map[string]any{
					"role":         "tool",
					"tool_call_id": blk.ToolUseID,
					"content":      extractAnthropicText(blk.Content),
				})
			}
		}

		if len(toolResults) > 0 {
			messages = append(messages, toolResults...)
		}
		if len(toolCalls) > 0 {
			msg := map[string]any{
				"role":       "assistant",
				"content":    strings.Join(textParts, "\n"),
				"tool_calls": toolCalls,
			}
			messages = append(messages, msg)
		} else if hasImage {
			messages = append(messages, map[string]any{"role": role, "content": multiParts})
		} else if len(textParts) > 0 || len(toolResults) == 0 {
			messages = append(messages, map[string]any{"role": role, "content": strings.Join(textParts, "\n")})
		}
	}

	payload := map[string]any{
		"model":    targetModel,
		"messages": messages,
		"stream":   req.Stream,
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	if len(req.StopSequences) > 0 {
		payload["stop"] = req.StopSequences
	}
	if len(req.Tools) > 0 {
		oaiTools := make([]map[string]any, 0, len(req.Tools))
		for _, tool := range req.Tools {
			fn := map[string]any{"name": tool.Name}
			if tool.Description != "" {
				fn["description"] = tool.Description
			}
			if len(tool.InputSchema) > 0 {
				var schema any
				if err := json.Unmarshal(tool.InputSchema, &schema); err == nil {
					fn["parameters"] = schema
				}
			}
			oaiTools = append(oaiTools, map[string]any{"type": "function", "function": fn})
		}
		payload["tools"] = oaiTools
	}
	if len(req.ToolChoice) > 0 && strings.TrimSpace(string(req.ToolChoice)) != "null" {
		var tc struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(req.ToolChoice, &tc); err == nil {
			switch tc.Type {
			case "auto":
				payload["tool_choice"] = "auto"
			case "any":
				payload["tool_choice"] = "required"
			case "tool":
				if tc.Name != "" {
					payload["tool_choice"] = map[string]any{
						"type":     "function",
						"function": map[string]any{"name": tc.Name},
					}
				}
			}
		}
	}

	return json.Marshal(payload)
}

func extractAnthropicText(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if s[0] == '"' {
		var txt string
		if err := json.Unmarshal(raw, &txt); err == nil {
			return txt
		}
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(raw, &blocks); err == nil {
		var parts []string
		for _, b := range blocks {
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return s
}

func mapFinishReasonToAnthropic(reason string) string {
	switch reason {
	case "length":
		return "max_tokens"
	case "tool_calls":
		return "tool_use"
	case "stop", "":
		return "end_turn"
	default:
		return "end_turn"
	}
}

func openAIToAnthropicJSON(raw []byte, reqModel string) ([]byte, tokenUsage, error) {
	var oai struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &oai); err != nil {
		return nil, tokenUsage{}, err
	}
	usage := extractJSONUsage(raw)
	content := make([]map[string]any, 0, 2)
	stopReason := "end_turn"
	if len(oai.Choices) > 0 {
		ch := oai.Choices[0]
		stopReason = mapFinishReasonToAnthropic(ch.FinishReason)
		if ch.Message.Content != "" {
			content = append(content, map[string]any{"type": "text", "text": ch.Message.Content})
		}
		for i, tc := range ch.Message.ToolCalls {
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("toolu_%d", i+1)
			}
			var input any = map[string]any{}
			if strings.TrimSpace(tc.Function.Arguments) != "" {
				var parsed any
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &parsed); err == nil {
					input = parsed
				}
			}
			content = append(content, map[string]any{
				"type":  "tool_use",
				"id":    id,
				"name":  tc.Function.Name,
				"input": input,
			})
		}
	}
	if len(content) == 0 {
		content = append(content, map[string]any{"type": "text", "text": ""})
	}
	id := oai.ID
	if id == "" {
		id = fmt.Sprintf("msg_%d", time.Now().UnixNano())
	}
	out := map[string]any{
		"id":            id,
		"type":          "message",
		"role":          "assistant",
		"model":         reqModel,
		"content":       content,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage": map[string]int{
			"input_tokens":  usage.Input,
			"output_tokens": usage.Output,
		},
	}
	b, err := json.Marshal(out)
	return b, usage, err
}

func streamOpenAIToAnthropic(w http.ResponseWriter, body io.Reader, reqModel string) tokenUsage {
	flusher, _ := w.(http.Flusher)
	emit := func(event string, payload any) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		if flusher != nil {
			flusher.Flush()
		}
	}

	msgID := fmt.Sprintf("msg_%d", time.Now().UnixNano())
	emit("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"model":         reqModel,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]int{"input_tokens": 0, "output_tokens": 0},
		},
	})

	var usage tokenUsage
	stopReason := "end_turn"
	nextBlockIdx := 0
	textBlockIdx := -1
	type toolBlockState struct {
		blockIdx int
		started  bool
	}
	toolBlocks := map[int]*toolBlockState{}

	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" || data == "[DONE]" {
			continue
		}
		if u := extractJSONUsage([]byte(data)); u.Input > 0 || u.Output > 0 || u.Total > 0 {
			if u.Input > 0 {
				usage.Input = u.Input
			}
			if u.Output > 0 {
				usage.Output = u.Output
			}
			if u.Total > 0 {
				usage.Total = u.Total
			}
			usage.normalize()
		}

		var chunk struct {
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil || len(chunk.Choices) == 0 {
			continue
		}
		ch := chunk.Choices[0]
		if ch.FinishReason != "" {
			stopReason = mapFinishReasonToAnthropic(ch.FinishReason)
		}
		if ch.Delta.Content != "" {
			if textBlockIdx < 0 {
				textBlockIdx = nextBlockIdx
				nextBlockIdx++
				emit("content_block_start", map[string]any{
					"type":          "content_block_start",
					"index":         textBlockIdx,
					"content_block": map[string]any{"type": "text", "text": ""},
				})
			}
			emit("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": textBlockIdx,
				"delta": map[string]any{"type": "text_delta", "text": ch.Delta.Content},
			})
		}
		for _, tc := range ch.Delta.ToolCalls {
			tb, ok := toolBlocks[tc.Index]
			if !ok {
				if textBlockIdx >= 0 {
					emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": textBlockIdx})
					textBlockIdx = -1
				}
				tb = &toolBlockState{blockIdx: nextBlockIdx}
				nextBlockIdx++
				toolBlocks[tc.Index] = tb
			}
			if !tb.started {
				tb.started = true
				id := tc.ID
				if id == "" {
					id = fmt.Sprintf("toolu_%d", tb.blockIdx+1)
				}
				emit("content_block_start", map[string]any{
					"type":  "content_block_start",
					"index": tb.blockIdx,
					"content_block": map[string]any{
						"type":  "tool_use",
						"id":    id,
						"name":  tc.Function.Name,
						"input": map[string]any{},
					},
				})
			}
			if tc.Function.Arguments != "" {
				emit("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": tb.blockIdx,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": tc.Function.Arguments},
				})
			}
		}
	}

	if textBlockIdx >= 0 {
		emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": textBlockIdx})
	}
	for _, tb := range toolBlocks {
		if tb.started {
			emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": tb.blockIdx})
		}
	}

	emit("message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   stopReason,
			"stop_sequence": nil,
		},
		"usage": map[string]int{"output_tokens": usage.Output},
	})
	emit("message_stop", map[string]any{"type": "message_stop"})
	return usage
}

func writeAnthropicError(w http.ResponseWriter, status int, typ, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "error",
		"error": map[string]string{
			"type":    typ,
			"message": message,
		},
	})
}

func keyNameFrom(r *http.Request) string {
	if e, ok := entryFrom(r.Context()); ok && e.k.Name != "" {
		return e.k.Name
	}
	return "open"
}

func retryAfterErr(err error) string {
	var cool *coolingError
	if errors.As(err, &cool) {
		return strconv.Itoa(coolingRetryAfterSeconds(cool.retryAfter))
	}
	var mlim *modelLimitError
	if errors.As(err, &mlim) && mlim.retryAfter > 0 {
		return retryAfter(mlim.retryAfter)
	}
	return "1"
}
