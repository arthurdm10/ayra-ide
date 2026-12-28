package components

import (
	"image"
	"math"

	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

const (
	defaultSplitMinRatio float32 = 0.12
	defaultSplitMaxRatio float32 = 0.88
	defaultSplitRatio    float32 = 0.5
	defaultSplitBarWidth         = SplitBarWidth
)

// SplitBarWidth is the width of a SplitPane's divider whose BarWidth is zero.
const SplitBarWidth = unit.Dp(5)

// SplitPane arranges two child widgets along Axis with a draggable divider bar
// between them, clamping Ratio within [MinRatio, MaxRatio].
//
// Zero values for MinRatio, MaxRatio, Ratio, and BarWidth fall back to safe
// defaults (0.12, 0.88, 0.5, and 5dp). Either child widget may be nil.
type SplitPane struct {
	Axis     layout.Axis
	Ratio    float32
	MinRatio float32
	MaxRatio float32
	BarWidth unit.Dp

	drag       gesture.Drag
	hover      gesture.Hover
	dragging   bool
	hovered    bool
	startRatio float32
	startPos   float32
}

// Layout splits gtx.Constraints.Max along Axis between first and second with an
// interactive divider bar styled from th. Unbounded Max axes fall back to Min
// and negative dimensions are clamped to zero. Drag input is registered in the
// outer SplitPane coordinate space so Ratio tracks pointer motion accurately
// without feedback jitter, including when clamped against MinRatio or MaxRatio.
func (s *SplitPane) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, first, second layout.Widget) layout.Dimensions {
	minR := s.MinRatio
	if minR <= 0 || minR >= 1 {
		minR = defaultSplitMinRatio
	}
	maxR := s.MaxRatio
	if maxR <= minR || maxR >= 1 {
		maxR = max(defaultSplitMaxRatio, minR)
	}
	if s.Ratio <= 0 || s.Ratio >= 1 {
		s.Ratio = defaultSplitRatio
	}
	s.Ratio = clampRatio(s.Ratio, minR, maxR)

	barDp := s.BarWidth
	if barDp <= 0 {
		barDp = defaultSplitBarWidth
	}

	size := gtx.Constraints.Max
	if size.X >= math.MaxInt/2 {
		size.X = gtx.Constraints.Min.X
	}
	if size.Y >= math.MaxInt/2 {
		size.Y = gtx.Constraints.Min.Y
	}
	size.X = max(size.X, 0)
	size.Y = max(size.Y, 0)

	total := size.X
	dragAxis := gesture.Horizontal
	cursor := pointer.CursorColResize
	if s.Axis == layout.Vertical {
		total = size.Y
		dragAxis = gesture.Vertical
		cursor = pointer.CursorRowResize
	}

	barPx := min(max(gtx.Dp(barDp), 1), max(total, 0))
	avail := max(total-barPx, 0)

	s.hovered = s.hover.Update(gtx.Source)

	// Drain drag gesture updates in the outer SplitPane coordinate space so the
	// moving divider cannot introduce feedback oscillation.
	for {
		ev, ok := s.drag.Update(gtx.Metric, gtx.Source, dragAxis)
		if !ok {
			break
		}
		pos := ev.Position.X
		if s.Axis == layout.Vertical {
			pos = ev.Position.Y
		}
		switch ev.Kind {
		case pointer.Press:
			s.dragging = true
			s.startPos = pos
			s.startRatio = s.Ratio
		case pointer.Drag:
			if !s.dragging {
				s.dragging = true
				s.startPos = pos
				s.startRatio = s.Ratio
			}
			if avail > 0 {
				delta := pos - s.startPos
				s.Ratio = clampRatio(s.startRatio+delta/float32(avail), minR, maxR)
			}
		case pointer.Release, pointer.Cancel:
			s.dragging = false
		}
	}

	firstPx := min(max(int(math.Round(float64(avail)*float64(s.Ratio))), 0), avail)
	secondPx := avail - firstPx

	var firstSize, secondSize image.Point
	var barRect image.Rectangle
	var secondOffset image.Point
	if s.Axis == layout.Horizontal {
		firstSize = image.Pt(firstPx, size.Y)
		secondSize = image.Pt(secondPx, size.Y)
		barRect = image.Rect(firstPx, 0, firstPx+barPx, size.Y)
		secondOffset = image.Pt(firstPx+barPx, 0)
	} else {
		firstSize = image.Pt(size.X, firstPx)
		secondSize = image.Pt(size.X, secondPx)
		barRect = image.Rect(0, firstPx, size.X, firstPx+barPx)
		secondOffset = image.Pt(0, firstPx+barPx)
	}

	if first != nil {
		firstStack := clip.Rect{Max: firstSize}.Push(gtx.Ops)
		fgtx := gtx
		fgtx.Constraints = layout.Exact(firstSize)
		first(fgtx)
		firstStack.Pop()
	}

	if !barRect.Empty() {
		p := th.Palette
		barStack := clip.Rect(barRect).Push(gtx.Ops)
		paint.ColorOp{Color: p.PanelBg}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)

		lineColor := p.Border
		lineThickness := max(gtx.Dp(unit.Dp(1)), 1)
		if s.hovered || s.dragging {
			lineColor = p.Accent
			lineThickness = max(gtx.Dp(unit.Dp(2)), 2)
		}
		lineThickness = min(lineThickness, barPx)

		var lineRect image.Rectangle
		if s.Axis == layout.Horizontal {
			x0 := firstPx + (barPx-lineThickness)/2
			lineRect = image.Rect(x0, 0, x0+lineThickness, size.Y)
		} else {
			y0 := firstPx + (barPx-lineThickness)/2
			lineRect = image.Rect(0, y0, size.X, y0+lineThickness)
		}
		lineStack := clip.Rect(lineRect).Push(gtx.Ops)
		paint.ColorOp{Color: lineColor}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		lineStack.Pop()

		// Register drag, hover, and resize cursor inside the outer-space barRect.
		s.drag.Add(gtx.Ops)
		s.hover.Add(gtx.Ops)
		cursor.Add(gtx.Ops)
		barStack.Pop()
	}

	if second != nil {
		offStack := op.Offset(secondOffset).Push(gtx.Ops)
		secondStack := clip.Rect{Max: secondSize}.Push(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Exact(secondSize)
		second(sgtx)
		secondStack.Pop()
		offStack.Pop()
	}

	// Keep the resize cursor steady across the entire SplitPane while dragging,
	// including when the pointer moves past MinRatio/MaxRatio over child panes.
	if s.dragging && size.X > 0 && size.Y > 0 {
		cursorStack := clip.Rect{Max: size}.Push(gtx.Ops)
		cursor.Add(gtx.Ops)
		cursorStack.Pop()
	}

	return layout.Dimensions{Size: size}
}

func clampRatio(r, minR, maxR float32) float32 {
	return min(max(r, minR), maxR)
}
