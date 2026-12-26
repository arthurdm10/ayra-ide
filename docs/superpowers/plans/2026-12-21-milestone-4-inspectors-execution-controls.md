# Milestone 4 — Inspectors & Frameless-Safe Execution Controls Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver the complete x86-64 debugging dashboard (Disassembly, Memory/Hex with gap rendering, `$rsp`-anchored Stack with ELF symbol labels, 4-way Registers with non-color change cues, explicit `RFLAGS`, Branch Explainer, Copy-as-Text) plus frameless-safe execution controls (`Run to Cursor`, `Step Out` with shadow-call-stack gate decision, and raw GDB console).

**Architecture:** `internal/debug` extends `Engine` and `Snapshot` with pure-Go MI3 parsers for `-data-disassemble -- 2|5`, validated instruction-start `AddressBreakpoints`, partial-block `-data-read-memory-bytes`, ELF symbol resolution via stdlib `debug/elf`, a single-step shadow call stack with `Continue` invalidation, conditional-branch evaluation, `StepOut`, `RunToLocation`/`RunToAddress`, and `-interpreter-exec console`. `internal/app` adds 4-way register formatting, step-delta console logging, pure-Go memory address/register expression evaluation with automatic follow on stop, unified breakpoint management, `Ctrl+F10` / `Shift+F11` commands, and plain-text panel formatters. `internal/ui/panels` upgrades the right inspector pane (RFLAGS + Branch Explainer + Registers on top; `Stack | Memory | Disasm` sub-tabs on bottom), adds `Out` / `To Cursor` / live `Syntax` controls to the toolbar, and adds a `stdin | (gdb)` mode toggle to the Console input bar.

**Tech Stack:** Go 1.27.5 (`debug/elf`, stdlib), Gio v0.10.3 (`io/clipboard`), gvcode v0.8.2, GNU as / NASM / ld / GDB 12–18. No new third-party dependencies.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 4: Inspectors & Frameless-Safe Execution Controls" (line 110) and "Gates" (line 76). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

## Global Constraints

- `internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, and `internal/app` MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md boundary rule 1).
- Panels read every color from `th.Palette` (no hardcoded colors) and typography from the 7 typed `config.FontSection` values (`SectionMemory` for Memory/Hex, `SectionStack` for Stack, `SectionRegisters` for RFLAGS/Branch/Registers, `SectionEditor` for Disassembly, `SectionConsole` for Console, `SectionMenu` for Toolbar).
- Always use `-data-disassemble ... -- 2` and `-- 5` (never `--opcodes`/`--source`, which GDB 12.1 lacks).
- Never use `-exec-until` for Run to Cursor (`-break-insert -t` + `-exec-continue` only).
- Never accept a mid-instruction address breakpoint: validate every address against instruction starts returned by `-data-disassemble -- 2|5` before calling `-break-insert *0xADDR`.
- Every task that adds methods to `debug.Engine` MUST update both test fakes (`fakeDebugEngine` in `internal/app/app_test.go` and `stubDebugEngine` in `internal/ui/panels/shortcuts_test.go`) in the same commit so `go test -tags novulkan ./...` compiles and passes at every commit.
- Build and test with `-tags novulkan`; `go test -race -tags novulkan ./...`, `make ci`, and `make gdb-matrix` must pass with zero skipped tests.
- New keyboard commands go in `internal/app/commands.go` and `docs/shortcuts.md` (`TestShortcutsDocMatchesTable` enforces exact parity).
- Every user-visible change gets a line under `CHANGELOG.md` `[Unreleased]`; every exported identifier gets an intent-focused GoDoc comment.

## Rulings (decisions the spec leaves open)

1. **Inspector layout:** The right pane keeps **RFLAGS** + conditional **Branch Explainer** (rigid top) and **Registers** (upper resizable split, always visible while stepping), with a bottom tabbed section (`Stack | Memory | Disasm`) so all three secondary views have full height and zero truncation on a 1280×800 laptop screen. Clicking any hex address in Registers or Stack switches the bottom tab to `Memory` and jumps there.
2. **Memory default expression is `"rsp"`:** On launch and every stop, the Memory view re-evaluates its expression (`rsp` by default) and reads 128 bytes at that address, so it follows `$rsp` automatically while stepping. Entering a literal hex address (e.g. `0x401000`) stays anchored to that address and refreshes its bytes on each stop. Quick preset buttons (`RSP`, `RBP`, `RIP`) set the expression to those registers.
3. **Zebra striping uses `HeaderBg` on alternating rows (`PanelBg` / `HeaderBg`):** Reuses existing theme tokens with zero hardcoded colors and zero config schema churn. Task 5 adds the new foreground-on-`HeaderBg` pairs (`RegChanged`, `Register`, `Mnemonic`, `Label`) to `internal/config/contrast_test.go` so WCAG 2.2 compliance (≥ 4.5:1 / ≥ 7:1 HC) is enforced mechanically across all 5 built-in themes. A `Zebra` toggle button in the Registers header turns striping on/off (default on).
4. **Shadow-call-stack gate handling:** `-exec-finish` is tried first whenever `-stack-list-frames 0 1` shows a valid caller frame (non-`_start`, level 1 `Addr != 0`, `Func != "??"`, and consistent with the shadow stack when valid). When unwinding fails (e.g. frameless mid-body `push` with no CFI in GAS or NASM), Step Out falls back to the shadow call stack (`-break-insert -t *0x<ReturnAddr>` + `-exec-continue`) after verifying `[EntryRSP] == ReturnAddr`. `Continue` and `RunToCursor` invalidate the shadow stack; returning to `_start` resets it to empty & valid. When neither unwind nor shadow stack is available (or in `_start`), Step Out is disabled with a plain-language reason.
5. **MI async-abort hardening:** When GDB runs with `mi-async on`, a failing `-exec-finish` can emit `<tok>^running`, `*running`, and then `<tok>^error,msg="Command aborted."` with NO `*stopped`. `miConn` forwards unmatched `^error` records to the async queue so `runEvents` logs the error, clears `running`, and re-publishes the stop instead of wedging in `DebugRunning`.
6. **Raw GDB console input:** The Console input bar gains a compact `stdin` / `(gdb)` mode toggle button on the left of the text field. No magic prefix is needed, so literal program stdin is never ambiguously intercepted. `(gdb)` mode is active whenever a debug session is running or paused; after `^done` while paused, the engine refreshes the snapshot so mutating commands (`set $rax = 42`) reflect immediately in the inspectors.
7. **Copy panel as text:** Pure-Go formatters live in `internal/app/export.go` (directly reusable by Milestone 9 `--headless` snapshots). The UI copies via Gio's `clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))}`.

## Review Focus

1. **Mid-instruction address breakpoint refusal.** Passing an address inside a multi-byte instruction (e.g. `mov rax, 1` + 3) MUST return `debug.ErrMidInstruction` and never patch `0xCC` into the binary. Test: `TestGDBEngineRefusesMidInstructionBreakpoint` (Task 1).
2. **GDB 12–18 disassembly compatibility.** Disassembly uses `-- 2` and `-- 5` only, and survives unmapped page boundaries past `.text`. Tests: `TestParseDisasmMode2And5`, `TestGDBEngineDisassemblyAndFlavor` (Task 1) + `make gdb-matrix` (Task 8).
3. **Shadow call stack across nested GAS & NASM calls, plus `Continue` invalidation.** Stepping into nested `call`s with mid-body `push` (no CFI) steps out cleanly; `Continue` into the middle disables Step Out cleanly without wedging `miConn`. Tests: `TestGDBEngineStepOutGASAndNASM`, `TestMIConnUnmatchedErrorDoesNotWedge` (Task 2).
4. **Partial memory gaps.** Reading across an unmapped→mapped page boundary preserves exact per-byte `Valid` flags and renders `??` in the hex view. Tests: `TestParseMemoryRegionsWithGaps`, `TestGDBEngineReadMemoryRangeGaps` (Task 3), `TestFormatMemoryTextGaps` (Task 4).
5. **Unified source & disassembly breakpoints + PIE re-resolution.** Setting a source breakpoint highlights the matching disassembly instruction; address breakpoints are applied after the entry stop and cleared when the session ends. Tests: `TestGDBEngineUnifiedAndAddressBreakpoints` (Task 1), `TestControllerAddressBreakpointsClearedOnEnd` (Task 4).
6. **WCAG contrast on zebra rows.** All 5 built-in themes pass `TestBuiltinThemesMeetContrast` after adding the new inspector/zebra pairs (Task 5).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/debug/debug.go` | modify | `ErrMidInstruction`, `DisasmLine`, `StepOutMethod`, `StepOutState`, `MemoryRegion`, `BranchInfo`, `RegisterEntry.PrevValue`, `StackSlot.Symbol`, `Snapshot` & `LaunchSpec` & `Engine` additions |
| `internal/debug/mi.go` | modify | forward `=breakpoint-modified` and unmatched `^error` records to async queue; MI tuple parser helper |
| `internal/debug/disasm.go` | create | `-data-disassemble -- 2|5` parser, PC-windowed disassembly, instruction-start validator, live flavor switch |
| `internal/debug/disasm_test.go` | create | unit tests for mode 2 & mode 5 parsing, opcode decoding, alignment checks |
| `internal/debug/shadow_stack.go` | create | `shadowStack` tracker (call/ret detection from opcode bytes, `Continue` invalidation, `-stack-list-frames` parser, `computeStepOut`) |
| `internal/debug/shadow_stack_test.go` | create | unit tests for call opcode detection, push/pop/invalidation, frame-unwind gating |
| `internal/debug/memory.go` | create | multi-block `-data-read-memory-bytes` parser into `MemoryRegion` with per-byte `Valid` mask |
| `internal/debug/elfsyms.go` | create | stdlib `debug/elf` symbol table loader, PIE load-bias adjustment, `resolve(addr)` & `lookup(name)` |
| `internal/debug/branch.go` | create | pure-Go x86-64 conditional jump evaluator (`ExplainBranch`) |
| `internal/debug/branch_test.go` | create | table tests for all x86-64 conditional jumps (`je`..`jrcxz`, Intel & AT&T) |
| `internal/debug/gdb_mi.go` | modify | wire disassembly, validated address BPs, shadow stack, `StepOut`, `RunToLocation`/`RunToAddress`, `EvalConsole`, `ReadMemoryRange`, `EvalAddress`, ELF stack symbols, `PrevValue`, `Branch` |
| `internal/debug/gdb_mi_linux_test.go` | modify | live GAS & NASM integration tests for disasm, mid-insn refusal, StepOut/shadow stack, RunToCursor, EvalConsole, memory gaps, ELF stack labels |
| `internal/app/app.go` | modify | `RegisterFormat`, `StateSnapshot` fields (`RegisterFormat`, `ZebraRows`, `DisasmFlavor`, `AddressBreakpoints`, `Memory*`), `Controller` state |
| `internal/app/memory.go` | create | pure-Go `ResolveAddressExpr`, `JumpMemory`, `SetMemoryGroup`, `ToggleMemoryASCII`, auto-refresh on stop |
| `internal/app/export.go` | create | `FormatRegisterValue`, `FormatRegistersText`, `FormatStackText`, `FormatMemoryText`, `FormatDisassemblyText`, `formatStepDelta` |
| `internal/app/debug_actions.go` | modify | `StepOutDebug`, `RunToCursor`, `RunToAddress`, `SendGDBCommand`, `CycleRegisterFormat`, `ToggleInspectorZebra`, `ToggleDisassemblyFlavor`, step-delta logging, memory follow on stop |
| `internal/app/breakpoints.go` | modify | `ToggleAddressBreakpoint`, `ToggleDisasmBreakpoint`, clear address BPs on session end, map `docForFile` for RunToCursor |
| `internal/app/commands.go` | modify | `CmdStepOut` (`Shift+F11`), `CmdRunToCursor` (`Ctrl+F10`) |
| `internal/app/inspector_test.go` | create | unit tests for `RegisterFormat`, step-delta log, `ResolveAddressExpr`, memory follow, unified/address BPs, `StepOut`/`RunToCursor`, `SendGDBCommand`, Copy formatters |
| `internal/app/app_test.go` | modify | update `fakeDebugEngine` for new `debug.Engine` methods and `RegisterFormat` |
| `internal/config/contrast_test.go`, `theme.go` | modify | add inspector/zebra WCAG pairs; retune foreground tokens if any fail |
| `internal/ui/panels/inspector.go` | modify | RFLAGS explicit `FLAG=0/1`, Branch Explainer banner, 4-way Registers with `*`/`Δ` + bold + `old → new` + zebra + Copy, bottom `Stack | Memory | Disasm` tab switcher, Stack ELF symbols & clickable hex |
| `internal/ui/panels/memory.go` | create | Memory/Hex panel (`config.SectionMemory`), address/register jump bar, `RSP`/`RBP`/`RIP` presets, `1/2/4/8` grouping, ASCII toggle, `??` gaps, Copy |
| `internal/ui/panels/disasm.go` | create | Disassembly panel (`config.SectionEditor`), unified BP gutter click, RIP highlight, opcodes, Run-to-Address, Copy |
| `internal/ui/panels/toolbar.go` | modify | `Out (Shift+F11)` (disabled when unavailable), `To Cursor (Ctrl+F10)`, clickable `Syntax` flavor toggle, 4-way `View: HEX/DEC/UINT/BIN` |
| `internal/ui/panels/console.go` | modify | `stdin` / `(gdb)` input mode toggle and `SendGDBCommand` dispatch |
| `internal/ui/panels/shell.go` | modify | wire new buttons, inspector split/tabs, `CmdStepOut`, `CmdRunToCursor`, clipboard copy helper |
| `internal/ui/panels/inspector_test.go` | create | headless Gio tests for Registers, Branch banner, Stack, Memory gaps, Disasm, Copy clipboard, GDB console toggle |
| `internal/ui/panels/shortcuts_test.go`, `shell_test.go` | modify | update `stubDebugEngine`, test `Ctrl+F10` and `Shift+F11`, update `RegisterFormat` assertions |
| `docs/shortcuts.md`, `CHANGELOG.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`, `README.md` | modify | shortcuts table, changelog, close shadow-call-stack gate, mark M4 complete |

