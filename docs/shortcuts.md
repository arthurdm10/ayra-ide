# Keyboard shortcuts

Shortcuts work wherever focus is, except that the `gdb` preset's letters act only in panels. Commands without a key are in the Command Palette. A key fires only with exactly its listed modifiers, so `F5` does not also fire on `Shift+F5`.

| VS Code (default) | JetBrains | Command | ID |
| --- | --- | --- | --- |
| `Ctrl+F5` | `Shift+F10` | Run | `run.run` |
| — | — | Run Testcases | `run.testcases` |
| — | — | Show Size Report (Sections & Symbols) | `build.sizeReport` |
| `F5` | `F9` | Start Debugging / Continue | `debug.continue` |
| `Shift+F5` | `Ctrl+F2` | Stop | `debug.stop` |
| `Ctrl+Shift+F5` | `Ctrl+F5` | Restart Debugging | `debug.restart` |
| `F6` | `F6` | Interrupt | `debug.interrupt` |
| `F9` | `Ctrl+F8` | Toggle Breakpoint | `debug.toggleBreakpoint` |
| `Alt+F9` | `Ctrl+Shift+F8` | Edit Breakpoint… | `debug.editBreakpoint` |
| `Ctrl+F9` | `Ctrl+F9` | Enable/Disable Breakpoint | `debug.toggleBreakpointEnabled` |
| `F10` | `F8` | Step Over (ni) | `debug.stepOver` |
| `F11` | `F7` | Step Into (si) | `debug.stepInto` |
| `Shift+F11` | `Shift+F8` | Step Out | `debug.stepOut` |
| `Ctrl+F10` | `Alt+F9` | Run to Cursor | `debug.runToCursor` |
| `Ctrl+Enter` | `Ctrl+Enter` | Run Through This Line | `debug.runThroughLine` |
| `Ctrl+Shift+F9` | `Ctrl+Shift+F9` | Trace This Line… | `debug.traceLine` |
| — | — | Clear Trace | `debug.clearTrace` |
| — | — | New Scratchpad | `scratchpad.new` |
| — | — | Set Next Instruction | `debug.setNextInstruction` |
| — | — | Toggle Syscall Catchpoints | `debug.toggleSyscallCatch` |
| — | — | Continue until Syscall | `debug.continueToSyscall` |
| — | — | Toggle ABI Checker (System V) | `debug.toggleAbiCheck` |
| `F2` | `Shift+F6` | Rename Symbol… | `refactor.renameSymbol` |
| — | — | Undo Last Rename | `refactor.undoRename` |
| `Shift+Alt+F` | `Ctrl+Alt+L` | Format Document | `edit.formatDocument` |
| `Ctrl+/` | `Ctrl+/` | Toggle Comment | `edit.toggleComment` |
| — | — | Toggle Machine-Code Bytes | `view.toggleMachineCode` |
| — | — | Continue until Call | `debug.continueToCall` |
| — | — | Clear Executed-Line Coverage | `debug.clearCoverage` |
| — | — | Toggle History Inlays | `view.toggleHistoryInlays` |
| — | — | Toggle Execution Recording (record full) | `debug.toggleRecord` |
| — | — | Record and Replay (rr) | `debug.recordReplay` |
| `Alt+F11` | `Alt+F11` | Reverse Step Into (rsi) | `debug.reverseStepInto` |
| `Alt+F10` | `Alt+F10` | Reverse Step Over (rni) | `debug.reverseStepOver` |
| `Alt+F5` | `Alt+F5` | Reverse Continue | `debug.reverseContinue` |
| — | — | Inspect Previous Stop Snapshot | `debug.historyBack` |
| — | — | Inspect Next Stop Snapshot | `debug.historyForward` |
| — | — | Return to Live Debug State | `debug.historyLive` |
| `F8` | `F2` | Next Diagnostic | `diag.next` |
| `Shift+F8` | `Shift+F2` | Previous Diagnostic | `diag.prev` |
| `` Ctrl+` `` | `Alt+F12` | Focus Program Input | `console.focus` |
| `Ctrl+S` | `Ctrl+S` | Save | `file.save` |
| `Ctrl+Shift+S` | `Ctrl+Shift+S` | Save As… | `file.saveAs` |
| `Ctrl+W` | `Ctrl+F4` | Close Tab | `tab.close` |
| `Ctrl+N` | `Ctrl+N` | New Scratch Tab | `tab.new` |
| `Ctrl+,` | `Ctrl+Alt+S` | Settings | `settings.toggle` |
| — | — | Import VS Code Theme… | `settings.importVSCodeTheme` |
| `F12` | `Ctrl+B` | Go to Definition | `nav.gotoDefinition` |
| `Shift+F12` | `Alt+F7` | Find References | `nav.findReferences` |
| — | — | Explain with AI… | `ai.explain` |
| `Ctrl+F` | `Ctrl+F` | Find in File | `edit.find` |
| `Ctrl+H` | `Ctrl+R` | Replace in File | `edit.replace` |
| `Ctrl+Shift+F` | `Ctrl+Shift+F` | Search in Workspace | `search.workspace` |
| `Ctrl+Alt+[` | `Ctrl+Alt+[` | Fold | `edit.fold` |
| `Ctrl+Alt+]` | `Ctrl+Alt+]` | Unfold | `edit.unfold` |
| — | — | Fold All Functions | `edit.foldFunctions` |
| — | — | Fold All Except Current Function | `edit.foldOthers` |
| — | — | Unfold All | `edit.unfoldAll` |
| — | — | Toggle Focus Mode (Only Current Function Open) | `view.toggleFocusMode` |
| `Ctrl+=` | `Ctrl+=` | Zoom In | `view.zoomIn` |
| `Ctrl+-` | `Ctrl+-` | Zoom Out | `view.zoomOut` |
| `Ctrl+0` | `Ctrl+0` | Reset Zoom | `view.zoomReset` |
| `Ctrl+F6` | `Ctrl+F6` | Focus Next Panel | `focus.nextPanel` |
| `Ctrl+Shift+F6` | `Ctrl+Shift+F6` | Focus Previous Panel | `focus.prevPanel` |
| `Ctrl+Alt+G` | `Ctrl+Alt+G` | Focus Registers | `focus.registers` |
| `Ctrl+Alt+K` | `Ctrl+Alt+K` | Focus Stack | `focus.stack` |
| `Ctrl+Alt+M` | `Ctrl+Alt+M` | Focus Memory | `focus.memory` |
| `Ctrl+Alt+D` | `Ctrl+Alt+D` | Focus Disassembly | `focus.disassembly` |
| — | — | Focus SIMD | `focus.simd` |
| — | — | Focus Watchpoints | `focus.watchpoints` |
| — | — | Focus History | `focus.history` |
| — | — | Focus Trace | `focus.trace` |
| — | — | Focus Memory Map (vmmap) | `focus.vmmap` |
| — | — | Cycle SIMD Lane Format | `simd.cycleFormat` |
| — | — | Copy SIMD Registers as Text | `simd.copy` |
| `Ctrl+Shift+P` | `Ctrl+Shift+A` | Command Palette | `palette.open` |
| — | — | Switch Assembler (GAS/NASM/Clang) | `toolchain.cycleAssembler` |
| — | — | Toggle Intel/AT&T Syntax | `view.toggleSyntax` |
| — | — | Move Disassembly to/from Main Panel | `view.toggleDisasmMain` |
| — | — | Cycle Trace Value Format | `inspector.cycleFormat` |
| — | — | Toggle Zebra Striping | `inspector.toggleZebra` |
| — | — | Copy Registers as Text | `inspector.copyRegisters` |
| — | — | Copy Inspector Panel as Text | `inspector.copyPanel` |
| — | — | Cycle Memory Grouping (1/2/4/8) | `memory.cycleGrouping` |
| — | — | Toggle Memory ASCII Column | `memory.toggleAscii` |
| — | — | Clear Console | `console.clear` |
| — | — | Toggle GDB Console Mode | `console.toggleGdb` |
| — | — | Open Folder… | `workspace.openFolder` |
| `Ctrl+O` | `Ctrl+O` | Open File… | `workspace.openFile` |
| — | — | Close Folder | `workspace.closeFolder` |
| — | — | New File… | `workspace.newFile` |
| — | — | Rename File… | `workspace.rename` |
| — | — | Refresh Workspace | `workspace.refresh` |
| `Shift+F10` | `Ctrl+Shift+F10` | Explorer Menu | `workspace.contextMenu` |
| — | — | Open Binary… | `binary.open` |
| — | — | Close Binary | `binary.close` |
| `Ctrl+G` | `Ctrl+G` | Go to Symbol or Address… | `binary.goto` |
| `Alt+Left` | `Alt+Left` | Back in Disassembly | `binary.back` |
| `Alt+Right` | `Alt+Right` | Forward in Disassembly | `binary.forward` |
| — | — | Search Disassembly… | `binary.search` |
| — | — | Show Control-Flow Graph | `binary.graph` |
| — | — | Debug Binary… | `binary.debug` |
| `Ctrl+Tab` | `Ctrl+Tab` | Next Tab | `tab.next` |
| `Ctrl+Shift+Tab` | `Ctrl+Shift+Tab` | Previous Tab | `tab.prev` |
| — | — | Open Lessons (Learn) | `tutorial.open` |
| — | — | Next Lesson Step | `tutorial.nextStep` |
| — | — | Previous Lesson Step | `tutorial.prevStep` |
| — | — | Show Lesson Hint | `tutorial.hint` |
| — | — | Reset Lesson… | `tutorial.reset` |
| — | — | Move Old Lesson Folders to Trash | `tutorial.trashOld` |

A `—` means the command has no default key and is reached through the Command Palette (`Ctrl+Shift+P`). The JetBrains column applies when `keymap_preset` is `jetbrains`; a command without a listed difference keeps its VS Code key in both. The text on this page names the default VS Code keys; look up the JetBrains ones in the table. Pick the preset in Settings (**Keybindings** tab) or set `keymap_preset` in `config.json` (see [configuration.md](configuration.md)).

`Ctrl+Shift+=` (printed as `Ctrl` and `+` on many keyboards) also zooms in, in every preset. It comes with `Ctrl+=`: rebinding Zoom In, removing its key or giving `Ctrl+=` to another command drops it too, and another command can take `Ctrl+Shift+=` without touching `Ctrl+=`.

## Changing a shortcut

The tables here list what the presets give. To change a key, open Settings (`Ctrl+,`) → **Keybindings**, find the command, click its key and press the new one. It applies when you release it and is saved to [`keybindings`](configuration.md#custom-keys-keybindings) in `config.json`.

- `Escape` cancels the recording and `Backspace` removes the key.
- If another command has the key, **Replace** takes it and **Cancel** leaves both as they were.
- **Reset** gives a command its preset key back. It appears only when the key differs from the preset.
- A shortcut needs `Ctrl` or `Alt`, or must be a function key. Keys that edit text (`Ctrl+C`, `Ctrl+Left`), `Ctrl+D` and `Ctrl+Alt+F1`–`F12` cannot be used.

The letters of the GDB preset and the contextual keys below cannot be changed.

## GDB preset

The `gdb` preset keeps every VS Code key and adds single letters that work only while the Registers or the Stack/Memory/Disassembly panel has focus (`Ctrl+F6`, `Ctrl+Alt+G/K/M/D`). They never fire while a text field, the code editor, the find bar or the command palette has focus, so typing `i`, `o`, `c` or `f` still types.

| Key | Command | ID |
| --- | --- | --- |
| `I` | Step Into (si) | `debug.stepInto` |
| `O` | Step Over (ni) | `debug.stepOver` |
| `C` | Start Debugging / Continue | `debug.continue` |
| `F` | Step Out | `debug.stepOut` |

## Contextual keys

- `Ctrl+F6` / `Ctrl+Shift+F6` cycle focus through Explorer, Editor, Registers, Stack/Memory/Disassembly and Console (`F6` stays Interrupt). A focused panel shows a focus ring and scrolls with `↑` `↓` `PgUp` `PgDn` `Home` `End`. Some views of the disassembly differ (see below): in the **Listing**, `↑` / `↓` move the selected instruction instead of scrolling, and on the graph canvas `↑` / `↓` move the selected instruction while `PgUp` `PgDn` `Home` `End` scroll.
- `Ctrl+Shift+P` (`Ctrl+Shift+A` under `jetbrains`) opens the Command Palette: type to filter every command by title or ID, `↑` / `↓` to move, `Enter` to run, `Escape` to close. Commands marked `—` above have no default key: run them from here, or from their button or menu item where there is one.
- `Ctrl+Tab` / `Ctrl+Shift+Tab` switch to the next and previous editor tab, wrapping around. The Disassembly tab, when it is in the main panel, comes last.
- In the static disassembly **Listing**, `↑` / `↓` move the selected instruction and `Enter` follows its call, jump or reference.
- In the live disassembly of a debug session, `↑` / `↓` move the selected instruction instead of scrolling. Each stop selects the current instruction.
- In the **Graph** view of a binary, `↑` / `↓` move the selected instruction, `Enter` follows a call or jump, `PgUp` / `PgDn` scroll by a canvas height, `Home` / `End` go to the top and bottom of the graph, `←` / `→` scroll sideways by a canvas width, `Tab` leaves the graph, and `Escape` returns to the listing. These keys act only while the canvas has focus. See [binary-analysis.md](binary-analysis.md#control-flow-graph).
- In the question **Debug Binary** asks, focus starts on **Cancel** and only `Escape` acts as a shortcut. In the listing of an opened binary, `Tab` reaches the row's breakpoint column and, while paused, its set-next-instruction and run-to buttons.
- `Ctrl+G`, `Alt+Left` / `Alt+Right`, **Search Disassembly** and **Show Control-Flow Graph** act only while there is a static disassembly to show. In a debug session of your source they do nothing.
- `Ctrl+/` comments out the selected lines, or the caret's line, with `#` for GAS and Clang and `;` for NASM. If all of them are comments already, it removes one marker from each, also `//` in GAS and Clang and a leading `/` in GAS. Blank lines stay as they are, and so do the lines of a `/* */` comment that is only partly selected. Lines such as `#include` and `#define` count as code. On a keyboard where `/` needs `Shift`, choose another key as [described above](#changing-a-shortcut).
- Typing an opening bracket or quote also adds the closing one. Typing the closing one then moves over it, and `Backspace` between the two removes both.
- `Ctrl+Space` triggers code completion manually at the caret. In the list, `↑` / `↓` move, `Enter` or `Tab` accepts and `Escape` closes.
- In the Find/Replace bar, `Enter` goes to the next match from the Find field and replaces the current match from the Replace field.
- In the Explorer menu, `↑` `↓` `Home` `End` move, `Enter` or `Space` chooses, and `Escape` or `Tab` closes it.
- `Escape` returns focus to the main panel from any other, including Program Input (the Console row labelled `stdin`). It closes the Completion popup, Settings, the Breakpoint dialog, the VS Code theme import, the Find/Replace bar, Hover/Signature Help, the Explorer menu, or an Explorer or unsaved-changes dialog, and cancels an Explorer drag or the edit of a register or SIMD value.
- `Enter` sends the typed line to the running program; `Ctrl+D` sends end-of-input (both in Program Input).
- While an Explorer dialog, the unsaved-changes prompt, the Breakpoint dialog or the VS Code theme import is open, `Escape` is the only shortcut that acts. While the Command Palette is open only its own key and `Escape` act; while Settings is open only `Ctrl+,` and `Escape` act, and while it records a shortcut neither does: `Escape` cancels the recording.
- In Settings, `Enter` or `Space` opens the focused dropdown list. `Up`, `Down`, `Home` and `End` move the highlight, `Enter` or `Space` chooses it, and `Escape`, `Tab` or a click outside closes the list without a change. `Escape` closes an open list before it closes Settings.

