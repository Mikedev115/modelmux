package server

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Mikedev115/modelmux/internal/backend"
)

// visionBlockTypes are the content block types that carry an image in the
// hub's canonical OpenAI request shape. Anthropic and Ollama inbound images are
// converted to image_url blocks before selection runs; the other two names are
// accepted so a body that already speaks them is not missed.
var visionBlockTypes = []string{"image_url", "image", "input_image"}

// requiredCapabilities reads the capabilities a chat request needs from its
// body. Only the trailing run of user messages counts: a model answering the
// current question never sees images from earlier turns, and a system or
// assistant message is not the user's question.
func requiredCapabilities(body []byte) []string {
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
			Images  json.RawMessage `json:"images"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role != "user" {
			break
		}
		if messageHasVision(m.Content, m.Images) {
			return []string{backend.CapVision}
		}
	}
	return nil
}

// messageHasVision reports whether one user message carries an image, in the
// canonical content array, a data URL inside string content, or the
// Ollama-shaped images array.
func messageHasVision(content, images json.RawMessage) bool {
	if trimmed := bytes.TrimSpace(images); len(trimmed) > 0 && trimmed[0] == '[' {
		var list []json.RawMessage
		if err := json.Unmarshal(trimmed, &list); err == nil && len(list) > 0 {
			return true
		}
	}
	trimmed := bytes.TrimSpace(content)
	if len(trimmed) == 0 {
		return false
	}
	switch trimmed[0] {
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil && strings.Contains(text, "data:image/") {
			return true
		}
	case '[':
		var blocks []struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(trimmed, &blocks); err == nil {
			for _, b := range blocks {
				if slices.Contains(visionBlockTypes, b.Type) {
					return true
				}
			}
		}
	}
	return false
}

// filterByCapability narrows a candidate chain to the models whose backend
// declares the required capability. It acts only when at least one candidate's
// ModelInfo really declares vision: with no declaration the chain comes back
// untouched, because the hub never guesses that a model cannot see an image. A
// backend whose Models call fails, or a candidate missing from that list, is
// treated as declaring nothing.
func filterByCapability(ctx context.Context, cands []candidate, required []string) []candidate {
	if len(cands) <= 1 || !slices.Contains(required, backend.CapVision) {
		return cands
	}
	// One Models call per backend, even when the chain names the backend more
	// than once.
	infos := make(map[string]map[string]backend.ModelInfo, len(cands))
	for _, c := range cands {
		name := c.b.Name()
		if _, seen := infos[name]; seen {
			continue
		}
		byID := map[string]backend.ModelInfo{}
		if list, err := c.b.Models(ctx); err == nil {
			for _, m := range list {
				byID[m.ID] = m
			}
		}
		infos[name] = byID
	}
	declaresVision := func(c candidate) bool {
		m, ok := infos[c.b.Name()][c.id]
		return ok && slices.Contains(m.Capabilities, backend.CapVision)
	}
	declared := false
	for _, c := range cands {
		if declaresVision(c) {
			declared = true
			break
		}
	}
	if !declared {
		return cands
	}
	out := make([]candidate, 0, len(cands))
	for _, c := range cands {
		if declaresVision(c) {
			out = append(out, c)
		}
	}
	return out
}
