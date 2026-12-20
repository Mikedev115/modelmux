package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

const (
	emptyStreamBody = "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: [DONE]\n\n"
	okStreamBody    = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
	emptyJSONBody   = `{"choices":[{"message":{"role":"assistant","content":""}}]}`
	okJSONBody      = `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`
)

func emptyHTTPResponse(contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func sseResponse(body string) *http.Response {
	return emptyHTTPResponse("text/event-stream", body)
}

func jsonResponse(body string) *http.Response {
	return emptyHTTPResponse("application/json", body)
}

func emptyHTTPBackend(name, id string, calls *int, respond func() *http.Response) *fakeBackend {
	return &fakeBackend{
		name:   name,
		ids:    map[string]bool{id: true},
		models: []backend.ModelInfo{{ID: id, Backend: name}},
		open: func(context.Context, string, []byte) (*http.Response, error) {
			*calls = *calls + 1
			return respond(), nil
		},
	}
}

func TestEmptyResponseStreamFallsBack(t *testing.T) {
	var callsE, callsG int
	e := emptyHTTPBackend("e", "e", &callsE, func() *http.Response { return sseResponse(emptyStreamBody) })
	g := emptyHTTPBackend("g", "g", &callsG, func() *http.Response { return sseResponse(okStreamBody) })
	s := New([]backend.Backend{e, g}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"e", "g"}, On: []string{"empty_response"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","stream":true,"messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"content":"ok"`) {
		t.Fatalf("body = %q, want content ok", rec.Body)
	}
	if callsE != 1 || callsG != 1 {
		t.Fatalf("calls e=%d g=%d, want e=1 g=1", callsE, callsG)
	}
}

func TestEmptyResponseNonStreamFallsBack(t *testing.T) {
	var callsE, callsG int
	e := emptyHTTPBackend("e", "e", &callsE, func() *http.Response { return jsonResponse(emptyJSONBody) })
	g := emptyHTTPBackend("g", "g", &callsG, func() *http.Response { return jsonResponse(okJSONBody) })
	s := New([]backend.Backend{e, g}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"e", "g"}, On: []string{"empty_response"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","stream":false,"messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"content":"ok"`) {
		t.Fatalf("body = %q, want content ok", rec.Body)
	}
	if callsE != 1 || callsG != 1 {
		t.Fatalf("calls e=%d g=%d, want e=1 g=1", callsE, callsG)
	}
}

func TestEmptyResponseWithoutTriggerReturnedVerbatim(t *testing.T) {
	var callsE, callsG int
	e := emptyHTTPBackend("e", "e", &callsE, func() *http.Response { return sseResponse(emptyStreamBody) })
	g := emptyHTTPBackend("g", "g", &callsG, func() *http.Response { return sseResponse(okStreamBody) })
	s := New([]backend.Backend{e, g}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"e", "g"}, On: []string{"http_error"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","stream":true,"messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if rec.Body.String() != emptyStreamBody {
		t.Fatalf("body = %q, want exact %q", rec.Body.String(), emptyStreamBody)
	}
	if callsE != 1 || callsG != 0 {
		t.Fatalf("calls e=%d g=%d, want e=1 g=0", callsE, callsG)
	}
}

func TestEmptyResponseLastCandidateReturnedVerbatim(t *testing.T) {
	const lastEmptyStreamBody = "data: {\"choices\":[{\"delta\":{\"content\":\"\"}}]}\n\ndata: [DONE]\n\n"
	var callsE, callsG int
	e := emptyHTTPBackend("e", "e", &callsE, func() *http.Response { return sseResponse(emptyStreamBody) })
	g := emptyHTTPBackend("g", "g", &callsG, func() *http.Response { return sseResponse(lastEmptyStreamBody) })
	s := New([]backend.Backend{e, g}, "", "test")
	s.SetRoutes([]config.Route{{Model: "q", Chain: []string{"e", "g"}, On: []string{"empty_response"}}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"q","stream":true,"messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body)
	}
	if rec.Body.String() != lastEmptyStreamBody {
		t.Fatalf("body = %q, want exact %q", rec.Body.String(), lastEmptyStreamBody)
	}
	if callsE != 1 || callsG != 1 {
		t.Fatalf("calls e=%d g=%d, want e=1 g=1", callsE, callsG)
	}
}
