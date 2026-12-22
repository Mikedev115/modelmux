package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func tokenSaverTestMarshal(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal test body: %v", err)
	}
	return encoded
}

func tokenSaverTestAssistantCall(id, name string) map[string]any {
	return map[string]any{
		"role":    "assistant",
		"content": nil,
		"tool_calls": []any{
			map[string]any{
				"id":   id,
				"type": "function",
				"function": map[string]any{
					"name":      name,
					"arguments": "{}",
				},
			},
		},
	}
}

func tokenSaverTestDecodeMessages(t *testing.T, body []byte) []map[string]json.RawMessage {
	t.Helper()
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		t.Fatalf("unmarshal output root: %v", err)
	}
	var messages []json.RawMessage
	if err := json.Unmarshal(root["messages"], &messages); err != nil {
		t.Fatalf("unmarshal output messages: %v", err)
	}
	decoded := make([]map[string]json.RawMessage, len(messages))
	for i, raw := range messages {
		if err := json.Unmarshal(raw, &decoded[i]); err != nil {
			t.Fatalf("unmarshal output message %d: %v", i, err)
		}
	}
	return decoded
}

func tokenSaverTestToolBody(t *testing.T, toolName, toolCallID, content string) []byte {
	t.Helper()
	return tokenSaverTestMarshal(t, map[string]any{
		"model": "test-model",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", toolName),
			map[string]any{
				"role":         "tool",
				"tool_call_id": toolCallID,
				"content":      content,
			},
		},
	})
}

func tokenSaverTestToolContent(t *testing.T, body []byte) string {
	t.Helper()
	messages := tokenSaverTestDecodeMessages(t, body)
	if len(messages) < 2 {
		t.Fatalf("expected at least 2 messages, got %d", len(messages))
	}
	var content string
	if err := json.Unmarshal(messages[1]["content"], &content); err != nil {
		t.Fatalf("decode tool content: %v", err)
	}
	return content
}

func TestTokenSaverModes(t *testing.T) {
	body := tokenSaverTestMarshal(t, map[string]any{
		"model": "test-model",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      strings.Repeat("a", 400) + "\x1b[31mred\x1b[0m   ",
			},
		},
	})

	lossless := applyTokenSaver("lossless", body)
	if bytes.Equal(lossless, body) {
		t.Fatal("lossless mode did not change noisy tool output")
	}
	if len(lossless) > len(body) {
		t.Fatalf("lossless output grew: %d > %d", len(lossless), len(body))
	}

	tests := []struct {
		name string
		mode string
		want []byte
	}{
		{"off", "off", body},
		{"unknown", "unknown-mode", body},
		{"empty is lossless", "", lossless},
		{"lossless", "lossless", lossless},
		{"safe skips text under 500 bytes", "safe", body},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := applyTokenSaver(tc.mode, body)
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("mode %q output mismatch", tc.mode)
			}
		})
	}
}

func TestTokenSaverIdentity(t *testing.T) {
	tests := []struct {
		name string
		body []byte
	}{
		{
			"valid body without tool messages",
			[]byte(`{ "model" : "x", "messages": [ {"role":"user","content":"hello"} ] }`),
		},
		{"invalid JSON", []byte(`{"messages":[`)},
		{"empty messages", []byte(`{"messages":[]}`)},
		{"missing messages", []byte(`{"model":"x"}`)},
		{"null messages", []byte(`{"messages":null}`)},
		{"messages not array", []byte(`{"messages":{"role":"tool"}}`)},
		{"top-level array", []byte(`[]`)},
		{"nil body", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := applyTokenSaver("lossless", tc.body)
			if !bytes.Equal(got, tc.body) {
				t.Fatalf("body changed: got %q want %q", got, tc.body)
			}
		})
	}
}

