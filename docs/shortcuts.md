# Keyboard shortcuts

Shortcuts work wherever focus is, except that the `gdb` preset's letters act only in panels. A key fires only with exactly its listed modifiers, so `F5` does not also fire on `Shift+F5`.

| Key | Command | ID |
| --- | --- | --- |
| `Ctrl+F5` | Run | `run.run` |
| `F5` | Start Debugging / Continue | `debug.continue` |
| `Shift+F5` | Stop | `debug.stop` |
| `Ctrl+Shift+F5` | Restart Debugging | `debug.restart` |
| `F6` | Interrupt | `debug.interrupt` |
| `F9` | Toggle Breakpoint | `debug.toggleBreakpoint` |
| `F10` | Step Over (ni) | `debug.stepOver` |
| `F11` | Step Into (si) | `debug.stepInto` |
| `Shift+F11` | Step Out | `debug.stepOut` |
| `Ctrl+F10` | Run to Cursor | `debug.runToCursor` |
| `F8` | Next Diagnostic | `diag.next` |
| `Shift+F8` | Previous Diagnostic | `diag.prev` |
| `` Ctrl+` `` | Focus Program Input | `console.focus` |
| `Ctrl+S` | Save | `file.save` |
| `Ctrl+Shift+S` | Save As… | `file.saveAs` |
| `Ctrl+W` | Close Tab | `tab.close` |
| `Ctrl+N` | New Scratch Tab | `tab.new` |
| `Ctrl+,` | Settings | `settings.toggle` |
| `F12` | Go to Definition | `nav.gotoDefinition` |
| `Shift+F12` | Find References | `nav.findReferences` |
| `Ctrl+F` | Find in File | `edit.find` |
| `Ctrl+H` | Replace in File | `edit.replace` |
| `Ctrl+Shift+F` | Search in Workspace | `search.workspace` |
| `Ctrl+=` | Zoom In | `view.zoomIn` |
| `Ctrl+-` | Zoom Out | `view.zoomOut` |
| `Ctrl+0` | Reset Zoom | `view.zoomReset` |
| `Ctrl+F6` | Focus Next Panel | `focus.nextPanel` |
| `Ctrl+Shift+F6` | Focus Previous Panel | `focus.prevPanel` |
| `Ctrl+Alt+G` | Focus Registers | `focus.registers` |
| `Ctrl+Alt+K` | Focus Stack | `focus.stack` |
| `Ctrl+Alt+M` | Focus Memory | `focus.memory` |
| `Ctrl+Alt+D` | Focus Disassembly | `focus.disassembly` |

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
