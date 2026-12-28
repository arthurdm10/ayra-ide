package panels

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

const (
	cfgMinZoom  = 0.25
	cfgMaxZoom  = 1.5
	cfgZoomStep = 0.25
	// cfgTextZoom is the zoom below which a block shows only its address.
	cfgTextZoom = 0.5
	// The margins, in cells, leave room for the words beside the outermost edges.
	cfgMarginCols = 8
	cfgMarginRows = 1
)

const cfgDetachedMark = "via indirect jump"

// cfgView is the state of the Graph view. The graph itself is in the snapshot.
type cfgView struct {
	tag    panelTag // the canvas: its one click area and focus target
	active bool     // the view selected, on screen or not

	zoom float32     // 0 means 1
	off  f32.Point   // pixels of the graph left of and above the canvas
	size image.Point // of the canvas
	// cw and ch are the pixels of a character cell at the last zoom.
	cw, ch float32
	fit    bool // Fit was asked for

	cellTh    *uitheme.ResolvedTheme
	cellSp    float32
	shown     *toolchain.CFG // what detached, words and shownSel describe
	shownSel  int
	recenter  bool
	detached  []bool // blocks that only an indirect jump can reach
	leftWords []bool // edges whose word stands left of them

	press, pressOff  f32.Point
	pressed, dragged bool

	bar                               widget.List // the buttons
	btnCallers, btnOut, btnIn, btnFit widget.Clickable
	pc                                uint64 // file address of the current instruction, when paused
	paused                            bool   // a binary session is paused inside the file shown
}

// screen returns the canvas position of a point of the graph, in cells.
func (v *cfgView) screen(col, row float32) f32.Point {
	return f32.Pt((col+cfgMarginCols)*v.cw-v.off.X, (row+cfgMarginRows)*v.ch-v.off.Y)
}

// graphActive reports whether the Disasm view selected is the graph.
func (s *Shell) graphActive(snap app.StateSnapshot) bool {
	a := snap.Analysis
	return staticDisasmShown(snap) && a.Listing != nil && s.shownView(a) == viewGraph
}

// syncGraphView tells the coordinator whether a graph is on screen, so that
// none is built behind another view, tab or debug session.
func (s *Shell) syncGraphView(snap app.StateSnapshot) {
	active := s.graphActive(snap)
	if !active {
		s.cfg.shown = nil // it holds the listing's instructions
	}
	s.cfg.active = active
	s.cfg.pc = snap.BinaryPC
	s.cfg.paused = snap.BinaryDebug && snap.DebugState == app.DebugStopped && snap.BinaryPCInside
	s.ctrl.SetGraphOpen(active && s.disasmVisible())
}

// escapeGraph returns to the listing.
func (s *Shell) escapeGraph(gtx layout.Context, snap app.StateSnapshot) {
	s.showBinaryView(snap.Analysis, viewListing)
	s.focusDisasm(gtx, s.disasmTag())
}

// layoutCFG draws the graph's buttons above its canvas.
func (s *Shell) layoutCFG(gtx layout.Context, a app.Analysis) layout.Dimensions {
	p := s.th.Palette
	g := a.Graph
	s.cfg.bar.Axis = layout.Horizontal
	if g != nil && s.cfg.btnCallers.Clicked(gtx) {
		// The References view lists what refers to the selection.
		s.ctrl.SelectInsn(g.Blocks[0].First)
		s.showBinaryView(a, viewRefs)
		s.focusDisasm(gtx, s.disasmTag())
	}
	if s.cfg.btnOut.Clicked(gtx) {
		z := s.cfg.scale()
		s.cfg.zoom = max(cfgMinZoom, float32(math.Ceil(float64(z/cfgZoomStep))-1)*cfgZoomStep)
		gtx.Execute(op.InvalidateCmd{})
	}
	if s.cfg.btnIn.Clicked(gtx) {
		z := s.cfg.scale()
		s.cfg.zoom = min(cfgMaxZoom, float32(math.Floor(float64(z/cfgZoomStep))+1)*cfgZoomStep)
		gtx.Execute(op.InvalidateCmd{})
	}
	if s.cfg.btnFit.Clicked(gtx) {
		s.cfg.fit = true
		gtx.Execute(op.InvalidateCmd{})
	}

	message := func(txt string, c color.NRGBA) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if txt == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionEditor, font.Normal, txt)
				l.Color = c
				return l.Layout(gtx)
			})
		})
	}
	buttons := []*widget.Clickable{&s.cfg.btnOut, &s.cfg.btnIn, &s.cfg.btnFit}
	names := []string{"−", "+", "Fit"}
	if g != nil {
		buttons = append(buttons, &s.cfg.btnCallers)
		names = append(names, "called from "+plural(a.GraphCallers, "place"))
	}
	loading := ""
	if a.GraphBusy || (g == nil && a.GraphErr == "") {
		loading = "Loading…"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// One row, as the inspector is short; it scrolls when it does not fit.
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.cfg.bar.Layout(gtx, len(buttons), func(gtx layout.Context, i int) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionEditor, buttons[i], names[i], p.Accent, false)
					})
				})
			})
		}),
		message(loading, p.TextMuted),
		message(a.GraphErr, p.Danger),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return s.layoutCFGCanvas(gtx, a)
		}),
	)
}

