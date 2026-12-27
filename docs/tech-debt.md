# Technical Debt

Known shortcuts with a ceiling. Each entry says what was done, where it stops working, and the upgrade path. Remove an entry when it is paid off.

## Debugged programs start through a shell

- **Where:** `internal/debug/gdb_mi.go` (`launcherScript`, `writeLauncher`, `pinShell`, `-gdb-set startup-with-shell on`).
- **What was done (Milestones 3a and 14):** GDB composes the shell command that starts a program and does not quote every path or argument, so for each session the engine writes a `/bin/sh` script into a private temporary directory, with every word single-quoted, and gives it to GDB as `SHELL`. The script ignores GDB's command line. Anything that is not a program start (the console's `shell`, `pipe` and `make`) it hands to `/bin/sh`. The program's original `SHELL` is restored with `set environment` / `unset environment` before the entry command.
- **Ceilings:**
  - The host must have a POSIX `/bin/sh`.
  - The temporary directory (`$TMPDIR`, or `/tmp`) must allow execution: a `noexec` one stops every launch, including Debug Binary on a file that lives elsewhere.
  - The launcher directory stays behind if the IDE is killed during a session.
  - Arguments and redirections typed in the GDB console (`run a b`, `set args`, `starti <file`) are ignored, and so is a `file` command: `run` starts the program the session was opened with. So does a console `shell` command that itself begins with `exec `.
  - The program sees a slightly different environment from the one it would get without a shell: whatever `/bin/sh` exports at startup, plus GDB's `LINES`/`COLUMNS`.
  - A `SHELL` value with leading or trailing whitespace is restored trimmed, because GDB's `set environment` trims it.
  - A `SHELL` value that contains a control character is not restored, and the program sees the launcher's path.
- **Upgrade path:** on GDB 17 and later, which quote correctly with `startup-with-shell off`, skip the shell entirely. That needs a GDB version probe and a second launch path, avoided on purpose.

## A key pressed just before a tab switch is drawn goes to the new tab

- **Where:** `internal/ui/panels/shell.go` (`Layout`, `refreshState`).
- **What was done:** commands act on the tab whose text the editor holds (`loadedTabID`), so the text on screen is never built or saved as another file.
- **Ceiling:** a frame loads the active tab into the editor before it reads the queued keys. A key pressed after the last painted frame, when a debugger stop has just switched files, acts on the new file. A slow frame makes that time longer. Commands and typed text always go to the same tab.
- **Upgrade path:** read the queued editor and shortcut events before `refreshState` loads another tab.

## EOL history inlays are drawn as overlays

- **Where:** `internal/ui/panels/inlays.go` (`paintHistoryInlays`, `placeInlays`), `internal/ui/panels/coverage_gutter.go` (the cached visible paragraphs).
- **What was done (Milestone 8, Task 3):** gvcode v0.8.2 has no inlay or virtual-text decoration, so the register and flag delta after each stepped line (`← RAX=0x1 ZF=1`) is painted over the editor after `Editor.Layout`. Each inlay starts 16 dp right of the line's last character, found with `TextView.RuneCoords`, and is clipped to the text area.
- **Ceiling:** an inlay is skipped when fewer than 24 dp remain between the end of the line and the editor's right edge, so a long line shows no inlay. With more room than that but too little for the whole text, the inlay is cut with `…`, which can fall inside a value. The overlay reserves no layout space, so it never pushes text and cannot be selected or copied.
- **Upgrade path:** a native `InlayText` decoration in gvcode, or in the fork that `go.mod` points to.

## The editor is painted twice when the caret moves

- **Where:** `internal/ui/panels/editor.go` (`layoutEditorText`), `internal/ui/panels/hover.go` (`markOccurrences`).
- **What was done:** gvcode v0.8.2 paints the background of a decoration over the text, and fills each occurrence of the word at the caret or of the selected text that way, with no switch. A frame that moves the caret is laid out, those fills are removed by their source names, and it is laid out again; only the second is shown. The IDE outlines the occurrences instead.
- **Ceiling:** such a frame costs two editor layouts, and a gvcode release that renames the sources brings the fills back; `TestOccurrencesAreOutlined` fails then. The tint of a lesson's step line is also painted over its text.
- **Upgrade path:** backgrounds painted under the text, and a switch for gvcode's own highlights, in gvcode or in the fork that `go.mod` points to.

## Quotes are not closed automatically

- **Where:** `internal/ui/panels/shell.go` (`NewShell`).
- **What was done:** gvcode v0.8.2 adds a closing quote when you type an opening one, but takes the closing quote you type for another opening one, so `'a'` became `'a''`. Quote pairs are switched off; bracket pairs work and stay on.
- **Ceiling:** you type both quotes yourself.
- **Upgrade path:** a gvcode release that skips over the quote it added. Then remove `WithQuotePairs(nil)`; `TestTypedQuotesStayBalanced` shows whether it works.

## Steady caret is an overlay

- **Where:** `internal/ui/panels/editor.go` (`paintSteadyCaret`), `internal/ui/components/primitives.go` (`TextField`, `SteadyCaretRect`).
- **What was done (Milestone 6, Task 3):** neither gvcode nor Gio's `widget.Editor` can turn caret blinking off, because the blink runs on an unexported start time. With `accessibility.reduce_motion` on, a steady caret is painted on top of the blinking one.
- **Ceiling:** the code editor overlay draws the same rectangle gvcode draws, so it looks identical. Single-line fields draw a rectangle that spans from one text height above the baseline to 0.3 below it and is 2 dp wide, so the steady caret is slightly taller than Gio's. The blinking caret is still painted underneath.
- **Upgrade path:** a blink option in Gio, and one in gvcode or in the fork that `go.mod` points to.

