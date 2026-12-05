package server

import (
	"io/fs"
	"net/http"
	"strings"
	"testing"
)

func TestUIShellIsServedForEveryPageAndNothingElse(t *testing.T) {
	s, _ := newTestServer("")
	for _, path := range []string{"/", "/models", "/backends", "/routes", "/try"} {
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
		"/ui/app.css":           "text/css",
		"/ui/app.js":            "javascript",
		"/ui/lib.js":            "javascript",
		"/ui/views/overview.js": "javascript",
		"/ui/views/try.js":      "javascript",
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
		if strings.Contains(body, "innerHTML") {
			t.Errorf("%s: uses innerHTML; every value from the hub is written as a text node", path)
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
