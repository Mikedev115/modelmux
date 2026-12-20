package server

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Port of 9router open-sse/rtk/autodetect.js, constants.js and the active
// filters tree/dedupLog/pytest/ls.
const (
	tokenSaverDetectWindow          = 1024
	tokenSaverReadNumberedMinRatio  = 0.7
	tokenSaverSmartTruncateMinLines = 250
	tokenSaverLSExtSummaryTop       = 5
)

var (
	tokenSaverGitLogRE           = regexp.MustCompile(`(?m)^[*|/\\ ]*commit [0-9a-f]{7,40}$`)
	tokenSaverGitDiffRE          = regexp.MustCompile(`(?m)^diff --git `)
	tokenSaverGitDiffHunkRE      = regexp.MustCompile(`(?m)^@@ `)
	tokenSaverGitStatusRE        = regexp.MustCompile(`(?m)^On branch |^nothing to commit|^Changes (not |to be )|^Untracked files:`)
	tokenSaverPorcelainRE        = regexp.MustCompile(`^[ MADRCU?!][ MADRCU?!] \S`)
	tokenSaverBuildOutputRE      = regexp.MustCompile(`(?im)^(npm (warn|error|ERR!)|yarn (warn|error)|\s*Compiling\s+\S+|\s*Downloading\s+\S+|added \d+ package|\[ERROR\]|BUILD (SUCCESS|FAILED)|\s*Finished\s+|Successfully (installed|built)|ERROR:)`)
	tokenSaverTreeGlyphRE        = regexp.MustCompile(`[├└]──|│  `)
	tokenSaverLSRowRE            = regexp.MustCompile(`(?m)^[-dlbcps][rwx-]{9}`)
	tokenSaverLSTotalRE          = regexp.MustCompile(`(?m)^total \d+$`)
	tokenSaverSearchListHeaderRE = regexp.MustCompile(`^Result of search in '[^']*' \(total \d+ files?\):`)
	tokenSaverReadNumberedLineRE = regexp.MustCompile(`^\s*\d+\|`)
	tokenSaverPytestFailureRE    = regexp.MustCompile(`^=+ (FAILURES|ERRORS) =+$`)
	tokenSaverLSDateRE           = regexp.MustCompile(`\s+(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+(\d{4}|\d{2}:\d{2})\s+`)

	tokenSaverDisabledFilters = map[string]bool{
		"git-log":        true,
		"git-diff":       true,
		"grep":           true,
		"read-numbered":  true,
		"smart-truncate": true,
	}

	tokenSaverGoTestActions = map[string]bool{
		"run":          true,
		"pause":        true,
		"cont":         true,
		"pass":         true,
		"bench":        true,
		"fail":         true,
		"output":       true,
		"skip":         true,
		"start":        true,
		"build-output": true,
		"build-fail":   true,
	}

	tokenSaverLSNoiseDirs = map[string]bool{
		"node_modules":  true,
		".git":          true,
		"target":        true,
		"__pycache__":   true,
		".next":         true,
		"dist":          true,
		"build":         true,
		".cache":        true,
		".turbo":        true,
		".vercel":       true,
		".pytest_cache": true,
		".mypy_cache":   true,
		".tox":          true,
		".venv":         true,
		"venv":          true,
		"env":           true,
		"coverage":      true,
		".nyc_output":   true,
		".DS_Store":     true,
		"Thumbs.db":     true,
		".idea":         true,
		".vscode":       true,
		".vs":           true,
		"*.egg-info":    true,
		".eggs":         true,
	}
)

// tokenSaverTrimEndJS mirrors JS String.prototype.trimEnd's whitespace set,
// including unicode spaces and BOM.
func tokenSaverTrimEndJS(s string) string {
	return strings.TrimRightFunc(s, tokenSaverTrimEndSpace)
}

// tokenSaverTrimJS mirrors JS String.prototype.trim.
func tokenSaverTrimJS(s string) string {
	return strings.TrimLeftFunc(tokenSaverTrimEndJS(s), tokenSaverTrimEndSpace)
}

