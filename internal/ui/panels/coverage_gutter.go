package panels

import (
	"fmt"
	"image"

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
)

// CoverageGutter renders non-color checkmark ticks (✓) for lines executed during
// debugging. It also caches the visible paragraph geometry gvcode hands every
// gutter, which the end-of-line history inlays reuse to find line baselines.
type CoverageGutter struct {
	th            *uitheme.ResolvedTheme
	lines         map[int]bool // 1-based executed lines
	tutorialLines map[int]bool // 1-based tutorial highlight lines
	visible       []gutter.Paragraph
	viewport      image.Rectangle
}

var _ gutter.InteractiveGutter = (*CoverageGutter)(nil)

// NewCoverageGutter constructs a CoverageGutter styled from th.
func NewCoverageGutter(th *uitheme.ResolvedTheme) *CoverageGutter {
	return &CoverageGutter{th: th}
}

// SetTheme updates the resolved theme used to paint coverage ticks.
func (g *CoverageGutter) SetTheme(th *uitheme.ResolvedTheme) { g.th = th }

// SetLines replaces the 1-based executed line set for the displayed document.
func (g *CoverageGutter) SetLines(lines map[int]bool) { g.lines = lines }

// SetTutorialLines replaces the 1-based tutorial highlight line set for the
// displayed document.
func (g *CoverageGutter) SetTutorialLines(lines map[int]bool) { g.tutorialLines = lines }

// ID returns the unique gvcode gutter provider identifier.
func (g *CoverageGutter) ID() string { return "asm-coverage" }

// Priority places coverage ticks immediately next to the editor text (right of line numbers).
func (g *CoverageGutter) Priority() int { return 150 }

// Width reserves space for the ✓ coverage tick once there is something to mark.
func (g *CoverageGutter) Width(_ layout.Context, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	if len(g.lines) == 0 && len(g.tutorialLines) == 0 {
		return 0
	}
	return unit.Dp(10)
}

// HandleClick returns false because coverage ticks are informational.
func (g *CoverageGutter) HandleClick(_ int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	return false
}

// HandleHover reports whether the hovered 0-based editor line has executed.
func (g *CoverageGutter) HandleHover(line int) *gutter.HoverInfo {
	if line < 0 || !g.lines[line+1] {
		return nil
	}
	return &gutter.HoverInfo{Text: fmt.Sprintf("Executed line %d", line+1)}
}

// Layout caches visible paragraphs and draws a vector checkmark for executed lines.
func (g *CoverageGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	g.visible = append(g.visible[:0], ctx.Paragraphs...)
	g.viewport = ctx.Viewport

	w := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if g.th == nil || (len(g.lines) == 0 && len(g.tutorialLines) == 0) {
		return layout.Dimensions{Size: image.Pt(w, h)}
	}
	cx := float32(w) * 0.5
	s := float32(gtx.Dp(unit.Dp(3.2)))
	strokeW := max(float32(gtx.Dp(unit.Dp(1.4))), 1.4)
	col := g.th.Palette.Success
	barW := max(gtx.Dp(unit.Dp(3)), 2)
	accent := g.th.Palette.Accent

	for _, para := range ctx.Paragraphs {
		if g.tutorialLines[para.Index+1] {
			topY := para.StartY - ctx.Viewport.Min.Y - para.Ascent.Ceil()
			botY := para.EndY - ctx.Viewport.Min.Y + para.Descent.Ceil()
			if botY > topY {
				paint.FillShape(gtx.Ops, accent, clip.Rect(image.Rect(max(0, w-barW), topY, w, botY)).Op())
			}
		}
		if !g.lines[para.Index+1] {
			continue
		}
		ascent := float32(para.Ascent.Round())
		descent := float32(para.Descent.Round())
		baselineY := float32(para.StartY - ctx.Viewport.Min.Y)
		cy := baselineY - (ascent-descent)*0.45

		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(cx-s, cy))
		path.LineTo(f32.Pt(cx-s*0.2, cy+s*0.85))
		path.LineTo(f32.Pt(cx+s, cy-s*0.75))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: strokeW}.Op())
	}
	return layout.Dimensions{Size: image.Pt(w, h)}
}
