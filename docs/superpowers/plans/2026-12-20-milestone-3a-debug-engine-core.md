# Milestone 3a: Debug Engine Core & Debug Keys — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make build → run → step dependable. Replace the blocking GDB calls with an event-driven MI engine that can be interrupted, give the program a real interactive terminal for both Run and Debug, support `file:line` breakpoints in every workspace file, drive it all from one command table bound to debug keys, and prove it with `make ci`, `make gdb-matrix`, and `ayra-ide --doctor`.

**Architecture:**
- `internal/debug` gets an MI connection with one reader goroutine. The reader routes `N^…` result records to the waiting command by token and queues async records (`*running`, `*stopped`, and the `~`/`@`/`&` streams).
- A separate event worker turns those records into `Event`s and runs the snapshot commands. The reader never issues commands, so it cannot deadlock on itself.
- `internal/app.Controller` swaps its `busy` gate for an explicit debug state machine and owns one PTY per Run or Debug session (new package `internal/pty`). The Console pane gets a stdin input row.
- Keys come from one headless command table (`internal/app/commands.go`). The UI parses it and `docs/shortcuts.md` is checked against it.

**Tech Stack:** Go 1.27.5 (`wg.Go`, `t.Context()`, `errors.AsType`, `slices`/`maps`), Gio v0.10.3, gvcode v0.8.2, `golang.org/x/sys/unix` (already in the module graph; promoted to a direct dependency), GNU gdb 12–18 over `--interpreter=mi3`, `as`/`ld`/`gcc`/`nasm`, podman or docker for the GDB matrix. Build and test with `-tags novulkan`.

**Spec:** [`docs/superpowers/specs/2026-12-20-roadmap-milestones.md`](../specs/2026-12-20-roadmap-milestones.md) (Milestone 3a, Research Constraint 1, Gates). Layout names come from [`docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`](../specs/2026-12-20-ayra-ide-architecture-design.md).

## Global Constraints

- `go.mod` stays at `go 1.27.5`. Run the `use-modern-go` skill before editing `.go` files.
- `internal/config`, `workspace`, `lang`, `toolchain`, `debug`, `app`, and the new `internal/pty` import neither `gioui.org` nor `github.com/oligo/gvcode`.
- **No new modules.** Open the PTY with `golang.org/x/sys/unix`, which is already in `go.sum`. Do not add `creack/pty`.
- Launch GDB as `gdb --interpreter=mi3 --quiet --nx -- <binary>`. Never use `mi4`; GDB 12 lacks it.
- Never parse GDB CLI text. Only MI records are parsed. The `~`/`&` stream text is shown to the user as Output and never interpreted.
- Pass every subprocess argument straight to `exec.Command(Context)`. Never use `sh -c`. The one exception is `scripts/gdb-matrix.sh`, which runs on the host and drives the containers.
- Colors come only from `ResolvedTheme.Palette`, and fonts only from the 7 typed sections. New inputs use `components.TextField`, which draws the focus ring.
- Every new exported identifier gets a GoDoc comment that explains why it exists. Record user-visible changes in `CHANGELOG.md` under `[Unreleased]`.
- **Recorded deviations from the roadmap.** These are decided; change them only if the user objects.
  1. Startup adds `-gdb-set mi-async on`. `-exec-interrupt` needs it, and it was verified on GDB 18.1 on 2026-12-20. Breakpoint insertion while the target runs was verified there too.
  2. Register change flags stay a Go diff against the previous stop. This is equivalent to discarding the first `-data-list-changed-registers`, because the first snapshot has no `Changed` flags. `-data-list-changed-registers` is not used.
  3. `-list-features` is not probed. No M3a behavior depends on a feature flag. Add the probe when one does.
  4. `internal/app` is split by concern (`workspace_actions.go`, `run_actions.go`, `debug_actions.go`) instead of the spec's single `actions.go`, which would stay at about 1,200 lines. The spec tree is updated in Task 11.
  5. `toolchain.run_timeout_sec` accepts `0`, meaning no limit. The default stays `5`. Run now has a stdin, so a program waiting for input would otherwise be killed after 5 s. Stop (`Shift+F5`) and Interrupt (`F6`) end it instead.

## Review Focus

1. **Prompt without a newline.** A program prints `Enter name: ` and then blocks on `read`. The prompt must be visible in the Console before the user types. Partial lines are flushed, not held until a newline. Tests are in Task 5.
2. **Last output before exit.** A program writes `bye\n` and calls `exit` immediately. `bye` must appear, and it must appear before the `[run] exit code` line. Drain the PTY to EIO before logging the exit. Tests are in Task 5.
3. **Breakpoint GDB rejects.** Examples: a file not in the binary, or a scratch tab that was not built. The breakpoint is logged as a warning, and the session starts and the other breakpoints apply. Tests are in Task 6.
4. **Stop or Restart during Starting**, while the build or GDB startup is still in flight. No GDB process leaks, the state returns to `DebugIdle`, and stale events from the old session are ignored. Tests are in Task 4.
5. **Output flood.** A program prints in a tight loop. The UI stays responsive, `Logs` stays at or below `maxLogLines`, and Interrupt still works, because target output goes to the PTY and not to the MI stream. Tests are in Task 5.

