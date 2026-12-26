package panels

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"gioui.org/io/event"
	"gioui.org/io/key"
)

// shortcut is a key chord as Gio reports it, usable as a map key.
type shortcut struct {
	name key.Name
	mods key.Modifiers
}

// parseKey converts a Command.Key such as "Ctrl+Shift+F5" into the Gio key
// name and modifiers. Ctrl maps to key.ModCtrl rather than key.ModShortcut,
// so the same chord applies on every platform until the macOS remap.
func parseKey(s string) (key.Name, key.Modifiers, error) {
	var mods key.Modifiers
	rest := s
	for {
		switch {
		case strings.HasPrefix(rest, "Ctrl+"):
			mods |= key.ModCtrl
			rest = strings.TrimPrefix(rest, "Ctrl+")
		case strings.HasPrefix(rest, "Shift+"):
			mods |= key.ModShift
			rest = strings.TrimPrefix(rest, "Shift+")
		case strings.HasPrefix(rest, "Alt+"):
			mods |= key.ModAlt
			rest = strings.TrimPrefix(rest, "Alt+")
		default:
			// A bare "+" is the plus key; any other "+" is a bad modifier.
			if rest == "" || (len(rest) > 1 && strings.Contains(rest, "+")) {
				return "", 0, fmt.Errorf("invalid key %q", s)
			}
			if rest == "Tab" {
				return key.NameTab, mods, nil
			}
			if rest == "Enter" {
				return key.NameReturn, mods, nil
			}
			if rest == "Left" {
				return key.NameLeftArrow, mods, nil
			}
			if rest == "Right" {
				return key.NameRightArrow, mods, nil
			}
			return key.Name(rest), mods, nil
		}
	}
}

// tabCommands are the commands an open explorer prompt hands back to its text
// field: Ctrl+W, Ctrl+N and Ctrl+Tab edit text there.
var tabCommands = map[app.CommandID]bool{
	app.CmdTabClose: true, app.CmdTabNew: true, app.CmdTabNext: true, app.CmdTabPrev: true,
}

// commandKeymap parses every binding of preset. Filters match exact modifiers
// (Required only), so F5 does not also fire on Shift+F5. A PanelOnly binding
// gets one filter per tag in panelTags, so its bare letter reaches the
// dispatcher only while one of those panels holds focus and never while a text
// field does. The tab commands are left out of promptFilters because an open
// explorer prompt owns Ctrl+W and Ctrl+N as text-editing keys. A malformed key
// in the built-in tables is a programming error and panics at startup.
func commandKeymap(preset string, panelTags []event.Tag) (byKey map[shortcut]app.CommandID, filters, promptFilters []event.Filter) {
	byKey = map[shortcut]app.CommandID{}
	for _, b := range app.Bindings(preset) {
		name, mods, err := parseKey(b.Key)
		if err != nil {
			panic(fmt.Sprintf("command %s: %v", b.ID, err))
		}
		byKey[shortcut{name, mods}] = b.ID
		names := []key.Name{name}
		if name == key.NameReturn {
			byKey[shortcut{key.NameEnter, mods}] = b.ID
			names = append(names, key.NameEnter)
		}
		if b.PanelOnly {
			for _, tag := range panelTags {
				for _, n := range names {
					f := key.Filter{Focus: tag, Name: n, Required: mods}
					filters = append(filters, f)
					promptFilters = append(promptFilters, f)
				}
			}
			continue
		}
		for _, n := range names {
			f := key.Filter{Name: n, Required: mods}
			filters = append(filters, f)
			if !tabCommands[b.ID] {
				promptFilters = append(promptFilters, f)
			}
		}
	}
	esc := key.Filter{Name: key.NameEscape}
	return byKey, append(filters, esc), append(promptFilters, esc)
}

// keyLabel returns "label (key)" for toolbar buttons under the active keymap
// preset, or just label when the command has no key.
func (s *Shell) keyLabel(label string, id app.CommandID) string {
	if k := app.KeyFor(s.keymapPreset, id); k != "" {
		return label + " (" + k + ")"
	}
	return label
}

// applyKeymap rebuilds the shortcut tables for preset. It runs at startup and
// whenever the preset changes, so a switch takes effect on the next frame.
func (s *Shell) applyKeymap(preset string) {
	s.keymapPreset = preset
	s.cmdByKey, s.cmdFilters, s.promptFilters = commandKeymap(preset, []event.Tag{&s.regFocus, &s.subFocus, &s.mainFocus, &s.cfg.tag})
}
