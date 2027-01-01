# Debugging

Inspecting and editing a paused program, the trace table, recording with Rec, Record and Replay, the floating-point control rows, and source-comment annotations. Debug keys are in [Keyboard Shortcuts](shortcuts.md); settings are in the [Configuration Reference](configuration.md).

## Program arguments, input and the GDB console

For a program built from source, arguments come from `args` in [`.ayra.json`](configuration.md#project-configuration-ayrajson); those of an opened binary come from [its own field](binary-analysis.md#program-arguments). Input comes from the **Program Input** row under the Console, labelled `stdin`. The row stays collapsed while idle to keep the Console uncluttered and opens automatically when a program or debug session runs (or click **Input** in the Console header, or press `Ctrl+\``, to show or focus it on demand).

The Console header also includes channel filter chips (**All logs**, **Program I/O**, **Debugger**, **Errors**) so step traces and debug messages do not drown out program output or build diagnostics.

The inspector starts closed. It opens with a debug session, a binary, or a lesson step that uses it, and stays open until you close it with the button at the right of the toolbar.

The lower inspector pane pins the four primary tabs (**Stack**, **Memory**, **SIMD**, **Watch**) and places **Trace**, **History**, **VMMap** and, for [boot sectors and kernels](bare-metal.md), **Screen** under the **More** menu with live activity counts (`Watch (N)`, `More (N)`). Selecting an overflow tab displays its name directly on the **More** button. The **Debug** icon on the left Activity Rail opens a dedicated sidebar listing **Breakpoints** (with quick add, reveal, edit, and remove), **Watchpoints**, and **Syscall Catchpoints** (`Catch Syscalls`; **To Syscall** and **To Call** are in the toolbar while paused), and **Toggle Inspector** in the top bar hides or restores the right inspector pane (starting a debug session or focusing an inspector panel restores it).

**RFLAGS** renders as seven stacked rounded tile cards (`CF`–`OF`) with a compact flag-change card beneath them. **REGISTERS** displays 64-bit hex values with midpoint spacing (`0x00000000 00000000`) and dimmed leading zeros (including while idle), keeps `RIP` in view below the others where there is room, and has a segmented **HEX | DEC | BIN** switcher in the header.

Click `stdin` to turn that row into the GDB console, labelled `(gdb)`, and click `(gdb)` to turn it back; `Toggle GDB Console Mode` in the Command Palette does the same. `run <args>`, `set args`, redirections and `file` typed in the GDB console are ignored: `run` and `starti` always start the session's program that way. A command after which GDB would wait for more lines (`define`, `document`, `commands`, `actions`, `if`, `while`, or `python`, `guile` or `compile` with no code) is refused: put it in a file and type `source FILE`. `Next` steps over a `call` and runs every repetition of a `rep` string instruction; on any other instruction it does what `Step` does, so a `push` of a code address before a `ret` does not make it run on. `stepi`, `si`, `nexti` and `ni` step like the `Step` and `Next` buttons, with a count too (`stepi 100`, `si $rcx`): the debugger shows one stop, where GDB would have stopped or where `Interrupt` ended the count. While a counted step runs, the only command the console takes is `interrupt`. `thread apply` and `frame apply` cannot run the program, because GDB does not report its stop: type the command without them. While `Rec` is on, after `with … --`, and for a count that assigns (`stepi $i++`), GDB does the counted stepping itself, where `nexti` with a count can run on past a pushed code address and runs one repetition of a `rep` instruction, and over `pushf`, `popf` or `iretq` it can leave the CPU's trap flag set, so that `Continue` then stops with `SIGTRAP` after every instruction until you type `set $eflags = $eflags & ~0x100`.

`delete` and `clear` typed there also remove the breakpoints from the editor and the Disassembly tab, with their conditions and log messages. A trace, and annotations in comments, are only off until the next debug session.

## Saved breakpoints

The breakpoints of a folder, with their conditions, skip counts, log messages and disabled state, are there again when you reopen it, also after closing the IDE. They are saved about a second after a change, and when you close or switch the folder. If you then discard unsaved edits (when you quit, or close or switch the folder), they are saved on the lines of the file as it is on disk. A breakpoint on a line that only those edits had is not saved.

If a file has changed meanwhile, a breakpoint stays on its line when that line still has the same text, and otherwise moves to the only line that has it. When there is no such line, or several, the breakpoint is dropped and the Console says so. It stays in the saved file until you change a breakpoint of the folder, or the text of a file that has one. Until then it returns if you undo the change to the source and reopen the folder.

- With one folder open in two windows, a save keeps what the other window added, changed or removed, and where both changed the same breakpoint, the later save wins. A window does not show the other's changes until it opens the folder again.
- They are kept in `folders/` beside [`session.json`](configuration.md#session-file-sessionjson), in one file per folder that only you can read, and never in the project folder or `.ayra.json`. The [watched values](#watched-values) of the folder are in the same file.
- If that file cannot be read, the folder opens without them and the Console says so. The file is renamed to end in `.unread` before a new one is written.
- Up to 1000 breakpoints are saved per folder, and the 200 folders whose breakpoints or watched values changed last are remembered.
- Not saved: breakpoints in [lessons](tutorials.md), where setting one can be the exercise, in tabs that are not a file yet, and in the Disassembly tab or an [opened binary](binary-analysis.md).

## Live disassembly

While your source is debugged, the [**Disassembly** tab](binary-analysis.md#the-disassembly-tab) (`Ctrl+Alt+D`) shows the instructions around the current one, in the syntax colors except for the current one itself. Click a row, or use `↑` / `↓`, to select an instruction (`›`). Each stop selects the current instruction again, and so does moving through the stop history. The buttons on a row set a breakpoint, open its address in Memory, set the next instruction or run to it. The first column marks breakpoints as the [editor gutter](shortcuts.md#gutter-markers) does, disabled ones included; a hollow ring shows where one can go, on the selected row and on the row whose first column is under the pointer. A row stays without either when its source line has the breakpoint at another of its instructions: a click there removes it. With that tab in front, `F9`, **Run to Cursor** and **Set Next Instruction** act on the selected instruction.

## Changed memory

The **Memory** tab marks what changed since the previous stop: a `*` after the address of the row, and the changed bytes in bold in the color of changed registers. With `2B`, `4B` or `8B` grouping, one changed byte marks its whole group. Bytes that a register points into keep their highlight, so there only the `*` shows the change. Bytes are compared by address, so the marks stay right while the view follows `rsp`. The 64 bytes below the view are remembered too, so what a `push` or `call` writes is marked. Bytes farther from the previous view are not. Where a row has no room for both, the name of the register that points into it takes the place of its ASCII text.

## Stack frames

At each stop, the **Stack** tab groups the values on the stack by function call and says what each one is. It reads this from the code and checks it against memory, so it works after Continue and Run to Cursor too, and in the stop history.

Each call starts with the name of its function and `current` for the one that is running or `caller` for one that waits for it to return. `← rsp` and `← rbp` mark the slots those registers point at. Click a value to open that address in the **Memory** tab.

| Label | Meaning |
|---|---|
| `local` | Space the function made for itself. |
| `saved rbx` | The caller's `rbx`. The function pushed it and restores it before it returns. |
| `pushed rdi` | A register pushed for another reason, such as a value to keep during a call. |
| `returns to main+0x12` | The return address: where `ret` will go, 0x12 bytes after `main`. It is a hex address when there is no symbol. |
| `argc` | The number of program arguments, counting the program's name. The program starts with it at the top of the stack. |
| `unknown` | The code does not say what the slot holds. |
| `saved rbx, changed since the last stop` | The saved value is no longer the same. |
| `✕ OVERWRITTEN, was main+0x12 at the last stop` | Something wrote over the return address, so `ret` will go to the wrong place. The old value is a hex address when there is no symbol. |

Slots above the first call have no label. `called through a pointer` stands in place of a name when the program called an address in a register or in memory, and the function there cannot be named. `… 480 bytes not shown` stands for the middle of a large frame; its return address is always shown.

### Guarding a slot

A return address or saved register of a function that has a name has a **Guard** button. Click it and continue: the program stops when something writes over that slot, and a banner names the instruction, for example `Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)`, with the old and the new value. The Console has the same text. The button reads **Guarded** while the guard is set; click it again to remove it.

A guard is one of the four watchpoints and is also listed in the **Watch** tab. It is removed when its function has returned.

To find a write that already happened, turn on `Rec` before it happens. Once the damage shows, guard the slot and press **←Cont**: the program runs backward to the instruction that wrote.

- `Guarded slot written` and `may already have returned` mean that the slot changed, but the calls on the stack could not be worked out there. The function may be over and the slot in use for something else.
- `at the last stop` after a value means that it was read at the last stop. The slot may have changed more than once since then.

Guard has limits:

- A write by the kernel, such as `read` into a buffer that is too small, does not stop the program. The **Stack** tab shows the damage at the next stop. If the program then writes over the slot itself, the old value shown can be from before the kernel's write.
- A write while `rsp` points at the slot, such as `mov [rsp], rax` in a function without locals, does not stop the program either. It looks like the push of the next call.
- The banner leaves the instruction out when it is not certain: in code without symbols such as libc, for AVX stores, and sometimes when there is a breakpoint right after the write.

### When labels are missing or wrong

A line such as `Frames: no symbols for this code` says why there are no labels, or no more of them. The values below it are still right. This happens:

- in code without symbols: libc, and programs that were stripped;
- in a `switch` case that is reached through a jump table;
- in `_start` after `and rsp, -16`, unless `rbp` holds the old `rsp`;
- when two functions could explain the stop;
- when there are more than 16 calls, or working them out takes too long.

Some damage goes unnoticed, and some changes are not damage:

- An overwritten return address is found only at the next stop, by comparing it with the stop before. [Guard](#guarding-a-slot) the slot to find the instruction that did it. If the damage was done before the first stop in the function, there is nothing to compare with.
- It is not reported when the new value is also a possible return address: one that follows a call to the same function, or a call through a pointer. When it follows a call to another function, it is reported only if that function has a symbol and its code could be followed completely.
- `changed since the last stop` can also mean that the function returned and was called again.
- A function called through a pointer gets its name only if the program's file holds its address and no other function fits.

## Inspecting and editing a paused program

Keys and command names are in [Keyboard Shortcuts](shortcuts.md).

- **Registers and flags:** hover or focus a general-purpose register row to reveal its edit pencil (or click the pencil hit target), type a hex or decimal value and press `Enter`. Leading zeros in hex values are dimmed so significant digits stand out. Toggle the `HEX`, `DEC`, and `BIN` chips in the **REGISTERS** header to show or hide value columns without wasting space on hidden columns. Click a flag to flip it. `rip` changes only through **Set Next Instruction**.
- **What a register points at:** rest the pointer on a value, or move the focus to it with `Tab`, to see the symbol, the kind of memory and what is stored there, for example `<ptr> [data] → 0x402000 <msg> "Hello"`. `…` after the text says that it goes on. In a wide inspector the most telling part also stands beside the value; hide a column to make room for it. A plain number has none, and `RIP` is left out. The card of a register in the editor shows the same.
- **Short windows and high zoom:** when a register row with its previous value does not fit, the registers show one value column. Click another column chip in the header to show that one. If that is still not enough, the registers take more of the inspector, down to the tabs below. Focus or click the lower pane (`Ctrl+F6`) and it takes the room instead, until the registers get the focus again. Once you drag the divider, it stays where you put it. Where a row is taller than its pane, the arrow keys move through it in parts. In such a column, a stop that changes a register scrolls just enough to show the first one that changed, not counting `RIP`. It does not scroll when a changed row already shows whole, or while you edit a register, hold the list, or have the focus on a value or its edit button.
- **SIMD tab:** vector lanes align in fixed-width columns under a sticky `[0]`, `[1]`, … header (with horizontal paging arrows when wide vectors exceed the panel width). Changed lanes are highlighted individually in bold with an underline bar and their previous value aligned underneath. Click a lane, type a value in the format the `Lane:` button shows and press `Enter`.
- **Memory tab:** in the row with the **Write** button, type an address (a number, a symbol, or a register such as `rsp+8`) and up to 64 bytes in hex. When the pane is too short for all the controls, they take the height of one row: scroll over them, or press `Tab`, to reach the grouping and **Write** rows.
- **Watch tab, values:** shows registers, flags and memory of your choice at every stop. See [Watched values](#watched-values).
- **Watch tab, HARDWARE WATCH:** stops the program when memory is accessed. **Focus Watchpoints** in the Command Palette scrolls to it. Type a symbol or a `0x` address, choose the size (`1B` to `8B`) and the access (`W` write, `R` read, `RW` both), and click **Add**. Registers cannot be watched, and there can be four watchpoints at most.
- **History tab:** keeps the last 256 stops. Click one, or use **Older** and **Newer**, to see its registers, flags, stack and disassembly. Nothing can be edited until you return with **Live**; Step and Continue always act on the live program.
- **System calls and calls:** **Catch Syscalls**, in the **Debug** sidebar, stops at the entry and return of every system call until you turn it off, and **To Syscall** runs to the next entry or return. **To Call** runs to a `call` in the current function. See [What a call is given](#what-a-call-is-given).

Above the registers, banners say whether the conditional jump about to run will be taken, which call or system call the program stopped at and with which arguments, why it crashed, and why the last instruction changed a flag. By default the flag explainer shows primary flags (`CF`, `ZF`, `SF`, `OF`, `DF`) to keep the register list height steady; click `+ PF/AF` to reveal minor parity and adjust flag explanations. When the window is too short for them, the banners scroll: use the mouse wheel, or `Tab` to them and use the arrows, `PgUp`, `PgDn`, `Home` and `End`.

Renaming or moving a source file in the Explorer does not end the session: its breakpoints and stops still match, although the debugger knows the path the program was built from. A new file created at that old path is not part of the running program until you start again.

### Watched values

The **VALUES** list at the top of the **Watch** tab is read again at every stop, and after you change a register or memory. Type an expression, choose how to show it and press `Enter`. Click an entry, or move the focus to it with `Tab` and press `Enter`, to change it; `Esc` gives the change up. The `×` beside an entry removes it.

An expression is written as a [trace column](#columns) is. What it means depends on the type:

| Written | `signed`, `unsigned`, `hex` | `string`, `array` |
|---|---|---|
| `rsi` | the value of the register | the memory at the address in `rsi` |
| `[rsi]`, `[msg]` | the value stored there: 8 bytes, or as many as `byte`, `word` or `dword` before it says | the memory at that address |
| `&msg` | the address of the label | the memory at `msg` |
| `msg` | refused: write `[msg]` or `&msg` | the memory at `msg` |
| `$rax*2`, `*(char**)$rsp` | the value of the GDB expression | the memory at the address it gives |

- `*` and a color mark a value that differs from the one at the stop before.
- A string ends at its zero byte. After 256 bytes it is cut, and `… (first 256 bytes)` says so.
- An array has 1 to 64 elements of 1, 2, 4 or 8 bytes, shown as signed decimals. An element that cannot be read shows as `??`.
- An entry that cannot be read says why, and the others are still read. Assignments are refused, and so is an expression that calls a function of the program. A GDB that cannot rule such a call out refuses every expression with both `$` and a parenthesis.
- With a past stop selected in the **History** tab, the list still shows the current stop, and says so. While the program runs it shows the last one.
- There can be 32 entries. They are saved for each folder as the [breakpoints](#saved-breakpoints) are, but not in lessons or without an open folder.

### What a call is given

When the program is paused on `syscall`, with or without **Catch Syscalls**, a banner names the system call and its arguments:

```text
write (1)
rdi fd=1 (stdout)  rsi buf=0x402000 "Hello, world!\n"  rdx count=14
```

- Common calls show the names of flags, such as `O_WRONLY|O_CREAT`, of signals and of `fcntl` and `futex` operations, and the text of paths and of the buffers they read. Addresses stay hexadecimal, and so do flag bits, signals and commands without a name.
- At most 64 bytes of a text are read. `…` marks text that goes on, and bytes that cannot be printed are written like `\x00`.
- A buffer that the call fills, as in `read`, shows only its address. After the call, the banner shows the result and no arguments.
- `stdin`, `stdout` and `stderr` are the usual meaning of 0, 1 and 2; the program may have redirected them.
- `int 0x80` takes its arguments in other registers, so they are not explained.

When the program is paused on `call`, the banner lists the six registers for integer arguments: `rdi`, `rsi`, `rdx`, `rcx`, `r8` and `r9`. The debugger cannot know how many of them the function uses, so some may hold leftovers.

What registers point at and what a call is given also show in **History** and while replaying a recording.

## Debugging an opened binary

**Debug Binary** runs a program you opened rather than built, after asking: see [Binary analysis](binary-analysis.md#debug-binary). Debugging executes it with your permissions and without a sandbox, so use a virtual machine for programs you do not trust.

## Trace table

A trace table shows how registers, flags and memory change each time the program reaches one line, for example each pass of a loop. Put the caret on the line, choose **Trace This Line…** (`Ctrl+Shift+F9`), type the columns in the **Trace** tab and press `Enter`. On a label or a comment, the next instruction is traced. If no debug session is open, the program is built and run. If one is open, press Continue.

Each row holds the values **just before the line runs**. The program does not stop for a row. **Skip** leaves out that many passes first, up to 1,000,000, and the **Hit** column still counts them. **Only if** takes a GDB expression such as `$rcx < 10` (registers need the `$`) and leaves out the passes where it is false, for example all but the last ones of a long loop; Skip and Hit then count only the passes where it is true. A pass where it cannot be read adds a row, and the Console says why. The `HEX` / `DEC` / `UINT` / `BIN` button beside **Clear** changes how the values are shown, and `Copy` copies the table as tab-separated text for a spreadsheet.

### Columns

Separate up to 8 columns with commas.

| Column | Shows |
|---|---|
| `rax`, `ecx`, `al`, `r8b` | a general-purpose register, or part of one |
| `ZF`, `CF`, `SF`, `OF`, `PF`, `AF`, `DF` | one flag, 0 or 1; `eflags` shows them all as a number |
| `[rsi]`, `[rbx+rcx*8]`, `[counter]` | the 8 bytes at an address |
| `dword [rsi]`, `byte ptr [msg+1]` | 4 bytes and 1 byte there; `word` is 2 and `qword` is 8 |
| `(%rsi)`, `8(%rbx,%rcx,4)`, `counter(%rip)` | the same in AT&T form |
| `&counter` | the address of a label |
| `$rax*2`, `*(int*)$rsi` | a GDB expression that contains `$`; quotes, braces and anything that assigns (`=`, `++`) are refused |

A label needs brackets: `[counter]` is the value stored there. A local label such as `.loop` cannot be used. Floating-point and vector registers have no column form.

### What to expect

- The rows stay after the program ends. A new session, a new trace or **Clear Trace** empties the table.
- A pass is not listed when the program is already paused on the line or starts there.
- Going backward with `←Step`, `←Next` or `←Cont`, or with a reverse command typed in the GDB console, adds no rows. Going forward again adds the passes again.
- A trace slows a loop to roughly 10,000 passes per second.
- After 10,000 rows the trace stops and the program goes on at full speed. Raise **Skip** or set **Only if** to see later passes.
- If an address cannot be read, that cell says `unreadable` and the program pauses there.
- If a column cannot be evaluated, for example because it names something the program does not have, the program pauses once, the tab shows the reason, and the trace is off until the next session.
- A condition GDB refuses, such as `rcx < 3` for `$rcx < 3`, turns the trace off and the tab shows the reason.
- A breakpoint or a failed `ASSERT` on the program's first instruction still stops it; press Continue to go on.
- There is one trace at a time, in a source file. Opened binaries have none.

## Recording with Rec

`Rec` in the debug toolbar (`debug.toggleRecord`) records each instruction the program runs from there on, revealing `←Step`, `←Next` and `←Cont` so you can step backward. The reverse shortcuts work also while the buttons are hidden. It uses GDB's `record full` and slows the program down a lot. A recording ends after 200,000 instructions. The program does not pause at that limit: at its next stop the recording is gone, and the button reads `Rec RO`.

**GDB cannot record every instruction.** When a run reaches one it cannot record, the recording ends and the program pauses there. If the program is already stopped on a `lahf`, `sahf` or AVX instruction that GDB cannot record, Step or Continue ends the recording and runs on without it. The Console and the **History** tab give the reason, and the button reads `Rec RO`: you can still look at the earlier stops, but not step backward. `←Step` then shows the previous stop, read-only, and `←Next` and `←Cont` only log a message. Continue and the other forward commands go on without recording. Once past the instruction, press `Rec` to start a new recording.

This happens at:

- `lahf` and `sahf`.
- AVX instructions: all of them on GDB 12 to 15, and many on GDB 16 to 18. No version records FMA (`vfmadd…`) or AVX-512.
- Some other instructions, such as `aesenc`, `movbe` and `int 0x80`, and system calls that GDB does not know.
- A write to an invalid address. Continue then shows the crash and its explanation.

If GDB cannot run the program any further after such an instruction, the Console asks you to stop and restart the debug session. This is most likely when the instruction has a breakpoint on it, or when you resumed from the GDB console.

A recorded program also pauses at the `syscall` that ends it, because GDB does not run that one while recording. The recording is still complete there: step backward to look at the run, or turn `Rec` off and Continue to let the program finish.

[Record and Replay (rr)](#record-and-replay-rr) has none of these limits, but needs `rr` and records a whole run from the start.

## Boot sectors and kernels

A project whose `.ayra.json` sets `machine` is booted in QEMU and debugged from its first instruction. See [Boot sectors and kernels](bare-metal.md).

## Record and Replay (rr)

`Record and Replay (rr)` in the Command Palette (`Ctrl+Shift+P`), available when no debug session is active, builds the program, runs it once under [rr](https://rr-project.org), and debugs that recording. Use it instead of `Rec` when you need to go back further than `Rec`'s 200,000-instruction cap, to see the same run with the same input every time, or to Reverse Continue from a bad value to the write that a watchpoint catches.

> **Recordings have a time limit.** It is `toolchain.run_timeout_sec`, **5 seconds by default, and unlike for Run it includes the time you spend typing input**. A recording that runs longer is killed and discarded. Raise it (the maximum is 120), or set it to `0` for no limit, in [`config.json`](configuration.md) before recording an interactive program.

### Requirements

- Linux, with `rr` on `PATH`, and a CPU and kernel that rr supports. rr is optional: `ayra-ide --doctor` does not fail when it is missing. Verified with rr 5.7.0 and GDB 15.1, rr 5.9.0 and GDB 16.3 or 17.1, and rr 5.10.0 and GDB 18.1.
- rr's own messages appear in the Console.
- rr 5.7.0 and older, as in Ubuntu 24.04 and Debian bookworm, refuse to record while `kernel.perf_event_paranoid` is above 1: run `sudo sysctl kernel.perf_event_paranoid=1`. The versions before 5.7.0 also do not know newer processors such as AMD Zen 4.
- On AMD Zen, rr 5.10.0 refuses to record until rr's SpecLockMap workaround is applied (`sudo systemctl start zen_workaround.service` where the package ships it); rr 5.9.0 only warns. rr's message, with a link, appears in the Console.

### A session

1. The program runs once in the Console. Type its input there. `Interrupt` sends it `Ctrl+C`, which normally ends it there, and that run is replayed. `Stop` discards the recording.
2. The debugger opens on the recording at the program's first instruction (at `main` for a libc build). The toolbar shows `Replay`.
3. Step and Continue forward, or `←Step`, `←Next` and `←Cont` backward, with no instruction cap.

### Limits

- Registers, flags, memory, SIMD lanes and the next instruction cannot be edited.
- Syscall catchpoints and **To Syscall** are unavailable.
- The last stop is `End of recording`, not an exit code; only backward commands work there. The recorded exit code, or the fact that a signal ended the run, is logged when recording finishes.
- Program output is printed again each time the replay passes a `write`.
- `Interrupt` takes effect at rr's next recorded event, such as a system call or signal; in a loop without system calls that is the end of the recording.
- A crash is shown with the same banner as in an ordinary session. rr does not report the fault address, so it is worked out from the instruction, the registers and the memory maps. The banner leaves it out when that does not settle it, for example when both operands of a `movs` are bad, or with an AVX instruction. Stepping or continuing forward from it reaches `End of recording`. Going backward, the first `←Step` stays on the faulting instruction and the second moves back.
- Commands typed in the GDB console work, and the reverse ones behave like the `←` buttons. The console refuses what would mislead or break the replay: assignments to registers or memory (`set var x = 1`, `print $rax = 1`), which rr silently drops; `jump` and `return`; anything that names `$_siginfo`, which stops reverse stepping from working; forward commands such as `stepi` or `continue` at `End of recording`; and `set exec-direction reverse`. GDB's own variables (`set $i = 0`) and settings (`set print pretty on`) work as usual. The check looks at what a command runs: behind `with`, `thread apply`, `frame apply`, `pipe` and `interpreter-exec console`, into aliases and `eval`, and into the lines of user-defined commands, their hooks and sourced GDB scripts. None of those last ones or `pipe` may run the program backward: type the reverse command itself, or an alias of it. A command that starts before `End of recording` and steps past it partway through can end the session. What Python or Guile code runs is not checked, and neither is a script GDB finds only on its search path, so a change or a jump there is silently lost and running backward there can end the session at the start of the recording.
- `Restart Debugging` goes back to the start of the same recording, so no input has to be typed again. It builds and records a new run instead when the program's source, a file it includes or takes in with `incbin`, its arguments or its build settings changed since. It also does so every time when the name of such a file cannot be read from the source (built by a macro, or written with a `\` escape), when a file taken in with `incbin` cannot be read or is not a regular file, when those files come to more than 256 MiB together, or an include is by absolute path. To record a new run of an unchanged program, use **Record and Replay** again.
- The **Program Input** row has no effect on a replay: it repeats the input typed while recording.
- A `LOG` prints again when execution passes it going backward.
- Breakpoints changed while the replay is running take effect at its next stop. The exception is a breakpoint on an address the Disassembly tab has not shown yet: it is removed again, with a message in the Console, so set it once the replay has stopped.

## MXCSR and x87 control/status

While a session is stopped, the SIMD tab begins with three read-only rows: `MXCSR` (SSE/AVX control and status), `FCW` (x87 control word) and `FSW` (x87 status word). Each shows its hex value, the set flags by name and the multi-bit fields as `NAME=value`.

| Fields | Registers | Meaning |
|---|---|---|
| `IE` `DE` `ZE` `OE` `UE` `PE` | MXCSR, FSW | An exception has occurred: invalid operation, denormal operand, divide by zero, overflow, underflow, precision (inexact). Flags stay set until software clears them. |
| `IM` `DM` `ZM` `OM` `UM` `PM` | MXCSR, FCW | The matching exception is masked: the CPU produces a default result instead of trapping. |
| `RC` | MXCSR, FCW | Rounding mode: `nearest`, `down`, `up` or `zero`. |
| `DAZ`, `FZ` | MXCSR | Denormal inputs are treated as zero; denormal results are flushed to zero. |
| `PC` | FCW | x87 precision: `24-bit`, `53-bit`, `64-bit` or `reserved`. |
| `SF`, `ES`, `B` | FSW | x87 register-stack fault; an unmasked exception is pending; FPU busy (mirrors `ES`). |
| `C0` `C1` `C2` `C3` | FSW | Condition codes set by x87 compare and examine instructions. |
| `TOP` | FSW | Which physical register is currently `st(0)`. |

A `*` marks a register that changed at the last stop, and its changed fields are drawn bold. A flag that was cleared is no longer listed, so only the register's `*` and hex value show it. The rows scroll with the vector register list, and `Copy SIMD Registers as Text` and the tab's **Copy** button include them.

## Source annotations

A comment in the built file, or in a file it includes, that starts with `WATCH`, `ASSERT` or `LOG` acts on debug sessions:

| Comment | Effect |
|---|---|
| `WATCH expr[,width[,access]]` | Adds a hardware watchpoint when the session starts. `width` is 1, 2, 4 or 8 bytes (default 8); `access` is `r`, `w` or `rw` (default `w`). `expr` is a symbol or `0x` address, not a register. |
| `ASSERT expr` | Each time execution reaches the line, before its instruction runs, stops if the GDB expression is false and logs `[assert] FAILED`. On a line of its own it applies to the next instruction. |
| `LOG message` | Each time execution reaches the line, before its instruction runs, prints the message to the Console. On a line of its own it applies to the next instruction. Placeholders are those of the breakpoint dialog's Log message (`Alt+F9`): `{expr}` hex, `{expr:d}` decimal, `{expr:s}` the C string at address `expr`, as in `{&label:s}`; `{{` and `}}` are literal braces. |

NASM:

```nasm
section .bss
count: resq 1

section .text
global _start
_start:
    mov rcx, 3
    ; WATCH count
.again:
    add [rel count], rcx    ; LOG rcx={$rcx:d}
    loop .again
    mov rax, [rel count]
    mov rdi, 0              ; ASSERT $rax == 6
    mov rax, 60
    syscall
```

GAS:

```gas
.bss
count: .long 0

.text
.global _start
_start:
    mov $3, %ecx
    # WATCH count,4,rw
again:
    add %ecx, count(%rip)   # LOG ecx={$ecx:d}
    loop again
    mov count(%rip), %eax
    mov $0, %edi            # ASSERT $eax == 6
    mov $60, %eax
    syscall
```

To log a result, put the `LOG` on the line after the instruction that produces it. On the `syscall` line it would print the old `rax`:

```nasm
    syscall                 ; read
    ; LOG read {$rax:d} bytes
    mov rbx, rax
```

In GAS, write `# LOG read {$rax:d} bytes` the same way.

### Rules and limits

- The keyword is upper case and directly follows a single comment marker of the selected assembler (`;` with NASM, `#` or `//` with GAS and Clang); one inside `/* */` is ignored. `;; ASSERT` or `# assert` is an ordinary comment, and gets no message.
- The built file and the files it includes, directly or not, are scanned, each once. Includes are looked up as a build does it: in the folder of the main source, in the workspace folder, then in the project's `include_paths` and the `-I` folders of its `extra_asm_flags`; an include written with an absolute path is read from that path. The bundled `io64` files are not scanned. Comments are read when the session starts. Included files are read from disk, as the assembler reads them: save an edited one first, or its new annotations are not seen.
- What cannot be scanned is named in the Console at each launch, in `[annotation]` lines: an include whose file name is built by a macro or written with a `\` escape, a file that cannot be read, and files past 16 MiB of included text. After a few such lines the rest are only counted. Includes in a conditional block that is not assembled are scanned too.
- In `ASSERT`, use `==`, not `=`, to test equality; the other comparisons (`!=`, `<`, `<=`, `>`, `>=`) work too. An annotation that would change the program (`=`, `+=`, `++`, `--`) or names `$_siginfo` or `$_shell` is refused with an `[annotation]` message, as are malformed ones and those GDB rejects. A function call in an annotation is not refused: it **runs that function in your program**.
- x86-64 has four hardware watchpoints, shared between `WATCH` comments and the ones you add yourself. Extra ones are reported and skipped.
- An `ASSERT` or `LOG` on the instruction where the session first stops is checked or printed there.
- Annotations do not wait for a resume typed in the GDB console. In a libc replay, `ASSERT` and `WATCH` are not yet in force for code that runs before `main`, such as constructors.
- The debugger names one breakpoint per stop. When your own breakpoint, or another `ASSERT`, shares the address, the other `ASSERT`s there are checked as well and each failure is logged once.
- A replay refuses to remove a watchpoint while the program runs; it is removed, and leaves the Watches list, at the next stop.
- `debug.annotations` in [`config.json`](configuration.md) turns annotations off. Headless and grading runs ignore them.
