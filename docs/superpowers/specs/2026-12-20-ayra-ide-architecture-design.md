# Ayra IDE — V1 Architecture & Project Structure Design

**Date:** 2026-12-20  
**Status:** Implemented. This is the design as of its date: for the current file tree, config schema and interfaces, the code and `docs/` are authoritative.  
**Module:** `github.com/arthurdm10/ayra-ide` (Go 1.27+, Gio `gioui.org`, `gvcode`)  
**Target OS (V1):** Linux x86-64 (ELF64, GNU `as` + `nasm` + `ld`, GDB/MI3), structured with clean interfaces for future Windows (PE64/MASM) and macOS (Mach-O/LLDB) backends.

---

## 1. Goals & Non-Goals

### V1 Goals
1. **100% Assembly-Focused Native IDE:** Streamline the edit → assemble → step-debug → inspect CPU state workflow without C/C++ IDE bloat.
2. **Lightweight & Responsive:** Single native Go + Gio binary (~15 MB), GPU-accelerated vector UI, zero blocking work on the Gio frame thread.
3. **High Accessibility & Deep Customizability:**
   * Instant live theme switching across built-in presets (`tokyo-night`, `gruvbox-dark`, `paper-light`, `cvd-safe-dark`, `high-contrast-dark`, `high-contrast-light`) plus user-defined JSON themes and per-token color overrides.
   * **Per-section typography:** Independent `family`, `size`, and `line_height` settings for each of the 7 IDE regions (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), plus global `ui_scale` and configurable keyboard focus rings.
   * Full keyboard navigation and shortcuts for all core workflows.
4. **Folder Workspace + Multi-Tab Editing:** Open folders, browse/create/rename/save `.s`/`.asm`/`.inc` files, track dirty state per tab, and support optional per-project `.ayra.json` overrides.
5. **Pragmatic Modular Architecture:** Clean domain packages in `internal/` with zero Gio imports in headless engines, small interfaces at OS/backend boundaries, and manual constructor wiring in `cmd/ayra-ide/main.go`.

### Explicitly Out of Scope for V1
Where each item lands is recorded in the [roadmap](2026-12-20-roadmap-milestones.md).

* **Scheduled after V1:** SIMD (`XMM`/`YMM`/`ZMM`) lane formatting, hardware watchpoints (`DR0–DR3`), and inline register/memory editing (Milestone 7); reverse stepping (Milestone 8, deterministic replay in Milestone 10 (shipped: Record and Replay over rr)); Windows PE64/MASM and macOS Mach-O/LLDB implementations (Milestone 12; the interfaces are ready and Linux ships in V1).
* **Parked:** `llvm-mca` microarchitecture annotations and an embedded CPU emulator.
* **Shipped later:** Control Flow Graph (CFG) visualization (Milestone 14).
* **Not on the roadmap:** static ABI/stack-alignment linting (Milestone 9 checks the ABI at runtime instead), multi-cursor editing, and Git/VCS diff integration.
* Screen-reader bridges (AT-SPI/UIA/NSAccessibility), text-to-speech / self-voicing, and audio cues (accessibility focuses on visual contrast, CVD safety, per-section typography, reduced motion, and full keyboard-only workflows).

---

## 2. Repository & Package Structure

