//go:build !windows

package backend

// SetupTreeCleanup has nothing to do here: each spawned process gets a guard
// of its own that takes its group down when the hub dies (see guardTree).
func SetupTreeCleanup() error { return nil }
