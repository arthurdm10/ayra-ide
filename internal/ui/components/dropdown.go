package components

import (
	"cmp"
	"image"
	"image/color"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const (
	dropdownWidth   = unit.Dp(220)
	dropdownMaxRows = 8
	// dropdownBarrier is how far, in pixels, the outside-click area reaches
	// from the control, whose position in the window is unknown to it.
	dropdownBarrier = 1 << 16
)

// Option is one choice of a Dropdown: the value it stands for and the text
// that shows it.
type Option struct {
	Value, Label string
}

// PlainOptions returns options whose values are their own labels.
func PlainOptions(values []string) []Option {
	out := make([]Option, len(values))
	for i, v := range values {
		out[i] = Option{Value: v, Label: v}
	}
	return out
}

// Dropdown lets the user pick one Option from a list that opens over the
// surrounding widgets. Gio has no such widget.
//
// Keyboard focus stays on the closed control while the list is open. Escape is
// left to the owner, which must call Close: the window's own Escape handler
// sees the key first.
type Dropdown struct {
	Width unit.Dp // of the control and its list; 0 means the usual width

	trigger widget.Clickable
	barrier int
	panel   int

	open        bool
	items       []Option
	rows        []widget.Clickable
	list        widget.List
	highlighted int
	visible     int // whole rows shown in the last frame
}

// Room is the free height in pixels above and below a Dropdown, used to choose
// which way its list opens and how tall it may be.
type Room struct {
	Above, Below int
}

// IsOpen reports whether the list is showing.
func (d *Dropdown) IsOpen() bool { return d.open }

// Open shows the list on the next Update, as a click on the control does.
func (d *Dropdown) Open() { d.trigger.Click() }

// Focus moves the keyboard focus to the control.
func (d *Dropdown) Focus(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: &d.trigger}) }

// Focused reports whether the control has the keyboard focus.
func (d *Dropdown) Focused(src input.Source) bool { return src.Focused(&d.trigger) }

// Close hides the list without choosing anything.
func (d *Dropdown) Close() { d.open = false }

// Update handles input and returns the value the user chose, if it differs
// from current. It calls items only when the list opens, so the list changes
// under the pointer only through SetItems. Calling Update more than
// once per frame is safe; it must run before Layout, which drops clicks.
func (d *Dropdown) Update(gtx layout.Context, items func() []Option, current string) (string, bool) {
	chosen := -1
	if d.open {
		for i := range d.rows {
			if d.rows[i].Clicked(gtx) {
				chosen = i
			}
		}
	}
	if d.trigger.Clicked(gtx) {
		// The barrier covers the control while the list is open, so a click
		// then comes from Enter or Space.
		if d.open {
			chosen = d.highlighted
		} else {
			d.show(items(), current)
			gtx.Execute(key.FocusCmd{Tag: &d.trigger})
		}
	}
	for d.open {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &d.barrier, Kinds: pointer.Press},
			key.Filter{Focus: &d.trigger, Name: key.NameUpArrow},
			key.Filter{Focus: &d.trigger, Name: key.NameDownArrow},
			key.Filter{Focus: &d.trigger, Name: key.NameHome},
			key.Filter{Focus: &d.trigger, Name: key.NameEnd},
			key.Filter{Focus: &d.trigger, Name: key.NameEnter},
			key.Filter{Focus: &d.trigger, Name: key.NameTab, Optional: key.ModShift},
			// Taken so that Gio does not move the focus sideways.
			key.Filter{Focus: &d.trigger, Name: key.NameLeftArrow},
			key.Filter{Focus: &d.trigger, Name: key.NameRightArrow},
		)
		if !ok {
			break
		}
		switch ev := ev.(type) {
		case pointer.Event:
			if ev.Kind == pointer.Press {
				d.open = false
			}
		case key.Event:
			if ev.State != key.Press {
				continue
			}
			switch ev.Name {
			case key.NameUpArrow:
				d.highlight(d.highlighted - 1)
			case key.NameDownArrow:
				d.highlight(d.highlighted + 1)
			case key.NameHome:
				d.highlight(0)
			case key.NameEnd:
				d.highlight(len(d.items) - 1)
			case key.NameTab:
				d.open = false
			case key.NameEnter:
				chosen = d.highlighted
				d.open = false
			}
		}
	}
	if chosen < 0 || chosen >= len(d.items) {
		return "", false
	}
	d.open = false
	v := d.items[chosen].Value
	return v, v != current
}

func (d *Dropdown) show(items []Option, current string) {
	if len(items) == 0 {
		return
	}
	d.open = true
	d.items = items
	d.rows = make([]widget.Clickable, len(items))
	d.list.Axis = layout.Vertical
	d.highlighted = max(slices.IndexFunc(items, func(o Option) bool { return o.Value == current }), 0)
	d.list.ScrollTo(d.highlighted)
}

// SetItems replaces the choices of an open list, for one that arrives late. The
// highlight stays on the same value, and a press not yet released is dropped, so
// it cannot choose another row. Call it after Update. It does nothing while the
// list is closed.
func (d *Dropdown) SetItems(items []Option) {
	if !d.open || len(items) == 0 {
		return
	}
	value := d.items[d.highlighted].Value
	d.items = items
	d.rows = make([]widget.Clickable, len(items))
	d.highlight(max(slices.IndexFunc(items, func(o Option) bool { return o.Value == value }), 0))
}

