package components

import (
	"image"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// contextMenuWidthEm is the menu's width in font sizes, so that it grows with
// the interface scale.
const contextMenuWidthEm = 14

// MenuItem is one action of a ContextMenu. Danger marks one that destroys
// something.
type MenuItem struct {
	ID, Label string
	Danger    bool
}

// ContextMenu is a list of actions that opens at a point, on top of everything
// laid out in the frame. It holds the keyboard focus while open. Escape is left
// to the owner, as in Dropdown.
type ContextMenu struct {
	open        bool
	takeFocus   bool
	at          image.Point
	items       []MenuItem
	rows        []widget.Clickable
	highlighted int
	bounds      image.Rectangle // where the last frame drew it
	focus       int
	barrier     int
}

// Show opens the menu with its corner at at, relative to where Layout is called.
func (m *ContextMenu) Show(at image.Point, items []MenuItem) {
	m.open = len(items) > 0
	m.takeFocus = m.open
	m.at = at
	m.items = items
	m.rows = make([]widget.Clickable, len(items))
	m.highlighted = 0
}

// MoveTo changes where an open menu shows, for an owner that learns the place
// only while laying out.
func (m *ContextMenu) MoveTo(at image.Point) { m.at = at }

// IsOpen reports whether the menu is showing.
func (m *ContextMenu) IsOpen() bool { return m.open }

// Close hides the menu without choosing anything.
func (m *ContextMenu) Close() { m.open = false }

// Focused reports whether the menu holds the keyboard focus.
func (m *ContextMenu) Focused(gtx layout.Context) bool { return gtx.Focused(&m.focus) }

// Update handles input and returns the ID of the item the user chose, which
// closes the menu. Call it before Layout.
func (m *ContextMenu) Update(gtx layout.Context) (string, bool) {
	if !m.open {
		return "", false
	}
	chosen := -1
	for i := range m.rows {
		if m.rows[i].Clicked(gtx) {
			chosen = i
		}
	}
	for m.open && chosen < 0 {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &m.barrier, Kinds: pointer.Press},
			key.FocusFilter{Target: &m.focus},
			key.Filter{Focus: &m.focus, Name: key.NameUpArrow},
			key.Filter{Focus: &m.focus, Name: key.NameDownArrow},
			key.Filter{Focus: &m.focus, Name: key.NameHome},
			key.Filter{Focus: &m.focus, Name: key.NameEnd},
			key.Filter{Focus: &m.focus, Name: key.NameReturn},
			key.Filter{Focus: &m.focus, Name: key.NameEnter},
			key.Filter{Focus: &m.focus, Name: key.NameSpace},
			key.Filter{Focus: &m.focus, Name: key.NameTab, Optional: key.ModShift},
			// Taken so that Gio does not move the focus sideways.
			key.Filter{Focus: &m.focus, Name: key.NameLeftArrow},
			key.Filter{Focus: &m.focus, Name: key.NameRightArrow},
		)
		if !ok {
			break
		}
		switch ev := ev.(type) {
		case pointer.Event:
			if ev.Kind == pointer.Press {
				m.open = false
			}
		case key.Event:
			if ev.State != key.Press {
				continue
			}
			switch ev.Name {
			case key.NameUpArrow:
				m.highlighted = max(m.highlighted-1, 0)
			case key.NameDownArrow:
				m.highlighted = min(m.highlighted+1, len(m.items)-1)
			case key.NameHome:
				m.highlighted = 0
			case key.NameEnd:
				m.highlighted = len(m.items) - 1
			case key.NameTab:
				m.open = false
			case key.NameReturn, key.NameEnter, key.NameSpace:
				chosen = m.highlighted
			}
		}
	}
	if m.takeFocus {
		// Not in Show or Layout: Gio only focuses a tag whose filter it has seen.
		m.takeFocus = false
		gtx.Execute(key.FocusCmd{Tag: &m.focus})
	}
	if chosen < 0 {
		return "", false
	}
	m.open = false
	return m.items[chosen].ID, true
}

// Layout draws the open menu. gtx.Constraints.Max is the area it should not
// reach below; it may be wider than the area.
func (m *ContextMenu) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection) {
	if !m.open {
		return
	}
	pad := gtx.Dp(4)
	rowH := gtx.Sp(sectionIconSize(th, sec)) + 2*pad
	sz := image.Pt(gtx.Sp(th.Section(sec).Size*contextMenuWidthEm), len(m.items)*rowH+2*pad)
	pos := image.Pt(m.at.X, min(m.at.Y, gtx.Constraints.Max.Y-sz.Y))
	m.bounds = image.Rectangle{Min: pos, Max: pos.Add(sz)}

	rec := op.Record(gtx.Ops)
	m.layoutMenu(gtx, th, sec, rowH, pad)
	op.Defer(gtx.Ops, rec.Stop())
	if m.takeFocus {
		gtx.Execute(op.InvalidateCmd{}) // for Update
	}
}

func (m *ContextMenu) layoutMenu(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, rowH, pad int) {
	p := th.Palette
	off := op.Offset(image.Pt(-dropdownBarrier, -dropdownBarrier)).Push(gtx.Ops)
	area := clip.Rect{Max: image.Pt(2*dropdownBarrier, 2*dropdownBarrier)}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.barrier)
	area.Pop()
	off.Pop()

	defer op.Offset(m.bounds.Min).Push(gtx.Ops).Pop()
	sz := m.bounds.Size()
	r := gtx.Dp(5)
	fillRoundedBox(gtx.Ops, sz, r, p.PanelBg)
	strokeInsetRoundedBox(gtx.Ops, sz, r, max(gtx.Dp(1), 1), p.Border)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &m.focus) // also keeps presses on the padding from the barrier

	for i := range m.items {
		off := op.Offset(image.Pt(pad, pad+i*rowH)).Push(gtx.Ops)
		rowGtx := gtx
		rowGtx.Constraints = layout.Exact(image.Pt(sz.X-2*pad, rowH))
		m.layoutRow(rowGtx, th, sec, i)
		off.Pop()
	}
}

func (m *ContextMenu) layoutRow(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, i int) {
	p := th.Palette
	row := &m.rows[i]
	row.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := gtx.Constraints.Max
		r := gtx.Dp(3)
		if i == m.highlighted {
			fillRoundedBox(gtx.Ops, sz, r, p.SelectionBg)
			strokeInsetRoundedBox(gtx.Ops, sz, r, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
		} else if row.Hovered() {
			fillRoundedBox(gtx.Ops, sz, r, adjustHover(p.PanelBg, p.Dark, hoverContrastDelta))
		}
		layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0 // or the text sits at the top of the row
				l := th.Label(sec, font.Normal, m.items[i].Label)
				l.Color = p.Text
				if m.items[i].Danger && i != m.highlighted { // Danger may be hard to read on SelectionBg
					l.Color = p.Danger
				}
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		})
		return layout.Dimensions{Size: sz}
	})
}
