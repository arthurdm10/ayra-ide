package panels

import (
	"fmt"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// keysPage is the state of the Keybindings tab.
type keysPage struct {
	commands []app.Command
	matches  []app.Command // commands that match query
	query    string
	search   widget.Editor
	list     widget.List
	rows     map[app.CommandID]*keyRow
	presetH  int // height of the preset row in the last frame

	recording app.CommandID // the command waiting for a key, or ""
	hadFocus  bool          // its button has had focus since recording began
	held      shortcut      // the chord being pressed, applied on release
	keyErr    string        // why the last chord was refused

	conflict   keyConflict
	btnReplace widget.Clickable
	btnCancel  widget.Clickable
	refocus    app.CommandID // the row to focus next, after its popup closed
}

type keyRow struct {
	change widget.Clickable
	reset  widget.Clickable
}

// keyConflict asks whether id may take chord from owner.
type keyConflict struct {
	id, owner app.CommandID
	chord     string
}

func (k *keysPage) init() {
	k.commands = app.Commands()
	k.matches = k.commands
	k.search.SingleLine = true
	k.list.Axis = layout.Vertical
	k.rows = make(map[app.CommandID]*keyRow, len(k.commands))
	for _, c := range k.commands {
		k.rows[c.ID] = &keyRow{}
	}
}

// reset ends recording and drops any question or error.
func (k *keysPage) reset() {
	k.recording, k.hadFocus, k.held, k.keyErr = "", false, shortcut{}, ""
	k.conflict = keyConflict{}
	k.refocus = ""
}

func (k *keysPage) closeConflict() {
	id := k.conflict.id
	k.reset()
	k.refocus = id
}

func (k *keysPage) title(id app.CommandID) string {
	for _, c := range k.commands {
		if c.ID == id {
			return c.Title
		}
	}
	return string(id)
}

// recordingKey reports whether the next chord belongs to the Keybindings tab.
func (m *SettingsModal) recordingKey() bool { return m.open && m.keys.recording != "" }

// recordKey reads the chord for the command being recorded and reports whether
// the configuration changed. The shortcut dispatcher calls it in place of its
// own filters, as it sees keys before any widget does. A chord counts when its
// key is released: key repeat would otherwise reach the dispatcher once
// recording is over, and a held Ctrl+, would close Settings.
func (m *SettingsModal) recordKey(gtx layout.Context, ctrl *app.Controller) bool {
	const anyMods = key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper
	k := &m.keys
	for k.recording != "" {
		// Gio offers a bare Tab only to a filter that names it.
		ev, ok := gtx.Event(key.Filter{Optional: anyMods}, key.Filter{Name: key.NameTab, Optional: anyMods})
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok {
			continue
		}
		switch ke.Name {
		case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand:
			continue
		}
		if ke.State == key.Press {
			k.held, k.keyErr = shortcut{ke.Name, ke.Modifiers}, ""
			continue
		}
		// The name may differ from the press, if Shift was let go first.
		if k.held.name != "" && m.applyChord(gtx, ctrl) {
			return true
		}
	}
	return false
}

// applyChord acts on the held chord and reports whether the configuration changed.
func (m *SettingsModal) applyChord(gtx layout.Context, ctrl *app.Controller) bool {
	k := &m.keys
	held, id := k.held, k.recording
	k.held = shortcut{}
	switch {
	case held.name == key.NameEscape:
		k.reset()
		return false
	case held.name == key.NameDeleteBackward && held.mods == 0:
		k.reset()
		return m.bindKey(gtx, ctrl, id, "")
	case held.mods.Contain(key.ModSuper) || held.mods.Contain(key.ModCommand):
		k.keyErr = "Only Ctrl, Shift and Alt can be used."
		return false
	}
	pressed := chordOf(held.name, held.mods)
	chord, err := app.ValidateChord(pressed)
	if err != nil {
		k.keyErr = fmt.Sprintf("%s: %v.", pressed, err)
		return false
	}
	k.reset()
	return m.bindKey(gtx, ctrl, id, chord)
}

// bindKey gives id chord, or no key when chord is "", and reports whether it
// did. A chord another command has opens the conflict question instead.
func (m *SettingsModal) bindKey(gtx layout.Context, ctrl *app.Controller, id app.CommandID, chord string) bool {
	if owner, ok := m.keymap.Owner(chord); ok && owner != id {
		m.keys.reset()
		m.keys.conflict = keyConflict{id: id, owner: owner, chord: chord}
		gtx.Execute(key.FocusCmd{Tag: &m.keys.btnReplace})
		gtx.Execute(op.InvalidateCmd{})
		return false
	}
	ctrl.UpdateConfig(func(c *config.Config) {
		c.Keybindings = app.Rebind(c.Keybindings, c.KeymapPreset, id, chord)
	})
	return true
}

// handleKeyActions drains the buttons of the Keybindings tab and reports
// whether the configuration changed.
func (m *SettingsModal) handleKeyActions(gtx layout.Context, ctrl *app.Controller) bool {
	k := &m.keys
	updated := false
	if c := k.conflict; c.id != "" {
		if k.btnReplace.Clicked(gtx) {
			k.closeConflict()
			ctrl.UpdateConfig(func(cfg *config.Config) {
				cfg.Keybindings = app.Rebind(cfg.Keybindings, cfg.KeymapPreset, c.id, c.chord)
			})
			updated = true
		} else if k.btnCancel.Clicked(gtx) {
			k.closeConflict()
		}
	}
	if k.recording != "" {
		if gtx.Focused(&k.rows[k.recording].change) {
			k.hadFocus = true
		} else if k.hadFocus { // the user went elsewhere
			k.reset()
		}
	}
	for _, c := range k.matches {
		row := k.rows[c.ID]
		if row.change.Clicked(gtx) {
			k.reset()
			k.recording, k.refocus = c.ID, c.ID
		}
		if row.reset.Clicked(gtx) {
			k.reset()
			k.refocus = c.ID // the Reset button goes away
			updated = m.bindKey(gtx, ctrl, c.ID, app.PresetKey(m.keymap.Preset, c.ID)) || updated
		}
	}
	if k.refocus != "" {
		gtx.Execute(key.FocusCmd{Tag: &k.rows[k.refocus].change})
		k.refocus = ""
		gtx.Execute(op.InvalidateCmd{}) // recordKey's filters apply from the next frame
	}
	return updated
}

func (m *SettingsModal) layoutKeys(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	k := &m.keys
	return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(12), Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		height := gtx.Constraints.Max.Y
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims := m.settingRow(gtx, th, "Keymap Preset", func(gtx layout.Context) layout.Dimensions {
					room := components.Room{Below: height - k.presetH}
					return m.preset.Layout(gtx, th, config.SectionMenu, keymapOption(snap.Config.KeymapPreset), room)
				})
				k.presetH = dims.Size.Y
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(8)}.Layout(fullWidth(gtx), func(gtx layout.Context) layout.Dimensions {
					return components.TextField(gtx, th, config.SectionMenu, &k.search, "Search commands")
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.HDivider(gtx, th.Palette.Border)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if q := k.search.Text(); q != k.query {
					k.query = q
					k.matches = app.FilterCommands(k.commands, q)
					k.list.ScrollTo(0)
				}
				if len(k.matches) == 0 {
					return m.keyNote(gtx, th, "No command matches.", false)
				}
				n := len(k.matches)
				return material.List(th.Material, &k.list).Layout(gtx, n+len(m.keymap.Warnings), func(gtx layout.Context, i int) layout.Dimensions {
					if i >= n {
						return m.keyNote(gtx, th, "config.json: "+m.keymap.Warnings[i-n], true)
					}
					return m.layoutKeyRow(gtx, th, k.matches[i])
				})
			}),
		)
	})
}

