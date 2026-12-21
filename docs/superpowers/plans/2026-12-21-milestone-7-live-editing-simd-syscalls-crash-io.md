# Milestone 7 — Live Editing, SIMD Lanes, Syscalls, Crash Explainer & I/O Includes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver live register/flag/memory/PC editing, lane-typed SIMD (`XMM`/`YMM`/`ZMM`) inspection and edits, typed hardware watchpoints with explicit 4-register limit reporting, syscall catchpoints with "Continue until Syscall / Call", a plain-language crash explainer (`$_siginfo` + `/proc/<pid>/maps`), and bundled dual-syntax I/O includes (`io64.inc` / `io64.s`).

**Architecture:** `internal/debug` stays pure Go and stdlib-only (zero UI or `internal/lang` imports), extending `debug.Engine` and `GDBEngine` with live write, SIMD, watchpoint, syscall, continue-until, and crash-diagnosis capabilities. `internal/toolchain` embeds original-license `io64.inc` and `io64.s` via `//go:embed` and materializes them into a trailing `-I` directory during `buildELF64`. `internal/app` coordinates async mutations, enriches syscall stops via `lang.LookupSyscall`, tracks watchpoints and SIMD display mode, and registers palette commands. `internal/ui/panels` adds inline edit editors, clickable `RFLAGS` toggles, Set Next Instruction, SIMD and Watchpoints inspector tabs, and Crash/Syscall banners styled strictly from `ResolvedTheme`.

**Tech Stack:** Go 1.27.5, Gio v0.10.3, gvcode v0.8.2, GNU GDB 12–18 (MI3), GNU `as` + `ld`, NASM 2.16+.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 7: Live Editing, SIMD Lanes, Syscalls, Crash Explainer & I/O Includes" (lines 153–160), "Gates" (hardware watchpoint row, line 79), and "Research Constraints" (GDB/MI, lines 40–53). Architecture: `docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md`.

---

## Global Constraints

- Headless core (`internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty`, `internal/app`) MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md rule 1).
- `internal/debug` stays stdlib-only — do NOT import `internal/lang`. `internal/app` enriches `debug.SyscallEvent` using `lang.LookupSyscall`.
- Every new method on `debug.Engine` MUST also be implemented on the two test doubles: `fakeDebugEngine` (`internal/app/app_test.go`) and `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`).
- No hardcoded colors or fonts in UI panels: read colors from `ResolvedTheme.Palette` and typography from the 7 typed `config.FontSection`s. Maintain non-color cues (glyphs, bold weight, explicit text) alongside color highlights.
- Every new user action gets a `CommandID` in `internal/app/commands.go`, a handler in `Shell.dispatch`, and a matching row in `docs/shortcuts.md` (`TestShortcutsDocMatchesTable` and `TestEveryCommandHasHandler` enforce parity).
- Subprocess arguments go directly to `exec.CommandContext` (never `sh -c`). Validate/sanitize all user expressions passed into GDB/MI3 commands (reject NUL, CR, LF, and shell/MI injection characters; quote with `miQuote`).
- Build and test with `-tags novulkan`. `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`, zero `--- SKIP`) must pass after every task. Modern Go 1.27 idioms (`use-modern-go`).
- Record each user-visible change under `CHANGELOG.md` `[Unreleased]` in the task that introduces it. Write concise intent-focused GoDoc on every exported type, interface, and function.

---

## Empirically Verified Rulings (probed on GNU GDB 18.1, x86-64 Linux)

1. **Live writes & Set Next Instruction:**
   - **GPR write:** `-data-evaluate-expression "$<reg>=0x<hex>"`. Whitelist only `rax`–`r15` and `eflags` (case-insensitive, strip optional leading `$`). Reject `rip` / `pc` in `WriteRegister` so instruction-pointer edits always go through `SetNextInstruction`.
   - **Flag toggle:** allow only the 7 architectural flags in `flagDefs` (`CF=0`, `PF=2`, `AF=4`, `ZF=6`, `SF=7`, `DF=10`, `OF=11`). Read current `eflags` from `s.prevFlag` (fallback: query `$eflags`), toggle `eflags ^ (1 << bit)`, write via `-data-evaluate-expression "$eflags=0x<hex>"`, then re-publish stop with `preserveDelta = false` so the changed flag highlights.
   - **Memory byte write:** `-data-write-memory-bytes 0x<addr> "<lowercase-hex>"`. Accept 1..64 bytes per write; reject empty or >64 bytes, running target (`ErrRunning`), or inactive session (`ErrNotActive`). Re-publish stop (or trigger `refreshMemory`) after success.
   - **Set Next Instruction:** validate `s.isInstructionStart(ctx, addr)` (refuse mid-instruction addresses with `ErrMidInstruction`), run `-gdb-set var $pc=0x<hex>`, invalidate the shadow call stack (`s.shadow.invalidate("shadow stack cleared by Set Next Instruction")`), and re-publish stop with `preserveDelta = false`. Never use `-exec-jump` (it resumes execution).

2. **SIMD register discovery & raw hex parsing (no `<repeats N times>`):**
   - Add `-gdb-set print repeats 0` to `startupCommands` (note: treat as optional in `optionalStartup` if an older GDB rejects it).
   - Refresh `s.regNames` once on the first stop (after `starti`), because before `starti` GDB 18.1 reports only `xmm0..xmm15`; after `starti`, target XML exposes `ymm0h..15h`, `xmm16..31`, `ymm16h..31h`, `zmm0h..31h`, and `ymm0..31`/`zmm0..31`.
   - Query vector pieces in a single MI call: `-data-list-register-values --skip-unavailable r <nums...>` for `xmm0..31`, `ymm0h..31h`, `zmm0h..31h`.
   - Verified GDB 18.1 wire formats:
     - `xmmN`: `{..., uint128 = 0x100f0e0d0c0b0a090807060504030201}` (32 hex digits, big-endian integer -> reverse into 16 little-endian bytes).
     - `ymmNh`: `0x00000000000000000000000055667788` (32 hex digits -> upper 16 little-endian bytes of `YMM`).
     - `zmmNh`: `0x...` (64 hex digits -> upper 32 little-endian bytes of `ZMM`).
     None of these fields emit `<repeats N times>`.
   - Assemble each `SIMDRegister` width from what GDB actually returned: `16` bytes (`XMM`, always when present), `32` bytes (`YMM`, when `ymmNh` present), or `64` bytes (`ZMM`, when `zmmNh` present).
   - Decode lanes purely in Go (`internal/debug/simd.go`): `f32`, `f64`, `i8`, `i16`, `i32`, `i64`, `hex`.
   - Write lanes via `-data-evaluate-expression`: convert `f32`/`f64` via `math.Float32bits` / `math.Float64bits` and write integer bit patterns to avoid locale/rounding drift:
     - `xmmN` (16B): `$xmm<N>.v<count>_int<bits>[<lane>]=0x<hex>` (e.g. `$xmm0.v4_int32[0]=0x3f800000` for `1.0f`)
     - `ymmN` (32B): `$ymm<N>.v<count>_int<bits>[<lane>]=0x<hex>`
     - `zmmN` (64B): `$zmm<N>.v<count>_int<bits>[<lane>]=0x<hex>`
     Verified on GDB 18.1 (`^done,value="287454020"` for `$xmm0.v4_int32[0]=0x11223344`, `^done,value="1432778632"` for `$ymm0.v8_int32[4]=0x55667788`). Re-publish stop after write.

