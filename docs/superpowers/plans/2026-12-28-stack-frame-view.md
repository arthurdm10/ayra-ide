# Stack Frame View Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Label every slot in the Stack tab (return address, saved register, local) by function call, warn about overwritten return addresses, and let the user guard a slot to stop at the instruction that overwrites it.

**Architecture:** A pure analysis works out how each function moves `rsp`. A pure unwinder uses it to find frames and proves each one against memory. The GDB engine feeds both at every stop and puts the result in `Snapshot`, so History and replay get it for free. Guard is an ordinary hardware watchpoint with a condition and a release rule.

**Tech Stack:** Go 1.27.5, `golang.org/x/arch/x86/x86asm` (already used in `internal/debug/replay.go`), GDB/MI3, Gio. No new module.

**Spec:** [2026-12-28-stack-frame-view-design.md](../specs/2026-12-28-stack-frame-view-design.md)

## Global Constraints

- A label is shown only when code and memory support it. A confident wrong label is worse than none.
- Limits: 16 frames, 64 slots read, 32 candidate symbols per frame, 16 KiB and 4,096 instructions per function.
- Only the first 16 slots get pointer chains. Headless JSON, exports and AI Explain keep at most 16 slots and gain no fields.
- `internal/debug` and `internal/app` import no `gioui.org` and no `gvcode`.
- Nothing is allocated or formatted per frame in `Layout`. Colors come from `s.th.Palette`, fonts from `config.SectionStack`. No state is shown by color alone.
- A failure to unwind never fails a stop: the raw stack is always shown.
- Tests use testify (`require`/`assert`). GDB tests in `internal/debug` have `GDB` in their name and need no gcc; a test that needs gcc leaves `GDB` out.
- Run the `use-modern-go` skill once before editing `.go` files. Exported identifiers get GoDoc. No comment starts with `ponytail:`.
- Commit messages end with the session's attribution line.

## Verified Rulings

Probed 2026-12-28 on GDB 18.1. Task 5 pins 2–4 on GDB 12–18.

1. A function label and a loop label are both `NOTYPE LOCAL` in NASM and GAS objects, so symbols cannot tell them apart.
2. A watch on `*(unsigned long*)$rsp` is a software watchpoint. With the literal address it is a hardware one.
3. A `read` system call that overwrites the slot does not trigger the watchpoint.
4. The next call's `push` triggers it at `$rsp == slot`. After `-break-condition N (unsigned long)$rsp < 0xSLOT` it no longer does, while overwrites inside the function still stop.
5. The stop record is `reason="watchpoint-trigger",wpt={number="2",…},value={old="4198449",new="5"}`, values in decimal, and `rip` is after the writing instruction.

## Review Focus

1. A stop on a function's first instruction or on its `ret`, where the return address is at `rsp` itself: labelled correctly (Task 2).
2. A PIE program: names, address checks and overwrite texts are right after relocation (Task 3).
3. A stop inside libc or in a stripped binary: today's plain stack and one muted reason, with no visible delay (Task 3).
4. `rsp` moved to a heap or invalid address: no frames, a reason, no error (Task 2).
5. The user edits the return address in the Memory tab: shown as overwritten, and editing it back clears the warning (Task 3).

## Files

| File | Responsibility |
|---|---|
| Create `internal/debug/stack_effect.go` | How one function moves `rsp`/`rbp` and what it pushes. Pure. |
| Create `internal/debug/frames.go` | `CallFrame` types and the unwinder. Pure, reads through `frameReader`. |
| Create `internal/debug/frames_gdb.go` | Feeds the unwinder from a GDB session; remembered frames; caches. |
| Create `internal/debug/guard.go` | Guard conditions, hits and release. |
| Create `internal/ui/panels/stack_view.go` | Stack tab rows; `layoutStack` moves here from `inspector.go`. |
| Modify `elfsyms.go`, `gdb_mi.go`, `record_gdb.go`, `watchpoint.go`, `debug.go` in `internal/debug` | Hooks named in the tasks. |

---

### Task 1: Stack effect of a function

**Files:** Create `internal/debug/stack_effect.go`; Test `internal/debug/stack_effect_test.go`

**Interfaces:**
- Consumes: `DisasmLine{Address, Bytes, Text}`.
- Produces:

```go
// slotPush is a register push still on the stack. Off is relative to rsp at entry
// (the return address is at 0, the first push at -8).
type slotPush struct {
	Off   int64
	Reg   string // "rbx"
	Saved bool   // callee-saved, unwritten before the push, restored from Off
}

type stackPoint struct {
	RSP, RBP           int64 // distance from rsp at entry
	RSPKnown, RBPKnown bool
	Pushes             []slotPush // sorted by Off, highest first
}

type stackEffect struct {
	Entry    uint64
	Points   map[uint64]stackPoint // by instruction address; unreached ones are absent
	Indirect bool                  // an indirect jump was met
}

func analyzeStack(entry uint64, insnAt func(uint64) (DisasmLine, bool)) stackEffect
```

- [ ] **Step 1: Write the failing table test `TestAnalyzeStack`.** Give each case raw code bytes at `0x1000` and an `insnAt` built from a hand-written map of address to bytes. Assert the point at the named address:

| Case | Code | Expected at the address |
|---|---|---|
| entry | any | `RSP 0`, no pushes |
| push | `push rbx; mov rbx,5; …; pop rbx; ret` after the push | `RSP -8`, `{-8,"rbx",Saved:true}` |
| at ret | same, at `ret` | `RSP 0`, no pushes |
| frame pointer | `push rbp; mov rbp,rsp; sub rsp,32` then body, `leave; ret` | `RSP -40`, `RBP -8`, `rbp` saved |
| realigned | same plus `and rsp,-16` | `RSPKnown false`, `RBP -8` known |
| leave after realign | at `ret` | `RSP 0` known |
| temporary | `push rdi; call X; add rsp,8; ret` after the push | `{-8,"rdi",Saved:false}` |
| not restored | `push rbx; add rsp,8; ret` | `Saved:false` |
| written first | `mov rbx,1; push rbx; pop rbx; ret` | `Saved:false` |
| paths agree | a branch whose arms both push and pop | known at the join |
| paths differ | one arm pushes, the other does not | `RSPKnown false` at the join |
| early return | `ret` in the middle, reached code after it | code after it known |
| jump out | `jmp` to another function's address | followed, depth kept |
| indirect jump | `jmp rax` | `Indirect true` |
| lea | `lea rsp,[rsp-24]` | `RSP -24` |
| VEX | `vzeroupper` between push and pop | depth unchanged after it |
| loop | `push` inside a loop | terminates, `RSPKnown false` in the loop |

- [ ] **Step 2: Run it.** `go test -tags novulkan -run TestAnalyzeStack ./internal/debug` fails: `analyzeStack` undefined.
- [ ] **Step 3: Implement `analyzeStack`.** Worklist over addresses. Join two states by keeping equal fields and marking the rest unknown; a push survives a join only if both sides have it. An address is revisited only when its joined state changed, which ends every loop because states only lose information. Reuse the decode-and-reject-VEX check from `decodeAtRIP` by extracting `decodeInsn(code []byte) (x86asm.Inst, bool)` in `replay.go` and calling it from both. An instruction it refuses leaves the state unchanged and advances by `len(Bytes)`. `Saved` is decided after the walk, when a `pop` or `leave` restoring the register from the same offset was seen. Stop at the byte and instruction limits; what is not reached stays absent.
- [ ] **Step 4: Run it again.** Expected: PASS. Also `go test -tags novulkan -run 'Replay|AnalyzeStack' ./internal/debug`.
- [ ] **Step 5: Commit** `feat(debug): work out how a function moves the stack`.

### Task 2: Unwinder

**Files:** Create `internal/debug/frames.go`; Test `internal/debug/frames_test.go`

**Interfaces:**
- Consumes: `analyzeStack`, `stackEffect`.
- Produces:

```go
type SlotKind uint8 // SlotUnknown, SlotLocal, SlotSaved, SlotPushed, SlotReturn, SlotArgc

// SlotLabel says what one stack slot of a frame holds.
type SlotLabel struct {
	Addr, Value uint64
	Kind        SlotKind
	Reg         string // SlotSaved and SlotPushed
	Changed     bool   // a saved register that differs from the last stop
}

// CallFrame is one function call on the stack, proven against memory.
type CallFrame struct {
	Func        string // "" when called through a pointer and not identified
	Entry       uint64 // 0 when Func is ""
	RIP         uint64 // where this frame is executing or will return to
	Low         uint64 // address of its first slot
	ReturnSlot  uint64 // address of the return address, or of argc for _start
	ReturnAddr  uint64 // the original one if Overwritten
	Outermost   bool   // _start
	Overwritten bool
	Found       uint64      // the value now in ReturnSlot
	Slots       []SlotLabel // from Low up to ReturnSlot, at most 64
}

type frameSym struct{ Name string; Addr uint64 }

type frameReader struct {
	qword        func(addr uint64) (uint64, bool)
	effect       func(entry uint64) stackEffect
	symsBelow    func(addr uint64, n int) []frameSym // nearest first, in executable memory
	callsBefore  func(ret uint64) (target uint64, direct, indirect bool)
	addressTaken func(entry uint64) bool
	stepped      func(slot, ret uint64) bool // the shadow stack saw this call
	initialRSP   uint64
	expired      func() bool // the time budget is used up
}

// unwindFrames returns the frames from the current one outward, and why it
// stopped ("" at _start, at main and when it left the program's own code).
func unwindFrames(r frameReader, rip, rsp, rbp uint64, last []CallFrame) (frames []CallFrame, reason string)

func callBefore(code []byte, ret uint64) (target uint64, direct, indirect bool)
```

- [ ] **Step 1: Write failing tests.** Build a `frameReader` over maps. `TestCallBefore`: `E8 rel32` gives its target; `FF D0`, `41 FF D3` and `FF 15 disp32` are indirect; other bytes give neither. `TestUnwindFrames` cases:
  - recursion: `factorial` three deep under `_start` gives 4 frames, the last `Outermost`, with `SlotArgc`; saved `rbx` labelled in each frame;
  - a loop label nearer to `rip` than the function: the frame is named after the function;
  - stops on the first instruction and on `ret`: `ReturnSlot == rsp`;
  - `and rsp,-16`: the return slot is found through `rbp`;
  - `_start` falling through into `keep_text` whose return address is damaged, `last` empty: no frames, reason `the value where the return address should be does not follow a call`;
  - the same with `last` holding the frame: `Overwritten`, `Found` is the damaged value, `ReturnAddr` the old one, and the callers follow;
  - a caller's return address damaged by a helper: the second frame is `Overwritten`, the first is not;
  - the new value follows a direct call to a different function: `Overwritten`;
  - the same function called from two places at one depth: not `Overwritten`;
  - a saved register that differs with the same return address: `Changed`, not `Overwritten`;
  - an indirect call with `addressTaken`: named; with `stepped`: named; with neither: `Func ""`, return slot labelled, other slots `SlotUnknown`;
  - a function with an indirect jump: only the return address labelled;
  - `main` whose return address is outside the program: one frame, reason `""`;
  - `rsp` unreadable: no frames, reason `cannot read the stack`;
  - 40-deep recursion: 16 frames, reason `more calls not shown`;
  - `expired` true after the first frame: one frame, reason `took too long`.
- [ ] **Step 2: Run** `go test -tags novulkan -run 'TestCallBefore|TestUnwindFrames' ./internal/debug`. Expected: undefined functions.
- [ ] **Step 3: Implement.** For each frame:
  1. For each candidate symbol, take its effect's point at `rip`. The entry `rsp` is `rsp - RSP` when known, else `rbp - RBP`, else skip the candidate.
  2. If it equals `initialRSP`, accept the candidate as `_start` only when its name is `_start`.
  3. Otherwise read the slot. Accept on a direct call to the candidate; else on an indirect call with `addressTaken` or `stepped`.
  4. If no candidate is accepted, look in `last` for a frame with the same `Entry` and `ReturnSlot` as one of the candidates: that is `Overwritten`.
  5. Failing that, keep the nearest candidate whose slot follows an indirect call, with `Func ""`.

  The caller continues with `rip = ReturnAddr`, `rsp = ReturnSlot + 8`, and `rbp` read from its saved slot if there is one. After an overwritten frame take `rbp` from the matching frame in `last`, if it saved one. `callBefore` decodes the 2 to 7 bytes before `ret` with `decodeInsn` and accepts a length only when the instruction is a `CALL` of exactly that length.
