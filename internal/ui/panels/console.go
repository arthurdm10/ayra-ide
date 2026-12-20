package panels

import (
	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/ui/components"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func (s *Shell) layoutConsole(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	badgeFg := p.TextMuted
	switch snap.StatusKind {
	case "ok":
		badgeFg = p.Success
	case "warn":
		badgeFg = p.Warning
	case "err":
		badgeFg = p.Danger
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							return fillMinRect(gtx, p.HeaderBg)
						},
						func(gtx layout.Context) layout.Dimensions {
							gtx = fullWidth(gtx)
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionConsole, font.Bold, "CONSOLE & DIAGNOSTICS")
										l.Color = p.TextMuted
										return l.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.Pill(gtx, s.th, config.SectionConsole, snap.StatusText, p.PanelBg, badgeFg)
									}),
									layout.Flexed(1, flexSpacer),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnClearLogs, "Clear", p.TextMuted, false)
									}),
								)
							})
						},
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.List(s.th.Material, &s.consoleList).Layout(gtx, len(snap.Logs), func(gtx layout.Context, i int) layout.Dimensions {
							line := snap.Logs[i]
							l := s.th.Label(config.SectionConsole, font.Normal, line)
							switch {
							case strings.HasPrefix(line, "stdout │"):
								l.Color = p.Success
							case strings.HasPrefix(line, "stderr │"), strings.Contains(line, "ERROR"):
								l.Color = p.Danger
							case strings.HasPrefix(line, "[debug]"), strings.HasPrefix(line, "[config]"):
								l.Color = p.Warning
							default:
								l.Color = p.Text
							}
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
						})
					})
				}),
			)
		},
	)
}
