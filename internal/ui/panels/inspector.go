package panels

import (
	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/ui/components"
	"fmt"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

var (
	placeholderFlagEntries = []debug.FlagEntry{
		{Name: "CF"}, {Name: "PF"}, {Name: "AF"}, {Name: "ZF"},
		{Name: "SF"}, {Name: "DF"}, {Name: "OF"},
	}
	placeholderRegEntries = []debug.RegisterEntry{
		{Name: "RAX"}, {Name: "RBX"}, {Name: "RCX"}, {Name: "RDX"},
		{Name: "RSI"}, {Name: "RDI"}, {Name: "RBP"}, {Name: "RSP"},
		{Name: "R8"}, {Name: "R9"}, {Name: "R10"}, {Name: "R11"},
		{Name: "R12"}, {Name: "R13"}, {Name: "R14"}, {Name: "R15"},
		{Name: "RIP"},
	}
)

func (s *Shell) layoutInspectorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	dbg := snap.Debug

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				// RFLAGS section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "RFLAGS", "Decoded CPU Flags")
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutFlagsStrip(gtx, dbg.Flags)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),

				// Registers section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "Idle — click Debug"
					if snap.DebugState != app.DebugIdle {
						sub = fmt.Sprintf("RIP 0x%x", dbg.RIP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "REGISTERS", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.62, func(gtx layout.Context) layout.Dimensions {
					return s.layoutRegisters(gtx, dbg.Registers, snap.ShowDecimal)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),

				// Stack section
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "RSP"
					if dbg.RSP != 0 {
						sub = fmt.Sprintf("RSP 0x%x", dbg.RSP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionStack, "STACK", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(0.38, func(gtx layout.Context) layout.Dimensions {
					return s.layoutStack(gtx, dbg.Stack)
				}),
			)
		},
	)
}

func (s *Shell) layoutFlagsStrip(gtx layout.Context, flags []debug.FlagEntry) layout.Dimensions {
	p := s.th.Palette
	if len(flags) == 0 {
		flags = placeholderFlagEntries
	}

	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(flags)*2)
		for i, f := range flags {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := p.FlagOffBg, p.FlagOffFg
				if f.Set {
					bg, fg = p.FlagOnBg, p.FlagOnFg
				}
				if f.Changed {
					fg = p.RegChanged
				}
				return components.Pill(gtx, s.th, config.SectionRegisters, f.Name, bg, fg)
			}))
			if i < len(flags)-1 {
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout))
			}
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (s *Shell) layoutRegisters(gtx layout.Context, regs []debug.RegisterEntry, showDecimal bool) layout.Dimensions {
	p := s.th.Palette
	if len(regs) == 0 {
		regs = placeholderRegEntries
	}

	regNameMinW := gtx.Dp(unit.Dp(float32(s.th.Section(config.SectionRegisters).Size) * 3.8))

	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.regList).Layout(gtx, len(regs), func(gtx layout.Context, i int) layout.Dimensions {
			r := regs[i]
			valStr := fmt.Sprintf("0x%016X", r.Value)
			if showDecimal {
				valStr = fmt.Sprintf("%d", int64(r.Value))
			}
			valColor := p.Text
			if r.Changed {
				valColor = p.RegChanged
			}

			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = min(regNameMinW, gtx.Constraints.Max.X)
						l := s.th.Label(config.SectionRegisters, font.Bold, r.Name)
						l.Color = p.Register
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, valStr)
						l.Color = valColor
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !r.Changed {
							return layout.Dimensions{}
						}
						return components.IconPill(gtx, s.th, config.SectionRegisters, components.IconDelta, p.HeaderBg, p.RegChanged)
					}),
				)
			})
		})
	})
}

func (s *Shell) layoutStack(gtx layout.Context, slots []debug.StackSlot) layout.Dimensions {
	p := s.th.Palette
	if len(slots) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, "Start Debug to inspect live stack frames.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}

	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.stackList).Layout(gtx, len(slots), func(gtx layout.Context, i int) layout.Dimensions {
			slot := slots[i]
			row := fmt.Sprintf("[rsp+0x%02x]  0x%016X", slot.Offset, slot.Value)
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionStack, font.Normal, row)
				if i == 0 {
					l.Color = p.Accent
				} else {
					l.Color = p.Text
				}
				return l.Layout(gtx)
			})
		})
	})
}
