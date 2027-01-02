# QEMU Machine Debugging Implementation Plan

> Planning document only. Nothing here is implemented. Part 1 and Part 2 ship separately; Part 2 starts after Part 1 is merged.

## Goal

Let Ayra users write code that runs directly on the machine. In **Part 1**, a project marked as a boot sector or a kernel is built, booted in `qemu-system-x86_64` and debugged with the normal panels, plus a Screen tab and the CPU's control registers. In **Part 2**, Ayra connects to a machine the user started, such as a Linux kernel or an OS built with `make`.

Done for Part 1: with a folder holding `boot.asm` and `{"machine": "boot-sector"}`, F5 stops on the first line of the boot sector. The user can then step from 16-bit to 64-bit code with correct disassembly, see BIOS and serial text in the Console and VGA text in the Screen tab, and is shown the instruction that caused a triple fault.

## Context

**What exists**

- `LaunchSpec` (`internal/debug/debug.go`) starts a local process, or serves an rr recording and attaches with `-target-select extended-remote` (`internal/debug/replay.go:243-265`). `serveReplay` (`replay.go:449`) already starts a server in its own process group, which `kill` and `teardown` end through `s.rr` (`gdb_mi.go:216`, `:771`).
- A session that must stop at the ELF entry uses `stopAtEntry`, `runToEntry` and `entryBP` (`gdb_mi.go:600-640`). The entry address comes from `/proc/<pid>/auxv`.
- `snapshot` (`gdb_mi.go:2262`) assumes 64-bit Linux: it reads `rip`/`rsp`, 8-byte stack slots, `/proc/<pid>/maps` (`:2402`), and auxv (`:2342`).
- Disassembly is always GDB's (`internal/debug/disasm.go`). `x86asm` is already used with a mode argument in `internal/toolchain/cfg.go:121`.
- All assemblers go through `buildELF64` (`internal/toolchain/gas_linux.go:62`), which emits ELF64 and links with `ld`.
- `.ayra.json` is `ProjectConfig` (`internal/workspace/project.go:45`). It reaches a build in `prepareBuildLocked` (`internal/app/run_actions.go:190`), which feeds both Run (`RunBuildAndExec`) and Debug (`startDebug`, `internal/app/debug_actions.go:145`).
- rr tests sit behind a build tag and run through `scripts/rr-test.sh`, because `make ci` fails on a skipped test.

**Verified rulings** (probed 2027-01-01 with QEMU 11.1.3, GDB 18.1, GAS, NASM, Clang; throwaway scripts, no repo code). They come from this one pair of versions; step 2 rechecks the ones the engine depends on.

