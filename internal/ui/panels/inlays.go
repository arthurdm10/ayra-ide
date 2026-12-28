package panels

import (
	"image"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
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
}

// inlayPlacement is one history inlay's top-left position.
type inlayPlacement struct {
	line1 int
	pos   image.Point
	text  string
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
		if g.size.X-x < g.minRoom || y < -para.Ascent.Ceil() || y > g.size.Y {
			continue
		}
		out = append(out, inlayPlacement{line1: line1, pos: image.Pt(x, y), text: text})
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
	places := placeInlays(s.covGutter.visible, func(i int) (rune, bool) { r, err := tv.ReadRuneAt(i); return r, err == nil }, snap.HistoryInlays,
		func(r int) int { return int(tv.RuneCoords(r).X) },
		inlayGeom{
			minY:    s.covGutter.viewport.Min.Y,
			gutterW: gutterW,
			gap:     gtx.Dp(unit.Dp(16)),
			minRoom: gtx.Dp(unit.Dp(24)),
			size:    editorSize,
			taken:   s.foldLabelWidth,
		})
	if len(places) == 0 {
		return
	}
	defer clip.Rect(image.Rect(gutterW, 0, editorSize.X, editorSize.Y)).Push(gtx.Ops).Pop()

	p := s.th.Palette
	for _, pl := range places {
		col := p.TextMuted
		if pl.line1 == snap.ActiveLine {
			col = p.RegChanged
		}
		lblGtx := gtx
		lblGtx.Constraints = layout.Constraints{Max: image.Pt(editorSize.X-pl.pos.X-gtx.Dp(unit.Dp(4)), editorSize.Y-max(0, pl.pos.Y))}
		l := inlayLabel(s.th, pl.text)
		l.Color = col
		stack := op.Offset(pl.pos).Push(gtx.Ops)
		l.Layout(lblGtx)
		stack.Pop()
	}
}