```text
ayra-ide/
├── cmd/
│   └── ayra-ide/
│       └── main.go                 # CLI flags, config load, manual DI wiring, Gio app.Main()
├── internal/
│   ├── ai/                         # Opt-in Explain with AI: HTTP client, AI CLI runner, prompt, answer cross-check
│   ├── config/                     # User settings, themes, per-section fonts, accessibility config
│   │   ├── config.go               # Config schema, defaults, atomic JSON load/save
│   │   ├── theme.go                # Built-in palettes, custom theme JSON loader, override merger
│   │   └── config_test.go
│   ├── workspace/                  # Folder tree, open tabs, file ops, .ayra.json project config
│   │   ├── workspace.go            # Store, Node tree, Document tabs, dirty tracking, atomic save
│   │   ├── project.go              # Optional .ayra.json schema & loader
│   │   └── workspace_test.go
│   ├── lang/                       # x86-64 language intelligence (dialect-aware, pure Go)
│   │   ├── tokenizer.go            # Intel & AT&T x86-64 syntax tokenizer
│   │   ├── outline.go              # Section (.text/.data/.bss) & label outline + go-to-definition
│   │   ├── isadocs.go              # Embedded x86-64 instruction & register hover docs
│   │   └── lang_test.go
│   ├── toolchain/                  # Assembler/linker/runner interfaces & Linux backends
│   │   ├── toolchain.go            # Backend interface, BuildRequest/BuildResult, Diagnostic types
│   │   ├── gas_linux.go            # GNU `as` + `ld` ELF64 backend
│   │   ├── nasm_linux.go           # `nasm` + `ld` ELF64 backend
│   │   ├── doctor.go               # `--doctor` toolchain binary and version report
│   │   ├── diagnostics.go          # Regex/line parsers for `as`, `nasm`, and `ld` stderr
│   │   └── toolchain_test.go
│   ├── debug/                      # Debugger engine interface & GDB/MI3 backend
│   │   ├── debug.go                # Engine interface, Snapshot, RegisterEntry, FlagEntry, StackSlot
│   │   ├── mi.go                   # MI record parser and token dispatcher
│   │   ├── gdb_mi.go               # GDB/MI3 process controller, event loop & startup sequence
│   │   └── gdb_mi_test.go
│   ├── pty/                        # Pseudo-terminal pairs for the program console (Linux)
│   │   └── pty_linux.go
│   ├── app/                        # Central IDE coordinator (headless state + async workers)
│   │   ├── app.go                  # Controller, State snapshots, Invalidator callback
│   │   ├── run_actions.go          # Build and Run
│   │   ├── debug_actions.go        # Debug start/step/continue/interrupt/stop, memory reads
│   │   ├── workspace_actions.go    # Workspace, tabs, config live updates
│   │   ├── breakpoints.go          # Per-file breakpoints, live updates, stop-location tab switch
│   │   ├── commands.go             # Command table: IDs, titles, keys (drives docs/shortcuts.md)
│   │   ├── console.go              # Program console: PTY input and output
│   │   └── unsaved.go              # Unsaved-changes prompt state
│   ├── headless/                   # Windowless modes: snapshot, batch grader, size report
│   └── ui/
│       ├── theme/                  # Gio-specific visual resolution
│       │   ├── resolver.go         # Converts config.Config -> ResolvedTheme (colors + 7 section styles)
│       │   ├── fonts.go            # Bundled Go/Go Mono + Linux system TTF/OTF FontRegistry
│       │   └── resolver_test.go
│       ├── components/             # Reusable bespoke Gio primitives (no raw Material look)
│       │   ├── button.go           # Flat toolbar/panel buttons with keyboard focus rings
│       │   ├── pill.go             # Status/RFLAGS badges
│       │   ├── split.go            # Draggable horizontal/vertical resizable split panes
│       │   ├── tabs.go             # Multi-tab bar with dirty indicator & close button
│       │   ├── dropdown.go         # Compact selector for fonts, themes, assemblers, formats
│       │   └── modal.go            # Overlay dialog container with Escape-to-close
│       └── panels/                 # High-level IDE panes
│           ├── shell.go            # Root IDE layout composing toolbar, splits, console, status bar
│           ├── toolbar.go          # Top menu/toolbar actions & status pills
│           ├── explorer.go         # Workspace file tree + section/label outline toggle
│           ├── editor.go           # gvcode editor, breakpoint/RIP/error gutter, hover ISA tooltip
│           ├── inspector.go        # RFLAGS pills, Registers (HEX/DEC/UINT/BIN), Stack, Memory Hex
│           ├── console.go          # Build logs, clickable Diagnostics tab, program terminal and Program Input
│           ├── keymap.go           # Key events -> command IDs from the app command table
│           ├── settings.go         # Live Theme, Color Override, Per-Section Font & Accessibility modal
│           └── statusbar.go        # Caret pos, assembler, ELF size, active theme, scale indicator
├── docs/
│   └── superpowers/
│       └── specs/
│           └── 2026-12-20-ayra-ide-architecture-design.md
├── .gitignore
├── .golangci.yml
├── Makefile
├── README.md
├── go.mod
└── go.sum
```