// tokenSaverDetectHead takes the first DETECT_WINDOW bytes without splitting a
// UTF-8 rune.
func tokenSaverDetectHead(text string) string {
	if len(text) <= tokenSaverDetectWindow {
		return text
	}
	cut := tokenSaverDetectWindow
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// tokenSaverDetectFilter ports detectFilter, including shapes whose filters
// are disabled: callers must still see those names and skip them.
func tokenSaverDetectFilter(text string) string {
	head := tokenSaverDetectHead(text)

	if tokenSaverGitLogRE.MatchString(head) {
		return "git-log"
	}
	if tokenSaverGitDiffRE.MatchString(head) || tokenSaverGitDiffHunkRE.MatchString(head) {
		return "git-diff"
	}
	if tokenSaverGitStatusRE.MatchString(head) {
		return "git-status"
	}
	if strings.Contains(head, "=== test session starts") {
		return "pytest"
	}
	if tokenSaverIsGoTestJSON(head) {
		return "go-test"
	}
	if tokenSaverBuildOutputRE.MatchString(head) {
		return "build-output"
	}
	if tokenSaverIsMostlyPorcelain(head) {
		return "git-status"
	}

	lines := strings.Split(head, "\n")
	nonEmpty := make([]string, 0, len(lines))
	for _, line := range lines {
		if tokenSaverTrimJS(line) != "" {
			nonEmpty = append(nonEmpty, line)
		}
	}

	first5 := len(nonEmpty)
	if first5 > 5 {
		first5 = 5
	}
	for _, line := range nonEmpty[:first5] {
		if tokenSaverIsGrepLine(line) {
			return "grep"
		}
	}

	if len(nonEmpty) >= 3 {
		allPathLike := true
		for _, line := range nonEmpty {
			if !tokenSaverIsPathLike(line) {
				allPathLike = false
				break
			}
		}
		if allPathLike {
			return "find"
		}
	}

	if tokenSaverTreeGlyphRE.MatchString(head) {
		return "tree"
	}

	if tokenSaverLSTotalRE.MatchString(head) || len(tokenSaverLSRowRE.FindAllStringIndex(head, -1)) >= 3 {
		return "ls"
	}

	if tokenSaverSearchListHeaderRE.MatchString(head) {
		return "search-list"
	}

	if len(lines) >= tokenSaverSmartTruncateMinLines && tokenSaverIsLineNumbered(lines) {
		return "read-numbered"
	}

	if len(nonEmpty) >= 5 {
		return "dedup-log"
	}

	if strings.Count(text, "\n")+1 >= tokenSaverSmartTruncateMinLines {
		return "smart-truncate"
	}

	return ""
}

// tokenSaverAutoFilter dispatches detected shapes to their active filters.
// Disabled filters and shapes not handled yet return "" (leave text untouched).
func tokenSaverAutoFilter(text string) string {
	name := tokenSaverDetectFilter(text)
	if tokenSaverDisabledFilters[name] {
		return ""
	}

	switch name {
	case "tree":
		return tokenSaverFilterTree(text)
	case "dedup-log":
		return tokenSaverFilterDedupLog(text)
	case "pytest":
		return tokenSaverFilterPytest(text)
	case "ls":
		return tokenSaverFilterLS(text)
	case "git-status":
		return tokenSaverFilterGitStatus(text)
	case "find":
		return tokenSaverFilterFind(text)
	case "search-list":
		return tokenSaverFilterSearchList(text)
	case "go-test":
		return tokenSaverFilterGoTest(text)
	case "build-output":
		return tokenSaverFilterBuildOutput(text)
	default:
		return ""
	}
}

func tokenSaverIsGrepLine(line string) bool {
	first := strings.IndexByte(line, ':')
	if first == -1 {
		return false
	}
	rel := strings.IndexByte(line[first+1:], ':')
	if rel == -1 {
		return false
	}
	lineno := line[first+1 : first+1+rel]
	if lineno == "" {
		return false
	}
	for i := 0; i < len(lineno); i++ {
		if lineno[i] < '0' || lineno[i] > '9' {
			return false
		}
	}
	return true
}

func tokenSaverIsPathLike(line string) bool {
	t := tokenSaverTrimJS(line)
	if t == "" {
		return false
	}
	if len(t) >= 3 &&
		((t[0] >= 'A' && t[0] <= 'Z') || (t[0] >= 'a' && t[0] <= 'z')) &&
		t[1] == ':' && (t[2] == '\\' || t[2] == '/') {
		return true
	}
	if strings.Contains(t, ":") {
		return false
	}
	return strings.HasPrefix(t, ".") || strings.HasPrefix(t, "/") || strings.Contains(t, "/")
}

func tokenSaverIsMostlyPorcelain(head string) bool {
	lines := make([]string, 0)
	for _, line := range strings.Split(head, "\n") {
		if tokenSaverTrimJS(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) < 3 {
		return false
	}

	numHits := 0
	for _, line := range lines {
		if tokenSaverReadNumberedLineRE.MatchString(line) {
			numHits++
		}
	}
	if float64(numHits)/float64(len(lines)) >= 0.6 {
		return false
	}

	hits := 0
	for _, line := range lines {
		if tokenSaverPorcelainRE.MatchString(line) {
			hits++
		}
	}
	return float64(hits)/float64(len(lines)) >= 0.6
}

func tokenSaverIsLineNumbered(lines []string) bool {
	sample := lines
	if len(sample) > 100 {
		sample = sample[:100]
	}
	hits, nonEmpty := 0, 0
	for _, line := range sample {
		if len(line) == 0 {
			continue
		}
		nonEmpty++
		if tokenSaverReadNumberedLineRE.MatchString(line) {
			hits++
		}
	}
	if nonEmpty < 5 {
		return false
	}
	return float64(hits)/float64(nonEmpty) >= tokenSaverReadNumberedMinRatio
}

type tokenSaverGoTestEvent struct {
	action        string
	packageTruthy bool
	testTruthy    bool
	hasOutput     bool
	hasElapsed    bool
}

func tokenSaverIsGoTestJSON(text string) bool {
	for _, raw := range strings.Split(text, "\n") {
		trimmed := tokenSaverTrimJS(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "go: downloading ") {
			continue
		}
		event, ok := tokenSaverParseGoTestEvent(trimmed)
		if !ok || !tokenSaverGoTestActions[event.action] {
			return false
		}
		if event.packageTruthy || event.testTruthy || event.hasOutput || event.hasElapsed {
			return true
		}
	}
	return false
}

func tokenSaverParseGoTestEvent(line string) (tokenSaverGoTestEvent, bool) {
	trimmed := strings.TrimPrefix(tokenSaverTrimJS(line), "\uFEFF")
	if !strings.HasPrefix(trimmed, "{") {
		return tokenSaverGoTestEvent{}, false
	}
	var object map[string]any
	if err := json.Unmarshal([]byte(trimmed), &object); err != nil || object == nil {
		return tokenSaverGoTestEvent{}, false
	}
	action, ok := object["Action"].(string)
	if !ok {
		return tokenSaverGoTestEvent{}, false
	}
	event := tokenSaverGoTestEvent{action: action}
	if value, exists := object["Package"]; exists {
		event.packageTruthy = tokenSaverJSONTruthy(value)
	}
	if value, exists := object["Test"]; exists {
		event.testTruthy = tokenSaverJSONTruthy(value)
	}
	_, event.hasOutput = object["Output"]
	_, event.hasElapsed = object["Elapsed"]
	return event, true
}

func tokenSaverJSONTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	default:
		return true
	}
}

