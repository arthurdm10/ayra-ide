# Technical Debt

Known shortcuts with a ceiling. Each entry says what was done, where it stops working, and the upgrade path. Remove an entry when it is paid off.

## Debugged programs start through a shell

- **Where:** `internal/debug/gdb_mi.go` (`pinShell`, `miExecArg`, `-gdb-set startup-with-shell on`).
- **What was done (Milestone 3a, Task 10):** GDB 12–16 split inferior arguments on every space and ignored quotes when `startup-with-shell` was off. The engine now turns `startup-with-shell` on and POSIX single-quotes each argument. So the user's login shell (fish, nushell, csh) never parses arguments, GDB itself is launched with `SHELL=/bin/sh`, and the program's original `SHELL` is restored with `set environment` / `unset environment` before the entry command (`0ba89af`).
- **Ceilings:**
  - Every debugged program, on every GDB version, now starts as `/bin/sh -c exec <program> <args>`. The host must have a POSIX `/bin/sh`.
  - The program sees a slightly different environment from the one it would get without a shell: whatever `/bin/sh` exports at startup, plus GDB's `LINES`/`COLUMNS`.
  - A `SHELL` value with leading or trailing whitespace is restored trimmed, because GDB's `set environment` trims it.
  - A `SHELL` value that contains a control character is not restored, and the program sees `/bin/sh`.
- **Upgrade path:** on GDB 17 and later, which quote arguments correctly with `startup-with-shell off`, skip the shell entirely. That needs a GDB version probe and a second launch path, which M3a avoided on purpose.

## Shortcuts act on the active tab, not the tab shown in the editor

- **Where:** `internal/ui/panels/shell.go` (`dispatch`), `internal/app` (`SaveActiveTab`, `Run`, `StartDebug`).
- **What was done (Milestone 3a final review):** a debugger stop in another file switches the active tab from the event goroutine. Edits and `F9` were bound to the tab the editor holds (`loadedTabID`), so they can no longer land in the wrong file.
- **Ceiling:** `Ctrl+S`, `Ctrl+F5`, and `F5` still use the active tab. A key press handled in the same frame as a stop that switched tabs saves or runs the newly active file, not the one on screen. Nothing is lost, because edits are already flushed to the shown tab, but the action targets the wrong file. Hitting this takes a key press inside one frame of a stop.
- **Upgrade path:** pass the shown tab ID through these commands, like `UpdateTabContent` and `ToggleBreakpoint` take one now.
