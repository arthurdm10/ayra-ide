package panels

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/key"
	"gioui.org/layout"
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

	dialog       messageDialog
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
	pal := th.Palette
	return u.dialog.layout(gtx, th, u.title(p), u.message(p), nil,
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
}
