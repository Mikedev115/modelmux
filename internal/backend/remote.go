package backend

// Remote marks a backend that does not live on this machine: another modelmux
// on the network, or an API behind a key. A request sent to it leaves this
// computer, so a key limited to local models must not reach it.
//
// It is a wrapper rather than a method on Backend because most backends are
// local and should not have to say so.
func Remote(b Backend) Backend { return remote{b} }

type remote struct{ Backend }

func (remote) IsRemote() bool { return true }

// Budget forwards the inner backend's ceiling through the marker.
func (r remote) Budget() (int, int) {
	if b, ok := r.Backend.(Budgeter); ok {
		return b.Budget()
	}
	return 0, 0
}

// IsRemote reports whether a request to b leaves this machine.
func IsRemote(b Backend) bool {
	r, ok := b.(interface{ IsRemote() bool })
	return ok && r.IsRemote()
}
