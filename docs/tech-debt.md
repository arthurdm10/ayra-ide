# Technical Debt

Known shortcuts with a ceiling. Each entry says what was done, where it stops working, and the upgrade path. Remove an entry when it is paid off.

## Debugged programs start through a shell

- **Where:** `internal/debug/gdb_mi.go` (`launcherScript`, `pinShell`, `-gdb-set startup-with-shell on`), `internal/debug/launcher_linux.go` (`writeLauncher`).
- **What was done (Milestones 3a and 14):** GDB composes the shell command that starts a program and does not quote every path or argument, so for each session the engine writes a `/bin/sh` script into a file that exists only in memory (`memfd_create`), with every word single-quoted, and gives GDB its `/proc/<pid>/fd/<n>` path as `SHELL`. The script ignores GDB's command line. Anything that is not a program start (the console's `shell`, `pipe` and `make`) it hands to `/bin/sh`. The program's original `SHELL` is restored with `set environment` / `unset environment` before the entry command.
- **Ceilings:**
  - The host must have a POSIX `/bin/sh`.
  - `/proc` must be mounted, and the kernel must allow executable memory files: `vm.memfd_noexec=2` stops every launch.
  - Arguments and redirections typed in the GDB console (`run a b`, `set args`, `starti <file`) are ignored, and so is a `file` command: `run` starts the program the session was opened with. So does a console `shell` command that itself begins with `exec `.
  - The program sees a slightly different environment from the one it would get without a shell: whatever `/bin/sh` exports at startup, plus GDB's `LINES`/`COLUMNS`.
  - A `SHELL` value with leading or trailing whitespace is restored trimmed, because GDB's `set environment` trims it.
  - A `SHELL` value that contains a control character is not restored, and the program sees the launcher's path.
- **Upgrade path:** on GDB 17 and later, which quote correctly with `startup-with-shell off`, skip the shell entirely. That needs a GDB version probe and a second launch path, avoided on purpose.

## Some input queued around a tab switch is not tied to the painted text

- **Where:** `internal/ui/panels/shell.go` (`Layout`, `drainPaintedInput`, `bindPaste`).
- **What was done:** queued editor input, shortcuts, palette commands, toolbar clicks, find bar input and clicks in the gutters are applied to the painted tab before another one is loaded. If that tab's text was replaced meanwhile, typed keys are dropped and logged, and find bar replacements and breakpoint clicks are dropped. So is a paste that arrives when another tab is shown.
- **Ceiling:** a key pressed while the frame that shows a new tab is being built goes to the new tab: Gio delivers it after that frame, and key events carry no time (checked in Gio v0.10.3). A reload of the tab already on screen loads before the keys, so they edit the new text of the same file.
- **Upgrade path:** timestamps on Gio's key events, to tell at which frame a key was pressed.

## EOL history inlays are drawn as overlays

- **Where:** `internal/ui/panels/inlays.go` (`paintHistoryInlays`, `placeInlays`, `inlayLabel`), `internal/ui/panels/coverage_gutter.go` (the cached visible paragraphs).
- **What was done (Milestone 8, Task 3):** gvcode has no inlay or virtual-text decoration, so the register and flag delta after each stepped line (`← RAX=0x1 ZF=1`) is painted over the editor after `Editor.Layout`. Each inlay starts 16 dp right of the line's last character, found with `TextView.RuneCoords`, and is clipped to the text area.
- **Ceiling:** an inlay is skipped when fewer than 24 dp remain between the end of the line and the editor's right edge, so a long line shows no inlay. With too little room for the whole text, it ends with `…` after the last entry that fits, which can leave only the arrow. The overlay reserves no layout space, so it never pushes text and cannot be selected or copied.
- **Upgrade path:** a native `InlayText` decoration in the fork. Its painter only draws the glyphs of the line, so this needs shaping, scroll width and hit testing of its own.

## Line highlights are painted over the gutter markers

- **Where:** `ThinTint` in `internal/config/contrast.go`, used by `EditorColorScheme` in `internal/ui/theme/resolver.go` and `HighlightedLines` in `internal/ui/panels/gutter.go`. The Disasm rows use it for their contrast only.
- **What was done:** gvcode paints line highlights after the gutter. The highlights of the caret's line and the paused line are turned into the most transparent colors that give the same line color on the editor background, so that the markers and the line number show through.
- **Ceilings:** in light themes the markers on those lines are still paler, and the highlight of the paused line keeps its own opacity: breakpoint markers on it have a contrast of 2.4:1 to 2.9:1 in `high-contrast-light`, short of 3:1. `ThinTint` also makes up for the GPU mixing linear light, which the contrast rules do not model; other translucent colors, such as the current instruction in the control-flow graph (`cfg_view.go`), still come out brighter in dark themes than the rules expect.
- **Upgrade path:** have the gvcode fork paint the highlights before the gutter, and have the contrast rules mix linear light.

## A GAS character constant without a closing quote gets one

- **Where:** `onTextInput` in the gvcode fork; `refreshSyntaxFlavor` in `internal/ui/panels/editor.go`.
- **What was done:** typing an opening quote adds the closing one, and typing the closing one moves over it.
- **Ceiling:** GAS also accepts a character constant with only the opening quote (`$'a`). Typing `$'a,` leaves the added quote after the comma, and so does an apostrophe that starts a word in a comment.
- **Upgrade path:** do not pair `'` for GAS and Clang, or in comments.

## Steady caret of single-line fields is an overlay

- **Where:** `internal/ui/components/primitives.go` (`TextField`, `paintSteadyCaret`, `SteadyCaretRect`).
- **What was done (Milestone 6, Task 3):** Gio's `widget.Editor` cannot turn caret blinking off, because the blink runs on an unexported start time. With `accessibility.reduce_motion` on, a steady caret is painted on top of the blinking one. The code editor uses the gvcode fork's `WithCaretBlink` instead.
- **Ceiling:** the steady caret spans from one text height above the baseline to 0.3 below it and is 2 dp wide, so it is slightly taller than Gio's. The blinking caret is still painted underneath.
- **Upgrade path:** a blink option in Gio.

## Rename Symbol leaves every changed file as an unsaved tab

- **Where:** `internal/app/refactor.go` (`RenameSymbol`, `UndoRename`), `internal/ui/panels/tab_editors.go`.
- **What was done:** a rename opens every affected file as an unsaved tab and writes nothing to disk. Each tab keeps its own undo history while another is shown, and Undo Last Rename takes the rename back in every file, or in none if one was edited since.
- **Ceiling:** only the last rename can be undone as a whole, and it cannot be redone as a whole. The histories of hidden tabs are kept for the last 16 shown and 1,000,000 characters in total (about 280 bytes each, mostly laid-out text). Save As and renaming a file start a new history. A file changed outside the IDE aborts the rename with a "changed on disk" message instead of merging; retrying succeeds.
- **Upgrade path:** let gvcode hand over the history of a text without its layout, so that more can be kept; a list of workspace edits in `internal/app` if more than one rename has to be undone.

## A rename can misjudge a NASM macro named like an instruction

- **Where:** `expandsMacro` in `internal/lang/nasmoverload.go`, `instructionsNamed` in `internal/lang/index.go`.
- **What was done:** a use of such a name is a call when an overload, from any workspace file, accepts its argument count and no enclosing body of that name does. Otherwise it is the instruction.
- **Ceiling:** the source text is read, not expanded. When overloads overlap, NASM calls another one from a body that accepts the count, and the rename leaves that use alone: the same count in both branches of an `%if`, or in separate programs of one folder, is more common. Uses before the definition or after `%unmacro` count as calls. Commas that come from a `%define`, or from a braced argument passed on as `%1`, are not counted. With a count that is not a plain number, or a name that is also a `%define`, only the bodies of the name are left alone. Tested with nasm 3.02 only.
- **Upgrade path:** ask the NASM preprocessor (`nasm -E`) which uses it expands.