// tokenSaverFilterTree ports filters/tree.js.
func tokenSaverFilterTree(input string) string {
	lines := strings.Split(input, "\n")
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, "director") && strings.Contains(line, "file") {
			continue
		}
		if tokenSaverTrimJS(line) == "" && len(filtered) == 0 {
			continue
		}
		filtered = append(filtered, line)
	}
	for len(filtered) > 0 && tokenSaverTrimJS(filtered[len(filtered)-1]) == "" {
		filtered = filtered[:len(filtered)-1]
	}
	return strings.Join(filtered, "\n")
}

// tokenSaverFilterDedupLog ports filters/dedupLog.js.
func tokenSaverFilterDedupLog(input string) string {
	lines := strings.Split(input, "\n")
	out := make([]string, 0, len(lines))
	prev := ""
	hasPrev := false
	runCount := 0
	blankStreak := 0

	flushRun := func() {
		if hasPrev && runCount > 1 {
			out = append(out, "  ... ("+strconv.Itoa(runCount-1)+" duplicate lines)")
		}
	}

	for _, line := range lines {
		if tokenSaverTrimJS(line) == "" {
			if blankStreak < 1 {
				out = append(out, line)
			}
			blankStreak++
			flushRun()
			prev = ""
			hasPrev = false
			runCount = 0
			continue
		}
		blankStreak = 0
		if hasPrev && line == prev {
			runCount++
			continue
		}
		flushRun()
		out = append(out, line)
		prev = line
		hasPrev = true
		runCount = 1
	}
	flushRun()
	return strings.Join(out, "\n")
}

