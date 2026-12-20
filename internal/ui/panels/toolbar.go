package panels

import (
	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/lang"
	"asm-ide/internal/ui/components"
	"cmp"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
)

func (s *Shell) layoutToolbar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	debugging := snap.Debugging && snap.Debug.Running

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Bold, "ASM-IDE")
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMenu, "x86-64", p.PanelBg, p.Accent)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnRun, "▶ Run", p.Success, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnDebug, "● Debug", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !debugging {
							return layout.Dimensions{}
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStep, "Step (si)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnNext, "Next (ni)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnContinue, "Continue", p.Success, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStop, "■ Stop", p.Danger, false)
							}),
						)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "ASM: " + strings.ToUpper(string(snap.Assembler))
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnAsm, label, p.Directive, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						flavor := cmp.Or(s.syntaxFlavor, lang.SyntaxATT)
						fg := p.Warning
						if flavor == lang.SyntaxIntel {
							fg = p.Accent
						}
						return components.Pill(gtx, s.th, config.SectionMenu, "Syntax: "+string(flavor), p.PanelBg, fg)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						fmtLabel := "View: HEX"
						if snap.ShowDecimal {
							fmtLabel = "View: DEC"
						}
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnFormat, fmtLabel, p.Text, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSettings, "Settings", p.Accent, s.settings.Open())
					}),
				)
			})
		},
	)
}