func TestTokenSaverNormalizeText(t *testing.T) {
	longA := strings.Repeat("a", 400)
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"ANSI CSI stripped",
			longA + "\x1b[31mred\x1b[0m",
			longA + "red",
		},
		{
			"ANSI OSC stripped",
			longA + "\x1b]0;title\x07mid\x1b]2;other\x1b\\end",
			longA + "midend",
		},
		{
			"CR progress redraw keeps tail",
			longA + "\r10%\r50%\rdone",
			"done",
		},
		{
			"CRLF handled as line ending",
			longA + "\r\nnext\r\n",
			longA + "\nnext\n",
		},
		{
			"trailing whitespace trimmed",
			longA + " \t\u00A0\u3000\uFEFF",
			longA,
		},
		{
			"under 400 unchanged",
			strings.Repeat("f", 300) + "\x1b[31mred\x1b[0m   \r\n",
			strings.Repeat("f", 300) + "\x1b[31mred\x1b[0m   \r\n",
		},
		{
			"non-ASCII preserved",
			longA + "ข้อความไทย😀  ",
			longA + "ข้อความไทย😀",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverNormalizeText(tc.in); got != tc.want {
				t.Fatalf("normalize mismatch: got %q want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverToolSelection(t *testing.T) {
	longContent := strings.Repeat("Z", 400) + "\x1b[32mok\x1b[0m   "
	wantNormalized := strings.Repeat("Z", 400) + "ok"

	tests := []struct {
		name        string
		toolName    string
		messageID   string
		includeID   bool
		messageName string
		wantChanged bool
		wantContent string
	}{
		{"read skipped", "read", "call_1", true, "", false, ""},
		{"read_file skipped", "read_file", "call_1", true, "", false, ""},
		{"readfile skipped", "readfile", "call_1", true, "", false, ""},
		{"read_file_v2 skipped", "read_file_v2", "call_1", true, "", false, ""},
		{"view skipped", "view", "call_1", true, "", false, ""},
		{"view_file skipped", "view_file", "call_1", true, "", false, ""},
		{"read tool case-insensitive", "Read_File", "call_1", true, "", false, ""},
		{"unknown tool_call_id untouched", "bash", "call_missing", true, "", false, ""},
		{"missing tool_call_id untouched", "bash", "", false, "", false, ""},
		{"known non-read tool normalized", "bash", "call_1", true, "", true, wantNormalized},
		{"known non-read tool uppercase normalized", "Bash", "call_1", true, "", true, wantNormalized},
		{"message name bash normalized without tool_call_id", "other", "", false, "bash", true, wantNormalized},
		{"message name read skipped without tool_call_id", "bash", "", false, "read", false, ""},
		{"message name read skipped case-insensitive", "bash", "call_missing", true, "Read_File", false, ""},
		{"message name bash normalized when tool_call_id unknown", "read", "call_missing", true, "bash", true, wantNormalized},
		{"tool_call_id mapping wins over message name", "bash", "call_1", true, "read", true, wantNormalized},
		{"read mapping wins over message name", "read", "call_1", true, "bash", false, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			toolMessage := map[string]any{
				"role":    "tool",
				"content": longContent,
			}
			if tc.includeID {
				toolMessage["tool_call_id"] = tc.messageID
			}
			if tc.messageName != "" {
				toolMessage["name"] = tc.messageName
			}
			body := tokenSaverTestMarshal(t, map[string]any{
				"model": "test-model",
				"messages": []any{
					tokenSaverTestAssistantCall("call_1", tc.toolName),
					toolMessage,
				},
			})

			got := applyTokenSaver("lossless", body)
			if !tc.wantChanged {
				if !bytes.Equal(got, body) {
					t.Fatalf("expected body unchanged, got %q", got)
				}
				return
			}

			if bytes.Equal(got, body) {
				t.Fatal("expected tool content to be normalized")
			}
			if len(got) > len(body) {
				t.Fatalf("output grew: %d > %d", len(got), len(body))
			}
			messages := tokenSaverTestDecodeMessages(t, got)
			var content string
			if err := json.Unmarshal(messages[1]["content"], &content); err != nil {
				t.Fatalf("decode normalized content: %v", err)
			}
			if content != tc.wantContent {
				t.Fatalf("content mismatch: got %q want %q", content, tc.wantContent)
			}
		})
	}
}

func TestTokenSaverArrayContent(t *testing.T) {
	longContent := strings.Repeat("A", 420)
	imageBlock := json.RawMessage(`{"type":"image_url","image_url":{"url":"https://example.com/x.png","detail":"high"}}`)
	textBlock := map[string]any{
		"type":          "text",
		"text":          longContent + "\x1b[31mred\x1b[0m   ",
		"cache_control": map[string]any{"type": "ephemeral"},
	}

	body := tokenSaverTestMarshal(t, map[string]any{
		"model": "test-model",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      []any{textBlock, imageBlock},
			},
		},
	})

	got := applyTokenSaver("lossless", body)
	if bytes.Equal(got, body) {
		t.Fatal("expected array text block to be normalized")
	}
	if len(got) > len(body) {
		t.Fatalf("output grew: %d > %d", len(got), len(body))
	}

	messages := tokenSaverTestDecodeMessages(t, got)
	var blocks []json.RawMessage
	if err := json.Unmarshal(messages[1]["content"], &blocks); err != nil {
		t.Fatalf("decode content blocks: %v", err)
	}
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks, want 2", len(blocks))
	}

	var normalizedBlock map[string]json.RawMessage
	if err := json.Unmarshal(blocks[0], &normalizedBlock); err != nil {
		t.Fatalf("decode text block: %v", err)
	}
	var text string
	if err := json.Unmarshal(normalizedBlock["text"], &text); err != nil {
		t.Fatalf("decode text field: %v", err)
	}
	if text != longContent+"red" {
		t.Fatalf("text block mismatch: got %q want %q", text, longContent+"red")
	}
	if string(normalizedBlock["cache_control"]) != `{"type":"ephemeral"}` {
		t.Fatalf("extra text block field not preserved: %s", normalizedBlock["cache_control"])
	}
	if string(blocks[1]) != string(imageBlock) {
		t.Fatalf("image_url block changed:\n got %s\nwant %s", blocks[1], imageBlock)
	}
}

