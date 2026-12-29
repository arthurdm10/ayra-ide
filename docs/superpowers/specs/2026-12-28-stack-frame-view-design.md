# Stack Frame View: Design

**Date:** 2026-12-28
**Status:** approved 2026-12-28

## Intent

The Stack tab lists 16 values from `rsp` up and names the symbols they point at. It does not say what a slot *is*. This change labels each slot (return address, saved register, local), groups slots by function call, and warns when a return address was overwritten. **Guard** then stops the program at the instruction that does it. It should make recursion, stack frames and buffer overflows visible instead of something the learner reconstructs by hand.

## Goals

- Labels work after Continue, Run to Cursor and breakpoints, not only while single-stepping.
- They work for GAS, NASM and Clang programs without CFI.
- They show in History and in rr replays like the rest of a stop.
- A label is shown only when it is supported by the code and by memory. Otherwise the slot says `unknown`.

## Non-goals

- Named variables, stack arguments, frames of libc or of stripped code.
- A new panel, a drawing canvas, or settings.
- New fields in the headless JSON or in what AI Explain sends.

**Anti-goal:** a confident wrong label. It is worse than none.

## Approaches

| Approach | Trade-off |
|---|---|
| A. Extend the shadow stack to note each `push` and `sub rsp` | Smallest and exact, but Continue and Run to Cursor clear it |
| **B. Decode the function at each stop (chosen)** | Works after any stop; cannot work out every function |
| C. Use GDB's unwinder | Least code, but NASM writes no CFI and hand-written GAS usually has none |

The user chose B on 2026-12-28.

## What the learner sees

```
 factorial                                             current
  [rsp+0x00]  0x0000000000000003   local               ← rsp
  [rsp+0x08]  0x0000000000000004   saved rbx
  [rsp+0x10]  0x00007FFF…E400      saved rbp           ← rbp
  [rsp+0x18]  0x0000000000401032   returns to factorial+0x18
 factorial                                             caller
  [rsp+0x20]  0x0000000000000004   local
  … 480 bytes not shown
  [rsp+0x208] 0x4141414141414141   ✕ OVERWRITTEN, was main+0x12 at the last stop
```

- Each frame starts with a header row: the function's name, and `current` or `caller`.
- The `[rsp+0x..]` offsets stay, because learners write operands from them. `← rsp` and `← rbp` mark the slots those registers point at.
- A return address is always shown, however large the frame; the part left out is one row that says how much.
- The overwrite warning uses a shape and words as well as color.
- Existing behavior stays: clicking a value, zebra rows, symbols and pointer chains.
- With no frame worked out, the tab looks as it does today, plus one muted line giving the reason.

## How it works

### 1. Stack effect of a function (`internal/debug`, new file)

A pure function takes a function's instructions and its entry address, and gives for each reachable instruction:

- the distance of `rsp` from its value at entry, or unknown;
- the distance of `rbp`, when `rbp` holds a stack address, or unknown;
- which slots hold which saved registers.

A function is the code reachable from its entry, not a range up to the next symbol, which may be only a loop label. The walk follows direct jumps within the byte limit, steps over calls, and ends at `ret`. A jump to another function is followed too: the frame on the stack is still the first function's. Where two paths meet with different values, the value becomes unknown. It handles `push`, `pop`, `add`/`sub`/`lea` on `rsp` with constants, `mov` between `rsp` and `rbp`, `leave`, `enter`, `call` (assumed balanced) and `ret`. Any other write to `rsp` makes it unknown; `mov rsp, rbp` can make it known again.

A push is labelled by what the code shows:

- `saved REG`: a callee-saved register, pushed before the function writes it, and restored from the same slot on some path.
- `pushed REG`: any other register push, such as an argument or a temporary value.
- `local`: every other slot of the frame.

If the function has an indirect jump, code may be reached in ways the walk cannot see. Only its return address is then labelled, because memory proves that one separately.

Instructions come from GDB's disassembly, which gives the bytes and so the length of every instruction. `x86asm` decodes the operands, as `replay.go` does already. VEX and EVEX instructions are skipped by length because `x86asm` does not decode them reliably, and they do not move `rsp`.

### 2. Finding the function and proving it

The nearest symbol below `rip` may be a loop label, so a symbol alone does not prove a function start. For each symbol going back from `rip`, up to a limit:

1. Work out the `rsp` distance at `rip`, assuming the function starts there.
2. Read the value in the slot where the return address would be.
3. Accept the candidate if the instruction before that address is a direct `call` to it.

If the value follows an indirect `call` instead, the slot is still very likely the return address. The function's name needs one more check: the program stores or loads the candidate's address somewhere (in data, a relocation, or a `lea`/`mov` operand), or the shadow stack confirms the call. This is also how `main` is found in a libc program, because the C startup code loads its address; unwinding ends at `main`. Without that check the return address is labelled and the function is shown as `called through a pointer`, with its other slots unlabelled. ELF symbol types do not help: hand-written functions are usually untyped, as their loop labels are.

**`_start`** has no return address. It is accepted only if the `rsp` worked out for its entry equals the process's initial `rsp`, recorded at the session's first stop (rr replays too). Without this check, a walk that runs past the exit `syscall` into the next function could take a damaged return address for `argc`. Its first slot is labelled `argc`, and unwinding ends there.