1. `.code16` assembled as **ELF64**, linked at `0x7c00` and flattened with `objcopy -O binary`, boots in `qemu-system-x86_64`. One GDB session follows it through 16, 32 and 64-bit code. GAS and Clang gave identical bytes; NASM with `-f elf64` works too. An ELF32 symbol file fails to attach ("Remote 'g' packet reply is too long").
2. NASM's `-f elf64` rejects `org 0x7c00`, which most boot-sector tutorials contain.
3. GDB decodes 16-bit code as 32 or 64-bit, even after `set architecture i8086`. `x86asm` in modes 16 and 32 agreed with `objdump` on the length of all 80 test instructions, including `lgdt`, `lidt`, `rdmsr`, control-register moves and far jumps. Only some spellings differ (`pushf` for `pushfl`).
4. `monitor info registers` takes 0.3 ms and prints each segment's base and descriptor flags, plus GDT, IDT, CR0–CR4 and EFER. Bit 21 of the CS flags (L) means 64-bit and bit 22 (D) means 32-bit. The text arrives as `@` records, which `captureConsole` drops today (`gdb_mi.go:1882`).
5. With a non-zero CS base, `$rip` is only the offset. GDB then loses the source line, reports a breakpoint as a plain `SIGTRAP`, and **stays on that breakpoint forever** when continued.
6. `-exec-next-instruction` steps *into* a call in 16-bit and 32-bit code. `-exec-finish` went to a wrong address in 32-bit code.
7. With `-no-reboot -no-shutdown`, every way a machine ends (triple fault, debug exit, keyboard-controller reset, power-off) reaches GDB as a `SIGQUIT` stop, and continuing after it hangs. After a triple fault `rip` is the faulting instruction, and with `-d cpu_reset` the line `Triple fault` is already in QEMU's log at that stop (5 of 5 runs, and 10 of 10 in the review). The debug exit and the keyboard-controller reset do not log it; for a power-off this was not checked. The last two endings were measured in the review.
8. QEMU accepts a listening Unix socket by file descriptor (`-chardev socket,fd=N,server=on,wait=off`), so there is no startup race. In Go this needs `SetUnlinkOnClose(false)`: closing the listener otherwise deletes the socket file before GDB connects.
9. With `-machine graphics=off`, SeaBIOS copies `int 10h` text to the serial port. `-serial <pty>` works in both directions. SeaBIOS also sends ANSI escape sequences, which the Console does not handle.
10. `monitor xp /1000wx 0xb8000` returns the 80×25 text screen from physical memory in 2 ms, whatever the paging state.
11. `-kernel` boots an ELF64 file only if it has a PVH note; otherwise QEMU exits with "Error loading uncompressed kernel without PVH ELF Note". The PVH entry is 32-bit code.
12. `isa-debug-exit` does not end QEMU under `-no-shutdown`; see ruling 7. `monitor quit` then does (GDB answers `^done` and the connection drops), with status `(value << 1) | 1` (33 for the value 16). Without `-no-shutdown`, GDB prints the exit code but sends no `*stopped,reason="exited"`, which `exitEvent` needs.
13. QEMU reports process ID 1, so reading `/proc/<pid>` would describe the host's init process.
14. The QEMU installed on the development machine supports no display window (`-display help` lists only `none`).
15. The installed Linux kernel booted with `-kernel` and accepted a GDB connection. **Not tested:** kernel symbols, kernel breakpoints, and interrupting it while it runs.
16. One step on `int 0x10` lands inside the BIOS. `nextMI` turns Next into a single step for everything `isCall` does not know (`counted_step.go:329`, `:359`), which includes `int` and the 16-bit far call `9a`.
17. Under a non-zero CS base GDB ignores breakpoint conditions: `$ax == 3` stopped at `ax = 1`.
18. `-target-detach` is refused while the machine runs. After an interrupt it works, and QEMU keeps running.
19. The BIOS loads only the first 512 bytes; data after them reads as 0. `int 0x13` for four sectors failed (carry set, error `0x0c`) on a 518-byte image and worked once the image was padded to 1.44 MB.
20. A single step on `hlt` returns at once with interrupts enabled. With them disabled it does not return until the machine is interrupted.
21. NASM's line table also has rows for `db`, `times` and `dw`, so a row starts an item but not always an instruction.

## Decisions

- (user) Option 3: Ayra runs the machine first; connecting to an existing machine is the second part.
- (user) Screen output: BIOS and serial text go to the Console, and a Screen tab draws the 80×25 text screen at each stop.
- (default) `qemu-user` is left out. It offers no boot, control registers or devices, and has no watchpoints.
- (default) The setting is `"machine": "boot-sector"` or `"kernel"` in `.ayra.json`. An unknown value gives a warning and is ignored, as for `assembler`.
- (default) Everything is built as ELF64 and flattened, because of ruling 1. There is no 32-bit build.
- (default) QEMU's options are fixed in code. A project file is untrusted (`project.go:55`), so it cannot add any.
- (default) Software emulation (TCG), not KVM: no breakpoint limit, no `/dev/kvm` permission, the same behavior everywhere.
- (default) 16 and 32-bit code is decoded with `x86asm`. 64-bit code keeps GDB's text, so existing output does not change.
- (default) `Snapshot.RIP` becomes the **linear** address (CS base + offset) in machine sessions, so breakpoints, the Disasm marker and source lines agree. The `RIP` and `RSP` register rows keep the raw values.
- (default) Step Out, call frames and ABI checks are off in 16 and 32-bit code, with a reason shown. They are not guessed.
- (default) The connect address (Part 2) is typed by the user and never read from `.ayra.json`.
- (default) `make qemu-test` arrives with the first QEMU test, in step 2, and a CI workflow runs it for pull requests that touch the engine or the machine build.

