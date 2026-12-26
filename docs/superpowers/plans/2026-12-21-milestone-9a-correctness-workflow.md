# Milestone 9a — Correctness & Workflow (ABI Checker, Breakpoint Pipeline, Refactoring & Listings) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a runtime System V ABI checker (callee-saved clobbers and 16-byte call alignment), a breakpoint pipeline (conditions, hit counts, disabled breakpoints with a `◆` marker, `dprintf` logpoints, live validation), workspace label rename, unreferenced-label warnings, a column-aligning formatter, and per-line machine-code bytes from assembler listings.

**Architecture:** `internal/debug` stays stdlib-only: the ABI checker rides the existing single-step shadow call stack, and breakpoint options become comparable fields on `debug.Breakpoint`, so the engine's existing set-diff (`setBreakpoints`) turns an option change into delete + re-insert with no new `Engine` method. `internal/lang` gains pure rename, lint and format functions over `WorkspaceIndex`. `internal/toolchain` always emits an assembler listing and parses it; `internal/app` coordinates and exposes immutable snapshots; `internal/ui/panels` adds one modal, one gutter provider, one banner and one prompt, styled only from `ResolvedTheme`.

**Tech Stack:** Go 1.27.5, Gio v0.10.3, gvcode v0.8.2, GNU GDB 12–18 (MI3), GNU `as` + `ld`, NASM 2.16+.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 9: Correctness, Workflow & Headless Tools" (lines 172–179), bullets 1–3; "Gates" (shadow-call-stack row, line 76); "Research Constraints" (GDB/MI, lines 40–53). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

**Scope split:** Milestone 9 bundles six independent features. This plan covers the interactive half (the roadmap's "old M7" remainder). Headless snapshots, the testcase runner and grader, and the size report are in `2026-12-21-milestone-9b-headless-tools.md`. The roadmap's M9 exit check belongs to 9b; this plan's own exit check is in Task 7. The two plans share no code and can run in either order.

---

## Global Constraints

- Headless core (`internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty`, `internal/app`) MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md rule 1).
- `internal/debug` stays stdlib-only — do NOT import `internal/lang`.
- Every change to `debug.Engine` or to a type it takes MUST also compile in the two test doubles: `fakeDebugEngine` (`internal/app/app_test.go`) and `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`). This plan adds no `Engine` method.
- No hardcoded colors or fonts in UI panels: read colors from existing `ResolvedTheme.Palette` tokens (add no theme keys) and typography from the 7 typed `config.FontSection`s. Pair every color cue with a non-color cue (glyph, bold weight, or explicit text).
- Every new user action gets a `CommandID` in `internal/app/commands.go`, a handler in `Shell.dispatch`, and a matching row in `docs/shortcuts.md` (`TestShortcutsDocMatchesTable` and `TestEveryCommandHasHandler` enforce parity).
- Subprocess arguments go directly to `exec.CommandContext` (never `sh -c`). Every user expression sent to GDB/MI is rejected if it contains NUL, CR or LF and is quoted with `miQuote`.
- Never block the Gio frame loop: GDB calls, file reads and file writes run in `Controller` goroutines and publish through `StateSnapshot`.
- This plan writes no user source file to disk: rename and format change editor buffers only, and the user saves them through the existing atomic save path.
- Build and test with `-tags novulkan`. `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`, zero `--- SKIP`) must pass after every task. Modern Go 1.27 idioms (`use-modern-go`).
- Record each user-visible change under `CHANGELOG.md` `[Unreleased]` in the task that introduces it. Concise intent-focused GoDoc on every exported type, interface and function.

---

## Empirically Verified Rulings (probed on GNU GDB 18.1, NASM 3.02, GNU as 2.47, x86-64 Linux)

Only GDB 18.1 was probed. Tasks 1 and 2 run `make gdb-matrix`; record any version that differs in the roadmap's Research Constraints.

1. **Breakpoint options at insert time.** All accepted before the program runs, register conditions included:
   - `-break-insert -c "$rcx == 2" --source F --line N` → `^done,bkpt={…,cond="$rcx == 2",…}`.
   - `-break-insert -d …` → `enabled="n"`. `-break-insert -i 1 …` → `ignore="1"`; the first stop reported is the second hit.
   - A bad condition fails at insert: `^error,msg="A syntax error in expression, near the end of `$rcx =='."`; an unknown symbol gives `^error,msg="No symbol \"nosuchsym\" in current context."`.
2. **Logpoints.** `-dprintf-insert [-d] [-c COND] [-i N] --source F --line N "FORMAT" "ARG"…` → `^done,bkpt={…,type="dprintf",…}`. While the target runs, each hit prints on the console stream (`~"rax=0x3 rcx=2\n"`) and execution continues with no `*stopped`. A literal `%` must be written `%%`.
3. **Logpoint argument failure is silent at insert and wedges at hit time.** `-dprintf-insert … "bad=%#lx\n" "(unsigned long)(nosuch)"` returns `^done`. At the hit GDB prints `&"No symbol \"nosuch\" in current context.\n"`, emits **no `*stopped` record**, and `-thread-info` reports `state="stopped"` at the logpoint's address. `-exec-continue` then resumes normally. An engine that waits for `*stopped` would believe the target is still running.
4. **Listings.**
   - NASM `-l FILE`: `LINENO ADDR HEXBYTES SOURCE`. Rows from an include file or a macro body carry a `<N>` depth marker and restart or reuse line numbers (`     2 0000002C 48FFC3              <1>  inc rbx` follows `    20                                      INCM`). A long encoding continues on a second row with the same line number, the first row ending in `-`. Relocated fields are bracketed (`488D35(00000000)`, also `[…]`). `times` prints `00<rep 4h>`.
   - GAS `-aln=FILE --listing-lhs-width=4 --listing-cont-lines=8`: `LINENO ADDR WORDS…<TAB>SOURCE`, 16 bytes per row in space-separated groups, continuation rows with the line number and no address. Included files are listed with their own line numbers and no depth marker. Data longer than 144 bytes is truncated.
5. **ABI rule.** Callee-saved registers under the System V AMD64 ABI: `rbx`, `rbp`, `r12`, `r13`, `r14`, `r15`. The stack must be 16-byte aligned immediately before a `call` (`rsp % 16 == 0`), which makes `rsp % 16 == 8` at the callee's first instruction. The kernel enters `_start` with `rsp % 16 == 0`.

---

## Review Focus

