// Package panels implements the modular Gio UI views for ASM-IDE: the main
// shell layout, breakpoint/RIP editor gutter, register/RFLAGS/stack inspector,
// console output, and live settings modal.
//
// All colors and typography are resolved strictly from ResolvedTheme and
// per-section config.FontSection entries without hardcoded visual constants.
package panels

import (
	"fmt"
	"image"

	"asm-ide/internal/app"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/gutter"
)

// BreakpointGutter renders clickable breakpoint circles and the active RIP
// execution indicator in the editor gutter, and highlights the active debug
// line across the editor width. It implements gutter.InteractiveGutter and
// gutter.LineHighlighter.
type BreakpointGutter struct {
	ctrl       *app.Controller
	th         *uitheme.ResolvedTheme
	activeLine int    // 1-based active debug line (0 = none)
	tabID      string // tab the editor holds; breakpoints belong to it
}

var (
	_ gutter.InteractiveGutter = (*BreakpointGutter)(nil)
	_ gutter.LineHighlighter   = (*BreakpointGutter)(nil)
)

// NewBreakpointGutter constructs a BreakpointGutter wired to ctrl for
// breakpoint persistence and styled from th.
func NewBreakpointGutter(ctrl *app.Controller, th *uitheme.ResolvedTheme) *BreakpointGutter {
	return &BreakpointGutter{
		ctrl: ctrl,
		th:   th,
	}
}

// SetTheme updates the resolved theme used to render gutter markers and active
// RIP line highlights.
func (g *BreakpointGutter) SetTheme(th *uitheme.ResolvedTheme) {
	g.th = th
}

// SetActiveLine updates the 1-based source line currently paused in the
// debugger. Passing 0 or a negative value clears the active RIP indicator.
func (g *BreakpointGutter) SetActiveLine(line1 int) {
	if line1 < 0 {
		line1 = 0
	}
	g.activeLine = line1
}

// SetTabID binds the gutter to tab id, the tab whose text the editor holds.
// Clicks toggle breakpoints there even if a debugger stop has already
// switched the active tab.
func (g *BreakpointGutter) SetTabID(id string) {
	g.tabID = id
}

// ID returns the unique gvcode gutter provider identifier.
func (g *BreakpointGutter) ID() string { return "asm-breakpoints" }

// Priority places the breakpoint gutter to the left of line numbers.
func (g *BreakpointGutter) Priority() int { return 200 }

// Width returns the horizontal width reserved for breakpoint and RIP markers,
// scaled by the active UI scale.
func (g *BreakpointGutter) Width(_ layout.Context, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(18 * g.scale())
}

// HandleClick toggles the breakpoint on the clicked 0-based editor line via
// the headless controller.
func (g *BreakpointGutter) HandleClick(line int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	if line < 0 || g.ctrl == nil {
		return false
	}
	g.ctrl.ToggleBreakpoint(g.tabID, line)
	return true
}

// HandleHover returns tooltip text describing the active RIP or breakpoint on
// the hovered 0-based editor line, or nil if no marker is present.
func (g *BreakpointGutter) HandleHover(line int) *gutter.HoverInfo {
	if line < 0 {
		return nil
	}
	if g.activeLine > 0 && line == g.activeLine-1 {
		return &gutter.HoverInfo{Text: fmt.Sprintf("Active RIP (line %d)", line+1)}
	}
	if g.ctrl != nil && g.ctrl.HasBreakpoint(g.tabID, line) {
		return &gutter.HoverInfo{Text: fmt.Sprintf("Breakpoint on line %d (click to remove)", line+1)}
	}
	return nil
}

// HighlightedLines returns the full-width background highlight for the active
// debug line using Palette.ActiveRIPBg, or nil when no line is active.
func (g *BreakpointGutter) HighlightedLines() []gutter.LineHighlight {
	if g.activeLine <= 0 || g.th == nil {
		return nil
	}
	return []gutter.LineHighlight{
		{
			Line:  g.activeLine - 1,
			Color: gvcolor.MakeColor(g.th.Palette.ActiveRIPBg),
		},
	}
}

// Layout draws breakpoint circles and the active RIP arrow aligned vertically
// to each visible paragraph baseline.
func (g *BreakpointGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if g.th == nil {
		return layout.Dimensions{Size: image.Pt(w, h)}
	}

	cx := float32(w) * 0.5
	scale := g.scale()
	p := g.th.Palette

	for _, para := range ctx.Paragraphs {
		ascent := float32(para.Ascent.Round())
		descent := float32(para.Descent.Round())
		baselineY := float32(para.StartY - ctx.Viewport.Min.Y)
		cy := baselineY - (ascent-descent)*0.45

		isBP := g.ctrl != nil && g.ctrl.HasBreakpoint(g.tabID, para.Index)
		isActive := g.activeLine > 0 && para.Index == g.activeLine-1

		if isBP {
			r := float32(gtx.Dp(unit.Dp(4.5 * scale)))
			rect := image.Rect(int(cx-r), int(cy-r), int(cx+r), int(cy+r))
			paint.FillShape(gtx.Ops, p.BreakpointDot, clip.Ellipse(rect).Op(gtx.Ops))
		}

		if isActive {
			s := float32(gtx.Dp(unit.Dp(5 * scale)))
			var path clip.Path
			path.Begin(gtx.Ops)
			path.MoveTo(f32.Pt(cx-s*0.7, cy-s))
			path.LineTo(f32.Pt(cx+s, cy))
			path.LineTo(f32.Pt(cx-s*0.7, cy+s))
			path.Close()
			paint.FillShape(gtx.Ops, p.Warning, clip.Outline{Path: path.End()}.Op())
		}
	}

	return layout.Dimensions{Size: image.Pt(w, h)}
}

func (g *BreakpointGutter) scale() float32 {
	if g.th != nil && g.th.UIScale > 0 {
		return g.th.UIScale
	}
	return 1.0
}