## `Ctrl+Shift+=` does not zoom in

- **Where:** `internal/app/commands.go` (`CmdZoomIn`), `internal/app/keymaps.go` (`Binding`).
- **What was done (Milestone 6, Task 2):** zoom in is bound to `Ctrl+=` only. Gio reports `+` with Shift held, and a binding holds one chord, so `Ctrl+Shift+=` (the chord many keyboards print as `Ctrl++`) does nothing. A user can bind it in Settings instead of `Ctrl+=`, but not both.
- **Upgrade path:** allow a second chord per command in `Binding`, then bind `Ctrl+Shift+=` (reported as `Ctrl+Shift++`) to the same command.

## Rename Symbol leaves every changed file as an unsaved tab

- **Where:** `internal/app/refactor.go` (`RenameSymbol`), `internal/lang/rename.go` (`RenameEdits`).
- **What was done (Milestone 9a, Task 4):** a rename opens every affected file as an unsaved tab and writes nothing to disk. The index reads open tabs over cached disk text, so unsaved edits are renamed along with the saved text. Comments and strings are never rewritten.
- **Ceiling:** undo reverts a rename only in the tab the editor shows, and only until another tab is shown, because the one editor loads each tab's text afresh and drops the undo history. Reverting it everywhere means renaming back, or closing each tab without saving. A file changed outside the IDE aborts the rename with a "changed on disk" message instead of merging; the abort reloads the workspace files, so retrying the rename succeeds.
- **Upgrade path:** an undo history per tab, then a workspace-level edit transaction in `internal/app` with one undo entry per rename.

## Machine-code bytes cover the built file only

- **Where:** `internal/toolchain/listing.go` (`ParseListing`), `internal/app/listing.go`.
- **What was done (Milestone 9a, Task 6):** each build asks the assembler for a listing and maps the built file's lines to their bytes. Rows from included files are dropped, and the bytes are hidden while the tab's text differs from the built text.
- **Ceiling:** an included file shows no bytes, and an edit hides every byte until the next build. The NASM rows are read by fixed columns and the GAS rows by tab, as nasm 2.15.05, 2.16.01 and 3.02 and as 2.38, 2.40 and 2.47 write them (each tested); a different layout shows no bytes rather than wrong ones. Clang writes no listing, so its builds show no bytes. Its line table cannot stand in for one: data and alignment padding have no rows.
- **Upgrade path:** keep listings per included file, and shift unchanged lines' bytes across edits by diffing against the built text. Read a Clang listing if LLVM adds one.

## Clang includes are expanded as text

