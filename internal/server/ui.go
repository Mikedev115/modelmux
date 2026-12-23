package server

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed ui
var uiRoot embed.FS

// uiAssets is the embedded folder the asset route serves from, with the
// prefix stripped: /ui/app.css reads the file ui/app.css.
var uiAssets = func() fs.FS {
	sub, err := fs.Sub(uiRoot, "ui")
	if err != nil {
		panic(err)
	}
	return sub
}()

// uiCSP is the page's whole permission list: no outside host, no inline
// script, no form post. Every asset it needs is embedded beside it.
const uiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// uiPages are the paths that answer with the shell. The shell reads
// location.pathname and draws the page; anything not named here is a 404, so
// a mistyped route never looks like a page that broke.
var uiPages = map[string]bool{
	"/":          true,
	"/connect":   true,
	"/models":    true,
	"/backends":  true,
	"/routes":    true,
	"/knowledge": true,
	"/analytics": true,
	"/settings":  true,
	"/try":       true,
}

// uiAssetsHandler serves the embedded files and forbids caching them. An
// embedded file has no modification time to revalidate against, so a cached
// copy would outlive the binary it came from and the page would keep running
// whatever script it had first.
// uiSecurityHeaders is the whole header set the page and its assets carry:
// no outside origin, no inline anything, no referrer, no framing, no device
// permission it never asks for.
func uiSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", uiCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

// notFoundPage answers a mistyped path with a page that says what does exist,
// not with the bare text net/http would print.
func (s *Server) notFoundPage(w http.ResponseWriter) {
	page, err := uiRoot.ReadFile("ui/404.html")
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	uiSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(page)
}

func uiAssetsHandler() http.Handler {
	files := http.FileServer(http.FS(uiAssets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uiSecurityHeaders(w)
		w.Header().Set("Cache-Control", "no-store")
		// mime does not know .woff2 on every OS the hub runs on, and with
		// nosniff a sniffed application/octet-stream makes the browser
		// refuse the embedded fonts.
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Content-Type", "font/woff2")
		}
		files.ServeHTTP(w, r)
	})
}

func (s *Server) uiPage(w http.ResponseWriter, r *http.Request) {
	if !uiPages[r.URL.Path] {
		s.notFoundPage(w)
		return
	}
	page, err := uiRoot.ReadFile("ui/index.html")
	if err != nil {
		http.Error(w, "the ui is missing from this build", http.StatusInternalServerError)
		return
	}
	uiSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}
