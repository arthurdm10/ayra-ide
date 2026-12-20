# Changelog

All notable user-visible changes to **ASM-IDE** will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- 5 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom JSON theme loading from `~/.config/asm-ide/themes/<id>.json`, and partial per-token `theme_overrides` in `config.json`.
- Live Settings modal (`Ctrl+,` to toggle, `Escape` to close) with same-frame preview, per-token hex color editing, reset-to-defaults, and atomic persistence to `$XDG_CONFIG_HOME/asm-ide/config.json`.
- Independent typography settings (`family`, `size`, `line_height`) for all 7 IDE regions (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), asynchronous Linux `fc-list` font discovery, and bundled `Go` / `Go Mono` fallbacks.
- Accessibility controls: global `ui_scale` (`0.75–2.5`), configurable `focus_ring_width_dp` (`1–4 dp`), and polarity-preserving `high_contrast` mode.
- Modular `cmd/asm-ide/` entry point and headless `internal/{config,lang,toolchain,debug,app}` packages with a race-checked test suite (`make test-race`).
- User documentation for configuration (`docs/configuration.md`) and theming (`docs/theming.md`).
- Initial Go + Gio x86-64 Assembly IDE proof-of-concept (`as`/`nasm` + `ld` ELF64 builder, GDB/MI2 instruction stepper, live registers, decoded `RFLAGS`, live stack view, and `gvcode` syntax-highlighted editor with breakpoint/`RIP` gutter).
- V1 architecture & customization design specification (`docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md`).
- Project guidelines and documentation standards (`AGENTS.md`, `README.md`).