- [ ] **Step 4: Run again.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(debug): find call frames and prove them against memory`.

### Task 3: Frames at every stop

**Files:**
- Create: `internal/debug/frames_gdb.go`
- Modify: `internal/debug/debug.go` (`Snapshot`), `elfsyms.go`, `gdb_mi.go` (`snapshot`, `SetNextInstruction`), `record_gdb.go` (beside `shadow.invalidate`), `internal/app/debug_actions.go` (`cloneDebugSnapshot`), `internal/app/headless.go:191`, `internal/app/export.go:223`
- Test: `internal/debug/frames_gdb_linux_test.go`, `internal/debug/elfsyms_linux_test.go`, `internal/app/headless_test.go`

**Interfaces:**
- Consumes: `unwindFrames`, `frameReader`, `callBefore`, `disasmQuery`, `readMemory`.
- Produces: `Snapshot.Frames []CallFrame`, `Snapshot.FramesReason string`, `const StackPreviewSlots = 16`, `func (s *gdbSession) unwind(ctx context.Context, snap *Snapshot, preserveDelta bool)`, `func (es *elfSymbols) below(addr uint64, n int) []frameSym`, `func (es *elfSymbols) addressTaken(addr uint64) bool`.

- [ ] **Step 1: Write failing GDB tests** with `gdbFixture` and `startSession`, each for GAS and NASM unless noted:
  - `TestGDBFramesAfterContinue`: a breakpoint in a recursive function, reached by Continue; assert names, `SlotSaved` `rbx`, and `Outermost`.
  - `TestGDBFramesBelowLoopLabel`; `TestGDBFramesThroughPointer` (`lea rax,[f]; call rax`).
  - `TestGDBFramesOverflow`: stop before the copy, then after it: `Overwritten`, `ReturnAddr` is the old address. Also a stop only after it, with `_start` placed ahead of the function: no frames and no `SlotArgc`.
  - `TestGDBFramesHelperOverwritesCaller`; `TestGDBFramesTwoCallSites`: never `Overwritten`.
  - `TestGDBFramesLargeFrame`: `sub rsp, 1024`; `ReturnSlot` present, `len(Stack) <= 64`.
  - `TestGDBFramesPIE` (GAS, `ldFixture` with `-pie`), `TestGDBFramesStripped`: empty `Frames`, non-empty reason, full `Stack`.
  - `TestGDBFramesEditedReturnAddress`: `WriteMemory` over it sets `Overwritten`; writing it back clears it.
  - `TestGDBFramesForgottenAfterSetNext`: no `Overwritten` after `SetNextInstruction`.
  - `TestFramesInLibcMain` (gcc, so no `GDB` in the name): both libc templates name `main`; a stop inside `puts` gives no error.
- [ ] **Step 2: Run** `go test -tags novulkan -run 'Frames' ./internal/debug`. Expected: does not compile, `Snapshot` has no `Frames`.
- [ ] **Step 3: Implement.**
  - `below` returns the symbols at or before `addr` in an executable segment, nearest first, one name per address. Add an executable flag to `elfSeg`.
  - `addressTaken` reopens the file through `elfsafe.Open` and looks for the address as an 8-byte value in data, a relocation addend, an imm32 or imm64, or a rip-relative `lea` operand. Cache by address. Sections over 16 MiB are skipped and count as not taken.
  - Function effects are cached per session by entry. Instructions are fetched with `disasmQuery` in 256-byte steps as the walk needs them.
  - `initialRSP` is the `RSP` of the first `entry` stop.
  - Call `unwind` at the end of `snapshot`, after the shadow stack has advanced, with a budget of 250 ms.
  - Then extend `snap.Stack` from 16 slots to the last `ReturnSlot`, up to 64, with `Symbol` but no `Chain`.
  - Remember the frames when `preserveDelta` is false. An overwritten one is remembered with its original address, so the warning stays. Forget them in `SetNextInstruction` and before reverse execution.
  - `cloneDebugSnapshot` clones `Frames` and each `Slots`. Headless and `FormatStackText` stop at `StackPreviewSlots`.
- [ ] **Step 4: Add `TestHeadlessStackStaysAtSixteenSlots`** in `internal/app`: a snapshot with 40 slots exports 16.
- [ ] **Step 5: Run in parallel** `go test -tags novulkan -run Frames ./internal/debug`, `go test -tags novulkan ./internal/app` and `go test -tags novulkan ./internal/headless`. Expected: PASS.
- [ ] **Step 6: Measure stepping.** Time 200 `StepInstruction` calls in the recursive program on this branch and on `main`, three runs each. Expected: median per step at most 20% slower. If not, lower the limits before going on, and record both numbers in the commit message.
- [ ] **Step 7: Run** `make gdb-matrix` and `make rr-test`. Expected: all rows pass, no skips.
- [ ] **Step 8: Commit** `feat(debug): report call frames at every stop`.

### Task 4: Labels in the Stack tab

**Files:**
- Create: `internal/ui/panels/stack_view.go`; Test `internal/ui/panels/stack_view_test.go`
- Modify: `inspector.go` (remove `layoutStack`), `shell.go:227` and `:1730`, `shell_bench_test.go` (`debug-stopped`), `docs/debugging.md`, `docs/tech-debt.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes: `Snapshot.Frames`, `FramesReason`, `Stack`.
- Produces:

