package panels

import (
	"image"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// CommandPalette is the modal that lists every command, filters them as the
// user types, and returns the one the user picks. It is the keyboard route to
// commands that have no shortcut.
type CommandPalette struct {
	open     bool
	focus    bool
	input    widget.Editor
	list     widget.List
	rows     []widget.Clickable
	matches  []app.Command
	query    string
	selected int

	scrimTag bool
	panelTag bool
}

// NewCommandPalette returns a closed palette.
func NewCommandPalette() *CommandPalette {
	p := &CommandPalette{rows: make([]widget.Clickable, len(app.Commands()))}
	p.input.SingleLine = true
	p.input.Submit = true
	p.list.Axis = layout.Vertical
	return p
}

// Open shows the palette with an empty query, the first command selected and
// keyboard focus in the query field.
func (p *CommandPalette) Open() {
	p.open = true
	p.focus = true
	p.input.SetText("")
	p.query = ""
	p.selected = 0
	p.matches = app.FilterCommands(app.Commands(), "")
	p.list.ScrollTo(0)
}

// Close hides the palette without running anything.
func (p *CommandPalette) Close() { p.open = false }

// IsOpen reports whether the palette is showing.
func (p *CommandPalette) IsOpen() bool { return p.open }

var paletteKeys = []key.Name{key.NameUpArrow, key.NameDownArrow}

// pick returns the highlighted command, if any.
func (p *CommandPalette) pick() (app.CommandID, bool) {
	if p.selected < 0 || p.selected >= len(p.matches) {
		return "", false
	}
	return p.matches[p.selected].ID, true
}

// Layout draws the palette over the window and returns the command the user
// chose with Enter or a click. Up and Down are read before the query field is
// laid out, so the field never swallows them as caret moves. preset selects
// the keys shown beside each command.
func (p *CommandPalette) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, preset string) (app.CommandID, bool) {
	if !p.open {
		return "", false
	}
	if p.focus {
		p.focus = false
		gtx.Execute(key.FocusCmd{Tag: &p.input})
	}

	var chosen app.CommandID
	picked := false
	filters := make([]event.Filter, len(paletteKeys))
	for i, n := range paletteKeys {
		filters[i] = key.Filter{Focus: &p.input, Name: n}
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameUpArrow:
			p.selected = max(p.selected-1, 0)
			p.scrollToSelected()
		case key.NameDownArrow:
			p.selected = min(p.selected+1, max(len(p.matches)-1, 0))
			p.scrollToSelected()
		}
	}
	submitted := false
	for {
		ev, ok := p.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	if q := p.input.Text(); q != p.query {
		p.query = q
		p.matches = app.FilterCommands(app.Commands(), q)
		p.selected = 0
		p.list.ScrollTo(0)
	}
	if submitted {
		if id, ok := p.pick(); ok {
			chosen, picked = id, true
		}
	}
	for i := range p.matches {
		if p.rows[i].Clicked(gtx) {
			chosen, picked = p.matches[i].ID, true
		}
	}

	layout.Stack{Alignment: layout.N}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &p.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &p.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(64)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return p.layoutDialog(gtx, th, preset)
			})
		}),
	)
	return chosen, picked
}

// scrollToSelected keeps the highlighted row inside the visible window.
func (p *CommandPalette) scrollToSelected() {
	first, count := p.list.Position.First, p.list.Position.Count
	switch {
	case p.selected < first:
		p.list.ScrollTo(p.selected)
	case count > 0 && p.selected >= first+count-1:
		p.list.ScrollTo(min(p.selected-count+2, p.selected))
	}
}

func (p *CommandPalette) layoutDialog(gtx layout.Context, th *uitheme.ResolvedTheme, preset string) layout.Dimensions {
	pal := th.Palette
	width := min(gtx.Dp(unit.Dp(560)), max(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)), 0))
	gtx.Constraints.Min = image.Pt(width, 0)
	gtx.Constraints.Max.X = width
	gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(unit.Dp(420)))

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2))
			drainPointerEvents(gtx, &p.panelTag)
			stack := rr.Push(gtx.Ops)
			event.Op(gtx.Ops, &p.panelTag)
			paint.ColorOp{Color: pal.PanelBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			stack.Pop()
			strokeW := float32(max(gtx.Dp(unit.Dp(1)), 1))
			paint.FillShape(gtx.Ops, pal.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op())
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, th, config.SectionMenu, &p.input, "Type a command…")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if len(p.matches) == 0 {
							l := th.Label(config.SectionMenu, font.Normal, "No matching command")
							l.Color = pal.TextMuted
							return l.Layout(gtx)
						}
						return material.List(th.Material, &p.list).Layout(gtx, len(p.matches), func(gtx layout.Context, i int) layout.Dimensions {
							return p.layoutRow(gtx, th, preset, i)
						})
					}),
				)
			})
		},
	)
}

// layoutRow draws one command: its title and, muted, its key under preset. The
// selected row gets a background and a ring so the cue does not rely on color.
func (p *CommandPalette) layoutRow(gtx layout.Context, th *uitheme.ResolvedTheme, preset string, i int) layout.Dimensions {
	pal := th.Palette
	cmd := p.matches[i]
	return p.rows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				if i == p.selected {
					paint.FillShape(gtx.Ops, pal.SelectionBg, clip.Rect{Max: sz}.Op())
					strokeInsetRect(gtx.Ops, sz, max(gtx.Dp(th.FocusRingWidth), 1), pal.FocusRing)
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionMenu, font.Normal, cmd.Title)
							l.Color = pal.Text
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							k := app.KeyFor(preset, cmd.ID)
							if k == "" {
								return layout.Dimensions{}
							}
							l := th.Label(config.SectionMenu, font.Normal, k)
							// TextMuted on SelectionBg misses 4.5:1, so the selected
							// row's key uses Text.
							l.Color = pal.TextMuted
							if i == p.selected {
								l.Color = pal.Text
							}
							return l.Layout(gtx)
						}),
					)
				})
			},
		)
	})
}
