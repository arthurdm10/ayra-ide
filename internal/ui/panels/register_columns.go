package panels

import (
	"image"
	"image/color"
	"math/bits"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// regColumnModes are the columns of the register table in their usual order.
// Other per-column arrays are indexed the same way.
var regColumnModes = [...]app.RegisterFormat{app.RegFmtHex, app.RegFmtDec, app.RegFmtBin}

const regColumnBin = len(regColumnModes) - 1

// regColumns is the order of the register table's columns and which are hidden.
// A hidden column keeps only its heading, whose eye icon shows it again.
// Hidden columns come after the shown ones, the last one hidden at the end.
type regColumns struct {
	order  [len(regColumnModes)]int
	hidden [len(regColumnModes)]bool
	btns   [len(regColumnModes)]widget.Clickable
	top    bannerScroll // the banners above the table
	// compact says a short pane shows one value column, and pick which.
	compact bool
	pick    int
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
			c.click(col)
		}
	}
}

// one returns the column a short pane shows: the picked one, or the first
// shown. ok is false when every column is hidden.
func (c *regColumns) one() (col int, ok bool) {
	if !c.hidden[c.pick] {
		return c.pick, true
	}
	for _, col := range c.order {
		if !c.hidden[col] {
			return col, true
		}
	}
	return 0, false
}

// click toggles col. In a short pane, a column that is not on screen is shown
// there first.
func (c *regColumns) click(col int) {
	if c.compact {
		if one, ok := c.one(); ok && one != col && !c.hidden[col] {
			c.pick = col
			return
		}
		c.pick = col
	}
	c.toggle(col)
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
	w    [len(regColumnModes)]int
	gap  int
	hexW int // what HEX needs to draw a space in its middle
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

// hexMidpoint is where a HEX value is split in two halves for the eye.
const hexMidpoint = len("0x00000000")

// dimHexPrefixRunes returns how many leading runes of txt ("0x" plus leading
// zeros and midpoint spaces, keeping at least the final hex digit bright)
// should be dimmed for scannability.
func dimHexPrefixRunes(txt string) int {
	if len(txt) < 3 || txt[0] != '0' || txt[1] != 'x' {
		return 0
	}
	i := 2
	for i < len(txt)-1 && (txt[i] == '0' || txt[i] == ' ') {
		i++
	}
	return i
}

// paintTwoToneLabel draws l with its first dimRunes runes in dimColor and the
// remainder in l.Color, matching widget.Label's sizing and baseline. Screen
// readers get label, the value without the space drawn in its middle.
func paintTwoToneLabel(gtx layout.Context, l material.LabelStyle, label string, dimRunes int, dimColor color.NRGBA) layout.Dimensions {
	cs := gtx.Constraints
	l.Shaper.LayoutString(text.Parameters{
		Font:            l.Font,
		PxPerEm:         fixed.I(gtx.Sp(l.TextSize)),
		MaxLines:        l.MaxLines,
		MaxWidth:        cs.Max.X,
		MinWidth:        cs.Min.X,
		Locale:          gtx.Locale,
		LineHeight:      fixed.I(gtx.Sp(l.LineHeight)),
		LineHeightScale: l.LineHeightScale,
	}, l.Text)
	m := op.Record(gtx.Ops)
	viewport := image.Rectangle{Max: cs.Max}
	var padding, bounds image.Rectangle
	var baseline, runeIdx, linesSeen int
	var first bool
	var buf [32]text.Glyph
	line := buf[:0]
	batchColor := dimColor
	flush := func() {
		if len(line) == 0 {
			return
		}
		off := op.Affine(f32.AffineId().Offset(f32.Pt(float32(line[0].X)/64, float32(line[0].Y)))).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, batchColor, clip.Outline{Path: l.Shaper.Shape(line)}.Op())
		if bitmaps := l.Shaper.Bitmaps(line); bitmaps != (op.CallOp{}) {
			bitmaps.Add(gtx.Ops)
		}
		off.Pop()
		line = line[:0]
	}
	for g, ok := l.Shaper.NextGlyph(); ok; g, ok = l.Shaper.NextGlyph() {
		if l.MaxLines > 0 {
			if g.Flags&text.FlagLineBreak != 0 {
				linesSeen++
			}
			if linesSeen == l.MaxLines && g.Flags&text.FlagParagraphBreak != 0 {
				break
			}
		}
		padding.Min.X = min(padding.Min.X, g.Bounds.Min.X.Floor())
		padding.Max.X = max(padding.Max.X, (g.Bounds.Max.X - g.Advance).Ceil())
		padding.Min.Y = min(padding.Min.Y, (g.Bounds.Min.Y + g.Ascent).Floor())
		padding.Max.Y = max(padding.Max.Y, (g.Bounds.Max.Y - g.Descent).Ceil())
		box := image.Rectangle{
			Min: image.Pt(g.X.Floor(), int(g.Y)-g.Ascent.Ceil()),
			Max: image.Pt((g.X + g.Advance).Ceil(), int(g.Y)+g.Descent.Ceil()),
		}
		if !first {
			first = true
			baseline = int(g.Y)
			bounds = box
		}
		above := box.Max.Y < viewport.Min.Y
		below := box.Min.Y > viewport.Max.Y
		left := box.Max.X < viewport.Min.X
		right := box.Min.X > viewport.Max.X
		visible := !above && !below && !left && !right
		if visible {
			bounds.Min.X = min(bounds.Min.X, box.Min.X)
			bounds.Min.Y = min(bounds.Min.Y, box.Min.Y)
			bounds.Max.X = max(bounds.Max.X, box.Max.X)
			bounds.Max.Y = max(bounds.Max.Y, box.Max.Y)
		}
		col := l.Color
		if runeIdx < dimRunes {
			col = dimColor
		}
		runeIdx += int(g.Runes)
		if visible {
			if len(line) > 0 && col != batchColor {
				flush()
			}
			batchColor = col
			line = append(line, g)
		}
		if g.Flags&text.FlagLineBreak != 0 || len(line) == cap(line) || below {
			flush()
		}
		if below {
			break
		}
	}
	flush()
	call := m.Stop()
	dims := layout.Dimensions{Size: cs.Constrain(bounds.Size())}
	dims.Baseline = dims.Size.Y - baseline
	viewport.Min = viewport.Min.Add(padding.Min)
	viewport.Max = viewport.Max.Add(padding.Max)
	clipStack := clip.Rect(viewport).Push(gtx.Ops)
	semantic.LabelOp(label).Add(gtx.Ops)
	call.Add(gtx.Ops)
	clipStack.Pop()
	return dims
}

