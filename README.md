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

## Current Status (Milestone 1 Complete)

Milestone 1 delivers the modular application architecture, configuration/theming engine, and live Settings UI:

* **Modular Architecture:** Entry point at `cmd/asm-ide/` with a pure-Go headless core (`internal/{config,lang,toolchain,debug,app}`) and Gio UI layer (`internal/ui/{theme,components,panels}`).
* **Themes & Color Overrides:** 5 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom JSON themes under `~/.config/asm-ide/themes/`, and per-token `theme_overrides`.
* **Per-Section Typography & Font Discovery:** Independent font settings across all 7 IDE sections, asynchronous Linux `fc-list` system font discovery, and bundled `Go` / `Go Mono` fallbacks.
* **Live Settings Modal & Accessibility:** Toggle with `Ctrl+,` (`Escape` to close) for same-frame theme, high-contrast, UI scale (`0.75–2.5`), focus-ring width (`1–4 dp`), hex color override, and font editing, persisted atomically to `~/.config/asm-ide/config.json`.
* **x86-64 Build, Run & GDB/MI2 Debugging:** `gvcode` editor with x86-64 syntax highlighting and clickable breakpoint/`RIP` gutter, Linux ELF64 assemble/link/run (`as`/`nasm` + `ld`), and GDB/MI2 stepping (`si`/`ni`/`continue`/`stop`) with live registers (HEX/DEC), decoded `RFLAGS` pills, and stack inspection.

### Planned Next (V1 Roadmap)

* **Workspace & Multi-Tab Editor:** Folder explorer, multi-tab `.s`/`.asm`/`.inc` editing, file operations, and `.asmide.json` project config.
* **Language Navigation & Hover Docs:** Section/label outline, go-to-definition, and inline x86-64 ISA hover reference.
* **Memory Inspector & Diagnostics:** Interactive hex/memory viewer and clickable build error diagnostics.

---

## Project Structure

```text
asm-ide/
├── cmd/
│   └── asm-ide/          # Entry point: config load, manual wiring, Gio window loop
├── internal/
│   ├── config/           # Headless config schema, normalization, atomic persistence, themes
│   ├── lang/             # x86-64 tokenizer and syntax scopes
│   ├── toolchain/        # Assembler/Builder/Runner interfaces + Linux GAS/NASM/ld backends
│   ├── debug/            # Debugger Engine interface + Linux GDB/MI2 backend
│   ├── app/              # Mutex-guarded runtime state & async command coordinator
│   └── ui/
│       ├── theme/        # Config-to-Gio theme resolver & async fc-list font registry
│       ├── components/   # Reusable flat IDE widgets (buttons, pills, dividers)
│       └── panels/       # IDE shell, breakpoint gutter, and live Settings modal
└── docs/
    ├── configuration.md  # config.json schema, per-section fonts, accessibility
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
make build      # compiles ./asm-ide (uses -tags novulkan for OpenGL ES/EGL)
make run        # builds and launches the IDE
make test       # runs unit, build, execution, and GDB stepping tests
make test-race  # runs the full test suite with -race enabled
make vet        # runs go vet
```

---

## Documentation

* [Configuration Reference](docs/configuration.md) — `config.json` defaults, clamping bounds, per-section fonts, system font discovery, and accessibility options.
* [Theming Guide](docs/theming.md) — built-in theme IDs, high-contrast behavior, custom JSON theme format, and all 29 color token keys.
* [Changelog](CHANGELOG.md) — user-visible changes.
* [Contributor & Agent Guide](AGENTS.md) — architecture boundaries, Go conventions, and verification commands.
* [V1 Architecture Design Spec](docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md) — full V1 architecture, interfaces, and updated V1 milestones.
* [Milestone Roadmap (Milestones 2–11)](docs/superpowers/specs/2026-12-20-roadmap-milestones.md) — research-informed V1, V1.x, and V2 milestones.
