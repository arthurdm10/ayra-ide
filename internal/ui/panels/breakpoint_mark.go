package panels

import (
	"image"
	"image/color"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// paintBreakpoint draws mark centered on at. All marks have one color: the shape
// tells them apart, a dot, a dot with a bar cut out of it, a diamond, and a ring
// for NoBreakpoint, where one can go. BreakpointElsewhere has no sign. small leaves room for a mark beside it.
func paintBreakpoint(gtx layout.Context, at f32.Point, mark app.BreakpointMark, small bool, col color.NRGBA) {
	dotR, diamondR := unit.Dp(4.5), unit.Dp(5)
	if small {
		dotR, diamondR = 4, 4
	}
	r := float32(gtx.Dp(dotR))
	circle := func(r float32) clip.Ellipse {
		return clip.Ellipse(image.Rect(int(at.X-r), int(at.Y-r), int(at.X+r), int(at.Y+r)))
	}

	switch mark {
	case app.NoBreakpoint:
		stroke := float32(max(gtx.Dp(1.5), 1))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: circle(r - stroke/2).Path(gtx.Ops), Width: stroke}.Op())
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