---

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/app/app.go` (split) | `Controller`, `StateSnapshot`, `NewController`, `Snapshot`, config, logs, shared helpers |
| `internal/app/workspace_actions.go` (new, moved) | Folder, tab, file, and session actions |
| `internal/app/run_actions.go` (new, moved) | `RunBuildAndExec`, build planning, console PTY lifecycle |
| `internal/app/debug_actions.go` (new, moved) | Debug state machine, event consumer, step/interrupt/stop/restart |
| `internal/app/breakpoints.go` (new) | Per-document breakpoint set and path mapping in both directions |
| `internal/app/commands.go` (new) | Command table `{ID, Title, Key}` |
| `internal/debug/debug.go` | `Engine`, `Event`, `Snapshot`, `LaunchSpec`, `Breakpoint` |
| `internal/debug/mi.go` (new) | MI record parser and `miConn` token dispatcher |
| `internal/debug/gdb_mi.go` | `GDBEngine`: startup sequence, event worker, exec/interrupt, breakpoints |
| `internal/pty/pty_linux.go`, `pty_other.go` (new) | `Open() (master, slave *os.File, err error)` |
| `internal/toolchain/toolchain.go` + `tty_linux.go`/`tty_other.go` (new) | `RunConsole` runs the binary on a terminal |
| `internal/toolchain/doctor.go` (new) | `Doctor` reports toolchain binaries and versions |
| `internal/ui/panels/shell.go` (split) | `Shell`, frame loop, shortcut dispatch |
| `internal/ui/panels/{toolbar,editor,inspector,console,statusbar}.go` (new, moved) | The per-panel files the spec names |
| `internal/ui/panels/keymap.go` (new) | Parses `Key` strings into `key.Filter`s |
| `cmd/ayra-ide/main.go` | `flag` parsing and `--doctor` |
| `Makefile`, `scripts/gdb-matrix.sh` (new) | `ci` and `gdb-matrix` targets |
| `docs/shortcuts.md` (new), `docs/configuration.md`, roadmap, architecture spec, `README.md`, `CHANGELOG.md`, `AGENTS.md` | Docs |

---

### Task 0: Toolchain prerequisites (no commit)

`make ci` must fail when a tool is missing, so the machine has to have every tool first. Both of these are missing today.

- [ ] **Step 1:** Install NASM: `sudo pacman -S --needed nasm`.
- [ ] **Step 2:** Build golangci-lint with this Go, because a binary built with an older Go rejects a newer `go.mod`: `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest`.
- [ ] **Step 3:** Verify with `nasm -v && golangci-lint version && gdb --version | head -1 && as --version | head -1 && gcc --version | head -1`. Expected: 5 version lines and no "command not found".
- [ ] **Step 4:** Size the lint backlog: `golangci-lint run | tail -3`. golangci-lint has never run on this repo. If it reports more than about 30 findings, tell the user before Task 9. Fixing them may deserve its own commit.

---

### Task 1: Prerequisite split (pure move, no behavior change)

**Files:**
- Modify: `internal/app/app.go`. Create `internal/app/workspace_actions.go`, `internal/app/run_actions.go`, and `internal/app/debug_actions.go`.
- Modify: `internal/ui/panels/shell.go`. Create `internal/ui/panels/toolbar.go`, `editor.go`, `inspector.go`, `console.go`, and `statusbar.go`.

**Interfaces:** No identifier changes. Later tasks rely only on the file names.

Move these declarations verbatim. Do not rename anything and do not change any body.

| Destination | Declarations |
| --- | --- |
| `app.go` | Consts, `errControllerClosed`, `TabSummary`, `StateSnapshot`, `Controller`, `NewController`, `SetSessionPath`, `ThemesDir`, `Snapshot`, `UpdateConfig`, `AppendLog`, `ClearLogs`, `Close`, `isClosed`, `finishBusy`, `setStatus`, `notify`, `splitPrefixedLines`, `currentAssemblerLocked` |
| `workspace_actions.go` | `OpenFolder`…`UpdateActiveContent`, `RestoreSession`, `RefreshWorkspace`, `loadFolderAsync`, `persistSession`, `setStatusIfWSGen`, `isWSGenStale`, `defaultScratchTitle`, `resolveTargetAssembler`, `openInitialWorkspaceTab`, `firstAssemblyFile`, `findAssemblyFile`, `CycleAssembler`, `switchAssemblerLocked` |
| `run_actions.go` | `RunBuildAndExec`, `prepareBuildLocked` |
| `debug_actions.go` | `ToggleRegisterDecimal`, `ToggleBreakpoint`, `HasBreakpoint`, `StartDebug`, `StepDebug`, `StopDebug`, `stopDebugLocked`, `isDebugGenStale`, `cloneDebugSnapshot` |
| `toolbar.go` | `layoutToolbar` |
| `editor.go` | `layoutEditorPane`, `layoutEditorInfoBar`, `applyEditorStyle`, `rehighlight`, `refreshSyntaxFlavor` |
| `inspector.go` | Placeholder vars, `layoutInspectorPane`, `layoutFlagsStrip`, `layoutRegisters`, `layoutStack` |
| `console.go` | `layoutConsole` |
| `statusbar.go` | `layoutStatusBar` |

Everything else in `shell.go` stays, including `fullWidth` and `flexSpacer`. `unsaved.go`'s methods stay where they are.

- [ ] **Step 1:** Record the declaration set before the move: `git show HEAD:internal/app/app.go HEAD:internal/ui/panels/shell.go | grep -E '^(func|type|var|const) ' | sort > /tmp/claude-1000/before.txt`
- [ ] **Step 2:** Move the code. Each new file gets only the imports it uses (run `goimports -w`, or fix the imports by hand).
- [ ] **Step 3:** Verify nothing was lost: `cat internal/app/{app,workspace_actions,run_actions,debug_actions}.go internal/ui/panels/{shell,toolbar,editor,inspector,console,statusbar}.go | grep -E '^(func|type|var|const) ' | sort | diff /tmp/claude-1000/before.txt -`. Expected: no output.
- [ ] **Step 4:** Run `make vet && go test -race -tags novulkan ./...`. Expected: PASS, with the same test count as before the move.
- [ ] **Step 5:** Verify `wc -l internal/app/app.go internal/ui/panels/shell.go`. Expected: each is under 600 lines.
- [ ] **Step 6:** Commit with `refactor(app,ui): split app.go and shell.go into per-concern files`.

---

### Task 2: MI startup sequence, `starti` entry, and multi-file launch spec (still blocking)

The engine API stays blocking in this task, and mi-async stays **off**. In sync mode `*stopped` is followed by `(gdb)`, and today's `execAndWait`/`drainPrompt` rely on that. Async mode drops the trailing prompt (observed on 18.1), so it waits for the Task 3 dispatcher.

**Files:**
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go`
- Modify: `internal/app/debug_actions.go`, which adapts the breakpoint argument
- Test: `internal/debug/gdb_mi_test.go`, `internal/debug/gdb_mi_linux_test.go`, `internal/app/app_test.go` (fake engine spec assertions)

**Interfaces:**
- Produces:
  ```go
  // debug.go
  type Breakpoint struct { File string; Line int } // File: absolute path as compiled; Line: 1-based
  type LaunchSpec struct {
      BinaryPath  string
      Breakpoints []Breakpoint
      Args        []string
      WorkDir     string
      TTY         string // inferior terminal path for -inferior-tty-set; "" = GDB's own
      Syntax      string // "intel" or "att" for disassembly-flavor; "" = "att"
      StopAtMain  bool   // libc builds: temporary breakpoint at main + -exec-run instead of starti
  }
  // Snapshot gains: File string // frame fullname; "" when the stop has no source
  ```
  `LaunchSpec.SourcePath` is removed.
- Produces (unexported, `gdb_mi.go`): `startupCommands(spec LaunchSpec) []string` and `entryCommands(spec LaunchSpec) []string`.

- [ ] **Step 1: Write the failing unit tests** in `gdb_mi_test.go`:

```go
func TestStartupCommands(t *testing.T) {
	got := startupCommands(LaunchSpec{BinaryPath: "/b", TTY: "/dev/pts/7", Syntax: "intel"})
	want := []string{
		"-gdb-set style enabled off",
		"-gdb-set debuginfod enabled off",
		"-gdb-set confirm off",
		"-gdb-set pagination off",
		"-gdb-set disassembly-flavor intel",
		`-inferior-tty-set "/dev/pts/7"`,
	}
	if !slices.Equal(got, want) { t.Fatalf("got %q\nwant %q", got, want) }
	if got := startupCommands(LaunchSpec{BinaryPath: "/b"}); slices.Contains(got, `-inferior-tty-set ""`) || !slices.Contains(got, "-gdb-set disassembly-flavor att") {
		t.Fatalf("defaults wrong: %q", got)
	}
}

func TestEntryCommands(t *testing.T) {
	if got := entryCommands(LaunchSpec{}); !slices.Equal(got, []string{`-interpreter-exec console "starti"`}) { t.Fatal(got) }
	if got := entryCommands(LaunchSpec{StopAtMain: true}); !slices.Equal(got, []string{"-break-insert -t main", "-exec-run"}) { t.Fatal(got) }
}

func TestStopReasonEntryAndFile(t *testing.T) {
	line := `*stopped,reason="signal-received",signal-name="0",signal-meaning="Signal 0",frame={addr="0x401000",func="_start",file="loop.s",fullname="/w/loop.s",line="4"}`
	if r := stopReason(line); r != "entry" { t.Fatalf("reason %q", r) }
	if f := extractField(line, "fullname"); f != "/w/loop.s" { t.Fatalf("fullname %q", f) }
	if r := stopReason(`*stopped,frame={addr="0x401007"}`); r != "" { t.Fatalf("missing reason must be empty, got %q", r) }
}
```

