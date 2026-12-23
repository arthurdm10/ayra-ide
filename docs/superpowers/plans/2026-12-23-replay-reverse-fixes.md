# Replay Reverse Fixes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A replay is only reported at its start when it really is there, and reverse commands typed in the GDB console are as safe as `←Step`, `←Next` and `←Cont`.

**Architecture:** Both fixes reuse what `2458679` added. The start of a recording is recognised by every general register and the flags, which `readStartState` already reads, instead of `$rip` and `$rsp` alone. A typed reverse command goes through `runReverseExec`, the path of the buttons, instead of around it.

**Tech Stack:** Go 1.27.5 (stdlib only), GNU GDB 12–18 (MI3), rr 5.9 and 5.10.

**Spec:** none. The two "Ceilings" in `docs/tech-debt.md`, "The start of an rr recording is guarded by a breakpoint", describe the bugs.

## The Bugs

1. **False start.** In a program that jumps back to `_start`, a backward stop there on a later pass (a user breakpoint, or `←Step`) is reported as the start of the recording. `←Cont` is then refused although there is more history. Reproduced: a loop that counts to 3, with a breakpoint on its first instruction, parks with the counter at 2.
2. **Typed reverse commands bypass the engine.** `reverse-continue` in the GDB console runs without the start guard, so it can crash rr. It also adds trace rows going backward, and is not refused at the start.

## Design Decisions

1. **Compare registers in Go, not in GDB.** Every stop already reads all registers, so recognising the start costs no extra command.
2. **Only commands that run the program are rerouted:** `reverse-continue`, `reverse-finish`, `reverse-next`, `reverse-nexti`, `reverse-step`, `reverse-stepi`, their abbreviations, and `rc`, `rn`, `rni`, `rs`, `rsi`. `reverse-search` searches the source. Rerouted, it leaves the session at `Running…` for good (seen in the prototype).
3. **Only while there is a recording.** That includes one started by typing `record`: the engine already sees GDB's `=record-started` and sets `RecordFull`. Without a recording the command goes to GDB as before, which answers that reverse execution is not supported.
4. **`set exec-direction reverse` stays unprotected** and is documented. Catching it means tracking GDB's state, for a command few people type.

A prototype of both was run on GDB 12, 16 and 18 and rr 5.9 and 5.10 and then removed. `rsi 0`, `rc 0`, `rsi 2` and `reverse-continue &` all came back with a normal stop.

## Global Constraints

- `internal/debug` must not import `gioui.org` or `github.com/oligo/gvcode`.
- Never write comments starting with `ponytail:`.
- GDB integration tests in `internal/debug` have `GDB` in their name; rr tests start with `TestRR` and live behind the `rr` build tag. No test may skip.
- Go files: run the `use-modern-go` skill's `list` once before editing.
- Docs and changelog ship in the same commit as the code.
- Nothing is pushed.
- Branch: `fix/replay-reverse`, from `main` at `2458679`.

## Review Focus

- `reverse-search text` and any other `reverse-…` command that does not run the program: prints its result, session still paused.
- A typo such as `reverse-foo`: GDB's error in the Console, session still usable.
- `rsi 0`: a normal stop, not a hang.
- A recording the user started by typing `record`: a typed `reverse-stepi` works. With no recording at all: GDB's own error, session still paused.
- A libc replay, whose start is inside the dynamic loader: `←Cont` from `main` still ends at the start.

Each is pinned by a test below.

---

### Task 1: Recognise the start of a recording by its whole state

**Files:**
- Modify: `internal/debug/replay.go` (`attachReplay`, `readStartState`, `guardStart`, `noteReplayStop`)
- Modify: `internal/debug/gdb_mi.go` (`gdbSession` fields)
- Modify: `docs/tech-debt.md`, `CHANGELOG.md`
- Test: `internal/debug/replay_rr_linux_test.go`

**Interfaces:**
- Produces: field `startRegs map[string]uint64`, keyed by `displayRegOrder` names plus `"eflags"`. It replaces `startRIP` and `startRSP`, and like them is written before `startKnown` closes.
- Produces: `func (s *gdbSession) atRecordingStart(snap *Snapshot) bool`; callers hold `gatherMu`.

- [ ] **Step 1: Write the failing test**

Move the program of `TestRRLogBackwardThroughLoopToEntry` to a package constant `rrLoopToEntry` and use it in both tests.