- **Where:** `internal/toolchain/include_expand.go` (`expandIncludes`), `internal/toolchain/gas_linux.go` (`expandForClang`).
- **What was done (Milestone 16):** Clang credits code from an `.include`d file to wrong lines of the including file, so a source with includes is written to one temporary file, with `# <line> "<file>"` markers naming the originals.
- **Ceilings:** an include inside a macro or repeat block, after a label, or on a line with another statement is left to Clang and keeps its wrong lines; so does one whose file ends inside an open comment, string, macro or repeat block, whose conditional blocks do not pair up, or whose path holds `"`, `\` or a newline. Expansion ignores `.ifndef` guards, so headers that include each other many times over can add more than 16 MiB; Clang then reads the original source, and the build warns that line numbers around includes can be wrong. An unguarded include cycle, which Clang reads forever without a message, ends only at the build timeout.
- **Upgrade path:** drop the expansion when Clang tracks included files itself.

## ABI checker only sees single-stepped calls

- **Where:** `internal/debug/shadow_stack.go`, `internal/debug/abi.go`.
- **What was done (Milestone 9a, Task 1):** the shadow call stack pushes a frame when a `call` is stepped and checks callee-saved registers and stack alignment when its `ret` is stepped.
- **Ceiling:** `Continue`, Continue until Syscall, Exit or Call, Run to Cursor, reverse execution, Set Next Instruction and GDB console commands that resume the program clear the shadow stack, so calls made during them are not checked, and the Console says so once.
- **Upgrade path:** temporary breakpoints on `call` and `ret` while running, so the stack survives `Continue`.

## Symbol sizes are estimated from address gaps

- **Where:** `internal/toolchain/sizereport.go`.
- **What was done (Milestone 9b, Task 5):** a symbol's size is the distance to the next symbol in its section.
- **Ceiling:** alignment padding is charged to the preceding symbol.
- **Upgrade path:** honor `st_size` when an assembler sets it reliably.

## Runs to the exit stop inside GDB at every system call

- **Where:** `internal/debug/syscall.go` (`ContinueUntilExit`, `catchExits`), used by `--until-exit` and `--dump`.
- **What was done (Milestone 9b):** GDB catches only the exit calls, but it still halts the program at each system call to look at its number.
- **Ceiling:** about 20 µs per call. A program that made 500,000 of them took 9.5 s, close to the 10 s default of `--headless` and past the 5 s default of `--grade`.
- **Upgrade path:** none known in GDB itself. A seccomp filter installed by the launcher script, which stops the program only for the exit calls, is untested.

## Replay parking can be missed or misplaced

- **Where:** `internal/debug/replay.go` (`noteReplayStop`).
- **What was done:** the engine parks a replay at its start (by the general registers and the flags) and at its end (GDB's `SIGKILL` stop).
- **Ceiling:** an interrupt takes effect only at rr's next recorded event. When that is the end of the recording it is reported as "signal 0", not as the end, so the next forward command ends the session (`Replay ended`) instead of being refused. A typed `rsi 0` at the end makes the engine forget it is there, with the same result.
- **Upgrade path:** ask rr for its event and tick position (`when` / `when-ticks`, from `rr gdbinit`) to recognise both ends. No way to interrupt sooner was found in rr 5.9.0; re-probe newer rr.

## The GDB console is unfiltered during a replay

- **Where:** `internal/debug/gdb_mi.go` (`EvalConsole`).
- **What was done (Milestone 10):** console commands pass through unchanged, around the engine's replay guards. The exception is a reverse command, which runs like the `←` buttons.
- **Ceiling:** rr drops `set var` and `print $rax=…` while GDB reports success; `print $_siginfo` leaves every later reverse command stuck; `stepi` at the end of the recording ends the session.
- **Upgrade path:** in a replay, refuse console commands that assign, that name `$_siginfo`, or that run forward from the end.

## Restarting a replay records a new run

- **Where:** `internal/app/debug_actions.go` (`RestartDebug`).
- **What was done (Milestone 10):** a restart rebuilds and records again.
- **Ceiling:** input has to be typed again, and the new run can differ from the one being studied.
- **Upgrade path:** keep the build and trace across the restart and start a second `rr replay` of the same trace.

## No fault address for a crash in a replay

- **Where:** `internal/debug/replay.go` (`replayCrash`).
- **What was done (Milestone 10):** `$_siginfo` holds wrong values under rr and reading it disables reverse execution, so the crash banner names only the signal and instruction.
- **Ceiling:** the learner is not told which address faulted.
- **Upgrade path:** decode the faulting instruction's memory operand from the registers.

## rr is verified in two combinations

- **Where:** `scripts/rr-test.sh`.
- **What was done (Milestone 10):** rr 5.9.0 with GDB 16.3 runs in the `make rr-test` container; rr 5.10.0 with GDB 18.1 was checked by hand on the development machine.
- **Ceiling:** other pairs are untested.
- **Upgrade path:** add rows to `scripts/rr-test.sh` as `scripts/gdb-matrix.sh` does.

## Annotations share GDB's breakpoints

- **Where:** `internal/app/annotations.go`; `syncBreakpoints` and `applyPending` in `internal/app/breakpoints.go`.
- **What was done:** `ASSERT` and `LOG` comments are ordinary GDB breakpoints, sent right after the launch. A replay refuses changes while its program runs (a libc replay is still running to `main` then), so they are sent again at the next stop, and every resume from the IDE waits for that.
- **Ceiling:** GDB names one breakpoint per stop, the oldest whose condition holds, so a user breakpoint on the same address (same line, or the code line after a comment-only `ASSERT`) stops the program without the `[assert] FAILED` line. An `ASSERT` or `LOG` on the instruction where the session first stops is not checked there, because the program is already stopped on it. A refused annotation on a line with a user breakpoint is logged again on every breakpoint change. A watchpoint hit on the instruction just before an `ASSERT` or user breakpoint is one stop, which may not print the old and new values. A resume typed in the GDB console does not wait for annotations or breakpoints still to be sent. Removing a watchpoint while a replay runs is refused, yet GDB drops it: the Watches list keeps showing it, and it counts toward the limit of four, until it is removed again at a stop. An address breakpoint on an address never disassembled cannot be checked while a replay runs, so it is rolled back with a logged message instead of being sent again.
- **Upgrade path:** on a stop, evaluate the other `ASSERT` expressions bound to that address; retry refused watchpoint removals as breakpoints are.

## Annotations are found in the built file only

- **Where:** `internal/lang/annotations.go` (`ParseAnnotations`).
- **What was done (Milestone 10):** only the built file's comments are scanned.
- **Ceiling:** comments in `%include` / `.include` files are not scanned.
- **Upgrade path:** scan the files it includes, as the unreferenced-label warnings do (`WorkspaceIndex.UnreferencedLabels`).

## A line end always ends a statement

- **Where:** `internal/lang/outline.go` (`codeLines`, `statements`, `codeScanner`), `internal/lang/format.go` (`formatLine`).
- **What was done (Milestone 16):** the source features read every `;`-separated statement and skip block comments that span lines, but they start a new statement on each line.
- **Ceiling:** a GAS or Clang statement that goes on after a block comment with a line end in it (`mov $1, /*`, then `*/ %eax`) is read as two, and so is NASM code continued with `\` (comments and literals continued with it are read whole). A GAS or Clang `"..."` that spans lines is read whole only by Format Document and by the include expansion of a Clang build, so that a string being typed does not swallow the source below it. Format Document leaves lines as written when a block comment spans line ends or stands before code, or when a NASM line is continued or ends in `\` and spaces.
- **Upgrade path:** let `statements` join such lines and map columns back to them.

## Run Through This Line re-runs the program

- **Where:** `internal/app/through.go` (`RunThroughLine`, `advanceThroughLocked`).
- **What was done (Milestone 13, Task 1):** every press rebuilds and relaunches the program, runs to the instruction at or below the caret, and steps over it once.
- **Ceiling:** side effects repeat on every press (for example, `write` prints again), and latency includes a build plus a GDB launch.
- **Upgrade path:** keep the session alive and inject the assembled bytes instead of relaunching.

## Beginner lint is a straight-line heuristic

- **Where:** `internal/lang/beginner.go` (`BeginnerMistakes`).
- **What was done (Milestone 13, Task 3):** flags text sections whose last instruction is not an unconditional transfer, and straight-line reads of `rcx`/`r11` after `syscall` before they are overwritten.
- **Ceiling:** stops at the first label or control transfer, and does not look inside macros or included files.
- **Upgrade path:** build a per-function control-flow graph after macro and include expansion.

## The Clang constant warning is a heuristic

- **Where:** `internal/lang/clang.go` (`ClangMemoryConstants`), `internal/lang/clang_macro.go`.
- **What was done (Milestone 16):** a Clang build warns where an Intel-syntax operand uses a constant computed from positions (`len = . - msg`) that Clang reads as an address, or whose minus sign or scale it drops inside `[...]`.
- **Ceiling:** it appears on build, not while typing. It ignores `.if` conditions, reads a macro that uses itself once and at most 50,000 statements from macros, does not fill in the values of `.irp` and `.irpc` or follow `.altmacro`, skips an operand with a name that needs its double quotes (`"my len"`), and does not see files outside the workspace or found only through `include_paths` or `-I`.
- **Upgrade path:** compare the assembled operand with the source, or drop the warning if Clang starts treating these constants as numbers.

## Lesson step and objective IDs are progress keys

- **Where:** `internal/tutorial/progress.go` (`LessonProgress.Passed`, `LessonProgress.Predictions`), `internal/app/tutorial_actions.go`.
- **What was done (Milestone 13):** saved progress keys entries by `<pack>/<lesson>/<syntax>` and `<stepID>/<objectiveID>`.
- **Ceiling:** renaming a step or objective ID in a future release orphans that objective's saved progress.
- **Upgrade path:** add a progress schema migration table when a shipped lesson ID must change.

## Lesson sentences true of one assembler are not detected

- **Where:** pages and `lesson.json` texts under `internal/tutorial/builtin/`; `TestNASMLessonsQuoteNASM`, `TestLessonExamplesAssemble`.
- **What was done:** tests reject GAS forms in NASM text and assemble every code example in both syntaxes.
- **Ceiling:** a plain sentence that describes one assembler's behavior without quoting its syntax (the wording of an error, a count of lines) reaches the other assembler's learners unless the editor adds a marker.
- **Upgrade path:** flag shared paragraphs that contain "assembler", "directive", "syntax" or "reports" unless they carry a marker. About half of today's sentence-level differences contain one of those words.

## Removed lessons leave folders behind

- **Where:** `internal/tutorial/materialize.go`.
- **What was done (Milestone 13):** lesson workspaces are materialized under `os.UserConfigDir()/ayra-ide/lessons/` and never deleted automatically.
- **Ceiling:** removing or renaming a lesson leaves its old working folder on disk.
- **Upgrade path:** leave learner edits intact by default, and offer an explicit cleanup command for folders that no longer match any pack.

## Source links are checked only on demand

- **Where:** `internal/tutorial/links_test.go` (`//go:build links`), `Makefile` (`make check-links`).
- **What was done (Milestone 13):** source and archive URLs are verified via `make check-links` instead of `make ci` so builds stay offline-capable.
- **Ceiling:** a link can rot between manual `make check-links` runs; archived snapshots mitigate this where available.
- **Upgrade path:** run `make check-links` in a scheduled CI job that files an issue on failure.

