package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddrCannotOpenAnUnauthenticatedHubToTheNetwork(t *testing.T) {
	// The token being set is the trap: the start used to pass its check and
	// then serve the network without ever asking for it.
	t.Setenv("MODELMUX_TOKEN", "secret")
	path := filepath.Join(t.TempDir(), "hub.json")
	if err := os.WriteFile(path, []byte(`{"bind":"127.0.0.1:11435","auth_mode":"none","ollama":[{"name":"local"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"0.0.0.0:0", ":0", "[::]:0"} {
		code, _, stderr := run("-config", path, "-addr", addr)
		if code != exitFailed || !strings.Contains(stderr, "refusing to serve the network without a key") {
			t.Fatalf("-addr %s: exit %d, stderr %q", addr, code, stderr)
		}
	}
}