---

### Task 1: Disassembly (`-- 2`/`-- 5`), live flavor switch, validated `AddressBreakpoints`, and unified BP addresses

**Files:**
- Create: `internal/debug/disasm.go`, `internal/debug/disasm_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/mi.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Modify (stub methods to keep package tests compiling): `internal/app/app_test.go`, `internal/ui/panels/shortcuts_test.go`

**Interfaces:**
- Produces in `internal/debug/debug.go`:
  ```go
  // ErrMidInstruction is returned when an address breakpoint or RunToAddress
  // targets an address that does not begin a disassembled machine instruction.
  var ErrMidInstruction = errors.New("address is not an instruction start")

  // DisasmLine captures one disassembled machine instruction at Address.
  type DisasmLine struct {
      Address uint64
      Bytes   []byte // raw instruction bytes decoded from GDB opcodes
      Opcodes string // space-separated hex bytes (e.g. "48 31 c0")
      Func    string // enclosing ELF symbol/label name, if known
      Offset  uint64 // byte offset from Func
      Text    string // instruction text in active disassembly flavor
      File    string // source fullname when available (mode 5)
      Line    int    // 1-based source line when available (mode 5)
  }

  // Snapshot additions:
  Disasm          []DisasmLine // instruction window around RIP
  DisasmFlavor    string       // "intel" or "att"
  BreakpointAddrs []uint64     // sorted active breakpoint addresses (source + address BPs)

  // LaunchSpec addition:
  AddressBreakpoints []uint64 // optional initial address breakpoints, applied after entry stop

  // Engine additions:
  SetAddressBreakpoints(addrs []uint64) error
  SetDisassemblyFlavor(syntax string) error
  ```
- Consumes: `miConn`, `extractField`, `miQuote`.

- [ ] **Step 1: Write failing unit tests in `internal/debug/disasm_test.go`**

  Tests (all `t.Parallel()`):
  - `TestParseDisasmMode2`: feed verbatim GDB/MI3 `-data-disassemble -- 2` output (`^done,asm_insns=[{address="0x000000000040100b",func-name="_start",offset="0",opcodes="48 31 c0",inst="xor    rax,rax"},{address="0x000000000040100e",opcodes="74 00",inst="je     0x401010 <next>"}]`). Assert both `DisasmLine` entries, exact `Address`, `Bytes` (`[]byte{0x48, 0x31, 0xc0}`), `Func`, `Offset`, `Text`, and empty `File`/`Line`.
  - `TestParseDisasmMode5`: feed verbatim `-data-disassemble -- 5` output with `src_and_asm_line={line="11",file="/tmp/t.s",fullname="/tmp/t.s",line_asm_insn=[{address="0x40100b",func-name="_start",offset="0",opcodes="48 31 c0",inst="xor    rax,rax"}]}` plus a multi-instruction `line_asm_insn` and an entry with escaped quotes in `fullname`. Assert `File`, `Line`, and all instruction fields.
  - `TestMergeDisasmWindows`: merging a pre-PC window `[0x401000, 0x401005, 0x40100b]` and a from-PC window `[0x40100b, 0x40100e, 0x401012]` produces sorted, deduplicated lines with no duplicates and capped at `maxDisasmLines` (64).
  - `TestValidateInstructionStart`: given instructions `[0x401000 (7 bytes), 0x401007 (1 byte)]`, `0x401000` and `0x401007` are valid, while `0x401003` (inside `0x401000..0x401007`) and `0x401006` return `false`.

- [ ] **Step 2: Run unit tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestParseDisasm|TestMergeDisasm|TestValidateInstruction' ./internal/debug`
  Expected: FAIL (undefined types/functions).

