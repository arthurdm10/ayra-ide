package lang

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SearchOptions configures literal or regular-expression text matching.
type SearchOptions struct {
	CaseSensitive bool
	WholeWord     bool
	Regex         bool
}

// TextMatch is one non-overlapping match with 0-based half-open rune offsets
// and 1-based line/column positions.
type TextMatch struct {
	Start    int    // 0-based rune start (matches gvcode.TextRange.Start)
	End      int    // 0-based rune end (matches gvcode.TextRange.End)
	Line     int    // 1-based
	Col      int    // 1-based
	LineText string // trimmed line snippet
}

// FileMatch pairs a TextMatch with its document identifier and display path.
type FileMatch struct {
	DocID   string
	RelPath string
	Match   TextMatch
}

// FindMatches finds all non-overlapping matches of query in src using exact
// UTF-8 rune offsets. An empty query returns nil, nil. Invalid regular
// expressions return an error when opts.Regex is true.
func FindMatches(src, query string, opts SearchOptions) ([]TextMatch, error) {
	if query == "" || src == "" {
		return nil, nil
	}

	var pattern string
	if opts.Regex {
		pattern = "(?m)" + query
	} else {
		pattern = regexp.QuoteMeta(query)
	}
	if !opts.CaseSensitive {
		pattern = "(?i)" + pattern
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid search pattern: %w", err)
	}

	// Single pass builds line slice bounds and running byte→rune mapping.
	lineStarts := []int{0}
	for i := range len(src) {
		if src[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}

	var (
		matches     []TextMatch
		searchFrom  int
		cursorByte  int
		cursorRune  int
		cursorLine  int // 0-based line index
		cursorCol0  int // 0-based rune col within current line
	)

	advanceTo := func(targetByte int) {
		for cursorByte < targetByte {
			r, size := utf8.DecodeRuneInString(src[cursorByte:])
			cursorByte += size
			cursorRune++
			if r == '\n' {
				cursorLine++
				cursorCol0 = 0
			} else {
				cursorCol0++
			}
		}
	}

	for searchFrom <= len(src) {
		loc := re.FindStringIndex(src[searchFrom:])
		if loc == nil {
			break
		}
		bStart := searchFrom + loc[0]
		bEnd := searchFrom + loc[1]

		// Prevent infinite loops on zero-width regex matches (e.g. `^`).
		if bStart == bEnd {
			if bStart >= len(src) {
				break
			}
			_, size := utf8.DecodeRuneInString(src[bStart:])
			searchFrom = bStart + size
			continue
		}

		if opts.WholeWord && !isWholeWordBoundary(src, bStart, bEnd) {
			_, size := utf8.DecodeRuneInString(src[bStart:])
			searchFrom = bStart + size
			continue
		}

		advanceTo(bStart)
		rStart := cursorRune
		line1 := cursorLine + 1
		col1 := cursorCol0 + 1
		advanceTo(bEnd)
		rEnd := cursorRune

		lineText := lineAtIndex(src, lineStarts, line1-1)
		matches = append(matches, TextMatch{
			Start:    rStart,
			End:      rEnd,
			Line:     line1,
			Col:      col1,
			LineText: strings.TrimSpace(lineText),
		})
		searchFrom = bEnd
	}

	return matches, nil
}

func isWholeWordBoundary(src string, bStart, bEnd int) bool {
	if bStart > 0 {
		r, _ := utf8.DecodeLastRuneInString(src[:bStart])
		if isWordRune(r) {
			return false
		}
	}
	if bEnd < len(src) {
		r, _ := utf8.DecodeRuneInString(src[bEnd:])
		if isWordRune(r) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func lineAtIndex(src string, lineStarts []int, idx int) string {
	if idx < 0 || idx >= len(lineStarts) {
		return ""
	}
	start := lineStarts[idx]
	end := len(src)
	if idx+1 < len(lineStarts) {
		end = lineStarts[idx+1] - 1
	}
	if end < start {
		end = start
	}
	return src[start:end]
}
