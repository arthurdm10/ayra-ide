package panels

import (
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
)

func (s *Shell) layoutStatusBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	line, col := s.editor.CaretPos()

	binInfo := "ELF64: —"
	if snap.BinarySize > 0 {
		binInfo = fmt.Sprintf("ELF64: %d B", snap.BinarySize)
	}

	left := binInfo
	if !s.disasmFront { // the caret is in the hidden source
		left = fmt.Sprintf("Ln %d, Col %d  │  %s", line+1, col+1, binInfo)
	}
	right := fmt.Sprintf("Scale %.0f%%  │  %s", s.th.UIScale*100, p.Name)

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, left)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, right)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}