- [ ] **Step 2:** Run `go test -tags novulkan ./internal/debug -run 'Startup|Entry|StopReason'`. Expected: FAIL (undefined: `startupCommands`).
- [ ] **Step 3: Implement.**
  - Launch with `--interpreter=mi3`.
  - After draining the first prompt, send `startupCommands`. Tolerate `^error` on `style` and `debuginfod` (older GDB lacks them) but fail on the others.
  - Read the register names as today. Read register values with `-data-list-register-values --skip-unavailable x`.
  - Insert each `Breakpoint` with `-break-insert --source <miQuote(File)> --line N`. If an insert fails, skip it and continue. Task 6 owns reporting breakpoint errors.
  - Send every entry command except the last through `command`. Only the last one (`starti` or `-exec-run`) goes through `execAndWait`. Otherwise `-break-insert -t main` would wait forever for a `*stopped`.
  - `stopReason(line)` returns `"entry"` when `signal-name="0"`, otherwise the `reason` field, which may be `""`.
  - `Snapshot.File` comes from `fullname`.
  - Remove the hard-coded `_start`/`main` breakpoint.
- [ ] **Step 4: Adapt the controller.** In `StartDebug`, build `[]debug.Breakpoint{{File: br.SourcePath, Line: l}}` from the existing line set. This moves after the build, because `br.SourcePath` is the compiled path. Also set:
  - `Syntax`: `"intel"` when `lang.DetectSyntaxFlavor(src, string(kind)) == lang.SyntaxIntel`
  - `StopAtMain: req.LinkLibc`

  Then update `fakeDebugEngine` assertions in `app_test.go` that read `spec.SourcePath`/`spec.Breakpoints`.
- [ ] **Step 5: Extend `gdb_mi_linux_test.go`.**
  - `TestGDBEngineStepAndReadMemory` asserts the initial `snap.StopReason == "entry"`, `snap.File == br.SourcePath`, and that `snap.RIP` equals the ELF entry. Read the entry with `debug/elf`: `f.Entry`.
  - `TestGDBEngineLineBreakpoint` uses `Breakpoints: []Breakpoint{{File: br.SourcePath, Line: N}}`.
- [ ] **Step 6:** Run `go test -race -tags novulkan ./internal/debug ./internal/app`. Expected: PASS.
- [ ] **Step 7:** Commit with `feat(debug): mi3 startup sequence, starti entry, file:line launch breakpoints`.

---

### Task 3: MI record parser and token dispatcher (`miConn`)

**Files:**
- Create: `internal/debug/mi.go`, `internal/debug/mi_test.go`

**Interfaces:**
- Produces (unexported; used by Task 4):
  ```go
  type miRecord struct {
      Token int    // 0 when absent
      Kind  byte   // '^' result, '*' exec-async, '=' notify, '~' console, '@' target, '&' log
      Class string // "done","running","error","exit","stopped",... ; "" for stream records
      Line  string // the full raw line, for extractField
      Text  string // unquoted payload of stream records
  }
  func parseMILine(line string) (miRecord, bool) // false for "(gdb)", blank, and unparsable lines
  type MIError struct{ Msg string }              // exported: ^error results; Error() returns Msg
  type miConn struct{ ... }
  func newMIConn(r io.Reader, w io.Writer) *miConn         // starts the single reader goroutine
  func (c *miConn) command(ctx context.Context, mi string) (miRecord, error) // serialized; *MIError on ^error; ErrNotActive after EOF
  func (c *miConn) next() (miRecord, bool)                 // blocks for the next async record ('*','~','@','&'); false after EOF and the queue drains
  func (c *miConn) done() <-chan struct{}                  // closed when the reader hits EOF
  ```
- **Rules:**
  - Drop `=` notify records.
  - The reader never blocks on async delivery. Use an unbounded queue (a slice behind a mutex plus a 1-buffered signal channel).
  - `command` writes `<token><mi>\n` and waits for the result with that token, or for `ctx.Done()` or `done()`.

- [ ] **Step 1: Write failing tests** in `mi_test.go`. Feed canned transcripts through `io.Pipe`.
  - `TestParseMILine`. Expected parses:
    - `5^running` → `{Token:5, Kind:'^', Class:"running"}`
    - `*stopped,frame={addr="0x1"}` → `Class:"stopped"`
    - `~"Starting program\n"` → `Kind:'~'`, `Text:"Starting program\n"`
    - `(gdb) ` → `false`
    - `=thread-group-added,id="i1"` → `Kind:'='`
  - `TestMIConnRoutesResultByToken`: the server writes `*running,thread-id="all"`, then `1^running`, then `(gdb)`. `command` returns `Class:"running"`, and `next()` then yields the `*running` record.
  - `TestMIConnErrorResult`: `1^error,msg="No symbol \"x\""` → `errors.AsType[*MIError](err)` with `Msg == "No symbol \"x\""`.
  - `TestMIConnEOF`: close the server side while `command` waits → `ErrNotActive`, `done()` closed, and `next()` returns `false`.
  - `TestMIConnContextTimeout`: the server never answers; `command` with a 50 ms ctx → `context.DeadlineExceeded`.
  - `TestMIConnAsyncNeverBlocksReader`: the server writes 10,000 `~"x"` lines and then `1^done`. With nobody calling `next()`, `command` still returns within 2 s.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/debug -run 'MI'`. Expected: FAIL (undefined).
- [ ] **Step 3:** Implement `internal/debug/mi.go`. Use a `bufio.Scanner` with a 1 MiB max token. Tokens come from an atomic counter. Store pending results as `map[int]chan miRecord` under a mutex. Unquote stream text with the existing `unquoteMI`.
- [ ] **Step 4:** Run `go test -race -tags novulkan ./internal/debug`. Expected: PASS.
- [ ] **Step 5:** Commit with `feat(debug): MI record parser and token dispatcher`.

---

### Task 4: Event-driven engine, Interrupt, and controller state machine

This is the interface change. The engine and the controller change together so the tree builds at the commit.

**Files:**
- Modify: `internal/debug/debug.go`, `internal/debug/gdb_mi.go` (rewrite the session on top of `miConn`; delete `execAndWait`, `readUntilPrompt`, `drainPrompt`, `command`)
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go`, `internal/app/run_actions.go`, `internal/app/workspace_actions.go` (callers of `stopDebugLocked`)
- Modify: `internal/ui/panels/toolbar.go`, `inspector.go`, `shell.go`
- Test: `internal/debug/gdb_mi_linux_test.go`, `internal/app/app_test.go` (rewrite `fakeDebugEngine`), `internal/ui/panels/shell_test.go`

**Interfaces:**
- Produces (`debug.go`):
  ```go
  var ErrRunning = errors.New("target is running")
  type EventKind uint8
  const ( EventRunning EventKind = iota + 1; EventStopped; EventExited; EventOutput )
  type Event struct {
      Kind     EventKind
      Snapshot Snapshot // EventStopped
      ExitCode int      // EventExited; -1 when killed by a signal
      Text     string   // EventOutput: GDB ~ @ & stream text; EventExited: signal name, if any
  }
  type Engine interface {
      Available() bool
      // Start returns once startup commands are done and the entry command is issued;
      // the entry stop arrives as EventStopped. The channel is closed exactly once when
      // the session ends (after EventExited, on Stop, or when gdb dies). ctx bounds startup only.
      Start(ctx context.Context, spec LaunchSpec) (<-chan Event, error)
      StepInstruction() error // ErrRunning while running, ErrNotActive with no session
      NextInstruction() error
      Continue() error
      Interrupt() error       // -exec-interrupt; nil no-op when already stopped
      ReadMemory(addr uint64, length int) ([]byte, error)
      Stop()                  // idempotent; kills gdb, closes the channel
  }
  ```
  `Snapshot` loses `Running`, `Exited`, `ExitCode`, and `TargetOut`, and gains `Signal string` (e.g. `"SIGINT"`; `""` unless `reason="signal-received"` with a real signal).
