# Changelog

All notable user-visible changes to **ASM-IDE** will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- Run Through This Line (`Ctrl+Enter`, `debug.runThroughLine`): builds and relaunches the program, runs to the instruction at or below the caret, and steps over it once. Also adds `New Scratchpad` (`scratchpad.new`) with `gas-scratch` and `nasm-scratch` starter templates.
- Beginner-mistake build warnings: flags code that runs past the last instruction of `.text` without an exit or unconditional transfer, and straight-line reads of `rcx`/`r11` overwritten by `syscall`.
- Learn tab (`Files | Outline | Search | Learn`, toolbar **Learn** button, and `tutorial.*` commands): runs the six embedded **First steps** lessons as normal project folders, saves progress in `tutorials_progress.json`, tracks `builds`, `source_uses`, and `tests_pass` objectives, supports hints, reference solution scratch tabs, two-press Reset Lesson confirmation, and lists lesson sources with **Copy link**. See [docs/tutorials.md](docs/tutorials.md).
- Source annotations: a comment starting with `WATCH expr[,width[,access]]`, `ASSERT expr` or `LOG message {expr}` in the built file acts on debug sessions: `WATCH` sets a hardware watchpoint once, when the session starts; `ASSERT` stops the program when the expression is false, and `LOG` prints a log line, each time execution reaches the line and before its instruction runs. `debug.annotations` turns them off; headless and grading runs ignore them.
- The SIMD tab shows MXCSR and the x87 control and status words as named fields (exception flags and masks, rounding mode, precision, stack top, condition codes) with a * on what the last step changed; Copy SIMD Registers includes them.
- Record and Replay (rr) (`debug.recordReplay`): records one run of the program with rr and debugs the recording; ←Step, ←Next and ←Cont work from the first to the last instruction with no 200,000-instruction cap, and the same input is replayed without retyping. Registers and memory are read-only in a replay, and recording obeys `toolchain.run_timeout_sec`. Breakpoints changed while a replay runs take effect at its next stop, and Restart Debugging records again. Needs rr on PATH. `asm-ide --doctor` lists rr as optional.
- Size report: `Show Size Report (Sections & Symbols)` (`build.sizeReport`) and `asm-ide --size FILE` list the bytes each section and symbol of the linked binary takes.
- `asm-ide --grade --tests DIR PROGRAMS_DIR`: batch grader that builds every program, runs every testcase and reports JSON or text; `--dump` adds final registers and memory.
- `Run Testcases` (`run.testcases`): runs the built program against `tests/NAME.out` fixtures (optional `NAME.in`, `NAME.exit`) and logs a verdict per case. `.asmide.json` `tests_dir` changes the directory.
- `asm-ide --headless`: builds and debugs one file with no window or display (`--break`, `--steps`, `--until-exit`, `--stdin`, `--mem`) and prints the snapshot.
- Versioned headless snapshot (`schema: 1`): registers, flags, stack, memory, diagnostics and console as JSON or plain text.
- Format Document (`Shift+Alt+F`, `Ctrl+Alt+L` in the JetBrains preset): aligns labels, mnemonics, operands and trailing comments of the active tab using `editor.tab_width` and `editor.soft_tabs`. It changes only whitespace between tokens, never text inside strings, and leaves the tab unsaved. The rules are listed in [docs/configuration.md](docs/configuration.md).
- Machine-code bytes: `Toggle Machine-Code Bytes` (`view.toggleMachineCode`) shows the bytes the assembler emitted for each line in a gutter beside the text, read from the `nasm -l` / `as -aln` listing of the last build. The bytes cover the built file only and disappear while its text differs from what was built. The choice is saved as `editor.show_machine_code`.
- Rename Symbol (`F2`, `Shift+F6` in the JetBrains preset): renames a label, macro or constant under the caret in every workspace file, including NASM `label.local` references and AT&T `$label` immediates, and excluding comments and strings (`"..."`, `'...'` and NASM backtick strings; `\` escapes a quote in backtick strings, and in `"..."` outside `.asm`/`.nasm` files). Local labels are renamed only inside their own global label in NASM sources, and across the whole file in GAS (`.s`) sources. A name clash, a register or mnemonic name, or a file that changed on disk refuses the rename and changes nothing. Affected files open as unsaved tabs, so nothing is written until you save.
- Build warnings for labels nothing refers to (`label 'x' is never referenced`) in the built file and the files it includes. `_start`, `main` and names listed in `global`, `.globl` or `.global` are exempt.
- Breakpoint dialog (`Alt+F9`, or `Ctrl`+click on the breakpoint gutter): enable or disable a breakpoint, give it a condition, a skip count and a `{expr}` log message, with live validation. `Ctrl+F9` enables or disables the breakpoint on the caret line, drawn as `◆` in the gutter; hover shows its options.
- Breakpoint pipeline in the engine and controller: per-line condition, skip count, disabled state and `{expr}` log messages (GDB `dprintf`) with static validation, and a live check of conditions and log expressions while the program is stopped. A log expression that fails at hit time pauses the program at the logpoint with a `logpoint failed` message instead of leaving the session waiting; `Continue` resumes it.
- Runtime System V ABI checker: single-stepping (`Step Into`, `Step Over`) through a call that changes `rbx`, `rbp` or `r12`–`r15`, or makes it with a stack that is not 16-byte aligned, shows an `⚠ ABI` banner and an `[abi]` Console line naming the call and register. A misaligned call whose callee crashes (for example `movaps` in libc) is named in the crash stop. `Continue`, Run to Cursor and reverse execution pause the check, and the Console says so once. `Toggle ABI Checker (System V)` turns the reports off and saves the choice as `debug.abi_check`.
- Reverse stepping on top of GDB `record full`: `Rec` toggles recording, and `←Step`, `←Next` and `←Cont` (`Alt+F11`, `Alt+F10`, `Alt+F5`) run `rsi`, `rni` and reverse-continue. A 200,000-instruction cap, the start of the log, and instructions GDB cannot record (some AVX/VEX and FMA forms) end live reverse stepping with a plain message and leave the stop history browsable read-only. A single step onto an FMA instruction stops recording first, so the session keeps working. If `Continue` runs into an unrecordable instruction, GDB 16–18 cannot resume the process and the session must be restarted.
- Stop-snapshot history: a 256-stop ring buffer behind a `History` inspector tab, `◀ Older` / `Newer ▶` / `Live` navigation with a `HISTORY` banner while a past stop is shown (register, flag, memory and Set Next Instruction edits are refused until you return to Live), and end-of-line inlays in the editor listing the registers and flags each stop changed (`Inlays` toggle).
- "Why Flag Changed" banner: after a single forward step it explains each changed flag in plain language (for example `ZF=1` after `cmp rax, 0`).
- Executed-line coverage: a `✓` gutter mark on every line the debugger has stopped on, and a `Clear Cov` button.
- Telescoping stack: each stack slot shows its pointer class (`[code]`, `[stack]`, `[heap]`, `[data]`, `[rodata]`, `[vdso]`) and up to two dereference hops with symbols and a text preview, plus a `VMMap` inspector tab listing `/proc/<pid>/maps`.
- Register-pointer coloring in the Memory tab: byte groups that `RSP`, `RBP`, `RSI` or `RDI` point into are bold on a highlight fill with a `[RSP,RDI]` row tag, and `RSI` / `RDI` join the jump buttons.
- The inspector tab strip scrolls when its tabs do not fit a narrow inspector.
- Bundled zero-libc dual-syntax Linux x86-64 I/O includes (`io64.inc` for NASM and `io64.s` for GAS `.intel_syntax noprefix`) providing `PRINT_DEC`, `PRINT_HEX`, `PRINT_STRING`, `GET_DEC`, and `NEWLINE` via a trailing `-I` directory that user workspace files can shadow.
- Plain-language crash explainer banner and `[crash]` Console logs built from `$_siginfo` (`si_code` / `si_addr`), `/proc/<pid>/maps`, and the faulting instruction (covering `SIGSEGV` null/stack/permission faults, `SIGFPE`, `SIGILL`, `SIGBUS`, and `SIGABRT`).
- Syscall catchpoints (`Syscall` toolbar toggle via `catch syscall`) with entry/return banners annotated using Linux x86-64 ABI parameter names and `-errno` decoding, plus `→Sys` (Continue until Syscall) and `→Call` (Continue until Call) controls.
- Typed hardware watchpoints tab (`Watch`, `1B`/`2B`/`4B`/`8B`, `W`/`R`/`RW`) with automatic C width-cast wrapping for assembly symbols, `N / 4 DR` register usage badge, and clear `ErrWatchpointLimit` reporting when all 4 x86-64 debug registers (`DR0`–`DR3`) are in use.
- Lane-typed SIMD inspector tab (`XMM`/`YMM`/`ZMM`) decoded directly from raw hex (without `<repeats N times>`) as `f32`/`f64`/`i8`/`i16`/`i32`/`i64`/`hex`, with non-color change markers, clipboard copy, and live inline lane editing.
- Live editing while paused: inline GPR edits (`✎` on register rows), clickable `RFLAGS` pills to toggle status bits, inline memory byte writes (`-data-write-memory-bytes`, 1–64 bytes), and Set Next Instruction (`↦` in Disassembly and `Set Next Instruction` palette command, validated on instruction starts and clearing the shadow call stack).
- Command Palette (`Ctrl+Shift+P`) that lists and runs every command, including new palette-only commands for assembler, syntax, register format, zebra striping, copy, memory grouping, console and workspace actions. Toolbar and panel buttons now run the same commands.
- `Ctrl+Tab` / `Ctrl+Shift+Tab` cycle editor tabs.
- Keymap presets `vscode` (default), `jetbrains` and `gdb` (`keymap_preset`, Settings → Keymap Preset). The `gdb` preset adds the panel-only letters `I`, `O`, `C` and `F` for step into, step over, continue and step out; they never fire while a text field has focus. Toolbar labels show the active preset's keys.
- Keyboard panel focus: `Ctrl+F6` / `Ctrl+Shift+F6` cycle Explorer, Editor, Registers, Inspector and Console; `Ctrl+Alt+G/K/M/D` focus Registers, Stack, Memory and Disassembly directly; `Escape` returns to the editor. A focused panel shows a focus ring and scrolls with the arrow, page and home/end keys.
- `accessibility.dim_unfocused` recedes the header strips of unfocused panels without dimming text.
- `accessibility.reduce_motion` keeps the text caret steady in the editor and single-line fields (Settings toggle). Closes the caret-blink gate; desktop scrolling already never animates.
- `accessibility.ui_scale` now scales the whole layout (text, spacing, gutters, hit targets) through the Gio metric. `Ctrl+=` / `Ctrl+-` / `Ctrl+0` zoom in, out and reset, and persist the scale.
- `cvd-safe-dark` theme verified under protanopia, deuteranopia and tritanopia simulation.
- Reproducible offline x86-64 ISA table generator (`internal/lang/gen`) combining pinned BSD-3-Clause `x86.csv`/`x86.v0.2.csv` and Apache-2.0 Intel XED datafiles (AVX-512, VMX/VTX, VMFUNC, and APX) via `golang.org/x/arch/x86/xeddata`.
- Unusual-instruction highlighting (`TokenUnusualMnemonic` rendered with `Bold + Underline` in `Warning` color, WCAG AA/AAA contrast enforced across all 5 built-in themes) and AVX-512 (`k0`–`k7`) / APX (`r16`–`r31`) register tokenization.
- Clicked-register family highlighting (`asm-reg-highlight` decoration across aliases such as `rax`/`eax`/`ax`/`al`/`ah` and `xmm`/`ymm`/`zmm`, ignoring comments, strings, and label substrings).
- Theme-compliant code completion popup (`Ctrl+Space` and auto-trigger on mnemonics, registers, directives, workspace labels, macros, and include paths) supporting both Intel/NASM and AT&T/GAS dialects.
- Hover documentation overlay with original concise prose, dialect-matched operand forms, RFLAGS, CPUID/privilege badges, external reference link-outs, live paused sub-register values, and static syscall hints.
- Signature help strip while typing instruction operands (ignoring commas inside `[...]`/`(...)`) and static Linux x86-64 syscall hint pill in the Editor Info Bar (`syscall 60 → exit(rdi)`).
- Explorer `Files | Outline | Search` mode switcher with cached document Outline (sections, global/local labels, macros, constants) and async Workspace Search (`Ctrl+Shift+F`, `Aa`/`W`/`.*` toggles, NUL-byte binary skipping, `os.OpenRoot` safety).
- Go-to-Definition (`F12`, including `.include`/`%include` navigation and local label scoping), Find References (`Shift+F12` with `Console | References` tab switcher), and collapsible inline Find/Replace bar (`Ctrl+F` / `Ctrl+H`) with single-undo-step `ReplaceAll`.
- Disassembly inspector tab (`-data-disassemble -- 2` / `-- 5`) synced with a live Intel/AT&T syntax toggle, unified source/disassembly breakpoints, and validated instruction-start `AddressBreakpoints` (refuses mid-instruction addresses).
- Memory/Hex inspector tab (`SectionMemory`) with register/address/symbol jump bar, `RSP`/`RBP`/`RIP` quick presets, `1B`/`2B`/`4B`/`8B` grouping, ASCII column toggle, automatic `$rsp` follow on every stop, and explicit `??` gap rendering.
- `$rsp`-anchored Stack view with ELF symbol labels (PIE-aware) and clickable hex values that jump the Memory inspector.
- 4-way Register formatting (`HEX` / `DEC` / `UINT` / `BIN`) with non-color change cues (`*`, bold weight, retained `← old` value), explicit `RFLAGS` pills (`ZF=1`, `*` on changed), optional WCAG-verified zebra striping, and `[step]` delta lines logged to the Console on every step.
- Branch Explainer banner when stopped on a conditional jump, showing the tested predicate, current flag/register values, and `TAKEN` / `NOT TAKEN`.
- Frameless-safe execution controls: Run to Cursor (`Ctrl+F10` via `-break-insert -t` + `-exec-continue`) and Step Out (`Shift+F11` via `-exec-finish` with single-step shadow-call-stack fallback on frameless callees, always disabled with explanation in `_start`).
- Raw GDB console mode (`stdin` / `(gdb)` toggle in the Console input bar) dispatching `-interpreter-exec console` with snapshot refresh while paused.
- Copy-panel-as-text buttons for Registers, Stack, Memory, and Disassembly (`internal/app/export.go`).
- Open files are watched: a clean tab reloads when the file changes on disk; a tab with unsaved edits is marked and Save asks to overwrite or reload; a deleted file's tab keeps its text and Save recreates it.
- Save As (Ctrl+Shift+S) saves any tab, including scratch buffers, to a new workspace file; Ctrl+S on a scratch buffer opens it, and so does the unsaved-changes prompt.
- Build errors and warnings are underlined in the editor, marked in the gutter (✕ error, ▲ warning), clickable in the Console, and reachable with F8 / Shift+F8.
- `make gdb-matrix` runs the GDB integration tests in containers for GDB 12 through 18 and fails if any version fails, skips a test, or the image ships a different GDB major (`CONTAINER=docker` selects the engine; default is podman).
- `asm-ide --doctor` lists the toolchain binaries (`as`, `ld`, `gcc`, `gdb`, `nasm`) with their versions and exits with status 1 if any is missing or fails to run (shown as `BROKEN` with the error), without opening a window. It warns when GDB is older than 12.
- Debug keys that work while the code editor has focus: `F5` starts debugging or continues, `Shift+F5` stops, `Ctrl+Shift+F5` restarts, `F6` interrupts, `F9` toggles a breakpoint, `F10` steps over and `F11` steps into, `Ctrl+F5` runs, and `` Ctrl+` `` focuses Program Input. Toolbar buttons now show their key; the **Debug** button shows only while no session is active, since `F5` then continues. All shortcuts are listed in `docs/shortcuts.md`.
- **Program Input** row under the Console: Run and Debug give the program a real terminal, so it can prompt for and read keyboard input. Type a line and press `Enter` to send it, `Ctrl+D` sends end-of-file, and `Escape` returns to the code editor. Interrupt sends `Ctrl+C` to a running program and Stop ends it.
- Event-driven debugging: Continue no longer blocks the UI, a running program can be paused with the new **Interrupt** toolbar button (`F6`; the status then shows `Interrupted @ line N`), and the toolbar only offers the debug actions valid in the current state (Step/Next/Continue while paused, Interrupt while running, Stop while a session is active). GDB console messages appear in the console with a `[gdb]` prefix.
- Breakpoints in any file of the workspace: each tab keeps its own breakpoints, including `.include`/`%include` files, and toggling one while debugging takes effect at once. A breakpoint GDB cannot set is reported in the console with its file, line, and GDB's reason. Breakpoints follow a renamed file and are cleared when another folder is opened. When the program stops in another file, the debugger opens or switches to that file's tab; a stop with no source shows `Paused @ 0x… (no source)`, or `Interrupted @ 0x… (no source)` after Interrupt.
- Folder workspaces with recursive assembly file tree (`.s`, `.S`, `.asm`, `.inc`), Explorer sidebar (`SectionWorkspace` typography), inline Open Folder / New File / Rename prompts, optional native folder picker (`zenity`/`kdialog`), and CLI `asm-ide [folder|file]` startup.
- Multi-tab editor with dirty tracking, atomic file saves (`Ctrl+S`), tab switching/closing (`Ctrl+W`, `Ctrl+N`), and session restore (`session.json`).
- Per-project `.asmide.json` configuration (`assembler`, `entry_file`, `include_paths`, `args`, `extra_asm_flags`, `extra_link_flags`, `link_libc`) and 4 x86-64 starter templates (`gas-start`, `gas-main`, `nasm-start`, `nasm-main`) with static non-PIE debug defaults.
- Draggable horizontal and vertical resizable split panes across Explorer, Editor, Inspector, and Console.
- Persistent Intel / AT&T syntax-flavor indicator in the toolbar and status bar.
- 5 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom JSON theme loading from `~/.config/asm-ide/themes/<id>.json`, and partial per-token `theme_overrides` in `config.json`.
- Live Settings modal (`Ctrl+,` to toggle, `Escape` to close) with same-frame preview, per-token hex color editing, reset-to-defaults, and atomic persistence to `$XDG_CONFIG_HOME/asm-ide/config.json`.
- Independent typography settings (`family`, `size`, `line_height`) for all 7 IDE regions (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), asynchronous Linux `fc-list` font discovery, and bundled `Go` / `Go Mono` fallbacks.
- Accessibility controls: global `ui_scale` (`0.75–2.5`), configurable `focus_ring_width_dp` (`1–4 dp`), and polarity-preserving `high_contrast` mode.
- Modular `cmd/asm-ide/` entry point and headless `internal/{config,lang,toolchain,debug,app}` packages with a race-checked test suite (`make test-race`).
- User documentation for configuration (`docs/configuration.md`) and theming (`docs/theming.md`).
- Initial Go + Gio x86-64 Assembly IDE proof-of-concept (`as`/`nasm` + `ld` ELF64 builder, GDB instruction stepper, live registers, decoded `RFLAGS`, live stack view, and `gvcode` syntax-highlighted editor with breakpoint/`RIP` gutter).
- V1 architecture & customization design specification (`docs/superpowers/specs/2026-12-20-asm-ide-architecture-design.md`).
- Project guidelines and documentation standards (`AGENTS.md`, `README.md`).

### Changed
- UI icon glyphs (toolbar Run/Debug/Stop, Explorer refresh/cancel/folder chevrons, tab close/new/dirty dot, Settings arrows/steppers, and changed-register marker) now render as vector Material Design icons via Gio `widget.Icon` instead of font glyphs, avoiding missing-glyph boxes.
- Built-in theme colors adjusted to meet WCAG 2.2 contrast; a test now enforces it.
- The debugger stops at the program entry point (`_start`) with GDB `starti`, so programs without a `main` start at their first instruction. GDB now runs over MI3 with asynchronous execution (`mi-async on`) instead of MI2.
- The GDB integration tests pass on GDB 12.1 through 18.1 (Ubuntu 22.04 and 24.04, Debian bookworm and trixie, Alpine 3.19, Fedora 42, Arch), and on programs built with NASM. Breakpoints inside `%include` files need NASM 2.16 or newer; NASM 2.15 writes no line table for them.
- Run output now appears on one terminal as the program writes it, with stdout and stderr interleaved in order and each line prefixed `│`. A prompt without a trailing newline shows immediately.
- `toolchain.run_timeout_sec` accepts `0`, meaning no time limit (the default stays `5`), so a program waiting for input is not killed.

### Removed
- The separate stdout and stderr output lines of Run: both streams now share the one program terminal.

### Fixed
- `Run Testcases` passes the project's `args`, can be ended with `Stop`, and accepts `"tests_dir": "."`; long lines in its verdicts are cut to the text around the difference.
- `--headless` and `--dump`: stdin comes from a file, so reading past its end returns 0 every time; `--until-exit` goes straight to the exit (including `int 0x80`) and keeps the program's output; a rejected resume is reported at once.
- `--grade` grades symlinked and upper-case file names, prints the whole build log of a failed build, and cleans up on `Ctrl+C` or `SIGTERM`.
- `Run`, `Run Testcases` and `--grade` kill the processes a program leaves running when it ends.
- The size report no longer lists the linker's own symbols.
- Watchpoints on registers or `$` variables (such as `$rsp`) are rejected instead of silently becoming slow software watchpoints; any expression GDB downgrades to a software watchpoint is removed with an error, so the `N / 4 DR` badge counts hardware watchpoints only.
- Crash explainer now tells execute faults (fault address equals RIP) from data faults: a jump or `ret` into `.rodata` or to address 0 is reported as such, and `---p` guard pages are reported as inaccessible instead of as non-executable.
- Memory writes, register, flag, SIMD lane edits and Set Next Instruction now refresh Stack and Disassembly, drop stale instruction boundaries, keep the original signal/syscall/crash context, and no longer re-log the stop in the Console.
- Syscall catch toggle ignores presses while a previous toggle is in flight, and the register edit control appears only for registers the engine can write.
- Accepting a completion on any line after the first no longer inserts the text at the start of the file, and accepting one now updates syntax colors and the tab's unsaved marker at once.
- Completion no longer opens inside string literals such as `db "hello"` or after a closed `%include "lib.inc"`; typing `mov r` lists `rax`–`rsp` before `r8`–`r15`.
- Hover cards, Signature Help, and the completion popup size to their content instead of covering the editor.
- `Escape` dismisses Signature Help until the caret or text changes, instead of the help reappearing on the next frame and swallowing later `Escape` presses.
- Pressing `Enter` in the Find bar selects the first match before moving to the next one; the Find bar's close button shows `×` instead of a missing-glyph box, and match highlights are no longer rebuilt on every frame.
- Open Folder, New File, Rename, and Save As prompts switch the Explorer back to Files, so they are visible when opened from Outline or Search.
- Hover docs and Signature Help show correct operand forms: AVX-512 and APX instructions list `zmm`/`k`/`r64` operands instead of `reg0`/`reg1`, common instructions such as `add` and `xor` are no longer tagged as APX, and `mov` leads with everyday forms like `MOV r/m64, imm32` instead of control-register forms.
- The static syscall hint no longer labels a `syscall` after `cpuid`, `rdtsc`, or `rdtscp`, which overwrite `rax`.
- Hovering and completion no longer read every workspace file from disk on each use; the file list is cached and refreshed when the workspace changes.
- Workspace Search returns results in a stable file order, and opening another folder clears search results, References, and a stale "Debug stopped" status instead of showing results from the previous folder.

- A `config.json` that fails to parse is kept as `config.json.corrupt-<time>` instead of being overwritten by the next settings change.
- The **Console** now follows new output while it is scrolled to the bottom. Before, once the log filled the pane, new lines (including program prompts) landed below the visible area. Scrolling up to read older output still keeps your place.
- Tabs in GDB and program output show as spaces (8-column stops) instead of a missing-glyph box.
- The current-line arrow and highlight disappear while the program runs, instead of staying on the last stop line.
- The status bar's `Ln`/`Col` no longer lags behind the caret after a fast burst of arrow keys.
- Renaming the file being debugged keeps the stop marker on it, and **Restart** still rebuilds it.
- Typing or pressing `F9` right as the debugger stopped in another file could put the edit or breakpoint into that file's tab, and a later save would overwrite it on disk. Edits and breakpoints now always go to the file shown in the editor.
- **Restart** (`Ctrl+Shift+F5`) after the debugger stepped into an included file rebuilt that file instead of the program being debugged. It now rebuilds the program, including unsaved edits in its tab.
- The **Program Input** row is enabled only once the program has a terminal; a line typed while the debugger was still starting was lost.
- Program arguments containing spaces or shell characters (such as `$` or `*`) reach the program unchanged on GDB 12 to 16, where they were split at spaces. Launching no longer depends on your login shell: GDB starts the program through `/bin/sh`, and the program still sees your own `SHELL` value.
- Restarting a debug session while the previous one is still starting stops it and logs `[debug] restart ignored while busy` (also when a Run is still executing) instead of doing nothing silently.
- Output a debugged program wrote without a trailing newline could be lost; it now goes to the program's terminal instead of GDB's output.
- Closing a tab (`Ctrl+W` or `×`), opening another folder, or closing the window no longer discards unsaved edits silently: a prompt offers **Save**, **Discard**, or **Cancel** (`Escape`). Scratch buffers have no file, so for them the prompt offers only Discard or Cancel.
