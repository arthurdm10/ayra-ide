package panels

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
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

// dialogStatus says how the validation line is marked.
type dialogStatus uint8

const (
	statusNote dialogStatus = iota
	statusOK
	statusError
	statusWarning // the draft can be saved, but may not do what it says
)

const (
	// conditionHelp and logHelp say what to write in the fields.
	conditionHelp = "Write $ before a register."
	logHelp       = "{$rax} hex, {$rax:d} decimal, {&msg:s} text at a label"
)

// errNoLogMessage is a draft that is not finished rather than wrong.
var errNoLogMessage = errors.New("no log message")

// BreakpointDialog is the modal that edits one line's breakpoint: whether it
// is enabled, its condition, how many hits to skip, and a log message that
// prints to the Console instead of stopping. It edits a draft and writes to the controller
// only on Save.
type BreakpointDialog struct {
	open  bool
	focus bool

	tabID string
	line0 int

	// The line as it was when the dialog opened; nothing edits it meanwhile.
	code  string
	stops lineStops

	enabled bool
	logs    bool // print logMsg and go on instead of stopping
	cond    widget.Editor
	skip    widget.Editor
	logMsg  widget.Editor

	btnEnabled widget.Clickable
	btnStop    widget.Clickable
	btnLog     widget.Clickable
	body       widget.List // scrolls in a window too short for the dialog
	btnSave    widget.Clickable
	btnRemove  widget.Clickable
	btnCancel  widget.Clickable

	scrimTag bool
	panelTag bool

	// status is the validation line under the fields; saveErr is the
	// controller's refusal of the last Save.
	status     string
	statusKind dialogStatus
	saveErr    string
	lastDraft  string
	checkSeq   uint64
}

// NewBreakpointDialog returns a closed dialog.
func NewBreakpointDialog() *BreakpointDialog {
	d := &BreakpointDialog{}
	for _, ed := range []*widget.Editor{&d.cond, &d.skip, &d.logMsg} {
		ed.SingleLine = true
		ed.Submit = true
	}
	d.skip.Filter = "0123456789"
	d.body.Axis = layout.Vertical
	return d
}

// Open shows the dialog for 0-based line line0 of tab tabID, with opts as the
// starting draft and keyboard focus in the condition field.
func (d *BreakpointDialog) Open(tabID string, line0 int, opts app.BreakpointOptions) {
	if tabID == "" || line0 < 0 {
		return
	}
	d.open, d.focus = true, true
	d.tabID, d.line0 = tabID, line0
	d.enabled, d.logs = !opts.Disabled, opts.LogMessage != ""
	d.body.Position = layout.Position{}
	d.cond.SetText(opts.Condition)
	d.logMsg.SetText(opts.LogMessage)
	d.skip.SetText("")
	if opts.IgnoreCount > 0 {
		d.skip.SetText(strconv.Itoa(opts.IgnoreCount))
	}
	d.status, d.saveErr, d.lastDraft, d.checkSeq = "", "", "", 0
}

// Close hides the dialog without changing anything.
func (d *BreakpointDialog) Close() { d.open = false }

// IsOpen reports whether the dialog is showing.
func (d *BreakpointDialog) IsOpen() bool { return d.open }

// draft returns the options the fields describe, or why they are invalid.
func (d *BreakpointDialog) draft() (app.BreakpointOptions, error) {
	opts := app.BreakpointOptions{
		Disabled:  !d.enabled,
		Condition: strings.TrimSpace(d.cond.Text()),
	}
	if d.logs {
		opts.LogMessage = strings.TrimSpace(d.logMsg.Text())
	}
	if s := strings.TrimSpace(d.skip.Text()); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return opts, fmt.Errorf("skip count must be between 0 and 1000000")
		}
		opts.IgnoreCount = n
	}
	bp := debug.Breakpoint{Condition: opts.Condition, IgnoreCount: opts.IgnoreCount, LogMessage: opts.LogMessage}
	if err := debug.ValidateBreakpoint(bp); err != nil {
		return opts, err
	}
	if d.logs && opts.LogMessage == "" {
		return opts, errNoLogMessage
	}
	return opts, nil
}