- Produces (`app`):
  ```go
  type DebugState uint8
  const ( DebugIdle DebugState = iota; DebugStarting; DebugStopped; DebugRunning )
  // StateSnapshot: remove Debugging bool; add DebugState DebugState
  func (c *Controller) InterruptDebug()
  func (c *Controller) RestartDebug(src string) // StopDebug then StartDebug(src)
  // StepDebug(action string) keeps "si" | "ni" | "continue"; acts only in DebugStopped
  ```

**Engine behavior (pins what the tests check):**
- Startup prepends `-gdb-set mi-async on` (fail if it errors) to Task 2's `startupCommands`.
- **Event worker goroutine** (one per session) loops on `conn.next()`:
  - `*running` sets `running=true` and emits `EventRunning`.
  - `*stopped` with `reason` starting with `exited` emits `EventExited`:
    - `exit-code` is parsed with `strconv.ParseInt(s, 0, 64)` because it is octal.
    - `exited-signalled` gives `ExitCode -1` and `Text` = `signal-name`.
    - Then send `-gdb-exit`, reap GDB, and close the channel.
  - Any other `*stopped` sets `running=false`, gathers registers and stack through `conn.command`, and emits `EventStopped`.
  - `~`, `@`, and `&` records emit `EventOutput`.
  - At the end of the loop (EOF), close the channel.
- Every emit uses `select { case ch <- ev: case <-sess.dead: }` so `Stop` never leaves the worker blocked. The channel buffer is 64.
- **Exec commands** return `ErrRunning` when `running` is set. The exec call sets `running = true` itself as soon as `^running` comes back, before it returns, rather than waiting for the worker to see `*running`. GDB sends `N^running` before `*running` (observed on 18.1), so with key-repeat on F11 a second step could otherwise slip in.
- On `*MIError`, if the engine believed the target was stopped: re-gather the snapshot, emit `EventStopped`, and return the error (Constraint 1: assume still stopped). Otherwise just return the error.
- `ReadMemory` and post-startup commands use a 5 s `context.WithTimeout`.

**Controller behavior:**
- `StartDebug` sets `DebugStarting`. After `dbg.Start` succeeds, it launches `c.wg.Go(func(){ c.consumeDebugEvents(gen, events, br) })`.
  - `busy` covers only the build and startup phase, as today. Step, Interrupt, and Stop do not check `busy`.
- **`consumeDebugEvents`:**
  - Events whose `gen` is stale are drained and ignored.
  - `EventRunning` sets `DebugRunning` and status `warn` `"Running…"`.
  - `EventStopped` sets `DebugStopped`, `debugSnap`, and `activeLine`. Status is `warn`: `"Paused @ line N (RIP 0x…)"`, or `"Interrupted @ line N"` when `Signal == "SIGINT"`.
  - `EventOutput` logs each line with the prefix `[gdb] `.
  - `EventExited` sets `DebugIdle`, cleans up the build, sets status `ok` `"Process exited (N)"`, and logs `[debug] exited with code N`.
  - If the channel closes without `EventExited` while the gen is current, set `DebugIdle`, clean up the build, and set status `err` `"Debugger terminated"`.
- `StepDebug` moves the state from `DebugStopped` to `DebugRunning` under `c.mu` **before** it calls the engine, so repeated keys are dropped. On an engine error, it logs the error and restores `DebugStopped`.
- `StepDebug` and `InterruptDebug` call the engine on a `c.wg.Go` goroutine (they are cheap, but never on the UI thread). An error is logged as `[debug] …` and the state is left unchanged.
- **UI:**
  - The toolbar shows Step/Next/Continue only in `DebugStopped`, plus an `Interrupt` button in `DebugRunning`. Use `p.Warning` and `p.Danger` for its colors.
  - Stop shows in every state except `DebugIdle`.
  - The inspector's `dbg.Running` checks become `snap.DebugState != app.DebugIdle`.