// highlight moves the highlight to row i, clamped to the list, and scrolls it
// into view.
func (d *Dropdown) highlight(i int) {
	d.highlighted = min(max(i, 0), len(d.items)-1)
	pos := d.list.Position
	switch {
	case d.highlighted < pos.First, d.highlighted == pos.First && pos.Offset > 0:
		d.list.ScrollTo(d.highlighted)
	case d.highlighted >= pos.First+d.visible:
		d.list.ScrollTo(d.highlighted - d.visible + 1)
	}
}

// Layout draws the control showing current, which need not be a listed option, and, when open, its list on top of
// everything laid out in the frame.
func (d *Dropdown) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, current Option, room Room) layout.Dimensions {
	p := th.Palette
	width := min(gtx.Dp(cmp.Or(d.Width, dropdownWidth)), gtx.Constraints.Max.X)
	gtx.Constraints.Min = image.Point{}
	dims := compactButtonFrame(gtx, th, &d.trigger, p.Text, false, func(gtx layout.Context, _ color.NRGBA) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, gtx.Constraints.Max.Y)}
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(9), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return dropdownText(gtx, th, sec, font.SemiBold, current.Label)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return DrawIcon(gtx, IconTreeExpanded, sectionIconSize(th, sec), p.Accent)
				}),
			)
		})
	})
	if d.open {
		// Deferred operations keep the position but escape the clip of the
		// scrolling list the control may sit in.
		m := op.Record(gtx.Ops)
		d.layoutList(gtx, th, sec, current.Value, dims.Size, room)
		op.Defer(gtx.Ops, m.Stop())
	}
	return dims
}

func (d *Dropdown) layoutList(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, current string, trigger image.Point, room Room) {
	p := th.Palette

	off := op.Offset(image.Pt(-dropdownBarrier, -dropdownBarrier)).Push(gtx.Ops)
	area := clip.Rect{Max: image.Pt(2*dropdownBarrier, 2*dropdownBarrier)}.Push(gtx.Ops)
	event.Op(gtx.Ops, &d.barrier)
	area.Pop()
	off.Pop()

	gap := gtx.Dp(unit.Dp(2))
	pad := gtx.Dp(unit.Dp(4))
	rowH := gtx.Sp(sectionIconSize(th, sec)) + 2*gtx.Dp(unit.Dp(4))
	rows, above := dropdownPlacement(len(d.items), rowH, 2*pad+gap, room)
	d.visible = rows

	sz := image.Pt(trigger.X, rows*rowH+2*pad)
	y := trigger.Y + gap
	if above {
		y = -sz.Y - gap
	}
	defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()

	r := gtx.Dp(unit.Dp(5))
	fillRoundedBox(gtx.Ops, sz, r, p.PanelBg)
	strokeInsetRoundedBox(gtx.Ops, sz, r, max(gtx.Dp(unit.Dp(1)), 1), p.Border)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &d.panel) // keeps presses on the padding from the barrier

	defer op.Offset(image.Pt(pad, pad)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(max(sz.X-2*pad, 0), rows*rowH))
	material.List(th.Material, &d.list).Layout(gtx, len(d.items), func(gtx layout.Context, i int) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
		return d.layoutRow(gtx, th, sec, i, d.items[i].Value == current)
	})
}

// dropdownPlacement returns how many whole rows of n fit and whether the list
// opens upward, which it does only when it does not fit below and there is
// more room above. extra is the height used by anything but rows.
func dropdownPlacement(n, rowH, extra int, room Room) (rows int, above bool) {
	rows = min(n, dropdownMaxRows)
	above = rows*rowH+extra > room.Below && room.Above > room.Below
	avail := room.Below
	if above {
		avail = room.Above
	}
	return max(min(rows, (avail-extra)/max(rowH, 1)), 1), above
}

// layoutRow draws one choice. A ring marks the highlighted row and a check the
// current value, so neither cue relies on color.
func (d *Dropdown) layoutRow(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, i int, isCurrent bool) layout.Dimensions {
	p := th.Palette
	row := &d.rows[i]
	return row.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.SelectedOp(isCurrent).Add(gtx.Ops)
		sz := gtx.Constraints.Max
		r := gtx.Dp(unit.Dp(3))
		if i == d.highlighted {
			fillRoundedBox(gtx.Ops, sz, r, p.SelectionBg)
			strokeInsetRoundedBox(gtx.Ops, sz, r, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
		} else if row.Hovered() {
			fillRoundedBox(gtx.Ops, sz, r, adjustHover(p.PanelBg, p.Dark, hoverContrastDelta))
		}
		layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return dropdownText(gtx, th, sec, font.Normal, d.items[i].Label)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !isCurrent {
						return layout.Dimensions{}
					}
					return DrawIcon(gtx, IconCheck, sectionIconSize(th, sec), p.Text)
				}),
			)
		})
		return layout.Dimensions{Size: sz}
	})
}

func dropdownText(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, weight font.Weight, txt string) layout.Dimensions {
	gtx.Constraints.Min.Y = 0
	l := th.Label(sec, weight, txt)
	l.Color = th.Palette.Text
	l.MaxLines = 1
	return l.Layout(gtx)
}
