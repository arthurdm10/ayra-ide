# Recording Refusals Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When GDB cannot record an instruction, recording ends with a clear reason and the program can still run, instead of stopping silently, hanging on "Running…", or needing a restart.

**Architecture:** GDB reports a refusal in three different ways, so the engine handles each one. Before any forward resume, a guard looks at the bytes of the next instruction and ends the recording first if GDB would refuse it. A refusal in the middle of a run is handled where it surfaces: at the `*stopped` record, or, when GDB sends nothing, by asking `-thread-info`. All changes are in `internal/debug`.

**Tech Stack:** Go 1.27, GDB/MI3 (GDB 12–18), testify.

**Spec:** the entries "Rec stops at instructions GDB cannot record" and "Unrecordable instructions are guarded from a known list" in `docs/tech-debt.md`, and "What GDB does" below.

## What GDB does

Measured on GDB 12.1 and 18.1 (parts also on 15.1, 16.3, 17.1) with `mi-async on`.

| Case | When | GDB sends | Afterwards |
|---|---|---|---|
| **A. Mid-run** | the refused instruction is reached while running | refusal text, then `*stopped` with `signal-name="0"` | usable after `record stop` |
| **B. At resume** | the program is already stopped on it | `^running`, refusal text, then `^error` | see below |
| **C. Internal resume** | GDB resumes by itself: stepping off a breakpoint, `next` over a call, a false breakpoint condition | refusal text, then **nothing** | see below |

After B or C the session is **stuck** (no later command resumes it) in two cases:

1. **The instruction is VEX-encoded, on GDB 16+.** `i386_record_vex` ends with `SCOPE_EXIT { set_internal_state (THREAD_INT_RUNNING) }`, so the thread stays marked as running. `-thread-info` says `state="running"` and registers cannot be read.
2. **An enabled breakpoint is on the instruction**, for any instruction and version. `-thread-info` says `stopped`, but the next Continue never reports back.

No command tried gets a stuck session back (`record stop`, interrupt, deleting breakpoints, `jump`, `stepi`). Ending the recording *before* the resume always works.

Other facts the tasks rely on:

- GDB 12–15 refuse every VEX instruction. GDB 16+ accept exactly the opcode bytes with a `case` label in `i386_record_vex`. This matched every opcode measured on 16.3 and 18.1, except `0x67`, which 18.1 accepted without a label. The sets are nested.
- `lahf` (`9f`) and `sahf` (`9e`) are refused by every version measured (12, 15, 16, 18).
- A refusal prints a specific line (`Process record does not support …`), then `Process record: failed to record execution log.` A write to an invalid address prints only the second.
- GDB 12 also words one refusal as `Process record and replay target doesn't support syscall number 318`.
- AVX-512 instructions (prefix `62`) are refused by every version measured, without marking the thread as running.
- At the exit syscall GDB prints `Process record: inferior program stopped.` This is not a refusal, because the log is intact, but it comes from the same call and reaches the engine in the same three ways. A breakpoint just before the `syscall` gives case C (silent). A breakpoint on it leaves the session stuck after one Continue, even with `record stop`. Without a breakpoint there, turning Rec off and continuing works.
- `-thread-info`, sent once the refusal text is seen, is answered after any `*stopped` or `^error` for that refusal. An equivalent `echo` held in 72 of 72 runs.
- `$_gdb_major` evaluates on GDB 12 and 18.

## Out of scope

- **Making `io64` macros recordable.** They use `lahf`, so Rec still ends at the first macro that does. This plan makes it say so and keeps the program running.
- **Recovering a stuck session.** The message asking for a restart stays, for the cases the guard cannot see.
- **Guarding commands typed in the GDB console.** The guard cannot tell `p $rax` from `continue`, and must not end a recording for the first.

## Global Constraints