- [ ] **Step 1: Write the failing controller tests** in `app_test.go`. Rewrite `fakeDebugEngine`:
  - It records calls.
  - `Start` returns a test-owned `chan debug.Event`.
  - `Interrupt`, `Continue`, and the step methods append to `calls`.

  Tests:
  - `TestDebugStateMachine`:
    1. Start, then send `EventStopped{Line:4}` → `DebugStopped`, `ActiveLine==4`.
    2. `StepDebug("continue")`, then `EventRunning` → `DebugRunning`.
    3. `StepDebug("si")` while running → no `si` in `calls`.
    4. `InterruptDebug()` → `calls` contains `interrupt`.
    5. `EventStopped{Signal:"SIGINT", Line:6}` → `StatusText` has prefix `"Interrupted @ line 6"`.
    6. `EventExited{ExitCode:3}` → `DebugIdle`, `StatusText=="Process exited (3)"`, build `WorkDir` removed.
  - `TestDebugChannelClosedWithoutExit` → `DebugIdle`, `StatusKind=="err"`, `StatusText=="Debugger terminated"`.
  - `TestStopDuringStarting` (Review Focus 4): the fake `Start` blocks on a test gate. Call `StopDebug()`, release the gate, and send `EventStopped`. Expect `DebugIdle`, the fake's `Stop` called at least once after `Start` returned, and the stale stop ignored (`ActiveLine==0`).
  - `TestRestartDebug`: `RestartDebug` → fake `Start` called twice, `Stop` called between them.
  - `TestDebugOutputEventLogged`: `EventOutput{Text:"warning: x\n"}` → `Logs` contains `"[gdb] warning: x"`.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/app`. Expected: compile FAIL (new API).
- [ ] **Step 3:** Implement the engine and the controller as specified above.
- [ ] **Step 4: Update the GDB integration tests** in `gdb_mi_linux_test.go`. Add a helper `waitEvent(t, ch, kind, 5*time.Second) debug.Event` that fails on timeout or on a closed channel.
  - The existing tests become event-based.
  - New: `TestGDBEngineInterruptInfiniteLoop`. Use a GAS `_start: mov $1,%rax; 1: inc %rax; jmp 1b`.
    1. Start, then wait for `EventStopped` with `StopReason=="entry"`.
    2. `Continue`, then wait for `EventRunning`.
    3. Sleep 200 ms, then `Interrupt`, then wait for `EventStopped` with `Signal=="SIGINT"`.
    4. `NextInstruction`, then wait for `EventStopped`.
    5. `Stop` → the channel closes within 2 s.
  - New: `TestGDBEngineBackToBackSteps`. From the entry stop, call `StepInstruction()` twice with no wait between. The second call returns `ErrRunning`, and exactly one `EventStopped` arrives within 2 s (the channel is quiet for a further 300 ms).
  - Controller: `TestStepKeyRepeatDropped`. In `DebugStopped`, call `StepDebug("si")` three times. The fake records exactly one `si`.
  - `TestGDBEngineConcurrentStopDuringContinue` keeps its intent: `Stop` while running closes the channel and leaves no gdb child. Check the latter with `cmd.ProcessState != nil` through an unexported test hook, or with `syscall.Kill(pid, 0)` returning `ESRCH`.
- [ ] **Step 5: Shell tests.** Update `shell_test.go` for the `DebugState` field rename. Add one assertion: in `DebugRunning` the toolbar lays out the Interrupt button. Use the same layout-probe style as the existing shell tests.
- [ ] **Step 6:** Run `go test -race -count=3 -tags novulkan ./internal/debug ./internal/app ./internal/ui/...`. Expected: PASS, no races.
- [ ] **Step 7:** Commit with `feat(debug,app): event-driven GDB engine with Interrupt and debug state machine`.

---

### Task 5: PTY console for Run and Debug

**Files:**
- Create: `internal/pty/pty_linux.go`, `internal/pty/pty_other.go`, `internal/pty/pty_linux_test.go`
- Modify: `go.mod` (promote `golang.org/x/sys` to a direct dependency with `go mod tidy`)
- Modify: `internal/toolchain/toolchain.go`; create `internal/toolchain/tty_linux.go` and `tty_other.go`
- Modify: `internal/app/app.go`, `run_actions.go`, `debug_actions.go`
- Modify: `internal/config/config.go` (`minRunTimeoutSec = 0`; `0` means no limit)
- Modify: `internal/ui/panels/console.go`, `shell.go`
- Test: `internal/pty/pty_linux_test.go`, `internal/toolchain/toolchain_linux_test.go`, `internal/app/app_test.go`, `internal/debug/gdb_mi_linux_test.go`, `internal/config/config_test.go`

**Interfaces:**
- Produces:
  ```go
  // package pty — "Package pty opens pseudo-terminals that give a run or debug
  // session an interactive stdin/stdout. Headless; no UI imports."
  func Open() (master, slave *os.File, err error) // Linux: /dev/ptmx O_RDWR|O_NOCTTY|O_CLOEXEC via os.OpenFile (pollable: Close unblocks Read), unix.IoctlSetPointerInt(TIOCSPTLCK,0), unix.IoctlGetInt(TIOCGPTN); slave.Name() == "/dev/pts/N". Other OS: errors.ErrUnsupported.
  // termios left at kernel defaults: ICANON+ECHO (the pty echoes typed input; the Console must NOT echo locally), ONLCR (Console strips "\r"), ISIG (0x03 → SIGINT).

  // package toolchain
  // RunConsole runs binaryPath with stdin/stdout/stderr on tty, as session leader
  // with tty as controlling terminal (Linux: Setsid, Setctty, Ctty 0), so 0x03
  // written to the master interrupts it. timeout <= 0 means no limit. RunResult
  // Stdout/Stderr stay empty; output is on the terminal.
  func RunConsole(ctx context.Context, binaryPath string, args []string, workDir string, tty *os.File, timeout time.Duration) (*RunResult, error)

  // package app
  var ErrNoProgram = errors.New("no program is running")
  func (c *Controller) SendConsoleInput(line string) error // writes line+"\n" to the master
  func (c *Controller) SendConsoleEOF() error              // writes "\x04"
  // StateSnapshot gains ProgramRunning bool (a Run is executing).
  // StopDebug also cancels a running Run. InterruptDebug writes "\x03" when a Run is executing.
  ```
- **Console session lifecycle (controller, one function pair used by Run and Debug):**
  - `openConsole()` returns `{master, slave, done chan struct{}}` and starts the pump.
  - The **pump** reads the master in 4 KiB chunks:
    - Carry an incomplete trailing UTF-8 sequence into the next read (`utf8.FullRune`).
    - Strip `\r` and append through `appendProgramOutput`.
    - Exit on any read error (EIO after every slave closes, or `os.ErrClosed`), then close `done`.
  - `endConsole(cs)` closes the slave, waits on `done` for up to 2 s, then closes the master.
  - Run calls `endConsole` after `RunConsole` returns and **before** logging `[run] exit code …`. Debug calls it on `EventExited` or session end, before logging exit.
  - Debug passes `LaunchSpec.TTY = slave.Name()` and keeps its slave open until `endConsole`.
- **`appendProgramOutput(chunk string)`:**
  - Program lines are prefixed `"│ "`.
  - If the last log line is an open program line, the first segment of the chunk appends to it.
  - A chunk not ending in `\n` leaves the line open. Any other `AppendLog` closes it.
  - An open line is force-closed at 4,096 runes.
  - The `maxLogLines` cap still applies.
- **UI (`console.go`):**
  - Under the log list, add an input row: a `components.TextField` over a `widget.Editor{SingleLine: true, Submit: true}`, with hint text `"stdin — Enter sends, Ctrl+D sends EOF"`.
  - It is enabled only when `ProgramRunning || DebugState != DebugIdle`; otherwise it shows the hint `"Run or Debug a program to type input"`.
  - Submit calls `SendConsoleInput(text)` and clears the field.
  - `Ctrl+D`, filtered on the field's tag, calls `SendConsoleEOF()`.
  - `Escape` while the field is focused moves focus back to the code editor with `gtx.Execute(key.FocusCmd{Tag: s.editor})`.
  - Lines prefixed `"│ "` use `p.Success`, replacing the old `stdout │` case.
  - Remove the old `TargetOut` logging.

- [ ] **Step 1: Write failing tests.**
  - `pty_linux_test.go`:
    - `TestOpenRoundTrip`: write `"hi\n"` to the slave; reading the master yields `"hi\r\n"`.
    - `TestCloseUnblocksRead`: a goroutine reads the master; `master.Close()` → the read returns an error within 1 s.
  - `toolchain_linux_test.go`:
    - `TestRunConsoleInteractive`: a GAS program reads up to 64 bytes from fd 0 and writes them to fd 1. Write `"abc\n"` to the master. The master output contains `"abc"` twice (echo + program), and `ExitCode == 0`.
    - `TestRunConsoleCtrlC`: run the infinite loop, then write `"\x03"` → returns with `ExitCode == -1` within 2 s.
  - `app_test.go` (use the real GAS backend and gate on `as`/`ld`; Task 9 turns skips into failures):
    - `TestRunPromptWithoutNewline` (Review Focus 1): the program writes `"Enter: "` then reads stdin. `waitUntil` the last log line is `"│ Enter: "` **before** any input is sent. Then `SendConsoleInput("x")`; the run completes.
    - `TestRunLastOutputBeforeExit` (Review Focus 2): the program writes `"bye\n"` and exits 0. Logs contain `"│ bye"` at an index lower than the line with the prefix `"[run] exit code = 0"`.
    - `TestRunOutputFloodBounded` (Review Focus 5): the program loops writing `"x\n"`. After 1 s, `len(Logs) <= maxLogLines`, and 100 `Snapshot()` calls complete within 1 s total (a loose bound that holds under `-race`). Then `StopDebug()` ends the run (`ProgramRunning` false within 2 s).
    - `TestConsoleInputWithoutProgram`: `SendConsoleInput("x")` → `errors.Is(err, ErrNoProgram)`, and no panic after a run has ended.
    - `TestAppendProgramOutputPartialLines`: a pure unit test. Feed the chunks `"a"`, `"b\nc"`, `"\n"` → lines `"│ ab"`, `"│ c"`. A 5,000-rune chunk without a newline splits at 4,096.
  - `config_test.go`: `Normalize` keeps `RunTimeoutSec == 0`, and maps `-1` to `0`.
  - `gdb_mi_linux_test.go`, the **exit-check test** `TestGDBEngineStdinAndInterruptOnPTY`. Use a GAS `_start` program that reads a line from fd 0, writes `"got:"` + the line to fd 1, then runs an infinite loop.
    1. `pty.Open`, then Start with `TTY: slave.Name()`.
    2. Wait for the entry `EventStopped` and check that `File` ends in the source name.
    3. `Continue`; write `"ping\n"` to the master; the master output contains `"got:ping"` within 2 s.
    4. `Interrupt` → `EventStopped`, `Signal=="SIGINT"`.
    5. `StepInstruction` → `EventStopped`.
    6. `Stop` → the channel closes.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/pty ./internal/toolchain ./internal/app ./internal/debug ./internal/config`. Expected: FAIL (undefined).
