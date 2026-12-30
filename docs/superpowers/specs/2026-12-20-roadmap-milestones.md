# Ayra IDE — Milestone Roadmap (Milestones 3–24)

**Date:** 2026-12-20 (restructured after Milestone 2)  
**Baseline:** Milestones 1–2 complete (`7720d73`): modular Go 1.27.5 + Gio foundation, config/themes/per-section fonts, live Settings modal, folder workspaces, multi-tab editing, `.ayra.json`, starter templates, resizable splits, Intel/AT&T indicator.  
**Sources:** `reports/` (2 feature-landscape reports) and `research_notes/` (9 deep-dive notes). Both directories are gitignored, so the facts this roadmap depends on are restated here.  
**Canonical:** This file is the only milestone list. The architecture spec and `README.md` link here instead of repeating it. Milestones 3 and up were renumbered in this restructure; see the map below.

**Tags:** `[new]` was not in the previous roadmap. `[changed]` alters how a carried-over item is done. `[research]` was recommended by the research and previously omitted. Untagged items carry over unchanged in scope.

---

## Scope Decisions

* **Audience:** learners and teachers, systems/performance engineers, and reverse engineers are weighted equally. Milestones are ordered by dependency and research demand, not cut by audience.
* **Release:** private for now. No LICENSE, packaging, or hosted CI work is scheduled; verification runs locally (Milestone 3a).
* **Target:** Linux x86-64 first, Windows and macOS last (Milestone 12). 32-bit x86, ARM64, and RISC-V are non-goals `[new]`.
* **Accessibility scope (unchanged):** low-vision, color-vision (CVD), visual ergonomics, and full keyboard-only operation. Screen-reader integration (AT-SPI/UIA/NSAccessibility/AccessKit), text-to-speech, and audio cues stay out of scope. Gio v0.10.3 forwards its semantic tree only on Android, so a desktop screen reader sees the window as one opaque surface; `README.md` must say so plainly `[new]`.

## Old → New Milestone Map

| New | Title | Comes from |
| --- | --- | --- |
| M3a | Debug Engine Core & Debug Keys | old M4 (engine), old M5 (debug keys), old M11 (compatibility matrix) |
| M3b | Daily Loop: Diagnostics & Data Safety | old M3 (diagnostics), old M5 (contrast tests) |
| M4 | Inspectors & Frameless-Safe Execution Controls | old M4 (views and controls) |
| M5 | Language Intelligence & Search | old M3 (minus diagnostics) |
| M6 | Accessibility Completion & Keymap Presets | old M5 (remainder) |
| M7 | Live Editing, SIMD Lanes, Syscalls, Crash Explainer & I/O Includes | old M6 |
| M8 | History, Reverse Stepping & Deep Inspection | old M7 (history) + old M9 (`record full`, telescoping stack, `vmmap`) |
| M9 | Correctness, Workflow & Headless Tools | old M7 (ABI checker, breakpoint dialog, refactoring) + old M8 (headless snapshots) + old M10 (testcase runner, grader, linker map) |
| M10 | Deterministic Replay & Decoders | old M9 (`rr`, bitfield decoders, source annotations) |
| M11 | Opt-In Grounded AI "Explain" | old M10 |
| M12 | Windows & macOS Backends | old M11 (minus matrix) |
| M13 | Interactive Tutorials & Learner Tools | `[new]` |
| M14–M24 | Binary analysis, trace table, Clang, and the lesson packs | `[new]` |
| Parked | MCP server; microarchitecture analysis | old M8, old M10 |

---

## Research Constraints

### 1. GDB/MI (what was actually verified)

Originally observed on GNU GDB 18.1 only, against one GAS-built static non-PIE `_start` binary (plus a PIE copy). Since 2026-12-21 the integration tests also run in containers on GDB 12.1 to 18.1 (`make gdb-matrix`: Ubuntu 22.04 and 24.04, Debian bookworm and trixie, Alpine 3.19, Fedora 42, Arch), and NASM-built binaries are tested. NASM 2.15 writes no usable `%include` line table, so breakpoints in include files need NASM 2.16 or newer. Each remaining open item is a gate below.

