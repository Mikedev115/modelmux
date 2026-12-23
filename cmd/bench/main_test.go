package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPct(t *testing.T) {
	if got := pct(nil, 50); got != 0 {
		t.Fatalf("pct(nil, 50) = %v, want 0", got)
	}
	v := []float64{1, 2, 3, 4, 5}
	if got := pct(v, 50); got != 3 {
		t.Fatalf("pct(1..5, 50) = %v, want 3", got)
	}
	if got := pct(v, 95); got != 5 {
		t.Fatalf("pct(1..5, 95) = %v, want 5", got)
	}
	if got := pct([]float64{7}, 95); got != 7 {
		t.Fatalf("pct([7], 95) = %v, want 7", got)
	}
}

func TestSummarizeOverhead(t *testing.T) {
	results := []result{
		{Index: 0, OverheadMs: 0, TTFTms: 1, TotalMs: 10},
		{Index: 1, OverheadMs: 4, TTFTms: 2, TotalMs: 20},
		{Index: 2, OverheadMs: 9, TTFTms: 3, TotalMs: 30},
		{Index: 3, OverheadMs: -1, TTFTms: 4, TotalMs: 40},
		{Index: 4, OverheadMs: 100, Err: "boom"},
	}
	s := summarize("m", 1, results, time.Second)
	if s.OverheadSamples != 3 {
		t.Fatalf("OverheadSamples = %d, want 3", s.OverheadSamples)
	}
	if s.Errors != 1 {
		t.Fatalf("Errors = %d, want 1", s.Errors)
	}
	if s.OverheadP50 == nil || *s.OverheadP50 != 4 {
		t.Fatalf("OverheadP50 = %v, want 4", s.OverheadP50)
	}
	if s.OverheadP95 == nil || *s.OverheadP95 != 9 {
		t.Fatalf("OverheadP95 = %v, want 9", s.OverheadP95)
	}
}

func TestSummarizeNoOverheadSamplesOmitsPercentiles(t *testing.T) {
	results := []result{
		{Index: 0, OverheadMs: -1, TTFTms: 1, TotalMs: 10},
		{Index: 1, OverheadMs: 99, Err: "boom"},
	}
	s := summarize("m", 1, results, time.Second)
	if s.OverheadSamples != 0 {
		t.Fatalf("OverheadSamples = %d, want 0", s.OverheadSamples)
	}
	if s.OverheadP50 != nil || s.OverheadP95 != nil {
		t.Fatalf("OverheadP50/P95 = %v/%v, want nil", s.OverheadP50, s.OverheadP95)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"overhead_samples":0`) {
		t.Fatalf("summary JSON missing overhead_samples 0: %s", text)
	}
	if strings.Contains(text, `"overhead_ms_p50"`) || strings.Contains(text, `"overhead_ms_p95"`) {
		t.Fatalf("summary JSON should omit p50/p95 without samples: %s", text)
	}
}

func TestSummarizeZeroOverheadIsKeptInJSON(t *testing.T) {
	results := []result{
		{Index: 0, OverheadMs: 0, TTFTms: 1, TotalMs: 10},
		{Index: 1, OverheadMs: 0, TTFTms: 1, TotalMs: 10},
	}
	s := summarize("m", 1, results, time.Second)
	if s.OverheadSamples != 2 {
		t.Fatalf("OverheadSamples = %d, want 2", s.OverheadSamples)
	}
	if s.OverheadP50 == nil || *s.OverheadP50 != 0 || s.OverheadP95 == nil || *s.OverheadP95 != 0 {
		t.Fatalf("OverheadP50/P95 = %v/%v, want 0/0", s.OverheadP50, s.OverheadP95)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"overhead_ms_p50":0`) || !strings.Contains(text, `"overhead_ms_p95":0`) {
		t.Fatalf("summary JSON dropped a real zero overhead: %s", text)
	}
}

func TestParseOverhead(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", -1},
		{"   ", -1},
		{"0", 0},
		{"12", 12},
		{" 7 ", 7},
		{"-1", -1},
		{"-12", -1},
		{"abc", -1},
		{"3.5", -1},
	}
	for _, tc := range cases {
		if got := parseOverhead(tc.in); got != tc.want {
			t.Errorf("parseOverhead(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestOneReadsOverheadHeader(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"present", "7", 7},
		{"missing", "", -1},
		{"unparsable", "soon", -1},
		{"negative", "-3", -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.header != "" {
					w.Header().Set("X-Modelmux-Overhead-Ms", tc.header)
				}
				w.WriteHeader(http.StatusOK)
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"completion_tokens\":2}}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()

			r := one(srv.Client(), srv.URL, "", "m", "hi", 0)
			if r.Err != "" {
				t.Fatalf("one returned error: %s", r.Err)
			}
			if r.OverheadMs != tc.want {
				t.Fatalf("OverheadMs = %d, want %d", r.OverheadMs, tc.want)
			}
			if r.Chunks != 1 || r.Tokens != 2 {
				t.Fatalf("Chunks/Tokens = %d/%d, want 1/2", r.Chunks, r.Tokens)
			}
		})
	}
}