## Disassembly in the main panel

While the **Disassembly** tab is in front of the source (see [binary-analysis.md](binary-analysis.md#in-the-main-panel)), commands never act on the source behind it:

| Command | Acts on |
| --- | --- |
| Toggle Breakpoint | the selected instruction |
| Run to Cursor, Set Next Instruction | the selected instruction, while the program is paused |
| Find in File | Search Disassembly, in a static listing |
| Edit or Enable/Disable Breakpoint, Run Through This Line, Trace This Line, Replace, Rename Symbol, Undo Last Rename, Format Document, Toggle Comment, Go to Definition, Find References | nothing: the Console says that a source tab is needed |

In a static disassembly the selected instruction counts only in the **Listing** and **Graph** views, which show it. Run, Debug, the step commands and Save work as they do on the source. `Escape` goes from the graph to the listing, and from there to the source; `Ctrl+W` moves the panel back to the inspector. The panel takes the editor's place in the `Ctrl+F6` order, and the `gdb` preset's letters work in it.

## Undo

Each tab has its own undo history, which is still there after you look at another tab. It covers what Format Document, Rename Symbol and a reload from disk changed: each is one step. Only the 16 tabs shown last keep their history, and fewer when they are very large; closing a tab, or opening another folder, ends it. Undoing the deletion of a line also brings its breakpoint back, but a debug session that is under way stops there only after the next build.

**Undo Last Rename** (Command Palette) takes a rename back in every file it changed, and leaves the files unsaved. It changes nothing if one of them was edited since: undo that edit first.

## Code folding

An arrow in the gutter marks each line that can be folded: functions, labels inside them, macros, sections, conditional blocks, and comments of three or more lines. Click it, or press `Ctrl+Alt+[` with the caret inside; pressing again folds the part around it. A folded line says how many lines it hides, and shows ● for a breakpoint among them and × or ▲ for an error or warning. Click that text, or press `Ctrl+Alt+]` on the line, to unfold.

- A function goes on until the next one. A label starts a function if it is `_start` or `main`, is exported, is called, or follows code that cannot run into it while nothing jumps to it. A function that is reached only through a pointer, and that the code above runs into, counts as part of that code.
- A fold opens by itself when the program stops in it, or when a search, a diagnostic, Go to Definition or an undo puts the caret there.
- **Focus mode** keeps only the current function open: the one where the program is paused, or else the one with the caret.
- Folds are kept for each open tab and restored the next time the folder opens, except where the line has changed since.

## Gutter markers

Rest the pointer on the gutter to read what the markers of a line say. `Escape` closes the card.

To stop only when something is true, make a **conditional breakpoint**: `Ctrl`+click the breakpoint column or the line number, type a condition such as `$rcx == 2`, and press `Enter`. Write `$` before a register.

- `○` A breakpoint can go here: on the caret's line, and on the line under the pointer while it is over the breakpoint column or the line numbers.
- `●` Breakpoint (click the breakpoint column or the line number, or press `F9`, `Ctrl+F8` under `jetbrains`, to toggle; `Ctrl`+click or `Alt+F9`, `Ctrl+Shift+F8` under `jetbrains`, edits its condition, skip count and log message). Assignments, `++` and `--` are refused. Function calls are not run while you type, but they do run each time a saved breakpoint is reached.
- `●` with a bar cut out of it: a breakpoint with a condition, a skip count or a log message.
- `◒` Breakpoint on a line without code, such as a comment, a label or data: the program stops at the next instruction instead. `⊘` is one with no code below it either, so it never stops. Hover either for the reason. A line that may have code, such as a macro call, keeps its `●`.
- `◆` Disabled breakpoint, in grey (`Ctrl+F9` enables or disables it; hover shows its condition, skip count and log message).
- `▶` Active instruction pointer while paused in the debugger.
- `✕` Build error; `▲` Build warning (hover for the full message).
- `✓` Executed line: the debugger has stopped on it this session (click **Clear Coverage** in the editor info bar to reset).
