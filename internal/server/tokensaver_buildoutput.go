package server

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	tokenSaverBuildDeprecationKeep = 3
	tokenSaverBuildNPMWarnKeep     = 5
)

// JS \s also matches \v and Unicode separators, which Go's ASCII \s does not.
const (
	tokenSaverBuildSpace    = `[\t\n\v\f\r \x{00A0}\x{FEFF}\x{2028}\x{2029}\p{Zs}]`
	tokenSaverBuildNonSpace = `[^\t\n\v\f\r \x{00A0}\x{FEFF}\x{2028}\x{2029}\p{Zs}]`
)

var (
	tokenSaverBuildCompilingRE  = regexp.MustCompile(`(?i)^Compiling` + tokenSaverBuildSpace + `+` + tokenSaverBuildNonSpace + `+`)
	tokenSaverBuildDownloadRE   = regexp.MustCompile(`(?i)^(Downloading|Downloaded)` + tokenSaverBuildSpace + `+` + tokenSaverBuildNonSpace + `+|^Fetching` + tokenSaverBuildSpace + `+`)
	tokenSaverBuildPipRE        = regexp.MustCompile(`(?i)^(Collecting` + tokenSaverBuildSpace + `+` + tokenSaverBuildNonSpace + `+|Using cached` + tokenSaverBuildSpace + `+` + tokenSaverBuildNonSpace + `+|Requirement already satisfied:)`)
	tokenSaverBuildDeprecatedRE = regexp.MustCompile(`(?i)^npm warn deprecated`)
	tokenSaverBuildWarnRE       = regexp.MustCompile(`(?i)^(npm|yarn) warn`)
)

type tokenSaverBuildProgressKind struct {
	re      *regexp.Regexp
	summary func(int) string
}

var tokenSaverBuildProgressKinds = []tokenSaverBuildProgressKind{
	{tokenSaverBuildCompilingRE, func(n int) string { return "Compiled " + strconv.Itoa(n) + " packages" }},
	{tokenSaverBuildDownloadRE, func(n int) string { return "Downloaded " + strconv.Itoa(n) + " packages" }},
	{tokenSaverBuildPipRE, func(n int) string { return "Resolved " + strconv.Itoa(n) + " pip requirement lines" }},
}

func tokenSaverBuildProgressKindFor(trimmed string) int {
	for i := range tokenSaverBuildProgressKinds {
		if tokenSaverBuildProgressKinds[i].re.MatchString(trimmed) {
			return i
		}
	}
	return -1
}

// tokenSaverFilterBuildOutput ports open-sse/rtk/filters/buildOutput.js.
// Every line stays verbatim except collapsed consecutive progress runs,
// capped npm/yarn warning and deprecation lines, and blank-line runs.
func tokenSaverFilterBuildOutput(input string) string {
	lines := strings.Split(input, "\n")
	out := make([]string, 0, len(lines))

	runKind := -1
	var runLines []string
	flushRun := func() {
		if runKind == -1 {
			return
		}
		if len(runLines) > 1 {
			out = append(out, tokenSaverBuildProgressKinds[runKind].summary(len(runLines)))
		} else {
			out = append(out, runLines...)
		}
		runKind = -1
		runLines = nil
	}

	deprecations := 0
	deprecationSlot := -1
	npmWarnings := 0
	npmWarnSlot := -1
	prevBlank := false

	for _, line := range lines {
		trimmed := tokenSaverTrimJS(line)

		kind := -1
		if trimmed != "" {
			kind = tokenSaverBuildProgressKindFor(trimmed)
		}
		if kind != -1 {
			if runKind != kind {
				flushRun()
			}
			runKind = kind
			runLines = append(runLines, line)
			prevBlank = false
			continue
		}
		flushRun()

		if trimmed == "" {
			if !prevBlank {
				out = append(out, line)
			}
			prevBlank = true
			continue
		}
		prevBlank = false

		if tokenSaverBuildDeprecatedRE.MatchString(trimmed) {
			deprecations++
			if deprecations <= tokenSaverBuildDeprecationKeep {
				out = append(out, line)
			} else if deprecationSlot == -1 {
				out = append(out, "")
				deprecationSlot = len(out) - 1
			}
			continue
		}

		if tokenSaverBuildWarnRE.MatchString(trimmed) {
			npmWarnings++
			if npmWarnings <= tokenSaverBuildNPMWarnKeep {
				out = append(out, line)
			} else if npmWarnSlot == -1 {
				out = append(out, "")
				npmWarnSlot = len(out) - 1
			}
			continue
		}

		out = append(out, line)
	}
	flushRun()

	if deprecationSlot != -1 {
		out[deprecationSlot] = "... +" + strconv.Itoa(deprecations-tokenSaverBuildDeprecationKeep) + " more deprecated packages"
	}
	if npmWarnSlot != -1 {
		out[npmWarnSlot] = "... +" + strconv.Itoa(npmWarnings-tokenSaverBuildNPMWarnKeep) + " more warnings"
	}

	result := strings.TrimRight(strings.Join(out, "\n"), "\n")
	if result == "" {
		return input
	}
	return result
}
