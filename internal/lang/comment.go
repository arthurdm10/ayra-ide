package lang

import (
	"regexp"
	"slices"
	"strings"
)

// preprocessorLine matches lines that start with '#' and are no comments: the
// directives of the C preprocessor, and the line markers in its output. A
// directive may have spaces after its '#', but is then not told from a comment
// such as "# if zero, stop", which is far more common.
var preprocessorLine = regexp.MustCompile(`^(?:[ \t]*#(?:include|include_next|define|undef|if|ifdef|ifndef|elif|elifdef|elifndef|else|endif|error|warning|pragma|line)\b|#[ \t]*[0-9]+[ \t]+")`)

// ToggleComment returns src with the lines first to last, counted from 1,
// commented out, or with one line comment marker less when all of them are
// comments. Blank lines do not count and stay as they are, as do the lines of a
// block comment that begins above first or ends below last: without its first
// line, the rest of it would become code. assembler decides which markers there
// are. Toggling what it commented out gives src back, byte for byte.
func ToggleComment(src string, first, last int, assembler string) string {
	rules := dialectOf(assembler, "")
	lines := strings.Split(src, "\n")
	first, last = max(first, 1), min(last, len(lines))
	if first > last {
		return src
	}

	inside := make([]bool, last+2) // whether a line starts in a block comment
	s := newCodeScanner(rules)
	for ln := range s.lines(src) {
		inside[ln.num+1] = s.block != blockNone
		if ln.num == last {
			break
		}
	}
	for first <= last && inside[first] {
		first++
	}
	for first <= last && inside[last+1] {
		last--
	}

	marker, markers := "# ", []string{"#", "//", "/"}
	switch {
	case rules == dialectNASM:
		marker, markers = "; ", []string{";"}
	case strings.EqualFold(strings.TrimSpace(assembler), "clang"):
		markers = markers[:2] // it rejects a lone '/'
	}
	isBlank := func(line string) bool { return strings.TrimSpace(line) == "" }
	indentOf := func(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " \t"))] }
	uncomment := func(line string) (string, bool) {
		indent := indentOf(line)
		text := line[len(indent):]
		if rules != dialectNASM && (strings.HasPrefix(text, "/*") || preprocessorLine.MatchString(line)) {
			return line, false
		}
		for _, m := range markers {
			if rest, ok := strings.CutPrefix(text, m); ok {
				return indent + strings.TrimPrefix(rest, " "), true
			}
		}
		return line, false
	}

	toggled := lines[first-1 : last]
	comment := slices.ContainsFunc(toggled, func(line string) bool {
		_, ok := uncomment(line)
		return !ok && !isBlank(line)
	})
	for i, line := range toggled {
		switch {
		case isBlank(line):
		case comment:
			indent := indentOf(line)
			toggled[i] = indent + marker + line[len(indent):]
		default:
			toggled[i], _ = uncomment(line)
		}
	}
	return strings.Join(lines, "\n")
}
