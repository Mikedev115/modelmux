package backend

import "encoding/json"

// openAIRequest is the part of a chat body an adapter reads. A backend that
// already speaks the OpenAI shape passes the body through untouched; only an
// adapter takes it apart, and only what it has to translate.
type openAIRequest struct {
	MaxTokens   int      `json:"max_tokens"`
	Temperature *float64 `json:"temperature"`
	TopP        *float64 `json:"top_p"`
	Stream      bool     `json:"stream"`
	Stop        any      `json:"stop"`
	Tools       []any    `json:"tools"`
	ToolChoice  any      `json:"tool_choice"`
	Messages    []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

// stopSequences reads the OpenAI stop field, which is a string or a list.
func stopSequences(raw any) []string {
	switch v := raw.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
