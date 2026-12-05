package cli

import (
	"bytes"
	"strings"
	"testing"
)

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersionFlagStillWorks(t *testing.T) {
	code, out, _ := run("-version")
	if code != exitOK {
		t.Fatalf("exit %d, want %d", code, exitOK)
	}
	if out != "modelmux "+Version+"\n" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestVersionCommand(t *testing.T) {
	code, out, _ := run("version")
	if code != exitOK || out != "modelmux "+Version+"\n" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
}

func TestUnknownCommandIsAUsageError(t *testing.T) {
	code, out, stderr := run("bakends")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
	if out != "" {
		t.Fatalf("stdout = %q: an error belongs on stderr", out)
	}
	if !strings.Contains(stderr, "bakends") || !strings.Contains(stderr, "modelmux help") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestServeRefusesAPositionalArgument(t *testing.T) {
	// A command typed after serve flags must not start a hub and look like it
	// did the edit: "modelmux -config x backends list" is the case.
	code, _, stderr := run("serve", "backends")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "backends") || !strings.Contains(stderr, "command goes first") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestUnknownFlagIsAUsageError(t *testing.T) {
	code, _, stderr := run("-bogus")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "bogus") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestHelpPrintsTheUsage(t *testing.T) {
	code, out, _ := run("help")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "modelmux [serve]") {
		t.Fatalf("stdout = %q", out)
	}
}
