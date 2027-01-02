package panels

import (
	"fmt"
	"image"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
)

type stackRowKind uint8

const (
	rowSlot   stackRowKind = iota
	rowHeader              // starts a frame
	rowGap                 // stands for the bytes left out
	rowNote                // says why there are no more frames
)

// stackRow is a row of the Stack tab, with its text ready to draw.
type stackRow struct {
	kind   stackRowKind
	text   string // header, gap or note text; "rsp+0x18  " and the room that right-aligns hex for a slot
	hex    string // value as the row shows it
	label  string // what the slot holds; "current" or "caller" for a header
	mark   string // the registers that point at the slot
	role   string // label and mark
	symbol string
	chain  string // where the value points
	addr   uint64
	value  uint64
	danger bool             // drawn with an icon and in the danger color
	frame  int              // index in Snapshot.Frames, -1 without one
	slot   int              // index in Snapshot.Stack, -1 when beyond it
	nth    int              // among the slot rows; picks the Clickables and the stripe
	guard  debug.StackGuard // what the row's Guard button guards; zero without one
}

// stackView keeps the rows of the Stack tab from one frame to the next. Every
// snapshot copies the stack, so it is compared by value.
type stackView struct {
	of     debug.Snapshot // the parts that the rows were built from
	rows   []stackRow
	clicks []widget.Clickable // one for each slot row
	guards []widget.Clickable // the Guard buttons, by the same index
}

func (v *stackView) update(d *debug.Snapshot) {
	if sameStack(&v.of, d) {
		return
	}
	v.of = debug.Snapshot{WordSize: d.WordSize, RSP: d.RSP, RBP: d.RBP, Stack: d.Stack, Frames: d.Frames, FramesReason: d.FramesReason}
	v.rows = buildStackRows(d)
	for len(v.clicks) < len(v.rows) {
		v.clicks = append(v.clicks, widget.Clickable{})
		v.guards = append(v.guards, widget.Clickable{})
	}
}

func sameStack(a, b *debug.Snapshot) bool {
	return a.WordSize == b.WordSize && a.RSP == b.RSP && a.RBP == b.RBP && a.FramesReason == b.FramesReason &&
		slices.EqualFunc(a.Stack, b.Stack, func(x, y debug.StackSlot) bool {
			return x.Address == y.Address && x.Value == y.Value && x.Symbol == y.Symbol &&
				x.Class == y.Class && slices.Equal(x.Chain, y.Chain)
		}) &&
		slices.EqualFunc(a.Frames, b.Frames, func(x, y debug.CallFrame) bool {
			return x.Func == y.Func && x.Entry == y.Entry && x.Low == y.Low && x.ReturnSlot == y.ReturnSlot &&
				x.ReturnAddr == y.ReturnAddr && x.ReturnSym == y.ReturnSym && x.Found == y.Found &&
				x.Outermost == y.Outermost && x.Overwritten == y.Overwritten && slices.Equal(x.Slots, y.Slots)
		})
}

// buildStackRows lists the slots of each frame under a header, then the other
// slots read. A return address has a row even when it is beyond those.
func buildStackRows(d *debug.Snapshot) []stackRow {
	if len(d.Stack) == 0 {
		return nil
	}
	rows := make([]stackRow, 0, len(d.Stack)+3*len(d.Frames)+1)
	base := d.Stack[0].Address
	reg, word := app.StackPointer(d.WordSize)
	end := base + word*uint64(len(d.Stack))
	next := base // the first address without a row
	nth := 0
	addSlot := func(frame int, l debug.SlotLabel) {
		if l.Addr > next {
			rows = append(rows, stackRow{kind: rowGap, text: fmt.Sprintf("… %d bytes not shown", l.Addr-next), frame: frame, slot: -1})
		}
		next = l.Addr + word
		hex := fmt.Sprintf("0x%X", l.Value)
		r := stackRow{
			// An address of the program has up to 12 digits.
			text: fmt.Sprintf("%-9s %*s", fmt.Sprintf("%s+0x%02x", reg, l.Addr-base), max(len("0x7FFFFFFFFFFF")-len(hex), 0), ""), hex: hex,
			addr: l.Addr, value: l.Value, frame: frame, slot: -1, nth: nth,
		}
		nth++
		if frame >= 0 {
			f := &d.Frames[frame]
			r.label, r.danger = slotText(f, l)
			r.guard = slotGuard(f, l)
		}
		if len(d.Frames) > 0 {
			r.mark = registerMark(d, l.Addr)
		}
		r.role = strings.TrimSpace(r.label + "  " + r.mark)
		if off := l.Addr - base; off%word == 0 && l.Addr < end {
			r.slot = int(off / word)
			// The label of a return address says all that these would.
			if s := d.Stack[r.slot]; l.Kind != debug.SlotReturn || r.danger {
				r.chain = stackChain(s)
				if s.Symbol != "" {
					r.symbol = "  <" + s.Symbol + ">"
				}
			}
		}
		rows = append(rows, r)
	}

	for i := range d.Frames {
		f := &d.Frames[i]
		header := stackRow{kind: rowHeader, text: f.Func, label: "caller", frame: i, slot: -1}
		if f.Func == "" {
			header.text = "called through a pointer"
		}
		if i == 0 {
			header.label = "current"
		}
		rows = append(rows, header)
		for _, l := range f.Slots {
			if l.Addr < end || l.Addr == f.ReturnSlot {
				addSlot(i, l)
			}
		}
		if !f.Outermost && f.ReturnSlot >= next {
			addSlot(i, debug.SlotLabel{Addr: f.ReturnSlot, Value: f.Found, Kind: debug.SlotReturn})
		}
	}
	if d.FramesReason != "" {
		rows = append(rows, stackRow{kind: rowNote, text: "Frames: " + d.FramesReason, frame: -1, slot: -1})
	}
	for _, s := range d.Stack {
		if s.Address >= next {
			addSlot(-1, debug.SlotLabel{Addr: s.Address, Value: s.Value})
		}
	}
	return rows
}

