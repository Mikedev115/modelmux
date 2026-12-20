package server

import (
	"strings"
	"testing"
)

func TestTokenSaverFilterBuildOutput(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "progress runs collapse by kind and case",
			in: "Compiling mod-a\n" +
				"Compiling mod-b\n" +
				"compiling mod-c\n" +
				"Downloading pkg-1\n" +
				"Downloaded pkg-2\n" +
				"Fetching pkg-3\n" +
				"fetching pkg-4\n" +
				"Collecting foo\n" +
				"Using cached bar\n" +
				"Requirement already satisfied: baz\n" +
				"Compiling solo",
			want: "Compiled 3 packages\n" +
				"Downloaded 4 packages\n" +
				"Resolved 3 pip requirement lines\n" +
				"Compiling solo",
		},
		{
			name: "blank run breaks progress and collapses",
			in:   "Compiling a\n\n\nCompiling b\n\nnext\n",
			want: "Compiling a\n\nCompiling b\n\nnext",
		},
		{
			name: "deprecation cap keeps first three and counts rest at first drop",
			in: "npm warn deprecated a@1\n" +
				"npm warn deprecated b@1\n" +
				"npm warn deprecated c@1\n" +
				"npm warn deprecated d@1\n" +
				"after-d\n" +
				"npm warn deprecated e@1\n" +
				"NPM WARN DEPRECATED f@1\n",
			want: "npm warn deprecated a@1\n" +
				"npm warn deprecated b@1\n" +
				"npm warn deprecated c@1\n" +
				"... +3 more deprecated packages\n" +
				"after-d",
		},
		{
			name: "npm and yarn warn cap skips deprecations",
			in: "npm warn first\n" +
				"yarn warn second\n" +
				"npm warn deprecated one\n" +
				"npm warn deprecated two\n" +
				"npm warn deprecated three\n" +
				"npm warn third\n" +
				"yarn warn fourth\n" +
				"npm warn fourth\n" +
				"yarn warn fifth\n" +
				"npm warn sixth\n" +
				"yarn warn seventh\n",
			want: "npm warn first\n" +
				"yarn warn second\n" +
				"npm warn deprecated one\n" +
				"npm warn deprecated two\n" +
				"npm warn deprecated three\n" +
				"npm warn third\n" +
				"yarn warn fourth\n" +
				"npm warn fourth\n" +
				"... +3 more warnings",
		},
		{
			name: "blank runs collapse to first line verbatim",
			in:   "a\n\n \n\t\nb\n\n\nc\n",
			want: "a\n\nb\n\nc",
		},
		{
			name: "unicode blank run collapses to first line",
			in:   "a\n\u00A0\n\u2003\nb",
			want: "a\n\u00A0\nb",
		},
		{
			name: "plain stack trace unchanged",
			in:   "panic: boom\n\tat foo.go:10",
			want: "panic: boom\n\tat foo.go:10",
		},
		{
			name: "trailing newlines trimmed from result",
			in:   "npm warn only\n\n",
			want: "npm warn only",
		},
		{"empty input returns input", "", ""},
		{"blank-only input returns input", "\n\n", "\n\n"},
		{"whitespace-only input stays", "   ", "   "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterBuildOutput(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterBuildOutput() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterBuildOutputUnchangedLongInput(t *testing.T) {
	input := strings.Join([]string{
		"go test ./...",
		"ok  	example.com/app	0.012s",
		"FAIL	example.com/broken	0.004s",
	}, "\n")
	if got := tokenSaverFilterBuildOutput(input); got != input {
		t.Fatalf("unrecognized build lines changed: got %q want %q", got, input)
	}
}
