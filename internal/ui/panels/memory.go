package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (s *Shell) layoutMemory(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	if !s.memInputInit {
		s.memInputInit = true
		s.memCtl.Axis = layout.Vertical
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
			return s.layoutMemControls(gtx, snap)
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

			group := snap.MemoryGroup
			if group != 1 && group != 2 && group != 4 && group != 8 {
				group = 1
			}
			list := material.List(s.th.Material, &s.memList)
			rowInset := layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(10), Right: unit.Dp(10)}
			room := gtx.Constraints.Max.X - gtx.Dp(list.Width()) - gtx.Dp(rowInset.Left) - gtx.Dp(rowInset.Right)
			cols := s.memColumns(gtx, room)
			bytesPerRow, showASCII := memRowFit(cols, group, snap.MemoryASCII)
			rowCount := (len(mem.Data) + bytesPerRow - 1) / bytesPerRow

			return list.Layout(gtx, rowCount, func(gtx layout.Context, rowIdx int) layout.Dimensions {
				start := rowIdx * bytesPerRow
				end := min(start+bytesPerRow, len(mem.Data))
				addrStr := fmt.Sprintf("0x%016X  ", mem.Address+uint64(start))

				segs, tags, hasGap, changed := memRowSegments(mem, snap.MemoryChanged, start, end, group, snap.Debug)
				if changed {
					// As with registers, "*" says it without color.
					addrStr = strings.TrimSuffix(addrStr, "  ") + "* "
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
						return rowInset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							ascii := ""
							if showASCII {
								ascii = memASCII(mem, start, end)
							}
							if len(tags) > 0 {
								// The tag says without color which register points
								// here, so it goes before the ASCII, but never cut.
								free := cols - len(addrStr) - len(" []") - len(strings.Join(tags, ","))
								for _, seg := range segs {
									free -= len(seg.text)
								}
								if free < utf8.RuneCountInString(ascii) {
									ascii = ""
								}
								if free < 0 {
									tags = nil
								}
							}
							return s.layoutMemRow(gtx, addrStr, segs, tags, hasGap, ascii)
						})
					},
				)
			})
		}),
	)
}

// memMinRows is how many memory rows the controls have to leave room for before
// they show one row at a time.
const memMinRows = 3