## The objdump parser assumes x86 comment syntax

- **Where:** `internal/toolchain/disasm.go` (`parseInsn`).
- **What was done (Milestone 14):** only `# addr` comments are read, and only the first relocation on a line. Files for other architectures are listed by a multi-architecture objdump without further analysis.
- **Ceiling:** the addend is cut from a relocation symbol in an object file, so the listing is right but following the reference lands on the section start. Other architectures comment with `//` or `;`, so their `Ref` is missing and the comment stays in the text. An instruction with two relocations names only one symbol. A byte search matches the hex as printed, which groups little-endian words on some architectures.
- **Upgrade path:** select the comment marker from `elf.Machine`, and keep a list of relocation symbols.

## ELF metadata reads only the common unwind and object layouts

- **Where:** `internal/toolchain/elfinfo.go` (`ehFrameFuncs`, `sectionAt`).
- **What was done (Milestone 14):** `.eh_frame` is read only with the `0x1b` pointer encoding (what GNU `as` and `gcc` write), and a lookup by address alone picks the first code section containing it.
- **Ceiling:** a file built with another encoding, or with 64-bit records, lists no functions from `.eh_frame`. In an object file, where every section starts at 0, `FuncRange` answers for the first code section only, and `.eh_frame` is not read because its addresses are unapplied relocations. A relocation section that takes the total past 16 MiB is skipped, so its GOT slots have no import name. No test covers i386 `SHT_REL`, the truncation of a 32-bit `.eh_frame`, or `buildID` / `dynamicInfo` on malformed segments (bounds-safe as read).
- **Upgrade path:** decode the other DWARF pointer encodings, and take the section index as a second argument for object files.