// layoutKeyRow draws a command, the button that shows and records its key, and
// below them whatever the user has to know or answer about it.
func (m *SettingsModal) layoutKeyRow(gtx layout.Context, th *uitheme.ResolvedTheme, c app.Command) layout.Dimensions {
	k := &m.keys
	p := th.Palette
	row := k.rows[c.ID]
	chord := m.keymap.KeyFor(c.ID)
	recording := k.recording == c.ID

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Right: unit.Dp(4)}.Layout(fullWidth(gtx), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.Normal, c.Title)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if recording || chord == app.PresetKey(m.keymap.Preset, c.ID) {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionMenu, &row.reset, "Reset", p.TextMuted, false)
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label, accent := chord, p.Text
						switch {
						case recording:
							label, accent = "Press a key…", p.Accent
						case chord == "":
							label = "—"
						}
						return components.CompactButton(gtx, th, config.SectionMenu, &row.change, label, accent, recording)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			switch {
			case recording && k.keyErr != "":
				return m.keyNote(gtx, th, k.keyErr, true)
			case recording:
				return m.keyNote(gtx, th, "Escape cancels, Backspace removes the key.", false)
			case k.conflict.id == c.ID:
				return m.layoutConflict(gtx, th)
			}
			return layout.Dimensions{}
		}),
	)
}

func (m *SettingsModal) layoutConflict(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	k := &m.keys
	return layout.Inset{Bottom: unit.Dp(4), Right: unit.Dp(4)}.Layout(fullWidth(gtx), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.keyNote(gtx, th, k.conflict.chord+" is used by "+k.title(k.conflict.owner)+".", true)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionMenu, &k.btnReplace, "Replace", th.Palette.Warning, true)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionMenu, &k.btnCancel, "Cancel", th.Palette.Text, false)
			}),
		)
	})
}

func (m *SettingsModal) keyNote(gtx layout.Context, th *uitheme.ResolvedTheme, text string, warn bool) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := th.Label(config.SectionMenu, font.Normal, text)
		l.Color = th.Palette.TextMuted
		if warn {
			l.Color = th.Palette.Warning
		}
		return l.Layout(gtx)
	})
}