// stackChain is where a slot points, with the kind of memory last: a narrow pane
// cuts the end, and the text pointed at says more.
func stackChain(s debug.StackSlot) string {
	chain := s.TelescopeText()
	class := " [" + s.Class + "]"
	if to, ok := strings.CutPrefix(chain, class+" →"); ok {
		return " →" + to + class
	}
	return chain
}

// slotText is the label of a slot of f, and whether it reports damage.
func slotText(f *debug.CallFrame, l debug.SlotLabel) (label string, danger bool) {
	switch l.Kind {
	case debug.SlotLocal:
		return "local", false
	case debug.SlotSaved:
		if l.Changed {
			return "saved " + l.Reg + ", changed since the last stop", false
		}
		return "saved " + l.Reg, false
	case debug.SlotPushed:
		return "pushed " + l.Reg, false
	case debug.SlotArgc:
		return "argc", false
	case debug.SlotReturn:
		to := f.ReturnSym
		if to == "" {
			to = fmt.Sprintf("0x%x", f.ReturnAddr)
		}
		if f.Overwritten {
			return "OVERWRITTEN, was " + to + " at the last stop", true
		}
		return "returns to " + to, false
	default:
		return "unknown", false
	}
}

// slotGuard is the guard for a slot of f that a function relies on, the zero value
// for any other. A guard needs a function that was identified.
func slotGuard(f *debug.CallFrame, l debug.SlotLabel) debug.StackGuard {
	g := debug.StackGuard{Slot: l.Addr, Entry: f.Entry, ReturnSlot: f.ReturnSlot, Func: f.Func}
	switch {
	case f.Func == "" || f.Outermost:
		return debug.StackGuard{}
	case l.Kind == debug.SlotReturn:
		g.What = "return address"
	case l.Kind == debug.SlotSaved:
		g.What = "saved " + l.Reg
	default:
		return debug.StackGuard{}
	}
	return g
}

func registerMark(d *debug.Snapshot, addr uint64) string {
	var regs []string
	if addr == d.RSP {
		regs = append(regs, "rsp")
	}
	if addr == d.RBP {
		regs = append(regs, "rbp")
	}
	if len(regs) == 0 {
		return ""
	}
	return "← " + strings.Join(regs, ", ")
}

func (s *Shell) layoutStack(gtx layout.Context, d *debug.Snapshot, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	s.stack.update(d)
	rows := s.stack.rows
	if len(rows) == 0 {
		return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return components.Card(gtx, s.th, p.Bg, p.Border, func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionStack, font.Bold, "Return-Address Guard Ready")
							l.Color = p.Success
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionStack, font.Normal, "Start Debug to inspect live stack frames.")
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
					)
				})
			})
		})
	}

	return material.List(s.th.Material, &s.stackList).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		row := &rows[i]
		bg := p.PanelBg
		if snap.ZebraRows && row.kind == rowSlot && row.nth%2 == 1 {
			bg = p.HeaderBg
		}
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				return fillMinRect(gtx, bg)
			},
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					switch row.kind {
					case rowSlot:
						return s.layoutStackSlot(gtx, row, canGuard(snap), snap.Watchpoints)
					case rowHeader:
						return s.layoutStackHeader(gtx, row)
					default:
						l := s.th.Label(config.SectionStack, font.Normal, row.text)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}
				})
			},
		)
	})
}