func TestTokenSaverPreservationAndEncoding(t *testing.T) {
	longContent := strings.Repeat("h", 400)
	thai := "ข้อความไทย😀"

	body := tokenSaverTestMarshal(t, map[string]any{
		"model":       "gpt-test",
		"stream":      true,
		"temperature": 0.5,
		"metadata":    map[string]any{"source": "test"},
		"messages": []any{
			map[string]any{"role": "user", "content": thai},
			tokenSaverTestAssistantCall("call_1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      longContent + "<div>&body;</div>" + thai + "   ",
			},
		},
	})

	got := applyTokenSaver("lossless", body)
	if bytes.Equal(got, body) {
		t.Fatal("expected changed output")
	}
	if len(got) > len(body) {
		t.Fatalf("output grew: %d > %d", len(got), len(body))
	}

	text := string(got)
	for _, want := range []string{
		`"model":"gpt-test"`,
		`"stream":true`,
		`"temperature":0.5`,
		`"metadata":{"source":"test"}`,
		`<div>&body;</div>`,
		thai,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q: %s", want, text)
		}
	}
	for _, escaped := range []string{`\u003c`, `\u003e`, `\u0026`} {
		if strings.Contains(text, escaped) {
			t.Fatalf("output contains HTML escape %s: %s", escaped, text)
		}
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(got, &root); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if string(root["model"]) != `"gpt-test"` ||
		string(root["stream"]) != `true` ||
		string(root["temperature"]) != `0.5` ||
		string(root["metadata"]) != `{"source":"test"}` {
		t.Fatalf("top-level fields not preserved: model=%s stream=%s temperature=%s metadata=%s",
			root["model"], root["stream"], root["temperature"], root["metadata"])
	}
}

