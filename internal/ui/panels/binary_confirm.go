package panels

import (
	"image"
	"strings"
	"unicode"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// binaryPrompt is the question asked before an opened binary is first run. It is
// the only gate before the file executes, so Cancel is the default.
type binaryPrompt struct {
	btnRun    widget.Clickable
	btnCancel widget.Clickable

	scrimTag bool
	panelTag bool
	path     string // the question that already put focus on Cancel
}

// choice drains this frame's button clicks. Cancel wins over Run.
func (b *binaryPrompt) choice(gtx layout.Context) (run, ok bool) {
	if b.btnCancel.Clicked(gtx) {
		return false, true
	}
	if b.btnRun.Clicked(gtx) {
		return true, true
	}
	return false, false
}

// message is the question about path. Characters that do not print, such as line
// breaks and direction overrides, cannot rewrite it.
func (b *binaryPrompt) message(path string) string {
	path = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, path)
	return "Debugging runs this program with your permissions. Ayra IDE does not sandbox it. Run " + path + "?"
}

// Layout paints the scrim and dialog over the whole window. The first frame of
// each question moves keyboard focus to Cancel.
func (b *binaryPrompt) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, path string) layout.Dimensions {
	if b.path != path {
		b.path = path
		gtx.Execute(key.FocusCmd{Tag: &b.btnCancel})
	}
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &b.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &b.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return b.layoutDialog(gtx, th, path)
			})
		}),
	)
}

func (b *binaryPrompt) layoutDialog(gtx layout.Context, th *uitheme.ResolvedTheme, path string) layout.Dimensions {
	pal := th.Palette
	width := min(gtx.Dp(unit.Dp(460)), max(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)), 0))
	gtx.Constraints.Min = image.Pt(width, 0)
	gtx.Constraints.Max.X = width
	text := func(w font.Weight, txt string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionMenu, w, txt)
			l.Color = pal.Text
			return l.Layout(gtx)
		})
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2))
			drainPointerEvents(gtx, &b.panelTag)
			stack := rr.Push(gtx.Ops)
			event.Op(gtx.Ops, &b.panelTag)
			paint.ColorOp{Color: pal.PanelBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			stack.Pop()
			strokeW := float32(max(gtx.Dp(unit.Dp(1)), 1))
			paint.FillShape(gtx.Ops, pal.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op())
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					text(font.Bold, "Debug Binary"),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					text(font.Normal, b.message(path)),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, flexSpacer),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &b.btnRun, "Run", pal.Danger, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &b.btnCancel, "Cancel", pal.Accent, true)
							}),
						)
					}),
				)
			})
		},
	)
}
