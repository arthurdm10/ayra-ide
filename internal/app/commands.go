package app

// CommandID names a user action independently of how it is triggered.
type CommandID string

// Command IDs, shared by the shortcut dispatcher, docs/shortcuts.md, and
// future palette and keymap-preset features.
const (
	CmdRun              CommandID = "run.run"
	CmdDebugContinue    CommandID = "debug.continue"
	CmdDebugStop        CommandID = "debug.stop"
	CmdDebugRestart     CommandID = "debug.restart"
	CmdDebugInterrupt   CommandID = "debug.interrupt"
	CmdToggleBreakpoint CommandID = "debug.toggleBreakpoint"
	CmdStepOver         CommandID = "debug.stepOver"
	CmdStepInto         CommandID = "debug.stepInto"
	CmdStepOut          CommandID = "debug.stepOut"
	CmdRunToCursor      CommandID = "debug.runToCursor"
	CmdDiagNext         CommandID = "diag.next"
	CmdDiagPrev         CommandID = "diag.prev"
	CmdConsoleFocus     CommandID = "console.focus"
	CmdFileSave         CommandID = "file.save"
	CmdFileSaveAs       CommandID = "file.saveAs"
	CmdTabClose         CommandID = "tab.close"
	CmdTabNew           CommandID = "tab.new"
	CmdSettingsToggle   CommandID = "settings.toggle"
	CmdGotoDefinition   CommandID = "nav.gotoDefinition"
	CmdFindReferences   CommandID = "nav.findReferences"
	CmdFind             CommandID = "edit.find"
	CmdReplace          CommandID = "edit.replace"
	CmdWorkspaceSearch  CommandID = "search.workspace"
	CmdZoomIn           CommandID = "view.zoomIn"
	CmdZoomOut          CommandID = "view.zoomOut"
	CmdZoomReset        CommandID = "view.zoomReset"

	CmdFocusNextPanel   CommandID = "focus.nextPanel"
	CmdFocusPrevPanel   CommandID = "focus.prevPanel"
	CmdFocusRegisters   CommandID = "focus.registers"
	CmdFocusStack       CommandID = "focus.stack"
	CmdFocusMemory      CommandID = "focus.memory"
	CmdFocusDisassembly CommandID = "focus.disassembly"
)

// Command is one user action: the single source for shortcuts, the M6 palette, keymap presets, and docs/shortcuts.md.
type Command struct {
	ID    CommandID
	Title string
	// Key is the default shortcut in "Ctrl+Shift+F5" form: modifiers Ctrl,
	// Shift, Alt in that order, then one Gio key name.
	Key string
}

var commands = []Command{
	{CmdRun, "Run", "Ctrl+F5"},
	{CmdDebugContinue, "Start Debugging / Continue", "F5"},
	{CmdDebugStop, "Stop", "Shift+F5"},
	{CmdDebugRestart, "Restart Debugging", "Ctrl+Shift+F5"},
	{CmdDebugInterrupt, "Interrupt", "F6"},
	{CmdToggleBreakpoint, "Toggle Breakpoint", "F9"},
	{CmdStepOver, "Step Over (ni)", "F10"},
	{CmdStepInto, "Step Into (si)", "F11"},
	{CmdStepOut, "Step Out", "Shift+F11"},
	{CmdRunToCursor, "Run to Cursor", "Ctrl+F10"},
	{CmdDiagNext, "Next Diagnostic", "F8"},
	{CmdDiagPrev, "Previous Diagnostic", "Shift+F8"},
	{CmdConsoleFocus, "Focus Program Input", "Ctrl+`"},
	{CmdFileSave, "Save", "Ctrl+S"},
	{CmdFileSaveAs, "Save As…", "Ctrl+Shift+S"},
	{CmdTabClose, "Close Tab", "Ctrl+W"},
	{CmdTabNew, "New Scratch Tab", "Ctrl+N"},
	{CmdSettingsToggle, "Settings", "Ctrl+,"},
	{CmdGotoDefinition, "Go to Definition", "F12"},
	{CmdFindReferences, "Find References", "Shift+F12"},
	{CmdFind, "Find in File", "Ctrl+F"},
	{CmdReplace, "Replace in File", "Ctrl+H"},
	{CmdWorkspaceSearch, "Search in Workspace", "Ctrl+Shift+F"},
	{CmdZoomIn, "Zoom In", "Ctrl+="},
	{CmdZoomOut, "Zoom Out", "Ctrl+-"},
	{CmdZoomReset, "Reset Zoom", "Ctrl+0"},
	{CmdFocusNextPanel, "Focus Next Panel", "Ctrl+F6"},
	{CmdFocusPrevPanel, "Focus Previous Panel", "Ctrl+Shift+F6"},
	{CmdFocusRegisters, "Focus Registers", "Ctrl+Alt+G"},
	{CmdFocusStack, "Focus Stack", "Ctrl+Alt+K"},
	{CmdFocusMemory, "Focus Memory", "Ctrl+Alt+M"},
	{CmdFocusDisassembly, "Focus Disassembly", "Ctrl+Alt+D"},
}

// Commands returns a copy of the command table in display order.
func Commands() []Command { return append([]Command(nil), commands...) }

// CommandKey returns the shortcut for id, or "" for an unknown command.
// UI labels read keys through it so a key is never written down twice.
func CommandKey(id CommandID) string {
	for _, c := range commands {
		if c.ID == id {
			return c.Key
		}
	}
	return ""
}
