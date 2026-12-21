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
