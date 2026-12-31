package panels

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

var (
	valueTypes = [...]string{app.ValueSigned, app.ValueUnsigned, app.ValueHex, app.ValueString, app.ValueArray}
	valueSizes = [...]struct {
		label string
		bytes int
	}{{"1B", 1}, {"2B", 2}, {"4B", 4}, {"8B", 8}}
)

// valuePanel is the form and the list of the watched values, above the
// watchpoints in the Watch tab. The rows have fixed tags: a slice that grows
// would move them and lose the focus.
type valuePanel struct {
	expr, count widget.Editor
	kind        string // one of valueTypes
	size        int    // bytes of an array's element
	editing     workspace.SavedValue
	err         string // why the form was refused
	submit      widget.Clickable
	cancel      widget.Clickable
	kindBtns    [len(valueTypes)]widget.Clickable
	sizeBtns    [len(valueSizes)]widget.Clickable
	rows        [app.MaxValues]widget.Clickable
	removes     [app.MaxValues]widget.Clickable
}

func (v *valuePanel) init() {
	v.kind, v.size = app.ValueHex, 8
	v.expr.SingleLine, v.expr.Submit = true, true
	v.count.SingleLine, v.count.Submit = true, true
	v.count.Filter = "0123456789"
	v.count.SetText("4")
}

// inputFocused reports whether one of the fields has the keyboard.
func (v *valuePanel) inputFocused(gtx layout.Context) bool {
	return gtx.Focused(&v.expr) || gtx.Focused(&v.count)
}

func (v *valuePanel) focused(gtx layout.Context) bool {
	return v.inputFocused(gtx) || gtx.Focused(&v.submit) || gtx.Focused(&v.cancel) ||
		anyFocused(gtx, v.kindBtns[:]) || anyFocused(gtx, v.sizeBtns[:]) || anyFocused(gtx, v.rows[:]) || anyFocused(gtx, v.removes[:])
}

// stopEditing makes the form add a new entry again.
func (v *valuePanel) stopEditing() {
	v.editing, v.err = workspace.SavedValue{}, ""
	v.expr.SetText("")
}

// edit loads e into the form, which then replaces it.
func (v *valuePanel) edit(e workspace.SavedValue) {
	v.editing, v.err, v.kind = e, "", e.Type
	if e.Type == app.ValueArray {
		v.size = e.Size
		v.count.SetText(strconv.Itoa(e.Count))
	}
	v.expr.SetText(e.Expr)
	v.expr.SetCaret(v.expr.Len(), 0)
}

// updateValues acts on what was typed and clicked, and returns the snapshot to
// draw: with the old one a changed row would show wrong for this frame.
func (s *Shell) updateValues(gtx layout.Context, snap app.StateSnapshot) app.StateSnapshot {
	v := &s.values
	focus := func(tag event.Tag) { gtx.Execute(key.FocusCmd{Tag: tag}) }
	if v.editing.Expr != "" && !slices.ContainsFunc(snap.Values, func(e app.ValueEntry) bool { return e.SavedValue == v.editing }) {
		v.stopEditing() // another folder was opened
	}
	submit := v.submit.Clicked(gtx)
	for _, ed := range [...]*widget.Editor{&v.expr, &v.count} {
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			switch ev.(type) {
			case widget.SubmitEvent:
				submit = true
			case widget.ChangeEvent:
				v.err = ""
			}
		}
	}
	for i := range v.kindBtns {
		if v.kindBtns[i].Clicked(gtx) {
			v.kind, v.err = valueTypes[i], ""
		}
	}
	for i := range v.sizeBtns {
		if v.sizeBtns[i].Clicked(gtx) {
			v.size, v.err = valueSizes[i].bytes, ""
		}
	}
	if v.cancel.Clicked(gtx) {
		v.stopEditing()
		focus(&v.expr)
	}
	for i := range snap.Values {
		if v.rows[i].Clicked(gtx) {
			v.edit(snap.Values[i].SavedValue)
			focus(&v.expr)
		}
		if v.removes[i].Clicked(gtx) {
			gone := snap.Values[i].SavedValue
			s.ctrl.RemoveValue(gone)
			if v.editing == gone {
				v.stopEditing()
			}
			// The next row takes the place and the focus of this one.
			switch last := len(snap.Values) - 1; {
			case last == 0:
				focus(&v.expr)
			case i == last:
				focus(&v.removes[i-1])
			}
			return s.ctrl.Snapshot()
		}
	}
	if !submit {
		return snap
	}
	next := workspace.SavedValue{Expr: v.expr.Text(), Type: v.kind}
	if v.kind == app.ValueArray {
		next.Count, _ = strconv.Atoi(v.count.Text()) // not a number is 0, which is refused
		next.Size = v.size
	}
	focus(&v.expr)
	if err := s.ctrl.SetValue(v.editing, next); err != nil {
		v.err = err.Error()
		return snap
	}
	v.stopEditing()
	return s.ctrl.Snapshot()
}