## The static disassembly is a linear sweep

- **Where:** `internal/toolchain/disasm.go`, `internal/app/analysis.go`.
- **What was done (Milestone 14):** `objdump -d` decodes each code section from start to end. A window that starts at a typed address is only marked `unverified alignment`.
- **Ceiling:** data in code is shown as instructions and can put the following ones out of step, and code reached by jumping into the middle of an instruction is not shown.
- **Upgrade path:** follow jumps from the entry point and symbols (recursive descent) and show the rest as data.

In an object file `isAnchor` matches a symbol of any section, so a window starting mid-instruction can show as anchored. Upgrade: match the symbol's section too.

## The static disassembly is read one capped window at a time

- **Where:** `internal/app/analysis.go`.
- **What was done (Milestone 14):** `objdump` output is cut at 32 MiB; going elsewhere runs it again from a new start, and two windows are cached.
- **Ceiling:** nothing scrolls above the first row of a window, and a third window reruns `objdump`. In an object file a window covers one section, so **Continue from** does not reach the sections after it; a symbol in them does. A missed window is cached like any other and evicts the previous one.
- **Upgrade path:** keep an address index of the whole file and decode pages on demand.

## Rare navigation and reload cases

Known and left, all in `internal/app/analysis.go` unless named:

- The retry of a follow that missed its window drops the anchor, so a breakpoint in that window can be refused; it takes a very large gap between the symbol and the target.
- The first syntax toggle can change nothing; a second press works.
- A failed build copy leaves a stale load running or drops its error.
- Navigation made while the file is being rebuilt can leave odd history entries (most are cleared when the new file is listed).
- `GotoInsn` can pick the wrong one of two sections with the same name.
- A `.equ` symbol of an object file jumps somewhere unrelated. Fix: refuse an empty section in `REL` files.
- `GotoImport` does not see a tail `jmp name@plt` as a use of the import, so an import reached only that way lands on its stub.
- Open Binary resolves a relative path against the process's working directory, not the workspace.
- `--disasm` says `use --symbol` for a truncated listing even when a symbol was given (`internal/headless/disasm.go`).
- No log line says when another stop interrupts the first-stop hop of Debug Binary on its way to the entry point (`internal/app/debug_binary.go`).
- `Outside <name>` can be wrong after the listing is closed, replaced or reloaded during a session.
- No test runs the UI's load-bias arithmetic (run-to, set next instruction) with a non-zero bias.

## String and import jumps scan the listing

A click on a string or import looks through every loaded instruction, and only the loaded window, for the first reference. Upgrade: use the cross-reference index (`XrefsTo`), which covers the same window.

## The symbol and string filter runs on the UI thread

Changing the filter lowercases and searches every name in the frame that sees the change, which can drop frames with hundreds of thousands of symbols. Upgrade: filter in a goroutine and publish the result.

## The "show the symbol unless the text names it" rule is repeated

`internal/ui/panels/static_disasm.go`, `internal/toolchain/cfg_layout.go`, `internal/app/export.go` and `internal/headless/disasm.go` each test it. Upgrade: a method on `toolchain.Insn`.

## Control-flow graphs do not read switch tables

- **Where:** `internal/toolchain/cfg.go`.
- **What was done (Milestone 14):** the cases behind an indirect jump are explored from every uncovered instruction of the function's extent and shown detached, with no edge from the jump.
- **Ceiling:** which case follows the jump is not shown; without a known extent the cases are missing; a case gcc moved to the function's `.cold` part is outside the extent. One graph is built per unreached label (cancellable).
- **Upgrade path:** read the table and its bound from the jumping block and add real edges. `gcc -O2` has two shapes, both with the bound in the same block: without PIE, `cmp edi,N; ja default; jmp QWORD PTR [rdi*8+table]`; with PIE, `cmp edi,N; ja default; lea rdx,[rip+table]; movsxd rax,DWORD PTR [rdx+rdi*4]; add rax,rdx; jmp rax`.

## The control-flow graph layout is basic

- **Where:** `internal/toolchain/cfg_layout.go`.
- **What was done (Milestone 14):** four ordering sweeps, centered layers, one port per outgoing edge and one rows-and-lanes pass, with no graph library.
- **Ceiling:** edges cross more than they must; vertical segments of different edges can coincide; all lanes are right of the widest layer, far from narrow ones; a graph with many edges in one gap grows tall. Below 100% zoom the title can cover the selected line, and the `via indirect jump` marks of narrow side-by-side blocks overlap.
- **Upgrade path:** more sweeps with a crossing count, and coordinates that straighten long edges (Brandes and Köpf).

## A control-flow graph stops at 500 blocks

- **Where:** `maxCFGBlocks` in `internal/toolchain/cfg.go`.
- **What was done (Milestone 14):** the walk stops at the limit and the graph is marked `partial`; past it, a graph is rooted at the selected instruction.
- **Ceiling:** a larger function is never seen whole.
- **Upgrade path:** raise the limit once the layout and its drawing are measured on such functions, or collapse regions.

## Exit detection sees one block only

- **Where:** `eaxValue` in `internal/toolchain/cfg.go`.
- **What was done (Milestone 14):** an exit system call is recognized when `eax` gets its number inside the same block.
- **Ceiling:** with the number set in an earlier block, or computed, the graph goes on past the `syscall` or `int 0x80`.
- **Upgrade path:** carry the known value of `eax` along the edges.