// layoutMemControls lays out the address, grouping and write rows. In a pane too
// short for them and memMinRows memory rows they take the height of one, and
// scroll. They are all laid out even then: a control out of view would lose the
// keyboard focus otherwise.
func (s *Shell) layoutMemControls(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	rows := [...]layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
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
		},
		func(gtx layout.Context) layout.Dimensions {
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
		},
		func(gtx layout.Context) layout.Dimensions {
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
		},
	}

	content := gtx
	content.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, 1<<20)}
	var bottoms [len(rows)]int
	height := 0
	m := op.Record(gtx.Ops)
	for i, row := range rows {
		off := op.Offset(image.Pt(0, height)).Push(gtx.Ops)
		height += row(content).Size.Y
		off.Pop()
		bottoms[i] = height
	}
	controls := m.Stop()

	focus, focusRow := s.memControlFocus(gtx)
	memRow := gtx.Sp(s.th.Section(config.SectionMemory).LineHeight) + gtx.Dp(2)
	if gtx.Constraints.Max.Y-height < memMinRows*memRow {
		gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, bottoms[0])
	} else {
		focus = nil // nothing to reveal until the pane gets short
	}

	list := material.List(s.th.Material, &s.memCtl)
	list.AnchorStrategy = material.Overlay
	list.Track.MinorPadding = unit.Dp(1) // fits the right inset of the rows
	dims := list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		controls.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
	})

	// Only a change of focus moves the rows, so that the wheel can still scroll
	// away from a focused control. It comes after the list, which has then taken
	// the scroll that Gio sends to reveal the focus: that one can cut the ring.
	if focus != s.memCtlFocus {
		s.memCtlFocus = focus
		if focus != nil {
			s.memCtl.Position.Offset = bottoms[focusRow] - dims.Size.Y
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	return dims
}

// memControlFocus returns the memory control that has the keyboard focus, or
// nil, and its row in layoutMemControls.
func (s *Shell) memControlFocus(gtx layout.Context) (tag event.Tag, row int) {
	for row, tags := range [...][]event.Tag{
		{&s.memInput, &s.btnMemRSP, &s.btnMemRBP, &s.btnMemRIP, &s.btnMemRSI, &s.btnMemRDI},
		{&s.btnMemG1, &s.btnMemG2, &s.btnMemG4, &s.btnMemG8, &s.btnMemASCII},
		{&s.memWriteAddr, &s.memWriteHex, &s.btnMemWrite},
	} {
		for _, tag := range tags {
			if gtx.Focused(tag) {
				return tag, row
			}
		}
	}
	return nil, 0
}

// memRowFit chooses how many bytes a memory row shows in cols characters, and
// whether its ASCII column fits as well. Hex matters more: ASCII is given up
// before the row goes below 8 bytes. The result is never less than group, so a
// row holds whole groups even where it cannot fit.
func memRowFit(cols, group int, ascii bool) (bytesPerRow int, showASCII bool) {
	fits := func(n int, ascii bool) bool {
		w := len("0x0000000000000000  ") + n/group*(2*group+1)
		if ascii {
			w += 1 + n
		}
		return n >= group && w <= cols
	}
	switch {
	case ascii && fits(16, true):
		return 16, true
	case !ascii && fits(16, false):
		return 16, false
	case ascii && fits(8, true):
		return 8, true
	case fits(8, false):
		return 8, false
	case ascii && fits(4, true):
		return 4, true
	}
	return max(4, group), false
}

// memColumns returns how many characters of the monospaced memory font fit in
// width pixels. It measures a run of them: one alone rounds up by as much as a
// pixel, which over a whole row costs several columns.
func (s *Shell) memColumns(gtx layout.Context, width int) int {
	const run = "00000000000000000000"
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	w := s.th.Label(config.SectionMemory, font.Normal, run).Layout(gtx).Size.X
	m.Stop()
	return width * len(run) / max(w, 1)
}

// memASCII renders mem[start:end) as text after one space: "·" stands for a
// byte with no printable form and "?" for an unreadable one.
func memASCII(mem debug.MemoryRegion, start, end int) string {
	var b strings.Builder
	b.WriteByte(' ')
	for i := start; i < end; i++ {
		if i >= len(mem.Valid) || !mem.Valid[i] {
			b.WriteByte('?')
		} else if c := mem.Data[i]; c >= 0x20 && c <= 0x7e {
			b.WriteByte(c)
		} else {
			b.WriteRune('·')
		}
	}
	return b.String()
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

// memSegment is a run of hex byte groups that share one register-pointer match
// set and are all changed or all unchanged.
type memSegment struct {
	text    string
	hits    []string
	changed bool
}

// memRowSegments formats mem[start:end) as hex groups of group bytes, merging
// neighbors that no register (or the same registers) points into. It also
// returns every register that points into the row, in first-seen order, whether
// any byte was unreadable ("??"), and whether any is marked in changed, which is
// parallel to mem.Data or nil.
func memRowSegments(mem debug.MemoryRegion, changed []bool, start, end, group int, snap debug.Snapshot) (segs []memSegment, tags []string, hasGap, rowChanged bool) {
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
		mark := gEnd <= len(changed) && slices.Contains(changed[i:gEnd], true)
		rowChanged = rowChanged || mark
		if n := len(segs); n > 0 && segs[n-1].changed == mark && slices.Equal(segs[n-1].hits, hits) {
			segs[n-1].text += b.String()
		} else {
			segs = append(segs, memSegment{text: b.String(), hits: hits, changed: mark})
		}
	}
	return segs, tags, hasGap, rowChanged
}

// layoutMemRow draws one memory row: address, hex groups (a group a register
// points into is bold on a SelectionBg fill, else a changed one is bold in the
// changed-register color), optional ASCII, and a "[RSP,RDI]"
// tag naming those registers so the match is readable without color.
func (s *Shell) layoutMemRow(gtx layout.Context, addr string, segs []memSegment, tags []string, hasGap bool, ascii string) layout.Dimensions {
	p := s.th.Palette
	label := func(txt string, w font.Weight, c color.NRGBA) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionMemory, w, txt)
			l.Color = c
			l.MaxLines = 1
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
						l.MaxLines = 1
						return l.Layout(gtx)
					})
			}))
		case seg.changed:
			children = append(children, label(seg.text, font.Bold, p.RegChanged))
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