## Machine-code bytes are those of the last build

- **Where:** `internal/toolchain/listing.go` (`ParseListing`), `internal/app/listing.go` (`changedLines`, `old`, `setListingLocked`), `internal/ui/panels/listing_gutter.go`.
- **What was done:** each build asks the assembler for a listing and maps the lines of the built file and of the files it includes to their bytes. After an edit, lines outside the changed spans keep their bytes at their new numbers, and a `~` marks bytes as old. The mark compares the built texts with the open tabs, the disk cache and the texts of closed tabs, and the assembler, its flags and the include paths with the current ones. The column takes at most a third of the editor and is hidden when fewer than 3 bytes fit.
- **Ceiling:** unchanged lines are not assembled again, so marked bytes can differ from what the next build gives. A change that another program makes to a file that is not open marks nothing until the folder is rescanned, and the rescan reads only the extensions of `isAsmSourcePath`, within its size and count limits. Files outside the folder, and closed files with another extension (such as `.h`), can be changed or deleted by another program without a mark. An include in a disk conflict stays marked after a build. An include that was unsaved during the build keeps only its own mark. In a narrow window, such as 1280×800 at 200%, the column is not shown and nothing says why. Between several edits some unchanged lines can show none, and of identical lines the bytes can move to another copy. With changes far apart in a 50,000-line file, each key costs about 5 ms. A file included more than once shows the bytes of the first time. One included from a macro or by an absolute path shows none, and with GAS it can hide bytes of the main source when its last row number is the one the main source stopped at. NASM 2.15 numbers included rows differently, so its included files show none. The NASM rows are read by fixed columns and the GAS rows by tab (main-file rows tested with nasm 2.15.05, 2.16.01 and 3.02 and as 2.38, 2.40 and 2.47; included files with nasm 3.02 and as 2.47); a different layout shows no bytes rather than wrong ones. Clang writes no listing, so its builds show no bytes. Its line table cannot stand in for one: data and alignment padding have no rows.
- **Upgrade path:** let the disk check also look at the files of the last build, whatever their extension and whether or not they are open. Read a Clang listing if LLVM adds one.

## Clang includes are expanded as text

- **Where:** `internal/toolchain/include_expand.go` (`expandIncludes`), `internal/toolchain/gas_linux.go` (`expandForClang`).
- **What was done (Milestone 16):** Clang credits code from an `.include`d file to wrong lines of the including file, so a source with includes is written to one temporary file, with `# <line> "<file>"` markers naming the originals.
- **Ceilings:** an include inside a macro or repeat block, or on a line with another statement, is left to Clang and keeps its wrong lines (checked with Clang 23.1.5); so does one whose file ends inside an open comment, string, macro or repeat block, whose conditional blocks do not pair up, or whose path holds `"`, `\` or a newline. Expansion ignores `.ifndef` guards, so headers that include each other many times over can add more than 16 MiB; Clang then reads the original source, and the build warns that line numbers around includes can be wrong. An endless include cycle is reported only when no conditional block or `.end` could stop it; any other ends at the build timeout.
- **Upgrade path:** drop the expansion when Clang tracks included files itself.

## ABI checker only sees single-stepped calls

- **Where:** `internal/debug/shadow_stack.go`, `internal/debug/abi.go`.
- **What was done (Milestone 9a, Task 1):** the shadow call stack pushes a frame when a `call` is stepped and checks callee-saved registers and stack alignment when its `ret` is stepped.
- **Ceiling:** `Continue`, Continue until Syscall, Exit or Call, Run to Cursor, reverse execution, Set Next Instruction and GDB console commands that resume the program clear the shadow stack. Calls made during them are not checked, nor are the returns of functions entered before or during them. The Console says so once, and checking resumes at the next stepped `call`.
- **Upgrade path:** temporary breakpoints on `call` and `ret` while running. GDB alone needs about 43 µs for each hit, before any register is read, so a program with a million calls would take over a minute.

## A large function without a nearby known instruction is walked at a stop

- **Where:** `insnsBefore` in `internal/debug/disasm.go`.
- **What was done:** x86 code cannot be read backward, so the listing before the program counter starts at an instruction seen before or at the start of the function, and GDB disassembles the code from there in pieces of 2 KiB.
- **Ceiling:** the walk may take 1 s. After that, the Disassembly tab starts at the current instruction for this stop. It happens only for a stop that is very far into a function and near no earlier stop.
- **Upgrade path:** start from the nearest line of the program's line table.

## Sizes of plain labels and data are estimated from address gaps

- **Where:** `internal/toolchain/sizereport.go`.
- **What was done:** a function has its recorded `st_size`; any other symbol's size is the distance to the next symbol in its section.
- **Ceiling:** alignment padding is charged to the preceding plain label or data symbol. GAS, NASM and Clang record 0 for those, and NASM with debug information records one element for data. A label inside a sized function is counted in both.
- **Upgrade path:** none until assemblers record sizes for them.

## Runs to the exit stop inside GDB at every system call

- **Where:** `internal/debug/syscall.go` (`ContinueUntilExit`, `catchExits`), used by `--until-exit` and `--dump`.
- **What was done (Milestone 9b):** GDB catches only the exit calls, but it still halts the program at each system call to look at its number.
- **Ceiling:** about 20 µs per call. A program that made 500,000 of them took 9.5 s, close to the 10 s default of `--headless` and past the 5 s default of `--grade`.
- **Upgrade path:** none known without side effects. A seccomp filter that traps only the exit calls (`setpriv --no-new-privs --seccomp-filter` as GDB's `exec-wrapper`) ran 100,000 calls in 0.12 s instead of 2.4 s. But child processes inherit it and die with `SIGSYS` when they exit, it forces `no_new_privs`, and it needs a `setpriv` with that option.

## An interrupt in a replay waits for rr's next event

- **Where:** `internal/debug/replay.go` (`noteReplayStop`, `replayPosition`).
- **What was done:** the engine parks a replay at both ends. It compares rr's event and tick count (`when`, `when-ticks`) with those of the first instruction and of the recorded exit of the debugged process (`rr dump -t PID TRACE`).
- **Ceiling:** an interrupt takes effect only at rr's next recorded event, which in a loop without system calls is the end of the recording. When rr does not give its position, or the recording has no exit event, only GDB's own stops mark the ends. If the program's first thread exits before its other threads, an interrupt at that exit is taken for the end.
- **Upgrade path:** no way to interrupt sooner was found in rr 5.9.0; re-probe newer rr.

## The replay console check cannot see everything a command runs

- **Where:** `internal/debug/replay_resolve.go`.
- **What was done:** before the check, GDB is asked what an alias stands for and what user-defined commands hold. Sourced GDB scripts are read, and `eval` is formatted with `printf`.
- **Ceiling:** not seen: what Python or Guile runs; scripts GDB finds only on its search path; `interpreter-exec mi`; calls nested deeper than 8; aliases a script defines and then uses; an `eval` GDB cannot format (on GDB 12, string arguments without a program). Whether the replay is at its end is read once, so a user-defined command or script that starts earlier and steps past the end can end the session.
- **Upgrade path:** none known for Python. For the rest, check again at each stop, and follow GDB's search path.

## Some GDB console commands can still take the engine's input

- **Where:** `readsLines` and `EvalConsole` in `internal/debug/gdb_mi.go`.
- **What was done:** commands that make GDB read further lines are refused by their text.
- **Ceiling:** the session has to be restarted after one that is not recognized: a user-defined alias of such a command, an `eval` that builds it from its `%` values, and `frame apply` with a flag that takes a separate value (`frame apply all -past-main off -- if 1`). `interpreter-exec mi` around a console command was not tried. Programs that read GDB's input break the session too: a bare `shell` or `!`, `shell cat`, and Python reading `sys.stdin`.
- **Upgrade path:** resolve aliases through GDB as the replay resolver does, teach `reApplyPrefix` the flag values, and give GDB's child processes their own input.

## A restarted replay can miss a changed input

- **Where:** `stampIncbins` and `stampFile` in `internal/app/replay.go`.
- **What was done:** the files `incbin` lines name are compared by size, modification time and a hash of their contents, up to 256 MiB in total. Every restart records again when they are larger, when one cannot be read or is not a regular file, when a name cannot be read from the line, or when an include is by absolute path.
- **Ceiling:** a directive whose keyword is itself built by a macro goes unnoticed. So does a file that is changed only while the build reads it and then put back with its old time.
- **Upgrade path:** take the list of files read from the assembler.

## Some replay crashes have no fault address

- **Where:** `faultAddress` in `internal/debug/replay.go`.
- **What was done:** `$_siginfo` cannot be used under rr, so the address comes from the one memory access of the instruction that the memory maps say would fault.
- **Ceiling:** none is given for VEX/EVEX instructions, two bad operands, far transfers, `enter` or `SIGBUS`.
- **Upgrade path:** decode VEX operands, which needs a table of operand sizes, alignment and writes that x86asm does not have.

## rr before 5.7 is unverified

- **Where:** `scripts/rr-test.sh`.
- **What was done:** `make rr-test` runs the replay tests with rr 5.7.0 and GDB 15, 5.9.0 and 16, 5.9.0 and 17, and 5.10.0 and 18, each pair from one distribution's packages.
- **Ceiling:** rr 5.5.0 with GDB 12 (Ubuntu 22.04) and rr 5.6.0 with GDB 13 (Debian bookworm) are untested: they do not know the AMD Zen 4 processor of the development machine. rr 5.7.0 is tested only without its syscall buffer (`rr record -n`), because with it rr needs `kernel.perf_event_paranoid` at 1 or lower.
- **Upgrade path:** on a machine with an older processor and `kernel.perf_event_paranoid=1`, add the two rows and drop the `-n` wrapper.

## GDB 12 and 13 cannot write extended registers on some processors

- **Where:** `xstateUnwritable` in `internal/debug/gdb_mi_linux_test.go`.
- **What was found:** on GitHub's runners, GDB 12.1 and 13.1 answer `Couldn't write extended state status: Bad address` when they set an SSE or AVX register or call a function of the program. GDB 14 to 18 do both there, and all seven do on the AMD Zen 4 development machine.
- **What was done:** `TestGDBEngineSIMDReadAndEdit` and `TestGDBCheckExprCallsNoFunction` end early on that answer from a GDB older than 14, so that the GDB matrix can run on those runners.
- **Ceiling:** on such a machine with GDB 12 or 13, editing a SIMD lane and evaluating an expression that calls a function fail with GDB's message, and no test covers them there.
- **Upgrade path:** when the engine sees that message, say that GDB 14 or newer is needed.