- `internal/debug` must not import `gioui.org` or `github.com/oligo/gvcode`.
- Use the `use-modern-go` skill before editing `.go` files.
- Tests use testify only; no `t.Error*`, `t.Fatal*` or `t.Fail*`. No message argument that can panic.
- GDB integration tests in `internal/debug` have `GDB` in the function name. A skipped test fails `make gdb-matrix`.
- No comment starts with `ponytail:`.
- Commit messages end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

## Review Focus

1. **Breakpoint just before a refused instruction, then Continue** (case C): must stop with a reason, never stay on "Running…". Task 4.
2. **A refused stop republished by pressing Rec or by an edit:** must not turn into an "entry" stop. Task 3.
3. **RIP moved onto or off a refused instruction with `set $rip` in the GDB console:** the guard must use the new RIP. Task 2.
4. **Recording up to the exit, including with a breakpoint on or just before the exit `syscall`:** no hang, and the log survives so the user can step back from the end. Tasks 3 and 4.
5. **A write to an invalid address while recording:** the next Continue must reach the real SIGSEGV and its explanation. Task 3.

---

### Task 1: Know what GDB refuses

**Files:**
- Modify: `internal/debug/record.go` (replaces `unrecordableInsn`; `isRecordUnsupportedMsg`)
- Test: `internal/debug/record_test.go`

**Interfaces:**
- Produces: `func recordRefuses(insn []byte, gdbMajor int) bool`
- Produces: `func recordRefusalText(prev, line string) string`, the better of two GDB lines
- Produces: `func isRecordExitMsg(s string) bool`, matching `inferior program stopped`
- `unrecordableInsn` stays until Task 2 removes its caller.

- [ ] **Step 1: Write the failing tests**

`TestRecordRefuses`, a table over `(bytes, major) → want`:

| Instruction | Bytes | Major | Want |
|---|---|---|---|
| `lahf`, `sahf` | `9f`, `9e` | 12, 18 | true |
| `vfmadd213ps ymm0,ymm1,ymm2` | `c4 e2 75 a8 c2` | 12, 16, 18, 19 | true |
| `vaddps ymm0,ymm1,ymm2` | `c5 f4 58 c2` | 15 | true |
| same | `c5 f4 58 c2` | 16, 17, 18, 19 | false |
| `vmovaps ymm0,ymm1` | `c5 fc 28 c1` | 16 | true |
| same | `c5 fc 28 c1` | 17, 18 | false |
| `mulx eax,ebx,ecx` | `c4 e2 63 f6 c1` | 16 / 17 | true / false |
| `shlx eax,ebx,ecx` | `c4 e2 71 f7 c3` | 17 / 18 | true / false |
| `vmovaps ymm0,fs:[rax]` | `64 c5 fc 28 00` | 16 / 18 | true / false |
| `vaddps zmm0,zmm1,zmm2` | `62 f1 74 48 58 c2` | 12, 18 | true |
| `vaddps ymm0,ymm1,ymm2`, version unknown | `c5 f4 58 c2` | 0 | true |
| `add rax,1` | `48 83 c0 01` | 18 | false |
| empty, `c5`, `c4 e2 75` | (truncated) | 18 | false |

`TestRecordRefusalText`:

```go
const specific = "Process record does not support instruction 0x9f at address 0x401002."
const generic = "Process record: failed to record execution log."
assert.Equal(t, specific, recordRefusalText("", specific+"\n"))
assert.Equal(t, specific, recordRefusalText(specific, generic+"\n"), "the generic line replaced the reason")
assert.Equal(t, specific, recordRefusalText(generic, specific+"\n"))
assert.Equal(t, generic, recordRefusalText("", generic+"\n"))
```

