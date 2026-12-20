package server

import (
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	uiImportRe      = regexp.MustCompile(`\bfrom\s+['"]([^'"]+)['"]`)
	uiDataIconRe    = regexp.MustCompile(`(?i)data-icon=["']([^"']+)["']`)
	uiGlyphRe       = regexp.MustCompile(`(?m)^  ([A-Za-z][A-Za-z0-9]*): (\[|\{)`)
	uiGlyphAliasRe  = regexp.MustCompile(`(?m)^GLYPHS\.([A-Za-z][A-Za-z0-9]*)\s*=`)
	uiPageEntryRe   = regexp.MustCompile(`(?m)^[ \t]*'([^']+)':[ \t]*\{`)
	uiCSSURLRe      = regexp.MustCompile(`url\(\s*['"]?([^'")]+)['"]?\s*\)`)
	uiInlineHandler = regexp.MustCompile(`(?i)<[^>]*\son[a-z]+\s*=`)
	uiScriptTagRe   = regexp.MustCompile(`(?is)<script\b([^>]*)>`)
	uiScriptSrcRe   = regexp.MustCompile(`(?i)(^|\s)src\s*=`)
)

func TestUIShellIsServedForEveryPageAndNothingElse(t *testing.T) {
	s, _ := newTestServer("")
	for _, path := range []string{"/", "/connect", "/models", "/backends", "/routes", "/analytics", "/settings", "/try"} {
		rec := do(t, s, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Fatalf("%s: content type %q", path, ct)
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("%s: no Content-Security-Policy", path)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `id="view"`) {
			t.Fatalf("%s: the shell body is missing", path)
		}
		if !strings.Contains(body, `id="lang"`) {
			t.Fatalf("%s: the shell has no language menu", path)
		}
	}
	rec := do(t, s, http.MethodGet, "/nope", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/nope: %d, want 404 so a mistyped path never looks like a page", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Not found") || !strings.Contains(rec.Body.String(), `href="/"`) {
		t.Fatalf("/nope body = %q, want a page that says what does exist and a way back", rec.Body)
	}
}

func TestUIAssetsAreServedWithTheirTypes(t *testing.T) {
	s, _ := newTestServer("")
	cases := map[string]string{
		"/ui/app.css":             "text/css",
		"/ui/app.js":              "javascript",
		"/ui/lib.js":              "javascript",
		"/ui/views/overview.js":   "javascript",
		"/ui/views/settings.js":   "javascript",
		"/ui/views/try.js":        "javascript",
		"/ui/styles/settings.css":                  "text/css",
		"/ui/views/connect.js":                     "javascript",
		"/ui/views/analytics.js":                   "javascript",
		"/ui/fonts/plex-thai-sans-thai-400.woff2":  "font/woff2",
		"/ui/fonts/inter-latin-400.woff2":          "font/woff2",
	}
	for path, want := range cases {
		rec := do(t, s, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, want) {
			t.Fatalf("%s: content type %q, want %s", path, ct, want)
		}
	}
}

