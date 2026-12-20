package server

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

const (
	tokenSaverMinNormalizeLen = 400
	tokenSaverMinCompressLen  = 500
	tokenSaverMaxCompressLen  = 10 * 1024 * 1024
)

var (
	tokenSaverANSCToken    = regexp.MustCompile(`\x1b\][\s\S]*?(?:\x07|\x1b\\)`)
	tokenSaverANSIPattern  = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	tokenSaverReadToolName = map[string]bool{
		"read":         true,
		"read_file":    true,
		"readfile":     true,
		"read_file_v2": true,
		"view":         true,
		"view_file":    true,
	}
)

// applyTokenSaver strips terminal noise in lossless mode and, in safe mode,
// also compresses recognized output from eligible tool messages in an
// OpenAI-shaped chat request body. It returns the original slice byte-for-byte
// when nothing can be shortened.
func applyTokenSaver(mode string, body []byte) []byte {
	switch mode {
	case "", "lossless", "safe":
	default:
		return body
	}

	transform := tokenSaverNormalizeText
	if mode == "safe" {
		transform = tokenSaverCompressText
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return body
	}

	rawMessages, ok := root["messages"]
	if !ok {
		return body
	}

	var messages []json.RawMessage
	if err := json.Unmarshal(rawMessages, &messages); err != nil || len(messages) == 0 {
		return body
	}

	toolNames := tokenSaverCollectToolNames(messages)
	outMessages := make([]json.RawMessage, len(messages))
	copy(outMessages, messages)
	changed := false

	for i, rawMessage := range messages {
		var message map[string]json.RawMessage
		if err := json.Unmarshal(rawMessage, &message); err != nil || message == nil {
			continue
		}

		role, ok := tokenSaverStringField(message, "role")
		if !ok || role != "tool" {
			continue
		}

		toolName := ""
		if callID, ok := tokenSaverStringField(message, "tool_call_id"); ok {
			toolName = toolNames[callID]
		}
		if toolName == "" {
			if name, ok := tokenSaverStringField(message, "name"); ok {
				toolName = name
			}
		}
		if toolName == "" || tokenSaverReadToolName[strings.ToLower(toolName)] {
			continue
		}

		contentRaw, ok := message["content"]
		if !ok {
			continue
		}
		newContent, contentChanged, ok := tokenSaverTransformContent(contentRaw, transform)
		if !ok || !contentChanged {
			continue
		}

		message["content"] = newContent
		encodedMessage, err := tokenSaverMarshalJSON(message)
		if err != nil {
			continue
		}
		outMessages[i] = json.RawMessage(encodedMessage)
		changed = true
	}

	if !changed {
		return body
	}

	encodedMessages, err := tokenSaverMarshalJSON(outMessages)
	if err != nil {
		return body
	}
	root["messages"] = json.RawMessage(encodedMessages)

	out, err := tokenSaverMarshalJSON(root)
	if err != nil || len(out) > len(body) {
		return body
	}
	return out
}

func tokenSaverCollectToolNames(messages []json.RawMessage) map[string]string {
	names := make(map[string]string)
	for _, rawMessage := range messages {
		var message struct {
			Role      string            `json:"role"`
			ToolCalls []json.RawMessage `json:"tool_calls"`
		}
		if err := json.Unmarshal(rawMessage, &message); err != nil || message.Role != "assistant" {
			continue
		}
		for _, rawCall := range message.ToolCalls {
			var call map[string]json.RawMessage
			if err := json.Unmarshal(rawCall, &call); err != nil || call == nil {
				continue
			}
			id, ok := tokenSaverStringField(call, "id")
			if !ok || id == "" {
				continue
			}
			rawFunction, ok := call["function"]
			if !ok {
				continue
			}
			var function map[string]json.RawMessage
			if err := json.Unmarshal(rawFunction, &function); err != nil || function == nil {
				continue
			}
			name, ok := tokenSaverStringField(function, "name")
			if !ok || name == "" {
				continue
			}
			names[id] = name
		}
	}
	return names
}

func tokenSaverStringField(object map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := object[key]
	if !ok {
		return "", false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", false
	}
	return value, true
}

func tokenSaverTransformContent(raw json.RawMessage, transform func(string) string) (json.RawMessage, bool, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return raw, false, false
	}

	switch trimmed[0] {
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return raw, false, false
		}
		normalized := transform(text)
		if normalized == text {
			return raw, false, true
		}
		encoded, err := tokenSaverMarshalJSON(normalized)
		if err != nil {
			return raw, false, true
		}
		return json.RawMessage(encoded), true, true

	case '[':
		var blocks []json.RawMessage
		if err := json.Unmarshal(trimmed, &blocks); err != nil {
			return raw, false, false
		}
		outBlocks := make([]json.RawMessage, len(blocks))
		copy(outBlocks, blocks)
		changed := false
		for i, rawBlock := range blocks {
			var block map[string]json.RawMessage
			if err := json.Unmarshal(rawBlock, &block); err != nil || block == nil {
				continue
			}
			blockType, ok := tokenSaverStringField(block, "type")
			if !ok || blockType != "text" {
				continue
			}
			text, ok := tokenSaverStringField(block, "text")
			if !ok {
				continue
			}
			normalized := transform(text)
			if normalized == text {
				continue
			}
			encodedText, err := tokenSaverMarshalJSON(normalized)
			if err != nil {
				continue
			}
			block["text"] = json.RawMessage(encodedText)
			encodedBlock, err := tokenSaverMarshalJSON(block)
			if err != nil {
				continue
			}
			outBlocks[i] = json.RawMessage(encodedBlock)
			changed = true
		}
		if !changed {
			return raw, false, true
		}
		encodedBlocks, err := tokenSaverMarshalJSON(outBlocks)
		if err != nil {
			return raw, false, true
		}
		return json.RawMessage(encodedBlocks), true, true
	}

	return raw, false, false
}

func tokenSaverNormalizeText(text string) string {
	if len(text) < tokenSaverMinNormalizeLen {
		return text
	}

	cleaned := tokenSaverANSCToken.ReplaceAllString(text, "")
	cleaned = tokenSaverANSIPattern.ReplaceAllString(cleaned, "")

	lines := strings.Split(cleaned, "\n")
	for i, line := range lines {
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimRightFunc(line, tokenSaverTrimEndSpace)
		lines[i] = line
	}

	result := strings.Join(lines, "\n")
	if len(result) < len(text) {
		return result
	}
	return text
}

// tokenSaverCompressText is the safe-mode transform for one eligible tool
// text: normalize it, then run the auto-selected output filter. Texts outside
// the supported size window pass through untouched, and any result that is
// not strictly shorter than the input is discarded.
func tokenSaverCompressText(text string) string {
	bytesIn := len(text)
	if bytesIn < tokenSaverMinCompressLen || bytesIn > tokenSaverMaxCompressLen {
		return text
	}

	base := tokenSaverNormalizeText(text)
	out := tokenSaverAutoFilter(base)
	if out == "" {
		out = base
	}
	if out == "" || len(out) >= bytesIn {
		out = base
	}
	if out == "" || len(out) >= bytesIn {
		return text
	}
	return out
}

func tokenSaverTrimEndSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00A0', '\uFEFF', '\u2028', '\u2029':
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

func tokenSaverMarshalJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	encoded := buf.Bytes()
	if len(encoded) > 0 && encoded[len(encoded)-1] == '\n' {
		encoded = encoded[:len(encoded)-1]
	}
	return encoded, nil
}