## Steps: Part 1, Ayra runs the machine

Each step is one commit and leaves `make ci` green. Run the `use-modern-go` skill once before editing Go files. Tests use testify.

### 1. Build a bootable image

- `internal/workspace/project.go`: add `Machine string` (`json:"machine,omitempty"`). `NormalizeProjectConfig` accepts `""`, `"boot-sector"` and `"kernel"`. If `link_libc` is also set, warn and turn it off.
- `internal/toolchain/toolchain.go`: add `BuildRequest.Machine` and `BuildResult.ImagePath`.
- Create `internal/toolchain/machine_linux.go`:
  - Two embedded linker scripts. `boot-sector` puts `.text`, `.rodata` and `.data` in one section at `0x7c00`, then `.bss`. `kernel` starts at 1 MiB with `.note.pvh` first. Both discard `.note.gnu.*`, `.comment` and `.eh_frame`. Use a `PHDRS` entry with read+execute flags for the boot sector, to avoid `ld`'s RWX warning without a flag that older versions reject.
  - `flattenImage` runs `objcopy -O binary` and checks that bytes 510–511 are `55 AA`. If not, the build fails with "the BIOS will not boot this: bytes 510 and 511 must be 55 AA".
- `buildELF64` (`gas_linux.go`): with `Machine` set, pass `-T <script>` before `ExtraLink`, unless `ExtraLink` has its own script (`-T x`, `-Tx` or `--script=x`), and call `flattenImage` for a boot sector. Run the linker in the project folder for machine builds: today it has no working directory (`gas_linux.go:197`), so a project's own `kernel.ld` would not be found.
- When NASM reports `org` in a machine build, append a hint to the build log: "remove `org`: Ayra links boot sectors at 0x7c00".
- Pad the image with zeros to 1.44 MB, so that disk reads past the program's end succeed (ruling 19). When the program itself is larger than 512 bytes, log: "the BIOS loads only the first 512 bytes: load the other N bytes with int 0x13". Otherwise a beginner gets silent zeros.
- Tests: `project_test.go` for each value and the `link_libc` conflict. `machine_linux_test.go` builds a fixture with all three assemblers and checks size, signature, entry address, missing signature, a project's own linker script, the `org` hint, that data after byte 512 is kept, and the padding and its message.
  `go test -tags novulkan ./internal/workspace/ ./internal/toolchain/`

### 2. Start QEMU and attach

- Create `internal/debug/machine.go`:

  ```go
  // MachineSpec makes a session debug an emulated PC instead of a process.
  type MachineSpec struct {
  	Image string // flat disk image the BIOS boots; "" boots BinaryPath as a PVH kernel
  }

  // QEMUArgs returns the arguments that boot m with its first serial port on the
  // terminal serial. It is used as is for Run.
  func QEMUArgs(m MachineSpec, binaryPath, serial string) []string
  ```

  Base arguments: `-nodefaults -no-user-config -accel tcg -machine pc,graphics=off -m 128M -vga std -display none -nic none -no-reboot -device isa-debug-exit,iobase=0xf4,iosize=4 -serial <tty>`, then `-drive file=boot.img,format=raw` or `-kernel`. File names are relative and QEMU runs in the build folder, so a comma in the path cannot add options. Debug adds `-no-shutdown -S -d cpu_reset -D qemu.log -chardev socket,id=gdb,fd=N,server=on,wait=off -gdb chardev:gdb`.