## Annotations share GDB's breakpoints

- **Where:** `internal/app/annotations.go`; `syncBreakpoints` and `applyPending` in `internal/app/breakpoints.go`.
- **What was done:** `ASSERT` and `LOG` comments are ordinary GDB breakpoints, sent right after the launch. A replay refuses changes while its program runs (a libc replay is still running to `main` then), so they are sent again at the next stop, and every resume from the IDE waits for that. GDB names one breakpoint per stop; the other `ASSERT`s there are found by the addresses GDB bound them to (`Snapshot.BreakpointsHere`). At the first stop, where GDB hits nothing, the annotations are sent before it is published and `Engine.BreakpointsAt` gives the `ASSERT`s to check. `LOG`s also go in with the launch. In a libc build GDB prints one at `main`; otherwise GDB prints nothing on the first instruction, so `printFirstLogs` formats it.
- **Ceiling:** A `LOG` that GDB refuses is reported twice, by the launch warning and by the `[annotation]` line. A watchpoint hit on the instruction just before an `ASSERT` or user breakpoint is one stop, which may not print the old and new values. A resume typed in the GDB console does not wait for annotations or breakpoints still to be sent. An address breakpoint on an address never disassembled cannot be checked while a replay runs, so it is rolled back with a logged message instead of being sent again.
- **Upgrade path:** drop the launch warning for annotation breakpoints.

## Some included files are not scanned for annotations

