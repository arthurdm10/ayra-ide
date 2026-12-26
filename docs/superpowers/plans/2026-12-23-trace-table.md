# Trace Table Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pick a source line and a few registers, flags or memory operands, run the program, and get one table row per time the line is reached, without the program stopping.

**Architecture:** A trace is one more source breakpoint in the set the controller already sends to the engine: a GDB `dprintf` that prints a tagged line of hex values. The engine recognizes those lines and emits them as `EventTrace` instead of console text. `internal/app` compiles the columns, collects a bounded list of rows and shares it with a new **Trace** inspector tab.

**Tech Stack:** Go 1.27.5 (stdlib only, no new module), Gio, GNU GDB 12–18 (MI3), GNU `as` + `ld`, NASM.

**Spec:** none was written. "Design Decisions" below stands in for it.

## Design Decisions

```
┌ Trace ─────────────────────────────────────────┐
│ main.s:11 · values just before the line runs   │
│ [ rcx, rax, [rsi], ZF        ] skip [0] [Trace] [Clear]
│ 5 rows                                         │
├────────────────────────────────────────────────┤
│ Hit │ rcx │ rax │ [rsi] │ ZF                   │
│   1 │ 5   │ 0   │ 12    │ 1                    │
│   2 │ 4   │ 12  │ 7     │ 0                    │
└────────────────────────────────────────────────┘
```

1. **One trace at a time.** One table belongs to one line. Setting a trace replaces the previous one.
2. **Trace This Line…** (`debug.traceLine`, `Ctrl+Shift+F9`) opens the Trace tab for the caret line with the focus in the column field. A label, comment or blank line resolves to the next instruction, as in Run Through This Line.
3. **The Trace button (or Enter) sets the trace.** With no debug session it also builds, launches and continues past the entry stop. In a live session it applies at once, and the user keeps control of running.
4. **Values are from just before the line runs.** The panel says so.
5. **Rows survive the end of the program.** They are cleared by a new debug session, a changed trace, **Clear Trace**, or opening another folder.
6. **The table keeps the first 10,000 rows**, then removes the trace so the program continues at full speed. **Skip** ignores the first N hits, to reach later ones; the first row is then hit N+1.
7. **An unreadable memory operand pauses the program** at that hit. The row is kept and shows `unreadable` for that column and those after it. A name the program does not have turns the trace off with a message, because GDB would otherwise pause at every hit.
8. **Reverse execution adds no rows.** Running forward again over recorded code adds its rows again.
9. **Values follow the existing register format** (HEX, DEC, UINT, BIN), at the column's own width: a dword −7 is `-7` in DEC and `0xFFFFFFF9` in HEX.

**Left out:** conditions, several traces at once, a gutter marker, opened binaries (they have no source lines), SIMD columns and headless output.

### Column syntax

Columns are separated by commas outside `()` and `[]`; at most 8.

| Written | Meaning | GDB expression | Bits |
|---|---|---|---|
| `rcx`, `%rcx` | 64-bit register | `(long)$rcx` | 64 |
| `eax`, `r8d` | 32-bit part | `(long)$rax&0xffffffff` | 32 |
| `ax` / `al`, `r8b` | 16 / 8-bit part | `(long)$rax&0xffff` / `(long)$rax&0xff` | 16 / 8 |
| `ah` | high byte | `(long)$rax>>8&0xff` | 8 |
| `ZF` (also `CF PF AF SF DF OF`, upper case only) | flag bit | `$eflags>>6&1` | 1 |
| `[rsi]`, `[rsi+rcx*8-8]`, `[arr+rcx*8]` | qword in memory | `*(unsigned long*)((long)$rsi)` … | 64 |
| `byte`/`word`/`dword`/`qword`, optional `ptr`, then `[…]` | sized memory | `*(unsigned char*)(…)`, `short`, `int`, `long` | 8–64 |
| `(%rsi)`, `8(%rsi,%rcx,4)`, `arr(,%rcx,8)` | AT&T memory, same optional size word | as above | 64 |
| `[rip+arr]`, `[rel arr]`, `arr(%rip)` | memory at `arr` | `*(unsigned long*)((long)&arr)` | 64 |
| `&arr` | address of a label | `(long)&arr` | 64 |
| anything containing `$` | GDB expression, unchanged | as written | 64 |

