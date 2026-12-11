package server

import "testing"

// TestGateLimit is the whole contract of the cap: one admits, the next is
// refused, a release admits again, and a second release does not hand out a
// slot nobody holds.
func TestGateLimit(t *testing.T) {
	g := newGate()
	key := gateKey("gpu", "m1")

	release, ok := g.acquire(key, 1)
	if !ok {
		t.Fatal("first acquire refused under a limit of 1")
	}
	if _, ok := g.acquire(key, 1); ok {
		t.Fatal("second acquire admitted over a limit of 1")
	}
	if got := g.inflight(key); got != 1 {
		t.Fatalf("inflight = %d, want 1", got)
	}

	release()
	if got := g.inflight(key); got != 0 {
		t.Fatalf("inflight after release = %d, want 0", got)
	}
	// An ordinary request releases twice: once from the handler and once when
	// the upstream body is closed.
	release()
	if got := g.inflight(key); got != 0 {
		t.Fatalf("inflight after a second release = %d, want 0: a double release must not go negative", got)
	}

	again, ok := g.acquire(key, 1)
	if !ok {
		t.Fatal("acquire after release refused; the slot was not returned")
	}
	again()

	// A limit of 0 is unlimited, and still counted.
	for i := 0; i < 5; i++ {
		r, ok := g.acquire(key, 0)
		if !ok {
			t.Fatalf("acquire %d refused with no limit", i)
		}
		defer r()
	}
	if got := g.inflight(key); got != 5 {
		t.Fatalf("inflight with no limit = %d, want 5", got)
	}
}