### Package Dependency Rules
1. **Headless core (`ai`, `config`, `workspace`, `lang`, `toolchain`, `debug`, `pty`, `app`, `tutorial`, `headless`)** MUST NOT import `gioui.org` or `github.com/oligo/gvcode`. (`lang` emits neutral `Token{Start, End, Kind}` values mapped to `gvcode` tokens in `ui/panels/editor.go`.)
2. **`internal/app`** imports only the headless core packages and accepts an `invalidate func()` callback so it stays testable without a Gio window.
3. **`internal/ui/...`** imports `internal/app`, `internal/config`, and domain value types (`lang`, `toolchain`, `debug`, `workspace`), never executing shell commands or file I/O directly.
4. **`cmd/ayra-ide/main.go`** performs all constructor wiring manually (no DI framework).

---

## 3. Configuration, Accessibility & Per-Section Typography

### File Locations
* **User config:** `$XDG_CONFIG_HOME/ayra-ide/config.json` (fallback: `~/.config/ayra-ide/config.json`).
* **Custom user themes:** `$XDG_CONFIG_HOME/ayra-ide/themes/*.json`.
* **Optional workspace overrides:** `<workspace-root>/.ayra.json` (assembler choice, entry file, custom assembler/linker flags).

### Config Schema (`internal/config`)
```json
{
  "version": 1,
  "theme": "tokyo-night",
  "theme_overrides": {
    "editor_bg": "#14161f",
    "reg_changed": "#ff9e64"
  },
  "accessibility": {
    "ui_scale": 1.0,
    "focus_ring_width_dp": 2,
    "high_contrast": false
  },
  "fonts": {
    "menu":      { "family": "Go",      "size": 12.0, "line_height": 1.30 },
    "workspace": { "family": "Go",      "size": 12.5, "line_height": 1.35 },
    "editor":    { "family": "Go Mono", "size": 14.0, "line_height": 1.45 },
    "registers": { "family": "Go Mono", "size": 12.5, "line_height": 1.30 },
    "stack":     { "family": "Go Mono", "size": 12.0, "line_height": 1.30 },
    "memory":    { "family": "Go Mono", "size": 12.0, "line_height": 1.30 },
    "console":   { "family": "Go Mono", "size": 12.0, "line_height": 1.35 }
  },
  "toolchain": {
    "default_assembler": "gas",
    "run_timeout_sec": 5
  },
  "editor": {
    "tab_width": 4,
    "soft_tabs": true
  }
}
```

### Section Keys & Validation Rules
* The 7 font sections are fixed and typed in Go (`FontSection`: `SectionMenu`, `SectionWorkspace`, `SectionEditor`, `SectionRegisters`, `SectionStack`, `SectionMemory`, `SectionConsole`) so every panel queries `th.SectionFont(config.SectionRegisters)` with compile-time safety.
* Effective font size for any section is `clamp(section.Size, 8.0, 48.0)`; `ui_scale` scales the whole layout once, through the Gio metric.
* `ui_scale` is clamped to `[0.75, 2.5]`; `focus_ring_width_dp` is clamped to `[1, 4]`.
* Invalid or missing fields in `config.json` merge cleanly onto built-in defaults (never crashing startup).