// tokenSaverFilterPytest ports filters/pytest.js.
func tokenSaverFilterPytest(input string) string {
	text := input
	if strings.ContainsRune(text, '\x1b') {
		text = tokenSaverANSIPattern.ReplaceAllString(text, "")
	}
	lines := strings.Split(text, "\n")
	start := -1
	for i, line := range lines {
		if tokenSaverPytestFailureRE.MatchString(tokenSaverTrimJS(line)) {
			start = i
			break
		}
	}
	if start == -1 {
		return text
	}
	return strings.TrimRight(strings.Join(lines[start:], "\n"), "\n")
}

type tokenSaverLSParsedLine struct {
	fileType byte
	size     int64
	name     string
}

func tokenSaverJSSplitFields(s string) []string {
	return strings.FieldsFunc(s, tokenSaverTrimEndSpace)
}

func tokenSaverLSHumanSize(bytes int64) string {
	if bytes >= 1_048_576 {
		return tokenSaverJSFixed1(float64(bytes)/1_048_576) + "M"
	}
	if bytes >= 1024 {
		return tokenSaverJSFixed1(float64(bytes)/1024) + "K"
	}
	return strconv.FormatInt(bytes, 10) + "B"
}

// tokenSaverJSFixed1 formats like JS Number.prototype.toFixed(1): ties round
// up (toward the larger n), not half-to-even.
func tokenSaverJSFixed1(value float64) string {
	rounded := math.Floor(value*10+0.5) / 10
	return strconv.FormatFloat(rounded, 'f', 1, 64)
}

func tokenSaverLSParseLine(line string) (tokenSaverLSParsedLine, bool) {
	loc := tokenSaverLSDateRE.FindStringIndex(line)
	if loc == nil {
		return tokenSaverLSParsedLine{}, false
	}
	name := line[loc[1]:]
	beforeDate := line[:loc[0]]
	beforeParts := tokenSaverJSSplitFields(beforeDate)
	if len(beforeParts) < 4 {
		return tokenSaverLSParsedLine{}, false
	}

	perms := beforeParts[0]
	var size int64
	for i := len(beforeParts) - 1; i >= 0; i-- {
		n, err := strconv.ParseInt(beforeParts[i], 10, 64)
		if err != nil {
			continue
		}
		if strconv.FormatInt(n, 10) == beforeParts[i] {
			size = n
			break
		}
	}
	return tokenSaverLSParsedLine{
		fileType: perms[0],
		size:     size,
		name:     name,
	}, true
}

