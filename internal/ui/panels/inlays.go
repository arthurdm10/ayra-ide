package panels

import (
	"image"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode/gutter"
)

// inlayGeom is the editor-relative geometry placeInlays works in, in pixels.
type inlayGeom struct {
	minY    int                 // viewport top: paragraph Y values are document-relative
	gutterW int                 // text starts this far right of the editor origin
	gap     int                 // space between the end of the line and its inlay
	minRoom int                 // an inlay needs at least this much width left of its anchor
	size    image.Point         // visible editor size; everything outside is clipped
	taken   func(line1 int) int // width something else takes after the line; may be nil
	// over moves an inlay with too little room at x onto the line's comment. It
	// may be nil, and reports whether it did.
	over func(para gutter.Paragraph, text string, x int) (int, bool)
}

// inlayPlacement is one history inlay's top-left position.
type inlayPlacement struct {
	line1 int
	pos   image.Point
	text  string
	over  bool // it covers the comment of its line
}

// placeInlays decides where each visible line's end-of-line inlay is drawn.
// runeX maps a rune offset to its X in text-view coordinates (gvcode's
// TextView.RuneCoords). The trailing line break is excluded from the anchor so
// it is the last glyph, not the start of the next line. Lines outside the
// viewport or without room to the right are skipped rather than clipped
// mid-word. runeAt reads single runes so a frame never copies the document.
func placeInlays(paras []gutter.Paragraph, runeAt func(off int) (rune, bool), inlays map[int]string, runeX func(rune int) int, g inlayGeom) []inlayPlacement {
	var out []inlayPlacement
	for _, para := range paras {
		line1 := para.Index + 1
		text := strings.TrimSpace(inlays[line1])
		if text == "" {
			continue
		}
		endRune := para.RuneOff + para.Runes
		for endRune > para.RuneOff {
			r, ok := runeAt(endRune - 1)
			if ok && r != '\n' && r != '\r' {
				break
			}
			endRune--
		}
		x := runeX(endRune) + g.gutterW + g.gap
		if g.taken != nil {
			x += g.taken(line1)
		}
		y := para.StartY - g.minY - para.Ascent.Ceil()
		over := false
		if g.over != nil {
			x, over = g.over(para, text, x)
		}
		if g.size.X-x < g.minRoom || y < -para.Ascent.Ceil() || y > g.size.Y {
			continue
		}
		out = append(out, inlayPlacement{line1: line1, pos: image.Pt(x, y), text: text, over: over})
	}
	return out
}

// inlayLabel returns the one-line label of an inlay. Without room for all of it,
// it ends with "…" after a whole entry: a value cut short reads as another one.
func inlayLabel(th *uitheme.ResolvedTheme, entries string) material.LabelStyle {
	l := th.Label(config.SectionEditor, font.Normal, entries)
	l.MaxLines = 1
	l.WrapPolicy = text.WrapWords
	return l
}

// inlayWidth returns the width of text as an inlay.
func (s *Shell) inlayWidth(gtx layout.Context, text string) int {
	gtx = gtx.Disabled()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	defer op.Record(gtx.Ops).Stop()
	return inlayLabel(s.th, text).Layout(gtx).Size.X
}

// firstEntry returns the arrow and first entry of an inlay's text.
func firstEntry(text string) string {
	arrow, rest, _ := strings.Cut(text, " ")
	entry, more, _ := strings.Cut(rest, " ")
	if more == "" {
		return text
	}
	return text[:len(arrow)+1+len(entry)] + "…"
}

// overComment returns where the inlay of the current line goes when it does not
// fit after the line at x: at the right edge, over the end of the line's comment.
// The code stays uncovered.
func (s *Shell) overComment(gtx layout.Context, para gutter.Paragraph, text string, x, right int) (int, bool) {
	w := s.inlayWidth(gtx, text)
	if x+w <= right {
		return x, false
	}
	tv := s.editor.TextView()
	var line strings.Builder
	for i := range para.Runes {
		r, err := tv.ReadRuneAt(para.RuneOff + i)
		if err != nil {
			break
		}
		line.WriteRune(r)
		if (r == '#' || r == ';' || r == '/' || r == '*') && lang.InComment(line.String(), string(s.syntaxAsm)) {
			start := s.editor.GutterWidth() + int(tv.RuneCoords(para.RuneOff+i).X)
			return max(start, right-w), true
		}
	}
	return x, false
}