## `main` is inferred for one kind of program

- **Where:** `InferredMain` in `internal/toolchain/cfg.go`.
- **What was done (Milestone 14):** `main` is read from the argument the startup code passes to `__libc_start_main`.
- **Ceiling:** dynamically linked x86-64 programs only; a statically linked or 32-bit stripped program has no `main`.
- **Upgrade path:** recognize the static call to `__libc_start_main` and the 32-bit push of the argument.

## No GOT names without section headers

- **Where:** `internal/toolchain/elfinfo.go`.
- **What was done (Milestone 14):** GOT slots are named from the relocation sections.
- **Ceiling:** a file without section headers has none, so calls and jumps through a slot end as `indirect jump: targets unknown` or are not named.
- **Upgrade path:** read the relocations through `PT_DYNAMIC`.

## The graph canvas has no paging keys

- **Where:** `internal/ui/panels/cfg_view.go`.
- **What was done (Milestone 14):** `Up` / `Down` move the selection and the canvas follows it; the wheel and dragging scroll.
- **Ceiling:** the canvas has no `PgUp`, `PgDn`, `Home`, `End` or sideways keys.
- **Upgrade path:** move the view by a canvas height or width on those keys.

## The debugger does not check the section name table

- **Where:** `internal/debug/elfsyms.go` (`loadELFSymbols`).
- **What was done (Milestone 14):** before symbols are read, compressed sections, the GNU version index and symbol tables whose names would copy more than 64 MiB are ignored, and a parser panic only costs the symbols.
- **Ceiling:** `elf.Open` reads and copies the section names itself, before any of that, so a hostile file can still make it allocate without bound. `internal/toolchain` refuses such a file (`compressedNames`, `longSectionNames`), so only one that never went through the disassembler reaches the debugger unchecked. The two packages repeat the other rules.
- **Upgrade path:** move the checks to a package both can import.

## Symbol names stop at 64 MiB per table

- **Where:** `namesMax` in `internal/toolchain/disasm.go` and `internal/debug/elfsyms.go`.
- **What was done (Milestone 14):** `debug/elf` copies each symbol's name, so a table whose names add up to more is ignored whole, and a file whose section names do is refused.
- **Ceiling:** a real binary past it shows as stripped. The largest measured, `libLLVM` with 47,628 symbols, is well under it.
- **Upgrade path:** read the tables without copying every name.

## Debug Binary holds back GDB's startup messages

- **Where:** `internal/app/debug_binary.go` (`hopToEntry`).
- **What was done (Milestone 14, Task 10):** a dynamic program is run from the loader stop to its entry point, and GDB's console messages of that stretch are dropped when it arrives there.
- **Ceilings:** a GDB warning printed while starting a dynamic binary is not shown unless the hop fails. In a stripped binary the ABI checker stays off after the hop, without saying so; when GDB can name `_start`, it resumes at the next step.
- **Upgrade path:** an engine launch option that stops at the entry point itself, so nothing has to be filtered.

## One trace, first 10,000 rows

- **Where:** `internal/app/trace.go` (`TraceState`, `MaxTraceRows`).
- **What was done (Milestone 15):** one source line can be traced at a time. Its rows are held in memory, and the trace removes itself at 10,000.
- **Ceilings:** two lines cannot be compared side by side, a trace takes no condition, and the last passes of a long loop need a well-chosen Skip.
- **Upgrade path:** a list of traces keyed by `TraceID`, and `Breakpoint.Condition`, which the engine already accepts for a trace.

## The start of an rr recording is guarded by a breakpoint

- **Where:** `internal/debug/replay.go` (`guardStart`, `readStartState`), `internal/debug/record_gdb.go` (`isReverseExec`).
- **What was found (Milestone 15):** rr 5.9 and 5.10 can abort (`replay_step_to_mark`: "Current mark … is already after target") when told to continue backward from the first instruction of a recording. GDB does that by itself after a breakpoint on the second instruction that does not stop the program: a `LOG`, or a breakpoint with a Skip count.
- **What was done:** `←Next`, `←Cont` and the reverse commands typed in the GDB console set a GDB breakpoint on the first instruction, which holds only while every general register and the flags have their starting values.
- **Ceilings:** a program that jumps back to its entry point with all of those unchanged stops there as if it were the start. `isReverseExec` looks at the first word only, so a program sent backward indirectly (`set exec-direction reverse` and then a forward command, `thread apply all rc`, `with … -- rc`, an alias, a sourced script) is not guarded, and its traces add rows. A user-defined command that replaces a built-in one such as `rc` and does not run the program leaves the session at `Running…`. Under `record full`, GDB 18.1 can stop one instruction after the start when it had already reached the start once and `record goto` then moved it.
- **Upgrade path:** drop the guard once rr refuses to go back past the start without aborting.

## Some steps over `pushfq` and `popfq` leave the trap flag set