// Layout draws the dialog over the window, applies Save, Remove and Cancel,
// and keeps the validation line current. It does nothing while closed.
func (d *BreakpointDialog) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, ctrl *app.Controller, snap app.StateSnapshot) layout.Dimensions {
	if !d.open {
		return layout.Dimensions{}
	}
	if d.focus {
		d.focus = false
		gtx.Execute(key.FocusCmd{Tag: &d.cond})
		d.code, d.stops = "", lineStops{}
		if snap.ActiveTabID == d.tabID {
			d.code, d.stops = sourceLine(snap.ActiveContent, d.line0), readLineStops(snap)
		}
	}

	submit := false
	for _, ed := range []*widget.Editor{&d.cond, &d.skip, &d.logMsg} {
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				submit = true
			}
		}
	}
	if d.btnEnabled.Clicked(gtx) {
		d.enabled = !d.enabled
	}
	if d.btnStop.Clicked(gtx) {
		d.logs = false
	}
	if d.btnLog.Clicked(gtx) {
		d.logs = true
		gtx.Execute(key.FocusCmd{Tag: &d.logMsg})
	}
	if d.btnSave.Clicked(gtx) {
		submit = true
	}
	if d.btnCancel.Clicked(gtx) {
		d.Close()
		return layout.Dimensions{}
	}
	if d.btnRemove.Clicked(gtx) {
		if ctrl.HasBreakpoint(d.tabID, d.line0) {
			ctrl.ToggleBreakpoint(d.tabID, d.line0)
		}
		d.Close()
		return layout.Dimensions{}
	}

	opts, verr := d.draft()
	if sig := fmt.Sprintf("%+v|%v", opts, verr); sig != d.lastDraft {
		d.lastDraft, d.saveErr = sig, ""
		d.checkSeq = 0
		if verr == nil {
			d.checkSeq = ctrl.CheckBreakpointLive(opts)
		}
	}
	if submit && verr == nil {
		if err := ctrl.SetBreakpointOptions(d.tabID, d.line0, opts); err != nil {
			d.saveErr = err.Error()
		} else {
			d.Close()
			return layout.Dimensions{}
		}
	}
	if submit && errors.Is(verr, errNoLogMessage) {
		gtx.Execute(key.FocusCmd{Tag: &d.logMsg})
	}
	d.status, d.statusKind = d.statusLine(verr, snap.BreakpointCheck)
	if verr == nil && d.saveErr == "" && opts.Condition == "" && opts.LogMessage == "" {
		d.status = "" // nothing that could be wrong
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &d.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &d.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.layoutPanel(gtx, th, snap, opts, ctrl.HasBreakpoint(d.tabID, d.line0))
			})
		}),
	)
}

// statusLine picks the validation text: a static error, the controller's
// refusal, or the answer to the live check for the current draft.
func (d *BreakpointDialog) statusLine(verr error, chk app.BreakpointCheck) (string, dialogStatus) {
	switch {
	case errors.Is(verr, errNoLogMessage):
		return "Write the message to log", statusNote
	case verr != nil:
		return verr.Error(), statusError
	case d.saveErr != "":
		return d.saveErr, statusError
	case d.checkSeq == 0 || chk.Seq != d.checkSeq:
		return "", statusNote
	case chk.Hint != "" && chk.Err != "":
		return chk.Hint + "\n" + chk.Err, statusWarning // the error can be about something else
	case chk.Hint != "":
		return chk.Hint, statusWarning
	case !chk.Live:
		return "Checked when the debugger next stops", statusNote
	case chk.Err != "":
		return chk.Err, statusError
	case chk.MayCall:
		return "Not checked here: it may call a function of the program", statusNote
	}
	return "Evaluates at the current stop", statusOK
}

// sourceLine returns the 0-based line of src without the space around it.
func sourceLine(src string, line0 int) string {
	for range line0 {
		_, src, _ = strings.Cut(src, "\n")
	}
	line, _, _ := strings.Cut(src, "\n")
	return strings.TrimSpace(line)
}

// layoutPanel draws the panel for draft opts. exists says that the line has a
// breakpoint already, which can be removed.
func (d *BreakpointDialog) layoutPanel(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot, opts app.BreakpointOptions, exists bool) layout.Dimensions {
	pal := th.Palette
	margin := gtx.Dp(unit.Dp(32))
	width := min(gtx.Dp(unit.Dp(480)), max(gtx.Constraints.Max.X-margin, 0))
	gtx.Constraints.Min = image.Pt(width, 0)
	gtx.Constraints.Max = image.Pt(width, max(gtx.Constraints.Max.Y-margin, 0))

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
			pad := layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(12), Left: unit.Dp(16), Right: unit.Dp(16)}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					list := material.List(th.Material, &d.body)
					list.AnchorStrategy = material.Overlay
					return list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return d.layoutFields(gtx, th, snap, opts, exists)
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, pal.Border) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return d.layoutFooter(gtx, th, exists) })
				}),
			)
		},
	)
}

// dialogText lays out s in the font of the dialogs.
func dialogText(th *uitheme.ResolvedTheme, s string, w font.Weight, col color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := th.Label(config.SectionMenu, w, s)
		l.Color = col
		return l.Layout(gtx)
	}
}

