# Milestone 10 — Deterministic Replay (rr), MXCSR/x87 Decoders & Source Annotations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Record one run of a program with `rr` and debug the recording forward and backward as often as wanted, show MXCSR and the x87 control and status words as named fields, and turn `WATCH`, `ASSERT` and `LOG` comments in the source into watchpoints, assertions and logpoints.

**Architecture:** `debug.LaunchSpec` gains `ReplayTrace`. With it set, `GDBEngine` starts `rr replay -s 0` itself, attaches with `-target-select extended-remote`, and runs the session in a new `RecordReplay` mode that reuses the Milestone 8 reverse-execution path. The `debug.Engine` interface gets no new method. `internal/app` adds one action, `RecordAndReplay`, which is `startDebug` with a recording step between the build and the launch. The decoders are pure functions over register values the engine already reads. Annotations are parsed in `internal/lang` from comment tokens and compiled in `internal/app` into the existing `debug.Breakpoint` and `debug.WatchpointSpec` types.

**Tech Stack:** Go 1.27.5 (stdlib only, no new module), GNU GDB 12–18 (MI3), rr 5.9.0 / 5.10.0 (optional at run time), GNU `as` + `ld`, NASM 2.16+.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 10: Deterministic Replay & Decoders" (three bullets, no exit check) and the open gate row "`rr replay` over the remote protocol". Annotation and decoder semantics come from the research notes the roadmap is built on (`research_notes/Assembly IDE feature landscape 2/embedded_and_ai.md`, rows "WPMEM / ASSERTION / LOGPOINT" and "Bitfield-decoded register panel"; gitignored, so the facts used are restated in the tasks). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

**Exit check (the roadmap gives none; this plan sets it):** record a program that reads a line from stdin, replay it without typing the line again, run to the end of the recording, reverse-continue to a watchpoint and see the variable's earlier value; MXCSR shows `RC=up` after an `ldmxcsr`; an `ASSERT` comment stops the program where its expression is false. Tasks 2, 3 and 5 each carry their part as a test.

**Deviations from the roadmap and research text:**

- **"Also unlocks `gdbserver` and `qemu-user`"** is treated as a consequence, not a deliverable. The attach code is one function a later `LaunchSpec` field can reuse; no gdbserver or QEMU action, setting or test ships here.
- **`; LOG text ${expr}`** becomes `LOG text {expr}`: the placeholder syntax of the Milestone 9a breakpoint dialog (`debug.CompileLogMessage`), so the IDE has one log-message syntax.
- **Decoders are read-only.** The research suggests click-to-toggle bits; the roadmap says "decoders". Writing MXCSR or FCW stays a GDB-console action.

---

## Global Constraints

- Headless core (`internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty`, `internal/app`, `internal/headless`) MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md rule 1). `internal/debug` and `internal/lang` stay stdlib-only, and `internal/lang` does not import `internal/debug`.
- Never scrape GDB CLI text where MI gives the value. The one exception added here is `info proc mappings` in replay sessions, which has no MI form (same standing as the existing `info record` query).
- Subprocess arguments go directly to `exec.CommandContext` / `exec.Command` (never `sh -c`). The `rr` processes run in their own process group and are killed with it. Trace directories live inside the build's temporary `WorkDir` and are removed by `BuildResult.Cleanup`.
- rr is optional. With rr missing, every existing feature, `make ci` and `ayra-ide --doctor` behave as they do today.
- Never block the Gio frame loop: recording, the replay server start and annotation watchpoint installs run in controller goroutines.
- No hardcoded colors or fonts in panels: `ResolvedTheme` palette and `config.SectionRegisters` / `config.SectionMenu` typography only. A change is never shown by color alone (the `*` marker pattern of the Registers and SIMD tabs).
- Every new user action gets a `CommandID` in `internal/app/commands.go`, a handler in `Shell.dispatch`, and a row in `docs/shortcuts.md` (`TestShortcutsDocMatchesTable`, `TestEveryCommandHasHandler`, `TestPaletteListsEveryCommand`).
- Build and test with `-tags novulkan`. `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`, zero `--- SKIP`) must pass after every task. Tests that need rr carry the build tag `rr` and never skip: they fail with a message when rr is missing, and run through `make rr-test`.
- Before editing `.go` files run the `use-modern-go` skill once for this module (AGENTS.md).
- Record each user-visible change under `CHANGELOG.md` `[Unreleased]` in the task that introduces it. Concise, intent-focused GoDoc on every exported type and function.

---

## Empirically Verified Rulings

Probed on 2026-12-22 in two setups on the same machine (kernel 7.3.6, AMD Ryzen 9 7900X, which is Zen 4: CPU family 25, model 97; `perf_event_paranoid` = 2):

- **Container:** rr 5.9.0 with GDB 16.3 in `debian:trixie` (rootless podman, `--cap-add=SYS_PTRACE --security-opt seccomp=unconfined`, the flags `scripts/gdb-matrix.sh` already uses).
- **Host:** rr 5.10.0 with GDB 18.1, after rr's Zen workaround was switched on (ruling 1).

Rulings 2–11 and 13 were observed in both setups. Seen in the container only: the existing-directory error of ruling 1, the 6.5 s case of ruling 12, and the replay of a `^C` recording in ruling 14. Seen on the host only: rr's signal exit status in ruling 1, and the reverse-step and forward-step details after a crash in ruling 14. No other rr or GDB version was probed with rr. The plain remote transport was also probed with `gdbserver` and GDB 18.1.

1. **rr records here, with one condition.** `rr record -o DIR BIN ARGS…` works as an unprivileged user with `perf_event_paranoid` = 2, with stdin from a pipe or a pty. `DIR` must not exist yet: an existing one is `[FATAL …] Trace directory … already exists.` A finished trace contains a file named `version`.
   - **Exit status.** When the program exits, rr exits with the program's code (3 and 7 observed). When the program dies of a signal, rr kills itself with the same signal (on the host, wait status signal 11 for a segfault and signal 2 for `^C`), so Go's `ExitCode()` is -1.
   - **AMD Zen.** rr 5.9.0 prints two stderr lines before every command, starting `On Zen CPUs, rr will not work reliably unless you disable the hardware SpecLockMap optimization.`, and then works. **rr 5.10.0 makes the check fatal:** `rr record` prints `[FATAL …/PerfCounters_x86.h:449:check_for_zen_speclockmap()] On Zen CPUs, rr will not work reliably unless …`, exits 1, and leaves a trace directory holding an `incomplete` file and no `version` file; `rr replay` of it prints `rr recording terminated abnormally and the trace is incomplete.` With the workaround on (`sudo systemctl start zen_workaround.service`, shipped in the Arch package with `/usr/share/zen_workaround/zen_workaround.py`), rr 5.10.0 records and prints no Zen message.
2. **Server start.** `rr replay -s 0 [--tty FILE] DIR` picks a free port and prints on stderr:
   ```
   Launch debugger with
     'gdb' '-l' '10000' '-ex' 'set sysroot /' '-ex' 'target extended-remote 127.0.0.1:4316' '/t/traces/m-0/mmap_clone_4_m'
   ```
   The line holding `target extended-remote 127.0.0.1:PORT` is the readiness signal. A missing trace prints `rr: Trace file `…/version' not found. There is no trace there.` and exits. Without `-k`, rr exits when GDB detaches or dies.