- **Where:** `runPastFlagInsn` in `internal/debug/trap_flag.go`.
- **What was done:** Step, Next and Continue run a `pushf`, `popf` or `iretq` to a temporary breakpoint, because single-stepping one leaves the CPU's trap flag in the program. Clearing the flag afterwards does not last: after a stepped `popf` it comes back with the next step.
- **Ceilings:** GDB still steps these instructions by itself for `stepi` typed in the GDB console, for a log, trace, skip count or false condition on a `pushfq`, for Step Out from a breakpoint on one, and while Rec is on. `Continue` then stops with `SIGTRAP` after every instruction until `set $eflags = $eflags & ~0x100` is typed in the GDB console. A stepped `syscall` also shows the flag in `r11` (`0x302`).
- **Upgrade path:** send `stepi` and `nexti` typed in the console through `StepInstruction` and `NextInstruction`, and put a breakpoint that repairs the pushed value behind each `pushfq` that has a log or a skip count.

## Lines edited in two places at once are one edit

- **Where:** `diffLines` in `internal/app/line_edits.go`.
- **What was done:** breakpoints, the trace, the paused line and the marks beside the code move with their text. One change of the text counts as one edit from its first to its last changed line.
- **Ceiling:** when a file is reloaded from disk with lines added in two places, a breakpoint between them keeps its line number. Undo brings a deleted line back without its breakpoint.
- **Upgrade path:** use a real line diff for changes that do not come from typing.

## The editor component comes from a fork

- **Where:** `go.mod` (`replace github.com/oligo/gvcode => github.com/arthurdm10/gvcode`), `internal/ui/panels/editor.go` (`rewriteText`, `restoreCaret`).
- **What was done (Clang backend review):** gvcode v0.8.2 gave a redo the cursor saved before the operation, so redoing a deletion selected the text that took its place and the next key replaced it. The fork is v0.8.2 with that fix, code folding (`textview/fold.go`, `internal/layout/fold.go`) and two speedups for large files (`RemoveMarker`, `matchingBracketsWithin`). Apart from it, `rewriteText` never hands the editor a lone insertion or deletion, because the editor merges a lone insertion into earlier typing and does not select it on undo.
- **Ceiling:** new gvcode releases do not arrive with `go get -u`: the fork has to be rebased onto them and the `replace` line given its new commit.
- **Upgrade path:** send them upstream, and drop the `replace` line once a release has them.

## Settings reads custom themes on the UI goroutine

- **Where:** `internal/ui/panels/settings.go` (`themeOptions`), `internal/config/theme.go` (`ListThemeInfo`).
- **What was done:** every custom theme file is read for its name when Settings opens and again when the theme list opens, not on every frame.
- **Ceiling:** many or large theme files, or a slow disk, delay that one frame.
- **Upgrade path:** scan the themes directory in a goroutine and publish the list through `internal/app`, as the font scan does.

## Rec ends at instructions GDB cannot record

- **Where:** `internal/debug/record.go` (`recordRefuses`, `vexRecorded`), `internal/debug/record_gdb.go` (`stopRecordingBeforeUnrecordable`, `recoverSilentRefusal`, `publishRecordStop`), `internal/toolchain/io64`.
- **What was done:** Rec uses GDB's `record full`, which refuses some instructions. Before each forward command the engine checks the next instruction and ends the recording first if GDB would refuse it, because GDB often cannot resume after its own refusal. A refusal in the middle of a run is reported with GDB's reason, including those GDB sends no stop for.
- **Ceilings:**
  - The `io64` macros save the flags with `lahf`, which no GDB records, so a program that uses them cannot be stepped backward past a macro.
  - The opcodes GDB records are copied from its source for GDB 16, 17 and 18. Newer versions use the list of GDB 18, so an instruction they learn to record still ends the recording.
  - The session must still be restarted after a refusal when:
    - GDB was resuming by itself (off a breakpoint, or in `Next` over a call) and the instruction is a VEX one on GDB 16 or later;
    - the instruction has a breakpoint on it and the engine did not foresee the refusal, as with a write to an invalid address, `int 0x80`, `aesenc` or `movbe`;
    - the breakpoint on the instruction, or on the `syscall` that ends the program, has a false condition, or is a logpoint or a trace;
    - the resume was typed in the GDB console.
  - When that happens at the exit `syscall`, the Console first says to turn Rec off and Continue, and then asks for the restart. Only the second line is right.
- **Upgrade path:** macros that keep the flags without `lahf` (stepping over `pushfq` leaves the trap flag set, so it cannot simply replace it), and a GDB whose `i386_record_vex` no longer marks the thread as running after a refusal.

## Formatted lesson text is read word by word

- **Where:** `internal/ui/panels/learn.go` (`layoutProse`).
- **What was done (tutorial waves, inline prose):** a paragraph with `code` or **bold** is laid out as one Gio label per word, because a label has a single font. Plain paragraphs are still one label.
- **Ceiling:** assistive tools get the words of such a paragraph as separate labels. Gio offers no way to hide or merge the label that `widget.Label` adds for itself.
- **Upgrade path:** shape the text and paint the glyphs in `layoutProse`, and add one semantic label for the block.

## Banners leave about one memory row in a very short window

- **Where:** `internal/ui/panels/inspector.go` (`layoutInspectorPane`), `internal/ui/panels/memory.go` (`layoutMemControls`).
- **What was done:** in a short pane the Memory controls take the height of one row and scroll, which leaves two whole memory rows at 860×540 and at 1280×800 with 150% zoom.
- **Ceiling:** the banners above the registers take their height from the same column. With the flag banner shown, about one row is left at those sizes, and at 1280×800 with 250% zoom the pane has no height, until a divider is dragged.
- **Upgrade path:** limit the height of the banners and let them scroll, or give the lower pane a minimum height.