// tokenSaverFilterLS ports filters/ls.js compact_ls.
func tokenSaverFilterLS(input string) string {
	dirs := make([]string, 0)
	files := make([][2]string, 0)
	byExt := make(map[string]int)
	extOrder := make([]string, 0)

	for _, line := range strings.Split(input, "\n") {
		if strings.HasPrefix(line, "total ") || len(line) == 0 {
			continue
		}
		parsed, ok := tokenSaverLSParseLine(line)
		if !ok {
			continue
		}
		if parsed.name == "." || parsed.name == ".." {
			continue
		}
		if tokenSaverLSNoiseDirs[parsed.name] {
			dirs = append(dirs, parsed.name)
			continue
		}

		switch parsed.fileType {
		case 'd':
			dirs = append(dirs, parsed.name)
		case '-', 'l':
			dot := strings.LastIndexByte(parsed.name, '.')
			ext := "no ext"
			if dot > 0 {
				ext = parsed.name[dot:]
			}
			if _, exists := byExt[ext]; !exists {
				extOrder = append(extOrder, ext)
			}
			byExt[ext]++
			files = append(files, [2]string{parsed.name, tokenSaverLSHumanSize(parsed.size)})
		}
	}

	if len(dirs) == 0 && len(files) == 0 {
		return input
	}

	var out strings.Builder
	for _, d := range dirs {
		out.WriteString(d)
		out.WriteString("/\n")
	}
	for _, f := range files {
		out.WriteString(f[0])
		out.WriteString("  ")
		out.WriteString(f[1])
		out.WriteByte('\n')
	}

	summary := "\nSummary: " + strconv.Itoa(len(files)) + " files, " + strconv.Itoa(len(dirs)) + " dirs"
	if len(byExt) > 0 {
		type extCount struct {
			ext   string
			count int
		}
		exts := make([]extCount, 0, len(extOrder))
		for _, ext := range extOrder {
			exts = append(exts, extCount{ext: ext, count: byExt[ext]})
		}
		sort.SliceStable(exts, func(i, j int) bool {
			return exts[i].count > exts[j].count
		})
		top := len(exts)
		if top > tokenSaverLSExtSummaryTop {
			top = tokenSaverLSExtSummaryTop
		}
		parts := make([]string, 0, top)
		for _, e := range exts[:top] {
			parts = append(parts, strconv.Itoa(e.count)+" "+e.ext)
		}
		summary += " (" + strings.Join(parts, ", ")
		if len(exts) > tokenSaverLSExtSummaryTop {
			summary += ", +" + strconv.Itoa(len(exts)-tokenSaverLSExtSummaryTop) + " more"
		}
		summary += ")"
	}
	return out.String() + summary
}

const (
	tokenSaverFindPerDirMax         = 10
	tokenSaverFindTotalDirMax       = 20
	tokenSaverSearchListPerDirMax   = 10
	tokenSaverSearchListTotalDirMax = 20
)

var tokenSaverGitStatusPorcelainRE = regexp.MustCompile(`^[ MADRCU?!][ MADRCU?!] `)

// tokenSaverGitStatusLongKind recognizes the long-form "kind:   path" lines.
// The path must be at least one non-line-terminator rune after whitespace, like
// JS /^\s*(modified|...):\s+(.+)$/.
func tokenSaverGitStatusLongKind(raw string) (string, string, bool) {
	rest := strings.TrimLeftFunc(raw, tokenSaverTrimEndSpace)
	kinds := []string{"modified", "new file", "deleted", "renamed", "both modified"}
	for _, kind := range kinds {
		prefix := kind + ":"
		if !strings.HasPrefix(rest, prefix) {
			continue
		}
		after := rest[len(prefix):]
		cut := 0
		for cut < len(after) {
			r, size := utf8.DecodeRuneInString(after[cut:])
			if !tokenSaverTrimEndSpace(r) {
				break
			}
			cut += size
		}
		if cut == 0 || cut == len(after) {
			return "", "", false
		}
		path := after[cut:]
		if strings.ContainsAny(path, "\r\u2028\u2029") {
			return "", "", false
		}
		return kind, tokenSaverTrimJS(path), true
	}
	return "", "", false
}