// fitRegColumns sizes the shown columns to the longest values in regs and
// reserves no width for hidden columns. When room is too small, BIN, DEC and
// HEX give way in turn, down to eight digits a line.
func (s *Shell) fitRegColumns(gtx layout.Context, regs []debug.RegisterEntry, room int) regColumnFit {
	const probe = "00000000"
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	// Changed values are bold, which can be wider.
	byteW := s.th.Label(config.SectionRegisters, font.Bold, probe).Layout(gtx).Size.X + 1
	m.Stop()

	columnW := func(runes int) int { return (runes*byteW + len(probe) - 1) / len(probe) }
	c := regColumnFit{gap: byteW / 4, hexW: columnW(hexMidpoint + len(" 00000000"))}
	visible := 0
	for col := range c.w {
		if s.regCols.hidden[col] {
			continue
		}
		visible++
		n := len(probe)
		for _, r := range regs {
			n = max(n, len(regColumnText(col, r.Value)))
			if r.Changed {
				n = max(n, len(regColumnText(col, r.PrevValue)))
			}
		}
		c.w[col] = columnW(n)
	}
	// The space in the middle of HEX is the first to give way.
	if !s.regCols.hidden[0] {
		c.w[0] = max(c.w[0], c.hexW)
	}
	over := max(visible-1, 0)*c.gap - room
	for col := range c.w {
		over += c.w[col]
	}
	shrink := func(col, least int) {
		by := max(min(over, c.w[col]-least), 0)
		c.w[col] -= by
		over -= by
	}
	if !s.regCols.hidden[0] {
		shrink(0, columnW(hexMidpoint+len("00000000")))
	}
	for col := range slices.Backward(c.w[:]) {
		if !s.regCols.hidden[col] {
			shrink(col, byteW)
		}
	}
	return c
}

// layout draws one cell per visible column in display order, each as wide as
// fit says.
func (c *regColumns) layout(gtx layout.Context, fit regColumnFit, cell func(gtx layout.Context, col int) layout.Dimensions) layout.Dimensions {
	var cells [len(regColumnModes)]layout.FlexChild
	lastVisible := -1
	for _, col := range c.order {
		if !c.hidden[col] && fit.w[col] > 0 {
			lastVisible = col
		}
	}
	n := 0
	for _, col := range c.order {
		if c.hidden[col] || fit.w[col] <= 0 {
			continue
		}
		addGap := col != lastVisible
		cells[n] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			gtx.Constraints.Max.X = min(fit.w[col], gtx.Constraints.Max.X)
			if gtx.Constraints.Max.X <= 0 {
				return layout.Dimensions{}
			}
			dims := cell(gtx, col)
			dims.Size.X = fit.w[col]
			if addGap {
				dims.Size.X += fit.gap
			}
			return dims
		})
		n++
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cells[:n]...)
}

// layoutRegValue draws v in every shown column, wrapping it rather than losing
// digits. Leading zeros in live hex values are dimmed so significant digits
// stand out.
func (s *Shell) layoutRegValue(gtx layout.Context, fit regColumnFit, v uint64, weight font.Weight, fg color.NRGBA) layout.Dimensions {
	muted := s.th.Palette.TextMuted
	return s.regCols.layout(gtx, fit, func(gtx layout.Context, col int) layout.Dimensions {
		if s.regCols.hidden[col] {
			return layout.Dimensions{}
		}
		txt := regColumnText(col, v)
		l := s.th.Label(config.SectionRegisters, weight, txt)
		l.Color = fg
		if col == 0 {
			if gtx.Constraints.Max.X >= fit.hexW {
				// One allocation for both: this runs for every register in a frame.
				both := txt[:hexMidpoint] + " " + txt[hexMidpoint:] + txt
				l.Text, txt = both[:len(txt)+1], both[len(txt)+1:]
			}
			return paintTwoToneLabel(gtx, l, txt, dimHexPrefixRunes(l.Text), muted)
		}
		return l.Layout(gtx)
	})
}
