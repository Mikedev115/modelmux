package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

const (
	auditToken      = "k-secret-value"
	auditChatBody   = `{"model":"m1","messages":[]}`
	auditEmbedBody  = `{"model":"m1","input":"hi"}`
	auditRerankBody = `{"model":"m1","query":"q","documents":["a"]}`
	auditRespBody   = `{"model":"m1","input":"hi"}`
	auditOllamaChat = `{"model":"m1","stream":false,"messages":[{"role":"user","content":"hi"}]}`
	auditOllamaGen  = `{"model":"m1","stream":false,"prompt":"hi"}`
	auditOKChoices  = `{"choices":[{"message":{"content":"ok"}}]}`
)

type auditCall func(context.Context, string, []byte) (*http.Response, error)

type auditEmbed struct {
	*fakeBackend
	fn auditCall
}

func (a *auditEmbed) Embed(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return a.fn(ctx, id, body)
}

type auditRank struct {
	*fakeBackend
	fn auditCall
}

func (a *auditRank) Rerank(ctx context.Context, id string, body []byte) (*http.Response, error) {
	return a.fn(ctx, id, body)
}

type auditPost struct {
	*fakeBackend
	fn auditCall
}

func (a *auditPost) PostPath(ctx context.Context, id, _ string, body []byte) (*http.Response, error) {
	return a.fn(ctx, id, body)
}

func auditPlain(open func(context.Context, string, []byte) (*http.Response, error)) *fakeBackend {
	if open == nil {
		open = func(context.Context, string, []byte) (*http.Response, error) {
			return nil, errors.New("unexpected OpenChat")
		}
	}
	return &fakeBackend{
		name:   "fake",
		ids:    map[string]bool{"m1": true},
		models: []backend.ModelInfo{{ID: "m1", Backend: "fake"}},
		open:   open,
	}
}

func auditResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type routeDef struct {
	name         string
	path         string
	body         string
	model        string
	okBody       string
	upstreamCode int
	noBudget     bool
	missing501   bool
	wrap         func(auditCall) backend.Backend
}

func auditRoutes() []routeDef {
	plainWrap := func(fn auditCall) backend.Backend {
		return auditPlain(func(ctx context.Context, id string, body []byte) (*http.Response, error) {
			return fn(ctx, id, body)
		})
	}
	return []routeDef{
		{
			name: "chat", path: "/v1/chat/completions", body: auditChatBody, model: "m1",
			okBody: auditOKChoices, upstreamCode: http.StatusNotImplemented, noBudget: true, wrap: plainWrap,
		},
		{
			name: "embeddings", path: "/v1/embeddings", body: auditEmbedBody, model: "m1",
			okBody: `{"data":[]}`, upstreamCode: http.StatusInternalServerError, noBudget: true, missing501: true,
			wrap: func(fn auditCall) backend.Backend {
				return &auditEmbed{fakeBackend: auditPlain(nil), fn: fn}
			},
		},
		{
			name: "rerank", path: "/v1/rerank", body: auditRerankBody, model: "m1",
			okBody: `{"results":[]}`, upstreamCode: http.StatusInternalServerError, noBudget: true, missing501: true,
			wrap: func(fn auditCall) backend.Backend {
				return &auditRank{fakeBackend: auditPlain(nil), fn: fn}
			},
		},
		{
			name: "responses", path: "/v1/responses", body: auditRespBody, model: "m1",
			okBody: `{"id":"resp_1"}`, upstreamCode: http.StatusInternalServerError, missing501: true,
			wrap: func(fn auditCall) backend.Backend {
				return &auditPost{fakeBackend: auditPlain(nil), fn: fn}
			},
		},
		{
			name: "ollama_chat", path: "/api/chat", body: auditOllamaChat, model: "m1",
			okBody: auditOKChoices, upstreamCode: http.StatusNotImplemented, noBudget: true, wrap: plainWrap,
		},
		{
			name: "ollama_generate", path: "/api/generate", body: auditOllamaGen, model: "m1",
			okBody: auditOKChoices, upstreamCode: http.StatusNotImplemented, noBudget: true, wrap: plainWrap,
		},
	}
}

// logHasField matches a slog text field, accounting for quoting a value with a
// character the text handler quotes.
func logHasField(line, key, value string) bool {
	return strings.Contains(line, key+"="+value) || strings.Contains(line, key+`="`+value+`"`)
}

// assertAudit checks the one request line and one metric count a resolved model
// request must produce, plus the rejected counter for a cap refusal.
func assertAudit(t *testing.T, s *Server, buf *bytes.Buffer, model string, wantStatus int, wantKind string, capped bool) {
	t.Helper()
	samples, rejected := s.metrics.samples()
	if len(samples) != 1 || samples[0].model != model || samples[0].status != wantStatus || samples[0].n != 1 {
		t.Fatalf("metrics samples = %+v, want exactly one {model:%s status:%d n:1}", samples, model, wantStatus)
	}
	if capped {
		if len(rejected) != 1 || rejected[model] != 1 {
			t.Fatalf("rejected = %v, want %s:1", rejected, model)
		}
	} else if len(rejected) != 0 {
		t.Fatalf("rejected = %v, want none", rejected)
	}
	var lines []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "msg=request") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("request log lines = %d, want 1; log = %q", len(lines), buf.String())
	}
	line := lines[0]
	for _, field := range [][2]string{{"key", "laptop"}, {"model", model}, {"status", strconv.Itoa(wantStatus)}} {
		if !logHasField(line, field[0], field[1]) {
			t.Fatalf("request line %q is missing %s=%s", line, field[0], field[1])
		}
	}
	if wantKind != "" && !logHasField(line, "kind", wantKind) {
		t.Fatalf("request line %q is missing kind=%s", line, wantKind)
	}
	if strings.Contains(buf.String(), auditToken) || strings.Contains(buf.String(), "k-secret") {
		t.Fatalf("log leaked the key value: %q", buf.String())
	}
}

