package panels

import (
	"fmt"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (s *Shell) layoutSIMD(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	regs := snap.Debug.SIMD
	canEdit := snap.DebugState == app.DebugStopped && snap.HistoryCursor < 0

	if !canEdit {
		s.simdEditReg = ""
		s.simdEditLane = -1
	}
	if s.simdEditReg != "" {
		for {
			ev, ok := s.simdEditInput.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				reg, lane := s.simdEditReg, s.simdEditLane
				val := strings.TrimSpace(s.simdEditInput.Text())
				s.simdEditReg = ""
				s.simdEditLane = -1
				if val != "" {
					s.ctrl.WriteSIMDLane(reg, lane, val)
				}
				break
			}
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, fmt.Sprintf("%d vec regs", len(regs)))
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionRegisters, &s.btnSIMDFmt, "Lane: "+snap.SIMDFormat.String(), p.Accent, false)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(regs) == 0 {
				return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := s.th.Label(config.SectionRegisters, font.Normal, "Start Debug to inspect live XMM/YMM/ZMM registers.")
					l.Color = p.TextMuted
					return l.Layout(gtx)
				})
			}

			for len(s.simdLaneBtns) < len(regs) {
				s.simdLaneBtns = append(s.simdLaneBtns, nil)
			}

			return material.List(s.th.Material, &s.simdList).Layout(gtx, len(regs), func(gtx layout.Context, i int) layout.Dimensions {
				r := regs[i]
				lanes := debug.DecodeSIMDLanes(r.Bytes, snap.SIMDFormat)
				for len(s.simdLaneBtns[i]) < len(lanes) {
					s.simdLaneBtns[i] = append(s.simdLaneBtns[i], widget.Clickable{})
				}
				if canEdit {
					for laneIdx := range lanes {
						if s.simdLaneBtns[i][laneIdx].Clicked(gtx) {
							s.simdEditReg = r.Name
							s.simdEditLane = laneIdx
							s.simdEditInput.SetText(lanes[laneIdx])
							gtx.Execute(key.FocusCmd{Tag: &s.simdEditInput})
						}
					}
				}

				bg := p.PanelBg
				if snap.ZebraRows && i%2 == 1 {
					bg = p.HeaderBg
				}
				nameWeight := font.Bold
				nameColor := p.Register
				mark := " "
				if r.Changed {
					mark = "*"
					nameColor = p.RegChanged
				}

				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						return fillMinRect(gtx, bg)
					},
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							children := make([]layout.FlexChild, 0, len(lanes)*2+3)
							children = append(children,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(unit.Dp(12))
									l := s.th.Label(config.SectionRegisters, font.Bold, mark)
									l.Color = p.RegChanged
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(unit.Dp(52))
									l := s.th.Label(config.SectionRegisters, nameWeight, r.Name)
									l.Color = nameColor
									return l.Layout(gtx)
								}),
							)
							for laneIdx, text := range lanes {
								if laneIdx > 0 {
									children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
								}
								children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if s.simdEditReg == r.Name && s.simdEditLane == laneIdx && canEdit {
										gtx.Constraints.Min.X = gtx.Dp(unit.Dp(72))
										gtx.Constraints.Max.X = gtx.Dp(unit.Dp(96))
										return components.TextField(gtx, s.th, config.SectionRegisters, &s.simdEditInput, text)
									}
									valFg := p.Text
									valWeight := font.Normal
									if r.Changed {
										valFg = p.RegChanged
										valWeight = font.Bold
									}
									return s.simdLaneBtns[i][laneIdx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionMemory, valWeight, text)
										l.Color = valFg
										l.MaxLines = 1
										return l.Layout(gtx)
									})
								}))
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
						})
					},
				)
			})
		}),
	)
}
