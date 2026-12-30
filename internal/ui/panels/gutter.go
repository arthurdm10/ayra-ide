// Package panels implements the modular Gio UI views for Ayra IDE: the main
// shell layout, editor and its gutters, Explorer with the Learn tab, debug
// inspector, disassembly and control-flow graph, console, command palette,
// dialogs, and live settings with theme import. It draws the snapshots that
// internal/app publishes and passes the user's actions to it.
//
// All colors and typography are resolved strictly from ResolvedTheme and
// per-section config.FontSection entries, except the dimming behind dialogs.
package panels

import (
	"fmt"
	"image"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/event"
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
// line across the editor width. A hollow ring on the caret line and on the line
// under the pointer shows where a breakpoint would go. It implements gutter.InteractiveGutter and
// gutter.LineHighlighter.
type BreakpointGutter struct {
	ctrl       *app.Controller
	th         *uitheme.ResolvedTheme
	activeLine int                           // 1-based active debug line (0 = none)
	tabID      string                        // tab the editor holds; breakpoints belong to it
	onEdit     func(tabID string, line0 int) // opens the breakpoint dialog; nil disables Ctrl+click
	hovered    bool                          // the pointer is where a click toggles a breakpoint
	hoverY     float32                       // the pointer's place in the visible gutter; its line changes on scrolling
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

// SetEditHandler sets the function Ctrl+click calls to edit the breakpoint on
// a line instead of toggling it.
func (g *BreakpointGutter) SetEditHandler(fn func(tabID string, line0 int)) {
	g.onEdit = fn
}

// ID returns the unique gvcode gutter provider identifier.
func (g *BreakpointGutter) ID() string { return "asm-breakpoints" }

// Priority places the breakpoint gutter to the left of line numbers.
func (g *BreakpointGutter) Priority() int { return 200 }

// Width returns the horizontal width reserved for breakpoint and RIP markers;
// the Gio metric applies the UI scale.
func (g *BreakpointGutter) Width(_ layout.Context, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(18)
}

// HandleClick toggles the breakpoint on the clicked 0-based editor line via
// the headless controller. Ctrl+click opens the breakpoint dialog instead.
func (g *BreakpointGutter) HandleClick(line int, _ pointer.Source, _ int, mods key.Modifiers) bool {
	if line < 0 || g.ctrl == nil {
		return false
	}
	if mods.Contain(key.ModCtrl) && g.onEdit != nil {
		if g.tabID != "" {
			g.onEdit(g.tabID, line)
		}
		return true
	}
	g.ctrl.ToggleBreakpoint(g.tabID, line)
	return true
}

// HandleHover returns tooltip text describing the active RIP and breakpoint on
// the hovered 0-based editor line, or nil if no marker is present.
func (g *BreakpointGutter) HandleHover(line int) *gutter.HoverInfo {
	if line < 0 {
		return nil
	}
	var parts []string
	if g.activeLine > 0 && line == g.activeLine-1 {
		parts = append(parts, fmt.Sprintf("Active RIP (line %d)", line+1))
	}
	if g.ctrl != nil {
		if opts, ok := g.ctrl.BreakpointAt(g.tabID, line); ok {
			parts = append(parts, breakpointHover(opts))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return &gutter.HoverInfo{Text: strings.Join(parts, "\n")}
}

// breakpointHover describes a breakpoint's options in one line.
func breakpointHover(o app.BreakpointOptions) string {
	s := "Breakpoint"
	if o.Disabled {
		s += " (disabled)"
	}
	if o.Condition != "" {
		s += " · if " + o.Condition
	}
	if o.IgnoreCount > 0 {
		s += fmt.Sprintf(" · skip %d", o.IgnoreCount)
	}
	if o.LogMessage != "" {
		s += " · log: " + o.LogMessage
	}
	return s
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
			Color: gvcolor.MakeColor(config.ThinTint(g.th.Palette.ActiveRIPBg, g.th.Palette.EditorBg)),
		},
	}
}

// addClickArea marks the column that gtx is constrained to as one where a click
// toggles a breakpoint: a hand cursor, and the ring on the line under the
// pointer. Clicks still reach the gutter manager, whose area is around it.
func (g *BreakpointGutter) addClickArea(gtx layout.Context) {
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	pointer.CursorPointer.Add(gtx.Ops)
	event.Op(gtx.Ops, g)
}

func (g *BreakpointGutter) updateHover(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: g, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel})
		if !ok {
			return
		}
		if e, ok := ev.(pointer.Event); ok {
			g.hovered = e.Kind == pointer.Enter || e.Kind == pointer.Move
			g.hoverY = e.Position.Y
		}
	}
}