- `LaunchSpec.Machine *MachineSpec`, documented like `ReplayTrace`: `Args`, `WorkDir`, `StdinPath`, `StopAtMain` and `RecordMaxInsns` are ignored, and `TTY` becomes the serial port. Setting `ReplayTrace` too is an error.
- `gdb_mi.go`:
  - Rename `rr`, `rrPipes` and `rrIO` to `server`, `serverPipes` and `serverIO`. One server process per session stays the rule, so `kill` and `teardown` need no second path. Also update `atUnreportedEnd` (`replay.go:375`).
  - In `Start`, the three `!replay` launcher branches become `local := !replay && spec.Machine == nil`. GDB runs in the build folder, so it can use the short socket name.
  - Add `s.attachMachine`: create the socket with `net.ListenUnix` inside the private build folder, call `SetUnlinkOnClose(false)`, pass its `File()` through `cmd.ExtraFiles`, start QEMU under `killMu` as `serveReplay` does, close Ayra's listener and its copy so that a dead QEMU is noticed, then `-target-select extended-remote gdb.sock`. A folder path too long for a socket (about 108 bytes) gets its own error message.
  - Set `stopAtEntry` and give `runToEntry` the address where the machine starts this code, instead of auxv: `0x7c00` for a boot sector, and the address in the PVH note for a kernel. The ELF header's entry can differ from the note, and the session would then run without ever stopping. Recognize that stop by its address too, because a user breakpoint on the same line is reported under its own number.
  - Forward QEMU's stderr as output. If QEMU exits without an exit event, report its last message and end the session.
  - **When the machine ends:** a `SIGQUIT` stop in a machine session means it shut down. If `qemu.log` holds `Triple fault`, publish the stop with `StopReason` `"cpu-reset"`. Otherwise set `s.ended`, so that the dropped connection is not taken for a failed command (`gdb_mi.go:535`), send `monitor quit`, wait for QEMU for a bounded time, and emit `EventExited` with its exit status. No log reader and no automatic interrupt are needed.
  - **Recognize the shutdown first.** In `runEvents`, check for the `SIGQUIT` stop before `stopAtEntry` and before `takeOwnStop` (`gdb_mi.go:593`), which would hand it to a waiting `runToTemp` or `stepBatch` unseen. Then release such a waiter with `takeOwnStop("")`: for both, an empty record already means that no stop is theirs to publish. A released waiter must not resume the machine; the event worker alone publishes the shutdown.
  - **Reap QEMU once, and keep it killable until then.** `kill` and `teardown` rely on the server not being waited for yet, because the zombie keeps its process ID from being reused (`gdb_mi.go:774`). The shutdown path therefore leaves `s.server` set while it waits, so that Stop can still kill QEMU. It waits for `serverIO`, which ends when QEMU closes its stderr, and kills the group on a timeout. Then, under `killMu`, it sets `serverReaped` and calls `Wait`, which returns at once. `kill` and `teardown` skip the signal, and `teardown` the `Wait`, when `serverReaped` is set; `teardown` still closes the pipes. `teardown` cannot overlap this path, because the event worker runs both.
- `Makefile:61` and the `build-tags` of `.golangci.yml`: add `qemu`, so `make ci` compiles and lints the tagged tests from this commit on.
- `scripts/qemu-test.sh` and `make qemu-test`, modeled on `rr-test.sh`: containers covering the oldest and newest QEMU and GDB that current distributions ship. It fails on a skipped test or an unexpected version, as `rr-test.sh` does. Add a workflow modeled on `.github/workflows/gdb-matrix.yml`, for pull requests that touch `internal/debug`, `internal/toolchain` or the script.
- **Recheck before step 3:** on the oldest pair, probe rulings 5, 6, 7 and 17, attaching by the relative socket name, and whether GDB lists CR0–CR4 and EFER as registers. Record the results as rulings. If a version differs, revise steps 3 and 5 before writing their code.
- Tests: unit tests for `QEMUArgs` and the refused combinations. `machine_qemu_linux_test.go` with `//go:build qemu`: entry stop for both kinds and all assemblers; exit status through `isa-debug-exit`, and 0 after a power-off; a triple fault by Continue and by Step; `Stop` during startup, while running and during the wait after a power-off leaves no QEMU process or open pipe; a build folder whose path contains a comma, and one that is too long; a kernel whose PVH address differs from its ELF entry; a missing `qemu-system-x86_64`; the PVH error text.

