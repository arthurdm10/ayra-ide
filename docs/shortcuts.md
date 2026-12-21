# Keyboard shortcuts

Shortcuts work wherever focus is, except that the `gdb` preset's letters act only in panels. A key fires only with exactly its listed modifiers, so `F5` does not also fire on `Shift+F5`.

| VS Code (default) | JetBrains | Command | ID |
| --- | --- | --- | --- |
| `Ctrl+F5` | `Shift+F10` | Run | `run.run` |
| `F5` | `F9` | Start Debugging / Continue | `debug.continue` |
| `Shift+F5` | `Ctrl+F2` | Stop | `debug.stop` |
| `Ctrl+Shift+F5` | `Ctrl+F5` | Restart Debugging | `debug.restart` |
| `F6` | `F6` | Interrupt | `debug.interrupt` |
| `F9` | `Ctrl+F8` | Toggle Breakpoint | `debug.toggleBreakpoint` |
| `F10` | `F8` | Step Over (ni) | `debug.stepOver` |
| `F11` | `F7` | Step Into (si) | `debug.stepInto` |
| `Shift+F11` | `Shift+F8` | Step Out | `debug.stepOut` |
| `Ctrl+F10` | `Alt+F9` | Run to Cursor | `debug.runToCursor` |
| `F8` | `F2` | Next Diagnostic | `diag.next` |
| `Shift+F8` | `Shift+F2` | Previous Diagnostic | `diag.prev` |
| `` Ctrl+` `` | `Alt+F12` | Focus Program Input | `console.focus` |
| `Ctrl+S` | `Ctrl+S` | Save | `file.save` |
| `Ctrl+Shift+S` | `Ctrl+Shift+S` | Save As… | `file.saveAs` |
| `Ctrl+W` | `Ctrl+F4` | Close Tab | `tab.close` |
| `Ctrl+N` | `Ctrl+N` | New Scratch Tab | `tab.new` |
| `Ctrl+,` | `Ctrl+Alt+S` | Settings | `settings.toggle` |
| `F12` | `Ctrl+B` | Go to Definition | `nav.gotoDefinition` |
| `Shift+F12` | `Alt+F7` | Find References | `nav.findReferences` |
| `Ctrl+F` | `Ctrl+F` | Find in File | `edit.find` |
| `Ctrl+H` | `Ctrl+R` | Replace in File | `edit.replace` |
| `Ctrl+Shift+F` | `Ctrl+Shift+F` | Search in Workspace | `search.workspace` |
| `Ctrl+=` | `Ctrl+=` | Zoom In | `view.zoomIn` |
| `Ctrl+-` | `Ctrl+-` | Zoom Out | `view.zoomOut` |
| `Ctrl+0` | `Ctrl+0` | Reset Zoom | `view.zoomReset` |
| `Ctrl+F6` | `Ctrl+F6` | Focus Next Panel | `focus.nextPanel` |
| `Ctrl+Shift+F6` | `Ctrl+Shift+F6` | Focus Previous Panel | `focus.prevPanel` |
| `Ctrl+Alt+G` | `Ctrl+Alt+G` | Focus Registers | `focus.registers` |
| `Ctrl+Alt+K` | `Ctrl+Alt+K` | Focus Stack | `focus.stack` |
| `Ctrl+Alt+M` | `Ctrl+Alt+M` | Focus Memory | `focus.memory` |
| `Ctrl+Alt+D` | `Ctrl+Alt+D` | Focus Disassembly | `focus.disassembly` |

The JetBrains column applies when `keymap_preset` is `jetbrains`; a command without a listed difference keeps its VS Code key in both. Pick the preset in Settings (`Keymap`) or set `keymap_preset` in `config.json` (see [configuration.md](configuration.md)).

## GDB preset

The `gdb` preset keeps every VS Code key and adds single letters that work only while the Registers or the Stack/Memory/Disassembly panel has focus (`Ctrl+F6`, `Ctrl+Alt+G/K/M/D`). They never fire while a text field, the code editor, the find bar or the command palette has focus, so typing `i`, `o`, `c` or `f` still types.

| Key | Command | ID |
| --- | --- | --- |
| `I` | Step Into (si) | `debug.stepInto` |
| `O` | Step Over (ni) | `debug.stepOver` |
| `C` | Start Debugging / Continue | `debug.continue` |
| `F` | Step Out | `debug.stepOut` |

## Contextual keys

- `Ctrl+F6` / `Ctrl+Shift+F6` cycle focus through Explorer, Editor, Registers, Stack/Memory/Disassembly and Console (`F6` stays Interrupt). A focused panel shows a focus ring and scrolls with `↑` `↓` `PgUp` `PgDn` `Home` `End`.
- `Ctrl+Space` triggers code completion manually at the caret.
- `Escape` returns focus to the editor from any panel, and closes Completion popup, Settings, Find/Replace bar, Hover/Signature Help, Program Input, or explorer/unsaved-changes prompts.
- `Enter` sends the typed line to the running program; `Ctrl+D` sends end-of-input (both in Program Input).
- While the unsaved-changes prompt is open only `Escape` acts; while Settings is open only `Ctrl+,` and `Escape` act.

## Gutter markers

- `●` Breakpoint (click the breakpoint gutter or press `F9` to toggle).
- `▶` Active instruction pointer while paused in the debugger.
- `✕` Build error; `▲` Build warning (hover for the full message).