- [ ] **Step 3:** Implement as specified. Run uses `RunConsole` with `runTimeout` (`0` = none) and stores `runCancel` so `StopDebug` can cancel it.
- [ ] **Step 4:** Run `go test -race -tags novulkan ./...`. Expected: PASS.
- [ ] **Step 5:** Commit with `feat(app,debug): interactive PTY console for Run and Debug`.

---

### Task 6: Multi-file `file:line` breakpoints, live updates, and path mapping

**Files:**
- Create: `internal/app/breakpoints.go`, `internal/app/breakpoints_test.go`
- Modify: `internal/app/app.go` (state), `debug_actions.go`, `run_actions.go` (`prepareBuildLocked` returns a plan struct)
- Modify: `internal/debug/debug.go`, `gdb_mi.go`
- Test: `internal/app/app_test.go`, `internal/debug/gdb_mi_linux_test.go`

**Interfaces:**
- Produces (`debug`):
  ```go
  // Engine gains:
  // SetBreakpoints makes the session's breakpoints equal bps: inserts missing ones
  // (-break-insert --source F --line N), deletes removed ones (-break-delete <num>),
  // tracking gdb numbers per Breakpoint. Allowed while running (mi-async). Returns
  // errors.Join of per-breakpoint failures as "F:N: <gdb msg>"; the others still apply.
  SetBreakpoints(bps []Breakpoint) error
  ```
  `Start` applies `spec.Breakpoints` through the same code. Startup does not fail on a breakpoint error; the joined error is emitted as `EventOutput{Text: "breakpoint " + err.Error() + "\n"}`.
- Produces (`app`):
  ```go
  type buildPlan struct {
      Req     toolchain.BuildRequest
      Args    []string
      WorkDir string
      DocID   string // ID of the document actually built (entry_file when building from an .inc tab)
  }
  func (c *Controller) prepareBuildLocked(src string) buildPlan
  // c.breakpoints becomes map[string]map[int]struct{} keyed by workspace.Document.ID ("rel/path.s" or "scratch:N").
  // ToggleBreakpoint/HasBreakpoint act on the active document; StateSnapshot.Breakpoints = active document's lines.
  func launchBreakpoints(bps map[string]map[int]struct{}, builtID, builtPath, root string) []debug.Breakpoint
  //   builtID → builtPath (the staged temp copy when the tab was dirty); other workspace IDs → filepath.Join(root, ID);
  //   scratch IDs other than builtID are skipped. Sorted by File, then Line.
  func docForFile(file, builtID, builtPath, root string) (id string, ok bool)
  //   file == builtPath → builtID; file inside root → slash-separated rel path; else false.
  //   Compare filepath.Clean paths, with root passed through filepath.EvalSymlinks once per session.
  ```
- **Verified on GDB 18.1 (2026-12-20).** A `main.s` staged in a temp directory that does `.include "lib.inc"` through `-I <workspace>` reports `fullname="<workspace>/lib.inc"` for the include. `-break-insert --source "<workspace>/lib.inc" --line 2` resolves and hits in both the clean and the staged builds. Only the built document itself needs the temp-path mapping.
- **Controller:**
  - Remember `builtID`/`builtPath`/`root` for the session.
  - On toggle while `DebugState` is `DebugStopped` or `DebugRunning`, call `dbg.SetBreakpoints(launchBreakpoints(...))` on a `c.wg.Go` goroutine and log any error as `[debug] breakpoint …`.
  - On `EventStopped`, map `Snapshot.File` with `docForFile`.
    - If the doc differs from the active tab: a workspace doc calls `c.OpenFile(rel)` (outside `c.mu`); a scratch doc calls `SelectTab`.
    - Store `stopDocID`. `StateSnapshot.ActiveLine` is the stop line only when `ActiveTabID == stopDocID`, otherwise `0`.
    - An unmapped stop (no source) gets status `"Paused @ 0x… (no source)"`.

- [ ] **Step 1: Write failing tests.**
  - `breakpoints_test.go`, table-driven. `TestLaunchBreakpoints` cases:
    - a dirty built doc maps to the temp path
    - a clean built doc maps to `root/ID`
    - an include doc maps to `root/inc/lib.inc`
    - an unbuilt scratch doc is skipped
    - an empty set gives `nil`
  - `TestDocForFile` cases: the temp path maps to the built ID; `root/inc/lib.inc` maps to `"inc/lib.inc"`; `/usr/lib/x.s` gives `false`; `root` itself gives `false`.
  - `app_test.go`:
    - `TestBreakpointsPerDocument`: toggle line 3 in `main.s` and line 2 in `lib.inc`. `HasBreakpoint` follows the active tab. `StartDebug` → the fake spec holds both with the mapped paths.
    - `TestBreakpointToggleWhileDebuggingUpdatesEngine`: in `DebugStopped`, toggle → the fake `SetBreakpoints` receives the new set.
    - `TestStopInOtherFileSwitchesTab`: `EventStopped{File: root+"/lib.inc", Line: 2}` → `ActiveTabID=="lib.inc"`, `ActiveLine==2`.
  - `gdb_mi_linux_test.go`, `TestGDBEngineBreakpointInIncludeFile`, table-driven over `{GAS: main.s + .include "lib.inc"; NASM: main.asm + %include "lib.inc"}` × `{clean build: Source ""; dirty build: Source = text, so main is staged in the temp dir}`. Each `lib.inc` holds a routine called from `_start`.
    1. Breakpoint on the routine's first instruction line in `lib.inc` → after `Continue`, `EventStopped` has `File == <dir>/lib.inc` and `Line ==` that line.
    2. `SetBreakpoints(nil)`, then `Continue` → `EventExited`.
    3. `SetBreakpoints([]Breakpoint{{File: "/nope.s", Line: 1}, valid})` → the error mentions `/nope.s:1`, and the valid one still hits (Review Focus 3).
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/app ./internal/debug -run 'Breakpoint|DocFor|Launch|OtherFile'`. Expected: FAIL.
- [ ] **Step 3:** Implement as specified.
- [ ] **Step 4:** Run `go test -race -tags novulkan ./...`. Expected: PASS. **If only the NASM case fails**, the NASM gate's fallback applies:
  - Keep the NASM case, but change it to assert instruction-level debugging: the entry stop has `RIP == ELF entry`, and `StepInstruction` advances RIP.
  - Add a `// NASM source-line breakpoints in %include files are unsupported: <observed failure>` comment above the case.
  - Record the failure for Task 10. Do not skip.
- [ ] **Step 5:** Commit with `feat(app,debug): multi-file breakpoints with live updates and stop-location tab switch`.

---

### Task 7: Command table, debug keys, and `docs/shortcuts.md`

**Files:**
- Create: `internal/app/commands.go`, `internal/app/commands_test.go`, `internal/ui/panels/keymap.go`, `internal/ui/panels/keymap_test.go`, `docs/shortcuts.md`
- Modify: `internal/ui/panels/shell.go` (replace `handleShortcuts` filters/switch with table dispatch), `toolbar.go` (button labels show keys), `console.go` (focus target)