## Global Constraints

- `internal/app` and `internal/debug` import no `gioui.org` and no `github.com/oligo/gvcode`.
- Never block the Gio frame loop. `Snapshot()` copies no rows: it shares `rows[:n:n]`. Clearing assigns a new slice; `rows[:0]` would overwrite what the UI is reading.
- Colors come only from `ResolvedTheme`, fonts only from the typed sections (`config.SectionMemory` for this panel). No state is shown by color alone.
- Every new command gets a `CommandID`, a case in `Shell.dispatch` and a row in `docs/shortcuts.md`.
- Every GDB test in `internal/debug` has `GDB` in its name. `make ci` fails on any `--- SKIP`.
- Exact limits: 8 columns, 1024 bytes of compiled expressions, 10,000 rows, skip 0 to 1,000,000 (the existing `maxBreakpointIgnore`).
- Run the `use-modern-go` skill once for this module before editing `.go` files. Exported identifiers get intent-focused GoDoc. No comment starts with `ponytail:`.
- Commit messages end with the attribution line given in the session.

## Verified Rulings

Probed 2026-12-23 with GDB 18.1 on GAS programs. Task 2 pins 1–6 on GDB 12–18.

1. A `dprintf` hit prints one stream record ending in a newline, and does not stop the program.
2. Stepping onto the line prints its row once. A `dprintf` inserted before a breakpoint on the same line prints, and the breakpoint still stops. The other insertion order is unprobed.
3. A hit is not reported for the address the program is already paused at. This covers a trace on the first instruction and one set while paused on its line.
4. An unreadable operand prints the values before it **without a newline**, then an `&` error record, and the thread pauses without `*stopped`. `recoverFailedLogpoint` already handles that pause.
5. An unknown symbol prints nothing but the `&` error, and does so again at every hit.
6. `-i 3` skips three hits. `-break-delete` works while the program runs.
7. `reverse-continue` prints the rows again in reverse order.
8. The rate is about 11,000 rows per second through GDB alone.
9. `(unsigned long)($eax)` sign-extends, and `$r8b` is not a GDB register. Hence the masks in the table above. A bare label evaluates to its contents, not its address.

Tracing in an rr replay is unprobed. Task 3 tests it.

## Review Focus

1. The line is an endless loop: rows stop at 10,000, the panel says so, and the program and UI go on (Task 3).
2. `[rsi]` walks off the end of an array: the program pauses there, earlier rows stay, and the last row reads `unreadable` (Tasks 2 and 3).
3. Columns are changed while the program runs: no row of the old trace appears under the new headings (Task 3).
4. A user breakpoint is on the traced line, set before or after the trace: both work (Task 2).
5. A column is misspelled or names a bare label: the user gets a message that says what to write instead, before the program runs where possible (Tasks 1 and 3).

## File Map

| File | Responsibility |
|---|---|
| `internal/app/trace_expr.go` (new) | column text → GDB expressions |
| `internal/debug/breakpoint.go`, `debug.go`, `gdb_mi.go` | the trace breakpoint and `EventTrace` |
| `internal/app/trace.go` (new) | trace state, rows, start and clear |
| `internal/app/export.go` | value formatting and copy text |
| `internal/ui/panels/trace.go` (new) | the Trace tab |

---

### Task 1: Column compiler

**Files:**
- Create: `internal/app/trace_expr.go`, `internal/app/trace_expr_test.go`
- Modify: `internal/app/export.go`, and its tests in `internal/app/inspector_test.go`

**Interfaces:**
- Consumes: `lang.LookupRegister`, `forbiddenIn` (`internal/app/annotations.go`), `RegisterFormat`.
- Produces:
  - `type TraceColumn struct { Text, Expr string; Bits int }`: the text as written, the GDB expression, the value's width.
  - `func ParseTraceColumns(s string) ([]TraceColumn, error)`
  - `func FormatTraceValue(v uint64, bits int, f RegisterFormat) string`

- [ ] **Step 1: Write the failing tests**

`TestParseTraceColumns` is table-driven. Each case checks `Expr` and `Bits`:

