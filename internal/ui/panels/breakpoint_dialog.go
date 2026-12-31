package panels

import (
	"fmt"
	"image"
	"strconv"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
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
)

// dialogStatus says how the validation line is marked.
type dialogStatus uint8

const (
	statusNote dialogStatus = iota
	statusOK
	statusError
	statusWarning // the draft can be saved, but may not do what it says
)

// conditionHelp says what to write in the condition field.
const conditionHelp = "Stops only when this is true. Write $ before a register: $rcx == 2"

// BreakpointDialog is the modal that edits one line's breakpoint: whether it
// is enabled, its condition, how many hits to skip, and a log message that
// turns it into a logpoint. It edits a draft and writes to the controller
// only on Save.
type BreakpointDialog struct {
	open  bool
	focus bool

	tabID string
	line0 int

	enabled bool
	cond    widget.Editor
	skip    widget.Editor
	logMsg  widget.Editor

	btnEnabled widget.Clickable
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
	d.enabled = !opts.Disabled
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
		Disabled:   !d.enabled,
		Condition:  strings.TrimSpace(d.cond.Text()),
		LogMessage: strings.TrimSpace(d.logMsg.Text()),
	}
	if s := strings.TrimSpace(d.skip.Text()); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return opts, fmt.Errorf("skip count must be between 0 and 1000000")
		}
		opts.IgnoreCount = n
	}
	bp := debug.Breakpoint{Condition: opts.Condition, IgnoreCount: opts.IgnoreCount, LogMessage: opts.LogMessage}
	return opts, debug.ValidateBreakpoint(bp)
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
	d.status, d.statusKind = d.statusLine(verr, snap.BreakpointCheck)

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
				return d.layoutPanel(gtx, th, snap)
			})
		}),
	)
}

// statusLine picks the validation text: a static error, the controller's
// refusal, or the answer to the live check for the current draft.
func (d *BreakpointDialog) statusLine(verr error, chk app.BreakpointCheck) (string, dialogStatus) {
	switch {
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

func (d *BreakpointDialog) layoutPanel(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	pal := th.Palette
	width := min(gtx.Dp(unit.Dp(480)), max(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)), 0))
	gtx.Constraints.Min = image.Pt(width, 0)
	gtx.Constraints.Max.X = width

	text := func(gtx layout.Context, s string, w font.Weight, muted bool) layout.Dimensions {
		l := th.Label(config.SectionMenu, w, s)
		l.Color = pal.Text
		if muted {
			l.Color = pal.TextMuted
		}
		return l.Layout(gtx)
	}
	field := func(title string, ed *widget.Editor, hint, help string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return text(gtx, title, font.SemiBold, false) }),
				layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.TextField(gtx, th, config.SectionMenu, ed, hint)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if help == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return text(gtx, help, font.Normal, true)
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			)
		})
	}
	gap := layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout)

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
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return text(gtx, fmt.Sprintf("Breakpoint — %s:%d", tabTitleByID(snap, d.tabID), d.line0+1), font.Bold, false)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						mark := "[ ] Enabled"
						if d.enabled {
							mark = "[x] Enabled"
						}
						return components.CompactButton(gtx, th, config.SectionMenu, &d.btnEnabled, mark, pal.Accent, d.enabled)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					field("Condition", &d.cond, "$rcx == 2", conditionHelp),
					field("Skip first N hits", &d.skip, "0", ""),
					field("Log message", &d.logMsg, "sum={$rax} i={$rcx:d}",
						"Leave empty to stop here. {expr} hex, {expr:d} decimal, {&label:s} string."),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						switch d.statusKind {
						case statusOK:
							return components.IconLabel(gtx, th, config.SectionMenu, font.Normal, components.IconCheck, d.status, pal.TextMuted)
						case statusError:
							return components.IconLabel(gtx, th, config.SectionMenu, font.Normal, components.IconClose, d.status, pal.Danger)
						case statusWarning:
							return components.IconLabel(gtx, th, config.SectionMenu, font.Normal, components.IconWarning, d.status, pal.Warning)
						default:
							return text(gtx, d.status, font.Normal, true)
						}
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &d.btnSave, "Save", pal.Accent, true)
							}),
							gap,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &d.btnRemove, "Remove", pal.Danger, false)
							}),
							gap,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &d.btnCancel, "Cancel", pal.Accent, false)
							}),
						)
					}),
				)
			})
		},
	)
}
