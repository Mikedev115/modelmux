package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// schemaNode is the part of a JSON Schema these tests read: enough to follow a
// $ref and to look at one object's properties.
type schemaNode struct {
	Ref                  string                `json:"$ref"`
	Type                 string                `json:"type"`
	AdditionalProperties json.RawMessage       `json:"additionalProperties"`
	Properties           map[string]schemaNode `json:"properties"`
	Items                *schemaNode           `json:"items"`
	Defs                 map[string]schemaNode `json:"$defs"`
}

// deref follows the reference a named shape is written as.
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

func property(t *testing.T, n schemaNode, at, name string) schemaNode {
	t.Helper()
	p, ok := n.Properties[name]
	if !ok {
		t.Fatalf("%s has no %q property", at, name)
	}
	return p
}

// The document is the file format, so it must name every top-level key and
// reach the entry the file actually writes: a models[] item, not just the
// shapes the root mentions.
func TestJSONSchemaDescribesHubJSON(t *testing.T) {
	data, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	var doc schemaNode
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("JSONSchema is not JSON: %v", err)
	}
	if doc.Type != "object" {
		t.Fatalf("root type = %q, want object", doc.Type)
	}
	if string(doc.AdditionalProperties) != "false" {
		t.Fatalf("root additionalProperties = %s, want false", doc.AdditionalProperties)
	}
	for _, name := range []string{"bind", "token_env", "ollama", "llamacpp", "nodes", "routes", "keys", "selectors", "anthropic", "google"} {
		if _, ok := doc.Properties[name]; !ok {
			t.Errorf("root has no %q property", name)
		}
	}

	llama := doc.deref(t, "llamacpp", property(t, doc, "root", "llamacpp"))
	if llama.Type != "array" || llama.Items == nil {
		t.Fatalf("llamacpp = %+v, want an array with items", llama)
	}
	spec := doc.deref(t, "llamacpp.items", *llama.Items)
	models := doc.deref(t, "llamacpp.models", property(t, spec, "llamacpp", "models"))
	if models.Type != "array" || models.Items == nil {
		t.Fatalf("llamacpp.models = %+v, want an array with items", models)
	}
	model := doc.deref(t, "llamacpp.models.items", *models.Items)
	if string(model.AdditionalProperties) != "false" {
		t.Fatalf("a models[] item additionalProperties = %s, want false", model.AdditionalProperties)
	}
	for _, name := range []string{"env", "check_path", "aliases", "hidden", "use_model_name", "filters", "capabilities", "idle_timeout", "start_timeout", "protect", "concurrency_limit", "metadata"} {
		if _, ok := model.Properties[name]; !ok {
			t.Errorf("llamacpp.models[] has no %q property", name)
		}
	}

	// The document is structural on purpose: a comment cannot be read by
	// reflection, so a description here could only be a second copy of
	// docs/agents.md that nothing keeps true.
	if strings.Contains(string(data), `"description"`) {
		t.Error("the schema carries a description; it is meant to be structural only")
	}
}

// Every named shape refuses what it does not declare, which is what Load does
// with DisallowUnknownFields.
func TestJSONSchemaRefusesUnknownKeysEverywhere(t *testing.T) {
	data, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	var doc schemaNode
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("JSONSchema is not JSON: %v", err)
	}
	if len(doc.Defs) == 0 {
		t.Fatal("no $defs: every nested shape was inlined")
	}
	for name, def := range doc.Defs {
		if def.Type != "object" {
			t.Errorf("$defs.%s type = %q, want object", name, def.Type)
		}
		if string(def.AdditionalProperties) != "false" {
			t.Errorf("$defs.%s additionalProperties = %s, want false", name, def.AdditionalProperties)
		}
		if len(def.Properties) == 0 {
			t.Errorf("$defs.%s declares no properties", name)
		}
	}
}
