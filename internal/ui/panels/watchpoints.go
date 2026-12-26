package panels

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (s *Shell) layoutWatchpoints(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	if s.watchWidth == 0 {
		s.watchWidth = 8
	}
	for {
		ev, ok := s.watchExprInput.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			if expr := strings.TrimSpace(s.watchExprInput.Text()); expr != "" {
				s.ctrl.AddWatchpoint(expr, s.watchWidth, s.watchKind)
				s.watchExprInput.SetText("")
			}
		}
	}

	used := len(snap.Watchpoints)
	limit := snap.WatchLimit
	if limit <= 0 {
		limit = debug.MaxHardwareWatchpoints
	}
	badgeFg := p.Accent
	if used >= limit {
		badgeFg = p.Warning
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMemory, font.Bold, "HARDWARE WATCH")
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMemory, fmt.Sprintf("%d / %d DR", used, limit), p.HeaderBg, badgeFg)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionMemory, &s.watchExprInput, "symbol or 0x402000")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnWatchAdd, "Add", p.Accent, false)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				wBtn := func(btn *widget.Clickable, label string, w int) layout.FlexChild {
					return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, btn, label, p.Accent, s.watchWidth == w)
					})
				}
				kBtn := func(btn *widget.Clickable, label string, k debug.WatchKind) layout.FlexChild {
					return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, btn, label, p.Warning, s.watchKind == k)
					})
				}
				gap := layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					wBtn(&s.btnWatchW1, "1B", 1), gap,
					wBtn(&s.btnWatchW2, "2B", 2), gap,
					wBtn(&s.btnWatchW4, "4B", 4), gap,
					wBtn(&s.btnWatchW8, "8B", 8),
					layout.Flexed(1, flexSpacer),
					kBtn(&s.btnWatchKW, "W", debug.WatchWrite), gap,
					kBtn(&s.btnWatchKR, "R", debug.WatchRead), gap,
					kBtn(&s.btnWatchKA, "RW", debug.WatchAccess),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			wps := snap.Watchpoints
			if len(wps) == 0 {
				return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := s.th.Label(config.SectionMemory, font.Normal, "No active watchpoints (x86-64 supports up to 4 DR0–DR3).")
					l.Color = p.TextMuted
					return l.Layout(gtx)
				})
			}
			for len(s.watchRemoveBtns) < len(wps) {
				s.watchRemoveBtns = append(s.watchRemoveBtns, widget.Clickable{})
			}
			return material.List(s.th.Material, &s.watchList).Layout(gtx, len(wps), func(gtx layout.Context, i int) layout.Dimensions {
				wp := wps[i]
				if s.watchRemoveBtns[i].Clicked(gtx) {
					s.ctrl.RemoveWatchpoint(wp.ID)
				}
				kindLabel := "W"
				switch wp.Spec.Kind {
				case debug.WatchRead:
					kindLabel = "R"
				case debug.WatchAccess:
					kindLabel = "RW"
				}
				bg := p.PanelBg
				if snap.ZebraRows && i%2 == 1 {
					bg = p.HeaderBg
				}
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.Pill(gtx, s.th, config.SectionMemory, fmt.Sprintf("%s %dB", kindLabel, wp.Spec.Width), p.HeaderBg, p.Warning)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionMemory, font.Normal, wp.Wrapped)
									l.Color = p.Text
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.watchRemoveBtns[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionMemory, font.Bold, "×")
										l.Color = p.Danger
										return l.Layout(gtx)
									})
								}),
							)
						})
					},
				)
			})
		}),
	)
}
