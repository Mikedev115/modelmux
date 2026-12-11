package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
)

// grantGlobs is the compiled form Normalize puts on a key's scope.
func grantGlobs(t *testing.T, scope ...string) []config.ModelGlob {
	t.Helper()
	globs, err := config.ModelGlobs(scope)
	if err != nil {
		t.Fatalf("ModelGlobs(%v): %v", scope, err)
	}
	return globs
}

// grantConfig loads a hub.json the way serve does before it hands the keys and
// the selectors to the server.
func grantConfig(t *testing.T, body string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// grantFake is one backend serving three ids, recording the id each chat was
// handed so a test can see which model answered.
func grantFake() (*fakeBackend, *[]string) {
	var opened []string
	fb := &fakeBackend{
		name: "gpu",
		ids:  map[string]bool{"qwen3-4b": true, "llama3": true, "desk/qwen": true},
		models: []backend.ModelInfo{
			{ID: "qwen3-4b", Backend: "gpu"},
			{ID: "llama3", Backend: "gpu"},
			{ID: "desk/qwen", Backend: "gpu"},
		},
		open: func(_ context.Context, id string, _ []byte) (*http.Response, error) {
			opened = append(opened, id)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			}, nil
		},
	}
	return fb, &opened
}

func grantHub(t *testing.T) (*Server, *fakeBackend, *[]string) {
	t.Helper()
	fb, opened := grantFake()
	return New([]backend.Backend{fb}, "", "test"), fb, opened
}

// grantModels is a hub.json that declares the ids grantFake serves, so a
// selector target has something to resolve to.
const grantModels = `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[` +
	`{"id":"qwen3-4b","path":"qwen.gguf","port":18101},` +
	`{"id":"llama3","path":"llama.gguf","port":18102},` +
	`{"id":"desk/qwen","path":"desk.gguf","port":18103}]}]}`

// selectorHub is a hub whose configuration also declares these selectors.
func selectorHub(t *testing.T, selectors string) (*Server, *fakeBackend, *[]string) {
	t.Helper()
	s, fb, opened := grantHub(t)
	s.SetConfig("", grantConfig(t, strings.TrimSuffix(grantModels, "}")+`,"selectors":`+selectors+`}`))
	return s, fb, opened
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) errorMessage {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("refusal body %q: %v", rec.Body, err)
	}
	return body.Error
}

type listedModel struct {
	ID      string            `json:"id"`
	OwnedBy string            `json:"owned_by"`
	Meta    map[string]string `json:"meta"`
}

func listed(t *testing.T, rec *httptest.ResponseRecorder) []listedModel {
	t.Helper()
	var out struct {
		Data []listedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("models body %q: %v", rec.Body, err)
	}
	return out.Data
}

func findListed(list []listedModel, id string) (listedModel, bool) {
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	return listedModel{}, false
}

// A model: grant narrows the models a key may ask for, on a backend its scope
// already allows; asking for another model is a 403 the shape the hub always
// uses.
func TestModelGrantPatternLimitsModels(t *testing.T) {
	s, _, opened := grantHub(t)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", Scope: []string{"local"}, ModelGlobs: grantGlobs(t, "model:qwen*")}})

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"qwen3-4b"}`); rec.Code != http.StatusOK {
		t.Fatalf("qwen3-4b: %d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 1 || (*opened)[0] != "qwen3-4b" {
		t.Fatalf("opened = %v", *opened)
	}

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"llama3"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("llama3: %d %s, want 403", rec.Code, rec.Body)
	}
	if e := errorCode(t, rec); e.Code != "key_scope" || e.Type != "permission_error" {
		t.Fatalf("refusal = %+v", e)
	}
}

// "**" is what crosses a "/" segment: a grant for desk/** reaches the models
// under desk and nothing beside them.
func TestModelGrantSegmentsGlob(t *testing.T) {
	s, _, _ := grantHub(t)
	s.SetKeys([]Key{{Name: "desk", Token: "k1", ModelGlobs: grantGlobs(t, "model:desk/**")}})

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"desk/qwen"}`); rec.Code != http.StatusOK {
		t.Fatalf("desk/qwen: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"qwen3-4b"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("qwen3-4b: %d, want 403", rec.Code)
	}
}

