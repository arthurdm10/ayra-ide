package panels

import (
	"image"
	"image/color"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// breakpointColor returns the color mark is drawn in. A disabled breakpoint is
// muted, as it does nothing.
func breakpointColor(p config.Palette, mark app.BreakpointMark) color.NRGBA {
	if mark == app.DisabledBreakpoint {
		return p.TextMuted
	}
	return p.BreakpointDot
}

// paintBreakpoint draws mark centered on at. Color never stands alone: the shape
// tells them apart, a dot, a dot with a bar cut out of it, a diamond, a ring with
// its lower half filled for BreakpointBelow and with a slash for BreakpointNever,
// and a ring for NoBreakpoint, where one can go. BreakpointElsewhere has no sign. small leaves room for a mark beside it.
func paintBreakpoint(gtx layout.Context, at f32.Point, mark app.BreakpointMark, small bool, p config.Palette) {
	col := breakpointColor(p, mark)
	dotR, diamondR := unit.Dp(4.5), unit.Dp(5)
	if small {
		dotR, diamondR = 4, 4
	}
	r := float32(gtx.Dp(dotR))
	circle := func(r float32) clip.Ellipse {
		return clip.Ellipse(image.Rect(int(at.X-r), int(at.Y-r), int(at.X+r), int(at.Y+r)))
	}

	stroke := float32(max(gtx.Dp(1.5), 1))
	ring := func() {
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: circle(r - stroke/2).Path(gtx.Ops), Width: stroke}.Op())
	}

	switch mark {
	case app.NoBreakpoint:
		ring()
	case app.BreakpointBelow:
		ring()
		dot := circle(r)
		half := image.Rectangle(dot)
		half.Min.Y = (half.Min.Y + half.Max.Y) / 2
		area := clip.Rect(half).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, col, dot.Op(gtx.Ops))
		area.Pop()
	case app.BreakpointNever:
		ring()
		a := r * 0.6
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(at.X-a, at.Y+a))
		path.LineTo(f32.Pt(at.X+a, at.Y-a))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: stroke}.Op())
	case app.PlainBreakpoint:
		paint.FillShape(gtx.Ops, col, circle(r).Op(gtx.Ops))
	case app.BreakpointWithOptions:
		// A real hole: the background differs from row to row. The dot is filled
		// in the four parts around the bar.
		dot := circle(r)
		out := image.Rectangle(dot)
		barH := max(gtx.Dp(2), 1)
		top := (out.Min.Y + out.Max.Y - barH) / 2
		side := int(r*0.45 + 0.5)
		bar := image.Rect(out.Min.X+side, top, out.Max.X-side, top+barH)
		for _, part := range [...]image.Rectangle{
			{Min: out.Min, Max: image.Pt(out.Max.X, bar.Min.Y)},
			{Min: image.Pt(out.Min.X, bar.Max.Y), Max: out.Max},
			{Min: image.Pt(out.Min.X, bar.Min.Y), Max: image.Pt(bar.Min.X, bar.Max.Y)},
			{Min: image.Pt(bar.Max.X, bar.Min.Y), Max: image.Pt(out.Max.X, bar.Max.Y)},
		} {
			area := clip.Rect(part).Push(gtx.Ops)
			paint.FillShape(gtx.Ops, col, dot.Op(gtx.Ops))
			area.Pop()
		}
	case app.DisabledBreakpoint:
		r := float32(gtx.Dp(diamondR))
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(at.X, at.Y-r))
		path.LineTo(f32.Pt(at.X+r, at.Y))
		path.LineTo(f32.Pt(at.X, at.Y+r))
		path.LineTo(f32.Pt(at.X-r, at.Y))
		path.Close()
		paint.FillShape(gtx.Ops, col, clip.Outline{Path: path.End()}.Op())
	}
}