### 3. Read the CPU state

- In `machine.go`, add the result to `Snapshot` as `Machine *MachineState`, nil for every other session:

  ```go
  // MachineState is what an emulated CPU adds to the registers of a program.
  type MachineState struct {
  	Bits      int  // 16, 32 or 64: how the CPU decodes the current instruction
  	Protected bool // CR0.PE
  	Segments  []Segment         // CS, SS, DS, ES, FS, GS with base and limit
  	GDT, IDT  Segment
  	Control   []ControlRegister // CR0, CR2, CR3, CR4, EFER with named bits
  	Screen    []uint16          // 80×25 character and attribute cells; nil if unreadable
  }
  ```

- CR0–CR4 and EFER are ordinary GDB registers, so they join the existing register read (`scalarRegsCommand`). If step 2 finds a version without them, take them from the monitor text instead. Only segments, GDT and IDT come from the monitor text, through the pure `parseInfoRegisters(text string) (MachineState, error)`, which accepts the 32-bit and the 64-bit layout. `ControlRegister` and its field decoding are reused from `fpstate.go`.
- `Bits` is 64 only when long mode is active (EFER.LMA) **and** the L flag of CS is set. Otherwise the D flag chooses between 32 and 16.
- `captureConsole` also collects `@` records while it holds the connection (`gdb_mi.go:1882`).
- `snapshot` for machine sessions: read the state first, set `RIP` and `RSP` to linear addresses, and leave `SyscallCall`, `Frames` and `Crash` empty. Read stack slots of `Bits/8` bytes and add `Snapshot.WordSize`, 0 meaning 8.
- `ensureInferiorPID` returns 0 in machine sessions. This one guard keeps every reader of `/proc`, now and later, away from the host's process 1 (ruling 13).
- Keep raw and linear addresses apart. Read the stack at the linear address, not at `"$rsp"` (`gdb_mi.go:2411`). Keep the raw stack pointer for GDB conditions, which compare `$rsp`. In the Memory panel, `rip` and `rsp` must use the snapshot's linear fields before the register rows (`internal/app/memory.go:60`).
- If the monitor command fails, show the 64-bit view with a note in `FramesReason` rather than failing the stop.
- Tests: table tests with captured text for real mode, CR0.PE set before the far jump, 32-bit, the L flag set without EFER.LMA, and 64-bit. QEMU tests check `Bits` at each mode change, the first screen cells, and one program whose CS and SS bases are both non-zero.

### 4. Decode 16 and 32-bit code

- Create `internal/debug/machine_disasm.go`:
  - `loadLineTable(binPath string)` reads address → file:line with `debug/elf` and `debug/dwarf` from the standard library, through `internal/elfsafe` as `loadELFSymbols` does. Each row starts an instruction or a data item, which gives a safe place to begin decoding.
  - `decodeWindow(mem []byte, addr uint64, bits int, flavor string, …) []DisasmLine` uses `x86asm.GNUSyntax` or `IntelSyntax` and appends `<symbol+offset>` to branch targets, as GDB does. Bytes that do not decode become one `(bad)` line each, and decoding starts again at the next row of the line table.