func TestAuditMatrix(t *testing.T) {
	for _, rt := range auditRoutes() {
		rt := rt
		run := func(t *testing.T, name string, b backend.Backend, path, body, model string, wantStatus int, wantBody string, capped bool) {
			t.Helper()
			s := New([]backend.Backend{b}, "", "test")
			s.SetKeys([]Key{{Name: "laptop", Token: auditToken}})
			if capped {
				s.SetConfig("", &config.Config{Ollama: []config.OllamaSpec{{Name: "fake", ConcurrencyLimit: 1}}})
				release, _, ok := s.admit("fake", model)
				if !ok {
					t.Fatal("could not hold the concurrency slot")
				}
				t.Cleanup(release)
			}
			var buf bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })

			rec := do(t, s, http.MethodPost, path, auditToken, body)
			if rec.Code != wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, wantStatus, rec.Body)
			}
			if wantBody != "" && !strings.Contains(rec.Body.String(), wantBody) {
				t.Fatalf("body = %s, want %q", rec.Body, wantBody)
			}
			if rec.Header().Get("X-Modelmux-Backend") != "fake" && wantStatus == http.StatusOK {
				t.Fatalf("backend header = %q", rec.Header().Get("X-Modelmux-Backend"))
			}
			kind := ""
			if rt.name == "embeddings" || rt.name == "rerank" || strings.HasPrefix(rt.name, "ollama") {
				kind = rt.name
				if strings.HasPrefix(kind, "ollama") {
					kind = "ollama"
				}
			}
			assertAudit(t, s, &buf, model, wantStatus, kind, capped)
		}

		t.Run(rt.name+"/200", func(t *testing.T) {
			b := rt.wrap(func(context.Context, string, []byte) (*http.Response, error) {
				return auditResp(http.StatusOK, rt.okBody), nil
			})
			run(t, "200", b, rt.path, rt.body, rt.model, http.StatusOK, "", false)
		})
		t.Run(rt.name+"/upstream_non_2xx", func(t *testing.T) {
			b := rt.wrap(func(context.Context, string, []byte) (*http.Response, error) {
				return auditResp(rt.upstreamCode, `{"error":"upstream"}`), nil
			})
			run(t, "upstream", b, rt.path, rt.body, rt.model, rt.upstreamCode, "", false)
		})
		t.Run(rt.name+"/502_backend_error", func(t *testing.T) {
			b := rt.wrap(func(context.Context, string, []byte) (*http.Response, error) {
				return nil, errors.New("boom")
			})
			want := "backend_error"
			if strings.HasPrefix(rt.name, "ollama") {
				want = "did not answer"
			}
			run(t, "502", b, rt.path, rt.body, rt.model, http.StatusBadGateway, want, false)
		})
		if rt.noBudget {
			t.Run(rt.name+"/503_no_budget", func(t *testing.T) {
				b := rt.wrap(func(context.Context, string, []byte) (*http.Response, error) {
					return nil, backend.ErrNoBudget
				})
				run(t, "503", b, rt.path, rt.body, rt.model, http.StatusServiceUnavailable, "", false)
			})
		}
		t.Run(rt.name+"/429_cap", func(t *testing.T) {
			b := rt.wrap(func(context.Context, string, []byte) (*http.Response, error) {
				return auditResp(http.StatusOK, rt.okBody), nil
			})
			run(t, "429", b, rt.path, rt.body, rt.model, http.StatusTooManyRequests, "concurrency_limit", true)
		})
		if rt.missing501 {
			t.Run(rt.name+"/501_missing", func(t *testing.T) {
				run(t, "501", auditPlain(nil), rt.path, rt.body, rt.model, http.StatusNotImplemented, "not_supported", false)
			})
			t.Run(rt.name+"/501_unsupported_wrapper", func(t *testing.T) {
				b := backend.Prefix(auditPlain(nil), "p:")
				body := strings.Replace(rt.body, `"model":"m1"`, `"model":"p:m1"`, 1)
				run(t, "501w", b, rt.path, body, "p:m1", http.StatusNotImplemented, "not_supported", false)
			})
		}
		if rt.name == "responses" {
			t.Run(rt.name+"/404_unknown_model", func(t *testing.T) {
				b := rt.wrap(func(context.Context, string, []byte) (*http.Response, error) {
					return nil, backend.ErrUnknownModel
				})
				run(t, "404", b, rt.path, rt.body, rt.model, http.StatusNotFound, "model_not_found", false)
			})
		}
	}
}
