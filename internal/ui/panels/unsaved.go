package panels

import (
	"fmt"
	"image"
	"strings"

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
)

// unsavedPrompt is the Save / Discard / Cancel dialog shown while the
// Controller holds back an action that would lose unsaved edits.
type unsavedPrompt struct {
	btnSave    widget.Clickable
	btnSaveAs  widget.Clickable
	btnDiscard widget.Clickable
	btnCancel  widget.Clickable

	scrimTag     bool
	panelTag     bool
	focused      bool // the default button already took keyboard focus for this prompt
	lastConflict bool
	lastCanSave  bool
}

// choice drains this frame's button clicks.
func (u *unsavedPrompt) choice(gtx layout.Context, p app.UnsavedPrompt) (app.UnsavedChoice, bool) {
	switch {
	case p.CanSave && u.btnSave.Clicked(gtx):
		return app.UnsavedSave, true
	case p.SaveAsTab != "" && u.btnSaveAs.Clicked(gtx):
		return app.UnsavedSaveAs, true
	case u.btnDiscard.Clicked(gtx):
		return app.UnsavedDiscard, true
	case u.btnCancel.Clicked(gtx):
		return app.UnsavedCancel, true
	}
	return app.UnsavedCancel, false
}

func (u *unsavedPrompt) title(p app.UnsavedPrompt) string {
	if p.Conflict {
		return "File changed on disk"
	}
	return "Unsaved changes"
}

func (u *unsavedPrompt) message(p app.UnsavedPrompt) string {
	if p.Conflict {
		return fmt.Sprintf("%s changed on disk and has unsaved edits here. Overwrite the file with your edits, or reload it and lose them?", strings.Join(p.Tabs, ", "))
	}
	msg := fmt.Sprintf("%s will lose the unsaved edits in: %s.", p.Action, strings.Join(p.Tabs, ", "))
	if !p.CanSave {
		if p.SaveAsTab != "" {
			msg += " Use Save As to keep a scratch buffer."
		} else {
			msg += " Scratch buffers have no file to save to."
		}
	}
	return msg
}

func (u *unsavedPrompt) defaultFocus(p app.UnsavedPrompt) *widget.Clickable {
	if p.Conflict || !p.CanSave {
		return &u.btnCancel
	}
	return &u.btnSave
}

// Layout paints the scrim and dialog over the whole window. The first frame of
// each prompt moves keyboard focus to the safe default (Save, or Cancel when
// nothing can be saved or on a disk conflict) so Enter never discards or overwrites.
func (u *unsavedPrompt) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, p app.UnsavedPrompt) layout.Dimensions {
	if !u.focused || u.lastConflict != p.Conflict || u.lastCanSave != p.CanSave {
		u.focused = true
		u.lastConflict = p.Conflict
		u.lastCanSave = p.CanSave
		gtx.Execute(key.FocusCmd{Tag: u.defaultFocus(p)})
	}
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &u.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &u.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return u.layoutDialog(gtx, th, p)
			})
		}),
	)
}

func (u *unsavedPrompt) layoutDialog(gtx layout.Context, th *uitheme.ResolvedTheme, p app.UnsavedPrompt) layout.Dimensions {
	pal := th.Palette
	width := min(gtx.Dp(unit.Dp(460)), max(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)), 0))
	gtx.Constraints.Min = image.Pt(width, 0)
	gtx.Constraints.Max.X = width

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2))
			drainPointerEvents(gtx, &u.panelTag)
			stack := rr.Push(gtx.Ops)
			event.Op(gtx.Ops, &u.panelTag)
			paint.ColorOp{Color: pal.PanelBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			stack.Pop()
			strokeW := float32(max(gtx.Dp(unit.Dp(1)), 1))
			paint.FillShape(gtx.Ops, pal.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op())
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.Bold, u.title(p))
						l.Color = pal.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.Normal, u.message(p))
						l.Color = pal.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, flexSpacer),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &u.btnCancel, "Cancel", pal.Accent, false)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if p.SaveAsTab == "" {
									return layout.Dimensions{}
								}
								return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionMenu, &u.btnSaveAs, "Save As…", pal.Accent, false)
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								label := "Discard"
								if p.Conflict {
									label = "Reload"
								}
								return components.CompactButton(gtx, th, config.SectionMenu, &u.btnDiscard, label, pal.Danger, false)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !p.CanSave {
									return layout.Dimensions{}
								}
								label := "Save"
								if p.Conflict {
									label = "Overwrite"
								}
								return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionMenu, &u.btnSave, label, pal.Accent, true)
								})
							}),
						)
					}),
				)
			})
		},
	)
}
