package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// PATH is rewritten entry by entry: the folder once at the end on add, gone
// on remove, a %VAR% entry and every other entry left as they were.
func TestPathWithAddsOnceAndRemovesEverySpelling(t *testing.T) {
	dir := `C:\Users\me\AppData\Local\Programs\modelmux`
	cases := []struct {
		name, raw string
		add       bool
		want      string
	}{
		{"empty add", "", true, dir},
		{"append keeps vars", `%USERPROFILE%\bin;C:\Go\bin`, true, `%USERPROFILE%\bin;C:\Go\bin;` + dir},
		{"already there moves to end once", dir + `\;C:\Go\bin;` + `c:\users\ME\appdata\local\programs\modelmux`, true, `C:\Go\bin;` + dir},
		{"remove every spelling", `C:\Go\bin;` + dir + `;;` + dir + `\`, false, `C:\Go\bin`},
		{"remove absent drops only empties", `C:\Go\bin;;C:\x`, false, `C:\Go\bin;C:\x`},
	}
	for _, c := range cases {
		if got := pathWith(c.raw, dir, c.add); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPathCommandUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"path"},
		{"path", "bogus"},
		{"path", "add", "a", "b"},
		{"path", "-bogus", "add"},
	} {
		code, out, stderr := run(args...)
		if code != exitUsage {
			t.Errorf("%v: exit %d, want %d (stderr %q)", args, code, exitUsage, stderr)
		}
		if out != "" {
			t.Errorf("%v: stdout = %q, want empty", args, out)
		}
	}
}

// The command reports the edit in text and in -json without touching the
// machine's real PATH: editUserPath is replaced for the length of the test.
func TestPathCommandReportsWhatChanged(t *testing.T) {
	orig := editUserPath
	t.Cleanup(func() { editUserPath = orig })
	var gotDir string
	var gotAdd bool
	editUserPath = func(dir string, add bool) (bool, error) {
		gotDir, gotAdd = dir, add
		return true, nil
	}

	// An absolute path on whichever system runs the test: the command makes a
	// relative one absolute, and C:\ is relative outside Windows.
	folder := t.TempDir()
	code, out, stderr := run("path", "add", folder, "-json")
	if code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !gotAdd || gotDir != folder {
		t.Fatalf("editUserPath called with (%q, %v)", gotDir, gotAdd)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not one JSON object: %q", out)
	}
	if got["ok"] != true || got["action"] != "add" || got["folder"] != folder || got["changed"] != true {
		t.Fatalf("unexpected answer: %v", got)
	}

	editUserPath = func(string, bool) (bool, error) { return false, nil }
	code, out, _ = run("path", "remove", folder)
	if code != exitOK || !strings.Contains(out, "not on the user PATH") {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
}

func TestPathCommandReportsAFailedEdit(t *testing.T) {
	orig := editUserPath
	t.Cleanup(func() { editUserPath = orig })
	editUserPath = func(string, bool) (bool, error) {
		return false, errTest
	}
	code, out, stderr := run("path", "add", `C:\x`)
	if code != exitFailed || out != "" || !strings.Contains(stderr, "test error") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	code, out, _ = run("path", "add", `C:\x`, "-json")
	if code != exitFailed || !strings.Contains(out, `"ok":false`) {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
}

var errTest = testError("test error")

type testError string

func (e testError) Error() string { return string(e) }
