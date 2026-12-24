package toolchain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	// instantiationRe matches an error or warning placed in the text of an
	// expanded macro or repeat block, which no file holds.
	instantiationRe = regexp.MustCompile(`^<instantiation>:\d+:\d+: ((?:error|warning): .*)$`)
	macroCallRe     = regexp.MustCompile(`^(.+:\d+:\d+): note: while in macro instantiation$`)
	lineMarkerRe    = regexp.MustCompile(`^# (\d+) "([^"]*)"$`)
)

// relocateClangLog rewrites the positions in log, what Clang printed, that the
// user cannot open. An error inside a macro or repeat block moves to the
// outermost line that used it. expanded is the text of expandedPath, the copy
// from expandIncludes given to Clang, or ""; its lines become the lines they
// came from, because Clang ignores the markers in it for the errors it finds
// after parsing.
func relocateClangLog(log, expandedPath, expanded string) string {
	lines := strings.Split(log, "\n")
	if expanded != "" {
		copyRe := regexp.MustCompile(`^(Included from )?` + regexp.QuoteMeta(expandedPath) + `:(\d+)(:.*)$`)
		for i, line := range lines {
			m := copyRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[2])
			if file, at := originalLine(expanded, n); at > 0 {
				lines[i] = fmt.Sprintf("%s%s:%d%s", m[1], file, at, m[3])
			}
		}
	}
	for i, line := range lines {
		m := instantiationRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		for _, next := range lines[i+1:] {
			if _, ok := ParseDiagnostic(next); ok {
				break
			}
			call := macroCallRe.FindStringSubmatch(next)
			if call == nil || strings.HasPrefix(call[1], "<instantiation>") {
				continue
			}
			lines[i] = fmt.Sprintf("%s: %s (in `%s`, from the macro or repeat block here)", call[1], m[1], strings.TrimSpace(lines[i+1]))
			break
		}
	}
	return strings.Join(lines, "\n")
}

// originalLine returns the file and line that line n of expanded came from, or
// line 0 when no marker comes before it.
func originalLine(expanded string, n int) (file string, line int) {
	at := 0
	for text := range strings.Lines(expanded) {
		if at++; at >= n {
			break
		}
		line++
		if m := lineMarkerRe.FindStringSubmatch(strings.TrimRight(text, "\r\n")); m != nil {
			file = m[2]
			line, _ = strconv.Atoi(m[1])
		}
	}
	if file == "" {
		return "", 0
	}
	return file, line
}