```go
type stackRowKind uint8 // rowSlot, rowHeader, rowGap, rowNote

type stackRow struct {
	kind   stackRowKind
	text   string // header, gap or note text; "[rsp+0x18]  " for a slot
	label  string // "saved rbx"
	mark   string // "← rsp", "← rbp", "← rsp, rbp"
	addr   uint64
	value  uint64
	danger bool
	frame  int // index in Snapshot.Frames, -1 without one
	slot   int // index in Snapshot.Stack, -1 when beyond it
}

func buildStackRows(d *debug.Snapshot) []stackRow
```

- [ ] **Step 1: Write the failing test `TestBuildStackRows`** with these exact texts: headers `factorial` with `current` and `caller`; labels `local`, `saved rbx`, `pushed rdi`, `returns to main+0x12`, `argc`, `unknown`, `saved rbx, changed since the last stop`, `✕ OVERWRITTEN, was main+0x12 at the last stop`; the gap `… 480 bytes not shown`; the header `called through a pointer`; the note `Frames: <reason>`. A return slot beyond `Stack` gets its own row after the gap. With no frames the rows are exactly today's slots plus the note.
- [ ] **Step 2: Write `TestStackTabShowsFrames`** with `newTestShell`, in every built-in theme as `TestVMMapAndTelescopingStackRenderAcrossThemes` does: the labels are drawn, and clicking a value still opens that address in the Memory tab, for a row past the headers too.
- [ ] **Step 3: Run** `go test -tags novulkan -run 'StackRows|StackTab' ./internal/ui/panels`. Expected: FAIL, undefined.
- [ ] **Step 4: Implement.** Move `layoutStack` to `stack_view.go` and draw from cached rows. Rebuild them only when `Stack` or `Frames` changed, compared by first element pointer and length. Clicks use the row's `value`. Zebra counts slot rows only. The label goes between the value and the symbol; omit the `<symbol>` on a `returns to` row, which already has it.
- [ ] **Step 5: Give the `debug-stopped` scenario two frames** and run `make perf`. Expected: PASS. Raise the budget in `frameScenarios` only if the added rows need it.
- [ ] **Step 6: Write the docs.** `docs/debugging.md`: a "Stack frames" section with each label's meaning and the known limits. `docs/tech-debt.md`: self-modifying code gets stale labels, and the limits. `CHANGELOG.md`: one line under Added.
- [ ] **Step 7: Look at it.** Run `./ayra-ide` on the recursion and buffer overflow lessons and take a screenshot of each. Expected: it matches the spec's sketch, and nothing is cut off at the default width.
- [ ] **Step 8: Commit** `feat(ui): label the slots of the Stack tab`.

### Task 5: Guard in the engine

**Files:**
- Create: `internal/debug/guard.go`; Test `internal/debug/guard_gdb_linux_test.go`, `internal/debug/replay_rr_linux_test.go`
- Modify: `debug.go` (`WatchpointSpec`, `Snapshot`), `watchpoint.go` (`AddWatchpoint`), `gdb_mi.go` (`publishStopAs`)

**Interfaces:**
- Consumes: `Snapshot.Frames`.
- Produces:

```go
// StackGuard marks a watchpoint that guards one slot of a running function.
type StackGuard struct {
	Slot, Entry, ReturnSlot uint64
	Func, What              string // "copy", "return address" or "saved rbx"
}

type GuardHit struct {
	Guard      StackGuard
	Insn       string // the instruction that wrote, "" if not certain
	File       string
	Line       int
	Old, New   uint64
	OldText    string // "main+0x12", "" if not an address in the program
}
```

`WatchpointSpec` gains `Guard StackGuard` (zero for ordinary watchpoints). `Snapshot` gains `GuardHit *GuardHit` and `GuardsReleased []StackGuard`.

