package server

import (
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// fieldRef is one JSON name a struct exposes, kept with its owner so a
// missing control names Config.bind or LlamaModel.filters rather than only
// the bare name.
type fieldRef struct {
	owner string
	name  string
}

var (
	timeType  = reflect.TypeOf(time.Time{})
	entryType = reflect.TypeOf(config.Entry{})
)

// collectConfigFields walks every exported struct reachable from typ through
// pointers, slices, arrays and maps. Unexported fields, json:"-", time.Time
// and the transport wrapper config.Entry are skipped; an untagged exported
// field is named as encoding/json names it.
func collectConfigFields(typ reflect.Type, seen map[reflect.Type]bool, out *[]fieldRef) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch typ.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		collectConfigFields(typ.Elem(), seen, out)
	case reflect.Struct:
		if typ == timeType || typ == entryType || seen[typ] {
			return
		}
		seen[typ] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := f.Tag.Get("json")
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" {
				continue
			}
			fieldType := f.Type
			for fieldType.Kind() == reflect.Pointer {
				fieldType = fieldType.Elem()
			}
			if fieldType == timeType {
				continue
			}
			if name == "" {
				name = f.Name
			}
			*out = append(*out, fieldRef{owner: typ.Name(), name: name})
			collectConfigFields(f.Type, seen, out)
		}
	}
}

// stripJSComments blanks comments but keeps newlines and string literals, so
// a commented-out data-field marker can never satisfy the test.
func stripJSComments(src string) string {
	out := []byte(src)
	const (
		normal = iota
		lineComment
		blockComment
		singleQuote
		doubleQuote
		backtick
	)
	state := normal
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch state {
		case normal:
			switch c {
			case '/':
				if i+1 < len(src) && src[i+1] == '/' {
					out[i], out[i+1] = ' ', ' '
					i++
					state = lineComment
				} else if i+1 < len(src) && src[i+1] == '*' {
					out[i], out[i+1] = ' ', ' '
					i++
					state = blockComment
				}
			case '\'':
				state = singleQuote
			case '"':
				state = doubleQuote
			case '`':
				state = backtick
			}
		case lineComment:
			if c == '\n' || c == '\r' {
				state = normal
			} else {
				out[i] = ' '
			}
		case blockComment:
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				out[i], out[i+1] = ' ', ' '
				i++
				state = normal
			} else if c != '\n' && c != '\r' {
				out[i] = ' '
			}
		case singleQuote:
			if c == '\\' && i+1 < len(src) {
				i++
			} else if c == '\'' {
				state = normal
			}
		case doubleQuote:
			if c == '\\' && i+1 < len(src) {
				i++
			} else if c == '"' {
				state = normal
			}
		case backtick:
			if c == '\\' && i+1 < len(src) {
				i++
			} else if c == '`' {
				state = normal
			}
		}
	}
	return string(out)
}

var (
	firstFunctionRe = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:async[ \t]+)?function[ \t]`)
	topInventoryRe  = regexp.MustCompile(`(?m)^[ \t]*const[ \t]+[A-Z][A-Z0-9_]*[ \t]*=[ \t]*[\[{]`)
	dataFieldRe     = regexp.MustCompile(`['"]data-field['"]\s*:\s*['"]([^'"]+)['"]|data-field\s*=\s*["']([^"']+)["']`)
)

// stripTopInventories blanks top-of-file UPPERCASE const arrays/objects before
// the first function, where manifest lists of field names live. They are not
// form-building code and must not count as controls.
func stripTopInventories(src string) string {
	limit := len(src)
	if loc := firstFunctionRe.FindStringIndex(src); loc != nil {
		limit = loc[0]
	}
	head := src[:limit]
	locs := topInventoryRe.FindAllStringIndex(head, -1)
	if len(locs) == 0 {
		return src
	}
	var b strings.Builder
	cursor := 0
	for _, loc := range locs {
		if loc[0] < cursor {
			continue
		}
		rel := strings.IndexAny(src[loc[0]:loc[1]], "[{")
		if rel < 0 {
			continue
		}
		open := loc[0] + rel
		end := balancedEnd(src, open)
		if end < 0 || end > limit {
			continue
		}
		b.WriteString(src[cursor:loc[0]])
		b.WriteString(blankJS(src[loc[0]:end]))
		cursor = end
	}
	b.WriteString(src[cursor:])
	return b.String()
}

// balancedEnd finds the byte after the bracket matching the one at open,
// ignoring brackets inside quoted strings.
func balancedEnd(src string, open int) int {
	depth := 0
	var quote byte
	for i := open; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(src) {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func blankJS(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c != '\n' && c != '\r' {
			b[i] = ' '
		}
	}
	return string(b)
}

// dataFieldMarkers returns every field name bound to a form control through a
// data-field attribute in non-comment form-building code.
func dataFieldMarkers(src string) map[string]bool {
	out := map[string]bool{}
	for _, m := range dataFieldRe.FindAllStringSubmatch(src, -1) {
		name := m[1]
		if name == "" {
			name = m[2]
		}
		if name != "" {
			out[name] = true
		}
	}
	return out
}

// TestEveryConfigFieldIsEditableInTheUI discovers every JSON field of every
// exported struct reachable from config.Config and requires a form control
// carrying data-field="<name>" (in the JS object-literal form) in the
// non-comment, non-inventory form-building code of settings.js or backends.js.
// Adding a config field without a control, or removing a control, fails here
// and prints the missing field.
func TestEveryConfigFieldIsEditableInTheUI(t *testing.T) {
	var fields []fieldRef
	collectConfigFields(reflect.TypeOf(config.Config{}), map[reflect.Type]bool{}, &fields)
	if len(fields) == 0 {
		t.Fatal("no config fields discovered")
	}

	markers := map[string]bool{}
	for _, name := range []string{"ui/views/settings.js", "ui/views/backends.js", "ui/views/models.js", "ui/views/routes.js"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		clean := stripTopInventories(stripJSComments(string(raw)))
		for field := range dataFieldMarkers(clean) {
			markers[field] = true
		}
	}
	if len(markers) == 0 {
		t.Fatal("no data-field controls found in UI view files")
	}

	seen := map[string]bool{}
	var missing []string
	for _, f := range fields {
		key := f.owner + "." + f.name
		if seen[key] {
			continue
		}
		seen[key] = true
		if !markers[f.name] {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("JSON fields with no data-field form control in settings.js or backends.js: %s", strings.Join(missing, ", "))
	}
}
