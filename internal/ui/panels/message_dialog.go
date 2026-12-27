package panels

import (
	"image"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// messageDialog is the frame of a question centered over the dimmed window. It
// keeps the pointer from what is below.
type messageDialog struct {
	scrimTag bool
	panelTag bool
}

// layout paints the scrim and the dialog: title, message unless it is empty,
// body, and buttons at the bottom right.
func (d *messageDialog) layout(gtx layout.Context, th *uitheme.ResolvedTheme, title, message string, body []layout.Widget, buttons ...layout.FlexChild) layout.Dimensions {
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &d.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &d.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.layoutPanel(gtx, th, title, message, body, buttons)
			})
		}),
	)
}

func (d *messageDialog) layoutPanel(gtx layout.Context, th *uitheme.ResolvedTheme, title, message string, body []layout.Widget, buttons []layout.FlexChild) layout.Dimensions {
	pal := th.Palette
	width := min(gtx.Dp(unit.Dp(460)), max(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)), 0))
	gtx.Constraints.Min = image.Pt(width, 0)
	gtx.Constraints.Max.X = width
	text := func(w font.Weight, txt string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionMenu, w, txt)
			l.Color = pal.Text
			return l.Layout(gtx)
		}
	}
	gap := layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout)
	rows := []layout.FlexChild{layout.Rigid(text(font.Bold, title))}
	if message != "" {
		rows = append(rows, gap, layout.Rigid(text(font.Normal, message)))
	}
	for _, w := range body {
		rows = append(rows, gap, layout.Rigid(w))
	}
	rows = append(rows, gap, gap, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		row := append([]layout.FlexChild{layout.Flexed(1, flexSpacer)}, buttons...)
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
	}))

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2))
			drainPointerEvents(gtx, &d.panelTag)
			stack := rr.Push(gtx.Ops)
			event.Op(gtx.Ops, &d.panelTag)
			paint.ColorOp{Color: pal.PanelBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			stack.Pop()
			strokeW := float32(max(gtx.Dp(unit.Dp(1)), 1))
			paint.FillShape(gtx.Ops, pal.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op())
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
	)
}