// cfgTitle names the function drawn and says when part of it is missing.
func cfgTitle(a app.Analysis) string {
	g := a.Graph
	title := fmt.Sprintf("%s · %s", g.Name, plural(len(g.Blocks), "block"))
	if g.Partial || a.Partial {
		title += " · partial"
	}
	return title
}

func plural(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

func (v *cfgView) scale() float32 {
	if v.zoom == 0 {
		return 1
	}
	return v.zoom
}

// measureCell sets cw and ch for the metric of gtx, which holds the zoom.
func (s *Shell) measureCell(gtx layout.Context) {
	v := &s.cfg
	if v.cellTh == s.th && v.cellSp == gtx.Metric.PxPerSp {
		return
	}
	v.cellTh, v.cellSp = s.th, gtx.Metric.PxPerSp
	const probe = "00000000000000000000000000000000"
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	dims := s.th.Label(config.SectionEditor, font.Normal, probe).Layout(gtx)
	m.Stop()
	v.cw = max(float32(dims.Size.X)/float32(len(probe)), 0.5)
	v.ch = float32(max(gtx.Sp(s.th.Section(config.SectionEditor).LineHeight), dims.Size.Y, 1))
}

// show prepares for g: what to say about its blocks and edges, computed once
// rather than per frame.
func (v *cfgView) show(g *toolchain.CFG) {
	v.shown, v.shownSel, v.recenter = g, -1, true
	v.detached = make([]bool, len(g.Blocks))
	for i, b := range g.Blocks {
		v.detached[i] = b.Detached
	}
	out := make([]int, len(g.Blocks))
	leftmost := make([]int, len(g.Blocks))
	for i, e := range g.Edges {
		v.detached[e.To] = false
		if out[e.From] == 0 || e.Points[0].X < g.Edges[leftmost[e.From]].Points[0].X {
			leftmost[e.From] = i
		}
		out[e.From]++
	}
	v.leftWords = make([]bool, len(g.Edges))
	for i, e := range g.Edges {
		v.leftWords[i] = out[e.From] > 1 && leftmost[e.From] == i
	}
}

// clamp keeps the graph in view: centered across when it is narrower than the
// canvas, and never scrolled past its edges.
func (v *cfgView) clamp(g *toolchain.CFG) {
	w := float32(g.W+2*cfgMarginCols) * v.cw
	h := float32(g.H+2*cfgMarginRows) * v.ch
	if w <= float32(v.size.X) {
		v.off.X = (w - float32(v.size.X)) / 2
	} else {
		v.off.X = min(max(v.off.X, 0), w-float32(v.size.X))
	}
	v.off.Y = min(max(v.off.Y, 0), max(h-float32(v.size.Y), 0))
}

// reveal scrolls as little as needed, without animation, to show instruction insn.
func (v *cfgView) reveal(g *toolchain.CFG, insn int) {
	i, ok := g.BlockAt(insn)
	if !ok {
		return
	}
	b := g.Blocks[i]
	row := float32(b.Y + 1 + insn - b.First)
	top := v.screen(float32(b.X), row)
	// The first row of the canvas is under the title.
	if top.Y < v.ch || top.Y+v.ch > float32(v.size.Y) {
		v.off.Y += top.Y - max(float32(v.size.Y)/3, v.ch)
	}
	// The left of the block matters most: that is where its lines start.
	if right := top.X + float32(b.W)*v.cw; top.X < 0 || right > float32(v.size.X) {
		v.off.X += min(top.X, right-float32(v.size.X))
	}
}

// cfgKeys moves the selection with Up and Down, within a block and on to the
// next one by address, and follows it with Enter. PgUp, PgDn, Home, End, Left
// and Right move the view and leave the selection alone.
func (s *Shell) cfgKeys(gtx layout.Context, a app.Analysis) {
	sel := a.Selected
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: &s.cfg.tag},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameUpArrow},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameDownArrow},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameReturn},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameEnter},
			key.Filter{Focus: &s.cfg.tag, Name: key.NamePageUp},
			key.Filter{Focus: &s.cfg.tag, Name: key.NamePageDown},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameHome},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameEnd},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameLeftArrow},
			key.Filter{Focus: &s.cfg.tag, Name: key.NameRightArrow},
		)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press || a.Graph == nil {
			continue
		}
		switch ke.Name {
		case key.NameReturn, key.NameEnter:
			if sel >= 0 {
				s.ctrl.FollowInsn(sel)
			}
		case key.NameUpArrow, key.NameDownArrow:
			if next, ok := cfgStep(a.Graph, sel, ke.Name == key.NameUpArrow); ok {
				sel = next
				s.ctrl.SelectInsn(sel)
			}
		default:
			s.cfg.page(a.Graph, ke.Name)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
}