- [ ] **Step 3: Implement `internal/debug/disasm.go`, update `mi.go`, `debug.go`, and `gdb_mi.go`**

  - In `internal/debug/mi.go`:
    - Forward `=breakpoint-modified` notify records to `c.queue` (instead of dropping all `=` records) so `runEvents` can update resolved source breakpoint addresses on PIE relocation.
    - Add a clean brace/quote-aware MI list/tuple splitter `extractMITuples(s string) []string` so nested `{...}` inside `src_and_asm_line` and `line_asm_insn=[...]` parse accurately without brittle regexes.
  - In `internal/debug/disasm.go`:
    - `parseDisasm(line string) []DisasmLine`: handles both mode 2 (`asm_insns=[{...}]`) and mode 5 (`asm_insns=[src_and_asm_line={...,line_asm_insn=[{...}]}]`).
    - `(s *gdbSession) disassembleAround(ctx context.Context, pc uint64) []DisasmLine`:
      1. Query `-data-disassemble -a 0x<pc> -- 5` (fallback `-- 2` on MIError or empty) to capture aligned instructions before `pc` within the current symbol.
      2. Query `-data-disassemble -s 0x<pc> -e 0x<pc+192> -- 5` (halving span `192 → 96 → 48 → 16` on error, falling back to `-- 2`) to capture aligned instructions at and after `pc` across assembly labels.
      3. Merge & deduplicate by `Address`, keep up to 16 instructions before `pc` and up to 48 from `pc` onward (max 64).
      4. Record every returned `DisasmLine` in `s.knownInsns[line.Address] = line` (guarded by `s.gatherMu`).
    - `(s *gdbSession) isInstructionStart(ctx context.Context, addr uint64) (bool, error)`:
      1. Fast path: check `s.knownInsns[addr]` under `s.gatherMu`.
      2. Probe `-data-disassemble -a 0x<addr> -- 2`: parse instructions; return `true` iff any line has `line.Address == addr`. If any line spans `addr` (`line.Address < addr && addr < line.Address+uint64(len(line.Bytes))`), return `false, nil`. If `-a` errors (unmapped or no symbol), return `false, nil`.
  - In `internal/debug/gdb_mi.go`:
    - Track `flavor string` ("intel" or "att"), `knownInsns map[uint64]DisasmLine`, `bpAddrs map[Breakpoint]uint64`, `addrBPNums map[uint64]string`, `pendingAddrBPs []uint64` (from `LaunchSpec.AddressBreakpoints`), and `addrBPsApplied bool`.
    - In `setBreakpoints`: record `addr` from `-break-insert` reply into `s.bpAddrs[bp]` (parse hex uint64).
    - In `runEvents`: on `=breakpoint-modified`, if `number` matches a tracked `bpNums` entry and `addr` parses to a valid hex uint64, update `s.bpAddrs[bp]`.
    - In `publishStop`: on the first stop (when `!s.addrBPsApplied && len(s.pendingAddrBPs) > 0`), apply `s.setAddressBreakpoints(ctx, s.pendingAddrBPs)` AFTER `disassembleAround` (so PIE addresses are relocated and validated against real instruction starts!), logging any error via `EventOutput`, and set `s.addrBPsApplied = true`.
    - Populate `snap.Disasm`, `snap.DisasmFlavor`, and sorted deduplicated `snap.BreakpointAddrs` (union of `bpAddrs` values and `addrBPNums` keys) inside `snapshot()`.
    - Implement `SetAddressBreakpoints(addrs []uint64) error`: validates every new address via `isInstructionStart` (returning joined error wrapping `ErrMidInstruction` for any mid-instruction address without inserting it into GDB!), inserts `-break-insert *0x<addr>` for valid new addresses, deletes removed ones via `-break-delete`.
    - Implement `SetDisassemblyFlavor(syntax string) error`: normalizes `"intel"`/`"att"`, sends `-gdb-set disassembly-flavor <flavor>`, updates `s.flavor`, and if `!s.running.Load() && !s.ended.Load()`, calls `s.publishStop(s.lastStop)` so UI gets refreshed disassembly immediately.
  - Add no-op stub methods `SetAddressBreakpoints` and `SetDisassemblyFlavor` to `fakeDebugEngine` (`internal/app/app_test.go`) and `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`).

- [ ] **Step 4: Write live GDB integration tests in `internal/debug/gdb_mi_linux_test.go`**

  - `TestGDBEngineDisassemblyAndFlavor`: start GAS program, verify `snap.Disasm` contains `snap.RIP`, has non-empty `Opcodes`/`Bytes`/`Text`/`File`/`Line`; switch flavor with `SetDisassemblyFlavor("intel")` → wait for `EventStopped`, verify `snap.DisasmFlavor == "intel"` and no `%` in `Text`; switch to `"att"` → verify `snap.DisasmFlavor == "att"` and `%` in register operands.
  - `TestGDBEngineRefusesMidInstructionBreakpoint`: build GAS program with a 7-byte `mov rax, 1` (`0x48 0xc7 0xc0 ...`); find its `Address` in `snap.Disasm` (`len(Bytes) >= 4`). Call `SetAddressBreakpoints([]uint64{addr + 3})`: assert `errors.Is(err, ErrMidInstruction)`. Verify stepping across `mov rax, 1` still produces `RAX == 1` (instruction was NOT corrupted by `0xCC`).
  - `TestGDBEngineUnifiedAndAddressBreakpoints`: set a source BP → verify its resolved address appears in `snap.BreakpointAddrs`; set a valid instruction-start address BP via `SetAddressBreakpoints` → `Continue()` stops at that exact `RIP`; verify `SetAddressBreakpoints(nil)` removes it.

- [ ] **Step 5: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/debug ./internal/app ./internal/ui/...`
  Expected: PASS, zero skips.

- [ ] **Step 6: Commit**

  ```bash
  git add internal/debug/debug.go internal/debug/mi.go internal/debug/disasm.go internal/debug/disasm_test.go internal/debug/gdb_mi.go internal/debug/gdb_mi_linux_test.go internal/app/app_test.go internal/ui/panels/shortcuts_test.go
  git commit -m "feat(debug): add MI disassembly, flavor switch, and validated address breakpoints"
  ```

---

### Task 2: Shadow-call-stack spike, `miConn` async-abort hardening, `StepOut`, `RunToLocation`/`RunToAddress`, and raw GDB `EvalConsole`

**Files:**
- Create: `internal/debug/shadow_stack.go`, `internal/debug/shadow_stack_test.go`
- Modify: `internal/debug/mi.go`, `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Modify (stubs): `internal/app/app_test.go`, `internal/ui/panels/shortcuts_test.go`
- Modify (close gate): `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`

**Interfaces:**
- Produces in `internal/debug/debug.go`:
  ```go
  // StepOutMethod identifies how StepOut will return to the caller from the
  // current stop, or why StepOut is disabled.
  type StepOutMethod uint8

  const (
      StepOutDisabled StepOutMethod = iota
      StepOutFinish                 // GDB -exec-finish (frame unwinds cleanly)
      StepOutShadow                 // shadow call stack temp breakpoint at ReturnAddr
  )

  // StepOutState reports StepOut availability and rationale for the current stop.
  type StepOutState struct {
      Method     StepOutMethod
      Reason     string // explanation when Disabled, or short label ("unwind" / "shadow stack")
      ReturnAddr uint64 // expected caller return address when enabled
  }

  // Snapshot addition:
  StepOut StepOutState

  // Engine additions:
  StepOut() error
  RunToLocation(bp Breakpoint) error
  RunToAddress(addr uint64) error
  EvalConsole(cmd string) error
  ```
- Consumes: `DisasmLine` (`Address`, `Bytes`), `isInstructionStart` (Task 1).

- [ ] **Step 1: Write failing unit tests in `internal/debug/shadow_stack_test.go`**

  Tests (all `t.Parallel()`):
  - `TestIsCallInstruction`: checks raw x86-64 opcode bytes:
    - `e8 05 00 00 00` (`call rel32`) → `true`
    - `ff d0` (`call rax`, ModRM reg=/2) → `true`
    - `ff 15 00 00 00 00` (`call [rip+0]`, ModRM reg=/2) → `true`
    - `41 ff d0` (`call r8`, REX.B prefix + `ff /2`) → `true`
    - `ff e0` (`jmp rax`, ModRM reg=/4) → `false`
    - `48 89 e5` (`mov rbp, rsp`) → `false`
    - `c3` (`ret`) → `false`
  - `TestParseStackFrames`: parses verbatim `-stack-list-frames 0 1` output for `_start` (1 frame), `framed` (2 valid frames), and `midpush` (frame 1 `addr="0x1",func="??"`).
  - `TestShadowStackPushPopAndInvalidate`:
    - Arm call at `0x401012` (len 5 → `retAddr=0x401017`), `rsp=0x7fff1000` → after `si` lands at `rsp=0x7fff0ff8` with `[rsp]==0x401017`, frame is pushed (`depth=1`).
    - Nested call pushes `depth=2`.
    - `ret` moves `rsp` above top `entryRSP` → pops top (`depth=1`).
    - `invalidate("Continue")` clears stack and sets `valid=false`.
    - Returning to outermost `_start` resets `valid=true`.
  - `TestDecideStepOut`:
    - `_start` → `StepOutDisabled`, reason mentions `_start` (even if shadow stack non-empty).
    - Valid frame 1 (`func="outer"`, `addr=0x401020`) → `StepOutFinish`.
    - Broken frame 1 (`func="??"`, `addr=0x1`) + valid shadow stack with verified `[entryRSP]==retAddr` → `StepOutShadow`, `ReturnAddr==retAddr`.
    - Broken frame 1 + shadow stack invalidated by `Continue` → `StepOutDisabled`, reason mentions `Continue`.
    - Broken frame 1 + valid shadow stack whose `[entryRSP]` was overwritten → `StepOutDisabled`, reason mentions modified return address.