func TestTokenSaverIdempotent(t *testing.T) {
	longContent := strings.Repeat("i", 420) + "\x1b[31mred\x1b[0m\rprogress\rdone   "
	arrayBody := tokenSaverTestMarshal(t, map[string]any{
		"model": "m",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content": []any{
					map[string]any{"type": "text", "text": longContent},
				},
			},
		},
	})
	stringBody := tokenSaverTestMarshal(t, map[string]any{
		"model": "m",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      longContent,
			},
		},
	})
	skipBody := tokenSaverTestMarshal(t, map[string]any{
		"model": "m",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", "read"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      longContent,
			},
		},
	})
	longSafeBody := tokenSaverTestToolBody(t, "bash", "call_1", strings.Repeat("Compiling module\n", 35))

	tests := []struct {
		name string
		mode string
		body []byte
	}{
		{"string content lossless", "lossless", stringBody},
		{"string content json empty mode", "", stringBody},
		{"string content safe", "safe", stringBody},
		{"long content safe", "safe", longSafeBody},
		{"array content lossless", "lossless", arrayBody},
		{"array content safe", "safe", arrayBody},
		{"skipped read unchanged", "lossless", skipBody},
		{"off unchanged", "off", stringBody},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			once := applyTokenSaver(tc.mode, tc.body)
			twice := applyTokenSaver(tc.mode, once)
			if !bytes.Equal(once, twice) {
				t.Fatal("second pass changed output")
			}
		})
	}
}

func TestTokenSaverOversized(t *testing.T) {
	hugeContent := strings.Repeat("x", 11<<20)
	body := tokenSaverTestMarshal(t, map[string]any{
		"model": "m",
		"messages": []any{
			tokenSaverTestAssistantCall("call_1", "bash"),
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      hugeContent,
			},
		},
	})
	if len(body) <= 10<<20 {
		t.Fatalf("test body is %d bytes, want > 10 MiB", len(body))
	}

	start := time.Now()
	got := applyTokenSaver("lossless", body)
	elapsed := time.Since(start)

	if !bytes.Equal(got, body) {
		t.Fatalf("oversized unchanged body was modified: got %d bytes want %d", len(got), len(body))
	}
	if limit := 5 * time.Second * raceSlowdown; elapsed > limit {
		t.Fatalf("oversized body took %v, want under %v", elapsed, limit)
	}

	safeGot := applyTokenSaver("safe", body)
	if !bytes.Equal(safeGot, body) {
		t.Fatalf("oversized safe body was modified: got %d bytes want %d", len(safeGot), len(body))
	}
}

func TestTokenSaverCompressTextBounds(t *testing.T) {
	t.Run("under 500 bytes unchanged", func(t *testing.T) {
		input := strings.Repeat("Compiling pkg\n", 30) + "\x1b[0m"
		if len(input) < 400 || len(input) >= 500 {
			t.Fatalf("fixture is %d bytes, want [400,500)", len(input))
		}
		if got := tokenSaverCompressText(input); got != input {
			t.Fatalf("under-500 text changed: got %q", got)
		}
	})

	t.Run("at least 500 bytes compresses", func(t *testing.T) {
		input := strings.Repeat("Compiling pkg\n", 40)
		if len(input) < 500 {
			t.Fatalf("fixture is %d bytes, want >=500", len(input))
		}
		if got := tokenSaverCompressText(input); got != "Compiled 40 packages" {
			t.Fatalf("tokenSaverCompressText() = %q, want %q", got, "Compiled 40 packages")
		}
	})

	t.Run("over 10 MiB unchanged", func(t *testing.T) {
		input := strings.Repeat("Compiling pkg\n", (10*1024*1024)/14+2)
		if len(input) <= 10*1024*1024 {
			t.Fatalf("fixture is %d bytes, want > 10 MiB", len(input))
		}
		if got := tokenSaverCompressText(input); len(got) != len(input) || got != input {
			t.Fatalf("oversized text changed: got %d bytes, want %d", len(got), len(input))
		}
	})
}