// page moves the view by a canvas height or width, keeping one row or column in
// sight, or to the top or bottom of g.
func (v *cfgView) page(g *toolchain.CFG, name key.Name) {
	switch name {
	case key.NamePageUp:
		v.off.Y -= float32(v.size.Y) - v.ch
	case key.NamePageDown:
		v.off.Y += float32(v.size.Y) - v.ch
	case key.NameHome:
		v.off.Y = 0
	case key.NameEnd:
		v.off.Y = float32(g.H+2*cfgMarginRows) * v.ch
	case key.NameLeftArrow:
		v.off.X -= float32(v.size.X) - v.cw
	case key.NameRightArrow:
		v.off.X += float32(v.size.X) - v.cw
	}
	v.clamp(g)
}

// cfgStep returns the instruction above or below sel in g, or the first of the
// entry block when g does not hold sel.
func cfgStep(g *toolchain.CFG, sel int, up bool) (int, bool) {
	i, ok := g.BlockAt(sel)
	if !ok {
		return g.Blocks[0].First, true
	}
	switch b := g.Blocks[i]; {
	case up && sel > b.First:
		return sel - 1, true
	case !up && sel < b.Last:
		return sel + 1, true
	}
	next, found := 0, false
	for _, b := range g.Blocks {
		switch {
		case up && b.Last < sel && (!found || b.Last > next):
			next, found = b.Last, true
		case !up && b.First > sel && (!found || b.First < next):
			next, found = b.First, true
		}
	}
	return next, found
}

// cfgPointer pans with the wheel and by dragging, and selects the line clicked.
// Gio turns Shift+wheel into a horizontal scroll itself.
func (s *Shell) cfgPointer(gtx layout.Context, a app.Analysis) {
	v := &s.cfg
	const far = 1 << 24
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &v.tag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -far, Max: far},
			ScrollY: pointer.ScrollRange{Min: -far, Max: far},
		})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Scroll:
			v.off = v.off.Add(e.Scroll)
		case pointer.Press:
			if e.Buttons != pointer.ButtonPrimary {
				continue
			}
			v.press, v.pressOff, v.pressed, v.dragged = e.Position, v.off, true, false
			gtx.Execute(key.FocusCmd{Tag: &v.tag})
		case pointer.Drag:
			d := e.Position.Sub(v.press)
			slop := float32(gtx.Dp(3))
			if v.pressed && (v.dragged || d.X*d.X+d.Y*d.Y > slop*slop) {
				v.dragged = true
				v.off = v.pressOff.Sub(d)
				gtx.Execute(pointer.GrabCmd{Tag: &v.tag, ID: e.PointerID})
			}
		case pointer.Release:
			if v.pressed && !v.dragged && a.Graph != nil {
				if insn, ok := v.hit(a.Graph, e.Position); ok {
					s.ctrl.SelectInsn(insn)
				}
			}
			v.pressed = false
		case pointer.Cancel:
			v.pressed = false
		}
		if a.Graph != nil {
			v.clamp(a.Graph)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
}