1. **A logpoint whose expression fails at hit time must not wedge the session.** The user expects the program to pause there with a message, and `Continue` to work afterwards. → `TestGDBEngineLogpointFailurePauses` (Task 2).
2. **Renaming a global label must rewrite NASM qualified references.** `isIdentRune` treats `.` as an identifier rune, so `_start.loop` is one word that `FindReferences("_start")` never returns; renaming `_start` would leave it dangling. → `TestRenameEditsRewritesQualifiedLocals` (Task 4).
3. **Rename is all-or-nothing and never writes to disk.** Every affected file ends up as an unsaved tab the user can review. A closed file whose content no longer matches the index, or a name collision, aborts with no buffer changed and no tab left open. → `TestRenameSymbolOpensAffectedFilesAsDirtyTabs`, `TestRenameSymbolAbortsOnStaleDiskFile`, `TestRenameEditsRejectsCollision` (Task 4).
4. **A misaligned call into libc crashes before any `ret`.** The checker must still name the misaligned call when the stop is a fatal signal inside the callee. → `TestShadowStackMisalignedFrameReportedOnCrash` (Task 1).
5. **Machine-code bytes must never show against the wrong line.** Bytes from include files, macro bodies and an edited buffer must not be attributed to a line of the open document. → `TestParseListingSkipsIncludedAndMismatchedLines`, `TestListingClearedOnEdit` (Task 6).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/debug/abi.go`, `abi_test.go` | create | `ABIViolation`, `ABIReport`, callee-saved comparison, alignment rule, message text |
| `internal/debug/shadow_stack.go`, `shadow_stack_test.go` | modify | frames carry saved registers; step-over pending frame; `onStop` returns an `ABIReport` |
| `internal/debug/breakpoint.go`, `breakpoint_test.go` | create | `ValidateBreakpoint`, `CompileLogMessage`, MI insert-command builder, logpoint-failure stop synthesis |
| `internal/debug/debug.go` | modify | `Breakpoint` option fields, `Snapshot.ABI` |
| `internal/debug/gdb_mi.go`, `gdb_mi_linux_test.go` | modify | arm ABI capture before `si`/`ni`; option-aware insert; logpoint-failure recovery; integration tests |
| `internal/lang/rename.go`, `rename_test.go` | create | `ValidateSymbolName`, `RenameEdits` |
| `internal/lang/lint.go`, `lint_test.go` | create | `UnreferencedLabels` |
| `internal/lang/format.go`, `format_test.go`, `testdata/format/*` | create | `FormatSource` and golden fixtures |
| `internal/toolchain/listing.go`, `listing_test.go`, `testdata/listing/*` | create | `ParseListing` for NASM and GAS |
| `internal/toolchain/gas_linux.go`, `nasm_linux.go`, `toolchain.go` | modify | listing flags, `BuildResult.ListingPath` |
| `internal/app/breakpoints.go`, `breakpoints_test.go` | modify | `BreakpointOptions` storage and API, live check |
| `internal/app/refactor.go`, `refactor_test.go` | create | `RenameSymbol`, `FormatDocument`, programmatic content replacement |
| `internal/app/listing.go`, `listing_test.go` | create | listing state, toggle, invalidation on edit |
| `internal/app/app.go`, `debug_actions.go`, `diagnostics.go`, `commands.go`, `keymaps.go`, `workspace_actions.go`, `app_test.go` | modify | state fields, `[abi]` logging, lint diagnostics, commands, JetBrains keys |
| `internal/ui/panels/breakpoint_dialog.go`, `breakpoint_dialog_test.go` | create | breakpoint pipeline modal |
| `internal/ui/panels/listing_gutter.go`, `listing_gutter_test.go` | create | machine-code bytes gutter provider |
| `internal/ui/panels/gutter.go`, `inspector.go`, `editor.go`, `explorer.go`, `shell.go`, `shortcuts_test.go` | modify | `◆` marker and hover, ABI banner, rename prompt, dispatch |
| `docs/shortcuts.md`, `docs/tech-debt.md`, `README.md`, `CHANGELOG.md`, roadmap spec | modify | commands, ceilings, 9a/9b split and 9a completion |

---

### Task 1: Runtime System V ABI Checker

**Files:**
- Create: `internal/debug/abi.go`, `internal/debug/abi_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/shadow_stack.go`, `internal/debug/shadow_stack_test.go`, `internal/debug/gdb_mi.go` (`StepInstruction` :568, `NextInstruction` :579, the `shadow.onStop` call :1691), `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go` (`consumeDebugEvents`, `cloneDebugSnapshot`), `internal/app/commands.go`, `internal/app/app_test.go`
- Modify: `internal/ui/panels/inspector.go`, `internal/ui/panels/shell.go`; Create: `internal/ui/panels/abi_test.go`
- Docs: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Produces in `internal/debug/debug.go`:
  ```go
  type ABIKind uint8
  const (
      ABIClobber        ABIKind = iota + 1 // a callee-saved register changed across a call
      ABIMisalignedCall                    // rsp was not 16-byte aligned at the call
  )
  type ABIViolation struct {
      Kind     ABIKind
      CallAddr uint64 // address of the call instruction
      CallText string // its disassembly text, e.g. "call   0x401025 <helper>"
      Register string // ABIClobber: rbx, rbp, r12, r13, r14 or r15
      Before   uint64 // ABIClobber: value at the call
      After    uint64 // ABIClobber: value after the return
      RSP      uint64 // ABIMisalignedCall: rsp immediately before the call
      Message  string
  }
  type ABIReport struct {
      Checked    bool           // false while the shadow call stack is invalid
      Reason     string         // why not checked, e.g. "shadow stack cleared by Continue"
      Violations []ABIViolation // findings from the return (or crash) observed at this stop
  }
  // Snapshot gains: ABI ABIReport
  ```
- Produces in `internal/debug/abi.go` (unexported): `var calleeSaved = [6]string{"rbx", "rbp", "r12", "r13", "r14", "r15"}`; `func checkABIReturn(f shadowFrame, now [6]uint64) []ABIViolation`.
- Changes in `shadow_stack.go`: `shadowFrame` gains `callAddr uint64`, `callText string`, `saved [6]uint64`, `misaligned bool`, `over bool`. `armBeforeStepInto` becomes `armBeforeStep(disasm []DisasmLine, rip, rsp uint64, saved [6]uint64, over bool)`. `onStop` becomes `onStop(rip, rsp uint64, now [6]uint64, readQword func(uint64) (uint64, bool), outermost bool) ABIReport`. New `misalignedFrames() []ABIViolation` (live frames, innermost first).
- Produces in `internal/app`: `func (c *Controller) ToggleABICheck()`, `StateSnapshot.ABICheck bool` (default `true`, not persisted), `CmdToggleABICheck CommandID = "debug.toggleAbiCheck"` titled `"Toggle ABI Checker (System V)"`, key `""`.

**Exact message text** (`Message`):
- Clobber: `fmt.Sprintf("callee-saved %s changed across %q at 0x%x: 0x%x -> 0x%x", reg, callText, callAddr, before, after)`
- Misaligned: `fmt.Sprintf("stack not 16-byte aligned at %q (0x%x): rsp=0x%x, rsp %% 16 = %d", callText, callAddr, rsp, rsp%16)`

- [ ] **Step 1: Write failing unit tests.**
  - `internal/debug/abi_test.go` — `TestCheckABIReturn`: a frame with `saved = {1,2,3,4,5,6}` and `now = {1,2,3,4,5,6}` returns nil; `now = {0x99,2,3,4,5,7}` returns two `ABIClobber` violations in `calleeSaved` order (`rbx` `Before 1 After 0x99`, `r15` `Before 6 After 7`) with the exact clobber message; a frame with `misaligned = true` and unchanged registers returns one `ABIMisalignedCall` with the exact misaligned message and `RSP` equal to `entryRSP + 8`.
  - `internal/debug/shadow_stack_test.go`:
    - `TestShadowStackStepIntoReturnReportsClobber`: arm at a `call` (`over = false`), stop at the callee entry, stop mid-callee, then stop with `rip == returnAddr`, `rsp == entryRSP+8` and a changed `rbx` → that last `onStop` returns `Checked == true` and one clobber; the stops before it return `Checked == true` with no violations.
    - `TestShadowStackStepOverReturnReportsClobber`: arm with `over = true`, next stop at `returnAddr` → one clobber, and no frame is left on the stack.
    - `TestShadowStackStepOverStoppedInsideCalleePushesFrame`: arm with `over = true`, next stop has `rsp < entryRSP` and `readQword(entryRSP) == returnAddr` → no violations yet, one frame pushed; a later clean return reports.
    - `TestShadowStackReturnElsewhereIsNotChecked`: frame popped with `rip != returnAddr` → no violations.
    - `TestShadowStackInvalidReportsNotChecked`: after `invalidate("shadow stack cleared by Continue")`, `onStop` returns `Checked == false` and that `Reason`.
    - `TestShadowStackOutermostResetStillReportsReturn`: the stop that returns into the outermost frame (`outermost == true`) still reports the popped frame's clobber.
    - `TestShadowStackMisalignedFrameReportedOnCrash`: arm with `rsp % 16 == 8` before the call, stop inside the callee → `misalignedFrames()` returns one `ABIMisalignedCall`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'TestCheckABIReturn|TestShadowStack'`. Expected: FAIL (undefined `checkABIReturn`, `armBeforeStep`, `ABIReport`).
- [ ] **Step 3: Implement** the types, `checkABIReturn`, and the `shadowStack` changes. Order inside `onStop`: resolve the pending frame, pop returned frames collecting violations, **then** apply the outermost reset. A frame is checked only when it pops with `rip == returnAddr && rsp == entryRSP+8`.
- [ ] **Step 4: Run** the Step 2 command. Expected: PASS.
- [ ] **Step 5: Wire the engine.** `StepInstruction` and `NextInstruction` call `armBeforeStep` (`over` false and true) with the callee-saved values of the last stop. The `onStop` call site passes the current values and stores the result in `snap.ABI`. When `snap.Crash != nil`, append `misalignedFrames()` to `snap.ABI.Violations`. Reverse execution and every existing `invalidate` call site stay as they are.
- [ ] **Step 6: Write and run the real GDB test** `TestGDBEngineABIChecker` in `internal/debug/gdb_mi_linux_test.go` (use `gdbFixture`, `startSession`, `stepWait`):
  ```asm
  .intel_syntax noprefix
  .text
  .globl _start
  _start:
      mov rbx, 1
      call clobber
      call clean
      sub rsp, 8
      call clean
      add rsp, 8
      mov eax, 60
      xor edi, edi
      syscall
  clobber:
      mov rbx, 0x99
      ret
  clean:
      push rbx
      mov rbx, 5
      pop rbx
      ret
  ```
  Assert: stepping into `clobber` with `StepInstruction` until the stop after its `ret` gives exactly one `ABIClobber` with `Register == "rbx"`, `Before == 1`, `After == 0x99`; `NextInstruction` over the first `call clean` gives `Checked == true` and no violations; `NextInstruction` over the second `call clean` gives exactly one `ABIMisalignedCall` with `RSP%16 == 8`; in a fresh session with a breakpoint on `mov rbx, 5` (inside `clean`), the stop after `Continue` has `ABI.Checked == false` and `ABI.Reason` containing `"Continue"`. The breakpoint must be inside a callee: a stop in the outermost frame makes the shadow stack valid again.
  Run: `go test -tags novulkan ./internal/debug -run TestGDBEngineABIChecker`. Expected: PASS. Then `make gdb-matrix`. Expected: PASS on GDB 12–18.
- [ ] **Step 7: Write failing app and panel tests.**
  - `internal/app/app_test.go` — `TestABIViolationsLoggedOnStop`: a stop whose `Snapshot.ABI` holds one violation appends the Console line `"[abi] " + v.Message`; a stop with `StopReason == "refresh"` logs nothing. `TestABICheckPausedAndResumedLoggedOnce`: stops with `Checked` true, false, false, true log exactly one `"[abi] checks paused: shadow stack cleared by Continue"` and one `"[abi] checks resumed"`. `TestToggleABICheckSilences`: after `ToggleABICheck()`, `Snapshot().ABICheck == false` and a violating stop logs no `[abi]` line.
  - `internal/ui/panels/abi_test.go` — `TestABIBannerShownOnlyWithViolations`: rendering with one violation and `ABICheck == true` draws the banner text starting `"⚠ ABI"`; with `ABICheck == false` or no violations it draws nothing (follow `crash_test.go`).
- [ ] **Step 8: Implement** `Controller.abiCheck`, the logging in `consumeDebugEvents`, `ToggleABICheck`, the command row, the `Shell.dispatch` handler, and `layoutABIBanner(gtx, vs []debug.ABIViolation)` beside `layoutCrashBanner`, using the same palette tokens that banner uses. Deep-copy `ABI.Violations` in `cloneDebugSnapshot`.
- [ ] **Step 9: Run** `go test -tags novulkan ./internal/app ./internal/ui/panels` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 10: Commit.**
  ```bash
  git add internal/debug internal/app internal/ui/panels docs/shortcuts.md CHANGELOG.md
  git commit -m "feat(debug,app,ui): runtime System V ABI checker on the shadow call stack"
  ```

---

### Task 2: Breakpoint Options in the Engine and Controller

**Files:**
- Create: `internal/debug/breakpoint.go`, `internal/debug/breakpoint_test.go`
- Modify: `internal/debug/debug.go` (`Breakpoint` :243), `internal/debug/gdb_mi.go` (`setBreakpoints` :932, `runEvents` :401, `breakpointAddrs`), `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/breakpoints.go`, `internal/app/breakpoints_test.go`, `internal/app/app.go`, `internal/app/workspace_actions.go` (`retargetDocLocked` :487), `internal/app/app_test.go`
- Docs: `CHANGELOG.md`

**Interfaces:**
- `debug.Breakpoint` gains four comparable fields; it stays a valid map key, so `s.bpNums` and `s.bpAddrs` keep their types and a changed option is a different key:
  ```go
  type Breakpoint struct {
      File        string
      Line        int
      Disabled    bool   // inserted but not armed (-d)
      Condition   string // GDB expression; "" stops every time
      IgnoreCount int    // hits to skip before the first stop (-i)
      LogMessage  string // non-empty: a logpoint that prints and keeps running
  }
  ```
- Produces in `internal/debug/breakpoint.go`:
  ```go
  // ValidateBreakpoint checks what can be checked without a debugger.
  func ValidateBreakpoint(bp Breakpoint) error
  // CompileLogMessage turns a "{expr}" template into a dprintf format and its
  // argument expressions.
  func CompileLogMessage(msg string) (format string, args []string, err error)
  func breakInsertCommand(bp Breakpoint) (string, error) // unexported MI line
  ```
- Log template grammar: text is literal; `{expr}` prints `expr` as `%#lx` with argument `(unsigned long)(expr)`; `{expr:d}` → `%ld`, `(long)(expr)`; `{expr:s}` → `%s`, `(char*)(expr)`; `{{` and `}}` are literal braces; a literal `%` becomes `%%`; `\n` is appended to the format. Errors: unclosed `{`, stray `}`, empty expression, a suffix other than `d` or `s`, an expression containing `"`, NUL, CR or LF.
- `ValidateBreakpoint` rules: `Condition` and `LogMessage` at most 256 bytes with no NUL, CR or LF; `Condition` has balanced `()` and `[]`; `0 <= IgnoreCount <= 1_000_000`; a non-empty `LogMessage` must compile.
- Produces in `internal/app/breakpoints.go`:
  ```go
  type BreakpointOptions struct {
      Disabled    bool
      Condition   string
      IgnoreCount int
      LogMessage  string
  }
  type BreakpointCheck struct {
      Seq  uint64 // CheckBreakpointLive call this answers
      Err  string // "" when the draft is valid
      Live bool   // true when evaluated against the stopped target
  }
  func (c *Controller) BreakpointAt(id string, line0 int) (BreakpointOptions, bool)
  func (c *Controller) SetBreakpointOptions(id string, line0 int, opts BreakpointOptions) error
  func (c *Controller) ToggleBreakpointEnabled(id string, line0 int)
  func (c *Controller) CheckBreakpointLive(opts BreakpointOptions) uint64 // returns Seq
  // StateSnapshot gains:
  //   BreakpointOpts  map[int]BreakpointOptions // active document, 1-based line
  //   BreakpointCheck BreakpointCheck
  ```
- `Controller.breakpoints` becomes `map[string]map[int]BreakpointOptions`. `ToggleBreakpoint`, `HasBreakpoint` and `StateSnapshot.Breakpoints []int` keep their signatures and meaning. `launchBreakpoints` takes the new map type and copies the options into each `debug.Breakpoint`.

- [ ] **Step 1: Write failing unit tests** in `internal/debug/breakpoint_test.go`:
  - `TestCompileLogMessage` (table): `"rax={$rax} rcx={$rcx:d}"` → format `"rax=%#lx rcx=%ld\n"`, args `["(unsigned long)($rax)", "(long)($rcx)"]`; `"s={&msg:s}"` → `"s=%s\n"`, `["(char*)(&msg)"]`; `"100% {{ok}}"` → `"100%% {ok}\n"`, no args; errors for `"{"`, `"}"`, `"{}"`, `"{$rax:x}"`, `"{\"a\"}"`, `"{$rax\n}"`.
  - `TestValidateBreakpoint`: accepts the zero options and `{Condition: "$rcx == 2", IgnoreCount: 3}`; rejects `Condition: "($rcx == 2"`, `Condition: "a\nb"`, `IgnoreCount: -1`, `IgnoreCount: 1_000_001`, `LogMessage: "{"`, a 257-byte condition.
  - `TestBreakInsertCommand`: `{File: "/w/a b.s", Line: 7}` → `-break-insert --source "/w/a b.s" --line 7`; `{…, Disabled: true, Condition: "$rcx == 2", IgnoreCount: 1}` → `-break-insert -d -c "$rcx == 2" -i 1 --source "/w/a b.s" --line 7`; `{…, LogMessage: "n={$rax}"}` → `-dprintf-insert --source "/w/a b.s" --line 7 "n=%#lx\n" "(unsigned long)($rax)"` (escaping as `miQuote` produces it).
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'TestCompileLogMessage|TestValidateBreakpoint|TestBreakInsertCommand'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `breakpoint.go` and use `breakInsertCommand` in `setBreakpoints`. `breakpointAddrs` leaves out disabled breakpoints. Track logpoints in `gdbSession` as `logpoints map[string]Breakpoint` (GDB number → breakpoint), maintained under `bpMu`.
- [ ] **Step 4: Implement logpoint-failure recovery** (ruling 3). In `runEvents`, when a log-stream (`&`) record arrives while `s.running` is true and `len(s.logpoints) > 0`: run `-thread-info`; if it reports `state="stopped"`, claim the stop with `s.running.CompareAndSwap(true, false)` so a concurrent real `*stopped` cannot publish twice, emit `EventOutput` with `"logpoint failed: " + <log text> + "; program paused at the logpoint\n"`, and publish a stop synthesized as `*stopped,reason="logpoint-error",` followed by the `frame={…}` tuple from `-thread-info`.
- [ ] **Step 5: Write and run the real GDB tests** in `internal/debug/gdb_mi_linux_test.go`, all on this program (source lines matter; keep it exactly):
  ```asm
  .intel_syntax noprefix
  .text
  .globl _start
  _start:
      mov rcx, 3
      xor eax, eax
  loop:
      add rax, rcx
      dec rcx
      jnz loop
      mov eax, 60
      xor edi, edi
      syscall
  ```
  - `TestGDBEngineBreakpointPipeline`:
    - condition `"$rcx == 2"` on `add rax, rcx` → the first stop there has `rcx == 2`;
    - `IgnoreCount: 1` on `dec rcx` → the first stop there has `rax == 5`;
    - `Disabled: true` on `add rax, rcx` → `Continue` from entry reaches `EventExited` with no stop, and the entry snapshot's `BreakpointAddrs` is empty;
    - `LogMessage: "rax={$rax} rcx={$rcx:d}"` on `jnz loop` → `EventOutput` texts contain `rax=0x3 rcx=2`, `rax=0x5 rcx=1`, `rax=0x6 rcx=0` and the session reaches `EventExited` with no `EventStopped` after entry;
    - changing a live breakpoint's condition through `SetBreakpoints` from `"$rcx == 2"` to `"$rcx == 1"` takes effect on the next `Continue`;
    - `Condition: "$rcx =="` → `SetBreakpoints` returns an error containing the file, `:` and the line, and the other breakpoints in the same call are still set.
  - `TestGDBEngineLogpointFailurePauses`: `LogMessage: "{nosuch}"` on `dec rcx` → after `Continue`, an `EventOutput` containing `"logpoint failed"` and an `EventStopped` with `StopReason == "logpoint-error"` at that line, within 5 s; a second `Continue` after clearing the breakpoints reaches `EventExited`.
  Run: `go test -tags novulkan ./internal/debug -run 'TestGDBEngine(BreakpointPipeline|LogpointFailurePauses)'`. Expected: PASS. Then `make gdb-matrix`; if a GDB version continues past a failing logpoint instead of stopping, make the test accept "an `EventOutput` naming the error and then either the stop or `EventExited`" and record the version in the roadmap.
- [ ] **Step 6: Write failing app tests** in `internal/app/breakpoints_test.go` (use `newBreakpointWorkspace`, `startStoppedSession`):
  - `TestSetBreakpointOptionsSyncsEngine`: `SetBreakpointOptions(id, 4, {Condition: "$rcx == 2", IgnoreCount: 1})` during a session makes the fake engine receive a `debug.Breakpoint` with `Line: 5`, that condition and count; `BreakpointAt(id, 4)` returns them; `Snapshot().BreakpointOpts[5]` matches.
  - `TestSetBreakpointOptionsCreatesBreakpoint`: on a line with no breakpoint it creates one (`HasBreakpoint` true).
  - `TestSetBreakpointOptionsRejectsInvalid`: `LogMessage: "{"` returns an error and leaves the stored options unchanged.
  - `TestToggleBreakpointEnabled`: flips `Disabled`, keeps the other options, is a no-op on a line with no breakpoint.
  - `TestToggleBreakpointDropsOptions`: `ToggleBreakpoint` on a line with options removes it; toggling again creates zero options.
  - `TestDisabledBreakpointExcludedFromEffectiveAddrs`: a disabled source breakpoint is absent from `Snapshot().Debug.BreakpointAddrs`.
  - `TestRenameFileKeepsBreakpointOptions`: options survive `RenameFile` (`retargetDocLocked`).
  - `TestCheckBreakpointLive`: idle → `BreakpointCheck{Live: false, Err: ""}` for a valid draft and a static error for `"{"`; stopped, with the fake's `EvalAddress` failing on `"nosuch"` → `Live: true`, `Err` containing the fake's message; `Seq` equals the value the call returned.
- [ ] **Step 7: Implement** the controller changes. `CheckBreakpointLive` validates statically under the lock; when `debugState == DebugStopped` it evaluates `Condition` and each `CompileLogMessage` argument with `dbg.EvalAddress` in a `c.wg.Go` goroutine and drops the result if a newer `Seq` exists.
- [ ] **Step 8: Run** `go test -race -tags novulkan ./internal/debug ./internal/app` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 9: Commit.**
  ```bash
  git add internal/debug internal/app CHANGELOG.md
  git commit -m "feat(debug,app): conditional, counted, disabled and logging breakpoints"
  ```

---

### Task 3: Breakpoint Pipeline Dialog, `◆` Marker & Commands

**Files:**
- Create: `internal/ui/panels/breakpoint_dialog.go`, `internal/ui/panels/breakpoint_dialog_test.go`
- Modify: `internal/ui/panels/gutter.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Modify: `internal/app/commands.go`, `internal/app/keymaps.go`
- Docs: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes (Task 2): `Controller.BreakpointAt`, `SetBreakpointOptions`, `ToggleBreakpointEnabled`, `ToggleBreakpoint`, `CheckBreakpointLive`, `StateSnapshot.BreakpointOpts`, `StateSnapshot.BreakpointCheck`, `debug.ValidateBreakpoint`.
- Produces commands:

  | ID | Constant | Title | Default key | JetBrains key |
  | --- | --- | --- | --- | --- |
  | `debug.editBreakpoint` | `CmdEditBreakpoint` | `Edit Breakpoint…` | `Alt+F9` | `Ctrl+Shift+F8` |
  | `debug.toggleBreakpointEnabled` | `CmdToggleBreakpointEnabled` | `Enable/Disable Breakpoint` | `Ctrl+F9` | `Ctrl+F9` |

  `Alt+F9` is Run to Cursor in the JetBrains preset, hence the override in `jetbrainsKeys`.
- Produces `type BreakpointDialog struct` with `Open(tabID string, line0 int, opts app.BreakpointOptions)`, `IsOpen() bool`, `Close()`, and `Layout(gtx, th, ctrl, snap)`, modelled on `SettingsModal` (scrim, focus trap, `Esc` closes).

**Dialog contract:**
- Title `Breakpoint — <tab title>:<line>`. Fields in tab order: `Enabled` (checkbox), `Condition` (placeholder `$rcx == 2`), `Skip first N hits` (digits only, empty = 0), `Log message` (placeholder `sum={$rax} i={$rcx:d}`, helper text `Leave empty to stop here. {expr} hex, {expr:d} decimal, {&label:s} string.`), then `Save`, `Remove`, `Cancel`.
- Static validation (`debug.ValidateBreakpoint`) runs on every change in the frame; while it fails, the error shows as `✕ <error>` and `Save` is inert.
- When the draft text changes and passes static validation, call `CheckBreakpointLive` once and show the answer whose `Seq` matches: `✓ evaluates at the current stop` (`Live`, no error), `✕ <error>` (`Live`, error), or `Checked when the debugger next stops` (not `Live`). A live error does not block `Save`: the symbol may exist only at another stop.
- `Enter` in a field or `Save` calls `SetBreakpointOptions` and closes; an error from it stays in the dialog. `Remove` calls `ToggleBreakpoint` when a breakpoint exists. `Cancel` and `Esc` change nothing.
- `CmdEditBreakpoint` opens it on the editor's caret line of the loaded tab. `Ctrl`+click on the breakpoint gutter opens it on the clicked line; a plain click still toggles.

**Gutter contract:** an enabled breakpoint keeps its current marker; a disabled one draws `◆` in the same color token and cell. Hover text: `Breakpoint` then, when set, ` (disabled)`, ` · if <condition>`, ` · skip <n>`, ` · log: <message>`.

- [ ] **Step 1: Write failing tests.**
  - `internal/ui/panels/breakpoint_dialog_test.go` (drive frames with the helpers in `harness_test.go`):
    - `TestBreakpointDialogSaveAppliesOptions`: open on line 3, type a condition and `2` in the skip field, press `Enter` → `ctrl.BreakpointAt` returns them and the dialog is closed.
    - `TestBreakpointDialogBlocksInvalidLog`: with `Log message` `{`, `Enter` leaves the dialog open and no breakpoint is created.
    - `TestBreakpointDialogEscCancels`: edits then `Esc` leave the stored options unchanged.
    - `TestBreakpointDialogRemove`: `Remove` deletes an existing breakpoint.
    - `TestBreakpointDialogShowsLiveCheck`: with a stopped fake session whose `EvalAddress` fails, the dialog shows a line starting `✕`; idle shows `Checked when the debugger next stops`.
    - `TestBreakpointGutterDisabledHover`: `HandleHover` on a disabled conditional breakpoint returns `Breakpoint (disabled) · if $rcx == 2`.
    - `TestBreakpointGutterCtrlClickOpensDialog`: `HandleClick` with `key.ModCtrl` opens the dialog and does not toggle.
  - `internal/app/commands_test.go` / `keymaps_test.go`: the existing table, uniqueness and preset-conflict tests must cover the two new rows with no key conflict in any preset.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/ui/panels -run 'TestBreakpoint' ./internal/app -run 'Test.*(Command|Keymap|Binding)'`. Expected: FAIL (undefined `BreakpointDialog`, missing commands).
- [ ] **Step 3: Implement** the commands, the `jetbrainsKeys` entry, the dialog, the gutter changes, and the `Shell` wiring (dialog owned by `Shell`, laid out above the editor and below the palette, `dispatch` cases for both commands, `Esc` routed to the open dialog first).
- [ ] **Step 4: Add both rows to `docs/shortcuts.md`** and a `[Unreleased]` changelog entry.
- [ ] **Step 5: Run** `go test -tags novulkan ./internal/ui/panels ./internal/app` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 6: Commit.**
  ```bash
  git add internal/ui/panels internal/app docs/shortcuts.md CHANGELOG.md
  git commit -m "feat(ui): breakpoint pipeline dialog, disabled marker and commands"
  ```

---

### Task 4: Workspace Label Rename & Unreferenced-Label Warnings

**Files:**
- Create: `internal/lang/rename.go`, `internal/lang/rename_test.go`, `internal/lang/lint.go`, `internal/lang/lint_test.go`
- Create: `internal/app/refactor.go`, `internal/app/refactor_test.go`
- Modify: `internal/app/diagnostics.go` (`reportBuild` :51), `internal/app/commands.go`, `internal/app/keymaps.go`, `internal/app/app_test.go`
- Modify: `internal/ui/panels/explorer.go` (inline prompt), `internal/ui/panels/shell.go`; Test: `internal/ui/panels/lang_ui_test.go`
- Docs: `docs/shortcuts.md`, `docs/tech-debt.md`, `CHANGELOG.md`

**Interfaces:**
- Produces in `internal/lang`:
  ```go
  // ValidateSymbolName reports why name cannot be a label, macro or constant.
  func ValidateSymbolName(name string) error
  // RenameEdits returns the new full text of every document that mentions the
  // symbol at runeOff, without changing anything.
  func (idx *WorkspaceIndex) RenameEdits(docID string, runeOff int, newName string) (oldName string, edits map[string]string, count int, err error)
  // UnreferencedLabels returns labels defined in docID or a file it includes
  // (transitively) that nothing in the workspace refers to, in file then line order.
  func (idx *WorkspaceIndex) UnreferencedLabels(docID string) []Symbol
  ```
- `ValidateSymbolName` rejects: empty; a first rune that is a digit; any rune `isIdentRune` rejects; a name `LookupRegister` or `LookupISA` knows (case-insensitive).
- `RenameEdits` rules:
  - The target is whatever `FindReferences(docID, runeOff)` resolves; no symbol → error `no symbol at cursor`.
  - A local label (name starting `.` or `@@`) must keep that prefix, and a global name must not gain one → error `local labels must keep their "." prefix` / `a global label cannot start with "."`.
  - A new name already defined in the target's scope (workspace for globals, the enclosing global label for locals) → error `"<new>" is already defined at <doc>:<line>`.
  - For a global label, every identifier of the form `<old>.<suffix>` in any file is also rewritten to `<new>.<suffix>`.
  - `count` is the number of replaced occurrences; `edits` holds only documents that changed; text inside comments and strings is never touched.
- `UnreferencedLabels` rules: only `SymbolLabel` and `SymbolLocalLabel`; a label is referenced when any non-definition occurrence exists under the same scoping `FindReferences` uses, or a `<label>.<suffix>` qualified reference exists; never reported: `_start`, `main`, and any name listed in a `global`, `.globl` or `.global` directive in the workspace.
- Produces in `internal/app/refactor.go`:
  ```go
  // RenameSymbol renames the symbol at runeOff across the workspace. Every
  // affected file is opened as a tab and left unsaved; nothing is written to disk.
  func (c *Controller) RenameSymbol(docID string, runeOff int, newName string) error
  // SymbolAt returns the identifier RenameSymbol would rename, for prefilling the prompt.
  func (c *Controller) SymbolAt(docID string, runeOff int) (string, bool)
  ```
  plus unexported `replaceContentLocked(id, content string)`, which calls `ws.UpdateContent` and increments `c.docVersion` so the editor reloads (plain `UpdateTabContent` deliberately does not).
- Produces command `CmdRenameSymbol CommandID = "refactor.renameSymbol"`, title `Rename Symbol…`, default key `F2`, JetBrains key `Shift+F6` (`F2` is Next Diagnostic there).
- Lint diagnostic: `Diagnostic{Severity: toolchain.SeverityWarning, Message: "label '<name>' is never referenced"}` with `Row` `"<display name>:<line>: warning: label '<name>' is never referenced"`, appended after the assembler's own diagnostics on every build report.

**`RenameSymbol` contract** (decided by the user: open every affected file, write nothing):
1. Compute `RenameEdits` on a fresh `WorkspaceIndex`. Any error aborts with nothing changed.
2. Open every edited document that is not already a tab (`ws.OpenFile`, which reads it from disk). If a file cannot be opened, or its text differs from the text the index used, close the tabs this call opened and abort with `"<doc>" changed on disk; refresh the workspace and retry` (or the open error), before any buffer is changed.
3. Apply every edit through `replaceContentLocked`. All affected tabs are now dirty; nothing is saved and no file on disk changes. The tab that was active before the call is active again afterwards.
4. Log `[rename] <old> → <new>: <count> occurrences in <n> files (<k> opened); save the modified tabs to write them to disk`.
5. Opening files reads the disk, so it happens off the frame loop: `Shell` calls `RenameSymbol` from a goroutine and shows the returned error in the prompt.

- [ ] **Step 1: Write failing `lang` tests.**
  - `rename_test.go`:
    - `TestValidateSymbolName`: accepts `total`, `_x1`, `.loop`; rejects `""`, `1abc`, `a-b`, `rax`, `RAX`, `mov`.
    - `TestRenameEditsAcrossFiles`: `main.asm` defines and calls `helper`, `lib.inc` calls `helper` and has `; helper is here` and `db "helper"` → both files are edited, `count == 3`, the comment and the string are unchanged.
    - `TestRenameEditsRewritesQualifiedLocals`: renaming `_start` to `entry` in a file containing `_start:`, `.loop:`, `jmp _start.loop` yields `entry:` and `jmp entry.loop`, and `.loop:` is unchanged.
    - `TestRenameEditsLocalScope`: renaming `.loop` under `a:` leaves `.loop` under `b:` unchanged.
    - `TestRenameEditsRejectsCollision`: renaming `helper` to an existing `other` errors with `"other" is already defined at main.asm:9` and returns no edits.
    - `TestRenameEditsRejectsKindChange`: `.loop` → `done` and `helper` → `.helper` both error.
    - `TestRenameEditsNoSymbol`: an offset inside a comment errors with `no symbol at cursor`.
  - `lint_test.go`:
    - `TestUnreferencedLabels`: a file with `_start`, a called `used`, an uncalled `dead`, a data label read through `msg_len equ $ - msg`, and a `global exported` label reports only `dead`.
    - `TestUnreferencedLabelsFollowsIncludes`: an uncalled label in an included file is reported for the including document; a label in a file the document does not include is not.
    - `TestUnreferencedLabelsLocalScope`: `.done` used under `a:` and unused under `b:` reports only the one under `b:`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/lang -run 'TestValidateSymbolName|TestRenameEdits|TestUnreferencedLabels'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `rename.go` and `lint.go`. Count occurrences in one pass over each file's identifiers rather than calling `FindReferences` once per label.
- [ ] **Step 4: Run** the Step 2 command. Expected: PASS.
- [ ] **Step 5: Write failing app tests** in `internal/app/refactor_test.go` (real temp workspace, as in `disk_test.go`):
  - `TestRenameSymbolOpensAffectedFilesAsDirtyTabs`: with `main.asm` open and `lib.inc` closed, both are open tabs afterwards, both dirty and holding the new name; `main.asm` is still the active tab; `DocVersion` increased; both files on disk still hold the old name; the `[rename]` log line matches the format above with `(1 opened)`.
  - `TestRenameSymbolAbortsOnStaleDiskFile`: `lib.inc` is modified on disk after the index was built → error containing `changed on disk`; the `main.asm` tab text is unchanged and not dirty, `lib.inc` is not left open, and both files on disk are unchanged.
  - `TestRenameSymbolCollisionChangesNothing`.
  - `TestSymbolAt`: returns the identifier under the offset and false inside a comment.
  - In `app_test.go`: `TestBuildReportsUnreferencedLabel` — after a successful fake build of a document with an uncalled label, `Snapshot().Diagnostics` ends with a `SeverityWarning` whose `Message` is `label 'dead' is never referenced` and whose `Line` is the label's line, and the Console shows its `Row`.
- [ ] **Step 6: Implement** `refactor.go`, the `reportBuild` append (build the index from the open tabs and `diskAsmFiles` the controller already holds), the command row and JetBrains key.
- [ ] **Step 7: Write the failing UI test and implement the prompt.** `TestRenameSymbolPromptAppliesRename` in `lang_ui_test.go`: dispatching `CmdRenameSymbol` with the caret on a label opens the explorer's inline prompt prefilled with the symbol; typing a new name and `Enter` renames; an invalid name keeps the prompt open showing the error. Implement `ExplorerPanel.OpenRenameSymbolPrompt(docID string, runeOff int, current string)` beside `OpenRenamePrompt`, and the `Shell.dispatch` case.
- [ ] **Step 8: Docs.** `docs/shortcuts.md` row; `docs/tech-debt.md` entry "Rename leaves every affected file as an unsaved tab" (where: `internal/app/refactor.go`; ceiling: there is no Save All, so each tab is saved on its own, and until then a build that includes those files reads the old names from disk; a rename touching many files opens many tabs; upgrade path: a Save All command, or a preview list that applies and saves in one step); `CHANGELOG.md`.
- [ ] **Step 9: Run** `go test -race -tags novulkan ./internal/lang ./internal/app ./internal/ui/panels` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 10: Commit.**
  ```bash
  git add internal/lang internal/app internal/ui/panels docs CHANGELOG.md
  git commit -m "feat(lang,app,ui): workspace label rename and unreferenced-label warnings"
  ```

---

### Task 5: Column-Aligning Formatter

**Files:**
- Create: `internal/lang/format.go`, `internal/lang/format_test.go`, `internal/lang/testdata/format/nasm.in.asm`, `nasm.golden.asm`, `gas.in.s`, `gas.golden.s`
- Modify: `internal/app/refactor.go`, `internal/app/refactor_test.go`, `internal/app/commands.go`, `internal/app/keymaps.go`
- Modify: `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Docs: `docs/shortcuts.md`, `docs/configuration.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes (Task 4): `replaceContentLocked`.
- Produces:
  ```go
  // internal/lang/format.go
  type FormatOptions struct {
      TabWidth int  // config editor.tab_width; values < 1 mean 4
      SoftTabs bool // config editor.soft_tabs: indent with spaces instead of a tab
  }
  // FormatSource aligns labels, mnemonics, operands and trailing comments. It
  // never changes a token's text and is idempotent.
  func FormatSource(src string, opts FormatOptions) string

  // internal/app/refactor.go
  // FormatDocument formats open tab id in place and reports whether the text changed.
  func (c *Controller) FormatDocument(id string) bool
  ```
- Produces command `CmdFormatDocument CommandID = "edit.formatDocument"`, title `Format Document`, default key `Shift+Alt+F`, JetBrains key `Ctrl+Alt+L`.

**Formatting rules** (one indent = a tab, or `TabWidth` spaces when `SoftTabs`; "column" is 0-based after expanding tabs to `TabWidth`):
1. Split each line into label, statement and comment with the existing `parseLabelDef` and `splitCodeAndComment`; quoted strings are opaque.
2. Trailing whitespace is removed; blank lines are kept; the file ends with exactly one newline.
3. A label starts at column 0 and keeps its text, colon included or absent as written.
4. A statement on a line with no label: if the original line started at column 0 it stays at column 0 (section, `global`, `%include`, preprocessor and macro lines keep the author's choice); otherwise it gets exactly one indent.
5. A statement after a label on the same line starts at the indent column when the label is shorter than the indent, otherwise one space after the label.
6. Inside a statement, the first word (mnemonic or directive) is padded with spaces to 8 columns, with at least one space before the operands; a statement with no operands gets no padding.
7. Commas outside strings are followed by exactly one space and preceded by none.
8. A trailing comment starts at column 40 when the code is at most 39 columns wide, otherwise one space after the code.
9. A comment-only line keeps column 0 if it was there; otherwise it gets one indent.

Worked example (`SoftTabs: true`, `TabWidth: 4`); input:
```
section .data
msg:   db "a, b",10 ; text
section .text
global _start
_start:
mov rax,1        ; write
  .loop: dec rcx
	jnz   .loop
    ; done
    syscall
```
output:
```
section .data
msg: db      "a, b", 10                 ; text
section .text
global  _start
_start:
mov     rax, 1                          ; write
.loop: dec     rcx
    jnz     .loop
    ; done
    syscall
```
(`mov rax,1` started at column 0, so rule 4 keeps it there; `.loop:` is 6 columns, longer than the indent, so rule 5 gives one space.)

- [ ] **Step 1: Write failing tests** in `internal/lang/format_test.go`:
  - `TestFormatSourceWorkedExample`: the input above produces the output above, byte for byte.
  - `TestFormatSourceGolden`: each `testdata/format/*.in.*` formats to its `.golden.*` (NASM file: macros, `%include`, `times`, `equ`, local labels; GAS file: `.intel_syntax noprefix`, `.globl`, `.ascii` with commas and `;` inside the string, `#` comments). Write the inputs by hand and the goldens by applying the nine rules by hand.
  - `TestFormatSourceIdempotent`: `FormatSource(FormatSource(x)) == FormatSource(x)` for every fixture.
  - `TestFormatSourceHardTabs`: with `SoftTabs: false` an indented instruction starts with exactly one `\t`.
  - `TestFormatSourceKeepsStringsAndTokens`: `db "a,b;c",'x'` keeps both literals intact; the sequence of non-whitespace bytes in every fixture is unchanged by formatting.
  - `TestFormatSourceEmptyAndNoTrailingNewline`: `""` → `""`; `"ret"` → `"ret\n"`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/lang -run TestFormatSource`. Expected: FAIL (undefined `FormatSource`).
- [ ] **Step 3: Implement** `FormatSource`.
- [ ] **Step 4: Run** the Step 2 command. Expected: PASS.
- [ ] **Step 5: Write failing app and UI tests.** `TestFormatDocumentReplacesContent` (`refactor_test.go`): an unformatted open tab becomes dirty with formatted text and a higher `DocVersion`, using `cfg.Editor.TabWidth` and `SoftTabs`; an already formatted tab returns `false` and is not marked dirty. In `shortcuts_test.go`: `CmdFormatDocument` dispatch formats the loaded tab.
- [ ] **Step 6: Implement** `FormatDocument`, the command row, the JetBrains key and the `Shell.dispatch` case (flush the editor's text to the controller before formatting, as `CmdFileSave` does).
- [ ] **Step 7: Docs.** `docs/shortcuts.md` row; in `docs/configuration.md` note under `editor.tab_width` / `editor.soft_tabs` that Format Document uses them and list the nine rules briefly; `CHANGELOG.md`.
- [ ] **Step 8: Run** `go test -tags novulkan ./internal/lang ./internal/app ./internal/ui/panels` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 9: Commit.**
  ```bash
  git add internal/lang internal/app internal/ui/panels docs CHANGELOG.md
  git commit -m "feat(lang,app,ui): column-aligning Format Document"
  ```

---

### Task 6: Inline Machine-Code Bytes from Assembler Listings

**Files:**
- Create: `internal/toolchain/listing.go`, `internal/toolchain/listing_test.go`, `internal/toolchain/testdata/listing/nasm.lst`, `nasm.asm`, `gas.lst`, `gas.s`
- Modify: `internal/toolchain/toolchain.go` (`BuildResult`), `internal/toolchain/gas_linux.go`, `internal/toolchain/nasm_linux.go`, `internal/toolchain/toolchain_linux_test.go`
- Create: `internal/app/listing.go`, `internal/app/listing_test.go`
- Modify: `internal/app/app.go`, `internal/app/diagnostics.go` (`reportBuild`), `internal/app/workspace_actions.go` (`UpdateTabContent`), `internal/app/commands.go`
- Create: `internal/ui/panels/listing_gutter.go`, `internal/ui/panels/listing_gutter_test.go`
- Modify: `internal/ui/panels/editor.go`, `internal/ui/panels/shell.go`
- Docs: `docs/shortcuts.md`, `docs/tech-debt.md`, `CHANGELOG.md`

**Interfaces:**
- Produces in `internal/toolchain`:
  ```go
  // BuildResult gains: ListingPath string // assembler listing inside WorkDir; "" on failure
  // ParseListing maps 1-based lines of source to the bytes the assembler emitted
  // for them. Lines that emit nothing are absent.
  func ParseListing(kind Kind, listing, source string) map[int][]byte
  ```
- Assembler flags added in `buildELF64` (listing at `filepath.Join(workDir, "main.lst")`): NASM `-l <path>`; GAS `-aln=<path> --listing-lhs-width=4 --listing-cont-lines=8`.
- `ParseListing` rules:
  - Rows are matched in order. A row belongs to `source` line N only when N is greater than the last line already matched, **and** the row's source text equals line N of `source` after trimming trailing whitespace on both. This rejects GAS include rows (their numbering restarts at 1) and any stale listing.
  - NASM rows carrying a `<N>` depth marker are attributed to the most recent depth-0 line (the `%include` or macro invocation) when they follow a macro invocation, and dropped when they follow a `%include` line.
  - Continuation rows (NASM: previous row's hex ends with `-`; GAS: row with a line number and no address) append to the same line.
  - NASM relocation brackets `(…)` and `[…]` are stripped and their hex digits kept; a `<rep Nh>` suffix keeps the bytes printed before it once.
- Produces in `internal/app`:
  ```go
  func (c *Controller) ToggleListing()
  // StateSnapshot gains:
  //   ShowListing bool
  //   Listing     map[int][]byte // active document, 1-based line; nil unless it is
  //                              // the last built document and unedited since that build
  ```
  `CmdToggleListing CommandID = "view.toggleMachineCode"`, title `Toggle Machine-Code Bytes`, key `""`. `ShowListing` defaults to `false` and is not persisted.
- Produces `type ListingGutter struct` implementing the gvcode gutter provider like `CoverageGutter`: `ID() "asm-listing"`, a priority that places it between the line numbers and the text, width 0 when hidden or empty. Each line shows its bytes as uppercase hex pairs separated by spaces, at most 8 bytes, a longer run ending in `…`. Font from `config.SectionEditor`; color from the palette token the line numbers use.

- [ ] **Step 1: Write failing parser tests** in `internal/toolchain/listing_test.go`. Create the fixtures by assembling `nasm.asm` (with a `%include`, a macro invocation, a 10-byte `mov rdi, 0x1122334455667788`, `times 4 db 0`, a `lea rsi, [rel msg]`) and `gas.s` (with a 10-byte `movabs`, a 30-byte `.ascii`, an `.include`) using the flags above and committing the `.lst` output.
  - `TestParseListingNASM`: the `mov rdi` line maps to `48 BF 88 77 66 55 44 33 22 11` (continuation joined); the `lea` line maps to 7 bytes; the `times` line maps to `00`; a label-only line is absent.
  - `TestParseListingGAS`: the `movabs` line maps to its 10 bytes; the `.ascii` line maps to all 30 bytes.
  - `TestParseListingMacroBytesGoToInvocation`: the NASM line invoking the macro maps to the macro body's bytes.
  - `TestParseListingSkipsIncludedAndMismatchedLines`: no line of the main source maps to bytes of the included file (NASM and GAS); parsing a listing against a source whose line 8 was edited yields no entry for line 8.
  - `TestParseListingEmpty`: `""` → empty map, no panic; a truncated row is ignored.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/toolchain -run TestParseListing`. Expected: FAIL (undefined `ParseListing`).
- [ ] **Step 3: Implement** `ParseListing`, the flags and `ListingPath`. Add `TestBuildWritesListing` to `toolchain_linux_test.go`: a GAS and a NASM build each leave a non-empty `ListingPath` that `ParseListing` turns into at least one entry, and `Cleanup` removes it.
- [ ] **Step 4: Run** `go test -tags novulkan ./internal/toolchain`. Expected: PASS.
- [ ] **Step 5: Write failing app tests** in `internal/app/listing_test.go`:
  - `TestListingPublishedAfterBuild`: after a successful build of the active document (fake backend writing a listing file) with `ToggleListing()` on, `Snapshot().Listing` holds the parsed lines.
  - `TestListingClearedOnEdit`: `UpdateTabContent` with different text makes `Snapshot().Listing` nil; the same text does not.
  - `TestListingOnlyForBuiltDocument`: switching to another tab gives nil; switching back restores it.
  - `TestListingClearedOnFailedBuild`.
- [ ] **Step 6: Implement** `listing.go`: read and parse the listing in the build worker before taking `c.mu` (never under the lock), store it with the built document ID and the built text, clear it in `UpdateTabContent` when the text differs.
- [ ] **Step 7: Write the failing gutter test and implement.** `TestListingGutterFormatsBytes` in `listing_gutter_test.go`: 3 bytes render `48 FF C3`; 10 bytes render the first 8 pairs then `…`; `Width` is 0 when `ShowListing` is false or `Listing` is empty. Register the provider in `editor.go`, feed it from the snapshot each frame, add the `Shell.dispatch` case.
- [ ] **Step 8: Docs.** `docs/shortcuts.md` row; `docs/tech-debt.md` entry "Machine-code bytes cover the built file only" (ceilings: include files show no bytes; GAS data longer than 144 bytes is truncated by the assembler; the column disappears on the first edit until the next build; upgrade path: per-file listings keyed by include path); `CHANGELOG.md`.
- [ ] **Step 9: Run** `go test -race -tags novulkan ./internal/toolchain ./internal/app ./internal/ui/panels` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 10: Commit.**
  ```bash
  git add internal/toolchain internal/app internal/ui/panels docs CHANGELOG.md
  git commit -m "feat(toolchain,app,ui): machine-code bytes gutter from assembler listings"
  ```

---

### Task 7: Exit Check, Roadmap & Close-Out

**Files:**
- Modify: `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `README.md`, `CHANGELOG.md`, `docs/tech-debt.md`

**Interfaces:**
- Consumes: everything above. Produces no code.

- [ ] **Step 1: Run the full gates.** `make ci` and `make gdb-matrix`. Expected: both PASS with zero skipped tests.
- [ ] **Step 2: Run the 9a exit check by hand** in the built IDE (`make run`) on a NASM workspace with one include file, and note the result of each line in the commit body:
  1. Single-step through a function that changes `rbx` without restoring it: the ABI banner and an `[abi]` Console line name `rbx`; after `Continue` to a breakpoint inside a called function, the Console says checks are paused.
  2. `Alt+F9` on a loop line: set condition `$rcx == 1`, save, `F5` stops with `rcx == 1`. Add a log message, `F5` prints it without stopping. `Ctrl+F9` shows `◆` and the line no longer stops.
  3. A log message `{nosuch}` pauses the program with a `logpoint failed` line; `F5` continues.
  4. `F2` on a label used in a closed include file opens that file as a tab and renames in both; both tabs are unsaved and the files on disk are unchanged until saved; renaming to an existing label is refused with nothing changed and no tab opened.
  5. A build lists an uncalled label as a warning with a gutter `▲`.
  6. `Shift+Alt+F` formats the file; a second press changes nothing.
  7. `Toggle Machine-Code Bytes` shows bytes after a build and hides them on the first edit.
- [ ] **Step 3: Update the roadmap.** Under "Milestone 9", add one line: `*Planned as 9a (ABI checker, breakpoint pipeline, refactoring and listings — complete <date>) and 9b (headless snapshots, testcase runner and grader, size report).*` Add to Research Constraints §1 the logpoint ruling (argument failure stops the thread with no `*stopped`; the engine synthesizes a `logpoint-error` stop) and any GDB version `make gdb-matrix` showed to differ. Mark Milestone 9 `— **Complete (<date>)**` only if the 9b plan's close-out commit is already on the branch; otherwise leave the heading as it is.
- [ ] **Step 4: Update `README.md`** feature list with one line per feature, linking to `docs/shortcuts.md` rather than repeating keys. Confirm `docs/tech-debt.md` has the entries from Tasks 4 and 6 plus "ABI checker only sees single-stepped calls" (where: `internal/debug/shadow_stack.go`; ceiling: `Continue`, Run to Cursor, reverse execution and GDB console commands clear the shadow stack, so calls made during them are not checked, and the toggle is not persisted; upgrade path: breakpoints on `call`/`ret` while running).
- [ ] **Step 5: Commit.**
  ```bash
  git add docs README.md CHANGELOG.md
  git commit -m "docs: record Milestone 9a completion and the 9a/9b plan split"
  ```
