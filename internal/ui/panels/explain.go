package panels

import (
	"cmp"
	"image"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// explainTone says how a row of the dialog is marked. Warnings and errors also
// get an icon, so that they do not rely on color.
type explainTone uint8

const (
	explainPlain explainTone = iota
	explainMuted
	explainWarning
	explainError
)

// explainRow is one paragraph of the dialog, or one line of the prompt or answer.
type explainRow struct {
	text    string
	section config.FontSection
	weight  font.Weight
	tone    explainTone
}

// explainKeys scroll the text whichever button has the focus.
var explainKeys = []event.Filter{
	key.Filter{Name: key.NameUpArrow},
	key.Filter{Name: key.NameDownArrow},
	key.Filter{Name: key.NamePageUp},
	key.Filter{Name: key.NamePageDown},
}

// ExplainDialog draws StateSnapshot.Explain. It holds widget state only; the
// controller owns the request.
type ExplainDialog struct {
	btnSend   widget.Clickable // also Retry
	btnCancel widget.Clickable // also Close
	btnCopy   widget.Clickable
	sizer     widget.Clickable // measures labels; never on screen

	scrimTag bool
	panelTag bool

	list  widget.List
	viewH int // height of the text in the last frame, in pixels

	shown *app.ExplainState // the state rows and the focus are for
	rows  []explainRow
}

// NewExplainDialog returns a dialog that has shown nothing yet.
func NewExplainDialog() *ExplainDialog {
	return &ExplainDialog{list: widget.List{List: layout.List{Axis: layout.Vertical}}}
}

// Layout draws st over the window and passes Send, Retry, Cancel and Close on
// to ctrl. copyText is the answer on the frame Copy was pressed, else "".
func (d *ExplainDialog) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, ctrl *app.Controller, st *app.ExplainState) (dims layout.Dimensions, copyText string) {
	follow := d.show(gtx, st)
	if d.btnCancel.Clicked(gtx) {
		ctrl.CloseExplain()
	}
	if explainCanSend(st) && d.btnSend.Clicked(gtx) {
		ctrl.SendExplain()
	}
	if st.Phase == app.ExplainDone && d.btnCopy.Clicked(gtx) {
		copyText = st.Answer
	}
	pos := d.list.Position
	d.scrollByKeys(gtx)
	follow = follow && d.list.Position.Offset >= pos.Offset // no key scrolled up
	// Only a list with ScrollToEnd applies a turn of the wheel after it has moved
	// to the end. It also puts short text at the bottom, so until the text has
	// overflowed once the position is set instead, which the list clamps.
	d.list.ScrollToEnd = follow && (pos.First > 0 || pos.Offset > 0)
	if follow && !d.list.ScrollToEnd {
		d.list.Position.First, d.list.Position.Offset = len(d.rows), 0
	}

	dims = layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &d.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &d.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.layoutPanel(gtx, th, st)
			})
		}),
	)
	return dims, copyText
}

// show takes over a new state and reports whether the view is to move to the end
// of the text. An answer that grows leaves the buttons, the focus and a user who
// has scrolled where they are.
func (d *ExplainDialog) show(gtx layout.Context, st *app.ExplainState) (follow bool) {
	prev := d.shown
	if prev == st {
		return false
	}
	old := len(d.rows)
	d.shown, d.rows = st, explainRows(st)
	waited := prev != nil && prev.Phase == app.ExplainWaiting
	if !waited || st.Phase != app.ExplainWaiting {
		// What was pressed so far was meant for the state on screen until now.
		for _, btn := range []*widget.Clickable{&d.btnSend, &d.btnCancel, &d.btnCopy} {
			for btn.Clicked(gtx) {
			}
			*btn = widget.Clickable{}
		}
		gtx.Execute(key.FocusCmd{Tag: d.defaultFocus(st)})
	}
	switch {
	case waited && st.Phase == app.ExplainWaiting && (prev.Answer == "" || !d.list.Position.BeforeEnd):
		return true
	case waited && st.Phase == app.ExplainWaiting:
	case waited && prev.Answer != "" && st.Answer != "" && d.list.Position.BeforeEnd:
		// The reader keeps the line, past the rows added above the answer.
		above := old - explainLineCount(prev.Answer)
		if d.list.Position.First >= above {
			d.list.Position.First += len(d.rows) - explainLineCount(st.Answer) - above
		}
	default:
		d.list.Position = layout.Position{}
	}
	return false
}