- [ ] **Step 2: Run unit tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestIsCallInstruction|TestParseStackFrames|TestShadowStack|TestDecideStepOut' ./internal/debug`
  Expected: FAIL.

- [ ] **Step 3: Implement `shadow_stack.go`, `miConn` async-abort hardening, and `gdb_mi.go` methods**

  - In `internal/debug/mi.go`:
    - In `readLoop` `case '^':`: if `ch == nil && rec.Class == "error"`, enqueue `rec` onto `c.queue` and call `c.wake()` so unmatched async exec errors (like `13^running` → `*running` → `13^error,msg="Command aborted."`) are never dropped.
  - In `internal/debug/gdb_mi.go` `runEvents`:
    - Handle `case '^':` when `rec.Class == "error"`: emit `Event{Kind: EventOutput, Text: extractField(rec.Line, "msg") + "\n"}`, and if `s.running.Load() && !s.ended.Load()`, re-publish stop with `s.publishStop(s.lastStop)` so `running` clears and UI never wedges.
  - In `internal/debug/shadow_stack.go`:
    - `isCallInstruction(code []byte) bool`: skips legacy prefixes (`0x66`, `0x67`, `0x26`, `0x2e`, `0x36`, `0x3e`, `0x64`, `0x65`, `0xf0`, `0xf2`, `0xf3`) and optional REX (`0x40..0x4f`), then matches `0xE8` (call rel32) or `0xFF` with ModRM `(modrm>>3)&7 == 2` (call r/m64).
    - `shadowStack` struct with `frames []shadowFrame`, `valid bool` (starts `true`), `pending *shadowFrame`, `invalidationReason string`.
    - `armBeforeStepInto(disasm []DisasmLine, rip, rsp uint64)`, `onStop(rip, rsp uint64, readQword func(uint64) (uint64, bool), outermost bool)`, `invalidate(reason string)`.
    - `parseStackFrames(line string) []stackFrame` and `decideStepOut(frames []stackFrame, ss *shadowStack, readQword func(uint64) (uint64, bool)) StepOutState`.
  - In `internal/debug/gdb_mi.go`:
    - In `StepInstruction()`: before `runExec`, arm `s.shadow.armBeforeStepInto(...)`.
    - In `Continue()`, `RunToLocation()`, `RunToAddress()`: invalidate `s.shadow` with `"shadow stack cleared by Continue"` (or `"Run to Cursor"`).
    - In `snapshot()`: call `s.shadow.onStop(...)` using `readQword` (8-byte `-data-read-memory-bytes`), query `-stack-list-frames 0 1`, and store `snap.StepOut = decideStepOut(...)` + `s.lastStepOut = snap.StepOut`.
    - Implement `StepOut() error`:
      - Check active & stopped. Read `st := s.lastStepOut`.
      - `StepOutDisabled`: return `fmt.Errorf("step out unavailable: %s", st.Reason)`.
      - `StepOutFinish`: `return e.runExec("-exec-finish")` (do NOT invalidate shadow stack; on arrival `onStop` pops frames above `snap.RSP`).
      - `StepOutShadow`: send `-break-insert -t *0x<ReturnAddr>`, then `return e.runExec("-exec-continue")` (do NOT invalidate shadow stack because this is a controlled step-out to a verified return address!).
    - Implement `RunToLocation(bp Breakpoint) error`:
      - Check active & stopped, validate `bp.File != ""` and `bp.Line > 0`.
      - Send `-break-insert -t --source <file> --line <line>` first; on error return it without resuming.
      - Invalidate shadow stack, then `e.runExec("-exec-continue")`.
    - Implement `RunToAddress(addr uint64) error`:
      - Check active & stopped. Validate `isInstructionStart(ctx, addr)` — if false return `fmt.Errorf("0x%x: %w", addr, ErrMidInstruction)`.
      - Send `-break-insert -t *0x<addr>`; invalidate shadow stack; `e.runExec("-exec-continue")`.
    - Implement `EvalConsole(cmd string) error`:
      - Check active (`ErrNotActive` when idle/ended).
      - Reject empty/whitespace or control characters (`\x00`, `\r`, `\n`).
      - Send `-interpreter-exec console <miQuote(cmd)>`.
      - If `!s.running.Load() && !s.ended.Load()`, refresh state via `s.publishStop(s.lastStop)`.
  - Add stub methods (`StepOut`, `RunToLocation`, `RunToAddress`, `EvalConsole`) to `fakeDebugEngine` and `stubDebugEngine`.

- [ ] **Step 4: Write live GAS + NASM integration tests in `internal/debug/gdb_mi_linux_test.go`**

  - `TestGDBEngineStepOutGASAndNASM` (two subtests: `"GAS"` and `"NASM"`):
    - Program has `_start` → `call outer` → `call midpush` (where `midpush` does `mov rax, 1; push rax; nop; pop rax; ret` with NO CFI) and `call framed` (`push rbp; mov rbp, rsp; nop; pop rbp; ret`).
    - At `_start`: assert `snap.StepOut.Method == StepOutDisabled`.
    - Single-step (`si`) into `outer`, then into `midpush`, past `push rax` onto `nop`:
      - Assert `snap.StepOut.Method == StepOutShadow` (or `StepOutFinish` if GDB unwound it), call `StepOut()`, assert stop lands back in `outer` right after `call midpush`!
      - Call `StepOut()` again, assert stop lands back in `_start` right after `call outer`!
    - Set breakpoint inside `midpush` at `nop` (after `push rax`), restart, `Continue()` to `nop`:
      - Assert `snap.StepOut.Method == StepOutDisabled` (shadow stack cleared by Continue, no CFI) and `StepOut()` returns an error without wedging the session (follow-up `StepInstruction()` still succeeds!).
    - Set breakpoint inside `framed` at `nop`, `Continue()` there:
      - Assert `snap.StepOut.Method == StepOutFinish`, `StepOut()` returns to `_start` cleanly!
  - `TestGDBEngineRunToLocationAndAddress`:
    - At `_start`, call `RunToLocation` for a line later in `_start` → stops at that exact line (and temp BP is deleted automatically).
    - Call `RunToAddress` with a mid-instruction address → returns `ErrMidInstruction` and target stays stopped.
    - Call `RunToAddress` with a valid instruction address → stops at that exact `RIP`.
  - `TestGDBEngineEvalConsole`:
    - While stopped, call `EvalConsole("info registers rax")` → `EventOutput` contains `"rax"`.
    - Call `EvalConsole("set $rax = 0x1234")` → refreshed `EventStopped` has `RAX == 0x1234`.
    - Reject newline injection (`EvalConsole("p 1\np 2")` returns error).

- [ ] **Step 5: Run tests AND `make gdb-matrix` to decide and close the Shadow-Call-Stack Gate**

  Run: `go test -race -tags novulkan ./internal/debug ./internal/app ./internal/ui/...`
  Run: `make gdb-matrix`
  Expected: All GDB 12.1–18.1 containers PASS with zero skips (including `TestGDBEngineStepOutGASAndNASM`).

- [ ] **Step 6: Record the closed gate in `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` and commit**

  Strike through `Shadow-call-stack spike` in the Gates table (line 76) with the recorded verdict: closed 2026-12-21, verified on GDB 12–18 across GAS and NASM nested calls with mid-body `push` (no CFI); `-exec-finish` is primary when unwinding succeeds, shadow call stack handles single-stepped frameless callees, `Continue` invalidates the shadow stack cleanly and falls back to disabled-with-reason.

  ```bash
  git add internal/debug/mi.go internal/debug/debug.go internal/debug/shadow_stack.go internal/debug/shadow_stack_test.go internal/debug/gdb_mi.go internal/debug/gdb_mi_linux_test.go internal/app/app_test.go internal/ui/panels/shortcuts_test.go docs/superpowers/specs/2026-12-20-roadmap-milestones.md
  git commit -m "feat(debug): add shadow call stack, StepOut, RunToCursor, and EvalConsole"
  ```

---

### Task 3: Partial-gap `ReadMemoryRange`, ELF stack symbol labels, `PrevValue`, and Branch Explainer

