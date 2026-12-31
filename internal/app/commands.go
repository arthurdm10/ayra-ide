package app

// CommandID names a user action independently of how it is triggered.
type CommandID string

// Command IDs, shared by the shortcut dispatcher, docs/shortcuts.md, and
// future palette and keymap-preset features.
const (
	CmdRun                     CommandID = "run.run"
	CmdRunTestcases            CommandID = "run.testcases"
	CmdSizeReport              CommandID = "build.sizeReport"
	CmdDebugContinue           CommandID = "debug.continue"
	CmdDebugStop               CommandID = "debug.stop"
	CmdDebugRestart            CommandID = "debug.restart"
	CmdDebugInterrupt          CommandID = "debug.interrupt"
	CmdToggleBreakpoint        CommandID = "debug.toggleBreakpoint"
	CmdEditBreakpoint          CommandID = "debug.editBreakpoint"
	CmdToggleBreakpointEnabled CommandID = "debug.toggleBreakpointEnabled"
	CmdStepOver                CommandID = "debug.stepOver"
	CmdStepInto                CommandID = "debug.stepInto"
	CmdStepOut                 CommandID = "debug.stepOut"
	CmdRunToCursor             CommandID = "debug.runToCursor"
	CmdRunThroughLine          CommandID = "debug.runThroughLine"
	CmdTraceLine               CommandID = "debug.traceLine"
	CmdClearTrace              CommandID = "debug.clearTrace"
	CmdNewScratchpad           CommandID = "scratchpad.new"
	CmdSetNextInstruction      CommandID = "debug.setNextInstruction"
	CmdToggleSyscallCatch      CommandID = "debug.toggleSyscallCatch"
	CmdContinueToSyscall       CommandID = "debug.continueToSyscall"
	CmdContinueToCall          CommandID = "debug.continueToCall"
	CmdToggleABICheck          CommandID = "debug.toggleAbiCheck"
	CmdRenameSymbol            CommandID = "refactor.renameSymbol"
	CmdUndoRename              CommandID = "refactor.undoRename"
	CmdFormatDocument          CommandID = "edit.formatDocument"
	CmdToggleComment           CommandID = "edit.toggleComment"
	CmdToggleListing           CommandID = "view.toggleMachineCode"
	CmdClearCoverage           CommandID = "debug.clearCoverage"
	CmdToggleInlays            CommandID = "view.toggleHistoryInlays"
	CmdToggleRecord            CommandID = "debug.toggleRecord"
	CmdRecordReplay            CommandID = "debug.recordReplay"
	CmdReverseStepInto         CommandID = "debug.reverseStepInto"
	CmdReverseStepOver         CommandID = "debug.reverseStepOver"
	CmdReverseContinue         CommandID = "debug.reverseContinue"
	CmdHistoryBack             CommandID = "debug.historyBack"
	CmdHistoryForward          CommandID = "debug.historyForward"
	CmdHistoryLive             CommandID = "debug.historyLive"
	CmdDiagNext                CommandID = "diag.next"
	CmdDiagPrev                CommandID = "diag.prev"
	CmdConsoleFocus            CommandID = "console.focus"
	CmdFileSave                CommandID = "file.save"
	CmdFileSaveAs              CommandID = "file.saveAs"
	CmdTabClose                CommandID = "tab.close"
	CmdTabNew                  CommandID = "tab.new"
	CmdSettingsToggle          CommandID = "settings.toggle"
	CmdGotoDefinition          CommandID = "nav.gotoDefinition"
	CmdFindReferences          CommandID = "nav.findReferences"
	CmdExplain                 CommandID = "ai.explain"
	CmdFind                    CommandID = "edit.find"
	CmdReplace                 CommandID = "edit.replace"
	CmdWorkspaceSearch         CommandID = "search.workspace"
	CmdFold                    CommandID = "edit.fold"
	CmdUnfold                  CommandID = "edit.unfold"
	CmdFoldFunctions           CommandID = "edit.foldFunctions"
	CmdFoldOthers              CommandID = "edit.foldOthers"
	CmdUnfoldAll               CommandID = "edit.unfoldAll"
	CmdToggleFocusMode         CommandID = "view.toggleFocusMode"
	CmdZoomIn                  CommandID = "view.zoomIn"
	CmdZoomOut                 CommandID = "view.zoomOut"
	CmdZoomReset               CommandID = "view.zoomReset"

	CmdFocusNextPanel   CommandID = "focus.nextPanel"
	CmdFocusPrevPanel   CommandID = "focus.prevPanel"
	CmdFocusRegisters   CommandID = "focus.registers"
	CmdFocusStack       CommandID = "focus.stack"
	CmdFocusMemory      CommandID = "focus.memory"
	CmdFocusDisassembly CommandID = "focus.disassembly"
	CmdFocusSIMD        CommandID = "focus.simd"
	CmdFocusWatchpoints CommandID = "focus.watchpoints"
	CmdFocusHistory     CommandID = "focus.history"
	CmdFocusTrace       CommandID = "focus.trace"
	CmdFocusVMMap       CommandID = "focus.vmmap"
	CmdCycleSIMDFormat  CommandID = "simd.cycleFormat"
	CmdCopySIMD         CommandID = "simd.copy"

	CmdPalette           CommandID = "palette.open"
	CmdCycleAssembler    CommandID = "toolchain.cycleAssembler"
	CmdToggleSyntax      CommandID = "view.toggleSyntax"
	CmdToggleDisasmMain  CommandID = "view.toggleDisasmMain"
	CmdCycleRegFormat    CommandID = "inspector.cycleFormat"
	CmdToggleZebra       CommandID = "inspector.toggleZebra"
	CmdCopyRegisters     CommandID = "inspector.copyRegisters"
	CmdCopyPanel         CommandID = "inspector.copyPanel"
	CmdMemoryGrouping    CommandID = "memory.cycleGrouping"
	CmdMemoryASCII       CommandID = "memory.toggleAscii"
	CmdConsoleClear      CommandID = "console.clear"
	CmdImportVSCodeTheme CommandID = "settings.importVSCodeTheme"
	CmdConsoleGDBMode    CommandID = "console.toggleGdb"
	CmdOpenFolder        CommandID = "workspace.openFolder"
	CmdOpenFile          CommandID = "workspace.openFile"
	CmdCloseFolder       CommandID = "workspace.closeFolder"
	CmdNewFile           CommandID = "workspace.newFile"
	CmdRenameFile        CommandID = "workspace.rename"
	CmdRefreshWorkspace  CommandID = "workspace.refresh"
	CmdExplorerMenu      CommandID = "workspace.contextMenu"
	CmdOpenBinary        CommandID = "binary.open"
	CmdCloseBinary       CommandID = "binary.close"
	CmdBinaryGoto        CommandID = "binary.goto"
	CmdBinaryBack        CommandID = "binary.back"
	CmdBinaryForward     CommandID = "binary.forward"
	CmdBinarySearch      CommandID = "binary.search"
	CmdBinaryGraph       CommandID = "binary.graph"
	CmdDebugBinary       CommandID = "binary.debug"
	CmdTabNext           CommandID = "tab.next"
	CmdTabPrev           CommandID = "tab.prev"
	CmdTutorialOpen      CommandID = "tutorial.open"
	CmdTutorialNext      CommandID = "tutorial.nextStep"
	CmdTutorialPrev      CommandID = "tutorial.prevStep"
	CmdTutorialHint      CommandID = "tutorial.hint"
	CmdTutorialReset     CommandID = "tutorial.reset"
	CmdTutorialTrashOld  CommandID = "tutorial.trashOld"
)

