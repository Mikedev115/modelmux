package cli

import (
	"encoding/json"
	"testing"
)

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