3. **Hardware watchpoint limit (closes M7 gate):**
   - Verified empirically on x86-64 Linux with GDB 18.1: x86-64 provides **4** hardware debug registers (`DR0`–`DR3`), each covering 1, 2, 4, or 8 bytes. GDB accepts `-break-watch *(long*)&v4` (`^done,wpt={number="5",exp="*(long*)&v4"}`) and only fails on **resume** (`-exec-continue`) with:
     ```
     &"Warning:\n"
     &"Could not insert hardware watchpoint 5.\n"
     &"Could not insert hardware breakpoints:\n"
     &"You may have requested too many hardware breakpoints/watchpoints.\n"
     ^error,msg="Command aborted."
     ```
   - Auto-wrapping (`internal/debug/watchpoint.go`):
     - `Width` must be `1`, `2`, `4`, or `8` (mapped to `unsigned char`, `unsigned short`, `unsigned int`, `unsigned long`).
     - Reject empty expressions, control chars (`\x00`, `\r`, `\n`), quotes, semicolons, and backticks.
     - Already-cast expressions starting with `*(` pass through after sanitization; hex addresses (`0x...`) and `$reg` expressions wrap as `*(unsigned <type>*)(<expr>)`; bare symbol identifiers (`sym`, `buf+4`) wrap as `*(unsigned <type>*)&(<expr>)`.
     - Map `WatchWrite` → `-break-watch`, `WatchRead` → `-break-watch -r`, `WatchAccess` → `-break-watch -a`.
   - Limit enforcement: define sentinel `ErrWatchpointLimit`. Proactively refuse inserting a 5th active watchpoint (`len(s.watchpoints) >= maxHardwareWatchpoints`, where `maxHardwareWatchpoints = 4`) with `ErrWatchpointLimit` wrapping `"hardware watchpoint limit reached (4/4 x86-64 debug registers in use); remove a watchpoint before adding another"`. Also track `&` log stream warnings matching `"could not insert hardware watchpoint"` / `"too many hardware breakpoints/watchpoints"` on `s` so if DR0–DR3 are exhausted via the raw GDB console, `"Command aborted."` surfaces as a clear hardware-limit message in Console.
   - Real GDB integration test `TestGDBEngineWatchpointLimitAndTrigger` closes the M7 gate in `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`.

4. **Syscall catchpoints & Continue until Syscall / Call:**
   - Persistent catchpoint: `SetSyscallCatch(enabled bool) error` runs `-interpreter-exec console "catch syscall"` (there is no MI command for syscall catchpoints), captures the catchpoint `number` from `=breakpoint-created` (or fallback `rec.Line`), and removes it with `-break-delete <num>` on disable.
   - Stop parsing: GDB emits `*stopped,reason="syscall-entry",disp="keep",bkptno="6",syscall-number="39",syscall-name="getpid",...` and `reason="syscall-return",...` (verified on GDB 18.1). Populate `Snapshot.Syscall = &SyscallEvent{Phase, Number, Name, Args: [6]uint64{rdi, rsi, rdx, r10, r8, r9}, RetVal: int64(rax), Errno: linuxErrnoName(rax)}`. In `internal/app`, fill `Name` (if empty) and `ArgNames` from `lang.LookupSyscall(num)` and log `[syscall]` lines to Console.
   - `ContinueUntilSyscall() error`: if persistent catch is inactive, run `-interpreter-exec console "tcatch syscall"`, then `-exec-continue` (deleting the temp catchpoint on failure).
   - `ContinueUntilCall() error`: disassemble current function via `-data-disassemble -a 0x<rip> -- 2` (fallback: `s.lastDisasm`), collect instruction starts where the lowercase mnemonic is `call` or `callq` and `addr != rip` (cap 32), insert `-break-insert -t *0x<addr>` for each (tracking GDB numbers in `s.tempCallBPs`), invalidate shadow stack, and run `-exec-continue`. Delete any remaining `s.tempCallBPs` on the next stop (or on error). Return a clear error (`"no call instruction in current function"`) when none are found.

5. **Plain-language crash explainer:**
   - Record inferior PID from `=thread-group-started,id="i1",pid="<N>"` in `runEvents` (fallback: query `-list-thread-groups` once on entry stop if PID is 0).
   - Parse `/proc/<pid>/maps` in `internal/debug/maps_linux.go` (`ProcMap{Start, End uint64, Perms, Path string}`); provide `internal/debug/maps_other.go` stub returning `nil, nil`.
   - On fatal signals (`SIGSEGV`, `SIGFPE`, `SIGILL`, `SIGBUS`, `SIGABRT`), query `$_siginfo.si_code` and `(unsigned long)$_siginfo._sifields._sigfault.si_addr` (verified on GDB 18.1: `si_code=1`, `si_addr=0` on null dereference), read `/proc/<pid>/maps`, look up the instruction at `snap.RIP`, and build `Snapshot.Crash = ExplainCrash(...)`.
   - Pure-Go `ExplainCrash` covers:
     - `SIGSEGV`: `SEGV_MAPERR` (1) → null-pointer dereference (`addr < 4096`), near-stack-bottom overflow hint (within 1 MiB below `[stack]` start), or unmapped address; `SEGV_ACCERR` (2) → permission fault naming the mapping's `Perms` and `Path` (e.g., write to read-only `r--p`, execute in non-executable `rw-p`).
     - `SIGFPE`: `FPE_INTDIV` (1) integer division by zero; `FPE_INTOVF` (2) signed overflow.
     - `SIGILL`: illegal/undefined instruction (calling out `ud2` explicitly when matched).
     - `SIGBUS`: misaligned or inaccessible backing store.
     - `SIGABRT`: process aborted.