// hit returns the instruction drawn at a canvas position. Below cfgTextZoom a
// block shows no lines, so it stands for its first instruction.
func (v *cfgView) hit(g *toolchain.CFG, at f32.Point) (int, bool) {
	col := (at.X+v.off.X)/v.cw - cfgMarginCols
	row := (at.Y+v.off.Y)/v.ch - cfgMarginRows
	for i, b := range g.Blocks {
		if col < float32(b.X) || col >= float32(b.X+b.W) || row < float32(b.Y) || row >= float32(b.Y+b.H) {
			continue
		}
		if v.scale() < cfgTextZoom {
			return b.First, true
		}
		_, insn := g.Line(i, int(row)-b.Y)
		return insn, insn >= 0
	}
	return 0, false
}

// layoutCFGCanvas draws the part of the graph that meets the canvas, so that a
// frame costs what is visible rather than what the graph holds.
func (s *Shell) layoutCFGCanvas(gtx layout.Context, a app.Analysis) layout.Dimensions {
	v := &s.cfg
	p := s.th.Palette
	size := gtx.Constraints.Max
	v.size = size
	dims := layout.Dimensions{Size: size}

	zoomed := gtx
	zoomed.Metric = uitheme.ScaleMetric(gtx.Metric, v.scale())
	g := a.Graph
	if g != v.shown {
		if g == nil {
			v.shown = nil
		} else {
			v.show(g)
		}
	}
	oldW, oldH := v.cw, v.ch
	s.measureCell(zoomed)
	if v.fit && g != nil {
		v.fit = false
		z := v.scale()
		z *= min(float32(size.X)/(float32(g.W+2*cfgMarginCols)*v.cw), float32(size.Y)/(float32(g.H+2*cfgMarginRows)*v.ch))
		v.zoom = min(max(z, cfgMinZoom), cfgMaxZoom)
		zoomed.Metric = uitheme.ScaleMetric(gtx.Metric, v.zoom)
		s.measureCell(zoomed)
	}
	if oldW > 0 && (oldW != v.cw || oldH != v.ch) {
		// Zooming keeps the middle of the canvas where it is.
		half := f32.Pt(float32(size.X)/2, float32(size.Y)/2)
		at := v.off.Add(half)
		v.off = f32.Pt(at.X*v.cw/oldW, at.Y*v.ch/oldH).Sub(half)
	}

	s.cfgKeys(gtx, a)
	s.cfgPointer(gtx, a)

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, p.PanelBg)
	event.Op(gtx.Ops, &v.tag)
	if g != nil {
		if v.recenter {
			v.recenter = false
			entry := g.Blocks[0]
			left := float32(entry.X+cfgMarginCols) * v.cw
			// Centered, unless the block is wider than the canvas: its lines start on the left.
			v.off = f32.Pt(min(left+(float32(entry.W)*v.cw-float32(size.X))/2, left-v.cw), 0)
		}
		v.clamp(g)
		if a.Selected != v.shownSel && !v.pressed {
			v.shownSel = a.Selected
			v.reveal(g, a.Selected)
			v.clamp(g)
		}
		semantic.DescriptionOp("Control-flow graph of " + g.Name + ". The listing is its text form.").Add(gtx.Ops)
		s.drawCFGEdges(zoomed, g)
		s.drawCFGBlocks(zoomed, a, g)
		s.drawCFGWords(zoomed, g)
		s.drawCFGTitle(gtx, cfgTitle(a))
	}
	if gtx.Focused(&v.tag) {
		strokeInsetRect(gtx.Ops, size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
	}
	return dims
}