3. **Attach.** After the engine's usual startup commands, `-target-select extended-remote 127.0.0.1:PORT` emits `=thread-group-started,id="i1",pid="…"`, then `*stopped,frame={addr="0x0000000000401012",func="_start",…},thread-id="1",stopped-threads="all"` **with no `reason` field**, then `^connected`. For a static `_start` program that stop is the first instruction. `gdbserver` produces the same shape. Source breakpoints inserted before the attach are hit.
4. **libc builds.** The attach stop is in `ld.so` (`0x00007f84f845e340 in ?? () from /lib64/ld-linux-x86-64.so.2`). `-break-insert -t main` then `-exec-continue` stops at `main` with `reason="breakpoint-hit"`.
5. **A replay is read-only, and GDB hides it.** `-data-evaluate-expression "$rdi=99"` and `-gdb-set var $pc=…` answer `^done` (the first even echoes `value="99"`), but the register reads back unchanged and rr logs `Attempt to write register outside diversion session`. `-data-write-memory-bytes` answers `^error,msg="Cannot access memory at address 0x403003"`. The engine must refuse writes itself.
6. **Reverse execution needs no `record`.** `-exec-step-instruction --reverse`, `-exec-next-instruction --reverse` and `-exec-continue --reverse` work at once; `info record` says `No recording is currently active.` A hardware watchpoint triggers in both directions (`value={old="2",new="1"}` going backward).
7. **Start of the recording.** `-exec-continue --reverse` to the start gives `*stopped,reason="no-history"`, and repeating it is harmless. A reverse step issued right after the attach also gives `no-history`. **But** after `stepi`, `stepi --reverse` (back at the first instruction, reported as `end-stepping-range`), one more `stepi --reverse` gives `*stopped,reason="exited-normally"` and the session is gone. It depends on the history: after continuing to a crash and reverse-stepping all the way back, the extra reverse step gave `no-history` instead.
8. **End of the recording.** Continuing to the end gives `*stopped,reason="signal-received",signal-name="SIGKILL",signal-meaning="Killed",frame={addr="0x0000000000401074",func="??",…}` (the address after the last `syscall`), whatever the program's real exit code. From there reverse commands work. A further `-exec-continue` gives `exited-normally` with `exit-code="0"`; a further `-exec-step-instruction` gives `exited-signalled,signal-name="SIGKILL"` (rr 5.9.0) or `exited-normally` (rr 5.10.0). Either ends the session with a wrong exit status.
9. **No syscall catchpoints.** `catch syscall` is accepted, then the next resume prints `warning: Error inserting catchpoint 1: Your system does not support this type\nof catchpoint.` and runs to the end.
10. **Process maps.** The pid GDB reports is the recorded one, not a live process, so `/proc/<pid>/maps` is wrong or another process. `-interpreter-exec console "info proc mappings"` works and prints rows such as `0x0000000000401000 0x0000000000402000 0x1000             0x1000             r-xp  /t/p `, including rr's own pages (`/usr/lib/rr/librrpage.so`) and a row with permissions but no file (`0x0000000068000000 0x0000000068200000 0x200000           0x0                rwxp   `). `$_siginfo` is readable.
11. **Program output.** rr writes the recorded stdout and stderr again as the replay passes each `write`. With `--tty FILE` it goes to `FILE`, otherwise to rr's stdout. Replaying a `write` a second time (after going backward) prints it a second time.
12. **Interrupt is coarse.** `-exec-interrupt` during a replayed `-exec-continue` takes effect at rr's next recorded event. In a loop making one system call every 0.18 s the stop came 0.17 s after the interrupt. In a 40-billion-iteration loop with no system call it came 6.5 s later, at the end of the recording. Both stops are `reason="signal-received",signal-name="0"`; the second one replaces the `SIGKILL` stop of ruling 8, so the end of the recording is not recognisable there.
13. **`$_siginfo` must not be read in a replay.** At a `SIGSEGV` stop for a write to address `0x10`, `(int)$_siginfo.si_code` is `11` and `si_addr` is `0`: not the fault's code (1) or address. Worse, **after any read of `$_siginfo`, every reverse command answers `*stopped,reason="signal-received",signal-name="0"` at the same address and never moves** (on the host, four reverse steps in a row, twice; in the container, one reverse step after a crash and seven reverse commands after a breakpoint stop). Reading `$pc` instead has no such effect. So it is the read that does it, not the kind of stop.
14. **A recording that ends in a crash or `^C`.** Both give a valid trace (rr's exit status: ruling 1).
    - Replay stops with `reason="signal-received",signal-name="SIGSEGV"` at the faulting instruction. With `$_siginfo` left alone, the first reverse step answers with the same `SIGSEGV` stop at the same address, and the next ones move back one instruction each.
    - From the fault, `-exec-step-instruction` gives the `SIGKILL` stop of ruling 8 at the fault address, and so does `-exec-continue`. (Corrected during implementation: the `*stopped,reason="exited-signalled",signal-name="SIGKILL"` first noted here for `-exec-continue` appears only after `$_siginfo` was read, which ruling 13 forbids.)
    - `^C` typed on the pty while the program blocks in `read`: replay stops with `signal-name="SIGINT"` after the `syscall`, and the next `-exec-continue` gives the `SIGKILL` stop of ruling 8.
15. **FP control registers.** GDB names them `mxcsr`, `fctrl` and `fstat`, live and in replay. At process start `mxcsr` = `0x1f80`, `fctrl` = `0x37f`, `fstat` = `0x0`. `-data-evaluate-expression $mxcsr` returns flag text (`[ IM DM ZM OM UM PM ]`); the hex comes from `-data-list-register-values x`, which the engine already issues for all registers at every stop.

---

## Review Focus

1. **Reverse-stepping at the first instruction must not end the session** (ruling 7). A learner holding `Alt+F11` reaches it within seconds. → `TestRRReplayStartOfHistoryIsParked` (Task 1).
2. **Stepping forward at the end of the recording must not end the session or report exit code 0** (ruling 8). → `TestRRReplayEndOfRecording` (Task 1).
3. **Stepping backward from a crash must work.** It is the main reason to replay, and the engine's existing crash explainer reads `$_siginfo`, which in a replay disables reverse execution for the rest of the session (ruling 13). → `TestRRReplayCrash` (Task 1). Edits are refused rather than silently dropped (ruling 5) → `TestRRReplayIsReadOnly` (Task 1).
4. **Stop while the program is still being recorded** (blocked on input, or looping) must leave no `rr` or program process, no trace directory and no debug session. → `TestRecordAndReplayStopDuringRecording` (Task 2).
5. **An ordinary comment must not break a debug start.** `; LOGGING is off`, `# assert later` and `; ASSERT that rax is positive` are comments people write. The first two are not annotations; the third is one whose expression only GDB can reject, and it must be reported once, not on every breakpoint change, while the session still starts. → `TestParseAnnotations` (Task 4), `TestAnnotationProblemsDoNotBlockLaunch` and `TestAnnotationRejectedByDebuggerIsDroppedOnce` (Task 5).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/debug/debug.go` | modify | `LaunchSpec.ReplayTrace`, `ErrReplayReadOnly`, `ErrReplayEnd`, `Snapshot.FPControl`, `Snapshot.Breakpoint`, doc comments |
| `internal/debug/record.go`, `record_gdb.go` | modify | `RecordReplay`, `RecordStatus.AtHistoryEnd`, reverse execution allowed in replay, console-capture helper shared with `info record` |
| `internal/debug/replay.go`, `replay_test.go` | create | rr server start, attach, stop normalisation, `info proc mappings` parser, start/end parking |
| `internal/debug/replay_rr_linux_test.go` | create (tag `rr`) | engine tests against real rr |
| `internal/debug/gdb_mi.go` | modify | replay branch in `Start`, write and syscall guards, maps source, kill and reap rr |
| `internal/debug/fpstate.go`, `fpstate_test.go` | create | `ControlRegister`, `ControlField`, MXCSR/FCW/FSW tables and decode |
| `internal/lang/annotations.go`, `annotations_test.go` | create | `Annotation`, `ParseAnnotations` |
| `internal/app/replay.go`, `replay_test.go`, `replay_rr_linux_test.go` (tag `rr`) | create | `RecordAndReplay`, recording step |
| `internal/app/annotations.go`, `annotations_test.go` | create | compile annotations into breakpoints and watchpoint specs, install, report |
| `internal/app/debug_actions.go`, `history.go`, `breakpoints.go`, `app.go`, `commands.go`, `export.go` | modify | replay flag through `startDebug` and `RestartDebug`, replay-aware messages, annotation breakpoints in every sync, `FormatFPControlLine` |
| `internal/config/config.go`, `config_test.go` | modify | `debug.annotations` |
| `internal/headless/headless.go` | modify | annotations off for CLI runs |
| `internal/toolchain/doctor.go`, `doctor_test.go`; `cmd/ayra-ide/main.go`, `main_test.go` | modify | rr as an optional tool |
| `internal/ui/panels/shell.go`, `toolbar.go`, `history.go`, `simd.go` + tests | modify | command handler, replay labels, FP control rows |
| `scripts/rr-test.sh`, `Makefile` | create/modify | `make rr-test` |
| `docs/debugging.md` | create | Record and Replay, FP control rows, annotations |
| `docs/configuration.md`, `docs/shortcuts.md`, `docs/tech-debt.md`, `README.md`, `CHANGELOG.md`, roadmap and architecture specs | modify | setting, command, ceilings, gate and milestone status |

---

### Task 1: Replay Sessions in the GDB Engine

**Files:**
- Create: `internal/debug/replay.go`, `internal/debug/replay_test.go`, `internal/debug/replay_rr_linux_test.go`, `scripts/rr-test.sh`
- Modify: `internal/debug/debug.go`, `internal/debug/record.go`, `internal/debug/record_gdb.go`, `internal/debug/gdb_mi.go`, `Makefile`, `CHANGELOG.md`

**Interfaces:**
- Consumes: `gdbSession`, `runExecWithPrep`, `runReverseExec`, `noteReverseStop`, `queryInfoRecord`, `configureProcessGroup`, `killProcessGroup`, `ProcMap`.
- Produces in `internal/debug/debug.go`:
  ```go
  // ErrReplayReadOnly is returned by every register, flag, memory, SIMD-lane
  // and instruction-pointer write during an rr replay. rr drops such writes
  // while GDB reports success, so the engine refuses them itself.
  var ErrReplayReadOnly = errors.New("an rr replay is read-only: registers, flags, memory and the instruction pointer cannot be changed")

  // ErrReplayEnd is returned by a forward execution command issued at the end
  // of an rr recording, where running on would end the session.
  var ErrReplayEnd = errors.New("end of the recording: step backward, or restart to replay it again")

  type LaunchSpec struct {
      // … existing fields …
      // ReplayTrace is an rr trace directory. When set, the engine serves it
      // with `rr replay` and attaches over the GDB remote protocol instead of
      // starting BinaryPath, which then only supplies symbols. Args, WorkDir,
      // StdinPath and RecordMaxInsns are ignored: the recording holds the run.
      ReplayTrace string
  }
  ```
- Produces in `internal/debug/record.go`: `RecordReplay RecordMode` (after `RecordReadOnly`; `String()` returns `"replay"`) and `RecordStatus.AtHistoryEnd bool`.
- Produces in `internal/debug/replay.go` (unexported, pure):
  ```go
  func rrReplayArgs(traceDir, tty string) []string             // {"replay", "-s", "0", "--tty", tty, traceDir}; no --tty pair when tty == ""
  func parseRRDebugAddr(stderrLine string) (addr string, ok bool) // "127.0.0.1:4316" from the ruling-2 line
  func replayStopReason(stoppedLine string) (reason, signal string)
  func parseInfoProcMappings(text string) []ProcMap
  ```
- New `Snapshot.StopReason` value: `"replay-end"`.
- Behaviour of a session started with `ReplayTrace` (everything else is unchanged):

  | Area | Rule |
  | --- | --- |
  | Start validation | `ReplayTrace` must be absolute and contain a `version` file, else `no rr recording at <dir>`. `rr` is resolved with `exec.LookPath`, else `rr not found on PATH`. |
  | GDB setup | `startupCommands` without `-inferior-tty-set`, plus `-gdb-set sysroot /`. No `-environment-cd`, no inferior arguments, no `startup-with-shell`, no `SHELL` restore. Launch breakpoints are inserted before the attach. |
  | Server | `rr` + `rrReplayArgs(spec.ReplayTrace, spec.TTY)`, own process group. Stderr is read line by line: the line `parseRRDebugAddr` accepts ends the wait (bounded by `ctx`); every other line, before and after, is emitted as `EventOutput`. If rr exits first, `Start` fails with its stderr text. Stdout is emitted as `EventOutput` when `spec.TTY == ""`, discarded otherwise. |
  | Entry | `-target-select extended-remote <addr>`. Without `StopAtMain` its stop is published with `StopReason` `"entry"`. With `StopAtMain` that stop is not published; the engine sends `-break-insert -t main` and `-exec-continue`, and the stop at `main` is the first event. After `^connected` the engine reads `$pc` and `$rsp` once as the recording's start position. |
  | Record status | `Mode` is `RecordReplay` from the first stop, `Max` and `Logged` are 0. The first stop of a non-`StopAtMain` session has `AtHistoryStart` true. `SetRecording` returns `errors.New("an rr replay is already a complete recording")`. `checkRecordCap` and `stopRecordingBeforeUnrecordable` do nothing (they already require `RecordFull`). |
  | Stop reasons | `replayStopReason`: no `reason` field → `"entry"`; `signal-name="SIGKILL"` → `"replay-end"` with an empty signal; `signal-name="0"` with a reason → `"signal-received"` with an empty signal (ruling 12: an interrupt; never `"entry"`); anything else unchanged. |
  | Crashes | A replay session never evaluates `$_siginfo`: its values are wrong there and reading it disables reverse execution (ruling 13). On a fatal signal `Snapshot.Crash` is `{Signal, Insn, Summary: "<SIGNAL> at this instruction (an rr replay does not report the fault address)", Hint: "Step backward to see how the operands got their values."}` with `FaultAddr` 0 and `Code` 0. A fatal-signal stop does not park the session. |
  | Start parking | A stop after a reverse command whose RIP and RSP equal the start position is reported as `"no-history"` and sets `AtHistoryStart` (ruling 7). While it is set every reverse command returns `ErrNoHistory`, as in Milestone 8; a forward command clears it. |
  | End parking | A `"replay-end"` stop sets `AtHistoryEnd` and `Record.Message` to `ErrReplayEnd`'s text. While it is set every forward execution command (`StepInstruction`, `NextInstruction`, `StepOut`, `Continue`, `RunToLocation`, `RunToAddress`, `ContinueUntilCall`) returns `ErrReplayEnd` without reaching GDB; a reverse command clears it. |
  | Writes | `WriteRegister`, `ToggleFlag`, `WriteMemory`, `SetNextInstruction`, `WriteSIMDLane` return `ErrReplayReadOnly`. |
  | Syscalls | `SetSyscallCatch`, `ContinueUntilSyscall`, `ContinueUntilExit` return an error wrapping `errors.ErrUnsupported` that says `syscall catchpoints are not available in an rr replay`. |
  | Maps | `Snapshot.VMMap`, pointer classification and the crash explainer use `parseInfoProcMappings` of `info proc mappings`, never `/proc/<pid>/maps`. The console text is captured the way `queryInfoRecord` captures `info record` (generalise that capture so both use it) and is not echoed as `EventOutput`. |
  | Shutdown | `kill` also kills rr's process group; teardown waits for rr so no zombie is left. |

- [ ] **Step 1: Write failing pure tests** in `internal/debug/replay_test.go`:
  - `TestRRReplayArgs`: `rrReplayArgs("/t/tr", "/dev/pts/3")` equals `{"replay", "-s", "0", "--tty", "/dev/pts/3", "/t/tr"}`; with `tty` `""` equals `{"replay", "-s", "0", "/t/tr"}`.
  - `TestParseRRDebugAddr`: the second line of ruling 2 → `"127.0.0.1:4316", true`; `Launch debugger with`, the Zen warning line and `""` → `false`.
  - `TestReplayStopReason` with the literal records of rulings 3, 8 and 12: attach stop → `"entry", ""`; `SIGKILL` stop → `"replay-end", ""`; `signal-name="0"` stop → `"signal-received", ""`; a `breakpoint-hit` record → `"breakpoint-hit", ""`; a `signal-name="SIGSEGV"` record → `"signal-received", "SIGSEGV"`.
  - `TestParseInfoProcMappings` on the ruling-10 text (header lines, the three rows quoted there, a `[stack]` row and a `[vsyscall]` row with start `0xffffffffff600000`): 5 maps; the `r-xp` row is `{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/t/p"}`; the file-less row has `Perms: "rwxp"`, `Path: ""`; the header and `process 3596` lines yield nothing.
  - `TestRecordModeString`: `RecordReplay.String() == "replay"`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug -run 'TestRRReplayArgs|TestParseRRDebugAddr|TestReplayStopReason|TestParseInfoProcMappings|TestRecordModeString'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the four pure functions and the `RecordReplay` / `AtHistoryEnd` additions. `parseInfoProcMappings` takes a row as: start, end, size, offset, then a permissions field when it matches `^[r-][w-][x-][ps]$`, then the rest as the path.
- [ ] **Step 4: Run** the Step 2 command. Expected: PASS.
- [ ] **Step 5: Create `scripts/rr-test.sh` and the `rr-test` Makefile target.** The script follows `scripts/gdb-matrix.sh`: build `CGO_ENABLED=0 go test -c -tags 'novulkan rr'` for `./internal/debug` and `./internal/app` into `build/`, then run one `debian:trixie` container with `--cap-add=SYS_PTRACE --security-opt seccomp=unconfined`, install `gdb binutils nasm gcc libc6-dev rr`, print `rr --version`, and run both test binaries with `-test.v -test.count=1 -test.run RR`. Before building it runs `go vet -tags 'novulkan rr' ./internal/debug ./internal/app`, because `make vet` and `make lint` do not see files behind the `rr` tag. It fails on a vet error, a non-zero exit or any `--- SKIP` in the log (`build/rr-test.log`). Makefile: `rr-test:` runs `CONTAINER=$(CONTAINER) bash scripts/rr-test.sh`, listed in `.PHONY`. Until Task 2 creates an `RR` test in `internal/app`, that binary reports `testing: warning: no tests to run`, which is not a failure.
- [ ] **Step 6: Write failing rr tests** in `internal/debug/replay_rr_linux_test.go` (`//go:build linux && rr`). Helper `rrFixture(t, src, stdin string, libc bool) (*GDBEngine, LaunchSpec)` builds with `toolchain.GASBackend`, runs `rr record -o <t.TempDir()>/trace <binary>` with `stdin` piped, calls `t.Fatalf("rr tests need rr on PATH (run make rr-test): …")` when rr is missing or the trace has no `version` file, and returns a spec with `BinaryPath`, `ReplayTrace` and `Syntax: "intel"`. The shared program `rrProgram` (Intel syntax, static, `_start`): `read(0, buf, 16)`; `mov r12, rax`; `call helper` twice, where `helper` is `push rbx` / `mov rbx, 7` / `add qword ptr [rip+counter], 1` / `pop rbx` / `ret`; `write(1, msg, 3)` with `msg` = `"hi\n"`; `exit(3)`. All tests feed stdin `"abc\n"`.
  - `TestRRReplayEntryAndReverseAcrossCall`: the first event is a stop with `StopReason == "entry"`, `Record.Mode == RecordReplay`, `Record.AtHistoryStart`, source line of `_start`'s first instruction. Step to after the first `call helper` returns (`NextInstruction` until the line after the call), note `rsp` and `rbx`; `ReverseNextInstruction` lands on the `call` line with the same `rsp` and `rbx` as before the call; `r12 == 4` after the `mov r12, rax` line in both directions.
  - `TestRRReplayStartOfHistoryIsParked`: `StepInstruction`, then `ReverseStepInstruction` → stop with `StopReason == "no-history"`, `Record.AtHistoryStart`, RIP equal to the entry RIP. `ReverseStepInstruction` again → `errors.Is(err, ErrNoHistory)` and no event. `StepInstruction` still works afterwards and no `EventExited` was seen. Separately: `Continue` to a breakpoint on the `write` line, `ReverseContinue` with the breakpoint removed → `"no-history"`, `AtHistoryStart`.
  - `TestRRReplayEndOfRecording`: `Continue` → stop with `StopReason == "replay-end"`, `Signal == ""`, `Crash == nil`, `Record.AtHistoryEnd`. `Continue`, `StepInstruction` and `NextInstruction` each return `errors.Is(err, ErrReplayEnd)`; the event channel stays open. `ReverseStepInstruction` → a stop with `AtHistoryEnd` false; `Continue` then reaches `"replay-end"` again.
  - `TestRRReplayIsReadOnly`: at the entry stop `WriteRegister("rax", 5)`, `ToggleFlag("ZF")`, `WriteMemory(<&counter>, []byte{1})`, `SetNextInstruction(<entry RIP>)` and a `WriteSIMDLane` call that is valid in a live session (lane 0 of `xmm0`) each return `errors.Is(err, ErrReplayReadOnly)`; `SetSyscallCatch(true)`, `ContinueUntilSyscall()` and `ContinueUntilExit()` each return `errors.Is(err, errors.ErrUnsupported)`; `SetRecording(true)` and `SetRecording(false)` return errors. A following `StepInstruction` stop shows `rax` as the program left it.
  - `TestRRReplayWatchpointBothDirections`: `AddWatchpoint({Expr: "counter", Width: 8, Kind: WatchWrite})`; two `Continue` stops with `StopReason == "watchpoint-trigger"` in `helper`; a third `Continue` → `"replay-end"`; `ReverseContinue` → `"watchpoint-trigger"` in `helper`, and `ReadMemory(&counter, 8)` there holds 1.
  - `TestRRReplayVMMapComesFromGDB`: the entry snapshot's `VMMap` has an entry with `Perms == "r-xp"` whose `Path` is the built binary and one with `Path == "[stack]"`; the first stack slot's address classifies as `"stack"` via `ClassifyPointer`.
  - `TestRRReplayStopAtMain` (`libc: true`, a `main` that returns 7): with `StopAtMain: true` the first event is a stop at `main`'s first line with `Record.Mode == RecordReplay`; exactly one stop event arrives before any command is sent.
  - `TestRRReplayOutputGoesToTTY`: open a pty with `internal/pty`, pass the slave path as `TTY`, `Continue` to `"replay-end"`, and read `"hi"` from the master.
  - `TestRRReplayStopKillsServer`: after `eng.Stop()` and the channel closing, no entry under `/proc/*/cmdline` contains the trace directory path.
  - `TestRRReplayCrash` (a program whose `helper` does `mov rbx, 7` then `mov qword ptr [0x10], 1`): `Continue` → stop with `Signal == "SIGSEGV"` on the faulting line, `Crash != nil`, `Crash.FaultAddr == 0`, `Crash.Summary` containing `does not report the fault address`, `Record.AtHistoryEnd` false. `ReverseStepInstruction` → the same RIP, still `SIGSEGV` (ruling 14). `ReverseStepInstruction` again → the `mov rbx, 7` line with `Signal == ""`; once more → the `call` line with `rbx` no longer 7. This is the test that fails if anything in the stop path reads `$_siginfo`. Then `StepInstruction` back to the fault and once more → `"replay-end"` with `AtHistoryEnd`. In a second session, `Continue` to the fault and `Continue` again → `"replay-end"` with `AtHistoryEnd`, and the channel stays open.
  - `TestRRReplayMissingTrace`: `ReplayTrace: t.TempDir()` → `Start` error containing `no rr recording`; a relative path → an error.
- [ ] **Step 7: Run** `make rr-test`. Expected: FAIL at `go vet` (undefined: `LaunchSpec.ReplayTrace`, `ErrReplayEnd`, `ErrReplayReadOnly`).
- [ ] **Step 8: Implement** the behaviour table in `replay.go`, `gdb_mi.go` and `record_gdb.go`. Keep the live path's code untouched except for the guards: branch once in `Start` (`if spec.ReplayTrace != ""`), once in `snapshot` for the stop reason and the maps source, and add a `noteReplayStop` next to the `noteReverseStop` call. `runReverseExec` accepts `RecordFull` or `RecordReplay`. Update the doc comments of `Engine.SetRecording`, the write methods, the syscall methods and `Interrupt` (ruling 12: in a replay the stop arrives at rr's next recorded event) to state the replay behaviour.
- [ ] **Step 9: Run** `make rr-test`, then `make ci`, then `make gdb-matrix`. Expected: all PASS, zero skips; the matrix proves the live path is unchanged on GDB 12–18.
- [ ] **Step 10: Commit.**
  ```bash
  git add internal/debug scripts/rr-test.sh Makefile CHANGELOG.md
  git commit -m "feat(debug): replay rr recordings over the GDB remote protocol"
  ```
  CHANGELOG (Added): `Engine support for replaying an rr recording (LaunchSpec.ReplayTrace): reverse execution without a recording cap, read-only state, and a parked start and end of the recording.`

---

### Task 2: Record and Replay Action (Controller, Toolbar, Doctor)

**Files:**
- Create: `internal/app/replay.go`, `internal/app/replay_test.go`, `internal/app/replay_rr_linux_test.go`
- Modify: `internal/app/debug_actions.go`, `internal/app/history.go`, `internal/app/app.go`, `internal/app/commands.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/toolbar.go`, `internal/ui/panels/history.go`, `internal/ui/panels/history_test.go`, `internal/toolchain/doctor.go`, `internal/toolchain/doctor_test.go`, `cmd/ayra-ide/main.go`, `cmd/ayra-ide/main_test.go`, `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes: Task 1's `LaunchSpec.ReplayTrace`, `RecordReplay`, `RecordStatus.AtHistoryEnd`, `ErrReplayEnd`; `toolchain.RunConsole`; the console and `runCancel` handling of `RunBuildAndExec`; `fakeDebugEngine` (`internal/app/app_test.go`).
- Produces:
  ```go
  // internal/app/replay.go

  // RecordAndReplay builds like StartDebug, runs the program once under
  // `rr record` on the console terminal, and opens a debug session that
  // replays that run. Console input and Interrupt go to the program while it
  // is recorded; Stop discards the recording.
  func (c *Controller) RecordAndReplay(src string)

  // internal/app/commands.go
  CmdRecordReplay CommandID = "debug.recordReplay" // {CmdRecordReplay, "Record and Replay (rr)", ""}, placed after CmdToggleRecord

  // internal/toolchain/doctor.go
  type ToolStatus struct {
      // … existing fields …
      Optional bool // a missing optional tool is reported but is not a failure
  }
  ```
- `startDebug(src, targetID string)` becomes `startDebug(src, targetID string, replay bool)`; `StartDebug` passes `false`. The controller keeps `debugReplay bool` beside `debugBuild` (set at launch), and `RestartDebug` reads it together with `debugBuiltID` before stopping, so restarting a replay records and replays again.
- `startDebug` with `replay` resolves rr with `exec.LookPath("rr")` before it builds (so `RestartDebug` is covered too). On error it sets status `rr not installed` (error kind), logs `[rr] Record and Replay needs rr on PATH (https://rr-project.org)`, and returns without building.
- The start context (`defaultDebugStartDelay`) is created after the recording returns, not before the console opens as today: a person may take minutes to type the program's input, and that time must not count against the debugger's start.
- Recording step, inside `startDebug` after the console opens and only when `replay`:
  1. Trace directory `filepath.Join(br.WorkDir, "rr-trace")`.
  2. Status `Recording (rr)…`. Publish the console and a cancel function as `c.console` / `c.runCancel` exactly as `RunBuildAndExec` does, so console input, Interrupt (`^C`) and Stop reach the program, and clear both when the run returns.
  3. `toolchain.RunConsole(ctx, rrPath, append([]string{"record", "-o", traceDir, br.BinaryPath}, plan.Args...), plan.WorkDir, cs.slave, runTimeout)` with `toolchain.run_timeout_sec` as in Run.
  4. Outcomes: context cancelled or session generation stale → log `[rr] recording stopped`, clean up, idle. `TimedOut` → status `Recording timed out`, log `[rr] recording killed after <timeout>`, clean up. No `version` file in the trace directory → status `Recording failed`, log `[rr] rr did not produce a recording (its message is above)`, clean up. Otherwise (including a program ended by Interrupt's `^C` or by a crash; ruling 14) log `[rr] recorded exit code = N; replaying`, or `[rr] recorded a run ended by a signal; replaying` when the exit code is negative (ruling 1), and continue to `dbg.Start` with `ReplayTrace: traceDir` and the same `TTY`.
  - `c.debugStdin` is not applied to a recording: only the headless driver sets it, and headless has no replay mode.
- Replay-aware behaviour elsewhere:
  - `ReverseStepDebug`: `RecordReplay` is treated like `RecordFull`.
  - `ToggleRecording` in a replay logs `[record] an rr replay is always recorded` and sends nothing.
  - `consumeDebugEvents`: a `"replay-end"` stop sets the status to `End of recording @ line N (RIP 0x…)`. `EventExited` in a replay session logs `[debug] replay ended` and status `Replay ended` instead of an exit code (ruling 8: the code GDB reports is not the program's).
  - Errors from refused edits and refused forward steps already reach the log and `ResumeError` through the existing paths; no new plumbing.
- UI:
  - `Shell.dispatch`: `case app.CmdRecordReplay:` calls `s.ctrl.RecordAndReplay(s.editor.Text())` when `snap.DebugState == app.DebugIdle`, otherwise returns false.
  - `layoutDebugControls` shows Interrupt and Stop whenever `programRunning` is true, also in `DebugStarting` (the recording phase), and `CmdDebugInterrupt` / `CmdDebugStop` dispatch in that state.
  - `recordButton`: label `Replay`, drawn filled, for `RecordReplay`. The `←Step` / `←Next` / `←Cont` buttons use the accent color for `RecordFull` and `RecordReplay`.
  - `recordStatusText` for `RecordReplay`: `Replaying an rr recording: step backward freely; registers and memory are read-only`; with `AtHistoryEnd`: `End of the recording: step backward, or restart to replay it again`; with `AtHistoryStart`: `Start of the recording`.
- Doctor: `Doctor` appends `checkTool(ctx, "rr", "--version")` with `Optional: true`. `runDoctor` prints `opt     rr  not installed (needed only for Record and Replay)` for a missing optional tool and leaves the exit code alone; a found tool prints as today.

- [ ] **Step 1: Write failing tests.**
  `internal/app/replay_test.go` (fake engine; a fake `rr` is a `#!/bin/sh` script written to a temp directory that is put first on `PATH` with `t.Setenv`; the standard one does `[ "$1" = record ] || exit 64; mkdir -p "$3" && : > "$3/version"; printf %s "$3" > "$FAKE_RR_TRACE"; bin=$4; shift 4; exec "$bin" "$@"`, with `FAKE_RR_TRACE` set by the test to a file it reads the trace path from):
  - `TestRecordAndReplayLaunchesReplay`: after `RecordAndReplay(DefaultSource)` the fake engine's `Start` received a spec with `filepath.Base(ReplayTrace) == "rr-trace"`, the `version` file present, `TTY != ""`; the log holds `[rr] recorded exit code = 0; replaying`.
  - `TestRecordAndReplayStartTimeoutExcludesRecording` (fake rr sleeps 2 s before running the program): the context the fake engine's `Start` receives has a deadline at least `defaultDebugStartDelay - 1s` away.
  - `TestRecordAndReplayLogsSignalExit` (fake rr creates the trace and then runs `kill -SEGV $$`): log holds `[rr] recorded a run ended by a signal; replaying` and `Start` is called.
  - `TestRecordAndReplayWithoutRR` (`PATH` set to an empty temp directory): no `Start` call, `StatusText == "rr not installed"`, state idle, the log names rr-project.org and has no build line.
  - `TestRecordAndReplayRecordingFails`, two cases from ruling 1: a fake rr that prints a line and exits 1 without creating the directory, and one that creates the directory with only an `incomplete` file. Each: no `Start` call, log holds `[rr] rr did not produce a recording`, `StatusText == "Recording failed"`, state idle.
  - `TestRecordAndReplayStopDuringRecording` (fake rr creates the trace, writes its path, then runs `exec sleep 30`): wait for `ProgramRunning`, `StopDebug()`; within 5 s there is no `Start` call, the state is idle, the log holds `[rr] recording stopped`, and the trace path no longer exists.
  - `TestRecordAndReplayInterruptReplaysWhatRan` (same fake rr): wait for `ProgramRunning`, `InterruptDebug()`; `Start` is then called with that trace as `ReplayTrace`.
  - `TestRestartKeepsReplayMode`: after a launched replay, `RestartDebug("")` leads to a second `Start` whose spec has `ReplayTrace != ""`.
  - `TestReverseStepAllowedInReplay`: the fake engine publishes a stop with `Record.Mode == debug.RecordReplay`; `ReverseStepDebug("rsi")` calls its `ReverseStepInstruction` and the log has no `enable recording` line.
  - `TestToggleRecordingInReplayIsRefused`: same stop; `ToggleRecording()` does not call `SetRecording` and logs `[record] an rr replay is always recorded`.
  - `TestReplayExitIsNotAnExitCode`: `EventExited{ExitCode: 0}` in a replay session yields `StatusText == "Replay ended"` and no `exited with code` log line.
  `internal/app/replay_rr_linux_test.go` (`//go:build linux && rr`, real GAS backend, real `GDBEngine`, real rr):
  - `TestRRRecordAndReplayEndToEnd` (the exit check): `RecordAndReplay` of Task 1's `rrProgram`; when `ProgramRunning`, `SendConsoleInput("abc\n")`; wait for `DebugStopped` with `RecordStatus.Mode == debug.RecordReplay` and no further input sent; `AddWatchpoint("counter", 8, debug.WatchWrite)`; `StepDebug("continue")` three times → the third status starts `End of recording`; `ReverseStepDebug("rcontinue")` → a stop with `Debug.StopReason == "watchpoint-trigger"` and register `R12 == 4` (the length of the line typed during recording). Then `StepDebug("continue")` twice reaches `End of recording` again and the session is still `DebugStopped`.
  `internal/ui/panels/history_test.go`: `TestRecordStatusTextReplay` for the three strings above.
  `internal/toolchain/doctor_test.go`: extend `TestDoctorOrder` with `rr` last and `Optional`. `cmd/ayra-ide/main_test.go`: `TestDoctorOptionalToolDoesNotFail` (a missing optional tool prints the `opt` line and the code stays 0).
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/app ./internal/ui/panels ./internal/toolchain ./cmd/ayra-ide`. Expected: FAIL (undefined `RecordAndReplay`, `CmdRecordReplay`, `Optional`).
- [ ] **Step 3: Implement** in the order: `doctor.go` and `runDoctor`; `commands.go` and the `docs/shortcuts.md` row (`| — | — | Record and Replay (rr) | debug.recordReplay |` after the `debug.toggleRecord` row); `replay.go` and the `startDebug` parameter; the `history.go` and `consumeDebugEvents` cases; the three panel changes.
- [ ] **Step 4: Run** the Step 2 command, `make ci`, then `make rr-test`. Expected: PASS, zero skips.
- [ ] **Step 5: Commit.**
  ```bash
  git add internal/app internal/ui/panels internal/toolchain cmd/ayra-ide docs/shortcuts.md CHANGELOG.md
  git commit -m "feat(app,ui): Record and Replay action on top of rr"
  ```
  CHANGELOG (Added): `Record and Replay (rr) (debug.recordReplay): records one run of the program with rr and debugs the recording; ←Step, ←Next and ←Cont work from the first to the last instruction with no 200,000-instruction cap, and the same input is replayed without retyping. Needs rr on PATH. ayra-ide --doctor lists rr as optional.`

---

### Task 3: MXCSR and x87 Control/Status Decoders

**Files:**
- Create: `internal/debug/fpstate.go`, `internal/debug/fpstate_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`, `internal/app/export.go`, `internal/app/debug_actions.go` (`cloneDebugSnapshot`), `internal/app/inspector_test.go`, `internal/ui/panels/simd.go`, `internal/ui/panels/simd_test.go`, `CHANGELOG.md`

**Interfaces:**
- Consumes: the `raw` register map and the previous-stop map `snapshot` already holds (`baseRegs`, `baseHasPrev`); ruling 15.
- Produces in `internal/debug/fpstate.go`:
  ```go
  // ControlField is one named bit field of a floating-point control or status register.
  type ControlField struct {
      Name    string // "IM", "RC", "TOP"
      Value   uint64 // the field's bits, right-aligned
      Text    string // the value's meaning ("nearest", "64-bit"), or its decimal form
      Flag    bool   // a single bit, shown by name alone when set
      Changed bool   // differs from the previous stop
  }

  // ControlRegister is MXCSR or an x87 control/status word with its fields
  // decoded, lowest bit first.
  type ControlRegister struct {
      Name    string // "MXCSR", "FCW", "FSW"
      Value   uint64
      Changed bool
      Fields  []ControlField
  }

  // Summary lists the set flags by name and every multi-bit field as
  // NAME=text, in bit order: "IM DM ZM OM UM PM RC=nearest".
  func (r ControlRegister) Summary() string

  // DecodeFPControl decodes the three registers from GDB's mxcsr, fctrl and
  // fstat values. prev holds the previous stop's values; hasPrev false marks
  // nothing as changed.
  func DecodeFPControl(mxcsr, fctrl, fstat uint64, prev [3]uint64, hasPrev bool) []ControlRegister
  ```
  `Snapshot.FPControl []ControlRegister` (always MXCSR, FCW, FSW in that order; empty when GDB reported none of the three registers).
- Field tables (bit positions; multi-bit fields list their values in order from 0):

  | Register | Fields |
  | --- | --- |
  | MXCSR | `IE`0 `DE`1 `ZE`2 `OE`3 `UE`4 `PE`5 `DAZ`6 `IM`7 `DM`8 `ZM`9 `OM`10 `UM`11 `PM`12 `RC`13–14 (`nearest`, `down`, `up`, `zero`) `FZ`15 |
  | FCW | `IM`0 `DM`1 `ZM`2 `OM`3 `UM`4 `PM`5 `PC`8–9 (`24-bit`, `reserved`, `53-bit`, `64-bit`) `RC`10–11 (`nearest`, `down`, `up`, `zero`) |
  | FSW | `IE`0 `DE`1 `ZE`2 `OE`3 `UE`4 `PE`5 `SF`6 `ES`7 `C0`8 `C1`9 `C2`10 `TOP`11–13 (decimal) `C3`14 `B`15 |
- Produces in `internal/app/export.go`:
  ```go
  // FormatFPControlLine renders one register as "* MXCSR 0x00001f80  IM DM ZM OM UM PM RC=nearest"
  // ("*" when it changed, a space otherwise; MXCSR as 8 hex digits, FCW and FSW as 4).
  func FormatFPControlLine(r debug.ControlRegister) string
  ```
  `FormatSIMDText` gains a second parameter `fp []debug.ControlRegister` and writes those lines, then a blank line, before the vector rows; its callers (the Copy SIMD command and the inspector copy) pass `snap.Debug.FPControl`.
- UI: the SIMD tab shows one row per `FPControl` entry between its header divider and the vector list, in `config.SectionRegisters` typography: the `*` marker column and the register name styled like a vector row (`p.RegChanged` when changed, else `p.Register`), the hex value, then `Summary()` with changed fields in `p.RegChanged` and the rest in the normal text color. The rows show whenever `FPControl` is non-empty, including while browsing history.

- [ ] **Step 1: Write failing tests.**
  `internal/debug/fpstate_test.go`:
  - `TestControlRegisterSummary`: MXCSR `0x1f80` → `IM DM ZM OM UM PM RC=nearest`; MXCSR `0xffff` → `IE DE ZE OE UE PE DAZ IM DM ZM OM UM PM RC=zero FZ`; MXCSR `0x5f80` → `… PM RC=up`; FCW `0x037f` → `IM DM ZM OM UM PM PC=64-bit RC=nearest`; FCW `0x0e7f` → `… PC=53-bit RC=zero`; FSW `0x0000` → `TOP=0`; FSW `0x3800` → `TOP=7`; FSW `0x4500` → `C0 C2 TOP=0 C3`.
  - `TestDecodeFPControlChanged`: `DecodeFPControl(0x5f80, 0x37f, 0x3800, [3]uint64{0x1f80, 0x37f, 0}, true)`: MXCSR `Changed`, its `RC` field `Changed` with `Text == "up"`, its `IM` field not changed; FCW not changed; FSW `Changed` with only `TOP` changed. With `hasPrev` false nothing is changed.
  - `TestDecodeFPControlOrder`: names are `MXCSR`, `FCW`, `FSW`; MXCSR has 15 fields starting `IE` and ending `FZ`.
  `internal/debug/gdb_mi_linux_test.go`:
  - `TestGDBEngineFPControlRegisters` (GAS program: `fldz`; `ldmxcsr [rip+upcsr]` with `upcsr: .long 0x5f80`; exit): the entry snapshot has `FPControl` MXCSR `0x1f80`, FCW `0x37f`, FSW `0`, nothing changed; after stepping `fldz` FSW is `Changed` with `TOP` text `7`; after stepping `ldmxcsr` MXCSR's `RC` text is `up` and it is `Changed`.
  `internal/app/inspector_test.go`: `TestFormatFPControlLine` (`* MXCSR 0x00005f80  IM DM ZM OM UM PM RC=up` and `  FCW   0x037f  IM DM ZM OM UM PM PC=64-bit RC=nearest`, names left-aligned to 5 columns) and `TestFormatSIMDTextIncludesFPControl`; `TestCloneDebugSnapshotCopiesFPControl` (mutating the clone's first field does not change the original).
  `internal/ui/panels/simd_test.go`: `TestSIMDTabLaysOutFPControlRows` (frames with three `FPControl` entries lay out without panic: with no vector registers, with vector registers, and with `HistoryCursor >= 0`; the text itself is covered by `TestFormatFPControlLine`).
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/debug ./internal/app ./internal/ui/panels -run 'FPControl|ControlRegister|FormatSIMDText'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** One table type drives all three registers (`[]struct{ name string; bit, width uint; values []string }`). In `snapshot`, read `raw["mxcsr"]`, `raw["fctrl"]`, `raw["fstat"]` (present → decode against `baseRegs`). No extra GDB command.
- [ ] **Step 4: Run** the Step 2 command, `make ci`, `make gdb-matrix`. Expected: PASS, zero skips, on every GDB major.
- [ ] **Step 5: Commit.**
  ```bash
  git add internal/debug internal/app internal/ui/panels CHANGELOG.md
  git commit -m "feat(debug,ui): decode MXCSR and x87 control/status words into named fields"
  ```
  CHANGELOG (Added): `The SIMD tab shows MXCSR and the x87 control and status words as named fields (exception flags and masks, rounding mode, precision, stack top, condition codes) with a * on what the last step changed; Copy SIMD Registers includes them.`

---

### Task 4: Annotation Parser

**Files:**
- Create: `internal/lang/annotations.go`, `internal/lang/annotations_test.go`

**Interfaces:**
- Consumes: `TokenizeX86`, `TokenComment` (token offsets are rune offsets).
- Produces:
  ```go
  // AnnotationKind selects what a source-comment annotation asks the debugger to do.
  type AnnotationKind uint8

  const (
      AnnotationWatch  AnnotationKind = iota + 1 // WATCH expr[,width[,access]]
      AnnotationAssert                           // ASSERT expr
      AnnotationLog                              // LOG message with {expr} placeholders
  )

  // Annotation is one WATCH, ASSERT or LOG comment. A malformed one keeps its
  // Kind and Line and carries the reason in Err; callers report it and do not
  // apply it.
  type Annotation struct {
      Kind   AnnotationKind
      Line   int    // 1-based line of the comment
      Text   string // WATCH: watched expression; ASSERT: condition; LOG: message
      Width  int    // WATCH only: 1, 2, 4 or 8 (8 when omitted)
      Access string // WATCH only: "w" (when omitted), "r" or "rw"
      Err    string
  }

  // ParseAnnotations returns the annotations in src in line order.
  func ParseAnnotations(src string) []Annotation
  ```
- Rules:
  - Only `TokenComment` tokens are read, so the keywords inside a string literal are ignored.
  - The comment marker (`;`, `#` or `//`) and following spaces and tabs are dropped. What remains must start with `WATCH`, `ASSERT` or `LOG` in upper case, followed by a space, a tab or the end of the comment. Anything else is not an annotation.
  - `WATCH`: the rest is split on commas into at most three trimmed parts. Part 1 is the expression (empty → `Err: "WATCH needs an expression"`). Part 2, when present, must be `1`, `2`, `4` or `8` (else `Err: "WATCH width must be 1, 2, 4 or 8"`). Part 3, when present, must be `r`, `w` or `rw` in any case (else `Err: "WATCH access must be r, w or rw"`). More than three parts → `Err: "WATCH takes expr[,width[,access]]"`.
  - `ASSERT` and `LOG`: the trimmed rest is `Text`; empty → `Err: "ASSERT needs an expression"` / `Err: "LOG needs a message"`.

- [ ] **Step 1: Write failing tests** in `internal/lang/annotations_test.go`, table-driven `TestParseAnnotations`:
  - NASM: `mov rax, 1 ; ASSERT $rax == 1` on line 3 → `{AnnotationAssert, 3, "$rax == 1", 0, "", ""}`.
  - GAS: `# WATCH counter` → `{AnnotationWatch, n, "counter", 8, "w", ""}`; `// WATCH buf,1,RW` → width 1, access `"rw"`; `; WATCH counter , 4 , r` → `"counter"`, 4, `"r"`.
  - `; LOG i={$rcx:d} sum={$rax}` → `Text` exactly `i={$rcx:d} sum={$rax}`.
  - Not annotations (result is empty): `; LOGGING is off`, `# assert later`, `; watch counter`, `;ASSERTION x`, `db "; ASSERT $rax"` (inside a string), `; note: ASSERT $rax == 1` (keyword not first).
  - Malformed: `; ASSERT` → `Err == "ASSERT needs an expression"`; `; LOG   ` → `"LOG needs a message"`; `; WATCH` → `"WATCH needs an expression"`; `; WATCH x,3` → width error; `; WATCH x,8,z` → access error; `; WATCH a,8,rw,extra` → the arity error.
  - A source with CRLF line ends and a multi-byte comment before the annotation (`; café` on line 1, `; ASSERT $rax` on line 2) → line 2 and `Text == "$rax"` (no trailing `\r`).
  - Three annotations on lines 2, 5 and 9 come back in that order.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/lang -run TestParseAnnotations`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `ParseAnnotations`.
- [ ] **Step 4: Run** the Step 2 command, then `make ci`. Expected: PASS.
- [ ] **Step 5: Commit.**
  ```bash
  git add internal/lang/annotations.go internal/lang/annotations_test.go
  git commit -m "feat(lang): parse WATCH, ASSERT and LOG comment annotations"
  ```

---

### Task 5: Annotations in Debug Sessions

**Files:**
- Create: `internal/app/annotations.go`, `internal/app/annotations_test.go`
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_linux_test.go`, `internal/app/app.go`, `internal/app/debug_actions.go`, `internal/app/breakpoints.go`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/headless/headless.go`, `internal/headless/snapshot_linux_test.go`, `docs/configuration.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes: Task 4's `lang.ParseAnnotations`; `debug.Breakpoint`, `debug.ValidateBreakpoint`, `debug.WatchpointSpec`, `Engine.AddWatchpoint`, `Engine.Watchpoints`; `debugSyntaxSource(buildSrc, path)` (the text that was built); `launchBreakpoints`; `syncBreakpoints`.
- Produces in `internal/debug/debug.go`: `Snapshot.Breakpoint *Breakpoint` — the source breakpoint GDB named in the stop (`bkptno`), nil for any other stop. The engine fills it by looking the number up in the session's breakpoint table.
- Produces in `internal/config/config.go`: `DebugConfig.Annotations bool` with JSON key `annotations`, default `true`, and `true` when the key is missing from an older file (same handling as `abi_check`).
- Produces in `internal/app/annotations.go`:
  ```go
  // sessionAnnotations is what the built file's WATCH, ASSERT and LOG comments
  // became for one debug session.
  type sessionAnnotations struct {
      breakpoints []debug.Breakpoint          // one per ASSERT and LOG
      asserts     map[debug.Breakpoint]string // ASSERT breakpoint -> the expression as written
      watches     []debug.WatchpointSpec
      watchLines  []int                       // source line of each entry in watches
      problems    []string                    // "[annotation] <file>:<line>: <reason>"
  }

  // compileAnnotations turns the annotations of src, built as file, into
  // debugger requests. A malformed or invalid annotation becomes a problem line.
  func compileAnnotations(src, file string) sessionAnnotations
  ```
- Mapping:
  - `ASSERT expr` → `debug.Breakpoint{File: file, Line: n, Condition: "!(" + expr + ")"}`.
  - `LOG msg` → `debug.Breakpoint{File: file, Line: n, LogMessage: msg}`.
  - `WATCH expr,width,access` → `debug.WatchpointSpec{Expr: expr, Width: width, Kind: …}` with `w` → `WatchWrite`, `r` → `WatchRead`, `rw` → `WatchAccess`.
  - A breakpoint that fails `debug.ValidateBreakpoint`, and an annotation with `Err`, become a problem line (the `Err` or validation text as the reason; `<file>` is the base name) and nothing else.
- Session rules:
  - `startDebug` compiles annotations from `debugSyntaxSource(req.Source, br.SourcePath)` with `br.SourcePath` as the file, only when `cfg.Debug.Annotations` is true, and stores the result in a new controller field `debugAnn` beside `debugBuild` (cleared in `stopDebugLocked`). Only the built file is scanned, not files it includes.
  - The problems are logged once, right after the build report. They never stop the launch.
  - The list `syncBreakpoints` sends is the user's breakpoints followed by `debugAnn.breakpoints`, leaving out an annotation breakpoint equal to a user breakpoint. Annotation breakpoints are not in the `LaunchSpec`: the sync `startDebug` already schedules right after the launch installs them while the program is still at its first stop, and unlike the launch it returns which breakpoints the debugger refused. They are not added to `c.breakpoints`: they have no gutter mark and are not editable in the dialog.
  - GDB refuses a condition it cannot parse or resolve when the breakpoint is inserted (`ASSERT rax == 1` without `$`, `ASSERT that rax is positive`), and the engine retries a refused breakpoint on every `SetBreakpoints`. So when `SetBreakpoints` returns an error line `<file>:<line>: <reason>` for a line that has an annotation breakpoint and no user breakpoint, `syncBreakpoints` removes that annotation from `debugAnn` (`breakpoints` and `asserts`), logs `[annotation] <base name>:<line>: <reason>` once, and does not log it as a `[debug] breakpoint` line. Other error lines are logged as today.
  - On the first `EventStopped` of a session, the watches are installed in a controller goroutine in source order with `dbg.AddWatchpoint`. Each success logs `[watch] added #N <wrapped> (WATCH, line L)`; each failure logs `[annotation] <file>:L: <error>`, including `debug.ErrWatchpointLimit` for the fifth and later. Afterwards `c.watchpoints` is refreshed from `dbg.Watchpoints()`, so they appear in the Watch tab and can be removed there.
  - A non-refresh stop whose `Snapshot.Breakpoint` is a key of `debugAnn.asserts` logs `[assert] FAILED line L: <expr>` and sets the status text to `Assertion failed @ line L (RIP 0x…)`.
  - `LOG` output arrives through the existing `dprintf` path. An `ASSERT` is checked when execution reaches its line, before that line's instruction runs; a comment-only line binds to the next line that has code (GDB's rule for `file:line`).
- `internal/headless`: the driver sets `cfg.Debug.Annotations = false` on the `config.DefaultConfig()` it builds its controller from, so a submission's comments cannot stop a graded run.

- [ ] **Step 1: Write failing tests.**
  `internal/app/annotations_test.go`:
  - `TestCompileAnnotations`: a source with `; ASSERT $rax == 1` (line 4), `; LOG rax={$rax}` (line 6), `; WATCH counter,4,rw` (line 2), `; ASSERT` (line 8) and `; LOG {` (line 9) compiled as `/tmp/x/main.asm` gives two breakpoints (`{File: "/tmp/x/main.asm", Line: 4, Condition: "!($rax == 1)"}` and `{…, Line: 6, LogMessage: "rax={$rax}"}`), `asserts[bp4] == "$rax == 1"`, one watch `{Expr: "counter", Width: 4, Kind: debug.WatchAccess}` with `watchLines == []int{2}`, and two problems starting `[annotation] main.asm:8: ` and `[annotation] main.asm:9: `.
  - `TestAnnotationBreakpointsReachEngine` (fake engine): debugging a source with one `ASSERT` and one user breakpoint on another line: the launch spec holds only the user breakpoint and the first `SetBreakpoints` list holds both; after `ToggleBreakpoint` on a third line the last `SetBreakpoints` list still holds the `ASSERT` breakpoint; `Snapshot().Breakpoints` (gutter lines) never contains the `ASSERT` line.
  - `TestAnnotationRejectedByDebuggerIsDroppedOnce`: the source has `; ASSERT that rax is positive` on line 4 and the fake engine's `SetBreakpoints` returns `errors.New("<built path>:4: No symbol \"that\" in current context.")` whenever its list holds a line-4 breakpoint. After the first sync the log holds exactly one `[annotation] <base>:4: No symbol` line and no `[debug] breakpoint` line; after a `ToggleBreakpoint` on another line the list sent has no line-4 breakpoint and the log has gained no `[annotation]` line.
  - `TestAnnotationProblemsDoNotBlockLaunch`: a source whose only annotation is `; ASSERT ($rax == 1` (unbalanced, caught without a debugger) → `Start` is called, the log holds exactly one line starting `[annotation] `, and no `SetBreakpoints` list holds a breakpoint for that line.
  - `TestAnnotationWatchLimit`: five `WATCH` comments; the fake engine's `AddWatchpoint` accepts four and returns `debug.ErrWatchpointLimit` for the fifth. After the first stop: four `[watch] added` lines each ending `(WATCH, line N)`, one `[annotation] …` line naming the fifth's line, `len(Snapshot().Watchpoints) == 4`. A second stop installs nothing more.
  - `TestAssertFailureIsReported`: the fake engine publishes a stop whose `Breakpoint` is the compiled `ASSERT` breakpoint → log holds `[assert] FAILED line 4: $rax == 1` and `StatusText` starts `Assertion failed @ line 4`. A stop whose `Breakpoint` is a user breakpoint on the same line logs no `[assert]` line.
  - `TestAnnotationsDisabledByConfig`: with `cfg.Debug.Annotations = false` the launch spec has no annotation breakpoint, no watch is installed and no problem is logged.
  `internal/debug/gdb_mi_linux_test.go`:
  - `TestGDBEngineStopNamesItsBreakpoint`: a breakpoint with `Condition: "$rax == 2"` on a line reached with `rax` 1 then 2 → one stop, `snap.Breakpoint` non-nil and equal to that breakpoint; a stop after `StepInstruction` has `Breakpoint == nil`.
  - `TestGDBEngineAssertAnnotationShape`: `Breakpoint{Condition: "!($rax == 1)"}` on a line reached with `rax` 1 does not stop; with `rax` 5 it stops there. `SetBreakpoints` with `Condition: "!(that rax is positive)"` returns an error whose text starts with `<file>:<line>: `, and returns it again on a second call.
  `internal/config/config_test.go`: `annotations` defaults to true, loads `false`, and is true for a file with no `debug.annotations` key.
  `internal/headless/snapshot_linux_test.go`: `TestRunSnapshotIgnoresAnnotations` (a program whose first instruction line carries `# ASSERT $rax == 99` run with until-exit reaches the exit, and the console has no `[assert]` line).
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/app ./internal/debug ./internal/config ./internal/headless -run 'Annotation|Assert|StopNamesItsBreakpoint'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** in the order: config field; `Snapshot.Breakpoint`; `compileAnnotations`; the `startDebug` / `syncBreakpoints` / `consumeDebugEvents` hooks; the headless override.
- [ ] **Step 4: Document** `debug.annotations` in `docs/configuration.md` (the JSON example next to `abi_check` and a table row: `annotations` | `bool` | `true` | `true` / `false` | `Applies WATCH, ASSERT and LOG comments of the built file to debug sessions. See docs/debugging.md.`).
- [ ] **Step 5: Run** the Step 2 command, `make ci`, `make gdb-matrix`, `make rr-test`. Expected: PASS, zero skips.
- [ ] **Step 6: Commit.**
  ```bash
  git add internal/app internal/debug internal/config internal/headless docs/configuration.md CHANGELOG.md
  git commit -m "feat(app): apply WATCH, ASSERT and LOG comment annotations to debug sessions"
  ```
  CHANGELOG (Added): `Source annotations: a comment starting with WATCH expr[,width[,access]], ASSERT expr or LOG message {expr} in the built file sets a hardware watchpoint, stops the program when the expression is false, or prints a log line each time the line runs. debug.annotations turns them off; headless and grading runs ignore them.`

---

### Task 6: Docs, Gate Closure, Tech Debt & Full Verification

**Files:**
- Create: `docs/debugging.md`
- Modify: `README.md`, `AGENTS.md`, `docs/tech-debt.md`, `CHANGELOG.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`

**Interfaces:**
- Consumes: the behaviour delivered by Tasks 1–5 and the rulings above. Produces no code.

- [ ] **Step 1: Write `docs/debugging.md`** with three sections, each stating behaviour and limits, not implementation:
  - **Record and Replay (rr).** What it does and when to use it instead of `Rec` (no instruction cap, the same input every time, reverse-continue to a watchpoint). Requirements: Linux, rr on `PATH` (verified with rr 5.9.0 and GDB 16.3, and rr 5.10.0 and GDB 18.1), a CPU and kernel rr supports; rr's own messages appear in the Console; on AMD Zen, rr 5.10 and newer refuse to record until rr's SpecLockMap workaround is applied (`sudo systemctl start zen_workaround.service` where the package ships it; older rr only warns), and rr's message with the link appears in the Console. How a session goes: the program runs once in the Console (type its input; Interrupt ends the recording there and replays it; Stop discards it), then the debugger opens at the first instruction. Limits, each one sentence: registers, flags, memory and the next instruction cannot be edited; syscall catchpoints, `→Sys` and `ContinueUntilExit` are unavailable; the last stop is `End of recording`, not an exit code (the recorded exit code is logged when recording finishes); output is printed again each time the replay passes a `write`; Interrupt takes effect at the next recorded system call or signal, which in a loop without system calls is the end of the recording; a crash is shown at its instruction without the fault address; commands typed in the GDB console are not filtered: writes to registers or memory are silently dropped by rr, and printing `$_siginfo` stops reverse stepping from working until the session is restarted; Restart records a new run.
  - **MXCSR and x87 control/status.** The field table of Task 3 with one line per field group on what it means.
  - **Source annotations.** Syntax of the three forms with one NASM and one GAS example each, the defaults (`WATCH` width 8, access `w`), when an `ASSERT` is checked, the `{expr}`, `{expr:d}`, `{expr:s}` placeholders (link to the breakpoint dialog text rather than repeating it), the four-watchpoint limit, that only the built file is scanned, `debug.annotations`, and that headless and grading runs ignore annotations.
- [ ] **Step 2: Update `README.md` and `AGENTS.md`.** README: one feature line each for Record and Replay, the decoders and annotations, linking `docs/debugging.md`; rr listed as an optional dependency. AGENTS.md: the "User Docs" list gains `docs/debugging.md — Record and Replay (rr), FP control decoders, and source annotations`; the "Build, Test & Verification" block gains `make rr-test       # rr replay suite in a debian:trixie container via scripts/rr-test.sh`, and its `--doctor` comment names rr as optional.
- [ ] **Step 3: Add `docs/tech-debt.md` entries** in the file's existing form (Where / What was done / Ceilings / Upgrade path):
  - **Restarting a replay records a new run** — `RestartDebug` rebuilds and records again, so input must be retyped; upgrade: keep the build and trace across the restart and start a second `rr replay` of the same trace.
  - **Interrupt waits for rr's next event during a replay** — ruling 12. When that event is the end of the recording the stop is not recognised as the end, so the next forward step ends the session (`Replay ended`) instead of being refused. Upgrade: none found in rr 5.9.0; re-probe on newer rr.
  - **The GDB console is unfiltered during a replay** — `EvalConsole` passes everything through. rr drops `set var` and `print $rax=…` while GDB reports success (ruling 5), and `print $_siginfo` leaves every later reverse command stuck (ruling 13). Upgrade: refuse console commands that assign or that name `$_siginfo` in a replay.
  - **No fault address for a crash in a replay** — ruling 13: `$_siginfo` is wrong under rr and must not be read, so the crash banner names the signal and instruction only. Upgrade: decode the faulting instruction's memory operand from the registers.
  - **The start of a recording is recognised by position** — a reverse step that lands on the first instruction's RIP with the initial RSP is treated as the start (ruling 7), so a program that jumps back to its first instruction with an untouched stack is parked there one step early; a forward step followed by Reverse Continue gets past it. Upgrade: ask rr for its event and tick position (`rr gdbinit` supplies `when` / `when-ticks`).
  - **rr is verified in two combinations** — rr 5.9.0 with GDB 16.3 (the `make rr-test` container) and rr 5.10.0 with GDB 18.1 (this host, by hand). Other pairs are untested. Upgrade: add rows to `scripts/rr-test.sh` as `scripts/gdb-matrix.sh` does.
  - **Annotations cover the built file only** — comments in `%include` / `.include` files are not scanned. Upgrade: scan the files the build's line table names, as the unreferenced-label warnings do.
- [ ] **Step 4: Close the gate and mark the milestone** in the roadmap. Replace the last gate row with a struck-through title and: `**Closed 2026-12-22.** Verified with rr 5.9.0 and GDB 16.3 (make rr-test, TestRRReplay*, TestRRRecordAndReplayEndToEnd) and with rr 5.10.0 and GDB 18.1 on the development machine. The engine starts rr replay -s 0 and attaches with -target-select extended-remote. Replays are read-only (rr drops register writes while GDB reports success), have no syscall catchpoints, must never have $_siginfo read (it is wrong and reading it disables reverse execution), end in a synthetic SIGKILL stop that the engine reports as the end of the recording, and honour an interrupt only at the next recorded event. Reverse-stepping past the first instruction ends rr's session, so the engine parks there.` Change the Milestone 10 heading to `— **Complete (2026-12-22)**`, and add under it one line stating the two scoped deviations (decoders are read-only; `LOG` uses the `{expr}` placeholders). In the architecture spec, line 25's "deterministic replay in Milestone 10" stays; add `(shipped: Record and Replay over rr)`.
- [ ] **Step 5: Finalise `CHANGELOG.md`**: the three `Added` entries from Tasks 2, 3 and 5 are present under `[Unreleased]`; merge Task 1's engine entry into the Task 2 entry (one user-visible feature).
- [ ] **Step 6: Full verification.** Run and record the result of each in the commit message body:
  ```bash
  make ci
  go test -race -count=1 -tags novulkan ./...
  make gdb-matrix
  make rr-test
  ```
  Expected: all pass with zero skips; the matrix table shows PASS for GDB 12–18; `build/rr-test.log` shows every `TestRR…` test passing. Then run the rr tests once natively against the host's rr and GDB (`go test -tags 'novulkan rr' -count=1 -run RR ./internal/debug ./internal/app`; needs the Zen workaround of ruling 1 on this machine), and in the running IDE: `Record and Replay (rr)` from the palette on the NASM template, type the input, reverse-step from the end, confirm the toolbar reads `Replay` and the History tab shows the replay status text.
- [ ] **Step 7: Commit.**
  ```bash
  git add docs README.md AGENTS.md CHANGELOG.md
  git commit -m "docs: debugging guide for replay, decoders and annotations; close the rr gate, Milestone 10 complete"
  ```

---

## Deliberately Not Built

| Skipped | Add it when |
| --- | --- |
| A "connect to gdbserver / qemu-user" action | someone needs to debug a remote or emulated target; the attach code is ready |
| Editing MXCSR / FCW bits from the SIMD tab | the read-only rows prove too limiting in teaching use |
| Reusing a recording across Restart | retyping input on restart is reported as a nuisance (tech-debt entry) |
| Opening an rr trace recorded outside the IDE | a user asks for it; `LaunchSpec.ReplayTrace` already takes any trace directory |
| A gutter mark or highlight for annotation lines | users cannot tell which comments are live |
| Annotations in headless snapshots and the grader | a grading workflow wants `ASSERT` as a pass/fail signal |
| An rr version matrix | a second rr or GDB version shows different behaviour |
