package panels

import (
	"fmt"
	"image/color"
	"slices"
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

	if snap.DebugState == app.DebugStopped && snap.HistoryCursor < 0 {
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
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRSP, "RSP", p.Accent, strings.EqualFold(snap.MemoryExpr, "rsp"))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRBP, "RBP", p.Warning, strings.EqualFold(snap.MemoryExpr, "rbp"))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRIP, "RIP", p.Text, strings.EqualFold(snap.MemoryExpr, "rip"))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRSI, "RSI", p.Success, strings.EqualFold(snap.MemoryExpr, "rsi"))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMemory, &s.btnMemRDI, "RDI", p.Directive, strings.EqualFold(snap.MemoryExpr, "rdi"))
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
			if snap.DebugState != app.DebugStopped || snap.HistoryCursor >= 0 {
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

				segs, tags, hasGap := memRowSegments(mem, start, end, group, snap.Debug)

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
							ascii := ""
							if snap.MemoryASCII {
								ascii = asciiBuf.String()
							}
							return s.layoutMemRow(gtx, addrStr, segs, tags, hasGap, ascii)
						})
					},
				)
			})
		}),
	)
}

// matchRegPointers lists the pointer registers (RSP, RBP, RSI, RDI) whose value
// falls in [start, start+length), so a memory byte group can show which
// register points into it. A zero register matches nothing.
func matchRegPointers(start uint64, length int, snap debug.Snapshot) []string {
	end := start + uint64(length)
	var hits []string
	check := func(name string, val uint64) {
		if val != 0 && val >= start && val < end {
			hits = append(hits, name)
		}
	}
	check("RSP", snap.RSP)
	check("RBP", snap.RBP)
	for _, r := range snap.Registers {
		if r.Name == "RSI" || r.Name == "RDI" {
			check(r.Name, r.Value)
		}
	}
	return hits
}

// regPointerColor is the legend color of a pointer register. It tints the row
// tag and register buttons only: these colors do not reach 4.5:1 on the
// SelectionBg fill that highlights a matched byte group, so the group itself
// stays Palette.Text.
func (s *Shell) regPointerColor(name string) color.NRGBA {
	p := s.th.Palette
	switch name {
	case "RSP":
		return p.Accent
	case "RBP":
		return p.Warning
	case "RSI":
		return p.Success
	case "RDI":
		return p.Directive
	}
	return p.Text
}

// memSegment is a run of hex byte groups that share one register-pointer match set.
type memSegment struct {
	text string
	hits []string
}

// memRowSegments formats mem[start:end) as hex groups of group bytes, merging
// neighbors that no register (or the same registers) points into. It also
// returns every register that points into the row, in first-seen order, and
// whether any byte was unreadable ("??").
func memRowSegments(mem debug.MemoryRegion, start, end, group int, snap debug.Snapshot) (segs []memSegment, tags []string, hasGap bool) {
	for i := start; i < end; i += group {
		gEnd := min(i+group, end)
		var b strings.Builder
		for j := i; j < gEnd; j++ {
			if j < len(mem.Valid) && mem.Valid[j] {
				fmt.Fprintf(&b, "%02X", mem.Data[j])
			} else {
				b.WriteString("??")
				hasGap = true
			}
		}
		b.WriteByte(' ')
		hits := matchRegPointers(mem.Address+uint64(i), gEnd-i, snap)
		for _, h := range hits {
			if !slices.Contains(tags, h) {
				tags = append(tags, h)
			}
		}
		if n := len(segs); n > 0 && slices.Equal(segs[n-1].hits, hits) {
			segs[n-1].text += b.String()
		} else {
			segs = append(segs, memSegment{text: b.String(), hits: hits})
		}
	}
	return segs, tags, hasGap
}

// layoutMemRow draws one memory row: address, hex groups (a group a register
// points into is bold on a SelectionBg fill), optional ASCII, and a "[RSP,RDI]"
// tag naming those registers so the match is readable without color.
func (s *Shell) layoutMemRow(gtx layout.Context, addr string, segs []memSegment, tags []string, hasGap bool, ascii string) layout.Dimensions {
	p := s.th.Palette
	label := func(txt string, w font.Weight, c color.NRGBA) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionMemory, w, txt)
			l.Color = c
			return l.Layout(gtx)
		})
	}
	children := []layout.FlexChild{label(addr, font.Normal, p.LineNum)}
	for _, seg := range segs {
		switch {
		case len(seg.hits) > 0:
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, p.SelectionBg) },
					func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMemory, font.Bold, seg.text)
						l.Color = p.Text
						return l.Layout(gtx)
					})
			}))
		case hasGap:
			children = append(children, label(seg.text, font.Normal, p.TextMuted))
		default:
			children = append(children, label(seg.text, font.Normal, p.Text))
		}
	}
	if ascii != "" {
		children = append(children, label(ascii, font.Normal, p.TextMuted))
	}
	if len(tags) > 0 {
		children = append(children, label(" [", font.Normal, p.TextMuted))
		for i, name := range tags {
			if i > 0 {
				children = append(children, label(",", font.Normal, p.TextMuted))
			}
			children = append(children, label(name, font.Bold, s.regPointerColor(name)))
		}
		children = append(children, label("]", font.Normal, p.TextMuted))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}