In `TestRecordStreamMatchers` add for `isRecordUnsupportedMsg`: `Process record and replay target doesn't support syscall number 318` is true, and `Process record: inferior program stopped.` is false. `isRecordExitMsg` is the opposite for the second.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan -count=1 -run 'Record' -skip GDB ./internal/debug`
Expected: build failure, `undefined: recordRefuses`.

- [ ] **Step 3: Implement**

`recordRefuses`: skip prefix bytes `26 2e 36 3e 64 65 67`. `9e`, `9f` and `62` are refused. For `c5` the opcode is the byte at +2, for `c4` at +3; anything truncated is false. Below major 16 every VEX instruction is refused; from 16 on, those whose opcode is not in the set for that version. Versions above 18 use the 18 set. An unknown version is 0, so it counts as below 16.

Opcode sets, each including the one before:

```text
16: 58 59 60 61 62 68 69 6a 6c-6f 74-79 7e 7f d6 d7 eb ef
17: 00 01 02 04 05 06 0c 0d 0e 10-1a 20 21 22 28-2f 36 38 39 40 46 4a 4b 4c 57
    5a-5f 63 6b 70-73 c4 c5 c6 d0-d5 db df e1 e2 e4 e5 e6 f1-f4 f6 fc fd fe
18: f0 f5 f7
```

Ranges are hexadecimal and inclusive. Totals to assert in the test: 24, 100 and 103. The doc comment states the source (`i386_record_vex` in GDB's `i386-tdep.c`), that a missing opcode only ends a recording early, and that `0x67` is left out because the source has no label for it.

- [ ] **Step 4: Run the tests and see them pass**

Run: the command from Step 2. Expected: PASS.

- [ ] **Step 5: Commit**

`feat(debug): tell which instructions GDB refuses to record`

---

### Task 2: End the recording before every resume GDB would refuse

**Files:**
- Modify: `internal/debug/record_gdb.go` (`stopRecordingBeforeUnrecordable`), `internal/debug/gdb_mi.go` (`runExec`, `gdbSession`), `internal/debug/record.go` and `record_test.go` (delete `unrecordableInsn` and its test)
- Test: `internal/debug/gdb_mi_linux_test.go` (`TestGDBEngineRecordAVXAndUnsupported`)

**Interfaces:**
- Consumes: `recordRefuses` (Task 1)
- Produces: `func (s *gdbSession) gdbMajor(ctx context.Context) int`, 0 when unknown

- [ ] **Step 1: Write the failing tests**

- Replace `unsupported_fma_via_continue_degrades` with `resuming_on_an_fma_is_guarded`. The program is `nop; vfmadd213ps ymm0,ymm1,ymm2; nop`, then exit(0). Subtests start stopped on the FMA with Rec on and use `Continue` (expect `EventExited`), Run to Cursor to the following `nop`, and `NextInstruction` (both expect a stop past the FMA, `RecordReadOnly`, and a message containing `vfmadd213ps` and `before it ran`). None may return `ErrRecordUnsupported`.
- `TestGDBRecordGuardWithBreakpointOnRefusedInstruction`, for `lahf` and the FMA: breakpoint on the instruction, Rec on, Continue to it, Continue again. Expect `EventExited`.
- `TestGDBRecordGuardFollowsEditedRIP`: `nop; lahf; nop; nop`, Rec on at the first `nop`. Set RIP to the `lahf` with `EvalConsole("set $rip = 0x…")` (`WriteRegister` refuses RIP), wait for the republished stop, and step: `RecordReadOnly`. In a second session step onto the `lahf`, set RIP past it the same way and step: still `RecordFull`.
- Keep `supported_avx_reverses` unchanged. It proves the guard does not end recordings GDB can make, and that the message still contains `does not support` on GDB 12–15.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan -count=1 -run 'TestGDBEngineRecordAVX|TestGDBRecordGuard' ./internal/debug`
Expected on GDB 16+: the FMA `Continue` subtest fails with a read-only stop at the FMA; the breakpoint test times out.

- [ ] **Step 3: Implement**

- `gdbMajor`: evaluate `$_gdb_major` with `-data-evaluate-expression` the first time and keep the result in the session.
- The guard takes the instruction from `s.lastSnap` (the `Disasm` line whose `Address` is `RIP`), not `lastInsnText`, which a republished stop does not update.
- `runExec` calls it for every command that is not `backward`, not only single steps.
- Message: `GDB cannot record <mnemonic> (it does not support this instruction); recording stopped before it ran; ` + `readOnlySuffix`.
- Move the misplaced `degradeUnsupported` doc comment back above its function.

