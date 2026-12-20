package backend

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestFiltersNonObjectBodiesPassThrough(t *testing.T) {
	bodies := [][]byte{
		nil,
		{},
		[]byte("   "),
		[]byte(`[1,2]`),
		[]byte(`42`),
		[]byte(`"text"`),
		[]byte(`null`),
		[]byte(`not json`),
		[]byte(`{bad`),
	}
	for _, body := range bodies {
		out, err := ApplyRequestFilters(body, []string{"a"}, map[string]json.RawMessage{"b": json.RawMessage(`1`)})
		if err != nil || !bytes.Equal(out, body) {
			t.Errorf("body %q: out = %q err = %v, want it returned unchanged", body, out, err)
		}
	}
}

func TestFiltersStripNestedAndArrayIndex(t *testing.T) {
	body := []byte(`{
		"model":"m",
		"a":{"b":1,"c":2},
		"stop":["x","y","z"],
		"arr":[{"k":1,"j":2},{"k":3}],
		"keep":true
	}`)
	out, err := ApplyRequestFilters(body, []string{"a.b", "stop.1", "stop.-1", "stop.9", "arr.0.k", "missing.path"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var got map[string]any
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("out %s: %v", out, err)
	}
	if got["model"] != "m" || got["keep"] != true {
		t.Errorf("kept fields = %v", got)
	}
	a, ok := got["a"].(map[string]any)
	if !ok || len(a) != 1 || a["c"] != json.Number("2") {
		t.Errorf("a = %v, want only c left", got["a"])
	}
	stop, ok := got["stop"].([]any)
	if !ok || len(stop) != 2 || stop[0] != "x" || stop[1] != "z" {
		t.Errorf("stop = %v, want index 1 removed and out-of-range indexes ignored", got["stop"])
	}
	arr, ok := got["arr"].([]any)
	if !ok || len(arr) != 2 {
		t.Fatalf("arr = %v", got["arr"])
	}
	first := arr[0].(map[string]any)
	if _, exists := first["k"]; exists || first["j"] != json.Number("2") {
		t.Errorf("arr[0] = %v, want nested k stripped and j kept", first)
	}
	if arr[1].(map[string]any)["k"] != json.Number("3") {
		t.Errorf("arr[1] = %v, want untouched", arr[1])
	}
}

func TestFiltersSetCreatesNestedObjectsAndMerges(t *testing.T) {
	out, err := ApplyRequestFilters([]byte(`{"a":{"keep":1}}`), nil, map[string]json.RawMessage{
		"a.b.c": json.RawMessage(`5`),
		"a.b.d": json.RawMessage(`"x"`),
		"n":     json.RawMessage(`true`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("out %s: %v", out, err)
	}
	a := got["a"].(map[string]any)
	if a["keep"] != float64(1) {
		t.Errorf("a = %v, want existing key kept", a)
	}
	b := a["b"].(map[string]any)
	if b["c"] != float64(5) || b["d"] != "x" {
		t.Errorf("a.b = %v, want both writes at the nested path", b)
	}
	if got["n"] != true {
		t.Errorf("n = %v, want true", got["n"])
	}
}

func TestFiltersOptionalSetSkipsExistingIncludingNull(t *testing.T) {
	body := []byte(`{"temperature":null,"seed":0,"nested":{"k":"v"}}`)
	out, err := ApplyRequestFilters(body, nil, map[string]json.RawMessage{
		"temperature?": json.RawMessage(`0.7`),
		"seed?":        json.RawMessage(`99`),
		"nested.k?":    json.RawMessage(`"z"`),
		"missing?":     json.RawMessage(`"filled"`),
		"nested.new?":  json.RawMessage(`"new"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var got map[string]any
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("out %s: %v", out, err)
	}
	if v, exists := got["temperature"]; !exists || v != nil {
		t.Errorf("temperature = %v (exists %v), want the client's null kept", v, exists)
	}
	if got["seed"] != json.Number("0") {
		t.Errorf("seed = %v, want the client's 0 kept", got["seed"])
	}
	nested := got["nested"].(map[string]any)
	if nested["k"] != "v" || nested["new"] != "new" {
		t.Errorf("nested = %v, want k kept and new written", nested)
	}
	if got["missing"] != "filled" {
		t.Errorf("missing = %v, want the optional write where the path was absent", got["missing"])
	}
}

func TestFiltersRefusesModelPathInAnyCase(t *testing.T) {
	for _, path := range []string{"model", "MODEL", "Model", "model.name", "MODEL.x"} {
		if _, err := ApplyRequestFilters([]byte(`{"model":"m"}`), []string{path}, nil); err == nil || !strings.Contains(err.Error(), "model") {
			t.Errorf("strip %q: err = %v, want a refusal naming model", path, err)
		}
	}
	for _, key := range []string{"model", "Model", "model.x", "MODEL?", "mOdEl.sub?"} {
		if _, err := ApplyRequestFilters([]byte(`{"model":"m"}`), nil, map[string]json.RawMessage{key: json.RawMessage(`"x"`)}); err == nil || !strings.Contains(err.Error(), "model") {
			t.Errorf("set %q: err = %v, want a refusal naming model", key, err)
		}
	}
	// A key that merely starts with the letters is not the model field.
	if _, err := ApplyRequestFilters([]byte(`{"model_extra":1}`), []string{"model_extra"}, nil); err != nil {
		t.Errorf("strip model_extra: %v, want an ordinary path allowed", err)
	}
}

func TestFiltersSetIntoScalarErrors(t *testing.T) {
	cases := []struct {
		name string
		body string
		key  string
		want string
	}{
		{"object path through number", `{"a":1}`, "a.b", "holds a value"},
		{"object path through string", `{"a":"s"}`, "a.b.c", "holds a value"},
		{"array path through scalar", `{"arr":[1,2]}`, "arr.0.x", "holds a value"},
		{"index out of range", `{"arr":[1]}`, "arr.5", "not in the array"},
	}
	for _, tc := range cases {
		_, err := ApplyRequestFilters([]byte(tc.body), nil, map[string]json.RawMessage{tc.key: json.RawMessage(`2`)})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it naming %q", tc.name, err, tc.want)
		}
	}
}

func TestFiltersInvalidSetValueErrors(t *testing.T) {
	_, err := ApplyRequestFilters([]byte(`{}`), nil, map[string]json.RawMessage{"a": json.RawMessage(`{`)})
	if err == nil || !strings.Contains(err.Error(), "is not JSON") {
		t.Fatalf("err = %v, want an error naming the invalid set value", err)
	}
}

func TestFiltersLargeIntegersKeepExactDigits(t *testing.T) {
	body := []byte(`{"seed":12345678901234567890,"id":9007199254740993,"x":1}`)
	out, err := ApplyRequestFilters(body, []string{"x"}, map[string]json.RawMessage{
		"big": json.RawMessage(`9007199254740993`),
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{
		`"seed":12345678901234567890`,
		`"id":9007199254740993`,
		`"big":9007199254740993`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("out = %s, want %s preserved", text, want)
		}
	}
	if strings.Contains(text, `"x"`) {
		t.Errorf("out = %s, want x stripped", text)
	}
}

func TestSetModelName(t *testing.T) {
	for _, body := range [][]byte{[]byte(`[1]`), []byte(`"x"`), []byte(`not json`)} {
		out, err := SetModelName(body, "server-name")
		if err != nil || !bytes.Equal(out, body) {
			t.Errorf("SetModelName(%q) = %q, %v, want non-object returned untouched", body, out, err)
		}
	}
	same, err := SetModelName([]byte(`{"model":"old"}`), "")
	if err != nil || string(same) != `{"model":"old"}` {
		t.Errorf("SetModelName with empty name = %s, %v, want identity", same, err)
	}
	out, err := SetModelName([]byte(`{"model":"old","seed":9007199254740993,"keep":true}`), "server-name")
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{`"model":"server-name"`, `"seed":9007199254740993`, `"keep":true`} {
		if !strings.Contains(text, want) {
			t.Errorf("out = %s, want %s", text, want)
		}
	}
}
