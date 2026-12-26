package tutorial

import (
	"strings"
	"unicode"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// Resolve locates a inside src (belonging to docID) as a 1-based line number.
// Precedence is Marker (inside a comment token, on a marker-word boundary),
// then Label (via lang.ExtractOutline advanced to the next instruction line),
// applying Offset to either, and finally Line clamped to src's line count.
// It returns (0, false) when none of Marker, Label, or Line resolves. assembler
// ("gas", "nasm" or "clang") decides what is a comment and a label in src.
func Resolve(a Anchor, docID, src, assembler string) (line int, ok bool) {
	if src == "" {
		return 0, false
	}
	lineCount := strings.Count(src, "\n") + 1
	if strings.HasSuffix(src, "\n") {
		lineCount--
	}
	if lineCount < 1 {
		lineCount = 1
	}

	if a.Marker != "" {
		if l, found := findMarkerLine(src, a.Marker, assembler); found {
			return clampLine(l+a.Offset, lineCount), true
		}
	}
	if a.Label != "" {
		if l, found := findLabelLine(docID, src, a.Label, assembler); found {
			return clampLine(l+a.Offset, lineCount), true
		}
	}
	if a.Line > 0 {
		return clampLine(a.Line, lineCount), true
	}
	return 0, false
}

func clampLine(line, maxLine int) int {
	return min(max(line, 1), maxLine)
}

func findMarkerLine(src, marker, assembler string) (int, bool) {
	tokens := lang.TokenizeX86(src, assembler)
	if len(tokens) == 0 {
		return 0, false
	}
	runes := []rune(src)
	markerRunes := []rune(marker)
	mLen := len(markerRunes)

	// Build rune-offset -> 1-based line lookup incrementally while scanning comment tokens.
	curRune := 0
	curLine := 1
	for _, tok := range tokens {
		for curRune < tok.Start && curRune < len(runes) {
			if runes[curRune] == '\n' {
				curLine++
			}
			curRune++
		}
		if tok.Kind != lang.TokenComment || tok.End > len(runes) {
			continue
		}
		seg := runes[tok.Start:tok.End]
		for i := 0; i+mLen <= len(seg); i++ {
			if !runesEqual(seg[i:i+mLen], markerRunes) {
				continue
			}
			// Require boundary after marker so "@round-1" never matches "@round-10".
			after := i + mLen
			if after < len(seg) && isMarkerRune(seg[after]) {
				continue
			}
			// A block comment can span lines.
			for _, r := range seg[:i] {
				if r == '\n' {
					curLine++
				}
			}
			return curLine, true
		}
	}
	return 0, false
}

func runesEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func isMarkerRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

func findLabelLine(docID, src, label, assembler string) (int, bool) {
	for _, sym := range lang.ExtractOutline(docID, src, assembler) {
		if (sym.Kind == lang.SymbolLabel || sym.Kind == lang.SymbolLocalLabel) && sym.Name == label {
			if insnLine, ok := lang.NextInstructionLine(src, sym.Line, assembler); ok {
				return insnLine, true
			}
			return sym.Line, true
		}
	}
	return 0, false
}

// resolveExplicit returns true when a marker or label resolves without
// falling back to a line number, used by the loader to verify authored anchors.
func resolveExplicit(a Anchor, docID, src, assembler string) (int, bool) {
	if a.Marker != "" {
		return findMarkerLine(src, a.Marker, assembler)
	}
	if a.Label != "" {
		return findLabelLine(docID, src, a.Label, assembler)
	}
	if a.Line > 0 {
		return Resolve(a, docID, src, assembler)
	}
	return 0, false
}
