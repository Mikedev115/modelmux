package server

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestTokenSaverDetectFilter(t *testing.T) {
	readNumbered := strings.Repeat("1|x\n", 250)
	smartTruncate := "one\ntwo\nthree\nfour\n" + strings.Repeat("\n", 250)

	tests := []struct {
		name string
		text string
		want string
	}{
		{"git log", "commit 1234567\nAuthor: Test\n", "git-log"},
		{"git log decorated", "* commit abcdef1\n", "git-log"},
		{"git diff header", "diff --git a/x b/x\n", "git-diff"},
		{"git diff hunk", "@@ -1,2 +1,2 @@\n", "git-diff"},
		{"git status header", "On branch main\nnothing to commit\n", "git-status"},
		{"pytest header", "=== test session starts ===\nplatform linux\n", "pytest"},
		{"pytest header after multibyte", strings.Repeat("世", 300) + "\n=== test session starts", "pytest"},
		{"go test json", `{"Action":"run","Package":"example.com/foo","Test":"TestBar"}` + "\n", "go-test"},
		{"go test json bom", "\uFEFF" + `{"Action":"output","Package":"p","Output":"ok\n"}` + "\n", "go-test"},
		{"go test json skips downloading", "go: downloading example.com/x v1.0.0\n" + `{"Action":"run","Package":"example.com/x","Test":"TestX"}` + "\n", "go-test"},
		{"go test json elapsed only", `{"Action":"pass","Elapsed":0}` + "\n", "go-test"},
		{"build output npm warn", "npm warn deprecated foo\n", "build-output"},
		{"build output compiling", "Compiling main.go\n", "build-output"},
		{"build output before porcelain", "Compiling main.go\n M a.go\n M b.go\n M c.go\n", "build-output"},
		{"porcelain git status", " M internal/a.go\n?? internal/b.go\nA  cmd/c.go\n", "git-status"},
		{"porcelain needs three lines", " M a.go\n?? b.go\n", ""},
		{"grep", "cmd/main.go:12:return nil\n", "grep"},
		{"find unix paths", "a/b.go\nc/d.go\ne/f.go\n", "find"},
		{"find windows drive paths", "C:\\proj\\a.go\nC:/proj/b.go\nD:\\proj\\c.go\n", "find"},
		{"colon lines are not paths", "foo: bar\nbaz: qux\nqux: z\n", ""},
		{"tree", "src\n├── main.go\n└── util.go\n", "tree"},
		{"ls total", "total 8\ndrwxr-xr-x 2 u g 4096 Dec 20 09:00 src\n", "ls"},
		{"ls rows", "-rw-r--r-- 1 u g 10 Dec 20 09:00 a.txt\n-rw-r--r-- 1 u g 10 Dec 20 09:00 b.txt\n-rw-r--r-- 1 u g 10 Dec 20 09:00 c.txt\n", "ls"},
		{"ls needs three rows", "-rw-r--r-- 1 u g 10 Dec 20 09:00 a.txt\n-rw-r--r-- 1 u g 10 Dec 20 09:00 b.txt\n", ""},
		{"search list", "Result of search in 'src' (total 2 files):\n- a.go\n", "search-list"},
		{"read numbered", readNumbered, "read-numbered"},
		{"dedup log fallback", "alpha\nbeta\ngamma\ndelta\nepsilon", "dedup-log"},
		{"smart truncate fallback", smartTruncate, "smart-truncate"},
		{"plain blob", "hello world\njust some plain text\n", ""},
		{"go test json unknown action falls through", `{"Action":"weird","Package":"p"}` + "\n", ""},
		{"late tree glyph outside detect window", strings.Repeat("x", 1024) + "\n├── a", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverDetectFilter(tc.text); got != tc.want {
				t.Fatalf("tokenSaverDetectFilter() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverAutoFilter(t *testing.T) {
	treeIn := "\n\n.\n├── docs\n│   └── README.md\n├── src\n│   ├── main.go\n│   └── directories.txt\n└── package.json\n\n3 directories, 4 files\n\n"
	treeWant := ".\n├── docs\n│   └── README.md\n├── src\n│   ├── main.go\n│   └── directories.txt\n└── package.json"
	dedupIn := "alpha\nalpha\nalpha\nbeta\n\n\ngamma\ngamma\ngamma\ndelta"
	dedupWant := "alpha\n  ... (2 duplicate lines)\nbeta\n\ngamma\n  ... (2 duplicate lines)\ndelta"
	pytestIn := "\x1b[32m=== test session starts ===\x1b[0m\nplatform linux -- Python 3.11\ncollected 3 items\ntests/test_a.py ..F [100%]\n\x1b[31m=========== FAILURES ===========\x1b[0m\n_______ test_things _______\nassert 1 == 2\n=========================== short test summary info ============================\nFAILED tests/test_a.py::test_things\n\n\n"
	pytestWant := "=========== FAILURES ===========\n_______ test_things _______\nassert 1 == 2\n=========================== short test summary info ============================\nFAILED tests/test_a.py::test_things"
	lsIn := "total 40\ndrwxr-xr-x 2 user group 4096 Dec 20 09:00 .\ndrwxr-xr-x 3 user group 4096 Dec 20 09:00 ..\ndrwxr-xr-x 2 user group 4096 Dec 20 09:00 src\ndrwxr-xr-x 2 user group 4096 Dec 20 09:00 node_modules\n-rw-r--r-- 1 user group 1280 Dec 20 09:00 main.go\n-rw-r--r-- 1 user group 640 Dec 20 09:00 README.md\n-rw-r--r-- 1 user group 1048576 Dec 20 09:00 big.go\nlrwxrwxrwx 1 user group 11 Dec 20 09:00 link -> main.go\n-rw-r--r-- 1 user group 10 Dec 20 09:00 .env\n-rw-r--r-- 1 user group 42 Dec 20 09:00 Makefile"
	lsWant := "src/\nnode_modules/\nmain.go  1.3K\nREADME.md  640B\nbig.go  1.0M\nlink -> main.go  11B\n.env  10B\nMakefile  42B\n\nSummary: 6 files, 2 dirs (3 .go, 2 no ext, 1 .md)"
	readNumbered := strings.Repeat("1|x\n", 250)
	smartTruncate := "one\ntwo\nthree\nfour\n" + strings.Repeat("\n", 250)

	tests := []struct {
		name string
		text string
		want string
	}{
		{"tree", treeIn, treeWant},
		{"dedup-log", dedupIn, dedupWant},
		{"pytest", pytestIn, pytestWant},
		{"ls", lsIn, lsWant},
		{"disabled git-log", "commit 1234567\nAuthor: Test\n", ""},
		{"disabled git-diff", "diff --git a/x b/x\n", ""},
		{"disabled grep", "cmd/main.go:12:return nil\n", ""},
		{"disabled read-numbered", readNumbered, ""},
		{"disabled smart-truncate", smartTruncate, ""},
		{"go-test without results returns input", `{"Action":"run","Package":"example.com/foo","Test":"TestBar"}` + "\n", `{"Action":"run","Package":"example.com/foo","Test":"TestBar"}` + "\n"},
		{"build-output", "npm warn deprecated foo\n", "npm warn deprecated foo"},
		{"build-output progress collapse", "Compiling a.go\nCompiling b.go\n", "Compiled 2 packages"},
		{
			"git-status",
			" M a.go\n?? b.go\nA  c.go\n",
			"+ Staged: 1 files\n   c.go\n~ Modified: 1 files\n   a.go\n? Untracked: 1 files\n   b.go",
		},
		{
			"find",
			"a/b.go\nc/d.go\ne/f.go\n",
			"3 files in 3 dirs:\n\na/  (1)\n  b.go\nc/  (1)\n  d.go\ne/  (1)\n  f.go\n",
		},
		{
			"search-list",
			"Result of search in 'src' (total 2 files):\n- a.go\n",
			"Result of search in 'src' (total 2 files):\n1 files in 1 dirs:\n\n./ (1):\n  a.go",
		},
		{"plain blob", "hello world\njust some plain text\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverAutoFilter(tc.text); got != tc.want {
				t.Fatalf("tokenSaverAutoFilter() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterTree(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"drops summary and surrounding blanks",
			"\n\n.\n├── docs\n│   └── README.md\n├── src\n│   ├── main.go\n│   └── directories.txt\n└── package.json\n\n3 directories, 4 files\n\n",
			".\n├── docs\n│   └── README.md\n├── src\n│   ├── main.go\n│   └── directories.txt\n└── package.json",
		},
		{"needs both director and file", "header\nprofile\nfile list\n5 directories, 3 files\n", "header\nprofile\nfile list"},
		{"trims unicode blank lines", "\u00A0\nalpha\n\u2003\n", "alpha"},
		{"negative unchanged shape", "a\nb\n", "a\nb"},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterTree(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterTree() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterDedupLog(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"collapses repeated lines and blank streak",
			"alpha\nalpha\nalpha\nbeta\n\n\ngamma\ngamma\ngamma\ndelta",
			"alpha\n  ... (2 duplicate lines)\nbeta\n\ngamma\n  ... (2 duplicate lines)\ndelta",
		},
		{"flush before blank keeps blank first", "a\na\na\n\nb", "a\n\n  ... (2 duplicate lines)\nb"},
		{"pair counts one duplicate", "x\nx", "x\n  ... (1 duplicate lines)"},
		{"distinct lines unchanged", "one\ntwo\nthree\nfour\nfive", "one\ntwo\nthree\nfour\nfive"},
		{"unicode blank streak keeps first", "a\n\u00A0\n\u2003\nb", "a\n\u00A0\nb"},
		{"exact equality for duplicates", "a\na \na", "a\na \na"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterDedupLog(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterDedupLog() = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("no line cap", func(t *testing.T) {
		var b strings.Builder
		for i := 0; i < 300; i++ {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("line " + strconv.Itoa(i))
		}
		many := b.String()
		if got := tokenSaverFilterDedupLog(many); got != many {
			t.Fatalf("tokenSaverFilterDedupLog() dropped lines from a 300-line block")
		}
	})
}

func TestTokenSaverFilterPytest(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"strips ansi and keeps failures onward",
			"\x1b[32m=== test session starts ===\x1b[0m\nplatform linux -- Python 3.11\ncollected 3 items\ntests/test_a.py ..F [100%]\n\x1b[31m=========== FAILURES ===========\x1b[0m\n_______ test_things _______\nassert 1 == 2\n=========================== short test summary info ============================\nFAILED tests/test_a.py::test_things\n\n\n",
			"=========== FAILURES ===========\n_______ test_things _______\nassert 1 == 2\n=========================== short test summary info ============================\nFAILED tests/test_a.py::test_things",
		},
		{"errors header", "=== ERRORS ===\nboom\n\n", "=== ERRORS ===\nboom"},
		{"no failures returns stripped text", "\x1b[32m=== test session starts ===\x1b[0m\nplatform linux\nno failures here\n", "=== test session starts ===\nplatform linux\nno failures here\n"},
		{"plain text without failures unchanged", "collected 1 item\nok\n", "collected 1 item\nok\n"},
		{"header match trims for test only", " header\n  === FAILURES ===  \nbody\n", "  === FAILURES ===  \nbody"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterPytest(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterPytest() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterLS(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"compact listing with dirs files and types",
			"total 40\ndrwxr-xr-x 2 user group 4096 Dec 20 09:00 .\ndrwxr-xr-x 3 user group 4096 Dec 20 09:00 ..\ndrwxr-xr-x 2 user group 4096 Dec 20 09:00 src\ndrwxr-xr-x 2 user group 4096 Dec 20 09:00 node_modules\n-rw-r--r-- 1 user group 1280 Dec 20 09:00 main.go\n-rw-r--r-- 1 user group 640 Dec 20 09:00 README.md\n-rw-r--r-- 1 user group 1048576 Dec 20 09:00 big.go\nlrwxrwxrwx 1 user group 11 Dec 20 09:00 link -> main.go\n-rw-r--r-- 1 user group 10 Dec 20 09:00 .env\n-rw-r--r-- 1 user group 42 Dec 20 09:00 Makefile",
			"src/\nnode_modules/\nmain.go  1.3K\nREADME.md  640B\nbig.go  1.0M\nlink -> main.go  11B\n.env  10B\nMakefile  42B\n\nSummary: 6 files, 2 dirs (3 .go, 2 no ext, 1 .md)",
		},
		{
			"seven extensions cap at five with more",
			"total 16\ndrwxr-xr-x 2 u g 4096 Dec 20 2024 src\n-rw-r--r-- 1 u g 10 Dec 20 09:00 a.aa\n-rw-r--r-- 1 u g 10 Dec 20 09:00 b.bb\n-rw-r--r-- 1 u g 10 Dec 20 09:00 c.cc\n-rw-r--r-- 1 u g 10 Dec 20 09:00 d.dd\n-rw-r--r-- 1 u g 10 Dec 20 09:00 e.ee\n-rw-r--r-- 1 u g 10 Dec 20 09:00 f.ff\n-rw-r--r-- 1 u g 10 Dec 20 09:00 g.gg",
			"src/\na.aa  10B\nb.bb  10B\nc.cc  10B\nd.dd  10B\ne.ee  10B\nf.ff  10B\ng.gg  10B\n\nSummary: 7 files, 1 dirs (1 .aa, 1 .bb, 1 .cc, 1 .dd, 1 .ee, +2 more)",
		},
		{
			"human size rounding matches js toFixed",
			"-rw-r--r-- 1 u g 1024 Dec 20 09:00 exact-k.txt\n-rw-r--r-- 1 u g 1310720 Dec 20 09:00 tie-m.bin\n-rw-r--r-- 1 u g 1048576 Dec 20 09:00 exact-m.bin",
			"exact-k.txt  1.0K\ntie-m.bin  1.3M\nexact-m.bin  1.0M\n\nSummary: 3 files, 0 dirs (2 .bin, 1 .txt)",
		},
		{
			"noise dir names stay dirs",
			"drwxr-xr-x 2 u g 4096 Dec 20 09:00 node_modules\ndrwxr-xr-x 2 u g 4096 Dec 20 09:00 .git\ndrwxr-xr-x 2 u g 4096 Dec 20 09:00 env\ndrwxr-xr-x 2 u g 4096 Dec 20 09:00 *.egg-info\ndrwxr-xr-x 2 u g 4096 Dec 20 09:00 .pytest_cache",
			"node_modules/\n.git/\nenv/\n*.egg-info/\n.pytest_cache/\n\nSummary: 0 files, 5 dirs",
		},
		{"negative no parsed entries returns input", "total 0\nnot an ls line\n", "total 0\nnot an ls line\n"},
		{"empty input", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterLS(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterLS() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterGitStatus(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"porcelain staged modified untracked",
			" M internal/a.go\n?? internal/b.go\nA  cmd/c.go\n",
			"+ Staged: 1 files\n   cmd/c.go\n~ Modified: 1 files\n   internal/a.go\n? Untracked: 1 files\n   internal/b.go",
		},
		{
			"long form branch modified untracked section",
			"On branch main\nChanges not staged for commit:\n\tmodified:   README.md\n\tdeleted:    old.txt\nUntracked files:\n\tnewfile.go\n\t(use git add to include)\n",
			"* main\n~ Modified: 2 files\n   README.md\n   old.txt\n? Untracked: 1 files\n   newfile.go",
		},
		{
			"porcelain branch header staged and modified same file",
			"## main...origin/main\nMM foo.go\n",
			"* main...origin/main\n+ Staged: 1 files\n   foo.go\n~ Modified: 1 files\n   foo.go",
		},
		{
			"porcelain conflict",
			"UU conflict.txt\n",
			"conflicts: 1 files\n   conflict.txt",
		},
		{
			"long form clean marker with branch",
			"On branch main\nnothing to commit, working tree clean\n",
			"* main\nclean \u2014 nothing to commit",
		},
		{
			"clean marker without branch",
			"nothing to commit, working tree clean\n",
			"clean \u2014 nothing to commit",
		},
		{
			"long form new file renamed both modified",
			"  new file:   new.go\n  renamed:    old.go -> new2.go\n  both modified: conflict.go\n",
			"+ Staged: 2 files\n   new.go\n   old.go -> new2.go\nconflicts: 1 files\n   conflict.go",
		},
		{
			"blank line leaves untracked section",
			"On branch main\nUntracked files:\n\tnewfile.go\n\n\tmodified:   README.md\n",
			"* main\n~ Modified: 1 files\n   README.md\n? Untracked: 1 files\n   newfile.go",
		},
		{
			"branch alone still reports clean",
			"On branch dev\n",
			"* dev\nclean \u2014 nothing to commit",
		},
		{
			"porcelain branch header trims only leading whitespace",
			"##   feature/x \n",
			"* feature/x \nclean \u2014 nothing to commit",
		},
		{"empty input produces clean working tree", "", "Clean working tree"},
		{"single blank line produces clean working tree", "   ", "Clean working tree"},
		{"negative blank-only multi-line returns input", "\n", "\n"},
		{"negative plain text returns input", "plain text\nanother line\n", "plain text\nanother line\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterGitStatus(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterGitStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterFind(t *testing.T) {
	var perDirCapIn strings.Builder
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&perDirCapIn, "src/f%02d.go\n", i)
	}
	perDirCapIn.WriteString("docs/x.md\n")
	perDirCapWant := "13 files in 2 dirs:\n\ndocs/  (1)\n  x.md\nsrc/  (12)\n"
	for i := 0; i < 10; i++ {
		perDirCapWant += fmt.Sprintf("  f%02d.go\n", i)
	}
	perDirCapWant += "  +2\n"

	var dirCapIn strings.Builder
	for i := 0; i < 22; i++ {
		fmt.Fprintf(&dirCapIn, "d%02d/a.txt\n", i)
	}
	dirCapWant := "22 files in 22 dirs:\n\n"
	for i := 0; i < 20; i++ {
		dirCapWant += fmt.Sprintf("d%02d/  (1)\n  a.txt\n", i)
	}
	dirCapWant += "\n+2 more dirs\n"

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"unix paths grouped sorted",
			"a/b.go\nc/d.go\ne/f.go\n",
			"3 files in 3 dirs:\n\na/  (1)\n  b.go\nc/  (1)\n  d.go\ne/  (1)\n  f.go\n",
		},
		{
			"bare file and nested dir",
			"src/a.txt\nsrc/b.txt\na.txt\n",
			"3 files in 2 dirs:\n\n./  (1)\n  a.txt\nsrc/  (2)\n  a.txt\n  b.txt\n",
		},
		{
			"windows and unix separators",
			"C:\\proj\\a.go\nC:\\proj\\b.go\nC:/proj/c.go\n",
			"3 files in 2 dirs:\n\nC:/proj/  (1)\n  c.go\nC:/proj/  (2)\n  a.go\n  b.go\n",
		},
		{
			"root dir label",
			"/a.go\n/b.go\n",
			"2 files in 1 dirs:\n\n//  (2)\n  a.go\n  b.go\n",
		},
		{
			"per dir cap",
			perDirCapIn.String(),
			perDirCapWant,
		},
		{
			"total dir cap",
			dirCapIn.String(),
			dirCapWant,
		},
		{"negative blank lines return input", "\n \n\t\n", "\n \n\t\n"},
		{"negative unicode blank lines return input", "\u00A0\n\u2003\n", "\u00A0\n\u2003\n"},
		{"negative empty input returns input", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterFind(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterFind() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverFilterSearchList(t *testing.T) {
	var perDirCapIn strings.Builder
	perDirCapIn.WriteString("Result of search in 'all' (total 14 files):\n")
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&perDirCapIn, "- many/f%02d.go\n", i)
	}
	perDirCapIn.WriteString("- other/a.go\n- other/b.go\n")
	perDirCapWant := "Result of search in 'all' (total 14 files):\n14 files in 2 dirs:\n\nmany/ (12):\n"
	for i := 0; i < 10; i++ {
		perDirCapWant += fmt.Sprintf("  f%02d.go\n", i)
	}
	perDirCapWant += "  +2\n\nother/ (2):\n  a.go\n  b.go"

	var dirCapIn strings.Builder
	dirCapIn.WriteString("Result of search in 'all' (total 22 files):\n")
	for i := 0; i < 22; i++ {
		fmt.Fprintf(&dirCapIn, "- d%02d/a.txt\n", i)
	}
	dirCapWant := "Result of search in 'all' (total 22 files):\n22 files in 22 dirs:\n\n"
	for i := 0; i < 20; i++ {
		dirCapWant += fmt.Sprintf("d%02d/ (1):\n  a.txt\n\n", i)
	}
	dirCapWant += "+2 more dirs"

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			"groups by parent dir sorted",
			"Result of search in 'src' (total 3 files):\n- src/a.go\n- src/b.go\n- src/sub/c.go\n",
			"Result of search in 'src' (total 3 files):\n3 files in 2 dirs:\n\nsrc/ (2):\n  a.go\n  b.go\n\nsrc/sub/ (1):\n  c.go",
		},
		{
			"root bare and leading space path",
			"Result of search in 'r' (total 3 files):\n- /root.go\n- main.go\n-  x/a.go\n",
			"Result of search in 'r' (total 3 files):\n3 files in 3 dirs:\n\n x/ (1):\n  a.go\n\n./ (1):\n  main.go\n\n// (1):\n  root.go",
		},
		{
			"unicode trim around path line",
			"Result of search in 'src' (total 1 files):\n\u00A0- src/a.go\u00A0\n",
			"Result of search in 'src' (total 1 files):\n1 files in 1 dirs:\n\nsrc/ (1):\n  a.go",
		},
		{
			"per dir cap",
			perDirCapIn.String(),
			perDirCapWant,
		},
		{
			"total dir cap",
			dirCapIn.String(),
			dirCapWant,
		},
		{
			"negative no path lines returns input",
			"Result of search in 'x' (total 1 files):\n* a.go\nnot a path\n",
			"Result of search in 'x' (total 1 files):\n* a.go\nnot a path\n",
		},
		{"negative header only returns input", "header only\n", "header only\n"},
		{"negative empty input returns input", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterSearchList(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterSearchList() = %q, want %q", got, tc.want)
			}
		})
	}
}