```go
{"rcx", "(long)$rcx", 64}, {"%RCX", "(long)$rcx", 64}, {"eax", "(long)$rax&0xffffffff", 32},
{"r8b", "(long)$r8&0xff", 8}, {"ah", "(long)$rax>>8&0xff", 8}, {"ZF", "$eflags>>6&1", 1},
{"[rsi]", "*(unsigned long*)((long)$rsi)", 64},
{"[rsi+rcx*8-8]", "*(unsigned long*)((long)$rsi+(long)$rcx*8-8)", 64},
{"[8*rcx+arr]", "*(unsigned long*)(8*(long)$rcx+(long)&arr)", 64},
{"dword ptr [arr+0x10]", "*(unsigned int*)((long)&arr+0x10)", 32},
{"byte [rel msg]", "*(unsigned char*)((long)&msg)", 8},
{"[rip+arr]", "*(unsigned long*)((long)&arr)", 64},
{"8(%rsi,%rcx,4)", "*(unsigned long*)(8+(long)$rsi+(long)$rcx*4)", 64},
{"arr(,%rcx,8)", "*(unsigned long*)((long)&arr+(long)$rcx*8)", 64},
{"arr(%rip)", "*(unsigned long*)((long)&arr)", 64},
{"&arr", "(long)&arr", 64}, {"$rax * 2", "$rax * 2", 64},
```

`TestParseTraceColumnsSplits`: `"rcx, 8(%rsi,%rcx,4) , [rsi]"` gives three columns whose `Text` values are `rcx`, `8(%rsi,%rcx,4)`, `[rsi]`.

`TestParseTraceColumnsRejects` checks that the error contains the given text:

```go
{"", "at least one column"}, {"rcx,,rax", "empty column"},
{"a1,a2", "write [a1] for its value or &a1 for its address"},
{"xmm0", "registers up to 64 bits"}, {"[.loop]", "local label"},
{"[rsi*rcx]", "[rsi*rcx]"}, {"[rsi", "missing"}, {"$rax = 1", "must not assign"},
{`$_streq("a","b")`, "quotes"}, {"rax,rax,rax,rax,rax,rax,rax,rax,rax", "at most 8 columns"},
```

`TestFormatTraceValue`:

```go
{0xfffffff9, 32, RegFmtDec, "-7"}, {0xfffffff9, 32, RegFmtHex, "0xFFFFFFF9"},
{0xff, 8, RegFmtDec, "-1"}, {0xff, 8, RegFmtUint, "255"}, {1, 1, RegFmtDec, "1"},
{5, 64, RegFmtBin, "0b101"}, {0, 64, RegFmtHex, "0x0"},
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan ./internal/app -run 'TraceColumns|FormatTraceValue'`
Expected: build failure, `undefined: ParseTraceColumns`.

- [ ] **Step 3: Implement**

