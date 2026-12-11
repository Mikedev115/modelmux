//go:build !windows

package backend

// SetupTreeCleanup has nothing to do where a signal to the process group is
// already the teardown: the ownership of spawned processes is the process
// group set in commandFor, and the kernel ends it with the hub.
func SetupTreeCleanup() error { return nil }