- `disassembleAround` uses it when `Bits != 64`. `Snapshot.File` and `Line` come from the line table when `Bits != 64` or the CS base is not 0.
- `isInstructionStart` accepts line-table addresses and lines of the last window in machine sessions. A breakpoint on a data row is harmless, because QEMU does not patch memory. It does not use `knownInsns`, because boot code loads other code over old addresses.
- **Stops outside the program**, such as Pause while `int 0x16` waits for a key, have no line-table rows. `File` and `Line` stay empty, decoding starts at the linear `RIP` with no lines before it, and the status says "stopped in the BIOS" for addresses from `0xF0000` to `0xFFFFF` and "stopped outside your program" elsewhere.
- Tests: decode fixtures compared with `objdump -w -m i8086` and `-m i386`; bytes that do not decode; line lookup for GAS, NASM and Clang; `ExplainBranch` accepts the `jz`-style names `x86asm` prints. QEMU tests: every stop from entry to 64-bit code has the right line and text; Pause during `int 0x16` shows the BIOS, and Continue returns to the program.

### 5. Make stepping reliable

- In `runExec` (`gdb_mi.go:1201`), for machine sessions:
  - The workarounds below must also be harmless where GDB behaves correctly, since versions may differ. They act on the address of a stop, not on the GDB version.
  - **Next** in 16 or 32-bit code runs to a temporary breakpoint after the instruction for near and far calls and for `int n`. Otherwise Next on `int 0x10` would leave the user inside the BIOS. Its condition is that the raw stack pointer is at least its value before the call, for recursive functions; `ret n` ends higher. The engine checks it, not GDB, which ignores conditions under a non-zero CS base (ruling 17): when it is false, leave the breakpoint as described next and run on.
  - **Breakpoint under a non-zero CS base:** disable the breakpoints at the linear address, step once with `ownStop`, enable them, then resume. `runToTemp` (`trap_flag.go:126`) shows the pattern.
- **Stops under a non-zero CS base:** a `SIGTRAP` at the linear address of a breakpoint becomes `breakpoint-hit`. GDB has ignored the condition there, so the engine evaluates it and resumes if it is false. Without this, an ASSERT that holds would be reported as failed (`internal/app/debug_actions.go:596`). Logpoints and traces cannot print there: resume, and say so once in the Console.
- `runPastFlagInsn` skips only its `pastFlagInsn` branch, because QEMU does not step with the trap flag. Its `rep` handling must stay, or Next on `rep stosd` needs one press per repetition. `runToTemp` compares the linear address when the stop names no breakpoint. In that case it must also delete its breakpoint: today it skips that once `reached` is true, because GDB deletes a temporary breakpoint it reports (`trap_flag.go:144`). A breakpoint left behind would hold the next Continue (ruling 5). The same applies to the temporary breakpoints in `s.tempBPs`.
- **After a shutdown stop**, every resume returns `ErrMachineReset` ("the CPU has reset after a triple fault: restart to boot again").
- **Typed GDB commands** bypass `runExec` (`gdb_mi.go:1134`). In machine sessions, a typed `continue` goes through `Continue()`. Other typed resume commands, and counted steps such as `stepi 5`, are refused outside 64-bit code with a reason. All are refused after a shutdown stop.
- **Step on `hlt`** with interrupts disabled would look like a hang (ruling 20). Before such a step, log that only Pause returns from it. Document that timer and keyboard interrupts do not arrive while single-stepping.
- `SetNextInstruction` and writes to `rip` convert linear addresses back to offsets.
- Clear refusals, each naming the reason: syscall catchpoints, Continue Until Syscall and Exit, Rec, Record and Replay. Continue Until Call and Step Out are refused only outside 64-bit code.
- Tests (QEMU): next over near calls in all three modes, a far call, a recursive call (also with CS = `0x07c0`), `int 0x10` and `rep stosd`; no temporary breakpoint is left after any of them; a triple fault and a power-off inside a called function during Next, and during a counted step in 64-bit code; a step on `hlt` with interrupts on, and off followed by Pause; continue twice past a breakpoint with CS = `0x07c0`; a condition and an ASSERT there, both true and false; resume commands after a triple fault, from the buttons and typed; interrupt an idle `hlt` loop; `pushf` stepped in 64-bit code pushes no TF; a watchpoint hit; each refusal.