func TestUISafeAssetsAreSelfContained(t *testing.T) {
	err := fs.WalkDir(uiRoot, "ui", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// Font files and the licence text beside them are not page assets:
		// the bytes are binary and the licence carries its own URLs, so the
		// text checks below would report references the page never makes.
		if strings.HasSuffix(path, ".woff2") || strings.HasSuffix(path, ".txt") {
			return nil
		}
		raw, readErr := uiRoot.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		// The SVG namespace is a name, not a network reference; everything else
		// would be a request off this machine that the CSP would refuse.
		body := strings.ReplaceAll(string(raw), `xmlns="http://www.w3.org/2000/svg"`, "")
		for _, bad := range []string{"http://", "https://"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s: carries %q, so the page is not self-contained", path, bad)
			}
		}
		if strings.HasSuffix(path, ".js") {
			for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function", "document.write"} {
				if strings.Contains(body, bad) {
					t.Errorf("%s: uses %s; every value from the hub is written as a text node and no code is built from strings", path, bad)
				}
			}
		}
		if strings.HasSuffix(path, ".html") {
			if m := uiInlineHandler.FindString(body); m != "" {
				t.Errorf("%s: carries inline event handler %q, which the CSP refuses", path, m)
			}
			for _, m := range uiScriptTagRe.FindAllStringSubmatch(body, -1) {
				if !uiScriptSrcRe.MatchString(m[1]) {
					t.Errorf("%s: carries a <script> with no src, which the CSP refuses", path)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUISafeShellHasNoInlineCode(t *testing.T) {
	raw, err := uiRoot.ReadFile("ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, bad := range []string{"onclick=", "onsubmit=", "oninput=", "<script>"} {
		if strings.Contains(body, bad) {
			t.Fatalf("index.html carries %q, which the CSP refuses; behaviour belongs in app.js", bad)
		}
	}
	if !strings.Contains(body, `<script type="module" src="/ui/app.js">`) {
		t.Fatal("index.html does not load its module")
	}
}

func TestUIAssetsAreNotCached(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodGet, "/ui/app.js", "", "")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store: an embedded file has no date to revalidate against", got)
	}
}

func TestUISecurityHeadersAreComplete(t *testing.T) {
	s, _ := newTestServer("")
	for _, path := range []string{"/models", "/ui/app.js"} {
		rec := do(t, s, http.MethodGet, path, "", "")
		want := map[string]string{
			"Referrer-Policy":              "no-referrer",
			"Cross-Origin-Opener-Policy":   "same-origin",
			"Cross-Origin-Resource-Policy": "same-origin",
			"X-Content-Type-Options":       "nosniff",
		}
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Fatalf("%s: %s = %q, want %q", path, name, got, value)
			}
		}
		if rec.Header().Get("Permissions-Policy") == "" {
			t.Fatalf("%s: Permissions-Policy is missing", path)
		}
	}
}

