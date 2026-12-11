package backend

// Rewrites of a request body on its way to a model server: the dotted paths a
// model's filters strip or set, and the name a server knows the model by. Both
// live in hub.json, and both are applied here rather than in every adapter so
// two adapters cannot rewrite one body differently.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ApplyRequestFilters rewrites a request body with what a model declares:
// every path in strip is removed from it, then every path in set is written
// with its raw JSON value. A path is dotted — "a.b" is a nested key, "stop.0"
// the first element of the stop array.
//
// A body that is not a JSON object — empty, an array, a scalar, text that is
// not JSON — is returned untouched and without an error. The adapters call
// this on whatever a client sent, and a body this layer cannot read is one the
// backend may still understand; refusing it here would turn a working request
// into a hub error.
func ApplyRequestFilters(body []byte, strip []string, set map[string]json.RawMessage) ([]byte, error) {
	if len(strip) == 0 && len(set) == 0 {
		return body, nil
	}
	obj, ok := decodeObject(body)
	if !ok {
		return body, nil
	}
	for _, path := range strip {
		if err := guardModelPath(path); err != nil {
			return nil, err
		}
		deletePath(obj, splitPath(path))
	}
	// Sorted, so a configuration with two bad keys reports the same one on
	// every start and a test can name it.
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		path, optional := strings.CutSuffix(key, "?")
		if err := guardModelPath(path); err != nil {
			return nil, err
		}
		// "?" means the client's own value wins: the path is written only
		// where the body has none, so a parameter the caller chose survives.
		if optional {
			if _, exists := lookupPath(obj, splitPath(path)); exists {
				continue
			}
		}
		var value any
		dec := json.NewDecoder(bytes.NewReader(set[key]))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("filters: set_params %q is not JSON: %w", key, err)
		}
		if err := setPath(obj, splitPath(path), value); err != nil {
			return nil, fmt.Errorf("filters: set_params %q: %w", key, err)
		}
	}
	return json.Marshal(obj)
}

// SetModelName writes name into the body's top-level model field and leaves
// every other key as it was. A body that is not a JSON object is returned
// untouched: there is no field to write, and the adapter's own error will say
// what the server made of it.
func SetModelName(body []byte, name string) ([]byte, error) {
	if name == "" {
		return body, nil
	}
	obj, ok := decodeObject(body)
	if !ok {
		return body, nil
	}
	obj["model"] = name
	return json.Marshal(obj)
}

// decodeObject reads a body that is a JSON object. Anything else answers
// false, so the caller can pass it through untouched.
//
// Numbers decode as json.Number rather than float64: a seed, a nanosecond
// timestamp or an id-shaped integer goes back out as the exact digits the
// client wrote. A float64 would lose the low digits of a long integer and
// print 1e+06 where the server reads a count.
func decodeObject(body []byte) (map[string]any, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, false
	}
	return obj, true
}

// guardModelPath refuses a filter that names the body's model. Routing decides
// which model is asked for, and use_model_name is the one field that may
// change what the backend is told; a second writer here could ask a server for
// a model this hub never resolved. Normalize refuses one as well, and this is
// the door a configuration built in code would otherwise walk through.
func guardModelPath(path string) error {
	first, _, _ := strings.Cut(path, ".")
	if strings.EqualFold(first, "model") {
		return fmt.Errorf("filters: path %q names model, which only use_model_name may rewrite", path)
	}
	return nil
}

func splitPath(path string) []string { return strings.Split(path, ".") }

// deletePath removes one path from a decoded object. A path that is not there
// is a no-op: a filter may well name a field the client left out.
func deletePath(obj map[string]any, parts []string) {
	if len(parts) == 0 {
		return
	}
	if len(parts) == 1 {
		delete(obj, parts[0])
		return
	}
	child, ok := obj[parts[0]]
	if !ok {
		return
	}
	obj[parts[0]] = deleteIn(child, parts[1:])
}

// deleteIn removes a path below a node and answers the node that replaces it:
// removing an element of an array shortens the array, and the parent has to be
// handed the shorter one back.
func deleteIn(node any, parts []string) any {
	if len(parts) == 0 {
		return node
	}
	switch n := node.(type) {
	case map[string]any:
		deletePath(n, parts)
		return n
	case []any:
		i, err := strconv.Atoi(parts[0])
		if err != nil || i < 0 || i >= len(n) {
			return n
		}
		if len(parts) == 1 {
			return append(n[:i], n[i+1:]...)
		}
		n[i] = deleteIn(n[i], parts[1:])
		return n
	}
	return node
}

// lookupPath answers the value at a path and whether the path exists. A key
// that is present with a null value exists: "?" asks whether the client said
// anything, and null is something it said.
func lookupPath(node any, parts []string) (any, bool) {
	for _, part := range parts {
		switch n := node.(type) {
		case map[string]any:
			v, ok := n[part]
			if !ok {
				return nil, false
			}
			node = v
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(n) {
				return nil, false
			}
			node = n[i]
		default:
			return nil, false
		}
	}
	return node, true
}

// setPath writes value at a path, creating the objects a missing path needs.
// A path that runs into a value of another type is an error rather than a
// silent miss: the operator declared the write, and a body that cannot hold it
// would answer a question the configuration does not describe.
func setPath(obj map[string]any, parts []string, value any) error {
	if len(parts) == 0 {
		return fmt.Errorf("empty path")
	}
	var node any = obj
	for i, part := range parts {
		last := i == len(parts)-1
		switch n := node.(type) {
		case map[string]any:
			if last {
				n[part] = value
				return nil
			}
			next, ok := n[part]
			if !ok {
				child := map[string]any{}
				n[part] = child
				node = child
				continue
			}
			node = next
		case []any:
			j, err := strconv.Atoi(part)
			if err != nil || j < 0 || j >= len(n) {
				return fmt.Errorf("index %q is not in the array at %q", part, strings.Join(parts[:i], "."))
			}
			if last {
				n[j] = value
				return nil
			}
			node = n[j]
		default:
			return fmt.Errorf("%q holds a value, not an object", strings.Join(parts[:i], "."))
		}
	}
	return nil
}