**Interfaces:**
- Produces (`app`, headless):
  ```go
  type CommandID string
  // Command is one user action: the single source for shortcuts, the M6 palette, keymap presets, and docs/shortcuts.md.
  type Command struct {
      ID    CommandID
      Title string
      Key   string // "Ctrl+Shift+F5" form: modifiers Ctrl, Shift, Alt in that order, then one Gio key name
  }
  func Commands() []Command // returns a copy, in this order:
  ```
  | ID | Title | Key |
  | --- | --- | --- |
  | `run.run` | Run | `Ctrl+F5` |
  | `debug.continue` | Start Debugging / Continue | `F5` |
  | `debug.stop` | Stop | `Shift+F5` |
  | `debug.restart` | Restart Debugging | `Ctrl+Shift+F5` |
  | `debug.interrupt` | Interrupt | `F6` |
  | `debug.toggleBreakpoint` | Toggle Breakpoint | `F9` |
  | `debug.stepOver` | Step Over (ni) | `F10` |
  | `debug.stepInto` | Step Into (si) | `F11` |
  | `console.focus` | Focus Program Input | ``Ctrl+` `` |
  | `file.save` | Save | `Ctrl+S` |
  | `tab.close` | Close Tab | `Ctrl+W` |
  | `tab.new` | New Scratch Tab | `Ctrl+N` |
  | `settings.toggle` | Settings | `Ctrl+,` |
- Produces (`panels`):
  ```go
  func parseKey(s string) (key.Name, key.Modifiers, error) // "Ctrl"→key.ModCtrl (not ModShortcut; macOS remap is M12), "Shift"→ModShift, "Alt"→ModAlt
  func (s *Shell) dispatch(id app.CommandID, snap app.StateSnapshot) bool // returns "state changed"
  ```
- **Dispatch semantics:**
  - `debug.continue`: `StartDebug(editor text)` in `DebugIdle`; `StepDebug("continue")` in `DebugStopped`; ignored otherwise.
  - `debug.stop`: `StopDebug()`, which also stops a Run.
  - `debug.restart`: `RestartDebug(editor text)`.
  - `debug.toggleBreakpoint`: `ToggleBreakpoint(caret line)` using `s.editor.CaretPos()`.
  - `console.focus`: `gtx.Execute(key.FocusCmd{Tag: &s.consoleInput})`.
  - The existing save/close/new/settings behavior is unchanged, including the guards on settings-open and explorer-prompt.
- **Escape is not a command.** It stays a contextual dismiss, with today's logic, and `docs/shortcuts.md` lists it under "Contextual keys".
- With the unsaved prompt open, only Escape acts, as today. With Settings open, only `settings.toggle` acts.
- Toolbar labels add the key: `"Continue (F5)"`, `"Step (F11)"`, `"Next (F10)"`, `"Interrupt (F6)"`, `"■ Stop (Shift+F5)"`, `"▶ Run (Ctrl+F5)"`, and Debug becomes `"● Debug (F5)"`. Read the keys from `Commands()`; never hard-code them twice.

- [ ] **Step 1: Write failing tests.**
  - `commands_test.go`:
    - `TestCommandsUnique`: no duplicate IDs and no duplicate keys.
    - `TestShortcutsDocMatchesTable`: read `../../docs/shortcuts.md`. For each command it contains the row ``"| `"+Key+"` | "+Title+" | `"+string(ID)+"` |"``, and it has no other row that starts with ``"| `"`` inside the commands table.
  - `keymap_test.go`:
    - `TestParseKeyAllCommands`: every `app.Commands()` key parses without error.
    - `TestParseKey` table: `"Ctrl+Shift+F5"` → `("F5", ModCtrl|ModShift)`; `"F9"` → `("F9", 0)`; `"Ctrl+,"` → `(",", ModCtrl)`; `"Ctrl+"` → error; `"Hyper+F1"` → error.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/app ./internal/ui/panels -run 'Commands|Shortcuts|ParseKey'`. Expected: FAIL.
- [ ] **Step 3:** Implement. Build the `key.Filter` slice once in `NewShell` (`Required: mods`, no `Optional`, so `F5` does not also fire on `Shift+F5`). Write `docs/shortcuts.md` with an intro line, the commands table (columns `Key | Command | ID`), and a "Contextual keys" section: Escape closes Settings/prompts or leaves Program Input; Enter/Ctrl+D apply in Program Input.
- [ ] **Step 4:** Run `go test -race -tags novulkan ./...`. Expected: PASS.
- [ ] **Step 5: Manual key check.** Run `make run` with a GAS stdin program open. Check that `F5` (start), `F10`, `F11`, `F9`, `F5` (continue), ``Ctrl+` `` then typing + Enter, `Escape`, `F6`, and `Shift+F5` each act **while the code editor has focus**. If gvcode consumes a key, record which one and register that filter on the editor's tag as well.
- [ ] **Step 6:** Commit with `feat(ui): command table with debug keys and docs/shortcuts.md`.

---

### Task 8: `ayra-ide --doctor`

**Files:**
- Create: `internal/toolchain/doctor.go`, `internal/toolchain/doctor_test.go`
- Modify: `cmd/ayra-ide/main.go`

**Interfaces:**
- Produces:
  ```go
  // ToolStatus reports one external binary the IDE shells out to.
  type ToolStatus struct {
      Name    string
      Path    string // "" when not on PATH
      Version string // first non-empty line of the version output
      Err     error  // not found, or the version command failed
  }
  func Doctor(ctx context.Context) []ToolStatus // as, ld, gcc, gdb, nasm in that order; nasm uses -v, others --version; 5 s timeout each
  func checkTool(ctx context.Context, name string, args ...string) ToolStatus
  ```
- `main.go`:
  - Parse `flag.Bool("doctor", false, "report toolchain binaries and exit")` in `main()` **before** `gioapp.Main`.
  - With `--doctor`, print one line per tool and `os.Exit(0)` only when no `Err`, otherwise `os.Exit(1)`. Line format:
    - found: `fmt.Sprintf("%-4s %-5s %s  %s", "ok", name, path, version)`
    - missing: `"MISSING <name>  install <name> and make sure it is on PATH"`
  - GDB whose major version, parsed with `` `(\d+)\.\d+` ``, is below 12 prints `warn` instead of `ok` and does not fail.
  - The positional path becomes `flag.Arg(0)` and replaces `os.Args[1]`.

- [ ] **Step 1: Write failing tests** in `doctor_test.go`:
  - `TestCheckToolMissing`: `checkTool(ctx, "ayra-ide-no-such-tool", "--version")` → `Err != nil`, `Path == ""`.
  - `TestCheckToolFound`: `checkTool(ctx, "go", "version")` → `Err == nil` and `Version` has prefix `"go version"`.
  - `TestDoctorOrder`: the names are `as, ld, gcc, gdb, nasm`.
- [ ] **Step 2:** Run `go test -tags novulkan ./internal/toolchain -run 'Tool|Doctor'`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `make build && ./ayra-ide --doctor; echo "exit=$?"`. Expected: 5 `ok` lines and `exit=0`. Then `PATH=/usr/bin/nope ./ayra-ide --doctor; echo "exit=$?"` → `MISSING` lines and `exit=1`. No window opens either time.
- [ ] **Step 5:** Commit with `feat: ayra-ide --doctor reports toolchain binaries and versions`.

---

### Task 9: `make ci` (zero skips)

**Files:**
- Modify: `Makefile`, `.gitignore` (`.ci-test.log`)
- Modify: test files whose skips are not tool-based (see Step 1)