### 6. Connect it to the app

- `prepareBuildLocked` copies `proj.Machine` into the request. Scratch tabs never have it.
- `startDebug` fills `LaunchSpec.Machine` from `br.ImagePath`. If QEMU is missing, the status says "QEMU not installed" and the log names the package, like the rr message at `debug_actions.go:225`.
- `RunBuildAndExec` runs `qemu-system-x86_64` with `QEMUArgs` through `toolchain.RunConsole`, in the build folder and without the processor-time limit, because an OS idles until stopped. When QEMU ends, log that the machine reset or powered off, and that Debug shows where.
- `RunTestcases`, Record and Replay, `--headless` and `--grade` refuse a machine project with one sentence. Otherwise they would run boot code as a Linux program. `--grade` does not read `.ayra.json` today (`internal/headless/grade.go:166`), so it needs that check added.
- `internal/app/console.go`: for machine consoles only, strip ANSI escape sequences, including one split between two reads.
- `internal/toolchain/doctor.go`: add `qemu-system-x86_64`, optional for "boot sectors and kernels". Update `TestDoctorOrder`.
- Tests: app tests with the fake engine for spec, status texts and refusals; table tests for the escape filter. A QEMU app test debugs a project folder end to end and reads the serial text from the log.

### 7. Show it

- Create `internal/ui/panels/screen_view.go` and `inspectorTabScreen`. The item appears in the inspector's More menu (`inspector.go:1418`) only in machine sessions, with a `focus.screen` command.
- `internal/app` turns the cells into 25 ready strings once per stop, using `charmap.CodePage437`. `golang.org/x/text` is already in `go.mod` as an indirect dependency and becomes a direct one. The tab uses the theme's text color and the `console` font, so contrast stays covered by the existing tests. Copy works as in the other tabs.
- Below the flags, a CPU section shows the mode ("16-bit real", "32-bit protected", "64-bit long"), CS and SS with their bases, and the control registers, drawn with `layoutFPControlRow` (`simd.go:424`).
- `stack_view.go` lays out rows (`:92` assumes 8-byte slots) and prints values by `WordSize`. Editing and guarding a slot are off when it is not 8, because both write or watch 8 bytes.
- Tests: panel tests for tab visibility and labels. Add a machine scenario to `frameScenarios` (`shell_bench_test.go:37`) and keep its allocation budget. `make perf`, then `make bench-compare`.

### 8. Documentation

- Create `docs/bare-metal.md`: the setting, a boot sector and a kernel for GAS and NASM, loading more sectors, leaving out `org`, serial input and output, the Screen tab, the exit device, triple faults and the limits. A test builds the documented programs, so they cannot go stale.
- Update `docs/configuration.md`, `docs/debugging.md`, `docs/headless.md`, `docs/install.md`, `docs/shortcuts.md`, the lists in `AGENTS.md`, `README.md` (one line) and `CHANGELOG.md`.
- `docs/tech-debt.md`: logpoints and traces do not print under a non-zero CS base; the static Disasm tab decodes 16 and 32-bit code as 64-bit; the screen is text mode only and updates at stops.

## Steps: Part 2, connect to your own machine

### 9. Check a real Linux kernel first

- Build a small kernel with debug information outside the repository, boot it with `nokaslr`, and record as rulings: time to load `vmlinux` in GDB and in `loadELFSymbols`; breakpoints at `start_kernel` and in `entry_64.S`; stepping, interrupting and continuing; behavior under KVM.
- **Decision point:** if loading takes more than 5 seconds or exceeds the limits in `internal/elfsafe`, revise step 10 before writing code.

### 10. Connect to Machine

