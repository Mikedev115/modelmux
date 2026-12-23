package server

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/Mikedev115/modelmux/internal/config"
)

// browserGuard keeps other websites out of a hub that asks for no key.
//
// Without a key the caller's address is the only credential, and a browser on
// this machine lends that address to every page it opens: a page may POST
// text/plain JSON anywhere without a preflight, and one whose DNS name is
// re-pointed at 127.0.0.1 is same-origin with the hub. Either could save a
// llama.cpp backend, which names a program this hub then runs.
//
// A hub that does ask for a key needs none of this: the key is never attached
// by the browser on its own, so a foreign page has nothing to present.
//
// admin marks the routes that change the hub. They want an origin the operator
// named; the model routes also take "*" and the desktop apps whose windows
// have an origin of their own.
func (s *Server) browserGuard(admin bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authRequired() {
			next(w, r)
			return
		}
		var allowed []string
		if cfg := s.configSnap(); cfg != nil {
			allowed = cfg.CORSOrigins
		}
		if !trustedHost(r.Host, allowed) {
			slog.Warn("request refused", "reason", "untrusted_host", "host", r.Host, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "permission_error", "untrusted_host",
				"this hub asks for no key, so it answers only to this machine's own names; add the address to cors_origins or require an API key")
			return
		}
		if !trustedOrigin(r, admin, allowed) {
			slog.Warn("request refused", "reason", "cross_site", "origin", r.Header.Get("Origin"), "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "permission_error", "cross_site",
				"this hub asks for no key, so it refuses requests from other websites; add the origin to cors_origins or require an API key")
			return
		}
		next(w, r)
	}
}

// trustedHost reports whether the name the client dialled can only mean this
// machine. An address literal is safe: re-pointing DNS needs a name. The two
// container names are how a container reaches the loopback of its host.
func trustedHost(hostport string, allowed []string) bool {
	host := hostOnly(hostport)
	if host == "" || net.ParseIP(host) != nil {
		return true
	}
	switch host {
	case "localhost", "host.docker.internal", "host.containers.internal":
		return true
	}
	if strings.HasSuffix(host, ".localhost") {
		return true
	}
	if name, err := os.Hostname(); err == nil && strings.EqualFold(host, name) {
		return true
	}
	for _, o := range allowed {
		if u, err := url.Parse(strings.TrimSpace(o)); err == nil && u.Host != "" && hostOnly(u.Host) == host {
			return true
		}
	}
	return false
}

// hostOnly is a Host header's name, lower-cased, without its port, brackets or
// trailing dot.
func hostOnly(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// trustedOrigin reports whether the page behind this request, if there is one,
// may use the hub. A client that is not a browser sends neither header.
func trustedOrigin(r *http.Request, admin bool, allowed []string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		// A browser leaves Origin off a plain GET and still says where it
		// came from.
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "none", "same-origin":
			return true
		}
		return false
	}
	for _, o := range allowed {
		o = strings.TrimSpace(o)
		if strings.EqualFold(o, origin) || (o == "*" && !admin) {
			return true
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" {
		// "null" is what a sandboxed frame on any site sends.
		return false
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		return strings.EqualFold(u.Host, r.Host)
	}
	// app://, tauri://, vscode-webview://: an installed program, which no
	// website can pass for.
	return !admin
}

// authRequiredBy is the rule for whether a request must present a key: cfg as
// it stands, listen the address the process really accepts on, haveKeys
// whether any credential exists. auth_mode "none" counts only while listen is
// loopback, because -addr and an edit to bind both leave the two apart.
func authRequiredBy(cfg *config.Config, listen string, haveKeys bool) bool {
	if cfg != nil {
		switch cfg.AuthMode {
		case config.AuthModeNone:
			return !config.IsLoopback(listen)
		case config.AuthModeAPIKey:
			return true
		}
	}
	return haveKeys
}
