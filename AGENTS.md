# AGENTS.md — ASM-IDE

Guidance for AI coding agents and contributors working on **ASM-IDE** (a lightweight, accessible, customizable native x86-64 Assembly IDE written in Go + Gio).

See [README.md](README.md) and the V1 architecture spec at [docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md](docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md) before making structural changes.

---

## Go Guidelines

- When writing, modifying, fixing, or refactoring `.go` files, use the `use-modern-go` skill (if installed) to check version-appropriate idioms against `go.mod` before making edits.
- Run `list` once per module per session (re-run only if `go.mod` changes or you switch modules), and call `explain` only for guidelines you are evaluating.
- Do not override `go.mod`'s target Go version unless explicitly asked.

---

## Architecture & Boundary Rules

1. **Headless Core Stays Pure Go (Zero UI Imports):**
   - `internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty`, and `internal/headless` MUST NOT import `gioui.org` or `github.com/oligo/gvcode`.
   - Keep every backend subsystem 100% unit-testable without a display server.
2. **Thin Coordinator (`internal/app`):**
   - Owns mutex-guarded runtime state and orchestrates async goroutines (assemble/link, run, GDB steps, memory reads, folder/font scans).
   - Signals redraws only via an injected `invalidate func()` callback.
3. **Manual Wiring Only:**
   - Wire concrete backends (`toolchain.Backend`, `debug.Engine`, `workspace.Store`) manually in `cmd/asm-ide/main.go`. Do not introduce DI frameworks.
4. **Cross-Platform Seams:**
   - V1 targets Linux x86-64 (ELF64, GAS/NASM + GDB/MI3), but OS-specific logic belongs behind interfaces in `internal/toolchain` and `internal/debug` (using `_linux.go` build/file conventions where appropriate) so Windows/macOS backends plug in without touching `internal/ui`.

---

## UI, Accessibility & Customization Rules

- **Never block the Gio frame loop:** All subprocesses (`as`, `nasm`, `ld`, `gdb`), disk walks, and font scans run in goroutines with `context.Context` timeouts and push immutable snapshots to `internal/app`.
- **No hardcoded colors or fonts in panels:** Always read colors from `ResolvedTheme` and typography from the 7 typed sections (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`) scaled by `accessibility.ui_scale`.
- **Accessibility first:** Maintain visible focus rings (`focus_ring_width_dp`), keyboard shortcuts for core actions, and readable contrast across all built-in themes (including `high-contrast-dark` and `high-contrast-light`).
- **Safe persistence & subprocesses:**
  - Save `config.json` and source files atomically (write temp file → sync → `os.Rename`).
  - Pass subprocess arguments directly to `exec.CommandContext` (never via `sh -c`) and validate/clean file & theme paths to prevent path traversal.

---

## Build, Test & Verification

Linux builds on machines without Vulkan headers use `-tags novulkan` (OpenGL ES / EGL):

```bash
make build                                # go build -tags novulkan -o asm-ide .
make test                                 # go test -tags novulkan -v ./...
go test -race -tags novulkan ./...        # verify zero data races in async debug/build/UI state
make vet                                  # go vet -tags novulkan ./...
```

---

## Documentation Rules

Follow the `golang-documentation` skill (concision, intent over paraphrase, single source of truth):

- **In-Code (GoDoc):** Every `internal/*` package must have a `// Package <name> ...` comment describing its ownership and boundaries. Every exported type, interface, and function must have a doc comment explaining *why*, constraints, and error cases (never restating the signature).
- **User Docs (`docs/`):** Ship user-facing docs in the same milestone as the code:
  - `docs/configuration.md` — `config.json`, per-section fonts, accessibility, and `.asmide.json`
  - `docs/theming.md` — custom JSON themes and all color token keys
  - `docs/shortcuts.md` — keyboard shortcuts and navigation
- **Changelog (`CHANGELOG.md`):** Record user-visible changes under `[Unreleased]` using Keep a Changelog format.
- **No duplicate schemas:** Keep `README.md` concise and link to the canonical file in `docs/` rather than duplicating reference tables.

---

## Relevant Go Skills (Installed Locally)

Consult these installed skills when working on the corresponding areas of `asm-ide`:

| Skill | When to Use in This Project |
|---|---|
| `use-modern-go` | Always before writing/modifying `.go` files (version-aware idioms for `go.mod`). |
| `golang-project-layout` | Structuring `cmd/asm-ide/`, `internal/`, `Makefile`, `.gitignore`, `.golangci.yml`. |
| `golang-structs-interfaces` | Designing small interfaces at boundaries (`toolchain.Backend`, `debug.Engine`). |
| `golang-concurrency` | Async build/run/GDB goroutines, state locks, avoiding deadlocks & goroutine leaks. |
| `golang-context` | Cancellation and timeouts for `as`/`nasm`/`ld`/`gdb` and background scans. |
| `golang-error-handling` | Wrapping errors (`%w`), typed/sentinel errors, clean diagnostics propagation. |
| `golang-testing` | Table-driven tests, `testdata/` fixtures, `-race` testing, goroutine leak checks. |
| `golang-lint` | Configuring `.golangci.yml` and interpreting `golangci-lint` warnings. |
| `golang-code-style` & `golang-naming` | Idiomatic Go naming, package clarity, and clean control flow. |
| `golang-safety` & `golang-security` | Safe `os/exec` invocation, path sanitization in workspace/themes, atomic file saves. |
| `golang-data-structures` & `golang-performance` | Keeping the x86-64 tokenizer, hex dumps, and 120 FPS Gio frame loop allocation-light. |
| `golang-documentation` | Writing GoDoc package/API comments, `README.md`, `CHANGELOG.md`, and `docs/*.md` guides. |
