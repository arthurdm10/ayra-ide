package panels

import (
	"image"
	"image/color"
	"math/bits"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// regColumnModes are the columns of the register table in their usual order.
// Other per-column arrays are indexed the same way.
var regColumnModes = [...]app.RegisterFormat{app.RegFmtHex, app.RegFmtDec, app.RegFmtBin}

const (
	regColumnBin = len(regColumnModes) - 1
	// hiddenColumnOpacity keeps a hidden column legible but out of the way.
	hiddenColumnOpacity = 0.45
)

// regColumns is the order of the register table's columns and which are hidden.
// Hidden columns come after the shown ones, the last one hidden at the end.
type regColumns struct {
	order  [len(regColumnModes)]int
	hidden [len(regColumnModes)]bool
	btns   [len(regColumnModes)]widget.Clickable
}

// newRegColumns starts with BIN hidden: it seldom fits a panel on one line.
func newRegColumns() regColumns {
	c := regColumns{order: [...]int{0, 1, 2}}
	c.hidden[regColumnBin] = true
	return c
}

func (c *regColumns) update(gtx layout.Context) {
	for col := range c.btns {
		if c.btns[col].Clicked(gtx) {
			c.toggle(col)
		}
	}
}

// toggle hides col, moving it to the last place, or shows it, returning it to
// its usual place among the shown columns.
func (c *regColumns) toggle(col int) {
	c.hidden[col] = !c.hidden[col]
	rest := slices.DeleteFunc(slices.Clone(c.order[:]), func(o int) bool { return o == col })
	at := len(rest)
	if !c.hidden[col] {
		if i := slices.IndexFunc(rest, func(o int) bool { return c.hidden[o] || o > col }); i >= 0 {
			at = i
		}
	}
	copy(c.order[:], slices.Insert(rest, at, col))
}

// copyModes returns the formats Copy writes: the shown columns, or all of them
// when none is shown.
func (c *regColumns) copyModes() []app.RegisterFormat {
	var modes []app.RegisterFormat
	for _, col := range c.order {
		if !c.hidden[col] {
			modes = append(modes, regColumnModes[col])
		}
	}
	if len(modes) == 0 {
		return regColumnModes[:]
	}
	return modes
}

// regColumnFit holds the pixel width of each column and the gap between them.
type regColumnFit struct {
	w   [len(regColumnModes)]int
	gap int
}

// regColumnText returns the text of column col for v. BIN drops leading zero
// bytes, so that small values stay on one line in a narrow panel.
func regColumnText(col int, v uint64) string {
	txt := app.FormatRegisterValue(v, regColumnModes[col])
	if col == regColumnBin {
		zeroBytes := min(bits.LeadingZeros64(v)/8, 7)
		txt = txt[zeroBytes*len("00000000 "):]
	}
	return txt
}

// fitRegColumns sizes the columns to the longest values in regs. When room is
// too small the hidden columns give way first, down to their eye icon, then
// BIN, DEC and HEX in turn, down to eight digits a line.
func (s *Shell) fitRegColumns(gtx layout.Context, regs []debug.RegisterEntry, room int) regColumnFit {
	const probe = "00000000"
	iconW := gtx.Sp(s.th.Section(config.SectionRegisters).Size)
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	// Changed values are bold, which can be wider.
	byteW := s.th.Label(config.SectionRegisters, font.Bold, probe).Layout(gtx).Size.X + 1
	m.Stop()

	c := regColumnFit{gap: byteW / 4}
	over := 2*c.gap - room
	for col := range c.w {
		n := len(probe) // room for the heading too
		for _, r := range regs {
			n = max(n, len(regColumnText(col, r.Value)))
			if r.Changed {
				n = max(n, len(regColumnText(col, r.PrevValue)))
			}
		}
		c.w[col] = (n*byteW + len(probe) - 1) / len(probe)
		over += c.w[col]
	}
	shrink := func(col, least int) {
		by := max(min(over, c.w[col]-least), 0)
		c.w[col] -= by
		over -= by
	}
	for _, col := range slices.Backward(s.regCols.order[:]) {
		if s.regCols.hidden[col] {
			shrink(col, iconW)
		}
	}
	for col := range slices.Backward(c.w[:]) {
		if !s.regCols.hidden[col] {
			shrink(col, byteW)
		}
	}
	return c
}

// layout draws one cell per column in display order, each as wide as fit says.
func (c *regColumns) layout(gtx layout.Context, fit regColumnFit, cell func(gtx layout.Context, col int) layout.Dimensions) layout.Dimensions {
	var cells [len(regColumnModes)]layout.FlexChild
	for i, col := range c.order {
		cells[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			gtx.Constraints.Max.X = min(fit.w[col], gtx.Constraints.Max.X)
			if gtx.Constraints.Max.X <= 0 {
				return layout.Dimensions{}
			}
			dims := cell(gtx, col)
			dims.Size.X = fit.w[col]
			if i < len(cells)-1 {
				dims.Size.X += fit.gap
			}
			return dims
		})
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cells[:]...)
}

// layoutRegValue draws v in every column. A shown value wraps rather than lose
// digits; a hidden one is faded and cut to one line, so it never makes the row
// taller.
func (s *Shell) layoutRegValue(gtx layout.Context, fit regColumnFit, v uint64, weight font.Weight, fg color.NRGBA) layout.Dimensions {
	return s.regCols.layout(gtx, fit, func(gtx layout.Context, col int) layout.Dimensions {
		l := s.th.Label(config.SectionRegisters, weight, regColumnText(col, v))
		l.Color = fg
		if s.regCols.hidden[col] {
			defer paint.PushOpacity(gtx.Ops, hiddenColumnOpacity).Pop()
			l.MaxLines = 1
		}
		return l.Layout(gtx)
	})
}