// explainLineCount is the number of rows explainRows makes of an answer.
func explainLineCount(answer string) int { return strings.Count(answer, "\n") + 1 }

func explainCanSend(st *app.ExplainState) bool {
	return st.Phase == app.ExplainPreview || st.Phase == app.ExplainFailed
}

// defaultFocus never lets a bare Enter send anything off this machine.
func (d *ExplainDialog) defaultFocus(st *app.ExplainState) *widget.Clickable {
	if st.Local && explainCanSend(st) {
		return &d.btnSend
	}
	return &d.btnCancel
}

// scrollByKeys moves the text by pixels, not rows: one line of debugger state
// can wrap to several times the height of the dialog.
func (d *ExplainDialog) scrollByKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(explainKeys...)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		step := gtx.Dp(unit.Dp(40))
		page := max(d.viewH-step, d.viewH/2)
		switch ke.Name {
		case key.NameUpArrow:
			d.list.Position.Offset -= step
		case key.NameDownArrow:
			d.list.Position.Offset += step
		case key.NamePageUp:
			d.list.Position.Offset -= page
		case key.NamePageDown:
			d.list.Position.Offset += page
		}
		gtx.Execute(op.InvalidateCmd{})
	}
}

// explainDestination says where the text goes, or went.
func explainDestination(st *app.ExplainState) explainRow {
	model := ""
	if st.Model != "" {
		model = " (model " + st.Model + ")"
	}
	row := explainRow{section: config.SectionMenu}
	if st.Phase != app.ExplainPreview {
		row.text, row.tone = "Sent to "+st.Dest+"."+model, explainMuted
		return row
	}
	if st.Local {
		row.text = "Sends the text below to " + st.Dest + " on this machine" + model + "."
	} else {
		row.text, row.tone = "Sends the text below to "+st.Dest+". It leaves this machine."+model, explainWarning
	}
	if st.Note != "" {
		row.text += " " + st.Note
	}
	return row
}

// explainRows returns the text of st from top to bottom.
func explainRows(st *app.ExplainState) []explainRow {
	menu := func(text string, tone explainTone) explainRow {
		return explainRow{text: text, section: config.SectionMenu, tone: tone}
	}
	heading := func(text string) explainRow {
		return explainRow{text: text, section: config.SectionMenu, weight: font.SemiBold}
	}
	var rows []explainRow
	lines := func(section config.FontSection, text string) {
		// Fonts have no glyph for a tab.
		for line := range strings.SplitSeq(strings.ReplaceAll(text, "\t", "    "), "\n") {
			rows = append(rows, explainRow{text: strings.TrimSuffix(line, "\r"), section: section})
		}
	}

	answer := func() {
		rows = append(rows, menu("AI-generated. It can be wrong and still sound sure. Check it against the registers and the instruction hover.", explainPlain))
		if len(st.Unverified) > 0 {
			rows = append(rows, menu("Not in the instruction table: "+strings.Join(st.Unverified, ", ")+". The model may have invented them.", explainWarning))
		}
		lines(config.SectionExplain, st.Answer)
	}

	rows = append(rows, explainDestination(st))
	switch st.Phase {
	case app.ExplainPreview:
		rows = append(rows, heading("Prompt:"))
		lines(config.SectionExplain, st.Prompt)
		rows = append(rows, heading("Instructions (the same every time):"))
		lines(config.SectionExplain, ai.SystemPrompt)
	case app.ExplainWaiting:
		if st.Answer == "" {
			rows = append(rows, menu("Waiting for "+cmp.Or(st.Model, st.Dest)+"…", explainPlain))
			break
		}
		answer()
	case app.ExplainDone:
		answer()
	case app.ExplainFailed:
		rows = append(rows, menu(st.Err, explainError))
		if st.Answer != "" {
			answer()
		}
	}
	return rows
}

// explainIncomplete is the mark over an answer that is not whole, else "". It is
// outside the list, so that no scrolling hides it.
func explainIncomplete(st *app.ExplainState) string {
	switch {
	case st.Answer == "":
		return ""
	case st.Phase == app.ExplainWaiting:
		return "Incomplete: the answer is still arriving."
	case st.Phase == app.ExplainFailed:
		return "Incomplete answer: it stopped early."
	}
	return ""
}