func (d *BreakpointDialog) layoutFields(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot, opts app.BreakpointOptions, exists bool) layout.Dimensions {
	pal := th.Palette
	text := func(s string, w font.Weight, col color.NRGBA) layout.FlexChild {
		return layout.Rigid(dialogText(th, s, w, col))
	}
	vgap := func(h unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Height: h}.Layout) }
	hgap := func(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }
	row := func(children ...layout.FlexChild) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
	}
	input := func(ed *widget.Editor, hint string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return components.TextField(gtx, th, config.SectionEditor, ed, hint)
		}
	}

	title := "Breakpoint on line "
	if !exists {
		title = "New breakpoint on line "
	}
	children := []layout.FlexChild{
		row(
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				side := gtx.Dp(10)
				paintBreakpoint(gtx, f32.Pt(float32(side)/2, float32(side)/2), d.stops.mark(d.line0, opts), false, pal)
				return layout.Dimensions{Size: image.Pt(side, side)}
			}),
			hgap(8),
			text(title+strconv.Itoa(d.line0+1), font.Bold, pal.Text),
			hgap(8),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionMenu, font.Normal, tabTitleByID(snap, d.tabID))
				l.Color = pal.TextMuted
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			hgap(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Checkbox(gtx, th, config.SectionMenu, &d.btnEnabled, "Enabled", d.enabled)
			}),
		),
	}
	if d.code != "" {
		children = append(children, vgap(10), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Card(gtx, th, pal.EditorBg, pal.Border, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionEditor, font.Normal, d.code)
					l.Color = pal.Text
					l.MaxLines = 1
					return l.Layout(fullWidth(gtx))
				})
			})
		}))
	}
	if note := d.stops.note(d.line0, opts); note != "" {
		children = append(children, vgap(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.IconLabel(gtx, th, config.SectionMenu, font.Normal, components.IconWarning, note, pal.Warning)
		}))
	}
	children = append(children,
		vgap(14),
		text("When reached", font.SemiBold, pal.Text),
		vgap(4),
		row(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedGroup(gtx, th,
				func(gtx layout.Context) layout.Dimensions {
					return components.SegmentedItem(gtx, th, config.SectionMenu, &d.btnStop, "Stop", !d.logs, true)
				},
				func(gtx layout.Context) layout.Dimensions {
					return components.SegmentedItem(gtx, th, config.SectionMenu, &d.btnLog, "Log a message", d.logs, true)
				},
			)
		})),
	)
	if d.logs {
		children = append(children,
			vgap(8), layout.Rigid(input(&d.logMsg, "e.g. sum={$rax} i={$rcx:d}")),
			vgap(4), text(logHelp, font.Normal, pal.TextMuted),
		)
	}
	children = append(children,
		vgap(14),
		row(text("Condition", font.SemiBold, pal.Text), hgap(6), text("optional", font.Normal, pal.TextMuted)),
		vgap(4),
		layout.Rigid(input(&d.cond, "e.g. $rcx == 2")),
		vgap(4),
		text(conditionHelp, font.Normal, pal.TextMuted),
		vgap(14),
		row(
			text("Skip the first", font.SemiBold, pal.Text),
			hgap(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := min(gtx.Dp(unit.Dp(6*th.Section(config.SectionEditor).Size)), gtx.Constraints.Max.X)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return input(&d.skip, "0")(gtx)
			}),
			hgap(8),
			text("hits", font.SemiBold, pal.Text),
		),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutFooter draws the validation line, which stays in view while the fields
// scroll, and the buttons: Remove stands apart from the other two.
func (d *BreakpointDialog) layoutFooter(gtx layout.Context, th *uitheme.ResolvedTheme, exists bool) layout.Dimensions {
	pal := th.Palette
	button := func(btn *widget.Clickable, label string, col color.NRGBA, filled bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			return components.CompactButton(gtx, th, config.SectionMenu, btn, label, col, filled)
		})
	}
	status := func(gtx layout.Context) layout.Dimensions {
		if d.status == "" {
			return layout.Dimensions{}
		}
		return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			icon, col := components.IconCheck, pal.Success
			switch d.statusKind {
			case statusNote:
				return dialogText(th, d.status, font.Normal, pal.TextMuted)(gtx)
			case statusError:
				icon, col = components.IconClose, pal.Danger
			case statusWarning:
				icon, col = components.IconWarning, pal.Warning
			}
			return components.IconLabel(gtx, th, config.SectionMenu, font.Normal, icon, d.status, col)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(status),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			buttons := make([]layout.FlexChild, 0, 5)
			if exists {
				buttons = append(buttons, button(&d.btnRemove, "Remove", pal.Danger, false))
			}
			buttons = append(buttons,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Min} }),
				button(&d.btnCancel, "Cancel", pal.Text, false),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				button(&d.btnSave, "Save", pal.Accent, true),
			)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, buttons...)
		}),
	)
}