// valueStatus says which stop the values are of when that is not plain.
func valueStatus(snap app.StateSnapshot) string {
	switch {
	case snap.HistoryCursor >= 0:
		return "current stop, not the past one"
	case snap.DebugState == app.DebugRunning:
		return "of the last stop"
	case snap.DebugState != app.DebugStopped:
		return "read when a program stops"
	case snap.ValuesPending:
		return "reading…"
	}
	return ""
}

// layoutValueForm draws the heading of the list and the fields that add or
// change an entry.
func (s *Shell) layoutValueForm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p, v := s.th.Palette, &s.values
	const sec = config.SectionMemory
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout)
	label := func(gtx layout.Context, weight font.Weight, text string) layout.Dimensions {
		l := s.th.Label(sec, weight, text)
		l.Color = p.TextMuted
		return l.Layout(gtx)
	}
	toggle := func(btn *widget.Clickable, text string, on bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, sec, btn, text, p.Accent, on)
		}
	}
	editing := v.editing.Expr != ""
	// The buttons of the type and the size show by color alone which one is chosen,
	// so the text names it too.
	verb := "Add "
	if editing {
		verb = "Save "
	}
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return label(gtx, font.Bold, "VALUES") }),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return label(fullWidth(gtx), font.Normal, valueStatus(snap))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, sec, fmt.Sprintf("%d / %d", len(snap.Values), app.MaxValues), p.HeaderBg, p.Accent)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, s.th, sec, &v.expr, "rsi, [msg] or &msg")
					}),
					gap,
					layout.Rigid(toggle(&v.submit, verb+v.kind, false)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !editing {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, toggle(&v.cancel, "Cancel", false))
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var kinds [len(valueTypes)]layout.Widget
				for i, kind := range valueTypes {
					kinds[i] = toggle(&v.kindBtns[i], kind, v.kind == kind)
				}
				return components.Flow(gtx, unit.Dp(2), kinds[:]...)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if v.kind != app.ValueArray {
					return layout.Dimensions{}
				}
				var parts [len(valueSizes) + 2]layout.Widget
				parts[0] = func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(48)))
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return components.TextField(gtx, s.th, sec, &v.count, "1–64")
				}
				parts[1] = func(gtx layout.Context) layout.Dimensions {
					return label(gtx, font.Normal, "elements of "+strconv.Itoa(v.size)+" bytes:")
				}
				for i, sz := range valueSizes {
					parts[i+2] = toggle(&v.sizeBtns[i], sz.label, v.size == sz.bytes)
				}
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.Flow(gtx, unit.Dp(2), parts[:]...)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if v.err == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.IconLabel(gtx, s.th, sec, font.Normal, components.IconClose, v.err, p.Danger)
				})
			}),
		)
	})
}

// layoutValueRow draws entry i: a button that edits it, with the mark of a
// changed value, and one that removes it. Long values wrap, so that a cut string
// always shows that it is cut.
func (s *Shell) layoutValueRow(gtx layout.Context, snap app.StateSnapshot, i int) layout.Dimensions {
	p, e := s.th.Palette, &snap.Values[i]
	const sec = config.SectionMemory
	bg := p.PanelBg
	if snap.ZebraRows && i%2 == 1 {
		bg = p.HeaderBg
	}
	cell := func(weight float32, w layout.Widget) layout.FlexChild {
		return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(fullWidth(gtx), w)
		})
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(fullWidth(gtx), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.rowButton(gtx, &s.values.rows[i], 0, "Edit "+e.Expr, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal}.Layout(fullWidth(gtx),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									mark := " "
									if e.Changed {
										mark = "*"
									}
									gtx.Constraints.Min.X = gtx.Dp(markWidth)
									l := s.th.Label(sec, font.Bold, mark)
									l.Color = p.RegChanged
									return l.Layout(gtx)
								}),
								cell(5, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(sec, font.Bold, e.Expr)
									l.Color = p.Register
									return l.Layout(gtx)
								}),
								cell(3, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(sec, font.Normal, e.Kind)
									l.Color = p.TextMuted
									return l.Layout(gtx)
								}),
								cell(8, func(gtx layout.Context) layout.Dimensions {
									if e.Err != "" {
										return components.IconLabel(gtx, s.th, sec, font.Normal, components.IconClose, e.Err, p.Danger)
									}
									l := s.th.Label(sec, font.Normal, e.Text)
									l.Color = p.Text
									if e.Changed {
										l = s.th.Label(sec, font.Bold, e.Text)
										l.Color = p.RegChanged
									}
									if e.Text == "" {
										l.Text, l.Color = "–", p.TextMuted
									}
									return l.Layout(gtx)
								}),
							)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, s.th, sec, &s.values.removes[i], components.IconClose, "Remove "+e.Expr, p.Danger, false)
					}),
				)
			})
		},
	)
}