**Files:**
- Create: `internal/debug/memory.go`, `internal/debug/elfsyms.go`, `internal/debug/branch.go`, `internal/debug/branch_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Modify (stubs): `internal/app/app_test.go`, `internal/ui/panels/shortcuts_test.go`

**Interfaces:**
- Produces in `internal/debug/debug.go`:
  ```go
  // MemoryRegion holds a contiguous address read with per-byte validity so
  // unreadable holes between mapped pages render explicitly.
  type MemoryRegion struct {
      Address uint64
      Data    []byte // length == requested byte count
      Valid   []bool // Valid[i] is true iff Address+i was readable
  }

  // BranchInfo describes a conditional jump at RIP and whether it will be taken
  // under the current RFLAGS / RCX state.
  type BranchInfo struct {
      Mnemonic  string // lowercase mnemonic (e.g. "jne", "jge")
      Target    string // operand text from disassembly
      Condition string // architectural predicate (e.g. "ZF == 0", "SF == OF")
      FlagState string // current flag/register values (e.g. "ZF=1", "SF=0, OF=0")
      Taken     bool
  }

  // RegisterEntry addition:
  PrevValue uint64 // previous stop's value when Changed is true

  // StackSlot addition:
  Symbol string // nearest ELF symbol (e.g. "_start+0x12" or "helper"), "" if none

  // Snapshot addition:
  Branch *BranchInfo // non-nil when stopped on a conditional jump

  // Engine additions:
  ReadMemoryRange(addr uint64, length int) (MemoryRegion, error)
  EvalAddress(expr string) (uint64, error)
  ```

- [ ] **Step 1: Write failing unit tests in `internal/debug/branch_test.go` (plus memory & ELF symbol tests)**

  - `TestExplainBranch`: table test covering every x86-64 conditional jump (`je`/`jz`, `jne`/`jnz`, `jc`/`jb`/`jnae`, `jnc`/`jae`/`jnb`, `ja`/`jnbe`, `jbe`/`jna`, `jg`/`jnle`, `jge`/`jnl`, `jl`/`jnge`, `jle`/`jng`, `jo`, `jno`, `js`, `jns`, `jp`/`jpe`, `jnp`/`jpo`, `jcxz`, `jecxz`, `jrcxz`), both taken and not-taken cases, Intel and AT&T operand formats, plus non-conditional instructions (`jmp`, `call`, `mov`, `ret`) returning `ok=false`.
  - `TestParseMemoryRegionsWithGaps`:
    - Single full block → all `Valid[i] == true`.
    - Partial block with `offset="0x10"` (verbatim GDB output from reading `0x3ffff0` for 32 bytes across ELF header at `0x400000`) → `Valid[0..15] == false`, `Valid[16..31] == true`, `Data[16:20] == "\x7fELF"`.
    - Two disjoint blocks with a gap in the middle → middle `Valid` slice is `false`.
  - `TestELFSymbolResolve`: resolves exact symbol (`"helper"`), offset within symbol (`"_start+0x5"`), PIE bias shift, ignores out-of-range addresses (e.g. small integer `1` or stack pointer `0x7fff...`), and `lookup("counter")` finds data symbols.

- [ ] **Step 2: Run unit tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestExplainBranch|TestParseMemoryRegions|TestELFSymbol' ./internal/debug`
  Expected: FAIL.

- [ ] **Step 3: Implement `memory.go`, `elfsyms.go`, `branch.go`, and wire into `gdb_mi.go`**

  - `internal/debug/memory.go`:
    - `parseMemoryRegion(line string, base uint64, length int) (MemoryRegion, error)`: uses `extractMITuples` on `memory=[...]`, parses `offset` (hex uint64) and `contents` (hex bytes), fills `Data` and `Valid` bounded to `[0, length)`.
    - In `gdb_mi.go`: `ReadMemoryRange(addr uint64, length int) (MemoryRegion, error)` validates `[1, 4096]`, runs `-data-read-memory-bytes 0x<addr> <length>`. If GDB returns `*MIError` indicating unreadable memory (`Unable to read memory` or `Cannot access memory`), returns an all-invalid `MemoryRegion` with `nil` error so the Memory view displays `??` cleanly. Keep `ReadMemory` returning `reg.Data` (erroring if no bytes were readable, preserving existing `ReadMemory` test expectations).
  - `internal/debug/elfsyms.go`:
    - `loadELFSymbols(binPath string) *elfSymbols`: opens ELF with `elf.Open`, collects `elf.Sym` from `Symbols()` + `DynamicSymbols()` (skipping `SHN_UNDEF`, `STT_FILE`, empty names), records `ET_DYN` flag, `Entry`, and `PT_LOAD` virtual ranges (`[Vaddr, Vaddr+Memsz)`).
    - `applyBias(runtimeEntry uint64)`: for `ET_DYN` (PIE), sets `bias = runtimeEntry - entry`.
    - `resolve(addr uint64) string`: checks `addr` lies in a loaded segment (adjusted by `bias`), binary-searches sorted symbols; formats `"name"` if offset == 0 or `"name+0x%x"` if offset within `sym.Size` (or `< 4096` when `sym.Size == 0`).
    - `lookup(name string) (uint64, bool)`: returns `sym.Value + bias` for symbol name.
  - `internal/debug/branch.go`:
    - `ExplainBranch(instText string, flags []FlagEntry, regs []RegisterEntry) (*BranchInfo, bool)`: splits first whitespace token as mnemonic, remainder as target; evaluates exact architectural flag/RCX condition.
  - In `internal/debug/gdb_mi.go`:
    - Load `s.syms = loadELFSymbols(spec.BinaryPath)` in `Start` (non-fatal if nil). On first stop, if `s.syms != nil && s.syms.isPIE`, apply bias from `snap.RIP` (when `!spec.StopAtMain`) or `-data-evaluate-expression "(unsigned long)&_start"`.
    - In `snapshot()`:
      - Set `PrevValue: s.prevRegs[name]` on each `RegisterEntry` when `s.hasPrev`.
      - Increase `stackPreviewSize` to `128` (16 qwords at `$rsp`) and set `Symbol: s.syms.resolve(val)` on each `StackSlot`.
      - Find the `DisasmLine` matching `snap.RIP` and compute `snap.Branch, _ = ExplainBranch(line.Text, snap.Flags, snap.Registers)`.
    - Implement `EvalAddress(expr string) (uint64, error)`: rejects control chars, checks `s.syms.lookup(expr)` first, otherwise queries `-data-evaluate-expression` with `(unsigned long)(<expr>)` and parses hex/decimal result.
  - Add stub methods (`ReadMemoryRange`, `EvalAddress`) to `fakeDebugEngine` and `stubDebugEngine`.

- [ ] **Step 4: Write live GDB integration tests in `internal/debug/gdb_mi_linux_test.go`**

  - `TestGDBEngineReadMemoryRangeGaps`: start GAS program, find ELF load base `0x400000` (from `elf.Open`), call `ReadMemoryRange(base-16, 32)` → assert first 16 bytes `Valid == false`, next 16 bytes `Valid == true` starting with `\x7fELF`. Also call `ReadMemoryRange(0x0, 16)` → returns `nil` error with all `Valid == false`.
  - `TestGDBEngineStackELFSymbolsAndBranchExplainer`: build GAS program with `cmp rax, 0; je target; ... call helper`:
    - At `je target` with `ZF=1`: assert `snap.Branch != nil`, `Mnemonic == "je"`, `Taken == true`, `FlagState == "ZF=1"`.
    - After stepping into `helper`: assert `snap.Stack[0].Symbol` starts with `"_start+"` (the return address on `$rsp` is labeled with its ELF symbol!) and `RegisterEntry.PrevValue` on `RSP` equals the pre-`call` RSP.

