# Ayra IDE

A lightweight, accessible, customizable native IDE built specifically for **Assembly programming** (starting with **Linux x86-64**), written in **Go** with **[Gio](https://gioui.org/)**.

---

## Goals

* **Assembly-First:** Built around the edit → assemble → step-debug → inspect CPU state workflow.
* **Lightweight & Native:** Single native Go binary with GPU-accelerated rendering via Gio (`gioui.org`).
* **Accessible & Customizable:**
  * Live theme switching across 6 built-in presets (dark, light, color-vision-safe, and high-contrast), custom JSON themes, and per-token color overrides.
  * Independent font family, size, and line-height settings for all 7 IDE regions (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), global UI scaling, and configurable focus rings.
* **Cross-Platform Seams:** Linux x86-64 (ELF64, GAS/NASM/Clang + GDB/MI3) first, with backend interfaces in `internal/toolchain` and `internal/debug` decoupled from `internal/ui`.

---

## Current Status (Milestone 13 Complete)

Milestones 1, 2, 3a, and 3b deliver the modular architecture, theming/typography engine, folder workspaces, multi-tab editing, resizable IDE layout, an event-driven debugger core, build diagnostics, data safety, and WCAG 2.2 contrast enforcement:

* **Modular Architecture:** Entry point at `cmd/ayra-ide/` with a pure-Go headless core (`internal/{config,workspace,lang,toolchain,debug,pty,app,headless}`) and Gio UI layer (`internal/ui/{theme,components,panels}`).
* **Workspaces, Multi-Tab Editor & Templates:** Recursive `.s`/`.S`/`.asm`/`.inc` Explorer sidebar with inline Open Folder / New File / Rename prompts (plus optional `zenity`/`kdialog` folder picker), multi-tab editing with dirty tracking and atomic saves (`Ctrl+S`, `Ctrl+W`, `Ctrl+N`), session restore, `.ayra.json` project config, and 4 starter templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`). See [Configuration Reference](docs/configuration.md).
* **Resizable Splits & Syntax-Flavor Indicator:** Draggable horizontal and vertical split panes across Explorer, Editor, Inspector, and Console, plus a persistent Intel / AT&T syntax-flavor indicator in the toolbar and status bar.
* **Themes, Typography & Accessibility:** 6 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `cvd-safe-dark`, `high-contrast-dark`, `high-contrast-light`), custom JSON themes, per-token overrides, independent fonts for all 7 IDE sections with async `fc-list` discovery, and a live Settings modal (`Ctrl+,`, `Escape` to close).
* **x86-64 Build, Run & GDB/MI3 Debugging:** `gvcode` editor with x86-64 syntax highlighting and clickable breakpoint/`RIP` gutter, Linux ELF64 assemble/link/run (`as`/`nasm`/`clang` + `ld` or `gcc -no-pie -g`), and GDB/MI3 stepping (`si`/`ni`/`continue`/interrupt/`stop`) with live registers (HEX/DEC/BIN), decoded `RFLAGS` pills, and stack inspection.
* **Debugger Core (Milestone 3a):** Continue never blocks the UI and a running program can be interrupted. Run and Debug share one interactive terminal console with a Program Input row. Breakpoints work in every workspace file, including `.include`/`%include` files. Debug keys (`F5`, `Shift+F5`, `F6`, `F9`, `F10`, `F11`) are listed in [Keyboard Shortcuts](docs/shortcuts.md). The GDB integration tests pass on GDB 12.1 through 18.1.
* **Diagnostics, Data Safety & Contrast (Milestone 3b):** Build errors and warnings from GAS, NASM (`-Xgnu`), and `ld` are parsed into clickable Console rows, editor squiggles, and shaped gutter markers (`✕` error, `▲` warning), navigable with `F8` / `Shift+F8`. Open files are watched for outside edits and deletion (silent reload when clean; Overwrite/Reload/Cancel prompt when dirty; recreate on Save when deleted), corrupt `config.json` files are backed up before overwrite, **Save As** (`Ctrl+Shift+S`) persists any tab including scratch buffers, and all built-in themes pass automated WCAG 2.2 contrast tests.

* **Accessibility & Keymaps (Milestone 6):** `ui_scale` scales the whole layout and persists with `Ctrl+=` / `Ctrl+-` / `Ctrl+0`; `reduce_motion` keeps carets steady; `dim_unfocused` recedes unfocused panel headers; every panel is reachable by keyboard (`Ctrl+F6`, `Ctrl+Alt+G/K/M/D`, `Escape` back to the editor); a Command Palette (`Ctrl+Shift+P`) reaches every command; and `vscode`, `jetbrains` and `gdb` keymap presets are selectable in Settings. See [Keyboard Shortcuts](docs/shortcuts.md).
* **Live Editing, SIMD, Watchpoints, Syscalls, Crash Explainer & I/O Includes (Milestone 7):** Live GPR/flag/memory/PC editing while paused, lane-typed `XMM`/`YMM`/`ZMM` SIMD inspector with live lane edits, typed hardware watchpoints enforcing the x86-64 4-register (`DR0`–`DR3`) limit, syscall catchpoints with Continue until Syscall / Call, plain-language crash diagnostics from `$_siginfo` + `/proc/<pid>/maps`, and bundled dual-syntax `io64.inc` / `io64.s` includes. See [Configuration Reference](docs/configuration.md) and [Keyboard Shortcuts](docs/shortcuts.md).
* **Correctness & Workflow (Milestone 9a):** a runtime System V ABI checker that flags clobbered callee-saved registers and misaligned calls while you single-step; a breakpoint dialog with conditions, skip counts, a disabled state (`◆`) and `{expr}` log messages with live validation; workspace-wide Rename Symbol, unreferenced-label build warnings and a column-aligning Format Document; and an optional machine-code bytes column from the assembler listing. Keys and command IDs are in [Keyboard Shortcuts](docs/shortcuts.md); the formatter rules are in [Configuration Reference](docs/configuration.md).
* **Headless Tools (Milestone 9b):** debug snapshots, a testcase runner and batch grader, and a section/symbol size report, in the IDE and from the command line. See [Command Line](docs/headless.md).
* **Record and Replay (Milestone 10):** record one run with rr, then step and continue backward and forward through it with no instruction cap. See [Debugging](docs/debugging.md#record-and-replay-rr).
* **FP Control Decoders (Milestone 10):** `MXCSR` and the x87 control and status words shown as named fields. See [Debugging](docs/debugging.md#mxcsr-and-x87-controlstatus).
* **Source Annotations (Milestone 10):** `WATCH`, `ASSERT` and `LOG` comments drive watchpoints, assertions and log lines. See [Debugging](docs/debugging.md#source-annotations).
* **Trace Table (Milestone 15):** pick a line and see registers, flags and memory each time it runs, one row per pass. See [Debugging](docs/debugging.md#trace-table).
* **Interactive Tutorials & Learner Tools (Milestone 13):** the **Learn** Explorer tab runs 59 embedded lessons, each for GAS and for NASM, in nine packs (**First steps**, **Numbers and bits**, **Memory and data**, **Functions and the stack**, **Talking to Linux**, **Reading compiled code**, **Floating point and SIMD**, **Find the bug** and **Systems and a capstone**) checked against real builds, tests and debugger stops (with live predictions, line highlights and panel callouts), alongside **Run Through This Line** (`Ctrl+Enter`), the scratchpad template, and two beginner-mistake build warnings. See [Tutorials](docs/tutorials.md).

### Accessibility Scope

Supported: low vision (`ui_scale`, zoom keys, per-section fonts, `high-contrast-*` themes), color-vision deficiency (`cvd-safe-dark` plus non-color cues such as gutter shapes), visual ergonomics (`reduce_motion`, `dim_unfocused`), and keyboard-only operation (Command Palette, panel focus, keymap presets). Screen readers, text-to-speech and audio cues are out of scope: Gio v0.10.3 forwards its semantic tree only on Android, so a desktop screen reader sees the window as one opaque surface. Details are in [docs/shortcuts.md](docs/shortcuts.md) and [docs/configuration.md](docs/configuration.md).

### Planned Next (V1 Roadmap)

Next are the remaining milestones in the roadmap. The [roadmap](docs/superpowers/specs/2026-12-20-roadmap-milestones.md) is the canonical milestone list.

---

## Project Structure

```text
ayra-ide/
├── cmd/
│   └── ayra-ide/          # Entry point: config load, manual wiring, Gio window loop
├── internal/
│   ├── config/           # Headless config schema, normalization, atomic persistence, themes
│   ├── workspace/        # Folder tree scan, .ayra.json project config, tabs, session state
│   ├── lang/             # x86-64 tokenizer, syntax scopes, and Intel/AT&T flavor detection
│   ├── toolchain/        # Assembler/Builder/Runner interfaces, templates, Linux GAS/NASM/Clang/ld
│   ├── debug/            # Debugger Engine interface + Linux GDB/MI3 backend
│   ├── pty/              # Pseudo-terminal pairs for the program console (Linux)
│   ├── app/              # Mutex-guarded runtime state, async coordinator & command table
│   └── ui/
│       ├── theme/        # Config-to-Gio theme resolver & async fc-list font registry
│       ├── components/   # Reusable flat IDE widgets (buttons, pills, dividers, splits, tabs)
│       └── panels/       # IDE shell, Explorer sidebar, breakpoint gutter, live Settings modal
└── docs/
    ├── configuration.md  # config.json, .ayra.json, per-section fonts, session & CLI startup
    ├── theming.md        # Built-in presets, custom JSON themes, 29 color token keys
    └── superpowers/      # Architecture design specs & implementation plans
```

---

## Quick Start (Linux)

### Prerequisites

* Go 1.27+ (pinned via `mise.toml`)
* GCC + binutils (`as`, `ld`) and `gdb` (optional: `nasm`, `clang`, `fontconfig` / `fc-list`, and `rr` for Record and Replay)
* Gio Linux dev headers (`wayland`, `x11`, `xkbcommon`, `egl`, `glesv2`)

### Build, Run & Test

```bash
make build                # compiles ./ayra-ide (uses -tags novulkan for OpenGL ES/EGL)
make run                  # builds and launches the IDE (restores previous session)
./ayra-ide [folder|file]   # open a workspace folder, open a file in its parent folder, or restore session
make test                 # runs unit, build, execution, and GDB stepping tests
make test-fast            # runs the same tests in parallel shards (RACE=1 adds -race)
make test-race            # runs the full test suite with -race enabled
make vet                  # runs go vet
make lint                 # runs golangci-lint
make ci                   # build, vet, lint, doctor, race tests; any skipped test fails
make gdb-matrix           # GDB integration and headless tests in containers for GDB 12-18 (CONTAINER=docker or podman)
make rr-test              # rr replay tests in a container (CONTAINER=docker or podman)
./ayra-ide --doctor        # lists as, ld, objdump, gcc, gdb, nasm, clang, rr with versions; exit 1 if a required one is missing (clang and rr are optional)
```

---

## Command line

These run without a window or display server. Flags and formats are in [Command Line](docs/headless.md).

```bash
./ayra-ide --headless --until-exit prog.s                     # debug snapshot as JSON
./ayra-ide --grade --tests tests/ --format text submissions/  # batch grader
./ayra-ide --size --format text prog.s                        # section and symbol sizes
./ayra-ide --disasm /bin/true                                 # static disassembly as JSON
```

---

## Documentation

* [Debugging](docs/debugging.md) — trace table, Record and Replay (rr), FP control decoders, and source annotations.
* [Binary Analysis](docs/binary-analysis.md) — reading the disassembly of a build or any ELF file, and debugging an opened binary.
* [Command Line](docs/headless.md) — `--headless`, `--grade`, `--size`, `--disasm`, their JSON schemas and limits.
* [Keyboard Shortcuts](docs/shortcuts.md) — every shortcut and its command ID.
* [Configuration Reference](docs/configuration.md) — `config.json` defaults, per-section fonts, accessibility, `.ayra.json` project config, starter templates, and session persistence.
* [Theming Guide](docs/theming.md) — built-in theme IDs, high-contrast behavior, custom JSON theme format, and all 29 color token keys.
* [Changelog](CHANGELOG.md) — user-visible changes.
* [Contributor & Agent Guide](AGENTS.md) — architecture boundaries, Go conventions, and verification commands.
* [V1 Architecture Design Spec](docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md) — full V1 architecture, interfaces, and updated V1 milestones.
* [Milestone Roadmap (Milestones 3–14)](docs/superpowers/specs/2026-12-20-roadmap-milestones.md) — the canonical V1, V1.x, and V2 milestone list.
