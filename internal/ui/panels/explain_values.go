package panels

import (
	"fmt"
	"image"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
)

// explainedValues keeps the texts that explain the stop on show, so that they
// are not built for each frame. Every snapshot copies the registers, so those are
// compared by value.
type explainedValues struct {
	regs     []debug.RegisterEntry // the texts are of these
	previews []string              // beside the registers, "" for a plain number
	full     []string              // in their cards
	syscall  *debug.SyscallCall
	call     bool
	pill     string // of the banner of a call or system call, "" without one
	title    string
	args     []string
	pinned   int // 1 + the row that a click gave the focus, which shows no card for it
}

func (v *explainedValues) update(d *debug.Snapshot) {
	call := d.AtCall()
	same := slices.EqualFunc(v.regs, d.Registers, func(a, b debug.RegisterEntry) bool {
		return a.Name == b.Name && a.Value == b.Value && a.Symbol == b.Symbol && a.Class == b.Class && slices.Equal(a.Chain, b.Chain)
	})
	if same && v.syscall == d.SyscallCall && v.call == call {
		return
	}
	*v = explainedValues{regs: d.Registers, syscall: d.SyscallCall, call: call, pinned: v.pinned}
	for _, r := range d.Registers {
		v.previews = append(v.previews, r.PointerPreview())
		v.full = append(v.full, r.PointerText())
	}
	switch {
	case d.SyscallCall != nil:
		c := d.SyscallCall
		name := fmt.Sprintf("#%d", c.Number)
		if spec, ok := lang.LookupSyscall(c.Number); ok {
			name = spec.Name
		} else if d.Syscall != nil && d.Syscall.Name != "" {
			name = d.Syscall.Name
		}
		v.pill, v.title = "SYSCALL", fmt.Sprintf("%s (%d)", name, c.Number)
		if d.Syscall != nil {
			v.pill = "SYS ENTRY"
		}
		v.args = lang.DescribeSyscall(c.Number, c.Args, c.Mem)
	case call && d.Syscall == nil: // else the banner of the syscall that ended has the place
		v.pill, v.title = "CALL", "Argument registers (how many it uses is unknown)"
		v.args = callRegisters(d.Registers)
	}
}

// callRegisters lists the registers that hold integer arguments in the System V
// calling convention.
func callRegisters(regs []debug.RegisterEntry) []string {
	var out []string
	for _, name := range [...]string{"RDI", "RSI", "RDX", "RCX", "R8", "R9"} {
		i := slices.IndexFunc(regs, func(r debug.RegisterEntry) bool { return r.Name == name })
		if i < 0 {
			continue
		}
		text := fmt.Sprintf("%s=0x%x", strings.ToLower(name), regs[i].Value)
		if p := regs[i].PointerPreview(); p != "" {
			text += " " + p
		} else if n := int64(regs[i].Value); n > 9 && n < 1<<32 || n < 0 && n > -1<<32 {
			text += fmt.Sprintf(" (%d)", n)
		}
		out = append(out, text)
	}
	return out
}

// layoutCallBanner draws the call or system call about to run, or the one just
// entered, with its arguments. An argument moves to the next line as a whole.
func (s *Shell) layoutCallBanner(gtx layout.Context) layout.Dimensions {
	p, v := s.th.Palette, &s.regSplit.values
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, s.th, config.SectionRegisters, v.pill, p.PanelBg, p.Accent)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionRegisters, font.Normal, v.title)
								l.Color = p.Text
								return l.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						items := make([]layout.Widget, len(v.args))
						for i, arg := range v.args {
							items[i] = func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionRegisters, font.Normal, arg)
									l.Color = p.Text
									return l.Layout(gtx)
								})
							}
						}
						return components.Flow(gtx, 0, items...)
					}),
				)
			})
		},
	)
}

// layoutRegPreview draws what register row i points at in the room that its
// value, of size dims, leaves in the row. It never changes the height of the row.
func (s *Shell) layoutRegPreview(gtx layout.Context, tbl registerTable, i int, dims layout.Dimensions) layout.Dimensions {
	v := &s.regSplit.values
	if i >= len(v.full) || v.full[i] == "" {
		return dims
	}
	semantic.DescriptionOp(v.full[i]).Add(gtx.Ops)
	x := 0 // after the hidden columns too, which still have a heading
	for _, w := range tbl.cols.w {
		x += w + tbl.cols.gap
	}
	room := gtx.Constraints.Max.X - x
	if tbl.compact || room < 4*tbl.cols.gap { // eight characters
		return dims
	}
	defer clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Push(gtx.Ops).Pop()
	defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(room, dims.Size.Y)}
	l := s.th.Label(config.SectionRegisters, font.Normal, v.previews[i])
	l.Color = s.th.Palette.Label
	l.MaxLines = 1
	l.Layout(gtx)
	return dims
}

// layoutRegCard draws all that is known of what register row i points at below
// the row, of size row, while the pointer is on its value or the keyboard has
// brought the focus there.
func (s *Shell) layoutRegCard(gtx layout.Context, i int, row image.Point) {
	v, btn := &s.regSplit.values, &s.regValRows[i]
	focused := gtx.Focused(btn)
	if btn.Pressed() {
		v.pinned = i + 1
	} else if !focused && v.pinned == i+1 {
		v.pinned = 0
	}
	if i >= len(v.full) || v.full[i] == "" || s.regEditIdx == i || !btn.Hovered() && (!focused || v.pinned == i+1) {
		return
	}
	p := s.th.Palette
	m := op.Record(gtx.Ops)
	defer func() { op.Defer(gtx.Ops, m.Stop()) }()
	defer op.Offset(image.Pt(0, row.Y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(320))}
	layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			r := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(unit.Dp(4)))
			paint.FillShape(gtx.Ops, p.PanelBg, r.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, p.Border, clip.Stroke{Path: r.Path(gtx.Ops), Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionRegisters, font.Normal, v.full[i])
				l.Color = p.Text
				return l.Layout(gtx)
			})
		},
	)
}
