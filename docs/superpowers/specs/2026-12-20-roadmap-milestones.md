# ASM-IDE — Research-Informed Milestone Roadmap (Milestones 2–11)

**Date:** 2026-12-20  
**Baseline:** Milestone 1 committed (`8e0e951` — Go 1.27.5 + Gio modular foundation, headless `config`/`lang`/`toolchain`/`debug`/`app`, 5 built-in themes + custom JSON themes + 29 token overrides, 7 per-section fonts + `fc-list` discovery, live Settings modal).  
**Sources:** Synthesized from `reports/Assembly IDE feature landscape.md`, `reports/Assembly IDE feature landscape 2.md`, and all 9 deep-dive notes in `research_notes/` (including empirical verification against GNU GDB 18.1, `gioui.org v0.10.3`, and `gvcode v0.8.2`).

---

## Key Research Constraints Shaping Every Milestone

1. **GDB/MI2 Reality (Verified Live on GDB 18.1 + GDB 12–18 Source):**
   * **Never scrape GDB CLI text.** Pin `-i=mi2` (`mi4` arrived in GDB 13.1, absent in GDB 12).
   * Mandatory startup commands before running: `-gdb-set style enabled off` (prevents GDB 17+ UTF-8 emoji/ANSI escapes in `^error`), `debuginfod enabled off`, `confirm off`, `pagination off`, `disassembly-flavor intel|att`, and **`-inferior-tty-set <pty>`** (isolates program stdin/stdout including NUL bytes from MI2).
   * **Five corrected MI2 mappings:**
     * *Entry stop:* Use `starti` (treat `signal-name="0"` as entry reached); never `-exec-run --start` (skips `_start`-only binaries).
     * *Run to Cursor:* Use `-break-insert -t` + `-exec-continue`; never `-exec-until`/`advance` (crashes unwinding `argc` in `_start` or frameless code).
     * *Step Out:* Use an IDE **shadow call stack** (`call`/`ret` tracking → `-break-insert -t *RET_ADDR` + `-exec-continue`), falling back to `-exec-finish` only when valid (NASM emits zero `.debug_frame` CFI; `-exec-finish` breaks on frameless hand-written asm).
     * *Set Next Instruction:* Use `-gdb-set var $pc=0xADDR` + manual state refresh; never `-exec-jump` (resumes execution immediately).
     * *Register Writes:* Use documented `-data-evaluate-expression "$rax=..."` / `-gdb-set var`; do not rely on undocumented `-data-write-register-values`.
   * **Critical safety hazard:** GDB silently accepts mid-instruction address breakpoints and patches `0xCC` into immediate operands, corrupting execution. Address breakpoints MUST be constrained strictly to instruction start addresses from disassembly (`-data-disassemble -- 2|5` numeric modes for GDB 12+ compatibility).
