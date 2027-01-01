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
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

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
	stops      lineStops
	hoverY     float32 // the pointer's place in the visible gutter; its line changes on scrolling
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
	return unit.Dp(16)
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
			if note := g.stops.note(line, opts); note != "" {
				parts = append(parts, note)
			}
			switch {
			case g.onEdit == nil:
			case opts == app.BreakpointOptions{}:
				parts = append(parts, "Ctrl+click to add a condition")
			default:
				parts = append(parts, "Ctrl+click to edit it")
			}
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return &gutter.HoverInfo{Text: strings.Join(parts, "\n")}
}

// lineStops remembers where breakpoints on the lines of the active tab stop.
type lineStops struct {
	tabID     string
	content   string
	assembler toolchain.Kind
	stops     []lang.LineStop // of assembly source, else empty
}

// syncStops reads the source again when it changed. Only a tab with breakpoints
// needs it.
func (g *BreakpointGutter) syncStops(snap app.StateSnapshot) {
	st := &g.stops
	if len(snap.Breakpoints) == 0 {
		*st = lineStops{}
		return
	}
	if st.tabID == snap.ActiveTabID && st.content == snap.ActiveContent && st.assembler == snap.Assembler {
		return
	}
	*st = readLineStops(snap)
}

func readLineStops(snap app.StateSnapshot) lineStops {
	id := snap.ActiveTabID
	st := lineStops{tabID: id, content: snap.ActiveContent, assembler: snap.Assembler}
	if strings.HasPrefix(id, "scratch:") || workspace.IsAssemblyFile(id) {
		st.stops = lang.LineStops(st.content, string(st.assembler))
	}
	return st
}

// at returns where a breakpoint on the 0-based line stops.
func (st *lineStops) at(line int) lang.LineStop {
	if line < 0 || line >= len(st.stops) {
		return lang.StopsHere
	}
	return st.stops[line]
}

// mark returns how the breakpoint with options o on the 0-based line is drawn.
func (st *lineStops) mark(line int, o app.BreakpointOptions) app.BreakpointMark {
	if !o.Disabled {
		switch st.at(line) {
		case lang.StopsBelow:
			return app.BreakpointBelow
		case lang.StopsNever:
			return app.BreakpointNever
		}
	}
	return o.Mark()
}

// note says why the breakpoint with options o does not act on the 0-based line,
// or is "".
func (st *lineStops) note(line int, o app.BreakpointOptions) string {
	switch st.mark(line, o) {
	case app.BreakpointBelow:
		return "No code here: applies to the next instruction"
	case app.BreakpointNever:
		return "No code from here on: never reached"
	}
	return ""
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
	if !gtx.Enabled() { // under a dialog, where no event says that the pointer left
		g.hovered = false
	}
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

		mark := app.NoBreakpoint
		if g.ctrl != nil {
			if opts, ok := g.ctrl.BreakpointAt(g.tabID, para.Index); ok {
				mark = g.stops.mark(para.Index, opts)
			}
		}
		isActive := g.activeLine > 0 && para.Index == g.activeLine-1
		marked := mark != app.NoBreakpoint ||
			g.tabID != "" && (para.Index == ctx.CurrentLine || para.Index == hoveredLine) // one can go here
		bpX, ripX := markerCenters(float32(w), marked && isActive)
		if marked {
			paintBreakpoint(gtx, f32.Pt(bpX, cy), mark, isActive, p)
		}

		if isActive {
			arrowR := unit.Dp(5)
			if marked {
				arrowR = 4
			}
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