- [ ] **Step 4: Run the tests and see them pass**

Run: the command from Step 2, then `go test -tags novulkan -count=1 -run 'GDB.*(Record|Reverse)|TestRecord' ./internal/debug`. Expected: PASS.

- [ ] **Step 5: Commit**

`fix(debug): stop recording before any resume GDB would refuse`

---

### Task 3: Explain a recorded run that stops early (case A)

**Files:**
- Modify: `internal/debug/gdb_mi.go` (`runEvents` `*stopped` branch, `handleRecord`, `runExec`), `internal/debug/record.go`, `internal/debug/record_gdb.go` (`degradeUnsupported`), `internal/debug/debug.go` (`ErrRecordedExit`, `StopReason` comment)
- Test: `internal/debug/record_test.go`, `internal/debug/gdb_mi_linux_test.go`

**Interfaces:**
- Consumes: `recordRefusalText` (Task 1)
- Consumes: `isRecordExitMsg` (Task 1)
- Produces: session flag `sawRecordExit atomic.Bool`, set by `handleRecord` and reset by `runExec`; `const recordExitText`
- Produces: `var ErrRecordedExit` in `debug.go`, whose text is `recordExitText`
- Produces: `func recordStopLine(line string) string`, which rewrites a signal-0 `*stopped` record to `reason="record-stopped"` without `signal-name` or `signal-meaning`, and returns other records unchanged

- [ ] **Step 1: Write the failing tests**

`TestRecordStopLine`: a signal-0 line gives `stopReason` = `record-stopped` and keeps `addr`, `fullname` and `line`; a SIGSEGV line and an `end-stepping-range` line come back unchanged.

`TestGDBRecordStopsMidRun`, program `nop; nop; lahf; nop` then exit(0), Rec on, Continue:

```go
require.Equal(t, RecordReadOnly, stop.Record.Mode)
assert.Contains(t, stop.Record.Message, "does not support instruction 0x9f")
assert.Equal(t, "record-stopped", stop.StopReason)
assert.Empty(t, stop.Signal)
assert.Contains(t, stop.CurrentInsn, "lahf")
```

Then press Rec on and off again: no republished stop has `StopReason` `entry`. Continue: `EventExited`.

`TestGDBRecordInvalidWrite`, program `nop; nop; mov [16], rax`, Rec on, Continue: `RecordReadOnly`, and the message contains `may use an invalid address`. Continue again: `Signal` is `SIGSEGV` and `Crash` is not nil.

