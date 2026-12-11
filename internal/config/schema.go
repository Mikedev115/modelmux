package config

import (
	"encoding/json"
	"reflect"
	"strings"
)

// jsonSchemaURI is the draft JSONSchema writes.
const jsonSchemaURI = "http://json-schema.org/draft-07/schema#"

// rawMessageType is the field type that carries whatever the operator wrote.
var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

// JSONSchema is the shape of hub.json, built from the structs the decoder
// reads rather than from a copy written by hand: a field added to Config
// appears here the moment it exists, so the document cannot drift from the
// file format.
//
// It says what may appear, not what each field means: a Go comment cannot be
// read by reflection, and an invented description would be a second source of
// truth for docs/agents.md. Every object refuses unknown keys, which is the
// rule Load enforces with DisallowUnknownFields.
func JSONSchema() ([]byte, error) {
	g := &schemaGen{defs: map[string]any{}}
	out := map[string]any{
		"$schema": jsonSchemaURI,
		"title":   "modelmux hub.json",
	}
	// The root is written where it is used rather than referenced, so a reader
	// (and a client that points a form at the document) finds the fields it
	// fills in at the top level.
	for k, v := range g.object(reflect.TypeOf(Config{})) {
		out[k] = v
	}
	if len(g.defs) > 0 {
		out["$defs"] = g.defs
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// schemaGen holds the named shapes seen so far, one $defs entry per struct
// type, so a type used in several places is written once and referenced.
type schemaGen struct {
	defs map[string]any
}

// object is the schema of a struct: every exported field under its json name,
// and no other key.
func (g *schemaGen) object(t reflect.Type) map[string]any {
	props := make(map[string]any, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue // unexported: the decoder cannot see it either
		}
		name, ok := jsonFieldName(f)
		if !ok {
			continue
		}
		props[name] = g.value(f.Type)
	}
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
}

// jsonFieldName is the key this field is written under. A tag of "-" hides it,
// as it hides it from encoding/json.
func jsonFieldName(f reflect.StructField) (string, bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		// Untagged: encoding/json uses the Go field name as it is.
		return f.Name, true
	}
	return name, true
}

// value is the schema of one field type.
func (g *schemaGen) value(t reflect.Type) any {
	if t == rawMessageType {
		// A raw message is the JSON value already written by whoever built it;
		// bounding it here would refuse a body ApplyRequestFilters accepts.
		return map[string]any{}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": g.value(t.Elem())}
	case reflect.Map:
		// A map's keys are data, not schema: only the value shape is known.
		return map[string]any{"type": "object", "additionalProperties": g.value(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		return g.named(t)
	}
	return map[string]any{}
}

// named keeps one $defs entry per struct type.
func (g *schemaGen) named(t reflect.Type) any {
	name := t.Name()
	if name == "" {
		// An anonymous struct has no name to reference; it is written in place.
		return g.object(t)
	}
	ref := map[string]any{"$ref": "#/$defs/" + name}
	if _, ok := g.defs[name]; ok {
		return ref
	}
	// Registered before its fields are walked, so a type that refers to itself
	// cannot recurse forever; the reference is valid either way.
	body := map[string]any{}
	g.defs[name] = body
	for k, v := range g.object(t) {
		body[k] = v
	}
	return ref
}
