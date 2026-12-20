package server

import (
	"encoding/json"
	"strconv"
	"strings"
)

// tokenSaverFilterGoTest ports filters/goTest.js: summarise a `go test -json`
// stream while keeping every line of failed-test and build output verbatim.
func tokenSaverFilterGoTest(input string) string {
	if !tokenSaverIsGoTestJSON(input) {
		return input
	}

	packages := make(map[string]*tokenSaverGoTestPackage)
	packageOrder := make([]string, 0)
	buildByImport := make(map[string][]string)
	outputsByTest := make(map[string][]string)
	residual := make([]string, 0)

	pkgFor := func(name string) *tokenSaverGoTestPackage {
		key := name
		if key == "" {
			key = "unknown"
		}
		if pkg, ok := packages[key]; ok {
			return pkg
		}
		pkg := &tokenSaverGoTestPackage{}
		packages[key] = pkg
		packageOrder = append(packageOrder, key)
		return pkg
	}

	for _, raw := range strings.Split(input, "\n") {
		event, ok := tokenSaverParseGoTestRecord(raw)
		if !ok || !tokenSaverGoTestActions[event.action] {
			if tokenSaverTrimJS(raw) != "" {
				residual = append(residual, raw)
			}
			continue
		}

		if event.action == "build-output" {
			if event.importPath != "" && event.hasOutput {
				buildByImport[event.importPath] = append(
					buildByImport[event.importPath],
					tokenSaverTrimEndJS(event.output),
				)
			}
			continue
		}
		if event.action == "build-fail" {
			continue
		}

		pkg := pkgFor(event.pkg)

		if event.action == "output" {
			if !event.hasOutput {
				continue
			}
			if event.test != "" {
				pkgKey := event.pkg
				if pkgKey == "" {
					pkgKey = "unknown"
				}
				key := pkgKey + "\x00" + event.test
				outputsByTest[key] = append(outputsByTest[key], tokenSaverTrimEndJS(event.output))
			} else if tokenSaverTrimJS(event.output) != "" {
				pkg.packageOutput = append(pkg.packageOutput, tokenSaverTrimEndJS(event.output))
			}
			continue
		}

		if event.action == "pass" && event.test != "" {
			pkg.pass++
			continue
		}
		if event.action == "skip" && event.test != "" {
			pkg.skip++
			continue
		}
		if event.action != "fail" {
			continue
		}

		if event.test != "" {
			pkg.fail++
			pkg.failedTests = append(pkg.failedTests, event.test)
		} else if event.failedBuild != "" {
			pkg.buildFailed = true
			pkg.buildImport = event.failedBuild
		} else {
			pkg.packageFailed = true
		}
	}

	totalPass, totalFail, totalSkip := 0, 0, 0
	totalBuildFail, totalPkgFail := 0, 0
	for _, name := range packageOrder {
		pkg := packages[name]
		totalPass += pkg.pass
		totalFail += pkg.fail
		totalSkip += pkg.skip
		if pkg.buildFailed {
			pkg.buildErrors = buildByImport[pkg.buildImport]
			totalBuildFail++
		}
		if pkg.packageFailed && pkg.fail == 0 && !pkg.buildFailed {
			totalPkgFail++
		}
	}

	if totalPass == 0 && totalFail == 0 && totalBuildFail == 0 && totalPkgFail == 0 {
		return input
	}

	out := make([]string, 0)
	header := "Go test: " + strconv.Itoa(totalPass) + " passed, " +
		strconv.Itoa(totalFail+totalBuildFail+totalPkgFail) + " failed"
	if totalSkip > 0 {
		header += ", " + strconv.Itoa(totalSkip) + " skipped"
	}
	out = append(out, header+" in "+strconv.Itoa(len(packageOrder))+" packages")

	for _, name := range packageOrder {
		pkg := packages[name]
		if !pkg.packageFailed || pkg.fail > 0 || pkg.buildFailed {
			continue
		}
		out = append(out, "\n"+tokenSaverGoTestCompactPackage(name)+" [FAIL]")
		for _, line := range pkg.packageOutput {
			out = append(out, "  "+tokenSaverTrimJS(line))
		}
	}

	for _, name := range packageOrder {
		pkg := packages[name]
		if !pkg.buildFailed {
			continue
		}
		out = append(out, "\n"+tokenSaverGoTestCompactPackage(name)+" [build failed]")
		for _, line := range pkg.buildErrors {
			trimmed := tokenSaverTrimJS(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				out = append(out, "  "+trimmed)
			}
		}
	}

	for _, name := range packageOrder {
		pkg := packages[name]
		if pkg.fail == 0 {
			continue
		}
		out = append(out, "\n"+tokenSaverGoTestCompactPackage(name)+
			" ("+strconv.Itoa(pkg.pass)+" passed, "+strconv.Itoa(pkg.fail)+" failed)")
		for _, test := range pkg.failedTests {
			out = append(out, "  [FAIL] "+test)
			for _, line := range outputsByTest[name+"\x00"+test] {
				out = append(out, "     "+tokenSaverTrimJS(line))
			}
		}
	}

	residualText := strings.TrimRight(strings.Join(residual, "\n"), "\n")
	if tokenSaverTrimJS(residualText) != "" {
		out = append(out, "\n"+residualText)
	}

	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

type tokenSaverGoTestPackage struct {
	pass          int
	fail          int
	skip          int
	failedTests   []string
	packageOutput []string
	buildErrors   []string
	buildFailed   bool
	buildImport   string
	packageFailed bool
}

type tokenSaverGoTestRecord struct {
	action      string
	pkg         string
	test        string
	output      string
	hasOutput   bool
	importPath  string
	failedBuild string
}

func tokenSaverParseGoTestRecord(line string) (tokenSaverGoTestRecord, bool) {
	trimmed := strings.TrimPrefix(tokenSaverTrimJS(line), "\uFEFF")
	if !strings.HasPrefix(trimmed, "{") {
		return tokenSaverGoTestRecord{}, false
	}
	var object map[string]any
	if err := json.Unmarshal([]byte(trimmed), &object); err != nil || object == nil {
		return tokenSaverGoTestRecord{}, false
	}
	action, ok := object["Action"].(string)
	if !ok {
		return tokenSaverGoTestRecord{}, false
	}
	record := tokenSaverGoTestRecord{action: action}
	if value, ok := object["Package"].(string); ok {
		record.pkg = value
	}
	if value, ok := object["Test"].(string); ok {
		record.test = value
	}
	if value, ok := object["Output"].(string); ok {
		record.output = value
		record.hasOutput = true
	}
	if value, ok := object["ImportPath"].(string); ok {
		record.importPath = value
	}
	if value, ok := object["FailedBuild"].(string); ok {
		record.failedBuild = value
	}
	return record, true
}

func tokenSaverGoTestCompactPackage(name string) string {
	if name == "" {
		return "unknown"
	}
	if pos := strings.LastIndexByte(name, '/'); pos != -1 {
		return name[pos+1:]
	}
	return name
}