func TestTokenSaverSafeModeCompresses(t *testing.T) {
	var lsInput strings.Builder
	lsInput.WriteString("total 128\n")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&lsInput, "-rw-r--r-- 1 u g 10 Dec 20 09:00 f%02d.txt\n", i)
	}
	lsRaw := lsInput.String() + "\x1b[31m\x1b[0m  "
	lsNormalized := lsInput.String()
	var lsCompact strings.Builder
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&lsCompact, "f%02d.txt  10B\n", i)
	}
	lsCompact.WriteString("\nSummary: 12 files, 0 dirs (12 .txt)")

	const branch = "feature/token-saver"
	var statusRaw strings.Builder
	statusRaw.WriteString("On branch " + branch + "\x1b[0m\n")
	statusRaw.WriteString("Changes not staged for commit:\n")
	statusPaths := make([]string, 0, 14)
	for i := 0; i < 14; i++ {
		path := fmt.Sprintf("internal/server/tokensaver_file_%02d.go", i)
		statusPaths = append(statusPaths, path)
		fmt.Fprintf(&statusRaw, "\tmodified:   %s\n", path)
	}
	statusNormalized := strings.Replace(statusRaw.String(), "\x1b[0m", "", 1)
	var statusCompact strings.Builder
	statusCompact.WriteString("* " + branch + "\n~ Modified: 14 files")
	for _, path := range statusPaths {
		statusCompact.WriteString("\n   " + path)
	}

	dedupLine := "worker: job started"
	dedupRaw := strings.Repeat(dedupLine+"\n", 30)
	dedupCompact := dedupLine + "\n\n  ... (29 duplicate lines)"

	buildInput := strings.Repeat("Compiling module\n", 35)

	tests := []struct {
		name       string
		content    string
		normalized string
		compressed string
	}{
		{"ls", lsRaw, lsNormalized, lsCompact.String()},
		{"git-status", statusRaw.String(), statusNormalized, statusCompact.String()},
		{"dedup-log", dedupRaw, dedupRaw, dedupCompact},
		{"build-output", buildInput, buildInput, "Compiled 35 packages"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.content) < 500 {
				t.Fatalf("fixture is %d bytes, want >= 500", len(tc.content))
			}
			if len(tc.compressed) >= len(tc.normalized) {
				t.Fatalf("fixture compressed output (%d) not smaller than normalized (%d)", len(tc.compressed), len(tc.normalized))
			}
			body := tokenSaverTestToolBody(t, "bash", "call_1", tc.content)

			lossless := applyTokenSaver("lossless", body)
			if got := tokenSaverTestToolContent(t, lossless); got != tc.normalized {
				t.Fatalf("lossless content mismatch:\n got %q\nwant %q", got, tc.normalized)
			}
			if len(lossless) > len(body) {
				t.Fatalf("lossless body grew: %d > %d", len(lossless), len(body))
			}

			safe := applyTokenSaver("safe", body)
			safeContent := tokenSaverTestToolContent(t, safe)
			if safeContent != tc.compressed {
				t.Fatalf("safe content mismatch:\n got %q\nwant %q", safeContent, tc.compressed)
			}
			if len(safe) > len(body) {
				t.Fatalf("safe body grew: %d > %d", len(safe), len(body))
			}
			if len(safeContent) >= len(tc.normalized) {
				t.Fatalf("safe content did not shrink: %d >= %d", len(safeContent), len(tc.normalized))
			}
			if bytes.Equal(safe, lossless) {
				t.Fatal("safe matched lossless without compressing")
			}

			if safeAgain := applyTokenSaver("safe", safe); !bytes.Equal(safeAgain, safe) {
				t.Fatal("safe mode is not idempotent")
			}
		})
	}
}

