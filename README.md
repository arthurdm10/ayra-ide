# ASM-IDE

A lightweight, accessible, customizable native IDE built specifically for **Assembly programming** (starting with **Linux x86-64**), written in **Go** with **[Gio](https://gioui.org/)**.

---

## Goals

* **Assembly-First:** Built around the edit → assemble → step-debug → inspect CPU state workflow.
* **Lightweight & Native:** Single native Go binary with GPU-accelerated rendering via Gio (`gioui.org`).
* **Accessible & Customizable:**
  * Live theme switching across 5 built-in presets (dark, light, and high-contrast), custom JSON themes, and per-token color overrides.
  * Independent font family, size, and line-height settings for all 7 IDE regions (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), global UI scaling, and configurable focus rings.
* **Cross-Platform Seams:** Linux x86-64 (ELF64, GAS/NASM + GDB/MI2) first, with backend interfaces in `internal/toolchain` and `internal/debug` decoupled from `internal/ui`.

---

## Current Status (Milestone 2 Complete)

Milestones 1 and 2 deliver the modular architecture, theming/typography engine, folder workspaces, multi-tab editing, and resizable IDE layout:

* **Modular Architecture:** Entry point at `cmd/asm-ide/` with a pure-Go headless core (`internal/{config,workspace,lang,toolchain,debug,app}`) and Gio UI layer (`internal/ui/{theme,components,panels}`).
* **Workspaces, Multi-Tab Editor & Templates:** Recursive `.s`/`.S`/`.asm`/`.inc` Explorer sidebar with inline Open Folder / New File / Rename prompts (plus optional `zenity`/`kdialog` folder picker), multi-tab editing with dirty tracking and atomic saves (`Ctrl+S`, `Ctrl+W`, `Ctrl+N`), session restore, `.asmide.json` project config, and 4 starter templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`). See [Configuration Reference](docs/configuration.md).
* **Resizable Splits & Syntax-Flavor Indicator:** Draggable horizontal and vertical split panes across Explorer, Editor, Inspector, and Console, plus a persistent Intel / AT&T syntax-flavor indicator in the toolbar and status bar.
* **Themes, Typography & Accessibility:** 5 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom JSON themes, per-token overrides, independent fonts for all 7 IDE sections with async `fc-list` discovery, and a live Settings modal (`Ctrl+,`, `Escape` to close).
* **x86-64 Build, Run & GDB/MI2 Debugging:** `gvcode` editor with x86-64 syntax highlighting and clickable breakpoint/`RIP` gutter, Linux ELF64 assemble/link/run (`as`/`nasm` + `ld` or `gcc -no-pie -g`), and GDB/MI2 stepping (`si`/`ni`/`continue`/`stop`) with live registers (HEX/DEC), decoded `RFLAGS` pills, and stack inspection.

### Planned Next (V1 Roadmap)

Next is a hardened debugger core (interrupt, an interactive program console, debug shortcuts, clickable build diagnostics), followed by the inspector views, language intelligence, and the remaining accessibility work. The [roadmap](docs/superpowers/specs/2026-12-20-roadmap-milestones.md) is the canonical milestone list.

---

## Project Structure

```text
asm-ide/
├── cmd/
│   └── asm-ide/          # Entry point: config load, manual wiring, Gio window loop
├── internal/
│   ├── config/           # Headless config schema, normalization, atomic persistence, themes
│   ├── workspace/        # Folder tree scan, .asmide.json project config, tabs, session state
│   ├── lang/             # x86-64 tokenizer, syntax scopes, and Intel/AT&T flavor detection
│   ├── toolchain/        # Assembler/Builder/Runner interfaces, templates, Linux GAS/NASM/ld
│   ├── debug/            # Debugger Engine interface + Linux GDB/MI2 backend
│   ├── app/              # Mutex-guarded runtime state & async command coordinator
│   └── ui/
│       ├── theme/        # Config-to-Gio theme resolver & async fc-list font registry
│       ├── components/   # Reusable flat IDE widgets (buttons, pills, dividers, splits, tabs)
│       └── panels/       # IDE shell, Explorer sidebar, breakpoint gutter, live Settings modal
└── docs/
    ├── configuration.md  # config.json, .asmide.json, per-section fonts, session & CLI startup
    ├── theming.md        # Built-in presets, custom JSON themes, 29 color token keys
    └── superpowers/      # Architecture design specs & implementation plans
```

---

## Quick Start (Linux)

### Prerequisites

* Go 1.27+ (pinned via `mise.toml`)
* GCC + binutils (`as`, `ld`) and `gdb` (optional: `nasm`, `fontconfig` / `fc-list`)
* Gio Linux dev headers (`wayland`, `x11`, `xkbcommon`, `egl`, `glesv2`)

### Build, Run & Test

```bash
make build                # compiles ./asm-ide (uses -tags novulkan for OpenGL ES/EGL)
make run                  # builds and launches the IDE (restores previous session)
./asm-ide [folder|file]   # open a workspace folder, open a file in its parent folder, or restore session
make test                 # runs unit, build, execution, and GDB stepping tests
make test-race            # runs the full test suite with -race enabled
make vet                  # runs go vet
```

---

## Documentation

* [Keyboard Shortcuts](docs/shortcuts.md) — every shortcut and its command ID.
* [Configuration Reference](docs/configuration.md) — `config.json` defaults, per-section fonts, accessibility, `.asmide.json` project config, starter templates, session persistence, and shortcuts.
* [Theming Guide](docs/theming.md) — built-in theme IDs, high-contrast behavior, custom JSON theme format, and all 29 color token keys.
* [Changelog](CHANGELOG.md) — user-visible changes.
* [Contributor & Agent Guide](AGENTS.md) — architecture boundaries, Go conventions, and verification commands.
* [V1 Architecture Design Spec](docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md) — full V1 architecture, interfaces, and updated V1 milestones.
* [Milestone Roadmap (Milestones 3–12)](docs/superpowers/specs/2026-12-20-roadmap-milestones.md) — the canonical V1, V1.x, and V2 milestone list.