### Theme Resolution & Overrides
1. Resolve base palette by name from built-in presets (`tokyo-night`, `gruvbox-dark`, `paper-light`, `cvd-safe-dark`, `high-contrast-dark`, `high-contrast-light`) or `~/.config/ayra-ide/themes/<name>.json`.
2. If `accessibility.high_contrast` is `true` and the selected theme is not already high-contrast, automatically select `high-contrast-dark` (for dark themes) or `high-contrast-light` (for light themes) unless explicitly overridden.
3. Apply each valid `#RRGGBB` / `#RRGGBBAA` key from `theme_overrides` onto the palette (valid keys: `bg`, `panel_bg`, `header_bg`, `editor_bg`, `selection_bg`, `active_line_bg`, `border`, `text`, `text_muted`, `line_num`, `accent`, `success`, `warning`, `danger`, `reg_changed`, `flag_on_bg`, `flag_on_fg`, `flag_off_bg`, `flag_off_fg`, `active_rip_bg`, `breakpoint_dot`, `focus_ring`, `mnemonic`, `register`, `directive`, `label`, `number`, `string`, `comment`).

### System Font Loading (`internal/ui/theme/fonts.go`)
* Bundles `Go` and `Go Mono` (`gioui.org/font/gofont`) as guaranteed built-in fallbacks.
* On startup (asynchronously in a goroutine), scans installed Linux fonts via `fc-list` (without it, only the bundled fonts are offered) to populate a deduplicated family list for the Settings font picker.
* Fonts are parsed lazily on first selection using `gioui.org/font/opentype` and cached in the Gio `text.Shaper` font collection. If a configured font file is missing or unreadable, the section falls back cleanly to `Go Mono` (for code/data sections) or `Go` (for menu/workspace) and displays a non-blocking warning badge in Settings.

---

## 4. Core Interfaces & Data Flow

### Domain Interfaces

```go
// internal/toolchain
type Kind string // "gas", "nasm", "clang"

type Diagnostic struct {
    File     string
    Line     int    // 1-based (0 if global/linker error)
    Col      int    // 1-based (0 if unknown)
    Severity string // "error" | "warning"
    Message  string
}

type BuildRequest struct {
    Assembler   Kind
    SourceFiles []string // primary entry file first
    WorkDir     string
    ExtraAsm    []string
    ExtraLink   []string
}

type Backend interface {
    Kind() Kind
    Available() bool
    Build(ctx context.Context, req BuildRequest) (*BuildResult, error)
}
```

```go
// internal/debug
type Breakpoint struct {
    File string // absolute path as compiled into the debug info
    Line int    // 1-based
}

type LaunchSpec struct {
    BinaryPath  string
    Breakpoints []Breakpoint
    Args        []string // arguments for the debugged binary
    WorkDir     string
    TTY         string // inferior terminal for -inferior-tty-set; "" = GDB's own
    Syntax      string // "intel" or "att" disassembly flavor
    StopAtMain  bool   // libc builds: break at main + -exec-run instead of starti
}

type EventKind uint8 // EventRunning, EventStopped, EventExited, EventOutput

// Event is one asynchronous notification; Snapshot is set on EventStopped.
type Event struct {
    Kind     EventKind
    Snapshot Snapshot
    ExitCode int
    Text     string
}

// Execution is event-driven: commands only start the target moving and the
// outcome arrives on the channel returned by Start, which closes when the
// session ends. See internal/debug/debug.go for the full contract.
type Engine interface {
    Available() bool
    Start(ctx context.Context, spec LaunchSpec) (<-chan Event, error)
    StepInstruction() error
    NextInstruction() error
    Continue() error
    Interrupt() error
    ReadMemory(addr uint64, length int) ([]byte, error)
    SetBreakpoints(bps []Breakpoint) error // mid-session, even while running
    Stop()
}
```

```go
// internal/lang
type TokenKind uint8
type Token struct { Start, End int; Kind TokenKind }
type Symbol struct { Name string; Kind string; Line int } // section | label
type HoverDoc struct { Title, Signature, Summary, Flags string }
```