```go
func TestRRLaterPassOverEntryIsNotTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrLoopToEntry, "", false)
	ch, entry := rrStart(t, eng, spec)
	first := lineOf(t, rrLoopToEntry, "first")

	for range 4 { // inc, cmp, jne, inc
		rrDo(t, ch, eng.StepInstruction)
	}
	wantAt(t, rrDo(t, ch, eng.ReverseStepInstruction), "end-stepping-range", first)

	if err := eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: first}}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	for rrDo(t, ch, eng.Continue).StopReason != "replay-end" {
	}
	for _, want := range []byte{2, 1, 0} {
		snap := rrDo(t, ch, eng.ReverseContinue)
		n, err := eng.ReadMemory(counterAddr(t, eng), 1)
		if err != nil || n[0] != want || snap.Record.AtHistoryStart != (want == 0) {
			t.Fatalf("counter = %v (%v), at start = %v; want counter %d", n, err, snap.Record.AtHistoryStart, want)
		}
	}
	if err := eng.ReverseContinue(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("reverse at the start = %v, want ErrNoHistory", err)
	}
}
```

Extend `TestRRReplayStopAtMain` (libc, start in the dynamic loader): after its last check, `eng.ReverseContinue` must stop with `no-history` and `Record.AtHistoryStart`.

- [ ] **Step 2: Run the tests to verify the new one fails**

Run: `go test -tags 'novulkan rr' ./internal/debug -count=1 -run 'TestRRLaterPass|TestRRReplayStopAtMain'`
Expected: `TestRRLaterPassOverEntryIsNotTheStart` FAILS with `stop = "no-history"`. `TestRRReplayStopAtMain` passes; it is there to catch a regression.

- [ ] **Step 3: Implement**

- `readStartState` parses each value with `strconv.ParseInt(value, 0, 64)`, stores it as `uint64` in `startRegs`, and builds `startCond` from the same number.
- `attachReplay` loses its `$pc`/`$rsp` loop. `guardStart` takes the address from `startRegs["rip"]`.
- `atRecordingStart` compares each entry of `snap.Registers` (their names are upper case) and `s.prevFlag`, which `snapshot` has set to this stop's flags by then.
- `noteReplayStop` calls it in place of the `$rip` and `$rsp` comparison.

- [ ] **Step 4: Run every rr test**

Run: `go test -tags 'novulkan rr' ./internal/debug ./internal/app -count=1 -run RR`
Expected: `ok` for both packages.

- [ ] **Step 5: Update the docs and commit**

`docs/tech-debt.md`: in "The start of an rr recording is guarded by a breakpoint", drop the `noteReplayStop` sentence and "check `startCond` in `noteReplayStop` too;". `CHANGELOG.md`, under `[Unreleased]` → `Fixed`: "In an rr replay of a program that jumps back to its first instruction, stopping there on a later pass is no longer taken for the start of the recording, so `←Cont` can go further back."

```bash
git add internal/debug docs/tech-debt.md CHANGELOG.md
git commit -m "fix(debug): recognise the start of a replay by its whole state"
```

---

### Task 2: Run typed reverse commands like the buttons

**Files:**
- Modify: `internal/debug/record_gdb.go` (new `isReverseExec`)
- Modify: `internal/debug/gdb_mi.go` (`EvalConsole`, `runExec`)
- Modify: `docs/debugging.md`, `docs/tech-debt.md`, `CHANGELOG.md`
- Test: `internal/debug/record_test.go`, `internal/debug/gdb_mi_linux_test.go`, `internal/debug/replay_rr_linux_test.go`

**Interfaces:**
- Consumes: `(e *GDBEngine) runReverseExec(mi string) error`, which refuses at the start, sets the start guard, turns traces off and marks the run as backward.
- Produces: `func isReverseExec(cmd string) bool`.

- [ ] **Step 1: Write the failing unit test** in `record_test.go`

```go
func TestIsReverseExec(t *testing.T) {
	for cmd, want := range map[string]bool{
		"reverse-continue": true, "reverse-c": true, "reverse-continue&": true, "rc 2": true,
		"reverse-stepi 3": true, "reverse-step": true, "rs": true, "rsi": true,
		"reverse-next": true, "reverse-nexti": true, "rn": true, "rni": true, "reverse-finish": true,
		"reverse-search main": false, "reverse": false, "rev main": false, "record": false,
		"help reverse-continue": false, "print rc": false, "stepi": false, "": false,
	} {
		if got := isReverseExec(cmd); got != want {
			t.Errorf("isReverseExec(%q) = %v, want %v", cmd, got, want)
		}
	}
}
```

- [ ] **Step 2: Write the failing engine tests**

`gdb_mi_linux_test.go`, `TestGDBConsoleReverseCommands`, on the default `gdbFixture(t, "")` program. The first two subtests start with `SetRecording(true)` and three `StepInstruction`:

| Subtest | Do | Expect |
|---|---|---|
| `parks at the start` | `EvalConsole("reverse-continue")`, then the same again | stop `no-history` with `AtHistoryStart`; the second call returns `ErrNoHistory` |
| `commands that do not run` | `EvalConsole("reverse-search start")`, `EvalConsole("reverse-foo")`, `EvalConsole("rsi 0")`, then `StepInstruction` | `reverse-foo` returns GDB's `Undefined command` error; the other two return nil; `running` is false after each; the last step produces a stop |
| `a typed record` | without `SetRecording`: `EvalConsole("reverse-stepi")`, then `EvalConsole("record")`, `StepInstruction`, `EvalConsole("reverse-stepi")` | the first returns an error that is not `ErrNoHistory` and leaves `running` false; the last stops at the entry `RIP` |

`replay_rr_linux_test.go`, on `rrCountdown` with a `LOG` on the line marked `second`, as in `TestRRLogPrintsBackwardToTheStart`:

```go
func TestRRConsoleReverseContinueIsGuarded(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	second := lineOf(t, rrCountdown, "second")
	if err := eng.SetBreakpoints([]Breakpoint{
		{File: entry.File, Line: second, LogMessage: "rcx={$rcx:d}"},
		{File: entry.File, Line: second, TraceID: 1, TraceExprs: "$rcx"},
	}); err != nil {
		t.Fatalf("SetBreakpoints: %v", err)
	}
	rrDo(t, ch, eng.Continue)
	typed := func() error { return eng.EvalConsole("reverse-continue") }
	snap, got := rrRunLog(t, ch, "rcx=", typed)
	if want := []string{"rcx=1", "rcx=2", "rcx=3"}; !slices.Equal(got, want) {
		t.Fatalf("backward = %v, want %v", got, want)
	}
	wantRRStart(t, snap, entry)
	if err := typed(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("typed at the start = %v, want ErrNoHistory", err)
	}
}
```

Make `rrRunLog` fail the test on an `EventTrace` whose run is backward: give it a `traces *int` counter it increments, pass `nil` from the existing callers, and expect 0 here.

- [ ] **Step 3: Run them to verify they fail**

Run: `go test -tags novulkan ./internal/debug -count=1 -run 'TestIsReverseExec|TestGDBConsoleReverse'` and `go test -tags 'novulkan rr' ./internal/debug -count=1 -run TestRRConsole`
Expected: the first does not compile (`undefined: isReverseExec`). With a stub returning false, `parks at the start` fails on the missing `AtHistoryStart`, and the rr test fails with `session ended` or `no stop` and rr's `replay_step_to_mark` message.

- [ ] **Step 4: Implement**

- `isReverseExec` takes the leading run of letters and hyphens as the command word. It is true for `rc`, `rn`, `rni`, `rs`, `rsi`, and for words starting with `reverse-c`, `reverse-f`, `reverse-n` or `reverse-st`. GDB itself rejects the ones that are not commands, and `runExec` recovers from that.
- `EvalConsole`, after its validation: when `isReverseExec` and `currentRecordStatus().Mode` is `RecordFull` or `RecordReplay`, return `e.runReverseExec("-interpreter-exec console " + miQuote(trimmed))`.
- `runExec`: `reverse := backward` instead of looking for `--reverse` in the command, which a console command does not contain.

- [ ] **Step 5: Run the tests to verify they pass**

Run both commands of Step 3, then `go test -tags 'novulkan rr' ./internal/debug ./internal/app -count=1 -run RR`.
Expected: `ok`.

- [ ] **Step 6: Update the docs**

- `docs/debugging.md`, trace table: "Going backward with `←Step`, `←Next` or `←Cont`, or a reverse command typed in the GDB console, adds no rows."
- `docs/debugging.md`, replay limits: replace "and `reverse-continue` can end it at the start of the recording" with "and `set exec-direction reverse` followed by `continue` can end it at the start of the recording".
- `docs/tech-debt.md`, start guard entry: the ceiling is now `set exec-direction reverse`, not every typed backward command. Name `isReverseExec` under **Where**.
- `CHANGELOG.md`, `Fixed`: "Reverse commands typed in the GDB console (`reverse-continue`, `rsi` and the others) behave like the `←` buttons: they stop at the start of the recording, add no trace rows, and no longer crash an rr replay there."

- [ ] **Step 7: Run the full checks side by side**

Run together: `make ci`, `make rr-test` (rr 5.9), and the GDB 12–18 matrix, its rows in parallel.
Expected: all exit 0; matrix PASS on 12, 13, 14, 15, 16, 17 and 18; no `--- SKIP`.

- [ ] **Step 8: Commit**

```bash
git add internal/debug docs CHANGELOG.md
git commit -m "fix(debug): run typed reverse commands like the buttons"
```

- [ ] **Step 9: Check the real app**

On a headless display, replay a program that loops back to `_start` with a `LOG` on its second instruction and a breakpoint on its first. Press `←Cont` until it stops at the start: the counter goes down to 0 and the Console ends with `Reached start of recorded history`. Then step forward, type `reverse-continue` in GDB console mode, and expect the same line and a live session.
