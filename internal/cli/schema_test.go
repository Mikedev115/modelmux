package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

// schemaNode is the slice of JSON Schema these tests walk: enough to follow a
// $ref and inspect one object's properties.
type schemaNode struct {
	Ref                  string                `json:"$ref"`
	Type                 string                `json:"type"`
	AdditionalProperties json.RawMessage       `json:"additionalProperties"`
	Properties           map[string]schemaNode `json:"properties"`
	Items                *schemaNode           `json:"items"`
	Defs                 map[string]schemaNode `json:"$defs"`
}

func (d schemaNode) deref(t *testing.T, at string, n schemaNode) schemaNode {
	t.Helper()
	if n.Ref == "" {
		return n
	}
	const prefix = "#/$defs/"
	if !strings.HasPrefix(n.Ref, prefix) {
		t.Fatalf("%s: $ref %q is not a $defs reference", at, n.Ref)
	}
	def, ok := d.Defs[strings.TrimPrefix(n.Ref, prefix)]
	if !ok {
		t.Fatalf("%s: $ref %q names no shape in $defs", at, n.Ref)
	}
	return def
}

func mustProp(t *testing.T, n schemaNode, at, name string) schemaNode {
	t.Helper()
	p, ok := n.Properties[name]
	if !ok {
		t.Fatalf("%s has no %q property", at, name)
	}
	return p
}

func mapValue(t *testing.T, d schemaNode, at string, n schemaNode) schemaNode {
	t.Helper()
	var value schemaNode
	if err := json.Unmarshal(n.AdditionalProperties, &value); err != nil {
		t.Fatalf("%s: additionalProperties is not a schema: %v", at, err)
	}
	return d.deref(t, at+" value", value)
}

// The command reads nothing and always answers JSON: exit 0, one document on
// stdout, and -json changes nothing.
func TestSchemaCommandPrintsAJSONDocument(t *testing.T) {
	code, out, stderr := run("schema")
	if code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var doc struct {
		Schema     string                     `json:"$schema"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	if doc.Schema == "" || len(doc.Properties) == 0 {
		t.Fatalf("document = %+v", doc)
	}
	if _, ok := doc.Properties["llamacpp"]; !ok {
		t.Fatal("the document does not name llamacpp")
	}

	if code, withFlag, _ := run("schema", "-json"); code != exitOK || withFlag != out {
		t.Fatalf("-json: exit %d and different output", code)
	}
}

// The schema is built from the config structs, so new hub.json fields must
// appear in it under the right parent shape.
func TestSchemaIncludesRagPricingCacheAndKeyBudgets(t *testing.T) {
	code, out, stderr := run("schema")
	if code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var doc schemaNode
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}

	rag := doc.deref(t, "root.rag", mustProp(t, doc, "root", "rag"))
	for _, name := range []string{"dir", "default_embedding_model", "chunk_chars", "chunk_overlap_chars", "max_file_bytes"} {
		mustProp(t, rag, "rag", name)
	}

	settings := mapValue(t, doc, "root.model_settings", mustProp(t, doc, "root", "model_settings"))
	for _, name := range []string{"priority", "pricing", "cache"} {
		mustProp(t, settings, "model_settings[]", name)
	}
	pricing := doc.deref(t, "model_settings[].pricing", mustProp(t, settings, "model_settings[]", "pricing"))
	for _, name := range []string{"input_per_mtok", "output_per_mtok"} {
		mustProp(t, pricing, "pricing", name)
	}
	cache := doc.deref(t, "model_settings[].cache", mustProp(t, settings, "model_settings[]", "cache"))
	for _, name := range []string{"ttl", "max_entries", "max_bytes"} {
		mustProp(t, cache, "cache", name)
	}

	keys := doc.deref(t, "root.keys", mustProp(t, doc, "root", "keys"))
	if keys.Type != "array" || keys.Items == nil {
		t.Fatalf("keys = %+v, want an array with items", keys)
	}
	key := doc.deref(t, "keys[]", *keys.Items)
	for _, name := range []string{"monthly_usd", "tpm", "daily_tokens"} {
		mustProp(t, key, "keys[]", name)
	}

	selectors := mapValue(t, doc, "root.selectors", mustProp(t, doc, "root", "selectors"))
	strategy := mustProp(t, selectors, "selectors[]", "strategy")
	if strategy.Type != "string" {
		t.Fatalf("selectors[].strategy type = %q, want string", strategy.Type)
	}
	// The schema is structural and carries no enum for strategy; least_busy is
	// a value Normalize accepts, so assert that alongside the strategy shape.
	if config.SelectorLeastBusy != "least_busy" {
		t.Fatalf("SelectorLeastBusy = %q, want least_busy", config.SelectorLeastBusy)
	}
	cfg := &config.Config{
		Ollama: []config.OllamaSpec{{Name: "local"}},
		LlamaCPP: []config.LlamaCPPSpec{{
			Name:   "gpu",
			Binary: "llama-server",
			Models: []config.LlamaModel{{ID: "m1", Path: "m1.gguf", Port: 18080}},
		}},
		Selectors: map[string]config.Selector{
			"fast": {Strategy: config.SelectorLeastBusy, Targets: []string{"m1"}},
		},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("least_busy selector: %v", err)
	}
}