- [ ] **Step 5: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/debug ./internal/app ./internal/ui/...`
  Expected: PASS, zero skips.

- [ ] **Step 6: Commit**

  ```bash
  git add internal/debug/debug.go internal/debug/memory.go internal/debug/elfsyms.go internal/debug/branch.go internal/debug/branch_test.go internal/debug/gdb_mi.go internal/debug/gdb_mi_linux_test.go internal/app/app_test.go internal/ui/panels/shortcuts_test.go
  git commit -m "feat(debug): add partial memory reads, ELF stack symbols, PrevValue, and branch explainer"
  ```

---

### Task 4: Controller state, memory expression/follow, Copy formatters, commands, and execution actions

**Files:**
- Create: `internal/app/memory.go`, `internal/app/export.go`, `internal/app/inspector_test.go`
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go`, `internal/app/breakpoints.go`, `internal/app/commands.go`, `internal/app/app_test.go`
- Modify: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Produces in `internal/app`:
  ```go
  // RegisterFormat selects how general-purpose register values are formatted.
  type RegisterFormat uint8
  const (
      RegFmtHex  RegisterFormat = iota // 0x000000000000000F
      RegFmtDec                        // signed int64
      RegFmtUint                       // unsigned uint64
      RegFmtBin                        // 64-bit grouped binary
  )
  func (f RegisterFormat) String() string // "HEX", "DEC", "UINT", "BIN"

  // Command additions in commands.go:
  CmdStepOut     CommandID = "debug.stepOut"     // "Step Out", "Shift+F11"
  CmdRunToCursor CommandID = "debug.runToCursor" // "Run to Cursor", "Ctrl+F10"

  // StateSnapshot additions (replaces ShowDecimal):
  RegisterFormat     RegisterFormat
  ZebraRows          bool
  DisasmFlavor       string // "intel" or "att" (active override or session flavor)
  AddressBreakpoints []uint64
  MemoryExpr         string             // default "rsp" (follows RSP on every stop)
  MemoryRegion       debug.MemoryRegion // latest bytes + per-byte Valid mask
  MemoryGroup        int                // 1, 2, 4, or 8 bytes per group
  MemoryASCII        bool               // show ASCII column
  MemoryError        string             // non-empty when MemoryExpr failed to resolve

  // Controller methods:
  func (c *Controller) CycleRegisterFormat()
  func (c *Controller) SetRegisterFormat(f RegisterFormat)
  func (c *Controller) ToggleInspectorZebra()
  func (c *Controller) ToggleDisassemblyFlavor()
  func (c *Controller) StepOutDebug()
  func (c *Controller) RunToCursor(docID string, line0 int)
  func (c *Controller) RunToAddress(addr uint64)
  func (c *Controller) ToggleAddressBreakpoint(addr uint64)
  func (c *Controller) ToggleDisasmBreakpoint(line debug.DisasmLine)
  func (c *Controller) SendGDBCommand(cmd string) error
  func (c *Controller) JumpMemory(expr string)
  func (c *Controller) SetMemoryGroup(n int)
  func (c *Controller) ToggleMemoryASCII()

  // Pure-Go formatters (export.go — reusable by M9 --headless):
  func FormatRegisterValue(v uint64, fmtMode RegisterFormat) string
  func FormatRegistersText(snap debug.Snapshot, fmtMode RegisterFormat) string
  func FormatStackText(snap debug.Snapshot) string
  func FormatMemoryText(mem debug.MemoryRegion, group int, showASCII bool) string
  func FormatDisassemblyText(lines []debug.DisasmLine, rip uint64, bpAddrs []uint64) string
  func ResolveAddressExpr(expr string, snap debug.Snapshot) (uint64, bool, error)
  ```

- [ ] **Step 1: Write failing tests in `internal/app/inspector_test.go`**

  - `TestRegisterFormatCycleAndFormatting`: cycles `HEX → DEC → UINT → BIN → HEX`; checks `FormatRegisterValue(0xffffffffffffffff, ...)` gives `"0xFFFFFFFFFFFFFFFF"`, `"-1"`, `"18446744073709551615"`, and 64-bit grouped binary.
  - `TestStepDeltaLogAppendedOnStop`: deliver initial `"entry"` stop (no `[step]` line logged), then a second stop where `RAX` changed `0 → 5` and `ZF` flipped `false → true`; verify Console logs contain `[step] 0x...  RAX: 0x0→0x5  ZF: 0→1`.
  - `TestResolveAddressExpr`: tests `"rsp"`, `"$RSP"`, `"rsp+16"`, `"rbp-0x20"`, `"0x401000"`, `"invalid???"` (returns `needsEngine=true` for symbol lookup like `"counter"`, error for bad operator).
  - `TestMemoryFollowsRSPOnEveryStop`: default `MemoryExpr == "rsp"`; fake engine `ReadMemoryRange` records requested address; on stop 1 (`RSP=0x7fff1000`) memory reads `0x7fff1000`; on stop 2 (`RSP=0x7fff0ff8`) memory automatically re-reads `0x7fff0ff8`. After `JumpMemory("0x402000")`, stop 3 re-reads `0x402000`.
  - `TestControllerAddressBreakpointsClearedOnEnd`: `ToggleAddressBreakpoint(0x40100b)` adds it and calls `SetAddressBreakpoints`; if engine returns `ErrMidInstruction`, address is NOT kept in `c.addrBPs` and error is logged; on `EventExited` or `StopDebug()`, `AddressBreakpoints` becomes empty.
  - `TestToggleDisasmBreakpointUnified`: `ToggleDisasmBreakpoint` on a `DisasmLine` whose `File`/`Line` maps to `main.s:4` toggles the source breakpoint on `main.s:4`; on a `DisasmLine` with no source file it toggles an address breakpoint.
  - `TestStepOutDisabledLogsReason`: when `snap.StepOut.Method == StepOutDisabled`, `StepOutDebug()` does NOT call `dbg.StepOut()` and logs `[debug] step out unavailable: ...`. When `StepOutFinish`, it calls `dbg.StepOut()`.
  - `TestRunToCursorMapsDirtyAndIncludePaths`: `RunToCursor("main.s", 4)` maps to `debugBuiltPath:5` and calls `dbg.RunToLocation`.
  - `TestSendGDBCommand`: idle returns `debug.ErrNotActive`; while paused echoes `(gdb) info reg` to Console and calls `dbg.EvalConsole("info reg")`.
  - `TestCopyPanelFormatters`: checks `FormatRegistersText` (includes RFLAGS `ZF=1`, Branch explainer, `*` and `<- old` on changed reg), `FormatStackText` (includes `<_start+0x5>`), `FormatMemoryText` (1/2/4/8 grouping, ASCII on/off, `??` for `Valid[i]==false`), and `FormatDisassemblyText` (`●`/`▶` markers).

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestRegisterFormat|TestStepDelta|TestResolveAddress|TestMemoryFollows|TestControllerAddress|TestToggleDisasm|TestStepOut|TestRunToCursor|TestSendGDB|TestCopyPanel' ./internal/app`
  Expected: FAIL.

- [ ] **Step 3: Implement `memory.go`, `export.go`, and update `app.go`, `debug_actions.go`, `breakpoints.go`, `commands.go`, `docs/shortcuts.md`**

  - `internal/app/app.go`: replace `showDecimal bool` with `regFormat RegisterFormat`, add `zebraRows: true`, `memExpr: "rsp"`, `memGroup: 1`, `memASCII: true`, `addrBPs map[uint64]struct{}`, `disasmFlavor string`, `memRegion debug.MemoryRegion`, `memErr string`. Clone slices cleanly in `Snapshot()` and `cloneDebugSnapshot()` (including `Disasm`, `BreakpointAddrs`, `Branch`, `MemoryRegion`).
  - `internal/app/memory.go`:
    - `ResolveAddressExpr(expr string, snap debug.Snapshot) (addr uint64, needsEngine bool, err error)`: parses optional `$reg` + optional `+/- offset` (hex or dec) or literal address; returns `needsEngine=true` for bare identifier symbols (`counter`, `_start`, `&msg`) so `refreshMemory` calls `dbg.EvalAddress(expr)`.
    - `refreshMemory(gen uint64)`: resolves `memExpr` against `c.debugSnap` (falling back to `dbg.EvalAddress`), calls `dbg.ReadMemoryRange(addr, 128)`, updates `c.memRegion` / `c.memErr` if `gen` still matches, calls `notify()`.
    - `JumpMemory(expr string)`, `SetMemoryGroup(n int)` (accepts only 1, 2, 4, 8), `ToggleMemoryASCII()`.
  - `internal/app/export.go`: pure-Go deterministic plain-text formatters + `formatStepDelta(snap debug.Snapshot) string`.
  - `internal/app/debug_actions.go`:
    - On `EventStopped` in `consumeDebugEvents`:
      - If `snap.StopReason != "entry"`, append `formatStepDelta(snap)` to Console logs.
      - Trigger `c.wg.Go(func() { c.refreshMemory(gen) })` so Memory automatically follows `rsp` (or refreshes the active address) on every stop!
    - On `endDebugLocked` and `stopDebugLocked`: clear `c.addrBPs`, `c.memRegion`, `c.memErr`.
    - Implement `CycleRegisterFormat`, `SetRegisterFormat`, `ToggleInspectorZebra`, `ToggleDisassemblyFlavor` (flips between `"intel"`/`"att"` and calls `dbg.SetDisassemblyFlavor` asynchronously if a debug session is active), `StepOutDebug`, `RunToCursor`, `RunToAddress`, `SendGDBCommand`.
  - `internal/app/breakpoints.go`: implement `ToggleAddressBreakpoint` (rolls back `c.addrBPs[addr]` if `dbg.SetAddressBreakpoints` returns an error such as `ErrMidInstruction`, logging the reason) and `ToggleDisasmBreakpoint`.
  - `internal/app/commands.go` & `docs/shortcuts.md`: add `CmdStepOut` (`Shift+F11`) and `CmdRunToCursor` (`Ctrl+F10`).
  - Update existing `ShowDecimal` / `ToggleRegisterDecimal` callers in `internal/app/app_test.go`, `internal/ui/panels/inspector.go`, `toolbar.go`, `shell.go`, `shell_test.go` so the whole workspace compiles cleanly at this commit!

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./...`
  Expected: PASS (including `TestShortcutsDocMatchesTable`).

- [ ] **Step 5: Commit**

  ```bash
  git add internal/app/ internal/ui/panels/ docs/shortcuts.md
  git commit -m "feat(app): add 4-way registers, memory follow, step-out/run-to-cursor, GDB console, and copy formatters"
  ```

---

### Task 5: WCAG zebra contrast tests & UI Registers, explicit RFLAGS, Branch Explainer, and Copy button

**Files:**
- Modify: `internal/config/contrast_test.go`, `internal/config/theme.go` (only if any added pair fails)
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/toolbar.go`, `internal/ui/panels/shell.go`
- Create: `internal/ui/panels/inspector_test.go`

