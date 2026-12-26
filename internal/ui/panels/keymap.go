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

// gioKeyNames maps the key names of Command.Key to Gio's, where they differ.
var gioKeyNames = map[string]key.Name{
	"Enter": key.NameReturn, "Left": key.NameLeftArrow, "Right": key.NameRightArrow,
	"Up": key.NameUpArrow, "Down": key.NameDownArrow, "Home": key.NameHome, "End": key.NameEnd,
	"PageUp": key.NamePageUp, "PageDown": key.NamePageDown,
	"Backspace": key.NameDeleteBackward, "Delete": key.NameDeleteForward,
}

// chordOf is the inverse of parseKey for a key the user pressed. Both Enter
// keys give "Enter", as commandKeymap binds them together. Modifiers other than
// Ctrl, Shift and Alt are the caller's to refuse.
func chordOf(name key.Name, mods key.Modifiers) string {
	k := string(name)
	if name == key.NameEnter {
		k = "Enter"
	}
	for s, n := range gioKeyNames {
		if n == name {
			k = s
		}
	}
	if mods.Contain(key.ModAlt) {
		k = "Alt+" + k
	}
	if mods.Contain(key.ModShift) {
		k = "Shift+" + k
	}
	if mods.Contain(key.ModCtrl) {
		k = "Ctrl+" + k
	}
	return k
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
			if n, ok := gioKeyNames[rest]; ok {
				return n, mods, nil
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

// promptChords are the same keys by name, so that a custom binding cannot take
// one of them from the prompt either.
var promptChords = map[string]bool{"Ctrl+W": true, "Ctrl+N": true, "Ctrl+Tab": true, "Ctrl+Shift+Tab": true}

// commandKeymap parses every binding of km. Filters match exact modifiers
// (Required only), so F5 does not also fire on Shift+F5. A PanelOnly binding
// gets one filter per tag in panelTags, so its bare letter reaches the
// dispatcher only while one of those panels holds focus and never while a text
// field does. The tab commands are left out of promptFilters because an open
// explorer prompt owns Ctrl+W and Ctrl+N as text-editing keys. ResolveKeymap has
// dropped any malformed custom key, so one in km is a programming error and panics.
func commandKeymap(km app.Keymap, panelTags []event.Tag) (byKey map[shortcut]app.CommandID, filters, promptFilters []event.Filter) {
	byKey = map[shortcut]app.CommandID{}
	for _, b := range km.Bindings() {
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
			if !tabCommands[b.ID] && !promptChords[b.Key] {
				promptFilters = append(promptFilters, f)
			}
		}
	}
	esc := key.Filter{Name: key.NameEscape}
	return byKey, append(filters, esc), append(promptFilters, esc)
}

// keyLabel returns "label (key)" for toolbar buttons under the active keymap,
// or just label when the command has no key.
func (s *Shell) keyLabel(label string, id app.CommandID) string {
	if k := s.keymap.KeyFor(id); k != "" {
		return label + " (" + k + ")"
	}
	return label
}

// applyKeymap rebuilds the shortcut tables from preset and the user's custom
// keys. It runs at startup and whenever either changes, so a change takes
// effect on the next frame.
func (s *Shell) applyKeymap(preset string, custom map[string]string) {
	s.customKeys = custom
	s.keymap = app.ResolveKeymap(preset, custom)
	s.settings.keymap = s.keymap
	s.cmdByKey, s.cmdFilters, s.promptFilters = commandKeymap(s.keymap, []event.Tag{&s.regFocus, &s.subFocus, &s.mainFocus, &s.cfg.tag})
}
