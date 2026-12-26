package app

import "github.com/arthurdm10/ayra-ide/internal/config"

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
// command with no key is left out, the gdb letters come last, and an unknown
// preset is treated as vscode.
func Bindings(preset string) []Binding {
	out := make([]Binding, 0, len(commands)+len(gdbExtraBindings))
	for _, c := range commands {
		if k := presetKey(preset, c); k != "" {
			out = append(out, Binding{ID: c.ID, Key: k})
		}
	}
	if preset == config.KeymapGDB {
		out = append(out, gdbExtraBindings...)
	}
	return out
}

// GDBPanelBindings returns the panel-only bindings the gdb preset adds, for
// docs/shortcuts.md and tests.
func GDBPanelBindings() []Binding { return append([]Binding(nil), gdbExtraBindings...) }

// KeyFor returns the global shortcut of id under preset, or "" when the
// command has none. UI labels read keys through it so a key is never written
// down twice.
func KeyFor(preset string, id CommandID) string {
	for _, c := range commands {
		if c.ID == id {
			return presetKey(preset, c)
		}
	}
	return ""
}