- [ ] **Step 1: Write failing GDB tests:**
  - `TestGDBGuardStopsAtWriter`: guard, Continue; `GuardHit` names the `mov`, its line, old and new values.
  - `TestGDBGuardIgnoresNextCall`: the function returns and another call reuses the slot; the program runs to its later breakpoint and the guard is in `GuardsReleased`, once.
  - `TestGDBGuardReleasedInDeeperFrame`: a later function has a local at the slot; the stop has no `GuardHit` and releases the guard.
  - `TestGDBGuardMissesKernelWrite`: `read` over the slot does not stop, and the next stop reports `Overwritten`.
  - `TestGDBGuardLimit`: with four watchpoints set, `ErrWatchpointLimit`.
  - `TestGDBGuardBackward`: with Rec on, guard after the damage, then `ReverseContinue` stops at the writer. `TestRRReplayGuardBackward` does the same in rr.
- [ ] **Step 2: Run** `go test -tags novulkan -run Guard ./internal/debug`. Expected: does not compile.
- [ ] **Step 3: Implement.** For a guard, `AddWatchpoint` follows the insert with `-break-condition N (unsigned long)$rsp < 0xSLOT` and deletes the watchpoint again if that fails. In `publishStopAs`, before `running` is cleared:
  - on a `watchpoint-trigger` for a guard, build `GuardHit`. The writer is the disassembled instruction just before `rip`, or the one at `rip` for a running `rep` instruction or when going backward. Leave `Insn` empty if that instruction has no memory operand it can write.
  - release a guard when `rsp > Slot`, or when `Frames` reaches past `ReturnSlot` without a frame of that `Entry` and `ReturnSlot`. A released guard gives no `GuardHit`.
- [ ] **Step 4: Run** the Guard tests, then `make gdb-matrix` and `make rr-test`. Expected: PASS on every row.
- [ ] **Step 5: Commit** `feat(debug): guard a stack slot and name the instruction that overwrites it`.

### Task 6: Guard in the UI, and final checks

**Files:**
- Modify: `internal/app/watchpoints.go`, `internal/app/debug_actions.go`, `internal/ui/panels/stack_view.go`, `inspector.go` (banner), `docs/debugging.md`, `docs/tech-debt.md`, `CHANGELOG.md`, `README.md`, the roadmap
- Test: create `internal/app/watchpoints_test.go`; extend `internal/ui/panels/stack_view_test.go`

**Interfaces:**
- Consumes: `StackGuard`, `GuardHit`, `GuardsReleased`, `buildStackRows`, `syncWatchpoints`.
- Produces: `func (c *Controller) GuardSlot(g debug.StackGuard)`.

- [ ] **Step 1: Write failing tests.**
  - Controller: `GuardSlot` adds an 8-byte write watchpoint on the literal address, and a second call for the same slot removes it. A stop with `GuardsReleased` logs `[guard] return address of copy released: the function returned` and refreshes the watchpoint list. A stop with `GuardHit` logs the banner text.
  - UI: `TestStackGuardButton`: a **Guard** button on return address and saved register rows only, reading **Guarded** while set, reachable with Tab, and absent in History and while the program runs. `TestGuardBanner`: exact text `Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)` and `was main+0x12, now 0x4141414141414141`; without a known instruction, `Return address of copy overwritten`.
- [ ] **Step 2: Run** `go test -tags novulkan -run Guard ./internal/app ./internal/ui/panels`. Expected: FAIL.
- [ ] **Step 3: Implement.** `GuardSlot` follows `AddWatchpoint` in `watchpoints.go`, including the closed, generation and limit handling. The banner follows `layoutABIBanner`, icon included.
- [ ] **Step 4: Run again.** Expected: PASS.
- [ ] **Step 5: Write the docs.** `docs/debugging.md`: Guard, its release rule, the kernel-write limit, and finding a past overwrite with ←Cont. `docs/tech-debt.md`: the kernel-write limit. Add a roadmap entry and a README line, and a changelog line.
- [ ] **Step 6: Try it.** In the buffer overflow lesson, guard the return address and Continue. Expected: the banner names the copying instruction. Take a screenshot.
- [ ] **Step 7: Run the full gate:** `make ci`, then `make bench-compare` alone on an idle machine. Expected: both pass, no skipped tests, no frame more than 10% slower.
- [ ] **Step 8: Commit** `feat(ui): guard stack slots from the Stack tab`.