func (d *ExplainDialog) layoutPanel(gtx layout.Context, th *uitheme.ResolvedTheme, st *app.ExplainState) layout.Dimensions {
	width := min(gtx.Dp(unit.Dp(720)), max(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)), 0))
	height := max(gtx.Constraints.Max.Y-gtx.Dp(unit.Dp(64)), 0)
	gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, height)}
	pal := th.Palette

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2))
			drainPointerEvents(gtx, &d.panelTag)
			stack := rr.Push(gtx.Ops)
			event.Op(gtx.Ops, &d.panelTag)
			paint.ColorOp{Color: pal.PanelBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			stack.Pop()
			strokeW := float32(max(gtx.Dp(unit.Dp(1)), 1))
			paint.FillShape(gtx.Ops, pal.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op())
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gap := layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout)
				mark := explainIncomplete(st)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return th.Label(config.SectionMenu, font.Bold, "Explain with AI").Layout(gtx)
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if mark == "" {
							return layout.Dimensions{}
						}
						return layoutExplainRow(gtx, th, explainRow{text: mark, section: config.SectionMenu, tone: explainWarning})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						// A short preview makes a short dialog. From Send on the height
						// stays, so that neither the answer nor its end moves a button.
						if st.Phase == app.ExplainPreview {
							gtx.Constraints.Min.Y = 0
						}
						dims := material.List(th.Material, &d.list).Layout(gtx, len(d.rows), func(gtx layout.Context, i int) layout.Dimensions {
							return layoutExplainRow(gtx, th, d.rows[i])
						})
						d.viewH = dims.Size.Y
						return dims
					}),
					gap,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return d.layoutButtons(gtx, th, st)
					}),
				)
			})
		},
	)
}

func layoutExplainRow(gtx layout.Context, th *uitheme.ResolvedTheme, r explainRow) layout.Dimensions {
	row := func(gtx layout.Context) layout.Dimensions {
		switch r.tone {
		case explainWarning:
			return components.IconLabel(gtx, th, r.section, r.weight, components.IconWarning, r.text, th.Palette.Warning)
		case explainError:
			return components.IconLabel(gtx, th, r.section, r.weight, components.IconClose, r.text, th.Palette.Danger)
		}
		l := th.Label(r.section, r.weight, r.text)
		if r.tone == explainMuted {
			l.Color = th.Palette.TextMuted
		}
		return l.Layout(gtx)
	}
	if r.section != config.SectionMenu {
		// Line height only spaces the lines a row wraps to. Without this, the
		// lines of the text would be closer together than those. 1.2 is Gio's
		// LineHeightScale, and about the height of a font over its size.
		st := th.Section(r.section)
		return layout.Inset{Bottom: gtx.Metric.PxToDp(max(gtx.Sp((st.LineHeight-st.Size)*1.2), 0))}.Layout(gtx, row)
	}
	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, row)
}

// layoutButtons gives the button that dismisses the dialog and the one that acts
// a place each, which no phase moves or gives to the other. A click that comes
// just after the phase changed then finds the same kind of button, or none. The
// dismiss button is at the edge because every phase has one.
func (d *ExplainDialog) layoutButtons(gtx layout.Context, th *uitheme.ResolvedTheme, st *app.ExplainState) layout.Dimensions {
	place := func(btn *widget.Clickable, label string, labels ...string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(min(d.buttonWidth(gtx, th, labels...), gtx.Constraints.Max.X), 0)
			return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if label == "" {
					return layout.Dimensions{}
				}
				return components.CompactButton(gtx, th, config.SectionMenu, btn, label, th.Palette.Accent, btn == d.defaultFocus(st))
			})
		})
	}
	dismiss, act, action := "Cancel", &d.btnSend, ""
	switch st.Phase {
	case app.ExplainPreview:
		action = "Send"
	case app.ExplainDone:
		dismiss, act, action = "Close", &d.btnCopy, "Copy"
	case app.ExplainFailed:
		dismiss, action = "Close", "Retry"
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, flexSpacer),
		place(act, action, "Send", "Retry", "Copy"),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		place(&d.btnCancel, dismiss, "Cancel", "Close"),
	)
}

// buttonWidth returns the width of the widest button with one of labels.
func (d *ExplainDialog) buttonWidth(gtx layout.Context, th *uitheme.ResolvedTheme, labels ...string) int {
	gtx = gtx.Disabled()
	gtx.Constraints.Min = image.Point{}
	width := 0
	for _, label := range labels {
		m := op.Record(gtx.Ops)
		width = max(width, components.CompactButton(gtx, th, config.SectionMenu, &d.sizer, label, th.Palette.Accent, false).Size.X)
		m.Stop()
	}
	return width
}