// A key that never asked for a model: entry keeps exactly the reach its
// backend scope gave it.
func TestModelGrantWithoutPatternsKeepsBackendScope(t *testing.T) {
	s, _, _ := grantHub(t)
	s.SetKeys([]Key{{Name: "phone", Token: "k1"}})
	for _, id := range []string{"qwen3-4b", "llama3", "desk/qwen"} {
		if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"`+id+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body)
		}
	}
}

// A grant never widens the backend scope: a remote-only key is refused a local
// backend even when the model id matches, and says so.
func TestModelGrantKeepsBackendRefusal(t *testing.T) {
	s, _, _ := grantHub(t)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", Scope: []string{"remote"}, ModelGlobs: grantGlobs(t, "model:qwen*")}})

	rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"qwen3-4b"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("%d, want 403", rec.Code)
	}
	if e := errorCode(t, rec); e.Code != "key_scope" || !strings.Contains(e.Message, "backend") {
		t.Fatalf("refusal = %+v, want the backend named", e)
	}
}

// The listing is the same rule: a client is never shown a model its own key
// would be refused.
func TestModelGrantHidesFromModelsList(t *testing.T) {
	s, _, _ := grantHub(t)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", ModelGlobs: grantGlobs(t, "model:qwen*")}})

	list := listed(t, do(t, s, http.MethodGet, "/v1/models", "k1", ""))
	if len(list) != 1 || list[0].ID != "qwen3-4b" {
		t.Fatalf("models = %+v, want just qwen3-4b", list)
	}
}

// And the state route, so the page an owner reads cannot offer a model the
// same key would be refused.
func TestModelGrantHidesFromState(t *testing.T) {
	s, _, _ := grantHub(t)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", ModelGlobs: grantGlobs(t, "model:qwen*")}})

	rec := do(t, s, http.MethodGet, "/hub/v1/state", "k1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Models) != 1 || out.Models[0].ID != "qwen3-4b" {
		t.Fatalf("state models = %+v", out.Models)
	}
}

// pin always answers with targets[0], whatever any backend reports.
func TestSelectorPinChoosesFirst(t *testing.T) {
	s, fb, opened := selectorHub(t, `{"fast":{"strategy":"pin","targets":["llama3","qwen3-4b"]}}`)
	// The second target is loaded, and a pin must not care.
	for i := range fb.models {
		fb.models[i].Loaded = fb.models[i].ID == "qwen3-4b"
	}

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"fast"}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 1 || (*opened)[0] != "llama3" {
		t.Fatalf("opened = %v, want llama3 first", *opened)
	}
}

// warm answers with the first target that is already loaded, so the request is
// not made to pay for a load another target can avoid.
func TestSelectorWarmPicksLoadedTarget(t *testing.T) {
	s, fb, opened := selectorHub(t, `{"any":{"strategy":"warm","targets":["llama3","qwen3-4b"]}}`)
	for i := range fb.models {
		fb.models[i].Loaded = fb.models[i].ID == "qwen3-4b"
	}

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"any"}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 1 || (*opened)[0] != "qwen3-4b" {
		t.Fatalf("opened = %v, want the loaded qwen3-4b", *opened)
	}
}

// A backend that says it is ready but holds nothing loaded comes before the
// first target: the process is up, and only the model inside it still loads.
func TestSelectorWarmUsesReady(t *testing.T) {
	fb, opened := grantFake()
	ready := &readyFake{fakeBackend: fb, ready: map[string]bool{"llama3": true}}
	s := New([]backend.Backend{ready}, "", "test")
	s.SetConfig("", grantConfig(t, strings.TrimSuffix(grantModels, "}")+
		`,"selectors":{"any":{"strategy":"warm","targets":["qwen3-4b","llama3"]}}}`))

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"any"}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 1 || (*opened)[0] != "llama3" {
		t.Fatalf("opened = %v, want the ready llama3", *opened)
	}
}