* **Never scrape GDB CLI text.** Launch with `-i=mi3` (or `mi2` plus `-fix-multi-location-breakpoint-output`); avoid `mi4`, which GDB 12 lacks. The engine launches `mi3` and sets `mi-async on`, so no `mi2` fix is needed.
* **Startup commands before running:** `-gdb-set style enabled off` (GDB 17+ puts emoji/ANSI in `^error`), `debuginfod enabled off` (`starti` otherwise triggers a prompt), `confirm off`, `pagination off` (these two are standard but were not tested), `disassembly-flavor intel|att`, and `-inferior-tty-set <pty>` (keeps program stdin/stdout, including NUL bytes, out of the MI stream). Probe `-list-features` rather than assuming `[research]`. Milestone 3a deliberately does not probe it (plan deviation 3): no M3a behavior depends on a feature flag, so add the probe with the first feature that does.
* **Corrected MI mappings:**
  * *Entry stop:* `starti` through `-interpreter-exec console`; treat `signal-name="0"` as entry reached. `-exec-run --start` targets `main` and skips `_start`-only binaries.
  * *Run to Cursor:* `-break-insert -t` + `-exec-continue`. `-exec-until`/`advance` return `^error` inside `_start`.
  * *Step Out:* `-exec-finish` returned correctly from a function with a simple prologue and no CFI, and failed in a function that pushes mid-body. NASM emits no CFI at all. See the shadow-call-stack gate.
  * *Set Next Instruction:* `-gdb-set var $pc=0xADDR` plus a manual state refresh. `-exec-jump` resumes execution.
  * *Register writes:* `-data-evaluate-expression "$rax=..."` / `-gdb-set var`. `-data-write-register-values` works but is undocumented.
  * *After any `^error` from `-exec-*`:* assume still stopped and re-query `$pc`. `*stopped` may arrive without a `reason`; `frame.addr` is authoritative.
* **Logpoints (`dprintf`, verified 2026-12-21 on GDB 12.1–18.1):** `-dprintf-insert` takes the format and arguments as separate MI arguments. When an argument fails to evaluate at hit time (for example an unknown symbol), GDB prints the error on its log stream and stops the thread with no `*stopped` record, so the session looks like it is still running. The engine reacts to that `&` error text while the target is running: it confirms the stop with `-thread-info` and publishes a synthesized `*stopped,reason="logpoint-error"` at the logpoint, and drops the real `*stopped` if one does arrive.
* **Safety hazard:** GDB accepts mid-instruction address breakpoints and patches `0xCC` into operands. Address breakpoints must be limited to instruction starts from `-data-disassemble -- 2|5`.

### 2. Toolkit limits (checked in the module source)

* **gvcode v0.8.2 provides:** a completion API with a popup add-on, `HoverEvent` (pixel offset plus text position), text decorations (background, underline, squiggle, border), gutter providers with click/hover, markers, `ReplaceAll`, and `PaintOverlay`.
* **gvcode v0.8.2 lacks:** end-of-line inlays (the `InlayText` decoration is commented out), folding (added in the fork, 2026-12-27), and any switch for caret blink (unexported constants in `editor.go`).
* **`golang.org/x/arch` `x86.csv` (v0.28.0)** has 2,316 instruction rows. Its feature column tops out at AVX, AVX2, FMA, BMI, AES, and SHA; no row carries an AVX-512, VMX, or APX feature. The same module ships `x86/xeddata`, a reader for Intel XED datafiles.

### 3. Licensing boundaries for ISA and performance data

* **Bundle/codegen (permissive):** `x86.csv` (BSD-3-Clause), Intel XED offline codegen (Apache-2.0), original hover prose with external SDM link-outs.
* **Never bundle or link:** `uops.info` XML (no stated license), `uiCA`/`OSACA` (AGPL-3.0), raw Intel SDM or `felixcloutier.com` prose. The license of the data behind `asm-lsp`'s instruction docs is not confirmed (the research found it reported as `NOASSERTION`), which is one reason Milestone 5 generates its own table.

---

## Gates

A feature does not ship while its gate is open. A gate closes when its check has run and either passed, or failed with the fallback recorded here and the dependent claim dropped (for example, documenting NASM debugging as unsupported rather than blocking Milestone 3a).