**Interfaces:**
- Consumes: `snap.RegisterFormat`, `snap.ZebraRows`, `snap.Debug.Branch`, `snap.Debug.Registers` (with `PrevValue`), `snap.Debug.Flags`, `app.FormatRegisterValue`, `app.FormatRegistersText`, `ctrl.CycleRegisterFormat`, `ctrl.ToggleInspectorZebra`.
- Produces: `Shell.copyText(gtx layout.Context, label, text string)` helper (writes `clipboard.WriteCmd{Type: "application/text", ...}` and logs `[copy] copied <label> to clipboard`).

- [ ] **Step 1: Add inspector/zebra WCAG pairs to `internal/config/contrast_test.go` and run**

  Add to `TestBuiltinThemesMeetContrast` (all at `textMin`: 4.5 regular, 7.0 high-contrast):
  - `RegChanged on HeaderBg`
  - `Register on PanelBg`, `Register on HeaderBg`
  - `Mnemonic on PanelBg`, `Mnemonic on HeaderBg`
  - `Label on PanelBg`, `Label on HeaderBg`

  Run: `go test -tags novulkan -run TestBuiltinThemesMeetContrast ./internal/config`
  If any pair fails on any built-in theme, retune only the failing foreground token in `internal/config/theme.go` by the smallest step toward white (dark) or black (light) until all 5 themes pass (update any pinned hex in `theme_test.go`/`resolver_test.go` if touched).

- [ ] **Step 2: Write failing UI tests in `internal/ui/panels/inspector_test.go`**

  - `TestInspectorRendersFlagsBranchRegistersAndCopiesText`:
    - Seed `fakeDebugEngine` stop with `RAX` changed `0x0 → 0x42`, `ZF=1` (changed), `Branch: &BranchInfo{Mnemonic: "je", Target: "0x401020", Condition: "ZF == 1", FlagState: "ZF=1", Taken: true}`.
    - Render frames across all 4 `RegisterFormat` modes (`HEX`, `DEC`, `UINT`, `BIN`) and both `ZebraRows=true/false` on all 5 built-in themes without panic.
    - Click the Registers `Copy` button → verify Gio router emits a `clipboard.WriteCmd` (or log contains `[copy] copied registers`) containing `ZF=1`, `RAX`, `0x0000000000000042`, and `BRANCH`.
  - `TestRegisterClickJumpsMemory`: clicking a register value row calls `ctrl.JumpMemory("0x...")` and switches the bottom inspector tab to Memory.

- [ ] **Step 3: Implement RFLAGS, Branch Explainer, and upgraded Registers in `internal/ui/panels/inspector.go`**

  - **RFLAGS strip (`layoutFlagsStrip`):**
    - Render each pill with explicit text: `fmt.Sprintf("%s=%d", f.Name, bit)` (e.g. `ZF=1`, `CF=0`), prefixed with `*` when `f.Changed` (e.g. `*ZF=1`) so color is never the sole cue.
    - Wrap cleanly (or use horizontal flex with compact inset) using `config.SectionRegisters`.
  - **Branch Explainer banner (`layoutBranchBanner`):**
    - Rendered directly below RFLAGS when `snap.Debug.Branch != nil`.
    - Displays `BRANCH` pill, `b.Mnemonic + " " + b.Target`, `[b.Condition | b.FlagState]`, and an explicit `TAKEN` (in `p.Success`) or `NOT TAKEN` (in `p.Warning`) pill.
  - **Registers header & table (`layoutRegisters`):**
    - Header controls: `REGISTERS`, format button (`HEX` / `DEC` / `UINT` / `BIN` — also kept in sync with toolbar `View:` button), `Zebra` toggle button, and `Copy` button.
    - Each row uses `PanelBg` (even) / `HeaderBg` (odd) when `snap.ZebraRows` is true.
    - Columns:
      1. Change marker (`*` / `IconDelta` in `p.RegChanged` when changed, empty spacer otherwise)
      2. Register name (`font.Bold`, `p.Register`)
      3. Current value (`font.Bold` + `p.RegChanged` when changed; `font.Normal` + `p.Text` otherwise), clickable to jump Memory to `0x<Value>`!
      4. When `r.Changed`: retained previous value `← <FormatRegisterValue(r.PrevValue, fmtMode)>` in `p.TextMuted` (on a compact second line in `BIN` mode so 64-bit binary never clips).
  - Add `Shell.copyText(gtx, label, text)` using `gioui.org/io/clipboard.WriteCmd`.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/config ./internal/ui/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/config/ internal/ui/panels/
  git commit -m "feat(ui): upgrade RFLAGS, Branch Explainer, 4-way Registers with zebra & copy"
  ```

---

### Task 6: UI Inspector sub-tabs — Stack (ELF symbols + clickable hex), Memory/Hex (`SectionMemory`), and Disassembly

**Files:**
- Create: `internal/ui/panels/memory.go`, `internal/ui/panels/disasm.go`
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/toolbar.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/inspector_test.go`

**Interfaces:**
- Consumes: `snap.Debug.Stack` (with `Symbol`), `snap.MemoryExpr`, `snap.MemoryRegion`, `snap.MemoryGroup`, `snap.MemoryASCII`, `snap.MemoryError`, `snap.Debug.Disasm`, `snap.Debug.BreakpointAddrs`, `snap.DisasmFlavor`, `app.FormatStackText`, `app.FormatMemoryText`, `app.FormatDisassemblyText`, `ctrl.JumpMemory`, `ctrl.SetMemoryGroup`, `ctrl.ToggleMemoryASCII`, `ctrl.ToggleDisasmBreakpoint`, `ctrl.RunToAddress`, `ctrl.ToggleDisassemblyFlavor`.
- Produces: `inspectorTab` (`inspectorTabStack`, `inspectorTabMemory`, `inspectorTabDisasm`) on `Shell`, plus resizable `inspectorSplit` (`Axis: layout.Vertical`, `Ratio: 0.52`).

- [ ] **Step 1: Write failing UI tests in `internal/ui/panels/inspector_test.go`**

  - `TestInspectorSubTabsSwitchAndRender`: switch between `Stack`, `Memory`, and `Disasm` tabs; verify each renders cleanly on 1280×800 and 900×650 without panic across themes.
  - `TestMemoryPanelExpressionGroupASCIIAndGaps`:
    - Seed `MemoryRegion` with 16 invalid + 16 valid bytes.
    - Exercise `1`, `2`, `4`, `8` group buttons, `ASCII` toggle, `RSP`/`RBP`/`RIP` quick buttons, submitting `"rsi+8"` in the address field, and clicking `Copy`.
  - `TestDisasmPanelBreakpointToggleAndFlavorSync`:
    - Seed `Disasm` lines (one mapped to `main.s:3`, one unmapped at `0x7fff1234`).
    - Clicking the gutter on line 0 toggles source BP on `main.s:3`; clicking line 1 calls `ToggleAddressBreakpoint(0x7fff1234)`.
    - Clicking toolbar `Syntax:` button calls `ToggleDisassemblyFlavor()`.
    - Clicking `Copy` copies formatted disassembly.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestInspectorSubTabs|TestMemoryPanel|TestDisasmPanel' ./internal/ui/panels`
  Expected: FAIL.