// hoveredLine returns the 0-based line under the pointer, or -1.
func (g *BreakpointGutter) hoveredLine(ctx gutter.GutterContext) int {
	if !g.hovered {
		return -1
	}
	return lineAt(ctx, g.hoverY)
}

// lineAt returns the 0-based line at pos in the visible gutter, or -1. It splits
// the space between lines as gvcode does for clicks, so that a click lands on the
// line with the ring.
func lineAt(ctx gutter.GutterContext, pos float32) int {
	y := int(pos) + ctx.Viewport.Min.Y
	for _, para := range ctx.Paragraphs {
		ascent, descent := para.Ascent.Ceil(), para.Descent.Ceil()
		leading := max(ctx.LineHeight.Ceil()-ascent-descent, 0)
		if y <= para.EndY+descent+leading-leading/2 {
			if y < para.StartY-ascent-leading/2 {
				return -1
			}
			return para.Index
		}
	}
	return -1
}

// markerCenters returns where the breakpoint marker and the RIP arrow go in a
// gutter of the given width: centered, or side by side on a line with both, where
// one drawn over the other would hide it.
func markerCenters(width float32, both bool) (bp, rip float32) {
	if both {
		return width * 0.25, width * 0.75
	}
	return width * 0.5, width * 0.5
}

// Layout draws breakpoint circles, the rings where one can be added and the
// active RIP arrow aligned vertically to each visible paragraph baseline.
func (g *BreakpointGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if g.th == nil {
		return layout.Dimensions{Size: image.Pt(w, h)}
	}

	p := g.th.Palette
	g.updateHover(gtx)
	g.addClickArea(gtx)
	hoveredLine := g.hoveredLine(ctx)

	for _, para := range ctx.Paragraphs {
		ascent := float32(para.Ascent.Round())
		descent := float32(para.Descent.Round())
		baselineY := float32(para.StartY - ctx.Viewport.Min.Y)
		cy := baselineY - (ascent-descent)*0.45

		var bpOpts app.BreakpointOptions
		isBP := false
		if g.ctrl != nil {
			bpOpts, isBP = g.ctrl.BreakpointAt(g.tabID, para.Index)
		}
		isActive := g.activeLine > 0 && para.Index == g.activeLine-1
		canAdd := !isBP && g.tabID != "" && (para.Index == ctx.CurrentLine || para.Index == hoveredLine)
		both := (isBP || canAdd) && isActive
		bpX, ripX := markerCenters(float32(w), both)
		diamondR, dotR, arrowR := unit.Dp(5), unit.Dp(4.5), unit.Dp(5)
		if both {
			diamondR, dotR, arrowR = 4, 4, 4
		}

		switch {
		case isBP && bpOpts.Disabled:
			// A diamond (◆) in the dot's color: the shape, not the color, says disabled.
			r := float32(gtx.Dp(diamondR))
			var path clip.Path
			path.Begin(gtx.Ops)
			path.MoveTo(f32.Pt(bpX, cy-r))
			path.LineTo(f32.Pt(bpX+r, cy))
			path.LineTo(f32.Pt(bpX, cy+r))
			path.LineTo(f32.Pt(bpX-r, cy))
			path.Close()
			paint.FillShape(gtx.Ops, p.BreakpointDot, clip.Outline{Path: path.End()}.Op())
		case isBP:
			r := float32(gtx.Dp(dotR))
			rect := image.Rect(int(bpX-r), int(cy-r), int(bpX+r), int(cy+r))
			paint.FillShape(gtx.Ops, p.BreakpointDot, clip.Ellipse(rect).Op(gtx.Ops))
		case canAdd:
			// Hollow, so that the shape, not the color, says there is no breakpoint yet.
			stroke := float32(max(gtx.Dp(1.5), 1))
			r := float32(gtx.Dp(dotR)) - stroke/2
			rect := image.Rect(int(bpX-r), int(cy-r), int(bpX+r), int(cy+r))
			paint.FillShape(gtx.Ops, p.BreakpointDot, clip.Stroke{Path: clip.Ellipse(rect).Path(gtx.Ops), Width: stroke}.Op())
		}

		if isActive {
			s := float32(gtx.Dp(arrowR))
			var path clip.Path
			path.Begin(gtx.Ops)
			path.MoveTo(f32.Pt(ripX-s*0.7, cy-s))
			path.LineTo(f32.Pt(ripX+s, cy))
			path.LineTo(f32.Pt(ripX-s*0.7, cy+s))
			path.Close()
			paint.FillShape(gtx.Ops, p.Warning, clip.Outline{Path: path.End()}.Op())
		}
	}

	return layout.Dimensions{Size: image.Pt(w, h)}
}
