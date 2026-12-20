package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// streamPeekPrefixCap bounds how much of a streaming answer is buffered to
// decide whether it carries any real content before replaying it untouched.
const streamPeekPrefixCap = 1 << 20

// peekEmptyChatResponse reports whether a 200 chat-completions response carries
// no content, tool call or reasoning at all. Every path puts the consumed
// prefix plus the unread remainder back on resp.Body, and closing the
// replacement closes the original body.
func peekEmptyChatResponse(resp *http.Response, stream bool) (empty bool) {
	if resp == nil || resp.Body == nil {
		return false
	}
	original := resp.Body
	if stream {
		return peekEmptyChatStream(original, func(reader io.Reader) {
			resp.Body = prefixedBody{Reader: reader, Closer: original}
		})
	}
	limit := maxResponseBody
	if limit <= 0 {
		limit = 32 << 20
	}
	data, err := io.ReadAll(io.LimitReader(original, limit+1))
	restore := func() {
		resp.Body = prefixedBody{Reader: io.MultiReader(bytes.NewReader(data), original), Closer: original}
	}
	if err != nil || int64(len(data)) > limit {
		restore()
		return false
	}
	restore()
	return emptyChatCompletionJSON(data)
}

func peekEmptyChatStream(original io.ReadCloser, restore func(io.Reader)) (empty bool) {
	br := bufio.NewReader(original)
	var prefix []byte
	lineStart := 0
	replay := func() {
		restore(io.MultiReader(bytes.NewReader(prefix), br))
	}
	for {
		frag, err := br.ReadSlice('\n')
		if len(prefix)+len(frag) > streamPeekPrefixCap {
			prefix = append(prefix, frag...)
			replay()
			return false
		}
		prefix = append(prefix, frag...)
		if err == bufio.ErrBufferFull {
			continue
		}
		line := prefix[lineStart:]
		lineStart = len(prefix)
		switch classifyChatSSELine(line) {
		case sseLineContent:
			replay()
			return false
		case sseLineDone:
			replay()
			return true
		}
		if err == io.EOF {
			replay()
			return true
		}
		if err != nil {
			replay()
			return false
		}
	}
}

type sseLineClass int

const (
	sseLineOther sseLineClass = iota
	sseLineContent
	sseLineDone
)

func classifyChatSSELine(line []byte) sseLineClass {
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return sseLineOther
	}
	payload := bytes.TrimSpace(trimmed[len("data:"):])
	if len(payload) == 0 {
		return sseLineOther
	}
	if bytes.Equal(payload, []byte("[DONE]")) {
		return sseLineDone
	}
	if streamChunkHasContent(payload) {
		return sseLineContent
	}
	return sseLineOther
}

type chatMessageFields struct {
	Content          json.RawMessage `json:"content"`
	ToolCalls        json.RawMessage `json:"tool_calls"`
	FunctionCall     json.RawMessage `json:"function_call"`
	ReasoningContent json.RawMessage `json:"reasoning_content"`
}

func emptyChatCompletionJSON(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var top struct {
		Choices []json.RawMessage `json:"choices"`
	}
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return false
	}
	if len(top.Choices) == 0 {
		return true
	}
	var choice struct {
		Message json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(top.Choices[0], &choice); err != nil {
		return false
	}
	raw := bytes.TrimSpace(choice.Message)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return true
	}
	var message chatMessageFields
	if err := json.Unmarshal(raw, &message); err != nil {
		return false
	}
	return !chatFieldsPresent(message)
}

func streamChunkHasContent(payload []byte) bool {
	var chunk struct {
		Choices []struct {
			Delta json.RawMessage `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payload, &chunk); err != nil {
		return false
	}
	for _, choice := range chunk.Choices {
		raw := bytes.TrimSpace(choice.Delta)
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			continue
		}
		var delta chatMessageFields
		if err := json.Unmarshal(raw, &delta); err != nil {
			continue
		}
		if chatFieldsPresent(delta) {
			return true
		}
	}
	return false
}

func chatFieldsPresent(fields chatMessageFields) bool {
	return contentValuePresent(fields.Content) ||
		rawNonEmptyArray(fields.ToolCalls) ||
		rawNonEmptyValue(fields.FunctionCall) ||
		contentValuePresent(fields.ReasoningContent)
}

func contentValuePresent(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return false
	}
	switch t[0] {
	case '"':
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return false
		}
		return strings.TrimSpace(s) != ""
	case '[':
		return rawNonEmptyArray(t)
	default:
		return false
	}
}

func rawNonEmptyArray(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return false
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(t, &arr); err != nil {
		return false
	}
	return len(arr) > 0
}

func rawNonEmptyValue(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return false
	}
	switch t[0] {
	case '"':
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return false
		}
		return strings.TrimSpace(s) != ""
	case '[':
		return rawNonEmptyArray(t)
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(t, &obj); err != nil {
			return false
		}
		return len(obj) > 0
	default:
		return true
	}
}
