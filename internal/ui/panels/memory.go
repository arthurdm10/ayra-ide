package panels

import (
	"fmt"
	"strings"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (s *Shell) layoutMemory(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	if !s.memInputInit {
		s.memInputInit = true
		s.memInput.SingleLine = true
		s.memInput.Submit = true
		s.memInput.SetText(snap.MemoryExpr)
	}

	for {
		ev, ok := s.memInput.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			s.ctrl.JumpMemory(s.memInput.Text())
		}
	}

	if snap.DebugState == app.DebugStopped {
		if !s.memWriteInit {
			s.memWriteInit = true
			s.memWriteAddr.SetText(snap.MemoryExpr)
		}
		submitWrite := func() {
			s.ctrl.WriteMemoryExpr(s.memWriteAddr.Text(), s.memWriteHex.Text())
		}
		for {
			ev, ok := s.memWriteAddr.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				submitWrite()
			}
		}
		for {
			ev, ok := s.memWriteHex.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				submitWrite()
			}
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionMemory, &s.memInput, "rsp, 0x401000, sym")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRSP, "RSP", p.Text, strings.EqualFold(snap.MemoryExpr, "rsp"))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRBP, "RBP", p.Text, strings.EqualFold(snap.MemoryExpr, "rbp"))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRIP, "RIP", p.Text, strings.EqualFold(snap.MemoryExpr, "rip"))
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				groupBtn := func(btn *widget.Clickable, label string, n int) layout.FlexChild {
					return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, btn, label, p.Accent, snap.MemoryGroup == n)
					})
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					groupBtn(&s.btnMemG1, "1B", 1),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					groupBtn(&s.btnMemG2, "2B", 2),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					groupBtn(&s.btnMemG4, "4B", 4),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					groupBtn(&s.btnMemG8, "8B", 8),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemASCII, "ASCII", p.Text, snap.MemoryASCII)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if snap.DebugState != app.DebugStopped {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.4, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionMemory, &s.memWriteAddr, "addr/sym")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Flexed(0.6, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, config.SectionMemory, &s.memWriteHex, "de ad be ef")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemWrite, "Write", p.Accent, false)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if snap.MemoryError == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionMemory, font.Normal, snap.MemoryError)
				l.Color = p.Danger
				return l.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			mem := snap.MemoryRegion
			if len(mem.Data) == 0 {
				return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := s.th.Label(config.SectionMemory, font.Normal, "Start Debug to inspect live memory.")
					l.Color = p.TextMuted
					return l.Layout(gtx)
				})
			}

			bytesPerRow := 8
			if gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(560)) {
				bytesPerRow = 16
			}
			group := snap.MemoryGroup
			if group != 1 && group != 2 && group != 4 && group != 8 {
				group = 1
			}
			rowCount := (len(mem.Data) + bytesPerRow - 1) / bytesPerRow

			return material.List(s.th.Material, &s.memList).Layout(gtx, rowCount, func(gtx layout.Context, rowIdx int) layout.Dimensions {
				start := rowIdx * bytesPerRow
				end := min(start+bytesPerRow, len(mem.Data))
				addrStr := fmt.Sprintf("0x%016X  ", mem.Address+uint64(start))

				var hexBuf strings.Builder
				hasGap := false
				for i := start; i < end; i += group {
					gEnd := min(i+group, end)
					for j := i; j < gEnd; j++ {
						if j < len(mem.Valid) && mem.Valid[j] {
							fmt.Fprintf(&hexBuf, "%02X", mem.Data[j])
						} else {
							hexBuf.WriteString("??")
							hasGap = true
						}
					}
					hexBuf.WriteByte(' ')
				}

				var asciiBuf strings.Builder
				if snap.MemoryASCII {
					asciiBuf.WriteByte(' ')
					for i := start; i < end; i++ {
						if i >= len(mem.Valid) || !mem.Valid[i] {
							asciiBuf.WriteByte('?')
						} else if c := mem.Data[i]; c >= 0x20 && c <= 0x7e {
							asciiBuf.WriteByte(c)
						} else {
							asciiBuf.WriteByte('·')
						}
					}
				}

				bg := p.PanelBg
				if snap.ZebraRows && rowIdx%2 == 1 {
					bg = p.HeaderBg
				}
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						return fillMinRect(gtx, bg)
					},
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionMemory, font.Normal, addrStr)
									l.Color = p.LineNum
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionMemory, font.Normal, hexBuf.String())
									if hasGap {
										l.Color = p.TextMuted
									} else {
										l.Color = p.Text
									}
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if !snap.MemoryASCII {
										return layout.Dimensions{}
									}
									l := s.th.Label(config.SectionMemory, font.Normal, asciiBuf.String())
									l.Color = p.TextMuted
									return l.Layout(gtx)
								}),
							)
						})
					},
				)
			})
		}),
	)
}
