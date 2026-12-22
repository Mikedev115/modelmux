package backend

import (
	"fmt"
	"net"
	"strconv"
	"time"
)

// portFree reports why a model's port cannot be used. A var so the tests that
// stand a fake server on the port, in place of a llama-server, can skip it.
var portFree = checkPortFree

// checkPortFree refuses a port another program holds. The start-up wait only
// asks whether something answers there, so without this the hub would take a
// stranger for its own model: it would send it every prompt, report it as
// loaded, and have no way to unload it.
func checkPortFree(port int) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	var err error
	// A process that has just been stopped may hold its port a moment longer.
	for range 10 {
		if err = tryPort(addr); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("port %d is held by another program; stop that program or give the model another port (%w)", port, err)
}

func tryPort(addr string) error {
	// Windows lets this address be bound beside a program listening on every
	// interface, so a successful bind alone does not say nobody answers here.
	// The timeout is short because Windows retries a refused loopback connect
	// for two seconds, and a listener on this machine accepts at once.
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = c.Close()
		return fmt.Errorf("something answers on %s", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}
