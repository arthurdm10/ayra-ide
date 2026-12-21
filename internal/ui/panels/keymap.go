package panels

import (
	"fmt"
	"strings"

	"asm-ide/internal/app"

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
			return key.Name(rest), mods, nil
		}
	}
}

// commandKeymap parses every command's key. Filters match exact modifiers
// (Required only), so F5 does not also fire on Shift+F5. The tab commands
// are left out of promptFilters because an open explorer prompt owns
// Ctrl+W and Ctrl+N as text-editing keys. A malformed key in the built-in
// table is a programming error and panics at startup.
func commandKeymap() (byKey map[shortcut]app.CommandID, filters, promptFilters []event.Filter) {
	byKey = map[shortcut]app.CommandID{}
	for _, c := range app.Commands() {
		name, mods, err := parseKey(c.Key)
		if err != nil {
			panic(fmt.Sprintf("command %s: %v", c.ID, err))
		}
		byKey[shortcut{name, mods}] = c.ID
		f := key.Filter{Name: name, Required: mods}
		filters = append(filters, f)
		if c.ID != app.CmdTabClose && c.ID != app.CmdTabNew {
			promptFilters = append(promptFilters, f)
		}
	}
	esc := key.Filter{Name: key.NameEscape}
	return byKey, append(filters, esc), append(promptFilters, esc)
}

// keyLabel returns "label (key)" for toolbar buttons, reading the key from
// the command table.
func keyLabel(label string, id app.CommandID) string {
	return label + " (" + app.CommandKey(id) + ")"
}
