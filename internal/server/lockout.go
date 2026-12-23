package server

import (
	"errors"
	"net/http"
	"slices"

	"github.com/Mikedev115/modelmux/internal/config"
)

// errNoAdminLeft refuses a write after which nobody could edit the hub: every
// request would need a key, and no key would carry admin. The way back from
// that is a text editor on this machine, so it is not left to a click.
var errNoAdminLeft = errors.New("this change would leave no key that can manage the hub; create a key with the admin scope first")

// checkAdminLeft judges next twice: as this process will serve it, and as the
// next start will read it. The two differ because environment-backed keys are
// loaded only at startup. A file that already had no admin key is the
// operator's own choice and stays editable.
func (s *Server) checkAdminLeft(prev, next *config.Config) error {
	revoked := map[string]bool{}
	hashed, admin := 0, false
	for _, k := range next.Keys {
		revoked[k.Name] = k.Revoked
		if k.TokenHash == "" {
			continue
		}
		hashed++
		if !k.Revoked && slices.Contains(k.Scope, "admin") {
			admin = true
		}
	}
	startup := 0
	for _, e := range s.keyList() {
		if e.k.TokenHash != "" {
			continue
		}
		startup++
		if e.k.Admin && !revoked[e.k.Name] {
			admin = true
		}
	}
	if authRequiredBy(next, s.listenAddr(next), startup+hashed > 0) && !admin {
		return errNoAdminLeft
	}
	if s.manageableAfterRestart(prev) && !s.manageableAfterRestart(next) {
		return errNoAdminLeft
	}
	return nil
}

func (s *Server) manageableAfterRestart(cfg *config.Config) bool {
	if s.defaultToken != "" || !authRequiredBy(cfg, cfg.Bind, len(cfg.Keys) > 0) {
		return true
	}
	return slices.ContainsFunc(cfg.Keys, func(k config.KeySpec) bool {
		return !k.Revoked && slices.Contains(k.Scope, "admin")
	})
}

// writeSaveError answers a configuration write that was refused. The lockout
// has a code of its own so the page can offer to create the missing key.
func writeSaveError(w http.ResponseWriter, err error) {
	if errors.Is(err, errNoAdminLeft) {
		writeError(w, http.StatusConflict, "invalid_request_error", "no_admin_key", err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "invalid_request_error", "invalid_config", err.Error())
}