If nothing is accepted, the frame is unknown.

### 3. Callers

After a proven frame, the caller's `rip` is the return address and its `rsp` is the next slot. Its `rbp` is the saved value if the callee saved it, otherwise unchanged. The same steps repeat until `_start`, an unknown frame, or the limit.

### 4. Overwritten return addresses

The session remembers the proven frames of the last stop: function start, return slot, return address, and the caller's registers. At the next stop, a frame, current or caller, is reported as overwritten when all of these hold:

- the walk of a remembered function, from that frame's own `rip`, leads to exactly the remembered return slot;
- the value there has changed;
- the new value proves no function: it follows no `call`, or a direct `call` to a different function.

The last condition separates damage from a new call of the same function at the same depth, which leaves another valid return address. The warning says `was … at the last stop`, which is true even if other calls came in between.

Callers are then taken from the remembered frames, each checked against memory again. One that no longer checks out is unknown.

A saved register is compared in the same way while its frame's return address is unchanged, but the label only says `changed since the last stop`. A new call from the same place can save a different value legitimately, so it is not called damage.

Remembered frames are dropped after reverse execution, Set Next Instruction or a new run. If the damage precedes the first stop inside the function, there is nothing to compare: the slot is `unknown` and the reason says that it does not look like a return address.

### 5. Data and display

- `Snapshot` gains the list of frames, each with its function name, slot range, labels and overwrite state, plus the reason unwinding stopped. History and replay then need nothing more than cloning it where `Stack` is cloned.
- Each frame carries its own return slot, so a frame larger than the slots read still shows it.
- The stack read grows from 16 slots to cover the proven frames, up to 64. Only the first 16 get pointer chains, because each chain costs reads through GDB. The headless output and exports keep 16.
- `layoutStack` draws the header rows and labels. Label text is built once per stop, not in `Layout`.

## Limits

| Limit | Value | Reason |
|---|---|---|
| Frames | 16 | Deep recursion must not slow stepping |
| Slots | 64 | Same |
| Candidate symbols per frame | 32 | Bounds the search in label-heavy code |
| Bytes decoded per function | 16 KiB | Bounds the disassembly request |

Results are cached by function start for the session, so stepping inside a function decodes it once. Self-modifying code can therefore get stale labels; `docs/tech-debt.md` records this. The values are starting points, to be adjusted by measurement.

### 6. Guard

Return address and saved register rows have a **Guard** button. It sets a hardware watchpoint on the slot's literal address, and the program stops just after an instruction changes it:

```
✕ Return address of copy overwritten by  mov [rdi+rcx], al   (copy.s:14)
  was main+0x12, now 0x4141414141414141
```

- A guard is an ordinary watchpoint: it is listed in the Watch tab, counts toward the four debug registers, and is refused with the existing message when they are used up.
- The watchpoint has the condition `$rsp < slot`. The `push` of a later `call` that reuses the slot happens at `$rsp == slot`, so it does not stop the program.
- The guard is released, with a line in the Console, at the first stop where the function has returned: `rsp` is above the slot, or the frames worked out at the stop no longer include it.
- With Rec or rr, a guard set after the damage finds the writer by running backward.

### Known limits

- Overwriting a return address with one that follows a call to the same function, or an indirect call, is not reported by the comparison. Guard does report it.
- `changed since the last stop` can be a new call. Guard tells the difference.
- Guard misses writes made by the kernel, such as `read` into a stack buffer (confirmed on GDB 18.1). The comparison at the next stop reports those.
- A function reached through a pointer whose address appears nowhere in the file is not named.

## Errors

A failed read, an undecodable instruction or a missing symbol table ends unwinding with a reason. It never fails the stop, and the raw stack is always shown.

## Testing

- **Table tests, no GDB:** prologues with and without `rbp`, pushes in mid-body, early returns, a jump to another function, an indirect jump, a push that is never restored, branches that meet with equal and different depths, `and rsp, -16`, `leave`, and VEX instructions.
- **GDB tests** (named with `GDB`, so `make gdb-matrix` runs them), for GAS and NASM: a breakpoint reached by Continue inside a recursive function; a stop below a loop label; an overflow after an earlier stop; an overflow before the first stop, with `_start` placed ahead of the function; a helper that overwrites its caller's return address; two calls of one function at the same depth, which must not warn; a frame larger than 64 slots; `main` in both libc templates; a function reached by an indirect call; `_start`; Guard on an overflow, on a later call that reuses the slot, on a kernel write, and backward in a recording.
- **UI:** a layout test for headers, labels and the overwritten row, and the frame allocation budget (`make perf`).
- **Speed:** time per step before and after, on the recursive program.
- `make ci`, `make gdb-matrix` and `make rr-test` pass.

## Order of work

The labels first, then Guard, which depends on them, in the same branch.

## Documentation

`docs/debugging.md`, `docs/tech-debt.md`, `CHANGELOG.md`, and an entry in the roadmap. Lessons are unchanged; "Room on the stack" and "Past the end of a buffer" could point at the labels later.

## Left to the builder

Type and file names, the exact wording of reasons, and the final limits.