// Command is one user action: the single source for shortcuts, the M6 palette, keymap presets, and docs/shortcuts.md.
type Command struct {
	ID    CommandID
	Title string
	// Key is the default shortcut in "Ctrl+Shift+F5" form: modifiers Ctrl,
	// Shift, Alt in that order, then one key name. "" means palette-only: the
	// command has no default key.
	Key string
}

var commands = []Command{
	{CmdRun, "Run", "Ctrl+F5"},
	{CmdRunTestcases, "Run Testcases", ""},
	{CmdSizeReport, "Show Size Report (Sections & Symbols)", ""},
	{CmdDebugContinue, "Start Debugging / Continue", "F5"},
	{CmdDebugStop, "Stop", "Shift+F5"},
	{CmdDebugRestart, "Restart Debugging", "Ctrl+Shift+F5"},
	{CmdDebugInterrupt, "Interrupt", "F6"},
	{CmdToggleBreakpoint, "Toggle Breakpoint", "F9"},
	{CmdEditBreakpoint, "Edit Breakpoint…", "Alt+F9"},
	{CmdToggleBreakpointEnabled, "Enable/Disable Breakpoint", "Ctrl+F9"},
	{CmdStepOver, "Step Over (ni)", "F10"},
	{CmdStepInto, "Step Into (si)", "F11"},
	{CmdStepOut, "Step Out", "Shift+F11"},
	{CmdRunToCursor, "Run to Cursor", "Ctrl+F10"},
	{CmdRunThroughLine, "Run Through This Line", "Ctrl+Enter"},
	{CmdTraceLine, "Trace This Line…", "Ctrl+Shift+F9"},
	{CmdClearTrace, "Clear Trace", ""},
	{CmdNewScratchpad, "New Scratchpad", ""},
	{CmdSetNextInstruction, "Set Next Instruction", ""},
	{CmdToggleSyscallCatch, "Toggle Syscall Catchpoints", ""},
	{CmdContinueToSyscall, "Continue until Syscall", ""},
	{CmdContinueToCall, "Continue until Call", ""},
	{CmdToggleABICheck, "Toggle ABI Checker (System V)", ""},
	{CmdRenameSymbol, "Rename Symbol…", "F2"},
	{CmdUndoRename, "Undo Last Rename", ""},
	{CmdFormatDocument, "Format Document", "Shift+Alt+F"},
	{CmdToggleComment, "Toggle Comment", "Ctrl+/"},
	{CmdToggleListing, "Toggle Machine-Code Bytes", ""},
	{CmdClearCoverage, "Clear Executed-Line Coverage", ""},
	{CmdToggleInlays, "Toggle History Inlays", ""},
	{CmdToggleRecord, "Toggle Execution Recording (record full)", ""},
	{CmdRecordReplay, "Record and Replay (rr)", ""},
	{CmdReverseStepInto, "Reverse Step Into (rsi)", "Alt+F11"},
	{CmdReverseStepOver, "Reverse Step Over (rni)", "Alt+F10"},
	{CmdReverseContinue, "Reverse Continue", "Alt+F5"},
	{CmdHistoryBack, "Inspect Previous Stop Snapshot", ""},
	{CmdHistoryForward, "Inspect Next Stop Snapshot", ""},
	{CmdHistoryLive, "Return to Live Debug State", ""},
	{CmdDiagNext, "Next Diagnostic", "F8"},
	{CmdDiagPrev, "Previous Diagnostic", "Shift+F8"},
	{CmdConsoleFocus, "Focus Program Input", "Ctrl+`"},
	{CmdFileSave, "Save", "Ctrl+S"},
	{CmdFileSaveAs, "Save As…", "Ctrl+Shift+S"},
	{CmdTabClose, "Close Tab", "Ctrl+W"},
	{CmdTabNew, "New Scratch Tab", "Ctrl+N"},
	{CmdSettingsToggle, "Settings", "Ctrl+,"},
	{CmdImportVSCodeTheme, "Import VS Code Theme…", ""},
	{CmdGotoDefinition, "Go to Definition", "F12"},
	{CmdFindReferences, "Find References", "Shift+F12"},
	{CmdExplain, "Explain with AI…", ""},
	{CmdFind, "Find in File", "Ctrl+F"},
	{CmdReplace, "Replace in File", "Ctrl+H"},
	{CmdWorkspaceSearch, "Search in Workspace", "Ctrl+Shift+F"},
	{CmdFold, "Fold", "Ctrl+Alt+["},
	{CmdUnfold, "Unfold", "Ctrl+Alt+]"},
	{CmdFoldFunctions, "Fold All Functions", ""},
	{CmdFoldOthers, "Fold All Except Current Function", ""},
	{CmdUnfoldAll, "Unfold All", ""},
	{CmdToggleFocusMode, "Toggle Focus Mode (Only Current Function Open)", ""},
	{CmdZoomIn, "Zoom In", "Ctrl+="},
	{CmdZoomOut, "Zoom Out", "Ctrl+-"},
	{CmdZoomReset, "Reset Zoom", "Ctrl+0"},
	{CmdFocusNextPanel, "Focus Next Panel", "Ctrl+F6"},
	{CmdFocusPrevPanel, "Focus Previous Panel", "Ctrl+Shift+F6"},
	{CmdFocusRegisters, "Focus Registers", "Ctrl+Alt+G"},
	{CmdFocusStack, "Focus Stack", "Ctrl+Alt+K"},
	{CmdFocusMemory, "Focus Memory", "Ctrl+Alt+M"},
	{CmdFocusDisassembly, "Focus Disassembly", "Ctrl+Alt+D"},
	{CmdFocusSIMD, "Focus SIMD", ""},
	{CmdFocusWatchpoints, "Focus Watchpoints", ""},
	{CmdFocusHistory, "Focus History", ""},
	{CmdFocusTrace, "Focus Trace", ""},
	{CmdFocusVMMap, "Focus Memory Map (vmmap)", ""},
	{CmdCycleSIMDFormat, "Cycle SIMD Lane Format", ""},
	{CmdCopySIMD, "Copy SIMD Registers as Text", ""},
	{CmdPalette, "Command Palette", "Ctrl+Shift+P"},
	{CmdCycleAssembler, "Switch Assembler (GAS/NASM/Clang)", ""},
	{CmdToggleSyntax, "Toggle Intel/AT&T Syntax", ""},
	{CmdToggleDisasmMain, "Move Disassembly to/from Main Panel", ""},
	{CmdCycleRegFormat, "Cycle Trace Value Format", ""},
	{CmdToggleZebra, "Toggle Zebra Striping", ""},
	{CmdCopyRegisters, "Copy Registers as Text", ""},
	{CmdCopyPanel, "Copy Inspector Panel as Text", ""},
	{CmdMemoryGrouping, "Cycle Memory Grouping (1/2/4/8)", ""},
	{CmdMemoryASCII, "Toggle Memory ASCII Column", ""},
	{CmdConsoleClear, "Clear Console", ""},
	{CmdConsoleGDBMode, "Toggle GDB Console Mode", ""},
	{CmdOpenFolder, "Open Folder…", ""},
	{CmdOpenFile, "Open File…", "Ctrl+O"},
	{CmdCloseFolder, "Close Folder", ""},
	{CmdNewFile, "New File…", ""},
	{CmdRenameFile, "Rename File…", ""},
	{CmdRefreshWorkspace, "Refresh Workspace", ""},
	{CmdExplorerMenu, "Explorer Menu", "Shift+F10"},
	{CmdOpenBinary, "Open Binary…", ""},
	{CmdCloseBinary, "Close Binary", ""},
	{CmdBinaryGoto, "Go to Symbol or Address…", "Ctrl+G"},
	{CmdBinaryBack, "Back in Disassembly", "Alt+Left"},
	{CmdBinaryForward, "Forward in Disassembly", "Alt+Right"},
	{CmdBinarySearch, "Search Disassembly…", ""},
	{CmdBinaryGraph, "Show Control-Flow Graph", ""},
	{CmdDebugBinary, "Debug Binary…", ""},
	{CmdTabNext, "Next Tab", "Ctrl+Tab"},
	{CmdTabPrev, "Previous Tab", "Ctrl+Shift+Tab"},
	{CmdTutorialOpen, "Open Lessons (Learn)", ""},
	{CmdTutorialNext, "Next Lesson Step", ""},
	{CmdTutorialPrev, "Previous Lesson Step", ""},
	{CmdTutorialHint, "Show Lesson Hint", ""},
	{CmdTutorialReset, "Reset Lesson…", ""},
	{CmdTutorialTrashOld, "Move Old Lesson Folders to Trash", ""},
}

// Commands returns a copy of the command table in display order.
func Commands() []Command { return append([]Command(nil), commands...) }