## The top toolbar row does not wrap

- **Where:** `internal/ui/panels/toolbar.go` (`layoutToolbar`).
- **What was done (debug workspace layout):** the debug buttons wrap onto more lines, but the row with Run, ASM, Syntax, Learn and Settings is still one line.
- **Ceiling:** below about 670 dp, such as a 1280 px window at 200% zoom, its last labels are cut with `…`. `Ctrl+,` and the Command Palette still reach them.
- **Upgrade path:** lay the row out with `components.Flow`.

## Explorer moves and a running debug session

- **Where:** `internal/app/entry_actions.go` (`retargetEntryLocked`), `internal/app/breakpoints.go` (`docForFile`, `launchFile`).
- **What was done:** breakpoints and diagnostics follow a renamed or moved entry, and the debugged main file keeps the path it was built from. Included files are mapped by their current path only.
- **Ceiling:** after an included file moves during a session, GDB still knows its old path, so its breakpoints and stops no longer match it until the session is restarted.
- **Upgrade path:** keep a map from each document's current path to its path at build time for the session.

## Renaming checks for a free name first

- **Where:** `internal/workspace/entries.go` (`checkFree`).
- **What was done:** Rename and Move check that the new path is free, then call `os.Rename`, which replaces an existing file.
- **Ceiling:** a file that another program creates between the two calls is replaced.
- **Upgrade path:** `renameat2` with `RENAME_NOREPLACE` on Linux, behind a `_linux.go` file.

## A move rewrites include lines for one main source

- **Where:** `internal/lang/relocate.go` (`RelocateIncludes`).
- **What was done:** when a file or folder moves, an include line is resolved as in a build of the first main source (by path) that reaches it. The sources read are those of the Explorer tree (at most 2000 entries, 12 levels) and the open tabs. `.incbin` lines and `-I` folders in `extra_asm_flags` are not looked at.
- **Ceiling:** if main sources in different folders reach different files through the same line of a shared file, only the first one is right after the move. A moved `.incbin` file, or one in such an `-I` folder, breaks the build without a message, and so does a source past the limits of the tree. A key typed in the very frame the lines are changed in can put the old line back.
- **Upgrade path:** report such a line in the Console instead of choosing, and extract `.incbin` / `incbin` targets like includes.

## VS Code themes are only looked for on Linux

- **Where:** `internal/config/vscode_paths_linux.go`, `internal/config/vscode_paths_other.go` (`DefaultVSCodeEditors`).
- **What was done:** the folders of VS Code, VS Code OSS and Cursor are fixed lists for Linux; other systems get none.
- **Ceiling:** Flatpak, Snap, portable and custom `--extensions-dir` installs, other forks such as VSCodium, and other systems are not found. Their themes can still be opened from a file.
- **Upgrade path:** add entries to `DefaultVSCodeEditors`, and a `_windows.go` and `_darwin.go` version with those systems' folders.

## Frame cost is gated by allocation counts only

- **Where:** `internal/ui/panels/shell_bench_test.go` (`frameScenarios`, `TestShellFrameAllocs`), `make perf`.
- **What was done:** `make ci` checks the allocations of a frame in eight states of the whole shell against a budget, and that a settled shell asks for no frame. `make bench` prints timings, which are compared by hand.
- **Ceilings:** a slowdown that neither allocates nor asks for frames passes the gate. The drawing step, which costs about five times the layout, is timed on demand by `make bench-window` and gates nothing; its numbers compare only at one window size. GPU execution time and frame pacing are not measured.
- **Upgrade path:** a script that runs `make bench` on `main` and on the branch and fails on a significant slowdown.

## Large files are slow to edit

- **Where:** `layoutEditorText` and `markOccurrences` in `internal/ui/panels`, in calls to gvcode.
- **What was done:** the gvcode fork removes decorations in one pass, where it took quadratic time, and looks for the brackets around the caret at most 5,000 characters away. Each caret move still reads the whole source for the uses of the word there, once for gvcode's own fills and once for the outlines, and outlines every use in the file.
- **Ceiling:** a caret move takes about 5 ms per 1,000 lines: 25 ms at 5,000 lines and 0.3 s at 50,000. With the caret on a register used on every line, each frame takes 1 ms at 5,000 lines and 6 ms at 50,000. A bracket more than 5,000 characters from the caret is not highlighted.
- **Upgrade path:** a switch for gvcode's own highlights in the fork, and a faster word search. Outlining only the uses within a screen of the visible lines, and again when scrolling shows one without an outline, was tried and left out: it took about 60 more lines and a check on every frame, and saved 10 to 20% of a caret move (23 to 19 ms at 5,000 lines, 0.27 to 0.21 s at 50,000). It is worth redoing if frames get slow with the caret on a much-used register: at 50,000 lines it cut them from 6 ms to 1.3 ms.

## Fold regions are found again on every edit

- **Where:** `internal/ui/panels/folds.go` (`refreshFolds`), `internal/lang/folds.go`.
- **What was done:** each change of the text scans the whole source for regions, as syntax highlighting does.
- **Ceiling:** about 12 ms per edit in a source of 50,000 lines, on top of the costs in "Large files are slow to edit".
- **Upgrade path:** share one scan of the source with the tokenizer and the outline, or scan again only from the edited function on.