**Interfaces:** None. Make targets only.

```make
SHELL := bash
.PHONY: ci
ci: build vet lint
	./$(BIN) --doctor
	set -o pipefail; $(GO) test -race -count=1 -tags $(TAGS) -v ./... 2>&1 | tee .ci-test.log
	@if grep -E -- '--- SKIP' .ci-test.log; then echo "make ci: skipped tests count as failures (see above)"; exit 1; fi
```

- [ ] **Step 1:** Run `grep -rn 't.Skip' --include=*_test.go internal`. Every one of the 19 hits must be a missing-tool skip (`as`, `ld`, `gcc`, `gdb`, `nasm`). Remove any other kind of skip, or turn it into a real assertion, and list it in the commit message.
- [ ] **Step 2:** Prove the skip gate fails. Make a temporary local edit that adds `t.Skip("probe")` to one test and run `make ci`. Expected: it ends with `make ci: skipped tests count as failures`. Revert the edit. Task 8 Step 4 already proves that `--doctor` exits 1.
- [ ] **Step 3:** Run `make ci`. Expected: exit 0, no `--- SKIP` lines, and lint clean (fix any findings in this task).
- [ ] **Step 4:** Commit with `build: make ci runs vet, lint, race tests and fails on any skipped test`.

---

### Task 10: `make gdb-matrix` and gate closure

**Files:**
- Create: `scripts/gdb-matrix.sh`
- Modify: `Makefile` (`gdb-matrix` target; `CONTAINER ?= podman`)
- Modify: `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` (Gates table, Constraint 1 text)

**Interfaces:** `make gdb-matrix` exits 0 only when every listed GDB major passes.

**Script contract:**
1. Build once on the host: `CGO_ENABLED=0 go test -c -tags novulkan -o build/debug.test ./internal/debug`. The binary is static, so the images need no Go.
2. For each `major image install-cmd` row, run:

   `$CONTAINER run --rm --cap-add=SYS_PTRACE --security-opt seccomp=unconfined -v "$PWD/build:/w:ro" <image> sh -c '<install gdb binutils nasm> && gdb --version | head -1 && /w/debug.test -test.v -test.count=1 -test.run "GDB"'`

   The `sh -c` runs inside the container only.
3. Assert that the major version in the `gdb --version` line equals the row's major. A mismatch counts as a failure, labeled `image drift`.
4. Treat any `--- SKIP` in the output as a failure.
5. Print a summary table `major | image | gdb version | result`.

**Candidate rows.** Image-to-version mappings come from memory and are **unverified**. Step 2 checks them.

| GDB | Image | Install |
| --- | --- | --- |
| 12 | `ubuntu:22.04` | `apt-get update && apt-get install -y gdb binutils nasm` |
| 13 | `debian:bookworm` | same |
| 14 | `fedora:40` | `dnf install -y gdb binutils nasm` |
| 15 | `ubuntu:24.04` | apt |
| 16 | `debian:trixie` | apt |
| 17 | `fedora:43` | dnf |
| 18 | `archlinux:latest` | `pacman -Sy --noconfirm gdb binutils nasm` |

- [ ] **Step 1:** Write the script and the Makefile target.
- [ ] **Step 2:** Run `make gdb-matrix`. For each `image drift` row, try another image (Alpine `apk add gdb binutils nasm`, other Fedora or Ubuntu tags). If no image provides a major, remove the row and record that major as a gap in Step 4. Do not fake it.
- [ ] **Step 3:** For each failing major, fix the engine. The likely cause is a `-gdb-set` that older GDB rejects; add it to the tolerated list. Run `make ci` again after each fix. Repeat until the matrix is green.
- [ ] **Step 4: Close the gates** in the roadmap:
  - **GDB 12–17 row:** close it with the date and the passing majors and images, and name any gap major as an open item.
  - **NASM row:** close it with the Task 6 result. Either "source-line breakpoints in `%include` files verified on GDB X–Y", or the fallback "NASM debugging is instruction-level only; `%include` line tables fail with: …". Add the same fallback sentence to `docs/configuration.md`'s NASM note.
  - **Constraint 1:** replace "The engine currently launches `mi2` without the fix" with the mi3 + mi-async facts.
- [ ] **Step 5:** Commit with `test: GDB 12–18 container matrix; close NASM and GDB-version gates`.

---

### Task 11: Docs, changelog, and exit check

**Files:**
- Modify: `CHANGELOG.md`, `README.md` (status section, link to `docs/shortcuts.md`, `--doctor`, `make ci`/`make gdb-matrix`), `docs/configuration.md` (`run_timeout_sec: 0`, Program Input console, NASM note from Task 10)
- Modify: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md` (file tree: the `internal/app` concern files, `breakpoints.go`, `commands.go`, `internal/debug/mi.go`, `internal/pty/`, `internal/toolchain/doctor.go`, `panels/keymap.go`)
- Modify: `AGENTS.md` (add `internal/pty` to the headless list in Boundary Rule 1)

- [ ] **Step 1:** Write the docs. `CHANGELOG.md` `[Unreleased]` covers:
  - Added: Interrupt, interactive program console for Run and Debug, debug keys, multi-file breakpoints, `--doctor`, `make ci`, `make gdb-matrix`.
  - Changed: entry stop now uses `starti`; GDB runs over mi3; `run_timeout_sec` accepts `0`.
  - Removed: the stdout/stderr split in Run output (one terminal now).
- [ ] **Step 2:** Run `make ci`. Expected: exit 0 (the shortcut-doc test guards `docs/shortcuts.md`).
- [ ] **Step 3: Exit check (manual, keyboard only)**:
  1. Run `./ayra-ide <folder>`, where the folder holds a GAS `_start` program that reads stdin and then loops forever.
  2. Press `F5`: it stops at `_start`, and the gutter and status show line 1 of code.
  3. Press `F11` twice: the registers update.
  4. Press `F9` on a later line, then `F5`: it runs.
  5. Press ``Ctrl+` ``, type `hello` and Enter: the Console shows the echo and the program's output.
  6. Press `Escape`, then `F6`: the status shows `Interrupted @ line N` and the session is alive.
  7. Press `F10`: it steps.
  8. Press `Shift+F5`: the state is idle and `pgrep -f "gdb --interpreter=mi3"` prints nothing.

  Repeat steps 2–7 with the NASM version if the NASM gate passed.
- [ ] **Step 4:** Commit with `docs: Milestone 3a debugger core, debug keys, console, verification`.

---

## Self-Review Notes

- **Spec coverage:**

  | Roadmap item | Task |
  | --- | --- |
  | Prerequisite refactor | 1 |
  | Event-driven engine and Interrupt | 3, 4 |
  | MI startup: `starti`, tolerant `*stopped`, regno lookup with `--skip-unavailable`, RFLAGS from hex | 2, 4 |
  | Inferior PTY, and Run on the same console | 5 |
  | Command table, F5 family, F9–F11, Interrupt key, `docs/shortcuts.md` | 7 |
  | Multi-file breakpoints including include files | 6 |
  | `make ci` | 9 |
  | `make gdb-matrix` | 10 |
  | `--doctor` | 8 |
  | Exit check | 5 (headless test), 11 (manual) |
  | Gates | 6, 10 |

- `-data-list-changed-registers` and `-list-features` are deliberately not used; see Global Constraints deviations 2 and 3.
- **Skipped:** persisting breakpoints across restarts, breakpoints following a file rename, and ANSI escape rendering in the Console. Add them when a milestone needs them.