`TestGDBRecordReachesExit`, program `mov rax,1; add rax,2; mov eax,60; xor edi,edi; syscall`, Rec on, Continue: stopped at the `syscall`, `RecordFull`, `StopReason` `record-stopped`, and an `EventOutput` containing `about to exit`. `Continue` and `StepInstruction` there return `ErrRecordedExit`, and the session is not left running. `ReverseStepInstruction` then succeeds. Step forward again, turn Rec off and Continue: `EventExited`. Run it once as is, and once with a breakpoint on the `syscall`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan -count=1 -run 'TestRecordStopLine|TestGDBRecord(Stops|Invalid|Reaches)' ./internal/debug`
Expected: `undefined: recordStopLine`; with a stub, mode `full` and reason `entry`.

- [ ] **Step 3: Implement**

- `handleRecord` stores `recordRefusalText(s.recordUnsupMsg, rec.Text)`.
- In the `*stopped` branch, while the mode is `RecordFull` and the signal is `0`: if `sawRecordUnsup.Swap(false)`, call `degradeUnsupported` and emit `[record] ` + its message. If `sawRecordExit.Swap(false)` instead, keep recording and emit `[record] ` + `recordExitText`, which is `The program is about to exit. Step backward to look at the run, or turn Rec off and Continue to let it finish.` In both cases publish `recordStopLine(rec.Line)`, so later republishes of `lastStop` keep the reason. The real entry stop comes before Rec can be on, so it is untouched.
- `runExec`, for a command that is not `backward` while the mode is `RecordFull`: if the instruction at RIP is `0f 05` and RAX is 60 or 231, return `ErrRecordedExit` before sending anything, the way `ErrReplayEnd` is returned. This is what keeps a breakpoint on the `syscall` from locking the session.
- `degradeUnsupported` words the generic line as `GDB could not record this instruction, which may use an invalid address`.
- Add `"record-stopped"` to the `StopReason` comment.

- [ ] **Step 4: Run the tests and see them pass**

Run: the command from Step 2. Expected: PASS.

- [ ] **Step 5: Commit**

`fix(debug): say why a recorded run stopped early`

---

### Task 4: Report the refusals GDB is silent about (case C)

**Files:**
- Modify: `internal/debug/gdb_mi.go` (`runEvents` `&` branch, `runExec` and `^error` claims, `logpointStopRecord`), `internal/debug/mi.go` (`hasPendingStop`), `internal/debug/record_gdb.go` (`republishAfterRecordFailure`)
- Test: `internal/debug/breakpoint_test.go`, `internal/debug/gdb_mi_linux_test.go`

**Interfaces:**
- Consumes: `degradeUnsupported`, `[record]` output (Task 3)
- Produces: `func threadStopRecord(threadInfo, reason string) (string, bool)`, replacing `logpointStopRecord(threadInfo)`; logpoints pass `"logpoint-error"`
- Produces: `func (c *miConn) hasPendingResult() bool`, true when a `*stopped` or an `^error` is queued
- Produces: `func (s *gdbSession) recoverSilentRefusal() bool`, true when it published a stop

- [ ] **Step 1: Write the failing tests**

`TestGDBRecordSilentRefusal`. The refused instruction is `lahf` or the FMA, and each case waits at most 10 seconds for a stop:

| Subtest | Setup | Expect for `lahf` | Expect for the FMA |
|---|---|---|---|
| `after_breakpoint` | breakpoint on the `nop` before it; Continue twice | stop at the `lahf`, `record-stopped`, `RecordReadOnly`; next Continue exits | `RecordReadOnly`; usable, or `ErrRecordUnsupported` |
| `next_over_call` | `NextInstruction` over a call to a function that starts with it | same | same |
| `false_condition` | breakpoint on it with condition `$rax==12345` | `RecordReadOnly`; next Continue returns `ErrRecordUnsupported` | same |

For the FMA the test requires a usable session on GDB 12–15 and `ErrRecordUnsupported` on 16+, using `eng.currentSession().gdbMajor`. In every stuck case an `EventOutput` contains `stop and restart the debug session`.

`TestGDBRecordSilentExit`: breakpoint on the instruction before the exit `syscall`, Rec on, Continue twice. Expect a stop at the `syscall` with `RecordFull`, `record-stopped` and the exit message; a reverse step succeeds.

`TestGDBRecordBreakpointOnInvalidWrite`: breakpoint on `mov [16], rax`, Rec on, Continue twice. The guard cannot foresee this one, so expect a `RecordReadOnly` stop, the restart message, and then `ErrRecordUnsupported` from Continue.

Update `breakpoint_test.go` for the new `threadStopRecord` signature, with one case for reason `record-stopped`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan -count=1 -run 'TestGDBRecord(Silent|BreakpointOn)|Logpoint' ./internal/debug`
Expected: build failure for `threadStopRecord`; with that in place, each subtest times out waiting for a stop.

- [ ] **Step 3: Implement**