6. **Bundled dual-syntax I/O includes (`io64.inc` & `io64.s`):**
   - Original-license (MIT-style / repo-owned), self-contained, zero-libc Linux x86-64 I/O macros in `internal/toolchain/io64/io64.inc` (NASM) and `internal/toolchain/io64/io64.s` (GAS, Intel syntax `.intel_syntax noprefix` matching ASM-IDE's `gas-start` template).
   - Macros in both files: `PRINT_DEC reg`, `PRINT_HEX reg`, `PRINT_STRING label`, `GET_DEC reg`, `NEWLINE`.
   - Emit helper routines once per assembly unit using include guards (`%ifndef _ASMIDE_IO64_INC` / `.ifndef _ASMIDE_IO64_IMPL`) in `.text` (saving/restoring caller sections via `section .text` / `__SECT__` in NASM and `.pushsection .text` / `.popsection` in GAS). Helpers preserve all GPRs (except `GET_DEC`'s destination register) and `RFLAGS` (`pushfq`/`popfq`).
   - Materialize embedded files into `filepath.Join(workDir, "_asmide_inc")` inside `buildELF64`, appending that directory **last** to `resolveIncludeDirs` so user workspace files always shadow bundled includes and `BuildResult.Cleanup()` deletes them automatically.
   - Expose `toolchain.BundledInclude(name string) (string, bool)` and `toolchain.BundledIncludeNames() []string`.

---

## Review Focus

1. **Post-`starti` register-name refresh for `YMM`/`ZMM`.** Reading `regNames` only before `starti` misses `ymm0h..31h`, `xmm16..31`, and `zmm0h..31h` on AVX2/AVX-512 hosts. → `TestGDBEngineSIMDReadAndEdit` (Task 2).
2. **Delayed hardware watchpoint failure on resume.** GDB accepts a 5th `-break-watch` with `^done` and aborts only on `-exec-continue`. Both the proactive 4-register guard AND the `&` warning translator must work. → `TestGDBEngineWatchpointLimitAndTrigger` (Task 3).
3. **`SetNextInstruction` safety.** Mid-instruction targets must return `ErrMidInstruction` without moving `$pc`, and valid jumps must invalidate the shadow call stack so `StepOut` never relies on a stale return address. → `TestGDBEngineLiveEditsAndSetNextInsn` (Task 1).
4. **Temp `call` breakpoint cleanup.** Any `ContinueUntilCall` temp breakpoints left unhit when the target stops on another breakpoint, signal, or error must be deleted so they never silently fire on a later `Continue`. → `TestGDBEngineContinueUntilCall` (Task 4).
5. **`io64` register/flag preservation and syntax.** `PRINT_DEC`/`PRINT_HEX`/`PRINT_STRING`/`NEWLINE` must leave all GPRs and `RFLAGS` intact across both NASM (`%include "io64.inc"`) and GAS (`.include "io64.s"`), and `GET_DEC` must parse signed negative and positive 64-bit integers from stdin. → `TestBundledIO64NASMAndGAS` (Task 6).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/debug/debug.go` | modify | `ErrWatchpointLimit`, `SIMDRegister`, `WatchKind`, `WatchpointSpec`, `Watchpoint`, `SyscallEvent`, `CrashInfo`, `Snapshot` fields, new `Engine` methods |
| `internal/debug/gdb_mi.go` | modify | live writes, `SetNextInstruction`, post-`starti` `regNames` refresh, SIMD query/write, watchpoints + DR0–DR3 limit, `SetSyscallCatch`, `ContinueUntilSyscall`, `ContinueUntilCall`, inferior PID + crash info |
| `internal/debug/simd.go`, `simd_test.go` (new) | create | raw hex parsing (no `<repeats>`), `f32`/`f64`/`i8`–`i64`/`hex` lane decode & encode |
| `internal/debug/watchpoint.go`, `watchpoint_test.go` (new) | create | expression sanitization, width-cast auto-wrapping, `maxHardwareWatchpoints = 4`, GDB abort matcher |
| `internal/debug/syscall.go`, `syscall_test.go` (new) | create | `linuxErrnoName`, syscall stop parsing, call-instruction address extraction |
| `internal/debug/maps_linux.go`, `maps_other.go` (new) | create | `/proc/<pid>/maps` parser (Linux) and non-Linux stub |
| `internal/debug/crash.go`, `crash_test.go` (new) | create | pure-Go `ExplainCrash` for `SIGSEGV`/`SIGFPE`/`SIGILL`/`SIGBUS`/`SIGABRT` |
| `internal/debug/edit_test.go` (new) | create | unit tests for GPR whitelist, flag-bit validation, hex-write formatting |
| `internal/debug/gdb_mi_linux_test.go` | modify | real GDB integration tests for Tasks 1–5 + M7 watchpoint gate |
| `internal/toolchain/io64/io64.inc`, `io64.s` (new) | create | original-license dual-syntax Linux x86-64 I/O macro libraries |
| `internal/toolchain/io64.go`, `io64_linux_test.go` (new) | create | `//go:embed` loader, temp dir materialization, NASM/GAS build+run tests |
| `internal/toolchain/gas_linux.go`, `toolchain.go` | modify | materialize bundled includes into `workDir/_asmide_inc` as trailing `-I` |
| `internal/app/app.go`, `debug_actions.go`, `memory.go`, `commands.go`, `export.go` | modify | controller state/actions for live edits, SIMD mode/copy, syscall catch/enrichment, crash state, commands |
| `internal/app/watchpoints.go` (new) | create | `AddWatchpoint`, `RemoveWatchpoint`, `ClearWatchpoints`, watchpoint state sync |
| `internal/app/app_test.go` | modify | stub new `Engine` methods on `fakeDebugEngine`, unit tests for Tasks 1–5 |
| `internal/ui/panels/inspector.go`, `memory.go`, `disasm.go`, `toolbar.go`, `shell.go` | modify | inline GPR edit, clickable `RFLAGS` pills, inline memory byte edit, Disasm Set-Next-Insn button, SIMD & Watch tabs, Syscall & Crash banners, toolbar buttons |
| `internal/ui/panels/simd.go`, `simd_test.go` (new) | create | lane-typed `XMM`/`YMM`/`ZMM` panel with live lane editing |
| `internal/ui/panels/watchpoints.go`, `watchpoints_test.go` (new) | create | watchpoints panel showing `N/4` hardware DR usage, add/remove controls |
| `internal/ui/panels/live_edit_test.go`, `syscall_test.go`, `crash_test.go` (new) | create | panel tests for live editing, syscall banner/buttons, crash banner |
| `internal/ui/panels/shortcuts_test.go` | modify | stub new `Engine` methods on `stubDebugEngine` |
| `docs/shortcuts.md`, `docs/configuration.md`, `README.md`, `CHANGELOG.md`, roadmap spec | modify | document new commands, bundled `io64` includes, close watchpoint gate & M7 |

---

### Task 1: Live Editing — GPRs, Clickable RFLAGS, Memory Bytes & Set Next Instruction

**Files:**
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Create: `internal/debug/edit_test.go`
- Modify: `internal/app/debug_actions.go`, `internal/app/memory.go`, `internal/app/commands.go`, `internal/app/app_test.go`
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/memory.go`, `internal/ui/panels/disasm.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Create: `internal/ui/panels/live_edit_test.go`
- Docs: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- `debug.Engine` additions:
  - `WriteRegister(name string, value uint64) error` (GPRs `rax..r15`, `eflags`; rejects `rip`/`pc` and unknown names)
  - `ToggleFlag(name string) error` (`CF`, `PF`, `AF`, `ZF`, `SF`, `DF`, `OF`)
  - `WriteMemory(addr uint64, data []byte) error` (`1 <= len(data) <= 64`)
  - `SetNextInstruction(addr uint64) error` (validates `isInstructionStart`, sets `$pc`, invalidates shadow stack, re-publishes stop)
- `app.Controller` additions:
  - `WriteRegister(name string, value uint64)`
  - `ToggleFlag(name string)`
  - `WriteMemoryBytes(addr uint64, data []byte)`
  - `SetNextInstruction(addr uint64)`
  - `ParseUintValue(s string) (uint64, error)` (accepts `0x` hex, decimal, or signed decimal for inline edits)
  - `ParseHexBytes(s string) ([]byte, error)` (accepts `"de ad be ef"` or `"deadbeef"`, 1..64 bytes)
- `app.CommandID` additions (palette-only, `Key: ""`):
  - `CmdSetNextInstruction` (`"debug.setNextInstruction"`, `"Set Next Instruction"`) — acts on selected/target address if provided or logs hint; disasm row button `↦` calls `ctrl.SetNextInstruction(addr)`.

- [ ] **Step 1: Write failing unit tests** in `internal/debug/edit_test.go`:
  - `TestValidateWritableRegister`: accepts `rax`..`r15`, `$rax`, `RAX`, `eflags`; rejects `rip`, `$pc`, `cs`, `""`, `"rax;quit"`, `"rax\n"`.
  - `TestFlagBitByName`: returns correct bit for all 7 flags in `flagDefs`; rejects `"IF"`, `""`.
  - `TestFormatWriteMemoryBytes`: formats `[]byte{0xde, 0xad, 0x01}` as `"-data-write-memory-bytes 0x402000 \"dead01\""`; rejects empty slice and 65-byte slice.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'Test(ValidateWritableRegister|FlagBitByName|FormatWriteMemoryBytes)'`. Expected: FAIL (undefined helpers).
- [ ] **Step 3: Implement `debug` helpers, `Engine` methods, and `GDBEngine` methods.**
  - Update `fakeDebugEngine` (`internal/app/app_test.go`) and `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`).
  - Re-publish stop via `s.publishStop(last, false)` after `WriteRegister`, `ToggleFlag`, and `SetNextInstruction` so UI shows updated values and `*` change markers immediately.
  - Note: in `SetNextInstruction`, refuse `ErrMidInstruction` before modifying `$pc`, and call `s.shadow.invalidate("shadow stack cleared by Set Next Instruction")`.
- [ ] **Step 4: Write and run real GDB integration test** `TestGDBEngineLiveEditsAndSetNextInsn` in `internal/debug/gdb_mi_linux_test.go`:
  - Assemble a GAS `_start` program that loads `rdi = 1`, checks `jz skip`, sets `rdi = 2`, writes a byte from `.data` buffer into `rdi`, and exits with `rdi`.
  - Verify `WriteRegister("rdi", 42)` updates `snap.Registers`; `ToggleFlag("ZF")` flips `ZF` in `snap.Flags`; `WriteMemory(bufAddr, []byte{0x33})` updates memory read back via `ReadMemory`; `SetNextInstruction(entryAddr+1)` returns `ErrMidInstruction`; `SetNextInstruction(exitLabelAddr)` jumps `$pc` and exits with code `0x33`.
  - Run: `go test -tags novulkan -v ./internal/debug -run TestGDBEngineLiveEditsAndSetNextInsn`. Expected: PASS.
- [ ] **Step 5: Implement `app` methods + tests** in `internal/app/debug_actions.go`, `internal/app/memory.go`, `internal/app/app_test.go`:
  - `TestParseUintValueAndHexBytes`: covers hex, signed/unsigned dec, spaced/compact hex bytes, odd-length and >64-byte rejections.
  - `TestControllerLiveEditsDispatch`: verifies `WriteRegister`, `ToggleFlag`, `WriteMemoryBytes`, and `SetNextInstruction` invoke engine methods while `DebugStopped` and log errors cleanly when rejected or outside `DebugStopped`.
  - Run: `go test -race -tags novulkan ./internal/app`. Expected: PASS.
- [ ] **Step 6: Implement UI controls + panel tests**:
  - `internal/ui/panels/inspector.go`:
    - Clickable `RFLAGS` pills toggle the bit via `s.ctrl.ToggleFlag(f.Name)` when `snap.DebugState == app.DebugStopped` (with focus ring on keyboard focus).
    - Inline register edit button (`✎` or clicking edit icon on a register row) opens a single-line `components.TextField` prefilled with the current hex value; `Enter` commits via `s.ctrl.WriteRegister`, `Escape` cancels without editing. Keep value click jumping Memory inspector to that address.
  - `internal/ui/panels/memory.go`:
    - Compact inline write bar (`Addr` + `Hex bytes` + `Write` button) below the grouping row when stopped; `Enter`/`Write` parses hex bytes and calls `s.ctrl.WriteMemoryBytes`.
  - `internal/ui/panels/disasm.go`:
    - Add a `Set PC` button (`↦`) per row while `DebugStopped`, calling `s.ctrl.SetNextInstruction(dl.Address)`.
  - Create `internal/ui/panels/live_edit_test.go` testing flag pill click, inline register edit submit/cancel, memory write submit, and disasm Set PC click.
  - Update `docs/shortcuts.md` and `CHANGELOG.md`.
- [ ] **Step 7: Run** `make ci`. Expected: PASS with zero skips.
- [ ] **Step 8: Commit** `feat(debug,app,ui): live register, flag, memory and PC editing`.

---

### Task 2: Lane-Typed SIMD Panel (`XMM`/`YMM`/`ZMM`) & Live Lane Edits

**Files:**
- Create: `internal/debug/simd.go`, `internal/debug/simd_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go`, `internal/app/export.go`, `internal/app/commands.go`, `internal/app/app_test.go`
- Create: `internal/ui/panels/simd.go`, `internal/ui/panels/simd_test.go`
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Docs: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- `internal/debug/debug.go`:
  - `type SIMDRegister struct { Name string; Width int /* 16, 32, 64 */; Bytes []byte; Changed bool }`
  - `Snapshot.SIMD []SIMDRegister`
  - `Engine.WriteSIMDLane(reg string, format string, lane int, value string) error` (`format` in `"f32"|"f64"|"i8"|"i16"|"i32"|"i64"|"hex"`)
- `internal/debug/simd.go`:
  - `type SIMDFormat string` (`SIMDFmtF32`, `SIMDFmtF64`, `SIMDFmtI8`, `SIMDFmtI16`, `SIMDFmtI32`, `SIMDFmtI64`, `SIMDFmtHex`)
  - `DecodeSIMDLanes(data []byte, format SIMDFormat) []string`
  - `EncodeSIMDLaneExpr(reg string, width int, format SIMDFormat, lane int, raw string) (string, error)` (returns e.g. `$xmm0.v4_int32[0]=0x3f800000`)
  - `parseSIMDHexBytes(val string, wantBytes int) ([]byte, bool)` (extracts `uint128 = 0x...` for `xmmN` or bare `0x...` for `ymmNh`/`zmmNh`, converts big-endian hex integer to little-endian `wantBytes`)
- `app.CommandID` additions (palette-only):
  - `CmdFocusSIMD` (`"focus.simd"`, `"Focus SIMD"`)
  - `CmdCycleSIMDFormat` (`"simd.cycleFormat"`, `"Cycle SIMD Lane Format"`)
  - `CmdCopySIMD` (`"simd.copy"`, `"Copy SIMD Registers as Text"`)

- [ ] **Step 1: Write failing unit tests** in `internal/debug/simd_test.go`:
  - `TestParseSIMDHexBytes`: parses real GDB 18.1 `xmm0` (`uint128 = 0x...`), `ymm0h`, and `zmm0h` strings into exact little-endian byte slices; rejects `<repeats>` or truncated hex.
  - `TestDecodeSIMDLanes`: verifies `f32` (`1.0`, `-2.5`), `f64`, `i8`, `i16`, `i32`, `i64`, and `hex` across 16-byte and 32-byte vectors.
  - `TestEncodeSIMDLaneExpr`: verifies IEEE-754 `f32` `"1.0"` -> `$xmm0.v4_int32[0]=0x3f800000`, `ymm0` lane 4 `i32` `0x55667788`, out-of-range lane rejection, and invalid register name rejection.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'Test(ParseSIMDHexBytes|DecodeSIMDLanes|EncodeSIMDLaneExpr)'`. Expected: FAIL.
- [ ] **Step 3: Implement `simd.go` and GDB/MI3 SIMD discovery/read/write.**
  - Add `-gdb-set print repeats 0` to `startupCommands` (mark optional in `optionalStartup`).
  - Add `regNamesRefreshed bool` on `gdbSession`; on the first `snapshot` call (after `starti`), re-run `-data-list-register-names` and update `s.regNames` and `s.simdIndex`.
  - Assemble `xmmN` (16B) + optional `ymmNh` (16B) + optional `zmmNh` (32B) in one `-data-list-register-values --skip-unavailable r ...` request; track `s.prevSIMD` to set `Changed`.
  - Implement `WriteSIMDLane` using `EncodeSIMDLaneExpr`, `-data-evaluate-expression`, and `s.publishStop(last, false)`.
  - Stub `WriteSIMDLane` in `fakeDebugEngine` and `stubDebugEngine`.
- [ ] **Step 4: Run real GDB integration test** `TestGDBEngineSIMDReadAndEdit`:
  - Assemble a program loading known bytes (`0x3f800000` = `1.0f`, etc.) into `xmm0`, step past `movdqu`, verify `snap.SIMD` contains `XMM0` with decoded `f32` lane 0 = `1`.
  - Call `WriteSIMDLane("XMM0", "f32", 0, "2.5")`, verify updated `EventStopped` snapshot reports lane 0 = `2.5` and `Changed: true`.
  - Run: `go test -tags novulkan -v ./internal/debug -run TestGDBEngineSIMDReadAndEdit`. Expected: PASS.
- [ ] **Step 5: Implement `app` state, formatting & commands**:
  - Add `SIMDFormat debug.SIMDFormat` to `Controller` and `StateSnapshot`; add `CycleSIMDFormat()`, `SetSIMDFormat(f)`, `WriteSIMDLane(reg string, lane int, val string)`.
  - Add `FormatSIMDText(regs []debug.SIMDRegister, f debug.SIMDFormat) string` in `internal/app/export.go`.
  - Add `CmdFocusSIMD`, `CmdCycleSIMDFormat`, `CmdCopySIMD` to `internal/app/commands.go`.
  - Add unit tests in `internal/app/app_test.go`.
- [ ] **Step 6: Implement SIMD inspector tab + tests**:
  - Add `inspectorTabSIMD` to `inspector.go` tab bar (`Stack | Memory | Disasm | SIMD | Watch`).
  - Create `internal/ui/panels/simd.go` using `config.SectionRegisters` / `config.SectionMemory` and `ResolvedTheme`: format cycle button (`f32`/`f64`/`i8`/`i16`/`i32`/`i64`/`hex`), non-color `*` + bold marker for changed registers, clickable lane cells opening an inline editor to commit via `ctrl.WriteSIMDLane`.
  - Wire `CmdFocusSIMD`, `CmdCycleSIMDFormat`, `CmdCopySIMD` in `shell.go`.
  - Create `internal/ui/panels/simd_test.go`.
  - Update `docs/shortcuts.md` and `CHANGELOG.md`.
- [ ] **Step 7: Run** `make ci`. Expected: PASS.
- [ ] **Step 8: Commit** `feat(debug,app,ui): lane-typed SIMD panel and live lane edits`.

---

### Task 3: Typed Watchpoints & Hardware Limit Gate

**Files:**
- Create: `internal/debug/watchpoint.go`, `internal/debug/watchpoint_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Create: `internal/app/watchpoints.go`
- Modify: `internal/app/app.go`, `internal/app/commands.go`, `internal/app/app_test.go`
- Create: `internal/ui/panels/watchpoints.go`, `internal/ui/panels/watchpoints_test.go`
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Docs: `docs/shortcuts.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` (close hardware watchpoint gate), `CHANGELOG.md`

**Interfaces:**
- `internal/debug/debug.go`:
  - `var ErrWatchpointLimit = errors.New("hardware watchpoint limit reached")`
  - `type WatchKind uint8` (`WatchWrite`, `WatchRead`, `WatchAccess`)
  - `type WatchpointSpec struct { Expr string; Width int /* 1,2,4,8 */; Kind WatchKind }`
  - `type Watchpoint struct { ID int; Spec WatchpointSpec; Wrapped string; GDBNum string }`
  - `Engine.AddWatchpoint(spec WatchpointSpec) (Watchpoint, error)`
  - `Engine.RemoveWatchpoint(id int) error`
  - `Engine.Watchpoints() []Watchpoint`
- `internal/debug/watchpoint.go`:
  - `const MaxHardwareWatchpoints = 4` (x86-64 `DR0`–`DR3`)
  - `wrapWatchExpr(spec WatchpointSpec) (string, error)` (width cast wrapping + sanitization)
  - `watchInsertCmd(spec WatchpointSpec, wrapped string) string` (`-break-watch`, `-r`, `-a`)
  - `isWatchpointLimitMsg(msg string) bool`
- `app.Controller` additions (`internal/app/watchpoints.go`):
  - `AddWatchpoint(expr string, width int, kind debug.WatchKind)`
  - `RemoveWatchpoint(id int)`
  - `StateSnapshot.Watchpoints []debug.Watchpoint`
  - `StateSnapshot.WatchLimit int` (`debug.MaxHardwareWatchpoints`)
- `app.CommandID` additions (palette-only):
  - `CmdFocusWatchpoints` (`"focus.watchpoints"`, `"Focus Watchpoints"`)

- [ ] **Step 1: Write failing unit tests** in `internal/debug/watchpoint_test.go`:
  - `TestWrapWatchExpr`:
    - `{Expr: "counter", Width: 8, Kind: WatchWrite}` → `"*(unsigned long*)&(counter)"`
    - `{Expr: "buf", Width: 1, Kind: WatchRead}` → `"*(unsigned char*)&(buf)"`
    - `{Expr: "0x402000", Width: 4, Kind: WatchAccess}` → `"*(unsigned int*)(0x402000)"`
    - `{Expr: "$rsp", Width: 8, Kind: WatchWrite}` → `"*(unsigned long*)($rsp)"`
    - `{Expr: "*(long*)&x", Width: 8, Kind: WatchWrite}` → passed through verbatim
    - Rejects `Width: 3`, empty `Expr`, `"x\nquit"`, `"x;y"`, `"\"x\""`.
  - `TestIsWatchpointLimitMsg`: matches `"Could not insert hardware watchpoint 5."` and `"You may have requested too many hardware breakpoints/watchpoints."`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'Test(WrapWatchExpr|IsWatchpointLimitMsg)'`. Expected: FAIL.
- [ ] **Step 3: Implement `watchpoint.go` and GDB/MI3 watchpoint tracking.**
  - Track `watchpoints []Watchpoint`, `nextWatchID int`, and `sawWatchLimit atomic.Bool` on `gdbSession`.
  - Reset `sawWatchLimit` before each exec command; in `runEvents` case `'&'`, set `sawWatchLimit` when `isWatchpointLimitMsg(rec.Text)`; translate `"Command aborted."` to `ErrWatchpointLimit` with clear human message.
  - Refuse a 5th `AddWatchpoint` immediately with `fmt.Errorf("%w (%d/%d x86-64 debug registers in use); remove a watchpoint before adding another", ErrWatchpointLimit, len(s.watchpoints), MaxHardwareWatchpoints)`.
  - Stub the three methods in `fakeDebugEngine` and `stubDebugEngine`.
- [ ] **Step 4: Run real GDB integration test** `TestGDBEngineWatchpointLimitAndTrigger`:
  - Assemble a GAS program with 5 global qwords `v0..v4` that writes `v0 = 1`.
  - Add 4 write watchpoints on `v0..v3`; assert the 5th returns `errors.Is(err, ErrWatchpointLimit)`.
  - Call `Continue()` and verify the target stops with `StopReason == "watchpoint-trigger"`.
  - Remove `v0`, add `v4`, verify it succeeds.
  - Run: `go test -tags novulkan -v ./internal/debug -run TestGDBEngineWatchpointLimitAndTrigger`. Expected: PASS.
- [ ] **Step 5: Implement `internal/app/watchpoints.go` + tests**:
  - Manage `c.watchpoints`, refresh on `AddWatchpoint`, `RemoveWatchpoint`, and clear on session end (`stopDebugLocked` / `endDebugLocked`). Log `ErrWatchpointLimit` clearly with `[watch]` prefix.
  - Test adding 4, hitting limit message on 5th, removing one, adding another.
- [ ] **Step 6: Implement Watchpoints inspector tab + tests**:
  - Create `internal/ui/panels/watchpoints.go`: header pill showing `N / 4 DR` (with `Warning` color when `4/4`), expression `TextField`, width selector (`1B | 2B | 4B | 8B`), kind selector (`W | R | RW`), `Add` button, and list of active watchpoints showing wrapped expression + `×` remove button.
  - Wire `inspectorTabWatch` and `CmdFocusWatchpoints` in `inspector.go` and `shell.go`.
  - Create `internal/ui/panels/watchpoints_test.go`.
  - Close the hardware watchpoint gate in `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` (line 79) citing GDB 18.1 empirical verification and `TestGDBEngineWatchpointLimitAndTrigger`.
  - Update `docs/shortcuts.md` and `CHANGELOG.md`.
- [ ] **Step 7: Run** `make ci`. Expected: PASS.
- [ ] **Step 8: Commit** `feat(debug,app,ui): typed hardware watchpoints and 4-register limit gate`.

---

### Task 4: Syscall Catchpoints & Continue until Syscall / Call

**Files:**
- Create: `internal/debug/syscall.go`, `internal/debug/syscall_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go`, `internal/app/commands.go`, `internal/app/app_test.go`
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/toolbar.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Create: `internal/ui/panels/syscall_test.go`
- Docs: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- `internal/debug/debug.go`:
  - `type SyscallEvent struct { Phase string /* "entry"|"return" */; Number int; Name string; Args [6]uint64; RetVal int64; Errno string }`
  - `Snapshot.Syscall *SyscallEvent`
  - `Engine.SetSyscallCatch(enabled bool) error`
  - `Engine.ContinueUntilSyscall() error`
  - `Engine.ContinueUntilCall() error`
- `internal/debug/syscall.go`:
  - `parseSyscallEvent(stoppedLine string, regs map[string]uint64) *SyscallEvent`
  - `linuxErrnoName(ret int64) string` (maps `-1`..`-133` common Linux errnos e.g. `ENOENT`, `EACCES`, `EBADF`, `EFAULT`, `EINVAL`, `EAGAIN`, etc.; returns `""` when `ret >= 0`)
  - `collectCallTargets(lines []DisasmLine, rip uint64, limit int) []uint64` (matches `call` / `callq`, excludes `rip`, caps at `limit = 32`)
- `app.Controller` additions:
  - `ToggleSyscallCatch()`
  - `ContinueUntilSyscall()`
  - `ContinueUntilCall()`
  - `StateSnapshot.SyscallCatch bool`
  - `StateSnapshot.LastSyscall *SyscallInfo` (enriched with `ArgNames []string` from `lang.LookupSyscall`)
- `app.CommandID` additions (palette-only):
  - `CmdToggleSyscallCatch` (`"debug.toggleSyscallCatch"`, `"Toggle Syscall Catchpoints"`)
  - `CmdContinueToSyscall` (`"debug.continueToSyscall"`, `"Continue until Syscall"`)
  - `CmdContinueToCall` (`"debug.continueToCall"`, `"Continue until Call"`)

- [ ] **Step 1: Write failing unit tests** in `internal/debug/syscall_test.go`:
  - `TestParseSyscallEvent`: parses real GDB 18.1 `syscall-entry` and `syscall-return` `*stopped` records, checks `Args = [rdi, rsi, rdx, r10, r8, r9]`, `RetVal = int64(rax)`, and `Errno` (e.g. `-2` → `"ENOENT"`, `14` → `""`).
  - `TestCollectCallTargets`: extracts `call` and `callq` addresses from mixed Intel/AT&T disassembly, skips `rip`, deduplicates, and caps at 32.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'Test(ParseSyscallEvent|CollectCallTargets)'`. Expected: FAIL.
- [ ] **Step 3: Implement `syscall.go` and GDB/MI3 catch/continue methods.**
  - Track `syscallCatchNum string`, `tempSyscallCatch bool`, and `tempCallBPs []string` on `gdbSession`.
  - Clean up any remaining `tempCallBPs` at the start of `publishStop` (when not `preserveDelta`) and on `runExecWithPrep` error.
  - Capture catchpoint number from `=breakpoint-created` during `SetSyscallCatch(true)` and `ContinueUntilSyscall()`.
  - Stub the three methods on `fakeDebugEngine` and `stubDebugEngine`.
- [ ] **Step 4: Run real GDB integration tests** `TestGDBEngineSyscallCatchAndContinueUntil` and `TestGDBEngineContinueUntilCall`:
  - Verify `SetSyscallCatch(true)` stops on `getpid` (39) entry and return with `RetVal > 0` and `Errno == ""`.
  - Verify `ContinueUntilSyscall()` stops on a syscall when persistent catch is off, and does not keep catching afterward.
  - Verify `ContinueUntilCall()` jumps directly to `call helper` in `_start` and leaves zero stray temp breakpoints afterward.
  - Run: `go test -tags novulkan -v ./internal/debug -run 'TestGDBEngine(SyscallCatchAndContinueUntil|ContinueUntilCall)'`. Expected: PASS.
- [ ] **Step 5: Implement `app` enrichment & logging + tests**:
  - In `consumeDebugEvents` on `EventStopped`, when `snap.Syscall != nil`, enrich with `lang.LookupSyscall(snap.Syscall.Number)` and append a concise `[syscall]` line to Console (entry: args with names; exit: `rax` + errno if negative).
  - Test syscall enrichment and `ToggleSyscallCatch` / `ContinueUntilSyscall` / `ContinueUntilCall` dispatch in `internal/app/app_test.go`.
- [ ] **Step 6: Implement UI banner, toolbar buttons & tests**:
  - `internal/ui/panels/inspector.go`: render a Syscall banner (analogous to `layoutBranchBanner`) whenever `snap.Debug.Syscall != nil`, showing phase pill (`ENTRY` / `RETURN`), name + number, args or return/`-errno`.
  - `internal/ui/panels/toolbar.go`: add compact `Syscall` toggle, `→Sys`, and `→Call` buttons in `layoutDebugControls` when `DebugStopped`, routing through `dispatch`.
  - Create `internal/ui/panels/syscall_test.go`.
  - Update `docs/shortcuts.md` and `CHANGELOG.md`.
- [ ] **Step 7: Run** `make ci`. Expected: PASS.
- [ ] **Step 8: Commit** `feat(debug,app,ui): syscall catchpoints and continue until syscall/call`.

---

### Task 5: Plain-Language Crash Explainer (`$_siginfo` + `/proc/<pid>/maps`)

**Files:**
- Create: `internal/debug/maps_linux.go`, `internal/debug/maps_other.go`, `internal/debug/crash.go`, `internal/debug/crash_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go`, `internal/app/app_test.go`
- Modify: `internal/ui/panels/inspector.go`
- Create: `internal/ui/panels/crash_test.go`
- Docs: `CHANGELOG.md`

**Interfaces:**
- `internal/debug/debug.go`:
  - `type CrashInfo struct { Signal string; Code int; CodeName string; FaultAddr uint64; Insn string; Mapping string; Summary string; Hint string }`
  - `Snapshot.Crash *CrashInfo`
- `internal/debug/maps_linux.go` / `maps_other.go`:
  - `type ProcMap struct { Start, End uint64; Perms, Path string }`
  - `parseProcMaps(content string) []ProcMap`
  - `readProcMaps(pid int) ([]ProcMap, error)` (reads `/proc/<pid>/maps` on Linux; returns `nil, nil` elsewhere)
- `internal/debug/crash.go`:
  - `isFatalSignal(sig string) bool` (`SIGSEGV`, `SIGFPE`, `SIGILL`, `SIGBUS`, `SIGABRT`)
  - `findMapping(maps []ProcMap, addr uint64) (ProcMap, bool)`
  - `ExplainCrash(sig string, siCode int, faultAddr uint64, insn string, maps []ProcMap) *CrashInfo`

- [ ] **Step 1: Write failing unit tests** in `internal/debug/crash_test.go`:
  - `TestParseProcMaps`: parses real `/proc/<pid>/maps` lines including `[stack]`, `[heap]`, anonymous mapping, and binary path.
  - `TestExplainCrash`:
    - `SIGSEGV`, `si_code=1` (`SEGV_MAPERR`), `faultAddr=0` → summary mentions null pointer dereference.
    - `SIGSEGV`, `si_code=1`, `faultAddr` just below `[stack]` start → hint mentions stack overflow / guard page.
    - `SIGSEGV`, `si_code=2` (`SEGV_ACCERR`), `faultAddr` inside `r--p` mapping → mentions read-only mapping and perms.
    - `SIGFPE`, `si_code=1` (`FPE_INTDIV`) → integer division by zero.
    - `SIGILL` on `ud2` → illegal / undefined instruction.
    - `SIGBUS` → misaligned / bus error.
    - `SIGABRT` → process aborted.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'Test(ParseProcMaps|ExplainCrash)'`. Expected: FAIL.
- [ ] **Step 3: Implement `maps_linux.go`, `maps_other.go`, `crash.go`, and wire into `gdb_mi.go`.**
  - Track `inferiorPID int` on `gdbSession`, parsing `pid="<N>"` from `=thread-group-started` in `runEvents` (fallback: `-list-thread-groups` if `0` on entry stop).
  - In `snapshot`, when `isFatalSignal(snap.Signal)`, query `$_siginfo.si_code` and `(unsigned long)$_siginfo._sifields._sigfault.si_addr`, call `readProcMaps(pid)`, find faulting `DisasmLine` at `snap.RIP`, and set `snap.Crash = ExplainCrash(...)`.
- [ ] **Step 4: Run real GDB integration tests** `TestGDBEngineCrashExplainer`:
  - Test a null-pointer dereference (`mov rax, [rax]`) → `SIGSEGV`, `SEGV_MAPERR`, `FaultAddr == 0`, non-empty `Summary` & `Hint`.
  - Test a division by zero (`xor edx, edx; xor eax, eax; div edx`) → `SIGFPE`, `FPE_INTDIV`.
  - Test a write to `.rodata` (read-only mapping) → `SIGSEGV`, `SEGV_ACCERR`, mapping perms include `r` and not `w`.
  - Run: `go test -tags novulkan -v ./internal/debug -run TestGDBEngineCrashExplainer`. Expected: PASS.
- [ ] **Step 5: Wire `Crash` into `app` snapshot clone & logging + tests**:
  - Deep-copy `in.Crash` in `cloneDebugSnapshot`.
  - Log `[crash] <Summary>` (and hint line) to Console when `snap.Crash != nil` and `StopReason != "refresh"`.
- [ ] **Step 6: Implement Crash Explainer banner in `internal/ui/panels/inspector.go` + test**:
  - Render a high-contrast banner using `p.Danger` / `p.Warning` / `p.Text` (non-color `CRASH` pill + signal + `CodeName` + `FaultAddr` + `Summary` + `Hint`) above the inspector split whenever `snap.Debug.Crash != nil`.
  - Create `internal/ui/panels/crash_test.go`.
  - Update `CHANGELOG.md`.
- [ ] **Step 7: Run** `make ci`. Expected: PASS.
- [ ] **Step 8: Commit** `feat(debug,app,ui): plain-language crash explainer from siginfo and proc maps`.

---

### Task 6: Bundled Dual-Syntax I/O Includes (`io64.inc` & `io64.s`)

**Files:**
- Create: `internal/toolchain/io64/io64.inc` (NASM)
- Create: `internal/toolchain/io64/io64.s` (GAS, Intel syntax `.intel_syntax noprefix`)
- Create: `internal/toolchain/io64.go`, `internal/toolchain/io64_linux_test.go`
- Modify: `internal/toolchain/gas_linux.go`, `internal/toolchain/toolchain.go`, `internal/toolchain/toolchain_test.go`
- Docs: `docs/configuration.md` (bundled I/O include reference), `CHANGELOG.md`

**Interfaces:**
- `internal/toolchain/io64.go`:
  - `//go:embed io64/io64.inc io64/io64.s`
  - `func BundledIncludeNames() []string` (`[]string{"io64.inc", "io64.s"}`)
  - `func BundledInclude(name string) (string, bool)`
  - `func materializeBundledIncludes(workDir string) (string, error)` (writes both files into `filepath.Join(workDir, "_asmide_inc")`, returning that directory path)
- Macros provided identically by both `io64.inc` and `io64.s`:
  - `PRINT_DEC reg` — prints signed 64-bit decimal value of `reg` to stdout (no trailing newline); preserves all GPRs & `RFLAGS`.
  - `PRINT_HEX reg` — prints `0x`-prefixed 16-digit lowercase or uppercase hex (pick uppercase `0x...` to match inspector) of `reg`; preserves all GPRs & `RFLAGS`.
  - `PRINT_STRING label` — prints NUL-terminated string at `label` to stdout; preserves all GPRs & `RFLAGS`.
  - `GET_DEC reg` — reads optional whitespace + optional `-`/`+` + decimal digits from stdin (one byte at a time via `read` syscall so nothing is over-read) into `reg`; preserves all other GPRs & `RFLAGS`.
  - `NEWLINE` — writes `\n` to stdout; preserves all GPRs & `RFLAGS`.

- [ ] **Step 1: Write failing tests** in `internal/toolchain/io64_linux_test.go` and `internal/toolchain/toolchain_test.go`:
  - `TestBundledIncludeAPI`: checks `BundledIncludeNames()` returns `["io64.inc", "io64.s"]` and `BundledInclude` returns non-empty content for both and `false` for `"../secret"`.
  - `TestBundledIO64NASMAndGAS`: builds and runs one NASM program (`%include "io64.inc"`) and one GAS program (`.include "io64.s"`):
    - prints `-1234567890123`, newline, `0x00000000DEADBEEF`, newline, `"ok\n"`
    - reads `"-42\n"` from stdin with `GET_DEC rbx`, prints `rbx`, exits with `0`
    - asserts exact stdout and verifies a sentinel register (`r15 = 0x123456789abcdef0`) and `ZF` flag remain unchanged across `PRINT_DEC`, `PRINT_HEX`, `PRINT_STRING`, and `NEWLINE`.
  - `TestUserIncludeShadowsBundled`: places a local `io64.s` in the workspace and confirms it takes precedence over the trailing `_asmide_inc` directory.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/toolchain -run 'Test(Bundled|UserIncludeShadows)'`. Expected: FAIL.
- [ ] **Step 3: Write `io64.inc`, `io64.s`, `io64.go`, and wire `materializeBundledIncludes` into `buildELF64`.**
  - Include a brief original-license header in both `io64.inc` and `io64.s`.
  - In `buildELF64`, materialize includes into `filepath.Join(workDir, "_asmide_inc")` and append that dir **after** `resolveIncludeDirs(req)` so user directories always take precedence.
  - Because `_asmide_inc` lives inside `workDir`, `BuildResult.Cleanup()` removes it automatically.
- [ ] **Step 4: Run** `go test -tags novulkan -v ./internal/toolchain -run 'Test(Bundled|UserIncludeShadows)'`. Expected: PASS.
- [ ] **Step 5: Docs.** Add a concise "Bundled I/O Includes (`io64.inc` / `io64.s`)" subsection to `docs/configuration.md` listing the 5 macros and calling/flag-preservation guarantees (and noting `io64.s` expects `.intel_syntax noprefix`). Update `CHANGELOG.md`.
- [ ] **Step 6: Run** `make ci`. Expected: PASS.
- [ ] **Step 7: Commit** `feat(toolchain): bundle dual-syntax io64.inc and io64.s includes`.

---

### Task 7: Milestone 7 Exit Check, Docs Sync & Verification

**Files:**
- Modify: `README.md` (Milestone 7 summary), `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` (mark Milestone 7 complete), `docs/shortcuts.md` (verify parity), `CHANGELOG.md`
- Verify: `internal/debug/gdb_mi_linux_test.go`, `internal/ui/panels/*_test.go`

- [ ] **Step 1: Verify exit-check criteria end to end**:
  - Live-edit a GPR, toggle a flag, and write a memory byte via `GDBEngine` and confirm the program acts on all three (`TestGDBEngineLiveEditsAndSetNextInsn`).
  - Verify exhausting 4 hardware watchpoints yields `ErrWatchpointLimit` with a plain-language message, not a raw GDB error (`TestGDBEngineWatchpointLimitAndTrigger`).
  - Verify `make ci` passes with zero `--- SKIP` lines.
  - If `podman` or `docker` is available, run `make gdb-matrix` to confirm the new GDB/MI3 commands (`-data-write-memory-bytes`, `print repeats 0`, `catch syscall`, `$_siginfo`, SIMD `r` format) work across GDB 12–18; record any version-specific quirk in `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` and `docs/tech-debt.md`.
- [ ] **Step 2: Update docs**:
  - Mark Milestone 7 **Complete** in `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` and update `README.md`'s status heading and concise M7 bullet.
  - Confirm `CHANGELOG.md` `[Unreleased]` lists all M7 features accurately without duplicates.
- [ ] **Step 3: Final `make ci` run.** Expected: build, vet, lint, and race tests pass with zero skipped tests.
- [ ] **Step 4: Commit** `docs: mark Milestone 7 complete`.
