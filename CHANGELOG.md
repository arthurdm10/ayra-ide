# Changelog

All notable user-visible changes to **ASM-IDE** will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- Event-driven debugging: Continue no longer blocks the UI, a running program can be paused with the new **Interrupt** toolbar button, and the toolbar only offers the debug actions valid in the current state (Step/Next/Continue while paused, Interrupt while running, Stop while a session is active). GDB console messages appear in the console with a `[gdb]` prefix.
- Folder workspaces with recursive assembly file tree (`.s`, `.S`, `.asm`, `.inc`), Explorer sidebar (`SectionWorkspace` typography), inline Open Folder / New File / Rename prompts, optional native folder picker (`zenity`/`kdialog`), and CLI `asm-ide [folder|file]` startup.
- Multi-tab editor with dirty tracking, atomic file saves (`Ctrl+S`), tab switching/closing (`Ctrl+W`, `Ctrl+N`), and session restore (`session.json`).
- Per-project `.asmide.json` configuration (`assembler`, `entry_file`, `include_paths`, `args`, `extra_asm_flags`, `extra_link_flags`, `link_libc`) and 4 x86-64 starter templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`) with static non-PIE debug defaults.
- Draggable horizontal and vertical resizable split panes across Explorer, Editor, Inspector, and Console.
- Persistent Intel / AT&T syntax-flavor indicator in the toolbar and status bar.
- 5 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom JSON theme loading from `~/.config/asm-ide/themes/<id>.json`, and partial per-token `theme_overrides` in `config.json`.
- Live Settings modal (`Ctrl+,` to toggle, `Escape` to close) with same-frame preview, per-token hex color editing, reset-to-defaults, and atomic persistence to `$XDG_CONFIG_HOME/asm-ide/config.json`.
- Independent typography settings (`family`, `size`, `line_height`) for all 7 IDE regions (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), asynchronous Linux `fc-list` font discovery, and bundled `Go` / `Go Mono` fallbacks.
- Accessibility controls: global `ui_scale` (`0.75–2.5`), configurable `focus_ring_width_dp` (`1–4 dp`), and polarity-preserving `high_contrast` mode.
- Modular `cmd/asm-ide/` entry point and headless `internal/{config,lang,toolchain,debug,app}` packages with a race-checked test suite (`make test-race`).
- User documentation for configuration (`docs/configuration.md`) and theming (`docs/theming.md`).
- Initial Go + Gio x86-64 Assembly IDE proof-of-concept (`as`/`nasm` + `ld` ELF64 builder, GDB/MI2 instruction stepper, live registers, decoded `RFLAGS`, live stack view, and `gvcode` syntax-highlighted editor with breakpoint/`RIP` gutter).
- V1 architecture & customization design specification (`docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md`).
- Project guidelines and documentation standards (`AGENTS.md`, `README.md`).

### Fixed
- Closing a tab (`Ctrl+W` or `×`), opening another folder, or closing the window no longer discards unsaved edits silently: a prompt offers **Save**, **Discard**, or **Cancel** (`Escape`). Scratch buffers have no file, so for them the prompt offers only Discard or Cancel.
