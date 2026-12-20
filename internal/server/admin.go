package server

import (
	"net"
	"net/http"
)

// isAdmin reports whether this request may change the hub's configuration: a
// key carrying the admin scope, or — on a hub with no keys at all — this
// machine itself. A hub with no keys already serves only loopback (main
// refuses to start otherwise), so the address is the only credential there
// is.
func (s *Server) isAdmin(r *http.Request) bool {
	if !s.authRequired() {
		return isLoopbackRemote(r.RemoteAddr)
	}
	k, ok := keyFrom(r.Context())
	return ok && k.Admin
}

// adminOnly wraps a handler that writes configuration. It runs after auth, so
// a key has already been checked against the token; this decides whether that
// key may write.
func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			writeError(w, http.StatusForbidden, "permission_error", "not_admin", "this key may not change the hub's configuration")
			return
		}
		next(w, r)
	}
}

// isLoopbackRemote reports whether remote, an http.Request's RemoteAddr, is
// this machine. A proxy in front of the hub would make every caller look like
// the proxy, which is why the hub does not read X-Forwarded-For.
func isLoopbackRemote(remote string) bool {
	host := remote
	if h, _, err := net.SplitHostPort(remote); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
