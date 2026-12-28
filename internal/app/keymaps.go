package app

import (
	"fmt"
	"maps"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

// Binding binds one key chord to a command in a keymap preset.
type Binding struct {
	ID  CommandID
	Key string
	// PanelOnly marks a bare-letter chord that acts only while a Registers or
	// Inspector panel holds focus, so it can never fire while text is typed.
	PanelOnly bool
}

// jetbrainsKeys are the commands whose key differs from the VS Code table in
// the jetbrains preset; every other command keeps its VS Code key.
var jetbrainsKeys = map[CommandID]string{
	CmdRun:              "Shift+F10",
	CmdExplorerMenu:     "Ctrl+Shift+F10", // Shift+F10 is Run here
	CmdDebugContinue:    "F9",
	CmdDebugStop:        "Ctrl+F2",
	CmdDebugRestart:     "Ctrl+F5",
	CmdToggleBreakpoint: "Ctrl+F8",
	CmdStepOver:         "F8",
	CmdStepInto:         "F7",
	CmdStepOut:          "Shift+F8",
	CmdRunToCursor:      "Alt+F9",
	CmdEditBreakpoint:   "Ctrl+Shift+F8", // Alt+F9 is Run to Cursor here
	CmdRenameSymbol:     "Shift+F6",      // F2 is Next Diagnostic here
	CmdFormatDocument:   "Ctrl+Alt+L",
	CmdDiagNext:         "F2",
	CmdDiagPrev:         "Shift+F2",
	CmdConsoleFocus:     "Alt+F12",
	CmdTabClose:         "Ctrl+F4",
	CmdSettingsToggle:   "Ctrl+Alt+S",
	CmdGotoDefinition:   "Ctrl+B",
	CmdFindReferences:   "Alt+F7",
	CmdReplace:          "Ctrl+R",
	CmdPalette:          "Ctrl+Shift+A",
}

// gdbExtraBindings are the single letters the gdb preset adds on top of the
// VS Code keys. They are panel-scoped.
var gdbExtraBindings = []Binding{
	{CmdStepInto, "I", true},
	{CmdStepOver, "O", true},
	{CmdDebugContinue, "C", true},
	{CmdStepOut, "F", true},
}

// extraBindings are the second chords every preset gives a command. One holds
// only while the command has its preset key, so a custom key replaces both.
// Gio reports Ctrl+Shift+=, which keyboards print as Ctrl and +, as Ctrl+Shift++.
var extraBindings = []Binding{{ID: CmdZoomIn, Key: "Ctrl+Shift++"}}

// presetKey returns the chord of c under preset; presets other than
// jetbrains use the VS Code key stored in the command table.
func presetKey(preset string, c Command) string {
	if preset == config.KeymapJetBrains {
		if k, ok := jetbrainsKeys[c.ID]; ok {
			return k
		}
	}
	return c.Key
}

// Bindings returns every key binding of preset in command-table order. A
// command with no key is left out, the second chords and then the gdb letters
// come last, and an unknown preset is treated as vscode.
func Bindings(preset string) []Binding {
	out := make([]Binding, 0, len(commands)+len(extraBindings)+len(gdbExtraBindings))
	for _, c := range commands {
		if k := presetKey(preset, c); k != "" {
			out = append(out, Binding{ID: c.ID, Key: k})
		}
	}
	out = append(out, extraBindings...)
	if preset == config.KeymapGDB {
		out = append(out, gdbExtraBindings...)
	}
	return out
}

// GDBPanelBindings returns the panel-only bindings the gdb preset adds, for
// docs/shortcuts.md and tests.
func GDBPanelBindings() []Binding { return append([]Binding(nil), gdbExtraBindings...) }

// PresetKey returns the global shortcut preset gives id, or "" when it has none.
func PresetKey(preset string, id CommandID) string {
	for _, c := range commands {
		if c.ID == id {
			return presetKey(preset, c)
		}
	}
	return ""
}

// Keymap is a preset with the user's own keys applied. It is immutable.
type Keymap struct {
	Preset string
	// Warnings describes the custom entries that were ignored.
	Warnings []string
	bindings []Binding
	keys     map[CommandID]string
}

// ResolveKeymap applies custom, the keybindings field of config.json, to
// preset. A custom key takes its chord from the command the preset gives it to,
// which then has no key. An entry that is invalid is skipped with a warning, so
// a hand-edited file never breaks key setup.
func ResolveKeymap(preset string, custom map[string]string) Keymap {
	k := Keymap{Preset: preset, keys: make(map[CommandID]string, len(commands))}
	owner := map[string]CommandID{}
	known := map[string]bool{}
	for _, c := range commands {
		known[string(c.ID)] = true
		raw, ok := custom[string(c.ID)]
		if !ok {
			continue
		}
		if raw == "" {
			k.keys[c.ID] = ""
			continue
		}
		chord, err := ValidateChord(raw)
		if err != nil {
			k.Warnings = append(k.Warnings, fmt.Sprintf("%s: key %q ignored: %v", c.ID, raw, err))
			continue
		}
		if prev, dup := owner[chord]; dup {
			k.Warnings = append(k.Warnings, fmt.Sprintf("%s: %s is already set for %s", c.ID, chord, prev))
			k.keys[c.ID] = ""
			continue
		}
		owner[chord] = c.ID
		k.keys[c.ID] = chord
	}
	for _, id := range slices.Sorted(maps.Keys(custom)) {
		if !known[id] {
			k.Warnings = append(k.Warnings, fmt.Sprintf("%s: no such command", id))
		}
	}
	for _, c := range commands {
		chord, set := k.keys[c.ID]
		if !set {
			chord = presetKey(preset, c)
			if _, taken := owner[chord]; taken {
				chord = ""
			}
			k.keys[c.ID] = chord
		}
		if chord != "" {
			k.bindings = append(k.bindings, Binding{ID: c.ID, Key: chord})
		}
	}
	for _, b := range extraBindings {
		if _, taken := owner[b.Key]; !taken && k.keys[b.ID] == PresetKey(preset, b.ID) {
			k.bindings = append(k.bindings, b)
		}
	}
	if preset == config.KeymapGDB {
		k.bindings = append(k.bindings, gdbExtraBindings...)
	}
	return k
}

// Bindings returns every key binding in command-table order, the second chords
// and then the gdb letters last. The caller must not modify it.
func (k Keymap) Bindings() []Binding { return k.bindings }

// KeyFor returns the global shortcut of id, or "" when it has none. UI labels
// read keys through it so a key is never written down twice.
func (k Keymap) KeyFor(id CommandID) string { return k.keys[id] }

// Owner returns the command chord runs. The gdb letters do not count: they act
// only in panels and cannot be chosen as a custom key.
func (k Keymap) Owner(chord string) (CommandID, bool) {
	for _, b := range k.bindings {
		if b.Key == chord && !b.PanelOnly {
			return b.ID, true
		}
	}
	return "", false
}

// Rebind returns a copy of custom in which id has chord, or no key when chord
// is "". It drops any other custom entry for chord, and id's own entry when
// chord is what the preset already gives it, so the file holds only differences.
func Rebind(custom map[string]string, preset string, id CommandID, chord string) map[string]string {
	out := maps.Clone(custom)
	if out == nil {
		out = map[string]string{}
	}
	maps.DeleteFunc(out, func(_, key string) bool {
		c, err := ValidateChord(key)
		return err == nil && c == chord
	})
	if chord == PresetKey(preset, id) {
		delete(out, string(id))
	} else {
		out[string(id)] = chord
	}
	return out
}
