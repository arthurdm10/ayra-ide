package panels

import (
	"strings"
	"unicode/utf8"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"

	"gioui.org/io/key"
	"gioui.org/layout"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

const diagDecorationSource = "asm-diagnostics"

// lineSpan returns the 0-based rune start offset and exclusive rune end offset
// (excluding the line's trailing '\n' / '\r') of 1-based line, clamped to
// [1, lineCount]. It also returns the total number of lines in text.
func lineSpan(text string, line int) (start, end, lineCount int) {
	lines := strings.Split(text, "\n")
	lineCount = len(lines)
	target := min(max(line, 1), lineCount) - 1

	offset := 0
	for i := range target {
		offset += utf8.RuneCountInString(lines[i]) + 1
	}
	body := strings.TrimSuffix(lines[target], "\r")
	return offset, offset + utf8.RuneCountInString(body), lineCount
}

// lineColOffset returns the 0-based rune offset corresponding to 1-based line
// and col inside text. Line is clamped to [1, lineCount] and col to the line's
// length. When col <= 0, the offset points at the first non-blank rune of the
// line (falling back to the line start if the line is all blanks).
func lineColOffset(text string, line, col int) int {
	start, end, _ := lineSpan(text, line)
	if col > 0 {
		return min(start+col-1, end)
	}
	lines := strings.Split(text, "\n")
	target := min(max(line, 1), len(lines)) - 1
	body := strings.TrimSuffix(lines[target], "\r")
	trimmed := strings.TrimLeft(body, " \t")
	if trimmed == "" {
		return start
	}
	lead := utf8.RuneCountInString(body) - utf8.RuneCountInString(trimmed)
	return start + lead
}

// diagRowIndex maps Console log indices to diagnostic indices. It scans
// snap.Logs backwards so each diagnostic claims only its latest matching row,
// ensuring repeated identical builds never lay out the same Clickable twice in
// one frame.
func diagRowIndex(snap app.StateSnapshot) map[int]int {
	if len(snap.Diagnostics) == 0 || len(snap.Logs) == 0 {
		return nil
	}
	byRow := make(map[string][]int, len(snap.Diagnostics))
	for di, d := range snap.Diagnostics {
		if d.Row != "" {
			byRow[d.Row] = append(byRow[d.Row], di)
		}
	}
	out := make(map[int]int, len(snap.Diagnostics))
	for li := len(snap.Logs) - 1; li >= 0; li-- {
		queue := byRow[snap.Logs[li]]
		if len(queue) == 0 {
			continue
		}
		di := queue[len(queue)-1]
		if len(queue) == 1 {
			delete(byRow, snap.Logs[li])
		} else {
			byRow[snap.Logs[li]] = queue[:len(queue)-1]
		}
		out[li] = di
		if len(byRow) == 0 {
			break
		}
	}
	return out
}

// diagnosticDecorations converts diagnostics belonging to docID into gvcode
// squiggle underlines spanning from the diagnostic's column (or first
// non-blank rune) to the end of its line. Diagnostics past the end of text or
// starting at/after the line end (such as empty lines) are skipped without
// panicking.
func diagnosticDecorations(text string, diags []app.Diagnostic, docID string, p config.Palette) []decoration.Decoration {
	if docID == "" || len(diags) == 0 {
		return nil
	}
	var out []decoration.Decoration
	for _, d := range diags {
		if d.DocID != docID || d.Line < 1 {
			continue
		}
		_, end, lineCount := lineSpan(text, d.Line)
		if d.Line > lineCount {
			continue
		}
		start := lineColOffset(text, d.Line, d.Col)
		if start >= end {
			continue
		}
		col := p.Danger
		if d.Severity == toolchain.SeverityWarning {
			col = p.Warning
		}
		out = append(out, decoration.Decoration{
			Source:   diagDecorationSource,
			Start:    start,
			End:      end,
			Squiggle: &decoration.Squiggle{Color: gvcolor.MakeColor(col)},
		})
	}
	return out
}

// applyReveal moves the editor caret and keyboard focus once per Reveal.Seq
// when the reveal targets the currently loaded document.
func (s *Shell) applyReveal(gtx layout.Context, snap app.StateSnapshot) {
	if snap.Reveal.Seq == 0 || snap.Reveal.Seq == s.revealSeq || snap.Reveal.DocID != s.loadedTabID {
		return
	}
	off := lineColOffset(s.editor.Text(), snap.Reveal.Line, snap.Reveal.Col)
	s.editor.SetCaret(off, off)
	gtx.Execute(key.FocusCmd{Tag: s.editor})
	s.revealSeq = snap.Reveal.Seq
}