- `MachineSpec.Connect string`: when set, no QEMU is started and `BinaryPath` only supplies symbols.
- `ParseMachineAddress(s string) (string, error)` accepts `host:port` or the absolute path of an existing Unix socket, and nothing else. This matters for safety: GDB runs a target that starts with `|` as a shell command. Loopback addresses and Unix sockets connect directly. Any other host needs a confirmation each time: the connection is neither encrypted nor authenticated, and GDB's remote file protocol may let the server read and change the user's files. Step 9 checks what GDB really allows and whether it can be switched off.
- The first stop is wherever the machine was. `Stop` interrupts the machine if it runs, waits for the stop, deletes the breakpoints and detaches, all within one time limit, so the user's machine keeps running and is never killed.
- A `SIGQUIT` stop still means the machine shut down, if the user's QEMU runs with `-no-reboot -no-shutdown`. Without Ayra's log the cause is unknown, so the message says only that. Ayra never sends `monitor quit` here.
- UI: a "Connect to Machine…" command and dialog with the address (default `localhost:1234`) and a symbol file. Both are remembered in the folder state, not in `.ayra.json`.
- Tests: address table including `| cmd`, a leading `-`, spaces and newlines. QEMU tests: connect to a running guest, press Stop both while it is paused and while it runs, and check that it still runs without breakpoints; the connection drops during a session.
- Docs: a Linux section in `docs/bare-metal.md` with the exact `qemu-system-x86_64` command and kernel options from step 9.

## Verification

```bash
make ci           # build, vet, lint, perf, doctor, tests with -race
make qemu-test    # new in step 2: real QEMU in containers, oldest and newest versions
make gdb-matrix   # required after changes in internal/debug (GDB 12–18)
make rr-test      # the renamed server fields are shared with rr replay
make bench-compare
```

By hand, in the built IDE, with the two documented programs:

1. F5 stops on the first line of the boot sector. Step to 64-bit code: source line, disassembly and mode agree at every stop.
2. Text printed with `int 10h` and through COM1 appears in the Console. Text written to `0xB8000` appears in the Screen tab.
3. Load an empty IDT and execute `int3`: Ayra shows the triple fault on that instruction.
4. Stop, restart and close the IDE: `pgrep qemu-system` finds nothing.
5. Debug an ordinary program and an rr replay: nothing looks different.

## Risks

| Risk | How the plan handles it |
|---|---|
| Ordinary and rr sessions regress, because `gdb_mi.go` is shared | Machine behavior sits behind one nil check. `gdb-matrix`, `rr-test` and `qemu-test` must pass after steps 2, 3 and 5. |
| QEMU's monitor text is not a stable interface | One pure parser with captured samples, several QEMU versions in `make qemu-test`, and a fallback that keeps the stop usable. |
| Workarounds rest on how one GDB and QEMU version behave | Recheck on the oldest pair in step 2, before the code that depends on it. |
| A shutdown arrives while the engine waits for its own stop | It is recognized first and releases the waiter. Tested for Next and counted steps. |
| Mixing raw and linear addresses when CS or SS is not 0 | Linear in `Snapshot`, raw only in register rows and GDB conditions. Tests use a program with both bases set. |
| Code between setting CR0.PE and the far jump is still 16-bit | The mode comes from the CS descriptor, not from CR0 (ruling 4). Tested. |
| QEMU processes left behind | Same process group, `kill` and `teardown` as rr, with tests for stopping at each stage. |
| A hostile project folder | Fixed QEMU options, no network device, relative file names, a socket in a private folder, and no address or command from `.ayra.json`. In Part 2, a confirmation for any host that is not this computer. |
| Slower stops | About 2.5 ms more per stop on the development machine, in machine sessions only. |
| Large kernels in Part 2 | Measured first, with a decision point, in step 9. |

## Out of scope

- QEMU's own window, VGA colors, graphics modes, and live screen updates
- UEFI programs, other architectures, more than one CPU, and KVM in Part 1
- C sources, and projects whose build runs `make`, in Part 1. Part 2 covers debugging them, not building them
- Reverse stepping. Recent QEMU versions can record and replay a machine, but this was not tested
- Showing page tables, interrupt logs and devices
- Boot-sector lessons in the Learn tab, and a new-project wizard. Both are good next steps