- **Where:** `internal/app/annotations.go` (`includedSources`).
- **What was done:** the files the built file includes are looked up and read on disk, in the folders a build searches, absolute paths included. Include names that cannot be read, unreadable files and text past 16 MiB are named in the Console.
- **Ceiling:** a file named by a macro or with a `\` escape is reported, not scanned. Includes in a false conditional block are scanned. Files are read just after the build, so one saved in between is read in its new state.
- **Upgrade path:** take the list of files from the program's line table.

## Format Document keeps parts of joined lines as written

- **Where:** `internal/lang/format.go` (`FormatSource`, `formatter.line`), `internal/lang/outline.go` (`codeScanner`).
- **What was done:** the source features read a statement that goes on after a block comment with a line end in it, or after a NASM `\`, as one, and name the line each word is on. Format Document formats such statements line by line, keeping comments and the `\` in place.
- **Ceiling:** later lines of a joined statement keep their leading space and get only comma and comment spacing. A comment that goes on in the next line is not aligned. Lines that start in a string or a continued line comment, end in an open GAS string, or end in `\` and spaces are kept as written. A GAS or Clang `"..."` that spans lines is read whole only by Format Document and by the include expansion of a Clang build, so that a string being typed does not swallow the source below it.
- **Upgrade path:** none planned.

## Run Through This Line re-runs the program

- **Where:** `internal/app/through.go` (`RunThroughLine`, `advanceThroughLocked`).
- **What was done (Milestone 13, Task 1):** every press rebuilds and relaunches the program, runs to the instruction at or below the caret, and steps over it once.
- **Ceiling:** side effects repeat on every press (for example, `write` prints again). A press took about 90 ms on a small GAS program, of which the build was 3 ms.
- **Upgrade path:** none planned. Injecting the assembled bytes into a live session would need relocations, symbols, line tables and breakpoints patched in the running process, and the line would run on the state earlier presses left.

## Beginner lint does not follow everything

- **Where:** `internal/lang/beginner.go` (`BeginnerMistakes`), `internal/lang/beginner_flow.go`, `internal/lang/beginner_load.go`.
- **What was done:** flags text sections whose last instruction is not an unconditional transfer, reads of `rcx`/`r11` after `syscall` before they are overwritten, `int 0x80` in 64-bit code, and loads that read more than the single data item at a label. The second follows a graph of the file: jumps to labels, both ways of conditional jumps, and code past labels when the system call is known to return.
- **Ceilings:**
  - It does not follow calls, indirect jumps, macros, includes, conditional or repeat blocks, or section changes. Where paths join it stops at the next conditional jump, so a loop that tests its exit at the top and then reads `rcx` is missed. Past a label it is silent when the system call number is not a constant set in the same block.
  - `int 0x80` is also reported in code that only `extra_asm_flags` makes 32-bit, and missed when the number is a constant defined with `=`.
  - Wide loads are checked for the `mov` family into general registers only, and only for labels of the same file that are not NASM local labels. Two neighbouring items that are read together on purpose are reported.
- **Upgrade path:** expand macros and includes first; tell correlated branches apart to keep tracking after a join. For wide loads, take the operand size of other instructions from the ISA table.

## The Clang constant warning is a heuristic

- **Where:** `internal/lang/clang.go` (`ClangMemoryConstants`), `internal/lang/clang_macro.go`.
- **What was done (Milestone 16):** a Clang build warns where an Intel-syntax operand uses a constant computed from positions (`len = . - msg`) that Clang reads as an address, or whose minus sign or scale it drops inside `[...]`.
- **Ceiling:** it appears on build, not while typing. It ignores `.if` conditions, reads a macro that uses itself once and at most 50,000 statements from macros, does not fill in the values of `.irp` and `.irpc` or follow `.altmacro`, skips an operand with a name that needs its double quotes (`"my len"`), and does not see files outside the workspace or found only through `include_paths` or `-I`.
- **Upgrade path:** drop the warning if Clang starts treating these constants as numbers (23.1.5 does not). Comparing the assembled operand with the source would still need this scan to tell a constant from an address, and loses the place inside macros.

## Lesson step and objective IDs are progress keys

- **Where:** `internal/tutorial/progress.go` (`LessonProgress.Passed`, `LessonProgress.Predictions`), `internal/app/tutorial_actions.go`.
- **What was done (Milestone 13):** saved progress keys entries by `<pack>/<lesson>/<syntax>` and `<stepID>/<objectiveID>`.
- **Ceiling:** renaming a step or objective ID in a future release orphans that objective's saved progress.
- **Upgrade path:** add a progress schema migration table when a shipped lesson ID must change.

## Lesson sentences true of one assembler are not detected

- **Where:** pages and `lesson.json` texts under `internal/tutorial/builtin/`; `TestNASMLessonsQuoteNASM`, `TestLessonExamplesAssemble`.
- **What was done:** tests reject GAS forms in NASM text and assemble every code example in both syntaxes.
- **Ceiling:** a plain sentence that describes one assembler's behavior without quoting its syntax (the wording of an error, a count of lines) reaches the other assembler's learners unless the editor adds a marker.
- **Upgrade path:** none known that is cheap. Flagging unmarked text with "assembler", "directive", "syntax" or "report" was tried on 2,431 texts: all 34 hits were true of both assemblers, and only 14 of the 44 page paragraphs with markers contain one of the words. Compare the two dumps of `TestDumpLessonText` when editing a lesson.

## The objdump parser analyzes only x86

- **Where:** `internal/toolchain/disasm.go` (`parseInsn`, `cutComment`, `relocSymbol`).
- **What was done:** the comment marker follows the machine, and up to two relocations are read per instruction. Files for other architectures are listed by a multi-architecture objdump. The `;` marker of older ARM output was not checked against real output.
- **Ceiling:** other architectures have no branch targets. The addend is cut from their relocation symbols, and i386 keeps it in the instruction bytes, so following one lands on the start of the symbol or section. Following an instruction with two relocations goes to the first, and `--disasm` JSON has only that one. A byte search matches the hex as printed, which groups little-endian words on some architectures.
- **Upgrade path:** a branch table per `elf.Machine`, and the addend rules of each.

## ELF metadata reads only the common unwind and object layouts

- **Where:** `internal/toolchain/elfinfo.go` (`ehFrameFuncs`, `objectFuncs`), `isStart` in `internal/toolchain/cfg.go`.
- **What was done:** `.eh_frame` is read with every fixed-size absolute or PC-relative pointer encoding, and in x86-64 object files through `.rela.eh_frame`, with each range kept by section header.
- **Ceiling:** a file with LEB128, indirect or other relative pointers, or with 64-bit records, lists no functions from `.eh_frame`; none was found in `/usr/bin` and `/usr/lib`. i386 object files are not read, nor object files whose pointers are not 4-byte PC-relative ones with `R_X86_64_PC32`; there, only sized function symbols bound functions. In an object file these ranges bound a function but do not mark a place as the start of one.
- **Upgrade path:** read `.rel.eh_frame` and the other relocation types, and have `isStart` accept the start of a `FuncRange`.

## The static disassembly is a linear sweep

- **Where:** `internal/toolchain/disasm.go`, `internal/app/analysis.go`.
- **What was done (Milestone 14):** `objdump -d` decodes each code section from start to end. A window that starts at a typed address is only marked `unverified alignment`.
- **Ceiling:** data in code is shown as instructions and can put the following ones out of step, and code reached by jumping into the middle of an instruction is not shown. Measured on 5,248 system files, 8 of 2.7 million functions started out of step, in hand-written assembly with text in its code or in files not looked into. `objdump` starts afresh at every symbol; in a stripped program 0 to 3 instructions were lost after a string.
- **Upgrade path:** follow jumps from the entry point and symbols (recursive descent) and show the rest as data. Not worth it at that rate.

## The static disassembly is read one capped window at a time

- **Where:** `internal/app/analysis.go`.
- **What was done:** `objdump` output is cut at 32 MiB; going elsewhere runs it again from a new start, and two windows are cached. **Continue from** and **Show earlier code** load the neighboring parts, and a window that missed its destination is not cached.
- **Ceiling:** the parts are not one scrolling list, and a third window reruns `objdump` (0.6 to 0.8 s; a cached window holds about 110 MiB). In an object file a window covers one section, so neither button reaches another section; a symbol in it does. In a stripped file an earlier part usually starts at an unverified address, so it takes no breakpoints.
- **Upgrade path:** keep an address index of the whole file and decode pages on demand.

## Some paths still tell sections of one name apart only by name

- **Where:** `FollowInsn` in `internal/app/analysis.go`; `isAnchor` and the `-j` windows in `internal/toolchain/disasm.go`; `symbolsAt`, `isStart`, `after` and `relocated` in `internal/toolchain/cfg.go`.
- **What was done:** navigation, history, symbols and `FuncRange` identify a section by its header index.
- **Ceiling:** a relocation against a section symbol, which `as` writes for a local label in another section, names only the section, so following it is refused when several share the name. A window is requested by name: if an earlier section of that name fills the output cap, the later one is out of reach, and `--disasm --symbol` lists nothing. A symbol in the other section can mark a window's alignment as verified. Graphs can mix the sections up.
- **Upgrade path:** carry the relocation's target header in `Insn`, and match by `Disassembly.Header` in `cfg.go`.

## Control-flow graphs read only some switch tables

- **Where:** `internal/toolchain/cfg_switch.go`, `internal/toolchain/cfg_reloc.go`.
- **What was done:** values are followed back along the only way to an indirect jump. A table is read when a compare and an unsigned jump bound its index, also through memory, copies and a table address set before a loop. In an x86-64 object file the table's address and entries are taken from the relocations.
- **Ceiling:** not read: 32-bit object files, 32-bit position-independent code, a function without a known extent (hand-written code without `.size`), a `.cold` case in a stripped file, a table address kept on the stack, and an index bounded only by a mask or its type. The last is on purpose: with an unreachable default, gcc and clang make the table shorter than the mask allows, and reading on gave wrong edges. A 32-bit check is trusted to mean the upper half of the index is clear, as compilers ensure. In an object file a `.cold` case gets no edge, as that part is in another section: the block's last line names it. There the table stays unread when a partial link left several functions with that `.cold` name, or when every case is in it. A graph with such a case does not carry `eax` between blocks, so it can miss a correct `exits the program`. A direct jump into a `.cold` part of an object file has no such guard: a listing of one section does not show that code jumping back, so `eax` can be carried past the place it returns to and give a wrong `exits the program`. A graph with hundreds of cases is very wide, and a block with more cases than columns has edges that share a column.
- **Upgrade path:** take the extent of hand-written functions from the next function start. For object files, list the `.cold` section with its function, which would allow the edges and keep `eax`.

## The control-flow graph layout is basic

- **Where:** `internal/toolchain/cfg_layout.go`.
- **What was done:** eight ordering sweeps of which the one with the fewest crossings is kept, centered layers, one port per outgoing edge and one rows-and-lanes pass, with no graph library.
- **Ceiling:** long edges bend more than they must; vertical segments of different edges can coincide; all lanes are right of the widest layer, far from narrow ones; a graph with many edges in one gap grows tall. Below 100% zoom the title can cover the selected line, and the `via indirect jump` marks of narrow side-by-side blocks overlap.
- **Upgrade path:** coordinates that straighten long edges (Brandes and Köpf). More sweeps do not pay: fifty leave 3% fewer crossings than eight.

## Exit detection gives up on whole graphs

- **Where:** `eaxValue`, `onlyReadsEAX`, `takenByImmediate`, `otherWays` and `relocated` in `internal/toolchain/cfg.go`.
- **What was done:** the constant in `eax` is joined across edges, and kept by the instructions `onlyReadsEAX` lists. A block is split where the listing shows another way in: a jump from outside the graph, or an address taken by a `lea`, an immediate or a relocation.
- **Ceiling:** one unresolved indirect jump (a tail call through a register is one), a partial graph or a root that is no function start keeps the constant inside each block. So does an object file whose relocated destination is not in the listing, or a 32-bit object with a relocated call or jump naming the section or a plain label. An address held only in data (jump or pointer tables) is not seen, so a number can still be carried past it and an exit shown wrongly. Neither is one taken in a 32-bit object file or in 32-bit position-independent code, one held as an immediate in another file, or a reference from code that is not listed. `imul` and instructions not listed drop the constant even when they only read it. `endbr64` drops it on purpose: an indirect jump may land there with another value.
- **Upgrade path:** read data relocations and pointer tables into code, and add to `onlyReadsEAX` what real programs need.

## `main` is not inferred for every C program

- **Where:** `InferredMain` in `internal/toolchain/cfg.go`.
- **What was done:** `main` is read from the argument the startup code passes to `__libc_start_main`, from the GOT in a 32-bit PIE, and from `_start_c` for musl on x86-64. In a stripped static program, where that function has no name, the startup code is recognized by what it does.
- **Ceiling:** glibc on x86 and musl on x86-64 only. A musl static PIE, which is what plain `gcc -static` builds on current Alpine, relocates itself in `_start_c` and has no `main`. Neither does 32-bit musl, which was not tested.
- **Upgrade path:** follow musl's static-PIE `_start_c` to its last call, and read the 32-bit startup code.

## Symbol names stop at 64 MiB per table

- **Where:** `namesMax` and `headersMax` in `internal/elfsafe/elfsafe.go`.
- **What was done:** `debug/elf` copies each symbol's name, so a symbol table is ignored whole if it, its string table or its names add up to more. A file is refused if its section names do, or if it has more than 2^20 section or program headers.
- **Ceiling:** a real binary past it shows as stripped. The largest string table in `/usr/bin` and `/usr/lib` of a desktop system is 12 MB.
- **Upgrade path:** read the tables without copying every name.

## One trace, first 10,000 rows

- **Where:** `internal/app/trace.go` (`TraceState`, `MaxTraceRows`).
- **What was done (Milestone 15):** one source line can be traced at a time, with an optional condition. Its rows are held in memory, and the trace removes itself at 10,000.
- **Ceilings:** two lines cannot be compared side by side. A pass whose condition cannot be read adds a row.
- **Upgrade path:** a list of traces keyed by `TraceID`.

## The start of an rr recording is guarded by a breakpoint

- **Where:** `internal/debug/replay.go` (`guardStart`, `readStartState`), `internal/debug/record_gdb.go` (`isReverseExec`).
- **What was found (Milestone 15):** rr 5.9 and 5.10 can abort (`replay_step_to_mark`: "Current mark … is already after target") when told to continue backward from the first instruction of a recording. GDB does that by itself after a breakpoint on the second instruction that does not stop the program: a `LOG`, or a breakpoint with a Skip count. Checked again with rr 5.10.0: it still does.
- **What was done:** `←Next`, `←Cont` and the reverse commands typed in the GDB console, also behind `with`, set a GDB breakpoint on the first instruction, which holds only while every general register and the flags have their starting values.
- **Ceilings:** a program that jumps back to its entry point with all of those unchanged stops there on the way back, and the Console says it reached the start; going backward again continues. Aliases and `eval` are guarded like the command they stand for, and a user-defined command, script or pipe that runs backward is refused. Python, and a script that is not read, are not guarded, and their traces add rows. Under `record full`, GDB 18.1 can stop one instruction after the start when it had already reached the start once and `record goto` then moved it.
- **Upgrade path:** drop the guard once rr refuses to go back past the start without aborting.

## Some steps over `pushfq` and `popfq` leave the trap flag set

- **Where:** `runPastFlagInsn` and `pastFlagInsn` in `internal/debug/trap_flag.go`; `typedStep` in `internal/debug/counted_step.go`.
- **What was done:** Step, Next and Continue run a `pushf`, `popf` or `iretq` to a temporary breakpoint, because single-stepping one leaves the CPU's trap flag in the program. Clearing the flag afterwards does not last: after a stepped `popf` it comes back with the next step. Step Out from one runs to a temporary breakpoint at the return address. A counted `stepi N` or `nexti N` typed in the GDB console runs in the engine, in batches that stop short of these instructions.
- **Ceilings:** GDB still steps these instructions by itself while Rec is on; for a typed step behind `with` or whose count assigns something (`stepi $i++`); for a log, trace, skip count or false condition on a `pushfq` during `Continue`; and in a signal handler entered partway through a batch. `Continue` then stops with `SIGTRAP` after every instruction until `set $eflags = $eflags & ~0x100` is typed in the GDB console. A stepped `syscall` also shows the flag in `r11` (`0x302`). A counted step asks GDB once for each basic block, and `nexti` once more for each call: `stepi 100000` took 6.0 s in a loop of two instructions, where GDB alone took 2.6 s.
- **Upgrade path:** put a breakpoint that repairs the pushed value behind each `pushfq` that has a log or a skip count. It does not help when a `popfq` follows directly, because GDB steps that one too.

## Some typed `nexti` commands can still run on

- **Where:** `typedStep` and `nextMI` in `internal/debug/counted_step.go`.
- **What was done:** GDB takes an instruction that leaves a code address on top of the stack, such as a `push` before a `ret` used as a jump, for a call, and `nexti` runs on. The engine sends `nexti` only for a `call`, going back too, and runs a repeated string instruction to the next address.
- **Ceilings:** GDB still gets the command as typed for `nexti N` while Rec is on, after `with … --`, for a count that assigns, and for `reverse-nexti` and `rni`. **←Next** goes back one repetition of a `rep` instruction. A `rep` that runs for more than 5 seconds ends in a breakpoint stop instead of a finished step.
- **Upgrade path:** run a counted step under Rec in the engine, stopping short of the instructions GDB cannot record; send a typed `reverse-nexti` the way of the button.

## The editor component comes from a fork

- **Where:** `go.mod` (`replace github.com/oligo/gvcode => github.com/arthurdm10/gvcode`), `internal/ui/panels/editor.go` (`rewriteText`, `restoreCaret`).
- **What was done (Clang backend review):** gvcode v0.8.2 gave a redo the cursor saved before the operation, so redoing a deletion selected the text that took its place and the next key replaced it. The fork is v0.8.2 with that fix, code folding (`textview/fold.go`, `internal/layout/fold.go`), speedups for large files (`RemoveMarker`, `matchingBracketsWithin`, `findAll`, `RemoveBySource`, `decorationsMoved`), decoration backgrounds painted under the text, a gutter laid out from the text of the same frame, typed closing quotes that move over the one it added, and the options `WithOccurrenceHighlights`, `WithCaretBlink` and `WithRawQuotes`. Apart from it, `rewriteText` never hands the editor a lone insertion or deletion, because the editor merges a lone insertion into earlier typing and does not select it on undo.
- **Ceiling:** new gvcode releases do not arrive with `go get -u`: the fork has to be rebased onto them and the `replace` line given its new commit.
- **Upgrade path:** send them upstream, and drop the `replace` line once a release has them.

## Rec ends at instructions GDB cannot record

- **Where:** `internal/debug/record.go` (`recordRefuses`, `vexRecorded`), `internal/debug/record_gdb.go` (`stopRecordingBeforeUnrecordable`, `recoverSilentRefusal`, `publishRecordStop`).
- **What was done:** Rec uses GDB's `record full`, which refuses some instructions. Before each forward command the engine checks the next instruction and ends the recording first if GDB would refuse it, because GDB often cannot resume after its own refusal. A refusal in the middle of a run is reported with GDB's reason, including those GDB sends no stop for.
- **Ceilings:**
  - The opcodes GDB records are copied from its source for GDB 16, 17 and 18. Newer versions use the list of GDB 18, so an instruction they learn to record still ends the recording.
  - The session must still be restarted after a refusal when:
    - GDB was resuming by itself (off a breakpoint, or in `Next` over a call) and the instruction is a VEX one on GDB 16 or later;
    - the instruction has a breakpoint on it and the engine did not foresee the refusal, as with a write to an invalid address, `int 0x80`, `aesenc` or `movbe`;
    - the breakpoint on the instruction, or on the `syscall` that ends the program, has a false condition, or is a logpoint or a trace;
    - the resume was typed in the GDB console.
  - When that happens at the exit `syscall`, the Console first says to turn Rec off and Continue, and then asks for the restart. Only the second line is right.
- **Upgrade path:** a GDB whose `i386_record_vex` no longer marks the thread as running after a refusal.

## Very short inspector columns cut a register row

- **Where:** `internal/ui/panels/inspector.go` (`fitShortRegisters`, `fitInspectorSplit`, `revealChanged`, `lowerHasFocus`).
- **What was done:** where a row with its previous value does not fit, the registers show one value column with narrower sides, which holds a 64-bit value on one line at 200%. If that is still too tall, the divider gives the room to the half with the focus until the user drags it. A stop scrolls to the first changed register other than RIP, unless a changed row is already whole or the list is in use. Arrow and page keys move through taller rows in parts.
- **Ceiling:** at 1280×800 and 250% a changed row does not fit whole, the two halves take turns by focus, and the memory list is a sliver under its controls. At 225%, and at 860×540 and 150%, a changed row may be cut too. While a value or an edit button has the keyboard focus, a stop does not scroll. With BIN shown in a short window, the columns can change between one and all as banners come and go. Dragging a scrollbar or a selection in the half that is just gaining the focus was not tested. The widgets of each half are listed by hand in `lowerHasFocus`.
- **Upgrade path:** scroll the whole inspector as one column, or let the memory controls scroll away with the memory rows.

## Renaming can still replace a file in two cases

- **Where:** `internal/workspace/rename.go` (`renameNoReplace`, `renameByLink`) and `rename_*.go`; `RenameFile` in `internal/app/workspace_actions.go`.
- **What was done:** Linux, macOS and Windows rename with a call that refuses to replace. Where the system, the file system or a sandbox does not offer it, a file is renamed through a hard link, which refuses too. **Rename File…** replaces only a file that was there when its dialog closed. The macOS and Windows calls are compiled and vetted but have never been run.
- **Ceiling:** without that call, a folder or a symlink, and a file where hard links do not work either, are checked and then renamed with `os.Rename`, so a file created in between can be replaced. The file dialog does not say whether it asked, so a file created between its question and the check right after it closes counts as agreed to.
- **Upgrade path:** run the workspace tests on macOS and Windows; a file dialog of our own that returns whether the user agreed to replace.

## A move does not follow every include line

- **Where:** `internal/lang/relocate.go` (`RelocateIncludes`), `internal/app/include_moves.go`.
- **What was done:** every assembly source under the folder and the open tabs is read, and lines are rewritten where one path serves every main source. The Console names the others, including absolute paths to a moved file and names that cannot be read from the line.
- **Ceiling:** at most 64 MiB of source and 200,000 files and folders are read. Absolute and unreadable names are only reported, the latter after every move and the first ten one by one. A source reached only through an absolute or macro-built include counts as a main one, so its lines may be judged from the wrong folder, and a stray `.inc` file can cause a report. Included files without an assembly extension are not read. The bundled `io64` files are not known to the search, so a file of the same name in a `-I` folder is taken for the one the build uses. A key typed in the very frame the lines are changed in can put the old line back.
- **Upgrade path:** take the include graph from the assembler.

## VS Code themes are only looked for in the usual folders

- **Where:** `internal/config/vscode_paths.go` (`DefaultVSCodeEditors`).
- **What was done:** a fixed list covers the user extensions of VS Code, VS Code OSS, VSCodium and Cursor on Linux, macOS and Windows, and the built-in themes of the usual Linux packages, the Snaps, and VS Code on macOS. The macOS, Windows, Snap and VSCodium paths come from documentation and source, not from a real install.
- **Ceiling:** portable and custom `--extensions-dir` installs and other forks are not found. Built-in themes are not found on Windows, in a Flatpak, or on macOS for editors other than VS Code. A theme in use in a Flatpak is not marked as such. VS Code OSS and VSCodium share an extension folder, so with VSCodium its themes name both. Any theme can still be opened from a file.
- **Upgrade path:** add entries to `DefaultVSCodeEditors`; a Flatpak needs a second settings path per editor.

## Frame timings are gated only on demand

- **Where:** `internal/ui/panels/shell_bench_test.go` (`frameScenarios`, `TestShellFrameAllocs`), `make perf`, `scripts/bench-compare.sh`.
- **What was done:** `make ci` checks the allocations of a frame in the states of `frameScenarios` against a budget, and that a settled shell asks for no frame. `make bench-compare` times the frames of the merge base with `main` and of the working tree in turns, and fails on a significant slowdown of more than 10%.
- **Ceilings:** `make bench-compare` is not part of `make ci`: it takes about six minutes, and a loaded machine can hide a slowdown. A slowdown under 10% passes. The drawing step, which costs about five times the layout, is timed on demand by `make bench-window` and gates nothing; its numbers compare only at one window size. GPU execution time and frame pacing are not measured.
- **Upgrade path:** run `make bench-compare` on an idle, dedicated machine for every branch, with a lower `BENCH_THRESHOLD`.

## Large files are slow to edit

- **Where:** `internal/ui/panels` (`editortext.go`, `editor.go`, `hover.go`), `internal/lang/blocks.go` and the gvcode fork.
- **What was done:** the text is copied only when the buffer's bytes differ from the last copy. Highlighting, folds, syscall hints and completion's index each keep what they know of every line and read only the lines that an edit changed (`blockCache`), then combine the lines in one pass. Signature help and completion read from the caret's statement on. The gvcode fork lays out only the paragraphs that an edit changed and moves those after them, keeps the layout of unwrapped text when the width changes, makes the caret positions of a line when they are looked up, and gives the gutter only the lines on screen. It searches words on the whole text at once, looks for moved decorations only after an edit, and looks for the brackets around the caret at most 5,000 characters away. Only the uses on screen are outlined, painted over the editor instead of added as decorations. The outlines are off while the completion list is open, since it is painted as part of the editor.
- **Ceiling:** in a source of 50,000 lines a typed character takes 6–9 ms, and a new line 8 ms at the end and 14 ms near the start. What is left grows with the file: every token is handed to gvcode again (about 2.5 ms), the lines are combined again, and each read of the text compares all of it. Closing a block comment near the top makes all below it code again, which takes about 30 ms. The first letter typed in a file reads all of it for completion. Loading a file or switching tabs reads it line by line, about 3 ms slower than in one pass, and about 20 MB stays in use after leaving such a file until later edits elsewhere. A line of 20,000 characters takes about 9 ms per key, since a changed line is laid out whole. A caret move takes about 1 ms at 5,000 lines and 3–5 ms at 50,000. A bracket more than 5,000 characters from the caret is not highlighted.
- **Upgrade path:** have gvcode take only the changed tokens and report a text version.

## Claude Code and Codex answers arrive all at once

- **Where:** `internal/ai/cli.go`, `internal/app/explain.go`.
- **What was done (Milestone 11):** the command's whole answer is published when it exits. HTTP endpoints stream.
- **Ceilings:** the dialog shows only "Waiting" until the command finishes, and a request that times out shows nothing of what was generated.
- **Upgrade path:** read each command's streaming output format into `ExplainState`.

## Explain reads endpoint replies by rules of thumb

- **Where:** `httpChat`, `httpCutOff` and `httpText` in `internal/ai/client.go`.
- **What was done:** a request refused with 400, 422 or 501 is sent once more without `"stream"`. The finish reasons `length` and `content_filter` mark an answer as cut off. Of a content list, the `text` parts are kept.
- **Ceilings:** a server that refuses streaming with another status cannot be used, and every 400 is sent twice. A server with its own word for a cut answer shows it as whole. These shapes were not tested against real servers.
- **Upgrade path:** add a setting that turns streaming off if such a server turns up, and give `httpCutOff` the reasons it sends.

## The mnemonic cross-check is a heuristic

- **Where:** `internal/ai/check.go`.
- **What was done (Milestone 11):** words in instruction position inside backticks or fenced blocks are looked up with the editor's classifier.
- **Ceilings:** it sees no other text, checks the instruction word and not its operands, accepts an AT&T spelling inside an Intel explanation, lists at most 8 words, and can flag an ordinary word such as `stdout` that is absent from the selection.
- **Upgrade path:** parse whole statements with the dialect's forms from `ISAEntry`.

## Explain has no answer cache

- **Where:** `internal/app/explain.go`.
- **What was done (Milestone 11):** every Send makes a new request.
- **Ceilings:** asking twice sends twice, and costs twice on a paid service.
- **Upgrade path:** key a cache on a hash of the endpoint or CLI, the model and the prompt.

## AI CLIs are contained only by their own options

- **Where:** `internal/ai/cli.go`.
- **What was done (Milestone 11):** Claude Code and Codex run in an empty temporary directory with their tightest options. Agy is not offered: in a test on 2026-12-28 (agy 1.6.4) it read and created files without asking.
- **Ceilings:** Codex can read files outside its directory, a CLI update can change what a flag does (tested with Claude Code 2.1.358 and codex-cli 0.180.0), and there is no model choice.
- **Upgrade path:** an OS sandbox such as Landlock or `bwrap`, and an `ai.cli_model` key.

## The API key stays readable in the IDE's starting environment

- **Where:** `takeAIPolicy` in `cmd/ayra-ide/main.go`.
- **What was done (Milestone 11):** the IDE reads `AYRA_AI_API_KEY` once and unsets it, so no program it starts inherits it.
- **Ceilings:** on Linux, unsetting a variable does not change `/proc/<pid>/environ`, which a program of the same user can probably read. That includes the program being debugged.
- **Upgrade path:** read the key from the desktop's secret service or a file only the user can read.

## Stack frames are worked out from the code

- **Where:** `internal/debug/stack_effect.go`, `internal/debug/frames.go` and `internal/debug/frames_gdb.go`; shown by `internal/ui/panels/stack_view.go`.
- **What was done:** at each stop the engine follows the code of the functions near `rip` and checks the result against the stack, instead of using CFI, which NASM and most hand-written GAS programs do not have. When the stop has two explanations it shows no frames.
- **Ceilings:**
  - No frames, with a reason: code without symbols, libc, stripped programs, a case block of a jump table, `_start` after `and rsp, -16` when `rbp` does not hold the old `rsp`, and a stop that two explanations fit. One such stop is a label shared by two functions when an aligned `_start` ends with a call to an exit helper.
  - A function reached through a pointer is named only if the file holds its address and no other candidate fits. A jump-table label whose address is taken can be named instead of it.
  - An exit system call whose number is not a visible constant is walked past, into the next function.
  - A return address left over from an earlier call can win when the function really running is reached only through an indirect jump that is not followed, or when unwinding ends before it gets to that function.
  - After `and rsp, -n`, a store based on `rsp` is not tracked, so an overwritten push can keep its label. `mov [rsp], reg` over `argc` without a pop keeps the `argc` label.
  - The initial `rsp` is recorded once, so after `run` or `starti` in the GDB console `_start` may not be recognized.
- **Upgrade path:** use CFI where a program has it, and follow jump tables as the control-flow graph does.

## Stack damage is found by comparing two stops

- **Where:** `fit`, `rememberedFrame` and `labelSlots` in `internal/debug/frames.go`.
- **What was done:** the frames of the last stop are remembered. A return address that changed, and no longer fits a call of that function, is reported as overwritten.
- **Ceilings:**
  - Damage by the program or by the kernel shows only at the next stop, and not at all if it came before the first stop in the function.
  - A new value that follows an indirect call, or a call to the same function, is not reported. After a direct call to another function, damage is claimed only if that function has a symbol and could be fully analyzed.
  - `changed since the last stop` on a saved register can be a new call from the same place.
  - A function entered by `push` and `ret`, or by a jump further than 16 KiB, can be reported as overwritten if it was remembered.
  - A return address pushed by hand before a jump into shared code can keep a false `OVERWRITTEN` across stops without frames.
  - After stops without frames, `at the last stop` can mean an earlier stop, the last one that had frames.
- **Upgrade path:** Guard stops at the instruction that writes the slot, for the slots the user picks; see the next entry.

## Guard misses some writes to a stack slot

- **Where:** `internal/debug/guard.go`, `internal/debug/watchpoint.go`; the texts are in `GuardHitText` in `internal/app/watchpoints.go`.
- **What was done:** a guard is a GDB write watchpoint that stops only while `rsp` is below the slot. The instruction is named only if it can have written every byte that changed.
- **Ceilings, going forward:**
  - A write by the kernel does not stop the program. A full-width store after one shows an old value from before it.
  - A write while `rsp` equals the slot is missed, because it looks like the push of the next call.
  - No instruction is named in code without symbols, for AVX stores, or, with a breakpoint right after the store, when other writes could have gone unseen: a call or system call in the function, a helper that copies, or a function that returns without restoring `rsp`.
  - Switching to a stack at a higher address releases a guard whose function is still running.
- **Ceilings while recording:**
  - Running forward again through an existing `Rec` log, a breakpoint right after the write hides it.
  - Going backward, a store whose value cannot be worked out can be reported although it changed nothing.
  - With GDB 12 to 14, write watchpoints are software ones while `Rec` is on, because hardware ones never stop there. Recording is slower with one set.
  - GDB 18.1 reports `SIGTRAP` instead of a watchpoint at the very end of a `record full` log.
- **Upgrade path:** compare the guarded slots after each system call to catch kernel writes, and decode AVX stores.

## Stack labels use the code as it was first read

- **Where:** the `insns`, `effects` and `calls` caches of `frameMemory` in `internal/debug/frames_gdb.go`.
- **What was done:** the instructions, the stack effect of each function and the call before each return address are kept for the session, so that stepping inside a function decodes it once.
- **Ceilings:** self-modifying code, and code changed from the GDB console, keep labels that belong to the old code.
- **Upgrade path:** drop the caches when a write to executable memory is seen.

## Unwinding has fixed limits

- **Where:** the constants in `internal/debug/frames.go`, `internal/debug/stack_effect.go` and `internal/debug/frames_gdb.go`.
- **What was done:** one stop looks at no more than 16 frames, 64 slots, 32 candidates of each kind, 16 KiB either side of a function's entry and 4,096 instructions, and takes no more than 250 ms.
- **Ceilings:** deeper calls and larger functions are not labelled. In a large binary one stop can take about 150 ms longer (measured: 60 to 211 ms in a 31 MB Go program).
- **Upgrade path:** unwind in the background and show the frames when they are ready.

## Expressions other than breakpoint drafts can call functions

- **Where:** `forbiddenIn` in `internal/app/annotations.go`, `EvalAddress` in `internal/debug/gdb_mi.go`.
- **What was done:** assignments, `++` and `--` are refused by reading the text, which cannot tell a call from a cast or a GDB function such as `$_streq`. GDB is told to refuse calls (`CheckExpr`) only for a breakpoint draft while it is typed and for watched values. Memory view addresses are plain names, which cannot call.
- **Ceilings:** `ASSERT` and `LOG` comments, trace conditions and trace columns with `$` can call a function of the program each time they are evaluated, and so change it. With a GDB that lacks `may-call-functions`, a draft with a parenthesis or a string is not checked while it is typed.
- **Upgrade path:** for what GDB evaluates at a breakpoint the setting has to be off for the session, which also stops `call` in the GDB console.

## System call arguments are explained for common calls only

- **Where:** `syscallArgKinds` and `DescribeSyscall` in `internal/lang/syscall.go`, `syscallCall` in `internal/debug/syscall.go`, `internal/ui/panels/explain_values.go`.
- **What was done:** a stop on `syscall`, or at its entry, reads up to 64 bytes at each argument that is a mapped address. A table by call number says how each argument reads, and what it does not know stays hexadecimal.
- **Ceiling:** structures (`sockaddr`, `iovec`, `timespec`, `argv`) are not decoded, and neither is the third argument of `fcntl`, whose meaning depends on the command. Real-time signals have no name and show as hexadecimal. A buffer that a call fills is not shown after it returns. Calls through `int 0x80` are not explained. Text longer than 64 bytes is cut. The Console line of a caught call still shows raw values.
- **Upgrade path:** add kinds to the table. For structures, let a kind name the bytes it needs, and read those in a second step. For `fcntl`, let a kind depend on another argument, as the length of a buffer does. For filled buffers, keep the entry's arguments until the return.

## The register preview needs a wide inspector

- **Where:** `layoutRegPreview` in `internal/ui/panels/explain_values.go`.
- **What was done:** the preview takes only the room right of the value columns, so that no row changes its height and no value loses digits. The card on hover or focus shows everything.
- **Ceiling:** at 1280×800 with HEX and DEC shown there is no room for it. It starts after the heading of a hidden BIN column, which costs eight characters.
- **Upgrade path:** make it a column of its own that can be hidden like the others.

## Watched values are checked and read in two steps

- **Where:** `readValues` and `compileValue` in `internal/app/values.go`.
- **What was done:** a watched expression with `$` is first evaluated by `CheckExpr`, with calls off, and then by `EvalAddress`. The read is given up if the program has moved on in between.
- **Ceiling:** the two commands are not one step. If the program resumes and stops again just between them, an expression that calls a function only under some condition could call it. A GDB without `may-call-functions` refuses every entry with both `$` and a parenthesis. Past stops have no values, and array elements are always signed decimals.
- **Upgrade path:** have `CheckExpr` return the value it evaluated, so that one command does both. Keep the texts in the history entries to show past values.

## Two windows on one folder merge their breakpoints only when they save

- **Where:** `mergeFolderState` and `mergeIntoFile` in `internal/app/saved_breakpoints.go`, `internal/workspace/lock_linux.go`.
- **What was done:** a save reads the state file again and applies only this window's changes since it last read or wrote it, under a lock on the config directory on Linux.
- **Ceiling:** a window does not show the other's breakpoints or watched values until it opens the folder again. Its edits do not move them, so they are found by their text then and can land on another copy of it. There is no lock outside Linux, on a filesystem that cannot lock a directory, such as NFS, or after 100 ms of waiting, so two saves at the same moment can lose one window's changes. If both windows move one breakpoint differently, or change one watched value, both copies stay. A breakpoint removed in one window comes back if the other then moves or changes it, and a removal does not reach a line whose text the other has changed. Past the limit of 32 watched values, the other window's are dropped. An emptied state file stays and counts among the 200 remembered folders, so it can push out one that has breakpoints.
- **Upgrade path:** watch the state file and merge its changes into the open window. Give breakpoints an identity that survives a move. Remove empty state files first when there are too many.

## A saved breakpoint can return on another copy of its line

- **Where:** `writeBreakpoints` in `internal/app/saved_breakpoints.go`, `discardedBreakpointsLocked` in `internal/app/line_edits.go`.
- **What was done:** the save about a second after a change uses the editor's lines, also when its edits are not in the file. The last save before unsaved edits are discarded uses the lines of the saved text.
- **Ceiling:** if the IDE crashes or is killed with unsaved edits, the editor's lines stay in the state file, and one can match another line with the same text, such as a second `ret`.
- **Upgrade path:** while a tab has unsaved edits, also save each line as it is in the saved text.

## Toggle Comment opens the fold whose first line it comments out

- **Where:** `toggleComment` in `internal/ui/panels/toggle_comment.go`, `refreshFolds` in `internal/ui/panels/folds.go`.
- **What was done:** a fold without a region is dropped, and a commented-out label or macro starts none.
- **Ceiling:** uncommenting the line does not close the fold again.
- **Upgrade path:** remember the dropped folds with the rewrite, and close them when their region is back.

## Log messages and traces print nothing while CS has a base

- **Where:** `internal/debug/machine_step.go`.
- **What was done:** the engine recognizes such a breakpoint by its address, and the Console says once that nothing is printed.
- **Ceiling:** GDB compares offsets with linear addresses, so its `dprintf` and trace commands do not run in 16-bit code with a CS base. Counts and conditions work, because the engine evaluates them.
- **Upgrade path:** print the message and read the trace columns in the engine.

## The Binary view decodes 16 and 32-bit code as 64-bit

- **Where:** the static disassembly in `internal/toolchain`, which uses `objdump`.
- **What was done:** only the live disassembly of a machine follows the CPU mode.
- **Ceiling:** the listing of a boot sector is wrong from the first instruction whose length differs.
- **Upgrade path:** ELF files do not record the mode, so let the user choose it for a range.

## The Screen tab shows text mode at stops only

- **Where:** `readMachine` in `internal/debug`, `ScreenLines` in `internal/app/machine.go`.
- **What was done:** the 4000 bytes at `0xB8000` are read at every stop.
- **Ceiling:** no graphics modes, no colors, no other text pages, and nothing new while the machine runs.
- **Upgrade path:** QEMU's `screendump` over QMP gives the picture of any mode.

## A machine that ends at a breakpoint with a false condition is noticed late

- **Where:** `machineOff` in `internal/debug/machine.go`.
- **What was done:** QEMU does not tell GDB about a power-off or reset that coincides with a stop, so the engine asks over QMP after each stop.
- **Ceiling:** when the breakpoint is on the instruction that ends the machine and its condition is false, the session seems to run until Pause.
- **Upgrade path:** listen for the QMP `SHUTDOWN` event the whole time.

## GDB scripts in a machine session bypass the engine

- **Where:** `machineCommand` in `internal/debug/machine_step.go`.
- **What was done:** resuming commands typed in the GDB console go through the engine, which corrects what GDB gets wrong in 16-bit code.
- **Ceiling:** a resume inside `source` or `python` does not, and can miss a breakpoint while CS has a base.
- **Upgrade path:** a GDB Python stop handler, at the cost of needing GDB with Python.

## A change while a machine runs can hide one pass of a silent breakpoint

- **Where:** `runMachine` in `internal/debug/machine_step.go`.
- **What was done:** GDB goes past a logpoint, a trace, or a breakpoint with a false condition or an ignore count by itself. When the interrupt for a live change finds the machine there, GDB does not tell whether it has judged this pass. The engine assumes so, unless the CPU is halted.
- **Ceiling:** in a loop that reaches such a breakpoint thousands of times a second, each change can lose one log line, trace row or count. Breakpoints that stop the program are not affected.
- **Upgrade path:** judge silent breakpoints in the engine, as in code with a CS base, at the cost of slower loops.