func TestUIFaviconIsServed(t *testing.T) {
	s, _ := newTestServer("")
	rec := do(t, s, http.MethodGet, "/ui/favicon.svg", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("favicon: %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "svg") {
		t.Fatalf("favicon content type = %q", ct)
	}
}

func uiTestRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := uiRoot.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func uiTestFiles(t *testing.T, ext string) []string {
	t.Helper()
	var out []string
	err := fs.WalkDir(uiRoot, "ui", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ext) {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// uiTestStrings parses the STRINGS table in i18n.js into locale -> key -> raw
// value text (enough to count %s placeholders).
func uiTestStrings(t *testing.T) map[string]map[string]string {
	t.Helper()
	src := uiTestRead(t, "ui/i18n.js")
	localeRe := regexp.MustCompile(`^  ([A-Za-z0-9_-]+): \{$`)
	keyRe := regexp.MustCompile(`^    ([A-Za-z0-9_]+): (.*)$`)
	out := map[string]map[string]string{}
	var cur map[string]string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if m := localeRe.FindStringSubmatch(line); m != nil {
			cur = map[string]string{}
			out[m[1]] = cur
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, "  }") {
			cur = nil
			continue
		}
		if m := keyRe.FindStringSubmatch(line); m != nil {
			cur[m[1]] = m[2]
		}
	}
	if len(out) == 0 {
		t.Fatal("i18n.js: no locale table parsed")
	}
	if _, ok := out["en"]; !ok {
		t.Fatal("i18n.js: no en locale")
	}
	return out
}

func TestUII18nLocaleParity(t *testing.T) {
	locales := uiTestStrings(t)
	enKeys := map[string]bool{}
	for k := range locales["en"] {
		if k != "_name" {
			enKeys[k] = true
		}
	}
	if len(enKeys) == 0 {
		t.Fatal("i18n.js: en locale has no keys")
	}
	for code, loc := range locales {
		if _, ok := loc["_name"]; !ok {
			t.Errorf("i18n.js: locale %q has no _name", code)
		}
		if code == "en" {
			continue
		}
		got := map[string]bool{}
		for k := range loc {
			if k != "_name" {
				got[k] = true
			}
		}
		var missing, extra []string
		for k := range enKeys {
			if !got[k] {
				missing = append(missing, k)
			}
		}
		for k := range got {
			if !enKeys[k] {
				extra = append(extra, k)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)
		if len(missing) > 0 {
			t.Errorf("i18n.js: locale %s is missing keys present in en: %s", code, strings.Join(missing, ", "))
		}
		if len(extra) > 0 {
			t.Errorf("i18n.js: locale %s has keys absent from en: %s", code, strings.Join(extra, ", "))
		}
	}
}

type uiTCall struct {
	file    string
	line    int
	key     string
	literal bool
	args    int
}

func uiJSIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func uiJSIdentPart(c byte) bool {
	return uiJSIdentStart(c) || (c >= '0' && c <= '9')
}

func uiJSStringLiteral(arg string) (string, bool) {
	arg = strings.TrimSpace(arg)
	if len(arg) < 2 {
		return "", false
	}
	q := arg[0]
	if q != '\'' && q != '"' {
		return "", false
	}
	var b strings.Builder
	for i := 1; i < len(arg); i++ {
		c := arg[i]
		if c == '\\' && i+1 < len(arg) {
			i++
			b.WriteByte(arg[i])
			continue
		}
		if c == q {
			if strings.TrimSpace(arg[i+1:]) != "" {
				return "", false
			}
			return b.String(), true
		}
		b.WriteByte(c)
	}
	return "", false
}

func uiTestParseTCall(src string, open int) (args int, key string, literal bool) {
	n := len(src)
	paren, bracket, brace := 1, 0, 0
	argStart := open + 1
	var parts []string
	for i := open + 1; i < n; {
		c := src[i]
		if c == '\'' || c == '"' || c == '`' {
			q := c
			i++
			for i < n {
				if src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == q {
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			paren--
			if paren == 0 {
				parts = append(parts, strings.TrimSpace(src[argStart:i]))
				if len(parts) == 1 && parts[0] == "" {
					parts = nil
				}
				if len(parts) > 0 {
					key, literal = uiJSStringLiteral(parts[0])
				}
				return len(parts), key, literal
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		case ',':
			if paren == 1 && bracket == 0 && brace == 0 {
				parts = append(parts, strings.TrimSpace(src[argStart:i]))
				argStart = i + 1
			}
		}
		i++
	}
	return 0, "", false
}

// uiTestScanTCalls finds calls to t( in JS source, ignoring comments and
// strings, and reports the literal first argument when there is one.
func uiTestScanTCalls(src, file string) []uiTCall {
	var calls []uiTCall
	n := len(src)
	line := 1
	for i := 0; i < n; {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
		case c == '\'' || c == '"' || c == '`':
			q := c
			i++
			for i < n {
				if src[i] == '\\' && i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if src[i] == '\n' {
					line++
				}
				if src[i] == q {
					i++
					break
				}
				i++
			}
		case uiJSIdentStart(c):
			start := i
			startLine := line
			i++
			for i < n && uiJSIdentPart(src[i]) {
				i++
			}
			ident := src[start:i]
			if ident != "t" || (start > 0 && src[start-1] == '.') {
				continue
			}
			k := i
			for k < n && (src[k] == ' ' || src[k] == '\t' || src[k] == '\r' || src[k] == '\n') {
				k++
			}
			if k >= n || src[k] != '(' {
				continue
			}
			line += strings.Count(src[i:k], "\n")
			args, key, literal := uiTestParseTCall(src, k)
			calls = append(calls, uiTCall{file: file, line: startLine, key: key, literal: literal, args: args})
			i = k + 1
		default:
			i++
		}
	}
	return calls
}

func TestUII18nLiteralCallsUseKnownKeysAndPlaceholders(t *testing.T) {
	locales := uiTestStrings(t)
	en := locales["en"]
	literalCalls := 0
	for _, file := range uiTestFiles(t, ".js") {
		src := uiTestRead(t, file)
		for _, call := range uiTestScanTCalls(src, file) {
			if !call.literal {
				continue
			}
			literalCalls++
			value, ok := en[call.key]
			if !ok {
				t.Errorf("%s:%d: t(%q) names a key missing from en", call.file, call.line, call.key)
				continue
			}
			want := strings.Count(value, "%s")
			got := call.args - 1
			if want != got {
				t.Errorf("%s:%d: t(%q, ...) passes %d argument(s), but en holds %d %%s placeholder(s)", call.file, call.line, call.key, got, want)
			}
		}
	}
	if literalCalls == 0 {
		t.Fatal("no literal t('...') calls found; the scanner did not match the UI source")
	}
}

func TestUIImportsResolveToEmbeddedFiles(t *testing.T) {
	found := 0
	for _, file := range uiTestFiles(t, ".js") {
		src := uiTestRead(t, file)
		for _, m := range uiImportRe.FindAllStringSubmatch(src, -1) {
			spec := m[1]
			if !strings.HasPrefix(spec, "/ui/") {
				continue
			}
			found++
			rel := "ui/" + strings.TrimPrefix(spec, "/ui/")
			info, err := fs.Stat(uiRoot, rel)
			if err != nil || info.IsDir() {
				t.Errorf("%s: import %q does not resolve to an embedded file", file, spec)
			}
		}
	}
	if found == 0 {
		t.Fatal("no /ui/ imports found in the UI source")
	}
}

func TestUIShellIconsExistInGlyphTable(t *testing.T) {
	html := uiTestRead(t, "ui/index.html")
	used := uiDataIconRe.FindAllStringSubmatch(html, -1)
	if len(used) == 0 {
		t.Fatal("index.html: no data-icon attributes found")
	}
	src := uiTestRead(t, "ui/icons.js")
	glyphs := map[string]bool{}
	for _, m := range uiGlyphRe.FindAllStringSubmatch(src, -1) {
		glyphs[m[1]] = true
	}
	for _, m := range uiGlyphAliasRe.FindAllStringSubmatch(src, -1) {
		glyphs[m[1]] = true
	}
	if len(glyphs) == 0 {
		t.Fatal("icons.js: no glyphs parsed")
	}
	for _, m := range used {
		if !glyphs[m[1]] {
			t.Errorf("index.html: data-icon=%q has no glyph in icons.js", m[1])
		}
	}
}

// inferBrand picks the logo shown on every model row, so a brand name it can
// return must exist in BRAND_MARKS or GLYPHS; otherwise the tile silently shows
// the wrong mark.
func TestUIBrandMarksCoverInferredBrands(t *testing.T) {
	src := uiTestRead(t, "ui/icons.js")
	known := map[string]bool{}
	for _, m := range uiGlyphRe.FindAllStringSubmatch(src, -1) {
		known[m[1]] = true
	}
	for _, m := range uiGlyphAliasRe.FindAllStringSubmatch(src, -1) {
		known[m[1]] = true
	}
	start := strings.Index(src, "export function inferBrand(")
	if start < 0 {
		t.Fatal("icons.js: inferBrand not found")
	}
	end := strings.Index(src[start:], "\n}")
	if end < 0 {
		t.Fatal("icons.js: inferBrand body is unterminated")
	}
	returned := regexp.MustCompile(`return '([A-Za-z0-9]+)'`).FindAllStringSubmatch(src[start:start+end], -1)
	if len(returned) == 0 {
		t.Fatal("icons.js: inferBrand returns no named brand")
	}
	for _, m := range returned {
		if !known[m[1]] {
			t.Errorf("inferBrand can return %q, which has no glyph in icons.js", m[1])
		}
	}
}

func TestUIAppPagesMatchGoUIPages(t *testing.T) {
	src := uiTestRead(t, "ui/app.js")
	start := strings.Index(src, "const PAGES = {")
	if start < 0 {
		t.Fatal("app.js: no PAGES table")
	}
	rest := src[start:]
	end := strings.Index(rest, "\n};")
	if end < 0 {
		t.Fatal("app.js: PAGES table is unterminated")
	}
	pages := map[string]bool{}
	for _, m := range uiPageEntryRe.FindAllStringSubmatch(rest[:end], -1) {
		pages[m[1]] = true
	}
	if len(pages) == 0 {
		t.Fatal("app.js: PAGES table is empty")
	}
	for path := range pages {
		if !uiPages[path] {
			t.Errorf("app.js PAGES has %q, which uiPages in ui.go does not serve", path)
		}
	}
	for path := range uiPages {
		if !pages[path] {
			t.Errorf("uiPages serves %q, which app.js PAGES does not render", path)
		}
	}
}

func uiTestCheckSecurityHeaders(t *testing.T, path string, h http.Header) {
	t.Helper()
	want := map[string]string{
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"X-Content-Type-Options":       "nosniff",
	}
	for name, value := range want {
		if got := h.Get(name); got != value {
			t.Errorf("%s: %s = %q, want %q", path, name, got, value)
		}
	}
	if h.Get("Permissions-Policy") == "" {
		t.Errorf("%s: Permissions-Policy is missing", path)
	}
	if !strings.Contains(h.Get("Content-Security-Policy"), "font-src 'self'") {
		t.Errorf("%s: CSP %q does not include font-src 'self'", path, h.Get("Content-Security-Policy"))
	}
}

func TestUICSPIncludesSelfHostedFonts(t *testing.T) {
	hasFontSrc := false
	for _, dir := range strings.Split(uiCSP, ";") {
		if strings.TrimSpace(dir) == "font-src 'self'" {
			hasFontSrc = true
		}
	}
	if !hasFontSrc {
		t.Fatalf("uiCSP = %q, want a font-src 'self' directive", uiCSP)
	}
	s, _ := newTestServer("")
	for _, path := range []string{"/", "/ui/app.css"} {
		rec := do(t, s, http.MethodGet, path, "", "")
		if got := rec.Header().Get("Content-Security-Policy"); got != uiCSP {
			t.Errorf("%s: CSP = %q, want %q", path, got, uiCSP)
		}
	}
}

func TestUIFontsServedWithHeadersAndLicence(t *testing.T) {
	s, _ := newTestServer("")
	var fonts []string
	err := fs.WalkDir(uiRoot, "ui/fonts", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".woff2") {
			fonts = append(fonts, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts) == 0 {
		t.Fatal("ui/fonts has no .woff2 files")
	}
	for _, file := range fonts {
		urlPath := "/" + file
		rec := do(t, s, http.MethodGet, urlPath, "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d", urlPath, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); ct != "font/woff2" {
			t.Errorf("%s: Content-Type = %q, want font/woff2", urlPath, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", urlPath, cc)
		}
		uiTestCheckSecurityHeaders(t, urlPath, rec.Header())
		raw, err := uiRoot.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Body.String() != string(raw) {
			t.Errorf("%s: body differs from the embedded font", urlPath)
		}
	}

	oflPath := "/ui/fonts/OFL.txt"
	rec := do(t, s, http.MethodGet, oflPath, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d", oflPath, rec.Code)
	}
	raw, err := uiRoot.ReadFile("ui/fonts/OFL.txt")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Body.String() != string(raw) {
		t.Errorf("%s: body differs from the embedded licence", oflPath)
	}
	uiTestCheckSecurityHeaders(t, oflPath, rec.Header())
}

func TestUICSSUrlsResolveToEmbeddedFiles(t *testing.T) {
	found := 0
	for _, file := range uiTestFiles(t, ".css") {
		src := uiTestRead(t, file)
		for _, m := range uiCSSURLRe.FindAllStringSubmatch(src, -1) {
			ref := strings.TrimSpace(m[1])
			if !strings.HasPrefix(ref, "/ui/") {
				continue
			}
			found++
			info, err := fs.Stat(uiRoot, "ui/"+strings.TrimPrefix(ref, "/ui/"))
			if err != nil || info.IsDir() {
				t.Errorf("%s: url(%q) does not resolve to an embedded file", file, ref)
			}
		}
	}
	if found == 0 {
		t.Fatal("no /ui/ url(...) references found in CSS")
	}
}

func TestUIShellIsIdenticalForEveryConfiguredPage(t *testing.T) {
	s, _ := newTestServer("")
	if len(uiPages) == 0 {
		t.Fatal("uiPages is empty")
	}
	var shell string
	for path := range uiPages {
		rec := do(t, s, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d", path, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: Content-Type = %q", path, ct)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "font-src 'self'") {
			t.Errorf("%s: CSP %q has no font-src 'self'", path, csp)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `id="view"`) || !strings.Contains(body, `id="lang"`) {
			t.Errorf("%s: shell is missing the view or language menu", path)
		}
		if shell == "" {
			shell = body
		} else if body != shell {
			t.Errorf("%s: shell differs from the other page paths", path)
		}
	}
	rec := do(t, s, http.MethodGet, "/nope", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/nope: %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `href="/"`) {
		t.Fatal(`/nope: body has no link back to "/"`)
	}
}