- [ ] **Step 3: Implement `memory.go`, `disasm.go`, and update `inspector.go`, `toolbar.go`, `shell.go`**

  - **Bottom Inspector Tab Bar (`internal/ui/panels/inspector.go`):**
    - Replace fixed `0.62`/`0.38` flex with `s.inspectorSplit` (`Vertical`, `Ratio: 0.52`, `MinRatio: 0.25`, `MaxRatio: 0.78`).
    - Bottom header displays three compact tab buttons (`Stack`, `Memory`, `Disasm`) on the left and a `Copy` button on the right.
  - **Stack tab (`layoutStack` in `inspector.go`):**
    - Uses `config.SectionStack`, zebra striping when `snap.ZebraRows`, shows `[rsp+0x00]`, clickable hex `0x0000000000401017` (clicking jumps Memory to that address and switches to `Memory` tab!), and `<_start+0x12>` ELF symbol label in `p.Label` when `slot.Symbol != ""`.
  - **Memory / Hex tab (`internal/ui/panels/memory.go`):**
    - Uses `config.SectionMemory` exclusively!
    - Controls row: address/register `TextField` (Enter submits `ctrl.JumpMemory(text)`), quick buttons `RSP`, `RBP`, `RIP`, group selector buttons `1B`/`2B`/`4B`/`8B`, and `ASCII` toggle button.
    - Shows `snap.MemoryError` in `p.Danger` when expression failed.
    - Responsive row width: 8 bytes/row when panel width < 560dp, 16 bytes/row when ≥ 560dp.
    - Renders address column (muted), grouped hex cells (`??` / `????` / `????????` / `????????????????` in `p.TextMuted` for unreadable bytes; `p.Text` for readable bytes), and optional ASCII column (`·` for non-printable, `?` for unreadable).
    - Clicking any address row copies or re-centers; `Copy` button copies `app.FormatMemoryText(...)`.
  - **Disassembly tab (`internal/ui/panels/disasm.go`):**
    - Uses `config.SectionEditor`!
    - Header sub-strip shows active flavor (`Intel` / `AT&T` toggle synced with toolbar) and instruction count.
    - Each row renders:
      - Clickable BP gutter (`●` in `p.BreakpointDot` when `line.Address` is in `snap.Debug.BreakpointAddrs`) → `ctrl.ToggleDisasmBreakpoint(line)`
      - Active PC marker (`▶` in `p.Warning` + `ActiveRIPBg` highlight) when `line.Address == snap.Debug.RIP`
      - Clickable hex address (in `p.LineNum`) → jumps Memory view to `line.Address`
      - Raw opcodes (in `p.TextMuted`)
      - Instruction text (in `p.Text`, bold on RIP)
      - Compact `→` (Run to Address) action button on hover/focus or click when paused → `ctrl.RunToAddress(line.Address)`.
    - Auto-scrolls to keep the `RIP` instruction in view when `RIP` changes.
  - **Toolbar (`internal/ui/panels/toolbar.go`):**
    - Turn the `Syntax: Intel` / `Syntax: AT&T` pill into a clickable `CompactButton` (`&s.btnSyntax`) that calls `ctrl.ToggleDisassemblyFlavor()`.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./internal/ui/...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/ui/panels/
  git commit -m "feat(ui): add Stack ELF labels, Memory/Hex inspector, and Disassembly view"
  ```

---

### Task 7: UI Execution controls (`Ctrl+F10` Run to Cursor, `Shift+F11` Step Out) & raw GDB Console toggle

**Files:**
- Modify: `internal/ui/panels/toolbar.go`, `internal/ui/panels/console.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`, `internal/ui/panels/inspector_test.go`

**Interfaces:**
- Consumes: `app.CmdStepOut`, `app.CmdRunToCursor`, `ctrl.StepOutDebug`, `ctrl.RunToCursor`, `ctrl.SendGDBCommand`, `snap.Debug.StepOut`.
- Produces: `Shell.btnStepOut`, `Shell.btnRunToCursor`, `Shell.btnConsoleMode`, `Shell.gdbConsoleMode bool`.

- [ ] **Step 1: Write failing tests in `internal/ui/panels/shortcuts_test.go` and `inspector_test.go`**

  - In `shortcuts_test.go`:
    - Extend `TestDebugShortcutsFireWithEditorFocused` (or add `TestStepOutAndRunToCursorShortcuts`):
      - While paused with `StepOut.Method == StepOutFinish`, pressing `Shift+F11` calls `dbg.StepOut()`.
      - While paused with `StepOut.Method == StepOutDisabled`, pressing `Shift+F11` logs `step out unavailable` and does NOT call `dbg.StepOut()`.
      - Placing caret on line 3 and pressing `Ctrl+F10` calls `dbg.RunToLocation` for line 4 (`line0 + 1`).
  - In `inspector_test.go`:
    - `TestConsoleGDBModeToggleSendsEvalConsole`: click mode toggle to switch to `(gdb)` mode while debug session is paused, enter `"info registers"` + submit → calls `dbg.EvalConsole("info registers")` and logs `(gdb) info registers`. While idle, `(gdb)` mode input is disabled.

- [ ] **Step 2: Run tests and verify they fail**

  Run: `go test -tags novulkan -run 'TestStepOutAndRunToCursor|TestConsoleGDBMode' ./internal/ui/panels`
  Expected: FAIL.

- [ ] **Step 3: Implement Toolbar controls, Shell dispatch, and Console `stdin` / `(gdb)` toggle**

  - `internal/ui/panels/shell.go`:
    - In `dispatch`:
      - `case app.CmdStepOut:` → `s.ctrl.StepOutDebug()`
      - `case app.CmdRunToCursor:` → `line, _ := s.editor.CaretPos(); s.ctrl.RunToCursor(s.loadedTabID, line)`
    - In `handleClicks`: wire `btnStepOut`, `btnRunToCursor`, `btnConsoleMode` (toggles `s.gdbConsoleMode`).
  - `internal/ui/panels/toolbar.go`:
    - In `layoutDebugControls` when `state == app.DebugStopped`:
      - Add `Out (Shift+F11)` button (`&s.btnStepOut`): when `stepOut.Method == debug.StepOutDisabled`, render with `p.TextMuted` (clicking still logs the plain-language explanation from `stepOut.Reason` so keyboard/mouse users always learn *why* Step Out is disabled!).
      - Add `To Cursor (Ctrl+F10)` button (`&s.btnRunToCursor`, `p.Accent`).
  - `internal/ui/panels/console.go`:
    - In `layoutConsoleInput`:
      - Add a compact toggle button on the left of `s.consoleInput`: label `"stdin"` (when `!s.gdbConsoleMode`) or `"(gdb)"` (when `s.gdbConsoleMode`, highlighted with `p.Accent`).
      - When `s.gdbConsoleMode`:
        - Enabled iff `snap.DebugState == app.DebugStopped || snap.DebugState == app.DebugRunning`.
        - Hint: `"(gdb) command — Enter sends"` (or `"Start Debug to run GDB commands"` when idle).
        - On `widget.SubmitEvent`: call `s.ctrl.SendGDBCommand(text)` and clear input.
      - When `!s.gdbConsoleMode`: unchanged `stdin` behavior (`SendConsoleInput` / `SendConsoleEOF`).
    - Color `[step]` console lines distinctly with `p.Accent` and `(gdb) ` echoes with `p.Directive`.

- [ ] **Step 4: Run tests and verify pass**

  Run: `go test -race -tags novulkan ./...`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add internal/ui/panels/
  git commit -m "feat(ui): wire Run to Cursor, Step Out controls, and raw GDB console mode"
  ```

---

### Task 8: Full verification (`make ci`, `make gdb-matrix`), GUI exit check, docs, and Milestone 4 close-out

**Files:**
- Modify: `CHANGELOG.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`, `README.md` (only if feature list needs updating)

- [ ] **Step 1: Run full automated verification**

  Run: `make ci`
  Expected: exit 0, zero `--- SKIP`, `golangci-lint` clean, `go test -race` clean.

  Run: `make gdb-matrix`
  Expected: exit 0 across GDB 12.1–18.1 with zero skips.

- [ ] **Step 2: Run the Milestone 4 keyboard-only GUI exit check**

  Using a fresh `make build` (and headless/Wayland capture into scratchpad):
  1. Open a GAS program with nested `call`s (including a conditional jump and a mid-body `push` callee with no CFI). Press `F5` to start debugging.
  2. Verify RFLAGS pills show explicit `FLAG=0/1`, Registers support `HEX`/`DEC`/`UINT`/`BIN` with `*` + bold + `old → new` and zebra striping, and Console logs a `[step]` delta line on each `F11`.
  3. Stop on a conditional jump: verify Branch Explainer shows tested flags and `TAKEN` / `NOT TAKEN`.
  4. Switch bottom inspector tab to **Memory**: verify it follows `rsp` as `F11` executes `call`/`push`; test `1/2/4/8` grouping, ASCII toggle, and jumping to `0x0` (renders `??` gaps).
  5. Switch to **Stack**: verify ELF symbol label `<_start+0x...>` on the return address slot; click a hex address to jump Memory.
  6. Switch to **Disasm**: verify unified breakpoint marker, toggle Intel/AT&T syntax live, verify `Ctrl+F10` Run to Cursor and `Shift+F11` Step Out (both enabled inside callees and disabled with explanation in `_start`).
  7. Toggle Console input to `(gdb)` and run `info registers rax`; verify output appears.
  8. Click `Copy` on Registers, Stack, Memory, and Disasm.
  9. Repeat nested `call` stepping + Step Out on a NASM program.

- [ ] **Step 3: Update CHANGELOG, roadmap, architecture spec, and commit**

  - `CHANGELOG.md` (`[Unreleased]` → `Added` / `Changed`): concise bullets for Disassembly view + validated address breakpoints, Memory/Hex inspector with gap rendering, `$rsp` Stack ELF symbols, 4-way Registers + explicit RFLAGS + zebra + step-delta log, Branch Explainer, Run to Cursor (`Ctrl+F10`), Step Out (`Shift+F11`) with shadow call stack, raw GDB console, and Copy panel as text.
  - `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`: mark Milestone 4 complete with date (and confirm shadow-call-stack gate is closed).
  - `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`: add Milestone 4 completion line under Section 5.

  ```bash
  git add CHANGELOG.md docs/ README.md
  git commit -m "docs: Milestone 4 complete"
  ```