func (s *Shell) layoutStackHeader(gtx layout.Context, row *stackRow) layout.Dimensions {
	p := s.th.Palette
	pillBg, pillFg := p.HeaderBg, p.TextMuted
	tag := "CALLER"
	if row.frame == 0 {
		pillBg, pillFg = p.Accent, p.Bg
		tag = "CURRENT"
	}
	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return components.Card(gtx, s.th, p.Bg, p.Border, func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionStack, font.Bold, row.text)
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionStack, tag, pillBg, pillFg)
					}),
				)
			})
		})
	})
}

// canGuard reports whether the stack shown is that of the paused program, not one
// from the past.
func canGuard(snap app.StateSnapshot) bool {
	return snap.DebugState == app.DebugStopped && snap.HistoryCursor < 0
}

func (s *Shell) layoutStackSlot(gtx layout.Context, row *stackRow, live bool, watches []debug.Watchpoint) layout.Dimensions {
	p := s.th.Palette
	offset, text := p.LineNum, p.Text
	switch {
	case row.danger:
		text = p.Danger
	case row.nth == 0:
		offset, text = p.Accent, p.Accent
	}
	role := func(gtx layout.Context) layout.Dimensions {
		if row.role == "" {
			return layout.Dimensions{}
		}
		return layout.Inset{Left: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if row.danger {
				return components.IconLabel(gtx, s.th, config.SectionStack, font.Normal, components.IconClose, row.role, text)
			}
			l := s.th.Label(config.SectionStack, font.Normal, row.role)
			l.Color = text
			return l.Layout(gtx)
		})
	}

	symbol := func(gtx layout.Context) layout.Dimensions {
		if row.symbol == "" {
			return layout.Dimensions{}
		}
		l := s.th.Label(config.SectionStack, font.Normal, row.symbol)
		l.Color = p.Label
		l.MaxLines = 1
		return l.Layout(gtx)
	}
	chain := func(gtx layout.Context) layout.Dimensions {
		if row.chain == "" {
			return layout.Dimensions{}
		}
		l := s.th.Label(config.SectionStack, font.Normal, row.chain)
		l.Color = s.pointerClassColor(s.stack.of.Stack[row.slot].Class)
		l.MaxLines = 1
		return l.Layout(gtx)
	}

	part := gtx
	part.Constraints.Min = image.Point{}
	var guard layout.Dimensions
	m := op.Record(gtx.Ops)
	if row.guard != (debug.StackGuard{}) {
		guard = layout.Inset{Left: unit.Dp(14)}.Layout(part, func(gtx layout.Context) layout.Dimensions {
			label, set := "Guard", slices.ContainsFunc(watches, func(w debug.Watchpoint) bool { return w.Spec.Guard == row.guard })
			if set {
				label = "Guarded"
			}
			return components.CompactButton(gtx, s.th, config.SectionStack, &s.stack.guards[row.nth], label, p.Accent, set)
		})
	}
	drawGuard := m.Stop()
	button := func(gtx layout.Context) layout.Dimensions {
		if live { // without it the room stays, so that a step does not move the rows
			drawGuard.Add(gtx.Ops)
		}
		return guard
	}

	m = op.Record(gtx.Ops)
	value := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(part,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, row.text)
			l.Color = offset
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.stack.clicks[row.nth].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionStack, font.Normal, row.hex)
				l.Color = text
				return l.Layout(gtx)
			})
		}),
	)
	drawValue := m.Stop()
	// A label needs room for its longest word, about a third of the value's width.
	room := gtx.Constraints.Max.X - value.Size.X
	beside := room >= value.Size.X/3
	if beside && row.role != "" && (row.symbol != "" || row.chain != "" || guard.Size.X > 0) {
		// It goes under the value rather than squeeze the rest.
		m := op.Record(gtx.Ops)
		part.Constraints.Max.X = 1 << 20
		beside = role(part).Size.X+symbol(part).Size.X+chain(part).Size.X+guard.Size.X <= room
		m.Stop()
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(layout.Context) layout.Dimensions {
					drawValue.Add(gtx.Ops)
					return value
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !beside {
						return layout.Dimensions{}
					}
					return role(gtx)
				}),
				layout.Rigid(symbol),
				layout.Rigid(chain),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !beside {
						return layout.Dimensions{}
					}
					return button(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if beside {
				return layout.Dimensions{}
			}
			return components.Flow(gtx, 0, role, button)
		}),
	)
}
