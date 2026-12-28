package panels

import (
	"image"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/textview"
)

// foldGutter draws an arrow beside each line that starts a foldable region: down
// when the region is open and right when it is folded. A click asks for the
// other state.
type foldGutter struct {
	th      *uitheme.ResolvedTheme
	regions []lang.FoldRegion    // by first line, one per line
	folds   []textview.FoldRange // by first line
	clicked int                  // 1-based line of a click not handled yet, or 0
}

var _ gutter.InteractiveGutter = (*foldGutter)(nil)

func newFoldGutter(th *uitheme.ResolvedTheme) *foldGutter { return &foldGutter{th: th} }

// ID returns the unique gvcode gutter provider identifier.
func (g *foldGutter) ID() string { return "asm-folds" }

// Priority places the arrows between the line numbers and the coverage ticks.
func (g *foldGutter) Priority() int { return 120 }

// Width reserves space for the arrow; the Gio metric applies the UI scale.
func (g *foldGutter) Width(layout.Context, *text.Shaper, text.Parameters, int) unit.Dp {
	return unit.Dp(14)
}

// HandleClick notes a click on an arrow for applyFoldClicks.
func (g *foldGutter) HandleClick(line int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	if _, ok := g.regionFrom(line + 1); !ok {
		return false
	}
	g.clicked = line + 1
	return true
}

// HandleHover returns nil: the arrow says all there is.
func (g *foldGutter) HandleHover(int) *gutter.HoverInfo { return nil }

// regionFrom returns the region that starts on the 1-based line.
func (g *foldGutter) regionFrom(line int) (lang.FoldRegion, bool) {
	i, ok := slices.BinarySearchFunc(g.regions, line, func(r lang.FoldRegion, line int) int { return r.Line - line })
	if !ok {
		return lang.FoldRegion{}, false
	}
	return g.regions[i], true
}

// foldFrom returns the closed fold below the 1-based line.
func (g *foldGutter) foldFrom(line int) (textview.FoldRange, bool) {
	// The first hidden line counted from 0 is the line before it counted from 1.
	i, ok := slices.BinarySearchFunc(g.folds, line, func(f textview.FoldRange, line int) int { return f.First - line })
	if !ok {
		return textview.FoldRange{}, false
	}
	return g.folds[i], true
}

// Layout draws the arrows of the visible lines.
func (g *foldGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	size := gtx.Constraints.Max
	r := float32(gtx.Dp(unit.Dp(3.5)))
	cx := float32(size.X) * 0.5
	for _, para := range ctx.Paragraphs {
		if _, ok := g.regionFrom(para.Index + 1); !ok {
			continue
		}
		ascent, descent := float32(para.Ascent.Round()), float32(para.Descent.Round())
		cy := float32(para.StartY-ctx.Viewport.Min.Y) - (ascent-descent)*0.45
		_, folded := g.foldFrom(para.Index + 1)

		var path clip.Path
		path.Begin(gtx.Ops)
		if folded {
			path.MoveTo(f32.Pt(cx-r*0.6, cy-r))
			path.LineTo(f32.Pt(cx+r*0.8, cy))
			path.LineTo(f32.Pt(cx-r*0.6, cy+r))
		} else {
			path.MoveTo(f32.Pt(cx-r, cy-r*0.6))
			path.LineTo(f32.Pt(cx+r, cy-r*0.6))
			path.LineTo(f32.Pt(cx, cy+r*0.8))
		}
		path.Close()
		paint.FillShape(gtx.Ops, g.th.Palette.TextMuted, clip.Outline{Path: path.End()}.Op())
	}
	return layout.Dimensions{Size: image.Pt(size.X, size.Y)}
}