// drawCFGTitle writes over the top left corner of the canvas, where it costs no
// height and does not zoom.
func (s *Shell) drawCFGTitle(gtx layout.Context, title string) {
	gtx.Constraints.Min = image.Point{}
	defer op.Offset(image.Pt(gtx.Dp(10), gtx.Dp(2))).Push(gtx.Ops).Pop()
	layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, s.th.Palette.PanelBg) },
		func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, font.Bold, title)
			l.MaxLines = 1
			return l.Layout(gtx)
		},
	)
}

// visible reports whether r meets the canvas.
func (v *cfgView) visible(r image.Rectangle) bool {
	return r.Overlaps(image.Rectangle{Max: v.size})
}

func (v *cfgView) pixel(col, row float32) image.Point {
	return v.screen(col, row).Round()
}

func fillCFGRect(ops *op.Ops, r image.Rectangle, c color.NRGBA) {
	paint.FillShape(ops, c, clip.Rect(r).Op())
}

// drawCFGEdges draws each edge with an arrow where it arrives. Back edges are
// thicker, so that loops do not rest on their word alone.
func (s *Shell) drawCFGEdges(gtx layout.Context, g *toolchain.CFG) {
	v := &s.cfg
	c := s.th.Palette.TextMuted
	thin := max(gtx.Dp(1), 1)
	arrow := max(v.ch/3, 2)
	for _, e := range g.Edges {
		width := thin
		if e.Back {
			width = 3 * thin
		}
		for j := 1; j < len(e.Points); j++ {
			from, to := e.Points[j-1], e.Points[j]
			r := image.Rectangle{Min: v.pixel(float32(from.X), float32(from.Y)), Max: v.pixel(float32(to.X), float32(to.Y))}.Canon()
			r.Min = r.Min.Sub(image.Pt(width/2, width/2))
			r.Max = r.Max.Add(image.Pt(width-width/2, width-width/2))
			if v.visible(r) {
				fillCFGRect(gtx.Ops, r, c)
			}
		}
		last := e.Points[len(e.Points)-1]
		tip := v.screen(float32(last.X), float32(last.Y))
		if !v.visible(image.Rectangle{Min: tip.Round(), Max: tip.Round()}.Inset(-int(arrow) - 1)) {
			continue
		}
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(tip)
		path.LineTo(tip.Add(f32.Pt(-arrow, -arrow)))
		path.LineTo(tip.Add(f32.Pt(arrow, -arrow)))
		path.Close()
		paint.FillShape(gtx.Ops, c, clip.Outline{Path: path.End()}.Op())
	}
}

// drawCFGText draws one line with its top left corner at "at".
func (s *Shell) drawCFGText(gtx layout.Context, at image.Point, width int, weight font.Weight, fg color.NRGBA, txt string) {
	defer op.Offset(at).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(width, int(2*s.cfg.ch))}
	l := s.th.Label(config.SectionEditor, weight, txt)
	l.Color = fg
	l.MaxLines = 1
	l.Layout(gtx)
}

// drawCFGMark marks the current instruction on the line whose top left corner
// is at "at", in the two columns there.
func (s *Shell) drawCFGMark(gtx layout.Context, at image.Point) {
	w, h := int(2*s.cfg.cw), int(s.cfg.ch)
	defer op.Offset(at.Add(image.Pt(0, max(h-w, 0)/2))).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(w, h)}
	components.Mark(gtx, components.IconPlay, s.th.Section(config.SectionEditor).LineHeight, s.th.Palette.Warning, "Current instruction")
}