Order of recognition for one column: contains `$` (raw: refuse `"`, `'`, `{` with an error containing `quotes`, then apply `forbiddenIn` and `debug.ValidateBreakpoint`'s bracket check through `debug.Breakpoint{Condition: expr}`), flag, register, `&label`, optional size word plus memory operand, bare label (rejected with the hint above).

A memory operand is a sum of terms: a decimal or `0x` number, a register, `reg*scale` or `scale*reg` with scale 1, 2, 4 or 8, and a label. AT&T operands are converted to the same term list. `rip` and `rel` are dropped when a label is present. Labels match `[A-Za-z_][A-Za-z0-9_]*`; a leading `.` is refused as a local label, which GDB cannot name. Read register masks from `RegisterInfo.Parent`, `Bits` and `High8`; refuse registers wider than 64 bits, `k0`–`k7`, `fs` and `gs`. `rflags` and `eflags` compile to `$eflags`.

`FormatTraceValue` sign-extends from `bits` in DEC, except for 1-bit flags, and never pads.

- [ ] **Step 4: Run the tests again**

Same command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/app/trace_expr.go internal/app/trace_expr_test.go internal/app/export.go internal/app/inspector_test.go
git commit -m "feat(app): compile trace columns to debugger expressions"
```

---

### Task 2: Trace breakpoints in the engine

**Files:**
- Modify: `internal/debug/debug.go`, `internal/debug/breakpoint.go`, `internal/debug/gdb_mi.go` (`runEvents`, `setBreakpoints`)
- Test: `internal/debug/breakpoint_test.go`, `internal/debug/gdb_mi_linux_test.go`

**Interfaces:**
- Produces:
  - `const MaxTraceValues = 8`
  - `Breakpoint.TraceID uint32` and `Breakpoint.TraceExprs string`: the expressions joined with `\n`, so `Breakpoint` stays comparable. A non-zero `TraceID` makes it a trace, which excludes `LogMessage`.
  - `EventTrace` (a new `EventKind`, last in the list) and `Event.Trace TraceHit`
  - `type TraceHit struct { ID uint32; Values []uint64 }`: fewer values than expressions means the next one could not be read.

- [ ] **Step 1: Write the failing unit tests**

In `TestBreakInsertCommand`'s table (the one holding the `logpoint` case):

```go
{"trace", Breakpoint{File: file, Line: 7, IgnoreCount: 2, TraceID: 3, TraceExprs: "(long)$rcx\n$eflags>>6&1"},
	`-dprintf-insert -i 2 --source "/w/a b.s" --line 7 -- "@ayra-ide-trace 3 %#lx %#lx\n" "(unsigned long)((long)$rcx)" "(unsigned long)($eflags>>6&1)"`},
```

`ValidateBreakpoint` must reject: a trace with `LogMessage` set, `TraceID` without expressions, an empty expression, 9 expressions, and more than 1024 bytes of `TraceExprs`.

`TestTraceReader` drives `traceReader` directly:

```go
var r traceReader
hit, ok := r.take("@ayra-ide-trace 3 0x5 0\n")        // ok, {3, [5 0]}
_, ok = r.take("ordinary text\n")                    // !ok, and r.owns("ordinary text\n") is false
_, ok = r.take("@ayra-ide-trace 3 0x4c4946 0x29ae ")  // !ok: held back, r.owns(...) is true
hit, ok = r.flush()                                  // ok, {3, [0x4c4946 0x29ae]}
_, ok = r.flush()                                    // !ok
```

- [ ] **Step 2: Write the failing GDB tests**

Add `traceHits(t, ch) (hits []TraceHit, output string, stop *Snapshot)`, which reads until a stop or exit. All tests use `bpPipelineSource`, whose loop reaches line 8 (`add rax, rcx`) with `rcx, rax` = `3,0`, `2,3`, `1,5`.

- `TestGDBEngineTrace`: a trace on line 8 of `(long)$rcx` and `(long)$rax` gives exactly those three hits with the trace's ID, no stop, and output that does not contain `@ayra-ide-trace`.
- `TestGDBEngineTraceSkip`: `IgnoreCount: 2` gives only `1,5`.
- `TestGDBEngineTraceSharesLineWithBreakpoint`: subtests insert the breakpoint first and the trace first, using two `SetBreakpoints` calls. Each `Continue` gives one hit and then a stop on line 8.
- `TestGDBEngineTraceStepOnto`: stepping with `StepInstruction` onto line 8 gives one hit.
- `TestGDBEngineTraceUnreadable`: expressions `(long)$rcx` and `*(unsigned long*)(0)` give one hit with one value, then a `logpoint-error` stop on line 8. After `SetBreakpoints(nil)`, `Continue` reaches the exit.
- `TestGDBEngineTraceUnknownSymbol`: `(long)&nosuch` gives no hit and a `logpoint-error` stop.
- `TestGDBEngineTraceRemovedWhileRunning`: on an endless loop (`again: inc rax` / `jmp again`), `SetBreakpoints(nil)` after the first hit returns nil, hits stop arriving, and `Interrupt` still stops the program.
- `TestGDBEngineTraceIgnoresReverse`: with `SetRecording(true)` and a breakpoint on line 11, `Continue` gives three hits and `ReverseContinue` gives none.

- [ ] **Step 3: Run them and see them fail**

Run: `go test -tags novulkan ./internal/debug -run 'Trace|BreakInsertCommand|ValidateBreakpoint'`
Expected: build failure, `undefined: traceReader`.

- [ ] **Step 4: Implement**

- `breakInsertCommand` gets a trace branch next to the `LogMessage` one. The tag is `@ayra-ide-trace`.
- `traceReader` holds text that starts with the tag until its newline. `owns` says whether a `~` record belongs to a trace, either because it starts with the tag or because text is held.
- In `runEvents`, a `~` record that `owns` accepts is not emitted as output. On `&`, call `flush` **before** `recoverFailedLogpoint`, so the short hit precedes its stop.
- Drop hits while `lastExecReverse` is set (read it under `recordMu`).
- `setBreakpoints` registers traces in `s.logpoints` as it does log messages, so `recoverFailedLogpoint` handles their failures.

- [ ] **Step 5: Run the tests**

Same command, then `go test -race -tags novulkan ./internal/debug`. Expected: PASS.

- [ ] **Step 6: Run the GDB matrix**

Run: `make gdb-matrix`
Expected: every GDB version passes. If an older GDB splits a row over several records, `traceReader` already joins them; any other difference is a finding to report, not to work around silently.

- [ ] **Step 7: Commit**

```bash
git add internal/debug
git commit -m "feat(debug): report trace hits without stopping the program"
```

---

### Task 3: Trace state in the controller

**Files:**
- Create: `internal/app/trace.go`, `internal/app/trace_test.go`
- Modify: `internal/app/app.go` (fields, `StateSnapshot`, `Snapshot`), `internal/app/breakpoints.go` (`launchBreakpoints`, `sendBreakpoints`), `internal/app/debug_actions.go` (`startDebug`, `consumeDebugEvents`, `stopDebugLocked`, `endDebugLocked`), `internal/app/through.go` (`startOptions`), `internal/app/workspace_actions.go` (`retargetDocLocked`, `swapWorkspaceLocked`), `internal/app/export.go`, `internal/app/replay_rr_linux_test.go`

**Interfaces:**
- Consumes: Task 1's `ParseTraceColumns`, `FormatTraceValue`; Task 2's `Breakpoint` fields, `EventTrace`, `TraceHit`.
- Produces:
  - `type TraceSpec struct { DocID string; Line int; Columns string; Skip int }` (`Line` is 1-based)
  - `type TraceRow struct { Hit int; Values []uint64 }`
  - `type TraceState struct { ID uint32; Spec TraceSpec; Columns []TraceColumn; Rows []TraceRow; Full bool; Err string }`; `ID` 0 means no trace. Published as `StateSnapshot.Trace`.
  - `func (c *Controller) TraceLine(src string, spec TraceSpec) error`: `src` is the active tab's text, as for `StartDebug`.
  - `func (c *Controller) ClearTrace()`
  - `func FormatTraceText(t TraceState, f RegisterFormat) string`: tab-separated, a header line first.
  - `const MaxTraceRows = 10_000`

- [ ] **Step 1: Write the failing tests** (with `fakeDebugEngine`, `newThroughController`, `sendEntry`, `sendStop`, `throughSrc`)

- `TestTraceLineStartsAndContinues`: with no session, `TraceLine(throughSrc, {id, 4, "rax", 0})` starts one session. The launch spec holds a trace on line 5, the instruction after the `_start:` label. After the entry stop the engine gets exactly one `continue`.
- `TestTraceLineInLiveSessionDoesNotResume`: while stopped, `TraceLine` sends the trace through `SetBreakpoints`, and `countCalls("continue")` stays 0.
- `TestTraceRowsNumberedAndKeptAfterExit`: with `Skip: 2`, two hits give rows with `Hit` 3 and 4. They are still in the snapshot after `EventExited`, and no log line contains them. `StartDebug` clears them and keeps the trace.
- `TestTraceStopsAtLimit`: after 10,001 hits there are 10,000 rows and `Full` is true. The engine's next breakpoint set has no trace and still has the user's breakpoint, and `DebugState` is `DebugRunning`.
- `TestTraceDropsHitsOfReplacedTrace`: a hit with the old ID, sent after a second `TraceLine`, adds no row.
- `TestTraceUnreadableKeepsTrace`: a one-value hit for two columns followed by a `logpoint-error` stop on the line keeps the row with one value, leaves `Err` empty and keeps the trace in the set.
- `TestTraceUnknownNameTurnsTraceOff`: a `logpoint-error` stop on the line with no hit since the last stop sets `Err` to `a column names something this program does not have; see the Console`, and the next set has no trace.
- `TestTraceLineRejects`: a bad column, `Skip: -1`, a line with no instruction at or below it, and a document that is not open each return an error and leave the previous trace unchanged.
- `TestTraceFollowsRenameAndWorkspace`: `retargetDocLocked` updates `Spec.DocID`; opening another folder resets `Trace` to its zero value.
- `TestTraceSnapshotRowsAreStable`: a snapshot's `Rows` keep length and content while more hits arrive and after `ClearTrace`. Run with `-race`.
- `TestFormatTraceText`: columns `rcx, [rsi]` with a complete row and a one-value row give `"Hit\trcx\t[rsi]\n1\t5\t12\n2\t4\tunreadable\n"` in DEC.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan ./internal/app -run Trace`
Expected: build failure, `undefined: TraceSpec`.

- [ ] **Step 3: Implement**

- Extract the document-to-file switch in `launchBreakpoints` into `launchFile(id, builtID, builtPath, root string) (string, bool)`. A new `traceBreakpoint(t TraceState, builtID, builtPath, root string) (debug.Breakpoint, bool)` uses it, and returns false when there is no trace, or it is `Full` or has `Err`.
- Add the trace both to the launch spec in `startDebug` and, in `sendBreakpoints`, to the user's part of the set (before `user := len(bps)`). Without the first, early hits in a libc program can be missed.
- Every change to the trace takes a new ID, a new `Rows` slice, and calls `syncBreakpointsLocked`.
- `startOptions` gets `trace bool`. `startDebug` clears `Rows`, `Full` and `Err`, and remembers the flag; the first stop that is not a `refresh` consumes it and resumes through `launchThroughStepLocked(gen, debug.Engine.Continue)`. `stopDebugLocked` and `endDebugLocked` drop the flag but not the rows.
- Handle `EventTrace` in `consumeDebugEvents` before the general switch: check `gen`, ID and the limit, append, `notify`. At the limit set `Full` and call `syncBreakpointsLocked`. A replay may refuse the removal until its next stop, so hits past the limit are also dropped here.

- [ ] **Step 4: Run the tests**

Run: `go test -race -tags novulkan ./internal/app -run Trace`, then `make test-fast RACE=1`. Expected: PASS.

- [ ] **Step 5: Pin tracing in an rr replay**

Add `TestRRTraceInReplay` to `internal/app/replay_rr_linux_test.go`, modelled on `TestRRRecordAndReplayEndToEnd`: set a trace on a three-iteration loop, replay to the end, expect three rows; reverse-continue to the start, expect still three; continue again, expect six.

Run: `make rr-test`. Expected: `rr-test: PASS`. If a replay does not report hits, make `TraceLine` return `tracing does not work in a replay` for such a session, test that instead, and add it to the docs in Task 4.

- [ ] **Step 6: Commit**

```bash
git add internal/app
git commit -m "feat(app): collect trace rows across a debug session"
```

---

### Task 4: Trace tab, commands and docs

**Files:**
- Create: `internal/ui/panels/trace.go`, `internal/ui/panels/trace_test.go`
- Modify: `internal/app/commands.go`, `internal/ui/panels/{shell,inspector,focus,disasm_commands}.go`, `docs/shortcuts.md`, `docs/debugging.md`, `docs/tech-debt.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `README.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes: Task 3's `TraceLine`, `ClearTrace`, `StateSnapshot.Trace`, `FormatTraceText`; Task 1's `FormatTraceValue`.
- Produces: `CmdTraceLine` (`debug.traceLine`, "Trace This Line…", `Ctrl+Shift+F9` in every preset), `CmdClearTrace` (`debug.clearTrace`, "Clear Trace", no key), `CmdFocusTrace` (`focus.trace`, "Focus Trace", no key); `inspectorTabTrace`; `Shell` fields `traceCols`, `traceSkip` (`widget.Editor`), `btnTraceSet`, `btnTraceClear`, `traceList`, `traceDoc string`, `traceLine int`, `traceErr string`.

- [ ] **Step 1: Write the failing UI tests** (with `newTestShell`, `runInPalette`, `startStoppedWithRichSnap`, `waitUntilTrue`)

- `TestTraceLineCommandOpensPanel`: with the caret on a line, `Ctrl+Shift+F9` shows the Trace tab, focuses `traceCols` and shows `<tab title>:<line>`.
- `TestTracePanelSetsTrace`: typing `rcx, [rsi]` and submitting sets the snapshot's `Trace.Spec.Columns`. A second submit with `counter` shows the hint about `[counter]` under the field and leaves the trace unchanged.
- `TestTraceShortcutOnSameLineKeepsColumns`: reopening the traced line fills the field with its columns and skip count.
- `TestTraceCopyPanel`: Copy Inspector Panel on the Trace tab copies `FormatTraceText`.
- `TestTraceNeedsSourceTab`: with the disassembly in front, the command logs that it needs a source tab.
- `TestTracePanelFocusCycles`: with `traceCols` focused, `focusedPanel` returns `panelInspector`.
- `TestTraceLayoutWithManyRows`: 10,000 rows lay out in one frame and `traceList.Position.Count` is below 200, so only visible rows are drawn.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -tags novulkan ./internal/ui/panels -run Trace`
Expected: build failure, `undefined: app.CmdTraceLine`.

- [ ] **Step 3: Implement the panel**

Follow `watchpoints.go` for the fields and `history.go` for the list. The header row stays fixed; columns share the width equally with `MaxLines = 1`, which marks a cut value with an ellipsis. Exact copy:

- Position: `main.s:11 · values just before the line runs`
- Column field hint: `rcx, rax, [rsi], ZF`
- No trace and no line chosen: `Put the caret on a line and choose Trace This Line… to see registers and memory each time it runs.`
- Set, no rows: `No rows yet. A row is added each time the line is reached.`
- Rows: `1 row`, `N rows`, or when full `First 10000 rows. Raise Skip to see later ones.`
- `Err`, or a refused edit: the message with `components.IconClose`, as in the breakpoint dialog.
- A missing value: `unreadable`

Wiring to cover: the tab constant and bar item, its click handler, both switches in `inspector.go`, `copyInspector`, both fields in `focusedPanel`, list axis and `SingleLine`/`Submit`/digit filter setup in `NewShell`, `dispatch`, and the source-only list in `dispatchDisasm`.

- [ ] **Step 4: Update the docs**

- `docs/shortcuts.md`: the three commands.
- `docs/debugging.md`: a **Trace table** section with the column syntax table (without the GDB column), when values are read, what clears the rows, the limits, and these three facts: a hit is not listed when the program is already paused on the line or starts there; running forward again after stepping back adds rows again; tracing slows a loop to roughly 10,000 passes per second.
- `docs/tech-debt.md`: "One trace, first 10,000 rows". Ceiling: one line at a time, no condition, rows held in memory. Upgrade path: a list of traces keyed by `TraceID`, and `Breakpoint.Condition`, which the engine already supports.
- Roadmap: **Milestone 15: Trace Table** with this plan's link. `README.md`: one feature line linking to `docs/debugging.md`. `CHANGELOG.md`: an entry under `[Unreleased]` / Added.

- [ ] **Step 5: Run the tests**

Run: `go test -tags novulkan ./internal/ui/panels -run Trace && go test -tags novulkan ./internal/app -run 'Commands|Shortcuts|Preset'`
Expected: PASS.

- [ ] **Step 6: Check it in the real app**

Build, open a loop that sums an array, trace `rcx, rax, [rsi], ZF` on its first instruction, and compare the rows with the values worked out by hand. Repeat with a NASM file, with a loop that runs past the end of its array, and with an endless loop. In the endless one the window must stay responsive and Stop must work.

- [ ] **Step 7: Run the full checks and commit**

Run: `make ci` and `make gdb-matrix`. Expected: both pass.

```bash
git add internal docs README.md CHANGELOG.md
git commit -m "feat(ui): add the Trace tab"
```