### Threading & State Model (`internal/app`)
* `app.Controller` owns a mutex-protected `State` struct (active workspace, open tabs, active build/diagnostics, active debug snapshot, memory view buffer, console log ring buffer, resolved `config.Config`).
* **Synchronous mutations** (switching tabs, toggling breakpoints, editing a theme color or section font size) update `State` immediately, persist config atomically in a background goroutine, and call `invalidate()`.
* **Asynchronous operations** (Assemble/Link, Run binary, GDB Start/Step/Next/Continue/ReadMemory, folder tree scan, font discovery) execute in goroutines with `context.Context` cancellation/timeouts, apply immutable result snapshots under lock, and invoke `invalidate()`.
* Gio's main `FrameEvent` loop only reads a lightweight state snapshot and renders — never executing blocking I/O or subprocess calls.

---

## 5. Milestones

The milestone list lives in one place: [2026-12-20-roadmap-milestones.md](2026-12-20-roadmap-milestones.md).

* **Milestone 1 — Foundation, Config & Live Theme/Font Engine:** complete.
* **Milestone 2 — Workspace, Multi-Tab Editor, Templates & Resizable Splits:** complete.
* **Milestone 3a — Debug Engine Core & Debug Keys:** complete.
* **Milestone 3b — Daily Loop: Diagnostics & Data Safety:** complete (2026-12-21).
* **Milestones 4 and later:** see the roadmap, which also records the research constraints, verification gates, and parked items.

---

## 6. Error Handling & Testing Strategy

### Error Handling
* **Subprocess isolation:** Every build (`10s` default) and testcase (`run_timeout_sec`, default `5s`) uses `context.WithTimeout`, and Run limits the processor time by the same setting. The IDE kills the process group on timeout or Stop.
* **Graceful degradation:** Missing `nasm` or `gdb` hides/disables only that capability with a clear tooltip; malformed `config.json` or custom theme files log a warning to Console and fall back to defaults without crashing.
* **Atomic persistence:** `config.json` and source file saves write to a sibling `.tmp` file, `Sync()`, and `os.Rename()` so partial writes never corrupt files.

### Verification & Tests
* **Headless unit tests (`go test -tags novulkan ./...`):**
  * `internal/config`: defaults, round-trip JSON, partial `theme_overrides`, high-contrast fallback, clamping of font sizes & `ui_scale`, corrupted JSON recovery.
  * `internal/workspace`: tree scanning, tab open/switch/dirty/close, atomic file save, `.ayra.json` parsing.
  * `internal/lang`: Intel & AT&T tokenization offsets, outline extraction, go-to-definition, ISA doc lookup.
  * `internal/toolchain`: diagnostic parser unit tests against real `as`/`nasm`/`ld` error outputs + end-to-end ELF64 build & execution test.
  * `internal/debug`: GDB/MI3 parser unit tests + live integration test verifying breakpoints, `si`/`ni`/`continue`, register diffs, `RFLAGS` decoding, stack slots, and `ReadMemory`.
* **UI & build checks:**
  * `go vet -tags novulkan ./...` and `golangci-lint run` (configured via `.golangci.yml`).
  * Headless `layout.Context` smoke tests for `ui/theme` and `ui/panels` verifying theme swaps and per-section font changes render without panics.

---

## 7. Documentation Deliverables

Documentation ships alongside each milestone (single source of truth; no separate ADR directory in V1 since rationale lives in specs and commit history):

* **Every milestone:** GoDoc package comments (`// Package ...`) and intent-focused comments on all exported symbols, plus user-visible updates in `CHANGELOG.md`.
* **Milestone 1:** `docs/configuration.md` (`config.json`, 7 per-section font settings, `ui_scale`, high-contrast) and `docs/theming.md` (custom theme JSON format and all color token keys).
* **Milestone 2:** Add `.ayra.json` workspace configuration section to `docs/configuration.md`.
* **Milestones 3a and 6:** `docs/shortcuts.md`, started with the debug keys in Milestone 3a and completed with the full keyboard and accessibility reference in Milestone 6, plus updated `README.md` links.