| Gate | Blocks | Why it is open |
| --- | --- | --- |
| ~~NASM `-g -F dwarf` line tables and `%include` resolve under GDB~~ | Any NASM debugging claim (M3a) | **Closed 2026-12-21.** Source-line breakpoints in `%include` files verified on GDB 12–18 (`TestGDBEngineBreakpointInIncludeFile`, clean and dirty builds), with NASM 2.16.01 or newer. NASM 2.15.05 (Ubuntu 22.04's package) emits no line table for `%include` files, so breakpoints there fail with `No source file named lib.inc`; NASM debugging needs 2.16 or newer for include files. Its line numbers in the main file were unusable too, and since 2026-12-25 the IDE corrects them after assembling. |
| ~~Startup sequence executed on GDB 12–17 (`make gdb-matrix`)~~ | M3a engine | **Closed 2026-12-21.** All GDB integration tests pass with no skips on 12.1 (`ubuntu:22.04`), 13.1 (`debian:bookworm`), 14.1 (`alpine:3.19`), 15.1 (`ubuntu:24.04`), 16.3 (`debian:trixie`), 17.1 (`fedora:42`) and 18.1 (`archlinux:latest`). No gap majors. |
| ~~Shadow-call-stack spike~~ | Step Out (M4), ABI checker (M9) | **Closed 2026-12-21.** Verified across GAS and NASM nested calls with mid-body `push` (no CFI) in `TestGDBEngineStepOutGASAndNASM`. `-exec-finish` is primary when unwinding succeeds; the single-step shadow call stack handles frameless callees; `Continue` and `Run to Cursor` invalidate the shadow stack cleanly and fall back to disabled-with-reason. |
| ~~gvcode inlay spike~~ | History inlays (M8) | **Closed 2026-12-21.** gvcode v0.8.2 has no inlay decoration API, so the end-of-line history inlays are painted as clipped overlays right after `Editor.Layout`, anchored with `TextView.RuneCoords` and the visible paragraphs `CoverageGutter` caches each frame (no fork). A line whose text runs past the editor edge shows no inlay rather than a clipped one; see `docs/tech-debt.md`. |
| ~~Caret-blink switch (upstream option or fork)~~ | `reduce_motion` (M6) | **Closed 2026-12-21.** Blink is hard-coded in gvcode and Gio, so `reduce_motion` paints a steady caret overlay on top of the blinking one (editor: the same rectangle gvcode draws; single-line fields: a slightly taller rectangle, see `docs/tech-debt.md`). Desktop scrolling never animates (fling is touch-only), so there is no scroll animation to disable. |
| ~~Hardware watchpoint limit observed~~ | Watchpoints (M7) | **Closed 2026-12-21.** Verified empirically on x86-64 Linux with GDB 18.1 (`TestGDBEngineWatchpointLimitAndTrigger`): 4 hardware debug registers (`DR0`–`DR3`), each 1/2/4/8 bytes. GDB accepts a 5th `-break-watch` with `^done` and only fails on resume (`-exec-continue`) with `"You may have requested too many hardware breakpoints/watchpoints."` / `^error,msg="Command aborted."`. Engine enforces `MaxHardwareWatchpoints = 4` proactively and translates raw GDB abort messages into `ErrWatchpointLimit`. |
| ~~AVX instructions under `record full`~~ | Reverse stepping (M8) | **Closed 2026-12-21.** Verified on GDB 12–18 (`TestGDBEngineRecordAVXAndUnsupported`, `make gdb-matrix`). Basic AVX/AVX2 (`vmovq`, `vpbroadcastq`, `vpaddq`, `vzeroupper`) record and reverse-step YMM values on GDB 16–18. GDB 12–15 cannot log any VEX instruction (`Process record does not support instruction 0xc4`), so recording degrades to read-only history at the first one. Unrecordable VEX/FMA (`vfmadd213ps`) degrades recording to read-only on every version; on GDB 16–18 it also leaves the thread stuck in `running`, so the engine refuses further execution commands and asks for a session restart, while GDB 12–15 keep stepping forward. The engine avoids the wedge by reading the instruction about to run before every forward command and stopping the recording first if GDB would refuse it (extended from single steps on 2026-12-26); the cases left are in `docs/tech-debt.md`. The 200,000-instruction cap is polled through `info record` because `confirm off` makes GDB wrap the log silently instead of stopping at the limit. |
| ~~`rr replay` over the remote protocol~~ | Deterministic replay (M10) | **Closed 2026-12-22.** Verified with rr 5.9.0 and GDB 16.3 (`make rr-test`, `TestRRReplay*`, `TestRRRecordAndReplayEndToEnd`) and with rr 5.10.0 and GDB 18.1 on the development machine. The engine starts `rr replay -s 0` and attaches with `-target-select extended-remote`. Replays are read-only (rr drops register writes while GDB reports success), have no syscall catchpoints, must never have `$_siginfo` read (it is wrong and reading it disables reverse execution), end in a synthetic `SIGKILL` stop that the engine reports as the end of the recording, and honour an interrupt only at the next recorded event. Reverse-stepping past the first instruction ends rr's session, so the engine parks there. |

---

## V1 — Dependable Debugging, Language Intelligence & Accessibility

### Milestone 3a: Debug Engine Core & Debug Keys
**Complete (2026-12-21).** *Makes build → run → step dependable before anything is built on top. Covers the research's third demand (a reliable GDB front-end) and is what the first (Milestone 4) stands on. The verification run ships here, not in 3b, because the engine's two gates cannot close without it.*

* **Prerequisite refactor `[new]`:** split `panels/shell.go` and `app/app.go` (about 1,000 and 1,600 lines) into the per-panel and per-concern files the architecture spec already names, before adding to them.
* **Event-driven engine (`internal/debug`) `[new]`:** replace the blocking `StepInstruction`/`NextInstruction`/`Continue` calls with commands plus an event stream (`Running`, `Stopped`, `Exited`, `Output`), and add **`Interrupt`**. Today the only way out of a running `Continue` is killing the session.
* **MI startup and state machine:** the launch and startup sequence from Constraint 1, `starti` entry, tolerant `*stopped` handling, per-session `name → regno` lookup (`--skip-unavailable`), discarding the initial `-data-list-changed-registers` snapshot, and `RFLAGS` decoded from hex in Go.
* **Inferior terminal:** a dedicated PTY (`-inferior-tty-set`, e.g. `creack/pty`) with an interactive stdin/stdout console pane. **Run uses the same console** `[new]`: today Run has no stdin and buffers output until exit.
* **Command table and debug keys `[new]`:** one registry of `{ID, title, default key, action}` that shortcuts, the Milestone 6 palette, keymap presets, and `docs/shortcuts.md` all read. Bind `F5` Continue, `Shift+F5` Stop, `Ctrl+Shift+F5` Restart, `F9` Toggle Breakpoint, `F10` Step Over, `F11` Step Into, and a key for Interrupt. Start `docs/shortcuts.md` from the table.
* **Multi-file `file:line` breakpoints** across the workspace, including include files `[changed]` (moved ahead of the inspector views because Milestone 2 already made workspaces multi-file).
* **Verification run (local) `[changed]`** (replaces the old final-milestone compatibility matrix):
  * `make ci`: vet, lint, race tests, and a mode that **fails instead of skipping** when `as`, `ld`, `gcc`, `gdb`, or `nasm` is missing.
  * `make gdb-matrix`: the debug integration tests inside containers covering GDB 12 through 18.
  * `ayra-ide --doctor` `[new]`: reports which toolchain binaries and versions were found.
* **Exit check:** starting at `_start`, debug a program that reads stdin and interrupt an infinite loop without losing the session, using only the debug keys; `make ci` passes with zero skipped tests; the NASM and GDB 12–17 gates are closed.

### Milestone 3b: Daily Loop — Diagnostics & Data Safety
**Complete (2026-12-21).** *Everything a session needs around the engine. Covers the research's second demand (zero-friction build, run, and debug).*

* **Structured build diagnostics (`internal/toolchain/diagnostics.go`):** parse NASM (`-Xgnu`), GAS (`Error:`/`Warning:`/`FATAL:`), and `ld` stderr into `Diagnostic{File, Line, Col, Severity, Message}`; render clickable Console rows (`F8`/`Shift+F8` next/previous diagnostic, added to the command table), squiggle underlines, and shaped gutter markers (`●` enabled breakpoint, `▶` active PC, `✕` error, `▲` warning). The `◆` disabled-breakpoint marker moved to Milestone 9 with the breakpoint pipeline dialog.
* **Data safety `[new]`:** detect files changed or deleted on disk (2 s poll; silent reload when clean, conflict prompt on Save when dirty, recreate on Save when deleted), back up a corrupt `config.json` before the next save overwrites it, and add **Save As** (`Ctrl+Shift+S`) so a scratch buffer can be kept (today the unsaved-changes prompt offers Save As when a folder is open). The prompt itself, on tab close, folder switch, and quit, already shipped after Milestone 2.
* **WCAG 2.2 contrast tests** (pure Go) over every built-in theme, run by `make ci`: ≥ 4.5:1 text, ≥ 7:1 on the high-contrast themes, ≥ 3:1 focus rings and gutter markers.
* **Exit check:** build, jump to an error's line, fix it, run, and step, all from the keyboard; a scratch buffer can be saved to a file; the contrast tests pass.

### Milestone 4: Inspectors & Frameless-Safe Execution Controls
**Complete (2026-12-21).** *The register, flag, stack, and memory dashboard that is the research's single strongest demand.*

* **Disassembly view** (`-data-disassemble -- 2` / `-- 5`) synced with the Intel/AT&T toggle; source and disassembly breakpoints stay unified; `AddressBreakpoints []uint64` accepted only on instruction starts, re-resolved after the first stop, cleared on session end.
* **Memory / hex inspector** (`config.SectionMemory`): jump to an address or register (`rsp`, `rsi`, clickable hex addresses anywhere), `1/2/4/8`-byte grouping, ASCII column toggle, explicit rendering of unreadable gaps.
* **`rbp`-independent stack view** anchored to `$rsp` with ELF symbol labels.
* **Registers in HEX / signed / unsigned / binary** with non-color change cues: glyph (`*`/`Δ`), bold weight, retained `old → new` value; `RFLAGS` pills with explicit text (`ZF=1`); tabular columns with optional contrast-safe zebra striping; a plain-text "what changed" line appended to Console on every step.
* **Branch explainer `[new]`:** when stopped on a conditional jump, show the flags it tests, their current values, and whether it will be taken. The research found learner errors are mostly logical, led by wrong branch conditions.
* **Run to Cursor (`Ctrl+F10`)** via `-break-insert -t` + `-exec-continue`.
* **Step Out (`Shift+F11`) `[changed]`** (the old order was shadow stack first): `-exec-finish` when the frame unwinds; otherwise the shadow call stack if its spike succeeds, else disabled with an explanation. Always disabled in `_start`.
* **Raw GDB console** (`-interpreter-exec console "..."`).
* **Copy panel as text `[new]`:** registers, stack, and memory as plain text. Also the first step toward Milestone 9's snapshots.
* **Exit check:** step a GAS and a NASM program with nested `call`s using only the keyboard; the memory view follows `rsp`; a mid-instruction address breakpoint is refused; the shadow-call-stack gate is decided and recorded here.

### Milestone 5: Language Intelligence & Search — **Complete (2026-12-21)**
*Instruction-centric and label-centric features in one in-house engine.*

* **Why in-house, not an `asm-lsp` subprocess `[new]`:** a single binary with no extra install matches the zero-setup demand, the engine is already dialect-aware, and the license of `asm-lsp`'s instruction data is not confirmed.
* **Generated ISA table (`internal/lang`):** mnemonics, operand forms, and `CPUID` tags from `x86.csv` (through AVX2, including AES-NI and SHA); AVX-512, VMX, and APX from Intel XED data through offline codegen, reusing `x/arch`'s `xeddata` reader `[changed]`. Generation must be reproducible from pinned inputs.
* **Highlighting:** unusual instructions (`SYSCALL`, `CPUID`, `RDTSC`, `UD2`, privileged and I/O) and all occurrences of a clicked register.
* **Completion** for mnemonics, registers, directives, workspace labels, and macros, on gvcode's completion API.
* **Outline** (`.text`/`.data`/`.bss` and labels), **Go-to-Definition** (`F12`), **Find References**, and **include navigation** `[research]`.
* **Hover** (on gvcode's `HoverEvent` and `PaintOverlay`): original concise description, generated operand signature, affected `RFLAGS`, link-out URL, plus the live register value when paused. **Signature help** while typing operands `[research]`.
* **Static syscall hints `[new]`:** annotate `mov eax, 60` before `syscall` as `exit(rdi)`; Milestone 7 adds the runtime side.
* **Find/replace in file** (on gvcode's `ReplaceAll`) **and workspace search `[new]`.**
* **Folding `[research]`:** *Decision (2026-12-21):* gvcode v0.8.2 lays out paragraphs linearly from the piece-table buffer with no hidden-line map, fold-range abstraction, or line-skip hook. Code folding is deferred rather than forking gvcode. *Shipped 2026-12-27* on the project's gvcode fork; design: [2026-12-27-code-folding-design.md](2026-12-27-code-folding-design.md).
* **Exit check:** completion, hover, and go-to-definition work in Intel and AT&T files and across includes; the ISA table regenerates byte-identically; replace-all is one undo step.

### Milestone 6: Accessibility Completion & Keymap Presets — **Complete (2026-12-21)**
*Finishes what Milestones 3a–5 started: non-color cues and contrast tests already shipped with their features.*

* **Config:** `accessibility.reduce_motion` (caret blink and animated scrolling, WCAG 2.3.3), `accessibility.dim_unfocused`, `keymap_preset` (`"vscode" | "jetbrains" | "gdb"`).
* **`ui_scale` scales layout `[new]`:** apply it once to Gio's metric so all spacing and hit targets grow with the text. Today it scales font sizes, plus a few dimensions multiplied by hand in the gutter and Settings modal.
* **CVD-safe built-in theme** verified for protanopia, deuteranopia, and tritanopia, added to the contrast tests.
* **Keyboard navigation over the command table:** Command Palette, `Ctrl+F6`/`Ctrl+Shift+F6` panel cycle (`F6` stays Interrupt), direct focus (`Ctrl+Alt+G` Registers, `Ctrl+Alt+K` Stack, `Ctrl+Alt+M` Memory, `Ctrl+Alt+D` Disassembly), `Esc` back to the editor, `Ctrl+=`/`Ctrl+-`/`Ctrl+0` persisted zoom.
* **JetBrains** and **GDB TUI SingleKey** (`i`, `o`, `c`, `f`) presets.
* **Docs:** complete `docs/shortcuts.md`; state the accessibility scope in `README.md`.
* **Exit check:** every command is reachable without a pointer; each preset passes a no-conflict test; `docs/shortcuts.md` matches the command table.

---

## V1.x — Live State, History & Workflow Tools

### Milestone 7: Live Editing, SIMD Lanes, Syscalls, Crash Explainer & I/O Includes — **Complete (2026-12-21)**
* **Inline live editing:** general-purpose registers, clickable `RFLAGS` bits, memory bytes (`-data-write-memory-bytes`), and **Set Next Instruction**.
* **Lane-typed SIMD panel (`XMM`/`YMM`/`ZMM`):** raw vector hex decoded in Go as `f32`, `f64`, `i8`–`i64`, or `hex`, without parsing GDB's `<repeats N times>`; live lane edits.
* **Typed watchpoints:** auto-wrap untyped symbols in width casts (`-break-watch [-a|-r] *(long*)&sym`; GDB rejects them otherwise) and surface the hardware debug-register limit.
* **Syscall catchpoints** (`catch syscall` through the console; there is no MI command): annotate entry (name plus `rdi, rsi, rdx, r10, r8, r9`) and exit (`rax` / `-errno`); "Continue until Syscall / Call".
* **Plain-language crash explainer:** from `$_siginfo` (`si_code` `SEGV_MAPERR` vs `SEGV_ACCERR`, `si_addr`), `/proc/<pid>/maps`, and the faulting instruction.
* **Bundled dual-syntax I/O includes:** original-license `io64.inc` (NASM) and `io64.s` (GAS) with `PRINT_DEC`, `PRINT_HEX`, `PRINT_STRING`, `GET_DEC`, `NEWLINE`.
* **Exit check:** edit a register, a flag, and a memory byte and see the program act on them; exhausting hardware watchpoints produces a clear message, not a raw GDB error.

### Milestone 8: History, Reverse Stepping & Deep Inspection — **Complete (2026-12-21)**
*Step-back is the research's fifth demand and needs no extra dependency, so it moves ahead of the V2 tier.*

* **Stop-snapshot ring buffer:** bounded `(pc, reg-diff, flag-diff)` history in `internal/app`, end-of-line history inlays, and per-instruction **"Why Flag Changed"**.
* **Reverse stepping, tier 1:** GDB `record full` with `--reverse` stepping, handling the 200k-instruction cap and the GDB 12–13 `no-history` fallback.
* **Executed-line coverage overlay** with a non-color gutter tick and one-click Clear.
* **Telescoping stack and `vmmap`:** classify pointers against `/proc/<pid>/maps` and ELF symbols with 1–2 levels of dereference.
* **Register-pointer memory coloring** for `rsp`, `rbp`, `rsi`, `rdi` in the hex view.
* **Exit check:** step backward across a `call`/`ret` pair and see registers restored; hitting the record cap degrades to read-only history with a message.

### Milestone 9: Correctness, Workflow & Headless Tools — **Complete (2026-12-22)**
*Planned as 9a (ABI checker, breakpoint pipeline, refactoring and listings — complete 2026-12-21) and 9b (headless snapshots, testcase runner and grader, size report — complete 2026-12-22).*

The size report reads the ELF file with `debug/elf` instead of the tools named below: `nm -S` reports no size for assembly labels, and `ld -Map` adds nothing for single-object programs.

* **Runtime SysV ABI checker:** snapshot callee-saved registers and `rsp` at `call`; flag clobbers and 16-byte misalignment at `ret`. Depends on the shadow-call-stack gate.
* **Breakpoint pipeline dialog:** conditions, hit counts, disabled breakpoints (`◆` gutter marker, moved from Milestone 3b), and logging actions (`dprintf`) with live validation.
* **Refactoring and listings:** workspace label rename, unreferenced-label warnings, column-aligning formatter, inline machine-code bytes from `nasm -l` / `as -a`.
* **Headless snapshots (`--headless`):** JSON and plain-text serialization of `internal/app` state (registers, stack, memory range, diagnostics, console).
* **Local testcase runner and batch grader:** run a binary against fixture stdin, diff stdout and exit code; a CLI batch mode that dumps final registers and memory.
* **Linker map analyzer:** `ld -Map`, `size -A`, `nm -S` as per-section and per-symbol byte budgets.
* **Exit check:** the batch runner grades a folder of programs with no display server; the same snapshot JSON round-trips in a test.

---

## V2 — Replay, AI Assistance & Cross-Platform

### Milestone 10: Deterministic Replay & Decoders — **Complete (2026-12-22)**
Two scoped deviations: the decoders are read-only, and `LOG` uses the `{expr}` placeholders of breakpoint log messages.

* **Reverse stepping, tier 2:** `rr replay` over the GDB remote protocol (`target extended-remote`). The same transport could drive `gdbserver` and `qemu-user`; neither is shipped or tested.
* **Bitfield decoders** for `MXCSR` and x87 FCW/FSW.
* **Source-comment annotations** (`; WATCH`, `; ASSERT`, `; LOG`).

### Milestone 11: Opt-In Grounded AI "Explain" — **Complete (2026-12-28)**
Scoped deviations: one OpenAI-compatible protocol plus the Claude Code and Codex CLIs, no streaming, and a cross-check of mnemonics only. Tried with real providers through the controller: Claude Code 2.1.358 and codex-cli 0.180.0, including a cancelled request. Ollama, LM Studio and hosted HTTP endpoints are tested only against a local test server.

* Strictly opt-in and instructor-lockable through config or environment; local models (Ollama, LM Studio) supported.
* Grounded in Milestone 9's snapshots (registers, flags, dialect) and cross-checked mechanically against Milestone 5's ISA table to flag invented mnemonics.

### Milestone 12: Windows & macOS Backends
* Windows x64 (`PE64`, MASM and NASM) and macOS backends behind the existing `internal/toolchain` and `internal/debug` interfaces.
* **Decide first `[new]`:** which debugger each platform uses, and how x86-64 programs are run and debugged on Apple-silicon Macs. Windows goes first; it is where the research found setup pain.

### Milestone 13: Interactive Tutorials & Learner Tools `[complete 2026-12-22]`
Placed last for now; it depends only on shipped milestones and can move earlier. Plan: [2026-12-21-interactive-tutorials-engine.md](../plans/2026-12-21-interactive-tutorials-engine.md).
* **Lessons checked against real state:** a first track of six lessons, each an ordinary project folder verified by Milestone 9's testcase runner, with objectives on program behaviour and debugger state and predict-then-observe prompts.
* **Run Through This Line and a scratchpad template:** build, launch, run to the caret line and step once, to see one instruction's effect without writing a full program.
* **Beginner-mistake lint:** running past the last instruction, and reading `rcx` or `r11` after `syscall` overwrote them.

### Milestone 14: Binary Analysis `[complete 2026-12-23]`
Depends only on shipped milestones, so it can move earlier. Plan: [2026-12-22-milestone-14-binary-analysis.md](../plans/2026-12-22-milestone-14-binary-analysis.md).
* **Static disassembler for any ELF file** through `objdump`: the last build or an opened binary, in the Disasm tab and as `--disasm`, with go-to symbol or address and follow for `call` and `jmp`.
* **Analysis views:** overview with hardening flags, symbols, strings, cross-references and search.
* **Control-flow graph** of one function at a time, x86 only, with jumps through named GOT slots and into the PLT named (`continues in <name>`) and other indirect targets marked unknown.
* **Debug the opened binary**, including stripped and PIE files, after an explicit confirmation; x86-64 only.

### Milestone 15: Trace Table `[complete 2026-12-23]`
Depends only on shipped milestones. Plan: [2026-12-23-trace-table.md](../plans/2026-12-23-trace-table.md).
* **Trace This Line:** a table with one row per pass over a source line and a column per register, flag or memory operand, read just before the line runs and without stopping the program.

### Milestone 16: Clang Backend `[complete 2026-12-24]`
Depends only on shipped milestones. Plan: [2026-12-24-clang-backend.md](../plans/2026-12-24-clang-backend.md).
* **Clang (`clang`):** builds, runs and debugs GAS-syntax sources with LLVM's assembler when chosen, with correct lines for included files and a warning where Clang and GAS read a constant differently. It prepares the macOS half of Milestone 12, where Clang is the system assembler.

### Milestone 17: Numbers and Bits `[complete 2026-12-24]`
Depends only on Milestone 13. Plan: [2026-12-24-numbers-and-bits.md](../plans/2026-12-24-numbers-and-bits.md), which also lists the five levels that follow.
* **A second lesson pack:** four small lessons on signed and unsigned numbers, sizes, masks and shifts, and division, then three practice exercises adapted from Exercism.

### Milestone 18: Memory and Data `[complete 2026-12-25]`
Depends only on Milestone 17. Plan: [2026-12-24-memory-and-data.md](../plans/2026-12-24-memory-and-data.md).
* **A third lesson pack:** four small lessons on arrays, `lea`, text and records, then three practice exercises adapted from Exercism.

### Milestone 19: Functions and the Stack `[complete 2026-12-25]`
Depends only on Milestone 18. Plan: [2026-12-25-remaining-levels.md](../plans/2026-12-25-remaining-levels.md), which also covers the three levels that follow.
* **A fourth lesson pack:** four small lessons on stack frames, saved registers, recursion and calling C, then three practice exercises adapted from Exercism.

### Milestone 20: Talking to Linux `[complete 2026-12-25]`
Depends only on Milestone 19. Plan: [2026-12-25-remaining-levels.md](../plans/2026-12-25-remaining-levels.md).
* **A fifth lesson pack:** four small lessons on the results of system calls, reading input, files and program arguments, then three practice exercises adapted from Exercism, in which the learner writes the whole program.
* **Two fixes found on the way:** negative predictions are shown as negative numbers, and Continue works after stepping over an `io64` macro.

### Milestone 21: Reading compiled code `[complete 2026-12-25]`
Depends only on Milestone 20. Plan: [2026-12-25-remaining-levels.md](../plans/2026-12-25-remaining-levels.md).
* **A sixth lesson pack:** four small lessons on `-O0` and `-O2` output, AT&T syntax, conditional moves and jump tables, and division without `div`, then three puzzles whose accepted input the learner works out from compiled code.

### Milestone 22: Floating point and SIMD `[complete 2026-12-25]`
Depends only on Milestone 21. Plan: [2026-12-25-remaining-levels.md](../plans/2026-12-25-remaining-levels.md), which this completes.
* **A seventh lesson pack:** four small lessons on doubles and conversions, comparing doubles, four integers at once, and comparing 16 bytes of text, then three practice exercises adapted from Exercism. Only SSE and SSE2 instructions, so every x86-64 processor can run them.

### Milestone 23: NASM lessons `[complete 2026-12-25]`
Depends only on Milestone 22.
* **Every lesson for NASM as well:** the learner chooses GAS or NASM above the lesson list. A `nasm/` folder holds the programs. Where the wording differs, the shared pages hold both versions side by side in `{{gas:…}}{{nasm:…}}` markers. A test completes every lesson in the debugger with both assemblers and compares the values it is asked to predict.
* **Two fixes found on the way:** a breakpoint on a line with a NASM `io64` macro stops there, and breakpoints work in programs built with NASM 2.15.

### Milestone 24: Find the Bug, Systems and a Capstone `[complete 2026-12-26]`
Depends only on Milestones 14, 15 and 23.
* **An eighth lesson pack:** five programs that build and then go wrong, each solved with the tool that suits it: watchpoints, conditional breakpoints and the trace table, reverse stepping, the ABI checker, and binary analysis.
* **A ninth lesson pack:** `mmap` and `malloc`, functions with more than six arguments, buffer overflows, string instructions, a small `wc` built in four steps, and a program in several files.
* **Learn tab navigation:** collapsible packs, a button for each step, Next Lesson, and formatted code, bold text and lists in the pages.

### Milestone 25: Stack Frame View `[complete 2026-12-29]`
Depends only on Milestone 8. Plan: [2026-12-28-stack-frame-view.md](../plans/2026-12-28-stack-frame-view.md).
* **Stack frames:** the Stack tab groups the stack by function call and labels return addresses, saved registers and locals, without needing CFI, and warns when a return address was overwritten.
* **Guard:** stops the program at the instruction that writes over a return address or saved register.

---

## Parked

Not scheduled. Each can return without reshaping the milestones above.

* **Local MCP server (`ayra-ide --mcp`):** no user-demand evidence in the research, and open GDB/MI MCP servers already exist. Milestone 9's snapshots are its only prerequisite. If revived: read-only tools by default, execution and write tools behind a per-session opt-in.
* **Microarchitecture analysis:** `llvm-mca` throughput and port pressure, opt-in `uiCA`/`OSACA` subprocesses, opt-in `uops.info` hints. Note this is the main feature aimed at performance engineers, one of the three equal audiences.
* **Public-release work:** LICENSE, packaging, hosted CI.
* **Embedded CPU emulator backend** (already out of scope in the architecture spec; listed here so the roadmap is complete).