// changedValues reports whether the stop on show changed a register other than
// RIP, or a flag.
func changedValues(snap *debug.Snapshot) bool {
	return slices.ContainsFunc(snap.Registers, func(r debug.RegisterEntry) bool { return r.Changed && r.Name != "RIP" }) ||
		slices.ContainsFunc(snap.Flags, func(f debug.FlagEntry) bool { return f.Changed })
}

// paintHistoryInlays draws end-of-line register/flag delta annotations over
// the visible editor paragraphs. gvcode has no inlay decoration, so it
// anchors them with the exported TextView.RuneCoords and the paragraph
// geometry CoverageGutter caches during the editor's own layout (the
// docs/tech-debt.md gvcode note). It runs right after Editor.Layout, in the
// editor's coordinate space; editorSize is that layout's size.
func (s *Shell) paintHistoryInlays(gtx layout.Context, snap app.StateSnapshot, editorSize image.Point) {
	if !snap.ShowInlays || len(snap.HistoryInlays) == 0 || s.covGutter == nil || len(s.covGutter.visible) == 0 {
		return
	}
	gutterW := s.editor.GutterWidth()
	tv := s.editor.TextView()
	if tv == nil || editorSize.X <= gutterW || editorSize.Y <= 0 {
		return
	}
	// A stop that changed nothing leaves the note of an earlier pass on its line.
	fresh := changedValues(&snap.Debug)
	places := placeInlays(s.covGutter.visible, func(i int) (rune, bool) { r, err := tv.ReadRuneAt(i); return r, err == nil }, snap.HistoryInlays,
		func(r int) int { return int(tv.RuneCoords(r).X) },
		inlayGeom{
			minY:    s.covGutter.viewport.Min.Y,
			gutterW: gutterW,
			gap:     gtx.Dp(unit.Dp(16)),
			minRoom: gtx.Dp(unit.Dp(24)),
			size:    editorSize,
			taken:   s.foldLabelWidth,
			over: func(para gutter.Paragraph, text string, x int) (int, bool) {
				if para.Index+1 != snap.ActiveLine || !fresh {
					return x, false
				}
				return s.overComment(gtx, para, text, x, editorSize.X-gtx.Dp(unit.Dp(4)))
			},
		})
	if len(places) == 0 {
		return
	}
	defer clip.Rect(image.Rect(gutterW, 0, editorSize.X, editorSize.Y)).Push(gtx.Ops).Pop()

	p := s.th.Palette
	for _, pl := range places {
		col := p.TextMuted
		if pl.line1 == snap.ActiveLine && fresh {
			col = p.RegChanged
		}
		lblGtx := gtx
		lblGtx.Constraints = layout.Constraints{Max: image.Pt(editorSize.X-pl.pos.X-gtx.Dp(unit.Dp(4)), editorSize.Y-max(0, pl.pos.Y))}
		if s.inlayWidth(gtx, firstEntry(pl.text)) > lblGtx.Constraints.Max.X {
			continue // it would be an arrow without a value
		}
		l := inlayLabel(s.th, pl.text)
		l.Color = col
		m := op.Record(gtx.Ops)
		dims := l.Layout(lblGtx)
		label := m.Stop()
		stack := op.Offset(pl.pos).Push(gtx.Ops)
		if pl.over {
			pad := gtx.Dp(unit.Dp(4))
			paint.FillShape(gtx.Ops, p.PanelBg, clip.UniformRRect(image.Rect(-pad, 0, dims.Size.X+pad, dims.Size.Y), pad).Op(gtx.Ops))
		}
		label.Add(gtx.Ops)
		stack.Pop()
	}
}
