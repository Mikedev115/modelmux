//go:build !windows

package cli

import "errors"

// editUserPath is Windows only: elsewhere PATH belongs to the shell's own
// profile, which a program should not rewrite. The Linux .deb installs the
// binary in /usr/bin, so no PATH edit is needed there.
func platformEditUserPath(string, bool) (bool, error) {
	return false, errors.New("modelmux path edits the user PATH on Windows only — on Linux the .deb puts modelmux in /usr/bin")
}