2. **Visual & Keyboard Accessibility Scope (Gio v0.10.3 & `gvcode v0.8.2`):**
   * Accessibility in ASM-IDE focuses on **low-vision, color-vision (CVD), visual ergonomics, and full keyboard-only operation**: automated WCAG 2.2 AA/AAA contrast tests, CVD-safe themes, non-color-only state encodings (glyphs + shapes + `old → new` text), per-section typography & `ui_scale`, `reduce_motion` (disabling `gvcode`'s default caret blink), `dim_unfocused`, and remappable keyboard presets.
   * **Explicitly out of scope:** Screen-reader integration (AT-SPI/UIA/NSAccessibility/AccessKit), text-to-speech / self-voicing (`speech-dispatcher`), and audio cues.
3. **Clean Licensing Boundaries for ISA & Performance Data:**
   * **Bundle/Codegen (Permissive):** `golang.org/x/arch` `x86.csv` (**BSD-3-Clause**), Intel XED offline codegen (**Apache-2.0**), `llvm-mca` subprocess (**Apache-2.0**), original concise hover prose + external SDM link-outs.
   * **Never bundle / link:** `uops.info` XML (no stated license — opt-in runtime fetch or user path only), `uiCA` / `OSACA` (**AGPL-3.0** — opt-in user-installed subprocess only), raw Intel SDM / `felixcloutier.com` prose.

---

## V1 — Core Authoring, Hardened Debugging & Accessibility Baseline

### Milestone 2: Workspace, Multi-Tab Editor, Templates & Resizable Splits
*Addresses top learner setup friction and SASM's multi-file/include/argument gaps.*

* **`internal/workspace` (pure Go, zero UI imports):**
  * Open folder via CLI arg or picker; recursive file tree highlighting `.s`, `.S`, `.asm`, `.inc`.
  * Multi-tab `Document` management (open, switch, dirty tracking, create, rename, atomic save via temp → sync → rename, session restore).
  * Per-project `.asmide.json`: assembler (`gas`/`nasm`), entry file, include paths (`%include`/`.include`), runtime CLI arguments, and extra assembler/linker flags.
* **IDE-Owned Build Defaults & Templates (`internal/toolchain`):**
  * Always inject static non-PIE debug flags by default (`as --64 -g`, `nasm -f elf64 -g -F dwarf`, `ld`) so users never hit `[No Source Available]` or PIE relocation errors.
  * Starter templates for GAS & NASM (`_start` raw syscall and `main` libc-linked).
* **UI Components & Panels (`internal/ui`):**
  * Draggable horizontal/vertical resizable split panes (`components/split.go`) and multi-tab bar with dirty indicator & close button (`components/tabs.go`).
  * Explorer sidebar (`panels/explorer.go`) styled with `config.SectionWorkspace`.
  * Persistent, visible **Intel / AT&T syntax-flavor indicator** in toolbar/status bar (prevents the #1 dialect confusion).
* **Docs:** Add `.asmide.json` project configuration section to `docs/configuration.md`; update `CHANGELOG.md`.

### Milestone 3: x86-64 Language Intelligence & Structured Diagnostics
*Unifies instruction-centric (`asm-lsp`/AsmDude2) and label-centric (`ASM Code Lens`) features in one engine.*

* **Code-Generated ISA Table (`internal/lang`):**
  * Generate pure-Go tables from `golang.org/x/arch` (`x86.csv`, BSD-3) covering SSE → AVX-512, AES-NI/SHA, VMX, and APX mnemonics, operand forms, and `CPUID` extension tags.
  * Add **unusual-instruction highlighting** (`SYSCALL`, `CPUID`, `RDTSC`, `UD2`, privileged/I/O) and **click-a-register highlights all occurrences** in the editor.
* **Editor Intelligence (`internal/lang` + `panels/editor.go`):**
  * Context-aware **Completion** (mnemonics, registers, directives, workspace labels, macros).
  * **Section & Label Outline** (`.text`, `.data`, `.bss`), **Go-to-Definition** (`F12`), and **Find References**.
  * **Inline ISA Hover Reference:** Original concise descriptions + generated operand signatures + affected `RFLAGS` + link-out URL (plus live register value on hover when paused in debugger).
* **Structured Build Diagnostics (`internal/toolchain/diagnostics.go`):**
  * Parse NASM (`-Xgnu` `file:line: error:`), GAS (`file:line: Error:`/`Warning:`/`FATAL:`), and `ld` stderr into typed `Diagnostic{File, Line, Col, Severity, Message}`.
  * Render clickable Console diagnostic rows and shaped gutter error markers + underlines in the editor.

### Milestone 4: Hardened GDB/MI2 Debugger, Disassembly & Memory Inspector
*Delivers the reliable Linux x86-64 GUI debugger that SASM/GDB TUI fail to provide.*

* **Hardened GDB/MI2 Engine (`internal/debug/gdb_mi.go`):**
  * Enforce GDB 12–18+ startup sequence (`-i=mi2`, `style enabled off`, `debuginfod enabled off`, `confirm/pagination off`, `disassembly-flavor`).
  * Attach a dedicated inferior PTY (`-inferior-tty-set`, e.g., `creack/pty`) with interactive stdin/stdout pane so binary/NUL output never corrupts MI2.
  * Dynamic `name → regno` lookup per session from `-data-list-register-names`, querying only visible registers (`--skip-unavailable`), discarding the initial `-data-list-changed-registers` snapshot, and decoding `RFLAGS` strictly from hex (`x`) in Go.
  * Tolerant `*stopped` state machine (optional `reason`, `frame.addr` authoritative, re-query `$pc` on `^error`).
* **Frameless-Safe Execution Controls (`internal/debug` + `internal/app`):**
  * Entry launch via `starti` (`signal-name="0"` = entry reached).
  * **Run to Cursor (`Ctrl+F10`)** via `-break-insert -t` + `-exec-continue`.
  * **Step Out (`Shift+F11`)** via an `internal/app` **shadow call stack** (`call`/`ret` tracking → `-break-insert -t *RET_ADDR`), falling back to `-exec-finish` only when frame unwinding is valid and disabling Step Out in `_start`.
  * Multi-file `file:line` breakpoints + instruction-boundary-validated `AddressBreakpoints []uint64` (re-resolved after first stop, auto-cleared on session end).
* **New & Upgraded Inspector Views (`internal/ui/panels`):**
  * **Disassembly View** (`-data-disassemble -- 2` / `-- 5`) synced with Intel/AT&T toggle; source ↔ disassembly breakpoints stay unified; only valid instruction start addresses accept address breakpoints.
  * **Memory / Hex Inspector** (`config.SectionMemory`): jump to hex address or register (`rsp`, `rsi`, clickable hex addresses anywhere), `1/2/4/8`-byte grouping, ASCII column toggle, and explicit rendering for unreadable memory gaps.
  * **`rbp`-Independent Stack View:** Anchored strictly to `$rsp` + ELF symbol labels.
  * **Registers Multi-Base & Non-Color Change Cues:** HEX / Signed / Unsigned / Binary; changed registers pair color with glyph (`*`/`Δ`), bold weight, and retained `old → new` value; `RFLAGS` pills display explicit text (`ZF=1` / `ZF=0`); every step appends a concise plain-text *"what changed"* summary to Console.
  * **Raw GDB Console Escape Hatch** (`-interpreter-exec console "..."`).

### Milestone 5: Accessibility (Low-Vision, CVD & Keyboard-Only) & Keymap Presets
*Meets WCAG 2.2 AA/AAA visual & keyboard standards natively in Gio.*

* **Config & Automated Contrast Verification (`internal/config`):**
  * Add `accessibility.reduce_motion` (disables `gvcode` caret blink and animated scrolling, WCAG 2.3.3), `accessibility.dim_unfocused` (dims inactive panes), and `keymap_preset` (`"vscode" | "jetbrains" | "gdb"`).
  * Add a **CVD-safe built-in theme** verified for protanopia, deuteranopia, and tritanopia.
  * Add pure-Go **WCAG 2.2 contrast unit tests** asserting ≥ 4.5:1 standard text, ≥ 7:1 on `high-contrast-dark`/`high-contrast-light`, and ≥ 3:1 for focus rings and gutter markers across every built-in theme.
* **Non-Color Visual Encoding (WCAG 1.4.1):**
  * Distinct gutter marker shapes (`●` enabled BP, `◆` disabled BP, `▶` active PC, shaped diagnostic icon + underline) and tabular-aligned data columns with optional contrast-safe zebra striping.
* **Full Keyboard Navigation & Presets (`internal/ui/panels`):**
  * Default (VS Code / Visual Studio) map: `F5` Continue, `Shift+F5` Stop, `Ctrl+Shift+F5` Restart, `F9` Toggle BP, `F10` Step Over (`ni`), `F11` Step Into (`si`), `Shift+F11` Step Out, `Ctrl+F10` Run to Cursor, `F6`/`Shift+F6` panel cycle, direct panel focus (`Ctrl+Alt+G` Registers, `Ctrl+Alt+M` Memory, `Ctrl+Alt+D` Disassembly), `F8`/`Shift+F8` next/prev diagnostic, `Esc` return to editor, Command Palette, and `Ctrl+=`/`Ctrl+-`/`Ctrl+0` persisted `ui_scale` zoom.
  * Ship **JetBrains** and **GDB TUI SingleKey** (`i`, `o`, `c`, `f`) keymap presets.
* **Docs:** Write `docs/shortcuts.md`; update `docs/configuration.md`, `README.md`, and `CHANGELOG.md`.

---

## V1.x — High-ROI Differentiators & MCP Automation

### Milestone 6: Live Editing, SIMD Lanes, Syscalls, Crash Explainer & I/O Includes
*High-demand features with low marginal cost over Milestone 4's verified MI2 engine.*

* **Inline Live Editing:** Edit GPRs (`-data-evaluate-expression "$rax=..."`), click `RFLAGS` pills to toggle individual bits, edit Memory bytes (`-data-write-memory-bytes`), and **Set Next Instruction** (`-gdb-set var $pc=0xADDR` + manual state refresh).
* **Lane-Typed SIMD Panel (`XMM`/`YMM`/`ZMM`):** Fetch raw vector hex / typed lane slices directly in Go (`f32`, `f64`, `i8`/`i16`/`i32`/`i64`, `hex`) without parsing GDB's `<repeats N times>` output; support live lane edits.
* **Typed Watchpoints & Hardware Limit Awareness:** Auto-wrap untyped assembly symbols with width casts (`-break-watch [-a|-r] *(char|short|int|long*)&sym`), surfacing x86's 4 hardware debug register (`DR0–DR3`) limit clearly.
* **Syscall Catchpoints (`catch syscall`):** Annotate `syscall` stops on entry (syscall name + `rdi, rsi, rdx, r10, r8, r9`) and exit (`rax` return / `-errno`), plus "Continue until Syscall / Call".
* **Plain-Language Crash / SIGSEGV Explainer:** After `reason="signal-received"`, inspect `$_siginfo` (`si_signo`, `si_code` `SEGV_MAPERR` vs `SEGV_ACCERR`, `si_addr`), `/proc/<pid>/maps` permissions/sections, and the faulting instruction (e.g., write to non-writable `.text`, NULL deref, unaligned `movaps`).
* **Bundled Dual-Syntax I/O Helper Includes:** Original-license `io64.inc` (NASM) and `io64.s` (GAS) macros (`PRINT_DEC`, `PRINT_HEX`, `PRINT_STRING`, `GET_DEC`, `NEWLINE`) to make migrating from SASM effortless.

### Milestone 7: Execution History, Runtime ABI Verification & Editor Ergonomics
*Combines the best ideas from DeZog, CPUlator, and x64dbg on a real Linux x86-64 CPU.*

* **Stop-Snapshot Ring Buffer & "History Spot" Inlays:** Retain bounded `(pc, reg-diff, flag-diff)` snapshots in `internal/app`; render compact end-of-line history inlays (`-1, -2: rax=…`) and per-instruction **"Why Flag Changed"** explanations.
* **Executed-Line Coverage Overlay + Clear:** Track every stopped `pc`, highlight executed lines (paired with a non-color gutter tick), with one-click Clear.
* **Register-Pointer Memory Coloring:** Highlight bytes pointed to by `rsp`, `rbp`, `rsi`, `rdi` in the Memory/Hex view using theme tokens.
* **Runtime SysV x86-64 ABI Checker:** Reuse the Milestone 4 shadow call stack to snapshot callee-saved registers (`rbx`, `rbp`, `r12–r15`) and `rsp` at `call`, flagging callee-saved clobbers or 16-byte stack misalignment on `ret`.
* **x64dbg-Style Breakpoint Pipeline Dialog:** Conditional expressions, hit counts, and logging actions (`dprintf`) with live syntax validation.
* **Assembly Refactoring & Listings:** Label rename across workspace, dead/unreferenced-label warnings, column-aligning formatter, and inline machine-code bytes/lengths parsed from `nasm -l` / `as -a`.

### Milestone 8: Local MCP Server (`asm-ide --mcp`) & Headless Snapshots
*Exposes live debug and build context cleanly to external AI tools and scripts without coupling to the UI.*

* **Text-Serializable Snapshots & `--headless` Output:** Expose clean JSON and plain-text serialization of `internal/app` state snapshots (registers, stack, memory range, diagnostics, console).
* **Local MCP Server (`asm-ide --mcp`) via `github.com/modelcontextprotocol/go-sdk`:**
  * Default **read-only** tools over `internal/app` snapshots (`get_registers`, `read_memory`, `disassemble`, `get_stack`, `get_diagnostics`, `get_crash_info`, `last_changed`).
  * Execution and register/memory write tools strictly gated behind an explicit per-session opt-in toggle.

---

## V2 — Time-Travel, Microarchitecture Analysis, Classroom Workflows & Cross-Platform

### Milestone 9: Reverse Execution (`record full` → `rr`) & Deep Inspection
* **Tier 1 Reverse Stepping:** GDB `record full` + `--reverse` stepping (handling the 200k-instruction cap, GDB 12–13 `no-history` fallback, and AVX integration verification).
* **Tier 2 Deterministic Replay:** `rr replay` over GDB Remote Serial Protocol (`target extended-remote`) — simultaneously unlocking `gdbserver` and `qemu-user`.
* **Telescoping Stack & `vmmap`:** Classify stack/register pointers against `/proc/<pid>/maps` permissions and ELF symbols with 1–2 level pointer dereferencing.
* **Control/FPU Bitfield Decoders & Source Annotations:** Static bitfield views for `MXCSR` and `x87` FCW/FSW; DeZog-style source-comment annotations (`; WATCH`, `; ASSERT`, `; LOG`).

### Milestone 10: Microarchitecture Analysis, Linker Analytics & Classroom Tools
* **Static Throughput & Port Pressure:** Default **`llvm-mca`** region analyzer (Apache-2.0 subprocess, `-mcpu`, `-timeline`, `-bottleneck-analysis`), plus opt-in user-installed **`uiCA` / `OSACA`** subprocesses (AGPL-3.0, never embedded) and opt-in runtime-fetched **`uops.info`** inline latency hints (never bundled). Always tag outputs `[tool + microarchitecture]`.
* **Build / Linker Map Analyzer:** Parse `ld -Map`, `size -A`, and `nm -S` to display `.text`/`.rodata`/`.data`/`.bss` and per-symbol byte budgets.
* **Local Testcase Runner & CLI Batch Grader:** Execute ELF binaries against fixture `stdin` → diff `stdout`/exit code, plus a headless CLI batch mode for instructors dumping final registers/memory.
* **Opt-In Grounded AI "Explain":** Strictly opt-in and instructor-lockable via config/env, supporting local models (Ollama/LM Studio), grounded in live register/flag/dialect state, with mechanical mnemonic cross-checking against `x86.csv` to flag hallucinations.

### Milestone 11: Cross-Platform Backends & Compatibility Matrix
* **Cross-Platform Backends:** Windows x64 (`PE64`, `MASM` + `NASM`, `GDB`/`LLDB`) and macOS backends behind the `internal/toolchain` and `internal/debug` interfaces.
* **GDB/NASM Integration Matrix:** Verify GDB 12–18 compatibility, real `nasm -f elf64 -g -F dwarf` `%include` line tables, 4-watchpoint exhaustion handling, and `record full` with AVX instructions.
