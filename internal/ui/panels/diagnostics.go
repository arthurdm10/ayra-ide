package panels

import (
	"strings"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/io/key"
	"gioui.org/layout"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

const diagDecorationSource = "asm-diagnostics"

// lineStarts returns the 0-based rune start offset of each line in lines.
func lineStarts(lines []string) []int {
	starts := make([]int, len(lines))
	offset := 0
	for i, ln := range lines {
		starts[i] = offset
		offset += utf8.RuneCountInString(ln) + 1
	}
	return starts
}

// lineColInLine resolves a 1-based col (or first non-blank rune when col <= 0)
// within body starting at rune offset lineStart, returning the start and
// exclusive end rune offsets (excluding any trailing '\r').
func lineColInLine(body string, lineStart, col int) (start, end int) {
	body = strings.TrimSuffix(body, "\r")
	end = lineStart + utf8.RuneCountInString(body)
	if col > 0 {
		return min(lineStart+col-1, end), end
	}
	trimmed := strings.TrimLeft(body, " \t")
	if trimmed == "" {
		return lineStart, end
	}
	lead := utf8.RuneCountInString(body) - utf8.RuneCountInString(trimmed)
	return lineStart + lead, end
}

// lineColOffset returns the 0-based rune offset corresponding to 1-based line
// and col inside text. Line is clamped to [1, lineCount] and col to the line's
// length. When col <= 0, the offset points at the first non-blank rune of the
// line (falling back to the line start if the line is all blanks).
func lineColOffset(text string, line, col int) int {
	lines := strings.Split(text, "\n")
	target := min(max(line, 1), len(lines)) - 1
	offset := 0
	for i := range target {
		offset += utf8.RuneCountInString(lines[i]) + 1
	}
	start, _ := lineColInLine(lines[target], offset, col)
	return start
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
	lines := strings.Split(text, "\n")
	starts := lineStarts(lines)
	var out []decoration.Decoration
	for _, d := range diags {
		if d.DocID != docID || d.Line < 1 || d.Line > len(lines) {
			continue
		}
		idx := d.Line - 1
		start, end := lineColInLine(lines[idx], starts[idx], d.Col)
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
// when the reveal targets the currently loaded document. Line 0 only focuses
// the editor, leaving the caret where it is.
func (s *Shell) applyReveal(gtx layout.Context, snap app.StateSnapshot) {
	if snap.Reveal.Seq == 0 || snap.Reveal.Seq == s.revealSeq || snap.Reveal.DocID != s.loadedTabID {
		return
	}
	if snap.Reveal.Line > 0 {
		off := lineColOffset(s.editor.Text(), snap.Reveal.Line, snap.Reveal.Col)
		s.editor.SetCaret(off, off)
	}
	gtx.Execute(key.FocusCmd{Tag: s.editor})
	s.revealSeq = snap.Reveal.Seq
}