// tokenSaverFilterGitStatus ports filters/gitStatus.js.
func tokenSaverFilterGitStatus(input string) string {
	lines := strings.Split(input, "\n")
	if len(lines) == 0 || (len(lines) == 1 && tokenSaverTrimJS(lines[0]) == "") {
		return "Clean working tree"
	}

	branch := ""
	stagedFiles := make([]string, 0)
	modifiedFiles := make([]string, 0)
	untrackedFiles := make([]string, 0)
	conflictFiles := make([]string, 0)
	staged, modified, untracked, conflicts := 0, 0, 0, 0
	inUntrackedSection := false

	for _, raw := range lines {
		if tokenSaverTrimJS(raw) == "" {
			inUntrackedSection = false
			continue
		}

		if strings.HasPrefix(raw, "On branch ") {
			rest := raw[len("On branch "):]
			cut := 0
			for cut < len(rest) {
				r, size := utf8.DecodeRuneInString(rest[cut:])
				if tokenSaverTrimEndSpace(r) {
					break
				}
				cut += size
			}
			if cut > 0 {
				branch = rest[:cut]
				continue
			}
		}

		if strings.HasPrefix(raw, "##") {
			branch = strings.TrimLeftFunc(raw[2:], tokenSaverTrimEndSpace)
			continue
		}

		if strings.HasPrefix(raw, "Untracked files:") {
			inUntrackedSection = true
			continue
		}
		if inUntrackedSection {
			path := tokenSaverTrimJS(raw)
			if !strings.HasPrefix(path, "(") {
				untracked++
				untrackedFiles = append(untrackedFiles, path)
			}
			continue
		}

		if tokenSaverGitStatusPorcelainRE.MatchString(raw) {
			x, y := raw[0], raw[1]
			file := raw[3:]

			if x == '?' && y == '?' {
				untracked++
				untrackedFiles = append(untrackedFiles, file)
				continue
			}
			if strings.IndexByte("MADRC", x) >= 0 {
				staged++
				stagedFiles = append(stagedFiles, file)
			} else if x == 'U' {
				conflicts++
				conflictFiles = append(conflictFiles, file)
			}
			if y == 'M' || y == 'D' {
				modified++
				modifiedFiles = append(modifiedFiles, file)
			}
			continue
		}

		if kind, path, ok := tokenSaverGitStatusLongKind(raw); ok {
			switch kind {
			case "both modified":
				conflicts++
				conflictFiles = append(conflictFiles, path)
			case "modified", "deleted":
				modified++
				modifiedFiles = append(modifiedFiles, path)
			case "new file", "renamed":
				staged++
				stagedFiles = append(stagedFiles, path)
			}
			continue
		}
	}

	hasCleanMarker := strings.Contains(strings.ToLower(input), "nothing to commit")
	if staged == 0 && modified == 0 && untracked == 0 && conflicts == 0 && branch == "" && !hasCleanMarker {
		return input
	}

	var out strings.Builder
	if branch != "" {
		out.WriteString("* " + branch + "\n")
	}
	if staged > 0 {
		out.WriteString("+ Staged: " + strconv.Itoa(staged) + " files\n")
		for _, f := range stagedFiles {
			out.WriteString("   " + f + "\n")
		}
	}
	if modified > 0 {
		out.WriteString("~ Modified: " + strconv.Itoa(modified) + " files\n")
		for _, f := range modifiedFiles {
			out.WriteString("   " + f + "\n")
		}
	}
	if untracked > 0 {
		out.WriteString("? Untracked: " + strconv.Itoa(untracked) + " files\n")
		for _, f := range untrackedFiles {
			out.WriteString("   " + f + "\n")
		}
	}
	if conflicts > 0 {
		out.WriteString("conflicts: " + strconv.Itoa(conflicts) + " files\n")
		for _, f := range conflictFiles {
			out.WriteString("   " + f + "\n")
		}
	}
	if staged == 0 && modified == 0 && untracked == 0 && conflicts == 0 {
		out.WriteString("clean \u2014 nothing to commit\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

// tokenSaverFilterFind ports filters/find.js.
func tokenSaverFilterFind(input string) string {
	lines := make([]string, 0)
	for _, line := range strings.Split(input, "\n") {
		if tokenSaverTrimJS(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return input
	}

	byDir := make(map[string][]string)
	for _, path := range lines {
		lastSep := strings.LastIndexAny(path, "/\\")
		var dir, basename string
		if lastSep == -1 {
			dir = "."
			basename = path
		} else {
			dir = path[:lastSep]
			if dir == "" {
				dir = "/"
			}
			basename = path[lastSep+1:]
		}
		byDir[dir] = append(byDir[dir], basename)
	}

	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	var out strings.Builder
	out.WriteString(strconv.Itoa(len(lines)) + " files in " + strconv.Itoa(len(dirs)) + " dirs:\n\n")
	showDirs := dirs
	if len(showDirs) > tokenSaverFindTotalDirMax {
		showDirs = showDirs[:tokenSaverFindTotalDirMax]
	}
	for _, dir := range showDirs {
		files := byDir[dir]
		dirLabel := strings.ReplaceAll(dir, "\\", "/")
		out.WriteString(dirLabel + "/  (" + strconv.Itoa(len(files)) + ")\n")
		showFiles := files
		if len(showFiles) > tokenSaverFindPerDirMax {
			showFiles = showFiles[:tokenSaverFindPerDirMax]
		}
		for _, f := range showFiles {
			out.WriteString("  " + f + "\n")
		}
		if len(files) > tokenSaverFindPerDirMax {
			out.WriteString("  +" + strconv.Itoa(len(files)-tokenSaverFindPerDirMax) + "\n")
		}
	}
	if len(dirs) > tokenSaverFindTotalDirMax {
		out.WriteString("\n+" + strconv.Itoa(len(dirs)-tokenSaverFindTotalDirMax) + " more dirs\n")
	}
	return out.String()
}

// tokenSaverFilterSearchList ports filters/searchList.js.
func tokenSaverFilterSearchList(input string) string {
	lines := strings.Split(input, "\n")
	if len(lines) == 0 {
		return input
	}
	header := lines[0]
	paths := make([]string, 0)
	for _, raw := range lines[1:] {
		t := tokenSaverTrimJS(raw)
		if !strings.HasPrefix(t, "- ") {
			continue
		}
		paths = append(paths, t[2:])
	}
	if len(paths) == 0 {
		return input
	}

	byDir := make(map[string][]string)
	for _, p := range paths {
		slash := strings.LastIndexByte(p, '/')
		var dir, name string
		if slash == -1 {
			dir = "."
			name = p
		} else {
			dir = p[:slash]
			if dir == "" {
				dir = "/"
			}
			name = p[slash+1:]
		}
		byDir[dir] = append(byDir[dir], name)
	}

	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	var out strings.Builder
	out.WriteString(header + "\n" + strconv.Itoa(len(paths)) + " files in " + strconv.Itoa(len(dirs)) + " dirs:\n\n")
	showDirs := dirs
	if len(showDirs) > tokenSaverSearchListTotalDirMax {
		showDirs = showDirs[:tokenSaverSearchListTotalDirMax]
	}
	for _, dir := range showDirs {
		names := byDir[dir]
		out.WriteString(dir + "/ (" + strconv.Itoa(len(names)) + "):\n")
		showNames := names
		if len(showNames) > tokenSaverSearchListPerDirMax {
			showNames = showNames[:tokenSaverSearchListPerDirMax]
		}
		for _, n := range showNames {
			out.WriteString("  " + n + "\n")
		}
		if len(names) > tokenSaverSearchListPerDirMax {
			out.WriteString("  +" + strconv.Itoa(len(names)-tokenSaverSearchListPerDirMax) + "\n")
		}
		out.WriteString("\n")
	}
	if len(dirs) > tokenSaverSearchListTotalDirMax {
		out.WriteString("+" + strconv.Itoa(len(dirs)-tokenSaverSearchListTotalDirMax) + " more dirs\n")
	}
	return strings.TrimRight(out.String(), "\n")
}