// drawCFGBlocks draws the visible blocks, and of each only the visible lines.
func (s *Shell) drawCFGBlocks(gtx layout.Context, a app.Analysis, g *toolchain.CFG) {
	v := &s.cfg
	p := s.th.Palette
	thin := max(gtx.Dp(1), 1)
	cols := func(n float32) int { return int(math.Ceil(float64(n * v.cw))) }
	current := -1 // the instruction a paused binary session is at
	if v.paused {
		if i, ok := a.Listing.Find(v.pc, -1); ok && a.Listing.Insns[i].Addr == v.pc {
			current = i
		}
	}
	for i, b := range g.Blocks {
		r := image.Rectangle{Min: v.pixel(float32(b.X), float32(b.Y)), Max: v.pixel(float32(b.X+b.W), float32(b.Y+b.H))}
		if !v.visible(r) {
			continue
		}
		selected := a.Selected >= b.First && a.Selected <= b.Last
		area := clip.Rect(r).Push(gtx.Ops)
		fillCFGRect(gtx.Ops, r, p.EditorBg)
		row := func(line int) image.Rectangle {
			top := v.pixel(float32(b.X), float32(b.Y+line))
			return image.Rectangle{Min: top, Max: image.Pt(r.Max.X, top.Y+int(v.ch))}
		}
		if selected {
			fillCFGRect(gtx.Ops, row(1+a.Selected-b.First), p.ActiveLineBg)
		}
		here := current >= b.First && current <= b.Last
		if here {
			fillCFGRect(gtx.Ops, row(1+current-b.First), p.ActiveRIPBg)
		}
		inner := func(line int) image.Point { return v.pixel(float32(b.X+toolchain.CFGPadCols), float32(b.Y+line)) }
		width := cols(float32(b.W - toolchain.CFGPadCols))
		if v.scale() < cfgTextZoom {
			if b.First < len(a.Listing.Insns) {
				at, room := inner(0), width
				if here {
					s.drawCFGMark(gtx, at)
					at.X, room = at.X+cols(2), room-cols(2)
				}
				s.drawCFGText(gtx, at, room, font.Bold, p.Text, fmt.Sprintf("0x%x", a.Listing.Insns[b.First].Addr))
			}
		} else {
			first := max(int(float32(-r.Min.Y)/v.ch), 0)
			end := min(int(float32(v.size.Y-r.Min.Y)/v.ch)+1, b.H)
			for line := first; line < end; line++ {
				text, insn := g.Line(i, line)
				weight, fg := font.Normal, p.Text
				switch {
				case line == 0:
					weight = font.Bold
				case insn < 0:
					fg = p.LineNum // the exit
				case insn == current || insn == a.Selected:
					weight = font.Bold
					if insn == current {
						s.drawCFGMark(gtx, v.pixel(float32(b.X), float32(b.Y+line)))
					} else {
						s.drawCFGText(gtx, v.pixel(float32(b.X)+0.5, float32(b.Y+line)), cols(2), font.Bold, p.Text, "›")
					}
				}
				s.drawCFGText(gtx, inner(line), width, weight, fg, text)
			}
		}
		border, stroke := p.TextMuted, thin
		if selected {
			border, stroke = p.Accent, 3*thin
		}
		offset := op.Offset(r.Min).Push(gtx.Ops)
		strokeInsetRect(gtx.Ops, r.Size(), stroke, border)
		offset.Pop()
		area.Pop()
	}
}

// drawCFGWords writes what each edge means beside its start, and marks the
// blocks that no edge reaches. They lie over the edges, on their own ground.
func (s *Shell) drawCFGWords(gtx layout.Context, g *toolchain.CFG) {
	v := &s.cfg
	p := s.th.Palette
	word := func(col, row float32, left bool, txt string) {
		width := int(math.Ceil(float64(float32(len(txt)) * v.cw)))
		at := v.pixel(col, row)
		if left {
			at.X -= width
		}
		r := image.Rectangle{Min: at, Max: at.Add(image.Pt(width, int(v.ch)))}
		if !v.visible(r) {
			return
		}
		fillCFGRect(gtx.Ops, r, p.PanelBg)
		s.drawCFGText(gtx, at, width+int(v.cw)+1, font.Normal, p.TextMuted, txt)
	}
	for i, e := range g.Edges {
		var txt string
		switch {
		case e.Back:
			txt = "loop"
		case e.Kind == toolchain.EdgeTaken:
			txt = "taken"
		case e.Kind == toolchain.EdgeNext:
			txt = "next"
		default:
			continue
		}
		col := float32(e.Points[0].X) + 0.5
		if v.leftWords[i] {
			col = float32(e.Points[0].X) - 0.5
		}
		word(col, float32(e.Points[0].Y), v.leftWords[i], txt)
	}
	for i, b := range g.Blocks {
		if v.detached[i] {
			word(float32(b.X)+0.5, float32(b.Y-1), false, cfgDetachedMark)
		}
	}
}