func TestTokenSaverSafeModeShortText(t *testing.T) {
	content := strings.Repeat("Compiling pkg\n", 30) + "\x1b[31m\x1b[0m"
	if len(content) < 400 || len(content) >= 500 {
		t.Fatalf("fixture is %d bytes, want [400,500)", len(content))
	}
	body := tokenSaverTestToolBody(t, "bash", "call_1", content)

	safe := applyTokenSaver("safe", body)
	if !bytes.Equal(safe, body) {
		t.Fatal("safe mode changed a tool text under 500 bytes")
	}

	lossless := applyTokenSaver("lossless", body)
	if bytes.Equal(lossless, body) {
		t.Fatal("lossless mode did not normalize the noisy fixture")
	}
	if got := tokenSaverTestToolContent(t, lossless); got != strings.Repeat("Compiling pkg\n", 30) {
		t.Fatalf("lossless content mismatch: got %q", got)
	}
}

func TestTokenSaverSafeModeDisabledShape(t *testing.T) {
	diffLines := []string{
		"diff --git a/internal/server/tokensaver.go b/internal/server/tokensaver.go",
		"index 1111111..2222222 100644",
		"--- a/internal/server/tokensaver.go",
		"+++ b/internal/server/tokensaver.go",
		"@@ -1,3 +1,3 @@",
	}
	for i := 0; i < 12; i++ {
		diffLines = append(diffLines,
			fmt.Sprintf("-\told line %02d with enough text to grow well past five hundred bytes", i),
			fmt.Sprintf("+\tnew line %02d with enough text to grow well past five hundred bytes", i),
		)
	}
	clean := strings.Join(diffLines, "\n")
	noisyLines := append([]string(nil), diffLines...)
	noisyLines[0] += "   "
	for i := 5; i < len(noisyLines); i++ {
		if strings.HasPrefix(noisyLines[i], "-") {
			noisyLines[i] = "\x1b[31m" + noisyLines[i] + "\x1b[0m"
		} else if strings.HasPrefix(noisyLines[i], "+") {
			noisyLines[i] = "\x1b[32m" + noisyLines[i] + "\x1b[0m"
		}
	}
	noisy := strings.Join(noisyLines, "\n")
	if len(noisy) < 500 {
		t.Fatalf("fixture is %d bytes, want >= 500", len(noisy))
	}
	if got := tokenSaverDetectFilter(noisy); got != "git-diff" {
		t.Fatalf("fixture detected as %q, want git-diff", got)
	}
	if got := tokenSaverNormalizeText(noisy); got != clean {
		t.Fatal("fixture normalization mismatch")
	}

	body := tokenSaverTestToolBody(t, "bash", "call_1", noisy)
	safe := applyTokenSaver("safe", body)
	lossless := applyTokenSaver("lossless", body)
	if got := tokenSaverTestToolContent(t, safe); got != clean {
		t.Fatalf("safe content for disabled shape mismatch:\n got %q\nwant %q", got, clean)
	}
	if !bytes.Equal(safe, lossless) {
		t.Fatal("safe should fall back to normalized text for a disabled filter")
	}
	if bytes.Equal(safe, body) {
		t.Fatal("disabled shape safe output kept raw ANSI noise")
	}
	if len(safe) > len(body) {
		t.Fatalf("safe body grew: %d > %d", len(safe), len(body))
	}
	if again := applyTokenSaver("safe", safe); !bytes.Equal(again, safe) {
		t.Fatal("safe mode is not idempotent on a normalized disabled shape")
	}
}

func TestTokenSaverSafeModeSkipsUntrackedTools(t *testing.T) {
	longContent := strings.Repeat("Compiling module\n", 35) + "\x1b[31m\x1b[0m"
	if len(longContent) < 500 {
		t.Fatalf("fixture is %d bytes, want >= 500", len(longContent))
	}
	tests := []struct {
		name       string
		toolName   string
		toolCallID string
	}{
		{"unknown tool call id", "bash", "call_unknown"},
		{"read tool", "read", "call_1"},
		{"missing tool call id", "bash", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := tokenSaverTestToolBody(t, tc.toolName, tc.toolCallID, longContent)
			safe := applyTokenSaver("safe", body)
			if !bytes.Equal(safe, body) {
				t.Fatal("safe mode changed an ineligible tool message")
			}
		})
	}
}
