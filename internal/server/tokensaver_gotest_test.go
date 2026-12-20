package server

import "testing"

func TestTokenSaverGoTestFilter(t *testing.T) {
	realisticIn := `{"Time":"2026-12-20T09:00:00Z","Action":"start","Package":"example.com/app/calc"}
{"Time":"2026-12-20T09:00:00Z","Action":"run","Package":"example.com/app/calc","Test":"TestAdd"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestAdd","Output":"=== RUN   TestAdd\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestAdd","Output":"--- PASS: TestAdd (0.00s)\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"pass","Package":"example.com/app/calc","Test":"TestAdd","Elapsed":0}
{"Time":"2026-12-20T09:00:00Z","Action":"run","Package":"example.com/app/calc","Test":"TestSkip"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestSkip","Output":"=== RUN   TestSkip\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestSkip","Output":"    calc_test.go:10: skipping slow case\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestSkip","Output":"--- SKIP: TestSkip (0.00s)\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"skip","Package":"example.com/app/calc","Test":"TestSkip","Elapsed":0}
{"Time":"2026-12-20T09:00:00Z","Action":"run","Package":"example.com/app/calc","Test":"TestDiv"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestDiv","Output":"=== RUN   TestDiv\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestDiv","Output":"    calc_test.go:42: got 2 want 3\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Test":"TestDiv","Output":"--- FAIL: TestDiv (0.00s)\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"fail","Package":"example.com/app/calc","Test":"TestDiv","Elapsed":0}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Output":"FAIL\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"output","Package":"example.com/app/calc","Output":"exit status 1\n"}
{"Time":"2026-12-20T09:00:00Z","Action":"fail","Package":"example.com/app/calc","Elapsed":0.003}
`
	realisticWant := `Go test: 1 passed, 1 failed, 1 skipped in 1 packages

calc (1 passed, 1 failed)
  [FAIL] TestDiv
     === RUN   TestDiv
     calc_test.go:42: got 2 want 3
     --- FAIL: TestDiv (0.00s)`

	buildFailIn := `{"Time":"2026-12-20T09:00:01Z","Action":"start","Package":"example.com/app/math"}
{"Time":"2026-12-20T09:00:01Z","Action":"build-output","ImportPath":"example.com/app/math","Output":"# example.com/app/math\n"}
{"Time":"2026-12-20T09:00:01Z","Action":"build-output","ImportPath":"example.com/app/math","Output":"./math.go:12:5: undefined: answer\n"}
{"Time":"2026-12-20T09:00:01Z","Action":"build-output","ImportPath":"example.com/app/math","Output":"\n"}
{"Time":"2026-12-20T09:00:01Z","Action":"build-fail","ImportPath":"example.com/app/math"}
{"Time":"2026-12-20T09:00:01Z","Action":"fail","Package":"example.com/app/math","FailedBuild":"example.com/app/math","Elapsed":0}
`
	buildFailWant := `Go test: 0 passed, 1 failed in 1 packages

math [build failed]
  ./math.go:12:5: undefined: answer`

	pkgOnlyIn := `{"Action":"start","Package":"example.com/app/setup"}
{"Action":"output","Package":"example.com/app/setup","Output":"panic: init failed\n"}
{"Action":"output","Package":"example.com/app/setup","Output":"exit status 2\n"}
{"Action":"fail","Package":"example.com/app/setup"}
`
	pkgOnlyWant := `Go test: 0 passed, 1 failed in 1 packages

setup [FAIL]
  panic: init failed
  exit status 2`

	bomIn := "\uFEFF" + `{"Action":"run","Package":"example.com/app/bom","Test":"TestBOM"}` + "\n" +
		`{"Action":"pass","Package":"example.com/app/bom","Test":"TestBOM","Elapsed":0}` + "\n"

	unknownActionIn := `{"Action":"run","Package":"example.com/app/res","Test":"TestRes"}
{"Action":"mystery","Package":"example.com/app/res"}
{"Action":"pass","Package":"example.com/app/res","Test":"TestRes","Elapsed":0}
`
	unknownActionWant := `Go test: 1 passed, 0 failed in 1 packages

{"Action":"mystery","Package":"example.com/app/res"}`

	malformedIn := `{"Action":"run","Package":"example.com/app/res","Test":"TestRes"}
plain trailing line
{"Action":"pass","Package":"example.com/app/res","Test":"TestRes","Elapsed":0}
`
	malformedWant := `Go test: 1 passed, 0 failed in 1 packages

plain trailing line`

	nonGoTestJSON := `{"time":"2026-12-20T09:00:00Z","level":"info","msg":"not a go test event"}` + "\n"
	jsonArray := `[{"Action":"pass","Package":"p","Test":"T"}]` + "\n"
	unknownActionOnly := `{"Action":"unknown","Package":"p"}` + "\n"
	plainText := "hello world\njust some plain text\n"
	noSummaryIn := `{"Action":"start","Package":"example.com/app/empty"}` + "\n" +
		`{"Action":"output","Package":"example.com/app/empty","Output":"ok\n"}` + "\n"
	onlyPackagePassIn := `{"Action":"pass","Package":"example.com/app/passonly"}` + "\n"

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"realistic stream summarises pass fail skip and outputs", realisticIn, realisticWant},
		{"build failure stream", buildFailIn, buildFailWant},
		{"package-only failure", pkgOnlyIn, pkgOnlyWant},
		{"bom-prefixed first line", bomIn, "Go test: 1 passed, 0 failed in 1 packages"},
		{"unknown action line kept residual", unknownActionIn, unknownActionWant},
		{"malformed line after match kept residual", malformedIn, malformedWant},
		{"non-go-test json unchanged", nonGoTestJSON, nonGoTestJSON},
		{"json array unchanged", jsonArray, jsonArray},
		{"unknown action only unchanged", unknownActionOnly, unknownActionOnly},
		{"plain text unchanged", plainText, plainText},
		{"no summarisable events returns input", noSummaryIn, noSummaryIn},
		{"only package-level pass returns input", onlyPackagePassIn, onlyPackagePassIn},
		{"empty input unchanged", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverFilterGoTest(tc.in); got != tc.want {
				t.Fatalf("tokenSaverFilterGoTest() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverGoTestIsGoTestJSON(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{
			"event with package and test",
			`{"Action":"run","Package":"example.com/foo","Test":"TestBar"}` + "\n",
			true,
		},
		{
			"event with elapsed only",
			`{"Action":"pass","Elapsed":0}` + "\n",
			true,
		},
		{
			"bom prefixed event",
			"\uFEFF" + `{"Action":"output","Package":"p","Output":"ok\n"}` + "\n",
			true,
		},
		{
			"skips go downloading line",
			"go: downloading example.com/x v1.0.0\n" +
				`{"Action":"run","Package":"example.com/x","Test":"TestX"}` + "\n",
			true,
		},
		{
			"non-go-test json",
			`{"Level":"info","msg":"other"}` + "\n",
			false,
		},
		{
			"unknown action first",
			`{"Action":"weird","Package":"p"}` + "\n",
			false,
		},
		{
			"action without qualifying fields",
			`{"Action":"run"}` + "\n",
			false,
		},
		{
			"plain text",
			"hello\nworld\n",
			false,
		},
		{"empty", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenSaverIsGoTestJSON(tc.text); got != tc.want {
				t.Fatalf("tokenSaverIsGoTestJSON() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTokenSaverGoTestAutoFilter(t *testing.T) {
	in := `{"Action":"run","Package":"example.com/app/auto","Test":"TestAuto"}` + "\n" +
		`{"Action":"output","Package":"example.com/app/auto","Test":"TestAuto","Output":"    auto_test.go:7: boom\n"}` + "\n" +
		`{"Action":"fail","Package":"example.com/app/auto","Test":"TestAuto","Elapsed":0}` + "\n"
	want := `Go test: 0 passed, 1 failed in 1 packages

auto (0 passed, 1 failed)
  [FAIL] TestAuto
     auto_test.go:7: boom`

	if got := tokenSaverDetectFilter(in); got != "go-test" {
		t.Fatalf("tokenSaverDetectFilter() = %q, want %q", got, "go-test")
	}
	if got := tokenSaverAutoFilter(in); got != want {
		t.Fatalf("tokenSaverAutoFilter() = %q, want %q", got, want)
	}
}