- `recoverSilentRefusal` runs after the `&` text is emitted, when `sawRecordUnsup` or `sawRecordExit` is set and the session is running. It runs before `recoverFailedLogpoint`, which is skipped if this one published a stop; otherwise a refused instruction with a logpoint would be reported as `logpoint-error`. As `recoverFailedLogpoint` does, it sends `-thread-info`; if `hasPendingResult()` it returns and leaves the refusal to that record. Otherwise it claims the refusal, degrades, emits the `[record]` line and publishes the stop.
- **One owner per refusal:** the `*stopped` branch, the `^error` branch, `runExec` and `recoverSilentRefusal` all claim it with `sawRecordUnsup.Swap(false)`. Only the winner degrades and publishes. `sawRecordExit` is claimed the same way; its winner emits `recordExitText`, publishes `record-stopped` and keeps recording.
- If the thread is stopped, publish `threadStopRecord(line, "record-stopped")`, so registers and RIP are current. If it is marked running, replay the cached snapshot as today.
- The session is `wedged` when the thread is marked running, **or** when `breakpointAddrs()` contains the refused address. Put that decision in one helper that `republishAfterRecordFailure` also uses. In the second case registers are readable, so publish the real stop and then the restart message.

- [ ] **Step 4: Run the tests and see them pass, also under the race detector**

Run in parallel:
`go test -tags novulkan -count=3 -run 'TestGDBRecord|Logpoint' ./internal/debug` and
`go test -race -tags novulkan -count=1 -run 'TestGDBRecord|TestGDBEngineRecord|Logpoint' ./internal/debug`
Expected: PASS, no races.

- [ ] **Step 5: Commit**

`fix(debug): report a recording refusal GDB is silent about`

---

### Task 5: Prove it with io64, document it, check every GDB

**Files:**
- Test: `internal/debug/gdb_mi_linux_test.go`
- Modify: `docs/debugging.md`, `docs/tech-debt.md`, `CHANGELOG.md`

- [ ] **Step 1: Write the io64 test**

`TestGDBRecordThroughIO64Macro`, for GAS and NASM, set up like `TestGDBStepThroughIO64Macro`: `mov rbx, 42`, `PRINT_DEC rbx`, `NEWLINE`, exit(0). With Rec on, Continue until the program exits, at most 5 times. Expect at least one `RecordReadOnly` stop whose message contains `0x9f`, then exit code 0, and never `ErrRecordUnsupported`. It should pass at once; if it does not, an earlier task is incomplete.

- [ ] **Step 2: Write the docs**

- `docs/debugging.md`: a section "Recording with Rec" before "Record and Replay (rr)". It covers what Rec does and its instruction cap; that GDB cannot record some instructions (`lahf` in the `io64` macros, many AVX instructions, all of AVX on GDB 12–15); that recording then ends with the reason in the Console and the History tab while the program can continue; that pressing Rec again past the instruction starts a new recording; the stop before exit; and rr as the alternative.
- `docs/tech-debt.md`: replace both entries with one, "Rec ends at instructions GDB cannot record". Ceilings: `io64` macros end the recording; the opcode sets are copied from GDB's source, and newer versions use GDB 18's; a session still needs a restart after a silent refusal of a VEX instruction on GDB 16+, after a Continue from a breakpoint on a refused instruction the guard does not know (a write to an invalid address, `aesenc`, `movbe`), or after such a resume typed in the GDB console. Upgrade paths: macros that keep the flags without `lahf`; GDB fixing `i386_record_vex`.
- `CHANGELOG.md`, `[Unreleased]`, under Fixed: Rec now gives GDB's reason when it cannot record an instruction, no longer stays on "Running…", and no longer forces a restart when you continue from an AVX instruction it cannot record.

- [ ] **Step 3: Run the full checks**

Run in parallel: `make vet`, `make lint`, `make test-fast`. Then `make test-fast RACE=1`, and `make gdb-matrix`, which is required because `internal/debug` changed.
Expected: all pass, and the matrix prints `PASS` for GDB 12–18.

- [ ] **Step 4: Try it in the app**

Run a program with `PRINT_DEC`, press Rec, then Continue. The Console and History tab give the reason, the button reads `Rec RO`, and Continue finishes the program.

- [ ] **Step 5: Commit**

`docs(debug): describe what Rec cannot record`