// With nothing loaded and nothing ready, warm is targets[0]: the answer that
// never depends on a backend's report.
func TestSelectorWarmFallsBackToFirst(t *testing.T) {
	s, fb, opened := selectorHub(t, `{"any":{"strategy":"warm","targets":["llama3","qwen3-4b"]}}`)
	for i := range fb.models {
		fb.models[i].Loaded = false
	}

	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "", `{"model":"any"}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(*opened) != 1 || (*opened)[0] != "llama3" {
		t.Fatalf("opened = %v, want targets[0]", *opened)
	}
}

// A selector is listed when the asking key can reach one of its targets, and
// with owned_by naming the kind of id it is.
func TestSelectorListedWithGrant(t *testing.T) {
	s, _, _ := selectorHub(t, `{"fast":{"strategy":"pin","targets":["qwen3-4b"]}}`)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", ModelGlobs: grantGlobs(t, "model:qwen*")}})

	list := listed(t, do(t, s, http.MethodGet, "/v1/models", "k1", ""))
	sel, ok := findListed(list, "fast")
	if !ok || sel.OwnedBy != "selector" {
		t.Fatalf("models = %+v, want fast owned by selector", list)
	}
}

// A key with no grant for any target is not shown the selector, so it cannot
// pick an id it would be refused.
func TestSelectorHiddenWithoutGrant(t *testing.T) {
	s, _, _ := selectorHub(t, `{"fast":{"strategy":"pin","targets":["qwen3-4b"]}}`)
	s.SetKeys([]Key{{Name: "phone", Token: "k1", ModelGlobs: grantGlobs(t, "model:llama*")}})

	list := listed(t, do(t, s, http.MethodGet, "/v1/models", "k1", ""))
	if _, ok := findListed(list, "fast"); ok {
		t.Fatalf("models = %+v, want no fast", list)
	}
	if _, ok := findListed(list, "llama3"); !ok {
		t.Fatalf("models = %+v, want llama3 kept", list)
	}
	if rec := do(t, s, http.MethodPost, "/v1/chat/completions", "k1", `{"model":"fast"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("fast: %d, want 403", rec.Code)
	}
}

// Metadata is shown where a client and the owner read a model, its aliases
// included, and nowhere else.
func TestMetadataInModelsAndState(t *testing.T) {
	fb, _ := grantFake()
	s := New([]backend.Backend{fb}, "", "test")
	s.SetConfig("", grantConfig(t, `{"llamacpp":[{"name":"gpu","binary":"llama-server","models":[`+
		`{"id":"qwen3-4b","path":"q.gguf","port":18101,"aliases":["fast-qwen"],`+
		`"metadata":{"quant":"Q4_K_M","task":"chat"}}]}]}`))

	list := listed(t, do(t, s, http.MethodGet, "/v1/models", "", ""))
	for _, id := range []string{"qwen3-4b", "fast-qwen"} {
		m, ok := findListed(list, id)
		if !ok {
			t.Fatalf("%s missing from %+v", id, list)
		}
		if m.Meta["quant"] != "Q4_K_M" || m.Meta["task"] != "chat" {
			t.Fatalf("%s meta = %v", id, m.Meta)
		}
	}
	if m, _ := findListed(list, "llama3"); len(m.Meta) != 0 {
		t.Fatalf("llama3 meta = %v, want none", m.Meta)
	}

	rec := do(t, s, http.MethodGet, "/hub/v1/state", "", "")
	var out struct {
		Models []struct {
			ID   string            `json:"id"`
			Meta map[string]string `json:"meta"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range out.Models {
		if m.ID != "qwen3-4b" {
			continue
		}
		found = true
		if m.Meta["quant"] != "Q4_K_M" {
			t.Fatalf("state meta = %v", m.Meta)
		}
	}
	if !found {
		t.Fatalf("state models = %+v", out.Models)
	}
}

// readyFake is a backend that says which of its models it already holds, the
// way llama.cpp does.
type readyFake struct {
	*fakeBackend
	ready map[string]bool
}

func (r *readyFake) Ready(id string) bool { return r.ready[id] }
