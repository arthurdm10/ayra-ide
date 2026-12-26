# Milestone 9b — Headless Tools (Snapshots, Testcase Runner, Batch Grader & Size Report) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a versioned JSON and plain-text snapshot of the IDE's debug state, an `ayra-ide --headless` mode that produces it with no window, a testcase runner (fixture stdin, expected stdout and exit code) in the IDE and as a batch grader CLI that can dump final registers and memory, and a per-section and per-symbol size report.

**Architecture:** `internal/app` gains a serializable `HeadlessSnapshot` DTO built from `StateSnapshot`. A new pure-Go package `internal/headless` drives the existing `app.Controller` through its public API, using the injected `invalidate` callback as its wake-up signal, so the CLI exercises exactly the code the window does. `internal/toolchain` gains stdin-fed runs, testcase loading and diffing, and an ELF size analysis on stdlib `debug/elf`. `cmd/ayra-ide/main.go` parses the mode flags and returns before any Gio window is created, as `--doctor` does today.

**Tech Stack:** Go 1.27.5 (stdlib `flag`, `encoding/json`, `debug/elf`), GNU GDB 12–18 (MI3), GNU `as` + `ld`, NASM 2.16+.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 9: Correctness, Workflow & Headless Tools" (lines 172–179), bullets 4–6 and the exit check; "Milestone 11" (line 192: snapshots must carry registers, flags and dialect). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

**Scope split:** This is the CLI half of Milestone 9. The ABI checker, breakpoint pipeline, refactoring and listings are in `2026-12-21-milestone-9a-correctness-workflow.md`. The plans share no code and can run in either order; whichever finishes second marks Milestone 9 complete (Task 6 here).

**Deviation from the roadmap text:** the roadmap names `ld -Map`, `size -A` and `nm -S` as the size report's sources. Task 5 reads the ELF file with stdlib `debug/elf` instead. Probed on this machine, `nm -S` prints no size for assembly code labels (`_start`, `helper`) and 1 byte for a 3-byte NASM string, and `ld -Map` adds only per-object rows for a program built from one object. `debug/elf` gives the same section table as `size -A` without scraping tool text or adding two binaries to `--doctor`. Task 6 records this in the roadmap.

---

## Global Constraints

- Headless core (`internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty`, `internal/app`, and the new `internal/headless`) MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md rule 1).
- `internal/debug` stays stdlib-only. This plan adds no `debug.Engine` method.
- Manual wiring only: `cmd/ayra-ide/main.go` constructs `toolchain.NewLinuxBackends()` and `debug.NewGDBEngine()` and passes them in. No DI framework, no new module dependency.
- A CLI mode must return before `gioapp.Main()` and before any `gioapp.Window` is constructed, and must work with `DISPLAY` and `WAYLAND_DISPLAY` unset.
- Subprocess arguments go directly to `exec.CommandContext` (never `sh -c`), always with a `context.Context` timeout. Paths from the command line are cleaned with `filepath.Clean` and made absolute before use; a project-relative path goes through `workspace.SafeJoin`.
- Every new user action in the IDE gets a `CommandID` in `internal/app/commands.go`, a handler in `Shell.dispatch`, and a row in `docs/shortcuts.md` (`TestShortcutsDocMatchesTable`, `TestEveryCommandHasHandler`).
- CLI exit codes: `0` success; `1` the program, build or a testcase failed; `2` usage or I/O error. Results go to stdout, messages to stderr.
- JSON output carries `"schema": 1`. Changing or removing a field after this milestone requires bumping it.
- Build and test with `-tags novulkan`. `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`, zero `--- SKIP`) must pass after every task. Modern Go 1.27 idioms (`use-modern-go`).
- Record each user-visible change under `CHANGELOG.md` `[Unreleased]` in the task that introduces it. Concise intent-focused GoDoc on every exported type, interface and function, and a `// Package headless …` comment.

---

## Empirically Verified Rulings (probed on GNU GDB 18.1, NASM 3.02, GNU binutils 2.47, x86-64 Linux)

1. **Final state before exit.** `catch syscall exit exit_group` stops at `*stopped,reason="syscall-entry",syscall-number="60",syscall-name="exit",…` with registers and memory still readable (`$rdi` is the exit code). The engine already exposes this as `ContinueUntilSyscall()` plus `Snapshot.Syscall{Phase: "entry", Number: 60 | 231}`, so "final registers and memory" means the state at the entry of `exit` (60) or `exit_group` (231). A program that dies from a signal never gets there; its final state is the crash stop.
2. **Symbol sizes.** `nm -S -n` on a NASM binary: `_start`, `_start.loop` and `helper` have no size; `msg` (3 bytes) reports 1. `size -A` matches the ELF section headers (`.text 48`, `.data 7`). Linker symbols `__bss_start`, `_edata`, `_end` sit at or past the end of `.data`.
3. **Terminal stdin.** A debugged program reads from a pseudo-terminal in canonical mode: `^D` (0x04) means end-of-file only at the start of a line; after a partial line it just flushes that line. A line longer than 4095 bytes is cut by the kernel.

---

## Review Focus

1. **Truncated output must never pass.** `toolchain.run` caps stdout at 1 MiB and the cap is invisible in `RunResult` today; a program printing the expected text followed by garbage past the cap would compare equal. → `TestRunTestcaseTruncatedOutputFails` (Task 3).
2. **A program that never exits must not hang the batch.** `toolchain.run_timeout_sec: 0` means "no limit" in the IDE; the grader and `--headless` need their own bound, and a timed-out debug run must leave no `gdb` or program process behind. → `TestRunTestcaseTimesOut` (Task 3), `TestRunSnapshotTimeoutKillsSession` (Task 2).
3. **A missing final newline is the commonest wrong answer.** The diff must say so in words, not as an empty-string mismatch on a line that does not exist. → `TestDiffOutput` (Task 3).
4. **One broken submission must not stop the others.** A build error, a crash or a timeout in one program is that program's result. → `TestRunGradeContinuesAfterBuildFailure` (Task 4).
5. **Stdin without a trailing newline under the debugger.** One `^D` would leave the program blocked in `read`. → `TestRunSnapshotUntilExitWithStdin` (Task 2).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/app/headless.go`, `headless_test.go` | create | `HeadlessSnapshot`, `Hex64`, `HexBytes`, `NewHeadlessSnapshot`, `FormatHeadlessText` |
| `internal/app/app.go`, `debug_actions.go`, `memory.go`, `workspace_actions.go` | modify | `StateSnapshot.StopSeq`, `SetAssembler`, `SetMemoryLength` |
| `internal/headless/headless.go`, `wait.go` | create | package comment, `Deps`, controller construction, wait-for-state helper |
| `internal/headless/snapshot.go`, `snapshot_linux_test.go` | create | `RunSnapshot` |
| `internal/headless/grade.go`, `grade_linux_test.go`, `testdata/grade/*` | create | `RunGrade`, report types and text form |
| `internal/headless/size.go`, `size_linux_test.go` | create | `RunSize` |
| `internal/toolchain/testcase.go`, `testcase_test.go`, `testcase_linux_test.go` | create | `Testcase`, `LoadTestcases`, `RunTestcase`, `DiffOutput` |
| `internal/toolchain/toolchain.go` | modify | `RunInput`, `RunResult.Truncated` |
| `internal/toolchain/sizereport.go`, `sizereport_linux_test.go` | create | `AnalyzeSizes`, `FormatSizeReport` |
| `internal/workspace/project.go`, `workspace_test.go` | modify | `ProjectConfig.TestsDir` (`tests_dir`) |
| `internal/app/test_actions.go`, `test_actions_test.go` | create | `RunTestcases`, `ShowSizeReport` |
| `internal/app/commands.go`, `internal/ui/panels/shell.go`, `shortcuts_test.go` | modify | two palette commands |
| `cmd/ayra-ide/main.go`, `cli.go`, `cli_test.go` | modify/create | flag parsing and mode dispatch before the window |
| `Makefile` | modify | no-display grading step in `ci` |
| `docs/headless.md` | create | CLI reference, JSON schema, testcase layout |
| `docs/configuration.md`, `docs/shortcuts.md`, `README.md`, `AGENTS.md`, `CHANGELOG.md`, roadmap and architecture specs | modify | `tests_dir`, commands, package list, M9 completion |

---

### Task 1: Versioned Headless Snapshot (JSON & Plain Text)

**Files:**
- Create: `internal/app/headless.go`, `internal/app/headless_test.go`
- Docs: `CHANGELOG.md`

**Interfaces:**
- Consumes: `StateSnapshot`, and the `export.go` formatters `FormatRegistersText`, `FormatStackText`, `FormatMemoryText`.
- Produces in `internal/app/headless.go`:
  ```go
  const HeadlessSchema = 1

  // Hex64 is a 64-bit value written to JSON as "0x" + 16 lowercase hex digits,
  // because JSON numbers lose precision above 2^53.
  type Hex64 uint64 // MarshalJSON / UnmarshalJSON

  // HexBytes is a byte run written to JSON as two hex digits per byte, with
  // "??" for a byte that could not be read.
  type HexBytes struct {
      Data  []byte
      Valid []bool
  } // MarshalJSON / UnmarshalJSON

  type HeadlessSnapshot struct {
      Schema      int                  `json:"schema"`
      Assembler   string               `json:"assembler"`             // "gas" or "nasm"
      Syntax      string               `json:"syntax"`                // "intel" or "att"
      State       string               `json:"state"`                 // "idle", "starting", "stopped", "running"
      Status      string               `json:"status"`                // status-bar text
      StopReason  string               `json:"stop_reason,omitempty"`
      Signal      string               `json:"signal,omitempty"`
      File        string               `json:"file,omitempty"`        // document of the stop
      Line        int                  `json:"line,omitempty"`        // 1-based
      Instruction string               `json:"instruction,omitempty"` // disassembly at RIP
      Registers   []HeadlessRegister   `json:"registers"`
      Flags       []HeadlessFlag       `json:"flags"`
      Stack       []HeadlessStackSlot  `json:"stack"`
      Memory      *HeadlessMemory      `json:"memory,omitempty"`
      Diagnostics []HeadlessDiagnostic `json:"diagnostics"`
      Console     []string             `json:"console"`
  }
  type HeadlessRegister struct {
      Name    string `json:"name"`
      Value   Hex64  `json:"value"`
      Changed bool   `json:"changed,omitempty"`
  }
  type HeadlessFlag struct {
      Name string `json:"name"`
      Set  bool   `json:"set"`
  }
  type HeadlessStackSlot struct {
      Offset  int    `json:"offset"`
      Address Hex64  `json:"address"`
      Value   Hex64  `json:"value"`
      Symbol  string `json:"symbol,omitempty"`
  }
  type HeadlessMemory struct {
      Expr    string   `json:"expr"`
      Address Hex64    `json:"address"`
      Bytes   HexBytes `json:"bytes"`
      Error   string   `json:"error,omitempty"`
  }
  type HeadlessDiagnostic struct {
      File     string `json:"file"`
      Line     int    `json:"line"`
      Col      int    `json:"col,omitempty"`
      Severity string `json:"severity"` // "error" or "warning"
      Message  string `json:"message"`
  }

  // NewHeadlessSnapshot copies the serializable part of s.
  func NewHeadlessSnapshot(s StateSnapshot) HeadlessSnapshot
  // FormatHeadlessText renders the same content for people.
  func FormatHeadlessText(s StateSnapshot) string
  ```
- Mapping rules: register names are lowercased (`debug.Snapshot` holds `RAX`; the JSON holds `rax`); slices are never nil (an idle snapshot marshals `"registers":[]`, not `null`). `File`/`Line` are `s.ActiveRelPath`/`s.ActiveLine` when `ActiveLine > 0`. `Memory` is nil when `s.MemoryRegion.Data` is empty and `s.MemoryError == ""`. `Syntax` is `s.DisasmFlavor`. `Console` is `s.Logs`.
- `FormatHeadlessText` layout: a header of `key: value` lines (`assembler`, `syntax`, `state`, `status`, then `stop: <file>:<line> <reason>` when stopped), then the sections `== registers ==`, `== stack ==`, `== memory <expr> ==`, `== diagnostics ==`, `== console ==`, each followed by the matching `export.go` formatter's text (registers in hex), one diagnostic `Row` per line, one console line per line. A section with nothing to show is omitted.

- [ ] **Step 1: Write failing tests** in `internal/app/headless_test.go`:
  - `TestHex64JSON`: `Hex64(0)` ↔ `"0x0000000000000000"`; `Hex64(math.MaxUint64)` ↔ `"0xffffffffffffffff"`; unmarshalling `"12"`, `"0xzz"` or `17` is an error.
  - `TestHexBytesJSON`: `{Data: {0x48, 0, 0xff}, Valid: {true, false, true}}` ↔ `"48??ff"`; `""` ↔ empty; an odd-length string or `"4?"` is an error.
  - `TestHeadlessSnapshotRoundTrip` (the roadmap's exit check): build a `StateSnapshot` with `rax = 0xffffffffffffffff`, one set and one clear flag, two stack slots, a 4-byte memory region with one invalid byte, one error diagnostic and two console lines; `json.Marshal(NewHeadlessSnapshot(s))`, unmarshal into a new value, and require `reflect.DeepEqual` with the original and byte-identical output when marshalled again.
  - `TestHeadlessSnapshotIdleHasNoNulls`: the JSON of `NewHeadlessSnapshot(StateSnapshot{})` contains `"registers":[]`, `"console":[]`, `"schema":1` and no `null`.
  - `TestFormatHeadlessText`: the stopped snapshot above yields the header lines, `== registers ==` and `== console ==` in that order; an idle snapshot with one diagnostic yields the header and `== diagnostics ==` only.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/app -run 'TestHex64JSON|TestHexBytesJSON|TestHeadlessSnapshot|TestFormatHeadlessText'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `internal/app/headless.go`.
- [ ] **Step 4: Run** the Step 2 command, then `make ci`. Expected: PASS, zero skips.
- [ ] **Step 5: Commit.**
  ```bash
  git add internal/app/headless.go internal/app/headless_test.go CHANGELOG.md
  git commit -m "feat(app): versioned headless snapshot with JSON and text forms"
  ```

---

### Task 2: Headless Driver & `ayra-ide --headless`

**Files:**
- Create: `internal/headless/headless.go`, `internal/headless/wait.go`, `internal/headless/snapshot.go`, `internal/headless/snapshot_linux_test.go`
- Create: `cmd/ayra-ide/cli.go`, `cmd/ayra-ide/cli_test.go`; Modify: `cmd/ayra-ide/main.go`
- Modify: `internal/app/app.go`, `internal/app/debug_actions.go` (`consumeDebugEvents`), `internal/app/memory.go`, `internal/app/workspace_actions.go`, `internal/app/app_test.go`
- Docs: `CHANGELOG.md`

**Interfaces:**
- Consumes (Task 1): `app.NewHeadlessSnapshot`, `app.FormatHeadlessText`. Existing controller API: `NewController`, `OpenPath`, `Snapshot`, `ToggleBreakpoint`, `StartDebug`, `StepDebug("continue" | "si")`, `ContinueUntilSyscall`, `JumpMemory`, `SendConsoleInput`, `SendConsoleEOF`, `StopDebug`, `Close`.
- Produces in `internal/app`:
  ```go
  // StateSnapshot gains: StopSeq uint64 // +1 on every stop that is not a "refresh"
  // SetAssembler selects kind when a backend for it is available.
  func (c *Controller) SetAssembler(kind toolchain.Kind) bool
  // SetMemoryLength sets how many bytes the memory view reads, clamped to 1..4096.
  func (c *Controller) SetMemoryLength(n int)
  ```
  The memory view's length was the constant `defaultMemoryReadLen = 128`; it becomes a controller field with that default.
- Produces in `internal/headless`:
  ```go
  // Deps are the concrete backends, wired by cmd/ayra-ide.
  type Deps struct {
      Backends []toolchain.Backend
      Engine   debug.Engine
  }
  type SnapshotOptions struct {
      Path      string        // assembly source file
      Assembler string        // "gas", "nasm", or "" to choose by extension
      Breaks    []int         // 1-based lines in Path
      Steps     int           // single steps after the stop
      UntilExit bool          // run to the entry of exit/exit_group
      Stdin     []byte        // program input
      MemExpr   string        // "" = no memory section
      MemLen    int           // 0 = 128
      Format    string        // "json" (default) or "text"
      Timeout   time.Duration // whole run; 0 = 10s
  }
  // RunSnapshot builds Path, runs it under the debugger as opts describe, writes
  // one snapshot to stdout, and returns the process exit code.
  func RunSnapshot(ctx context.Context, opts SnapshotOptions, deps Deps, stdout, stderr io.Writer) int
  // capture is RunSnapshot without the printing, for the grader (Task 4).
  func capture(ctx context.Context, opts SnapshotOptions, deps Deps) (app.StateSnapshot, error)
  ```
- Assembler by extension: `.asm` and `.nasm` → `nasm`; anything else → `gas`.
- Produces in `cmd/ayra-ide/cli.go`:
  ```go
  // runCLI handles the windowless modes. handled is false when args ask for the
  // window; path is then the file or folder to open.
  func runCLI(args []string, deps headless.Deps, stdout, stderr io.Writer) (code int, handled bool, path string)
  ```
  Flags (stdlib `flag.NewFlagSet("ayra-ide", flag.ContinueOnError)`): mode booleans `--doctor`, `--headless` (and, later tasks, `--grade`, `--size`); options `--assembler`, `--break` (comma-separated lines), `--steps`, `--until-exit`, `--stdin FILE`, `--mem EXPR`, `--mem-len N`, `--format`, `--timeout SEC`. The target is the single positional argument.

**Driver contract (`capture`):**
1. Construct a controller with `config.DefaultConfig()`, empty config and theme paths, and an `invalidate` that does a non-blocking send on a 1-slot channel. `waitFor(ctx, cond func(app.StateSnapshot) bool)` re-checks `ctrl.Snapshot()` on every signal and every 50 ms, and returns `ctx.Err()` on timeout.
2. `OpenPath(abs)`, wait until the file's tab is active; `SetAssembler`; `ToggleBreakpoint` for each `Breaks` line.
3. `StartDebug(active content)`; wait until `DebugState == DebugStopped`, or until the controller is idle and not busy again, which means the build or launch failed: return that snapshot (its `Diagnostics` say why) with an error.
4. Feed the program's input, always: `SendConsoleInput` the content when `Stdin` is non-empty, then `SendConsoleEOF()` once when `Stdin` is empty or ends in `\n`, and twice otherwise (ruling 3). A program that reads with no `--stdin` therefore sees end-of-file instead of blocking.
5. Advance, waiting after each command for `StopSeq` to grow or `DebugState` to become `DebugIdle`:
   - `UntilExit`: repeat `ContinueUntilSyscall()` until the stop's `Debug.Syscall` has `Phase == "entry"` and `Number` 60 or 231, or `Debug.Crash != nil`, or the session ended.
   - otherwise, when `Breaks` is non-empty: one `StepDebug("continue")`.
   - then `Steps` times `StepDebug("si")`.
6. When `MemExpr != ""`: `SetMemoryLength`, `JumpMemory`, wait until `MemoryExpr` equals it and the region has the requested length or `MemoryError` is set.
7. Take the snapshot, then `StopDebug()` and `Close()` on every path, including timeout and error (`defer`).
- `RunSnapshot` exit codes: `0` snapshot written; `1` build failed, launch failed or timed out (the snapshot at that moment is still written); `2` usage or I/O error, with one line on stderr: `Path` empty or unreadable, `Format` not `json`/`text`, an unavailable `Assembler`, a `Breaks` line < 1, `Steps` < 0, `UntilExit` together with `Breaks`.

- [ ] **Step 1: Write failing controller tests** in `internal/app/app_test.go`: `TestStopSeqCountsRealStops` (two stops and one `"refresh"` stop → `StopSeq == 2`; a new session keeps counting upward), `TestSetAssembler` (true and switches for an available kind, false and unchanged for an unavailable one), `TestSetMemoryLengthClamps` (0 → 1, 5000 → 4096, and the next memory read asks the fake engine for that length).
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/app -run 'TestStopSeq|TestSetAssembler|TestSetMemoryLength'`. Expected: FAIL. Implement the three additions; expected: PASS.
- [ ] **Step 3: Write failing driver tests** in `internal/headless/snapshot_linux_test.go` (real `as`, `nasm`, `gdb`; sources written to `t.TempDir()`):
  - `TestRunSnapshotAtBreakpoint`: a GAS program `mov rax, 5` / `add rax, 7` / `mov eax, 60` / `xor edi, edi` / `syscall`, `Breaks` on the `mov eax, 60` line → exit code 0; the decoded JSON has `schema == 1`, `assembler == "gas"`, `state == "stopped"`, `line` equal to the break line, and register `rax` equal to `0x000000000000000c`.
  - `TestRunSnapshotSteps`: `Steps: 1` with no breaks stops after the first instruction (`rax == 5`).
  - `TestRunSnapshotUntilExitWithStdin`: a NASM program using the bundled `io64.inc` that reads a number with `GET_DEC rax`, doubles it, stores it at `result`, and exits with status 3; `Stdin: []byte("21")` (no trailing newline), `UntilExit: true`, `MemExpr: "result"`, `MemLen: 8` → `stop_reason == "syscall-entry"`, register `rdi == 3`, and `memory.bytes == "2a00000000000000"`.
  - `TestRunSnapshotTextFormat`: `Format: "text"` output starts with `assembler: gas` and contains `== registers ==`.
  - `TestRunSnapshotBuildError`: a source with an unknown mnemonic → exit code 1, and the JSON `diagnostics` array has one entry with `severity == "error"` and the right `line`.
  - `TestRunSnapshotTimeoutKillsSession`: a `jmp`-to-self program with `UntilExit: true` and `Timeout: 2 * time.Second` → exit code 1 within 5 s, and afterwards no process started from the build is alive: point `TMPDIR` at `t.TempDir()` with `t.Setenv` so the build lands there, then require that no `/proc/*/exe` link starts with that directory.
  - `TestRunSnapshotUsageErrors` (table): each usage error listed above returns 2 and writes nothing to stdout.
- [ ] **Step 4: Run** `go test -tags novulkan ./internal/headless`. Expected: FAIL (package does not exist).
- [ ] **Step 5: Implement** `internal/headless` per the driver contract.
- [ ] **Step 6: Run** `go test -race -tags novulkan ./internal/headless`. Expected: PASS.
- [ ] **Step 7: Write failing CLI tests** in `cmd/ayra-ide/cli_test.go`: `TestRunCLIWindowMode` (`[]`, `["prog.s"]` → `handled == false`, `path` set); `TestRunCLIDoctor` (`["--doctor"]` → handled); `TestRunCLIRejectsTwoModes` (`["--doctor", "--headless", "x.s"]` → code 2, handled, stderr names both flags); `TestRunCLIHeadlessNeedsFile` (`["--headless"]` → code 2); `TestRunCLIParsesBreakList` (`["--headless", "--break", "3,x", "p.s"]` → code 2 naming `--break`); `TestRunCLIUnknownFlag` → code 2.
- [ ] **Step 8: Implement** `cli.go` and reduce `main()` to: `code, handled, path := runCLI(os.Args[1:], deps, os.Stdout, os.Stderr)`; exit with `code` when handled; otherwise open the window on `path` as today. Move `runDoctor` behind `runCLI`; `TestDoctorReportsBrokenTool` keeps passing.
- [ ] **Step 9: Run** `make ci`, then by hand `env -u DISPLAY -u WAYLAND_DISPLAY ./ayra-ide --headless --steps 1 <a .s file>`. Expected: `make ci` PASS with zero skips; the command prints JSON and exits 0 without a display.
- [ ] **Step 10: Commit.**
  ```bash
  git add internal/headless internal/app cmd/ayra-ide CHANGELOG.md
  git commit -m "feat(headless,cmd): ayra-ide --headless snapshots without a window"
  ```

---

### Task 3: Testcase Runner (Toolchain & In-IDE Command)

**Files:**
- Create: `internal/toolchain/testcase.go`, `internal/toolchain/testcase_test.go`, `internal/toolchain/testcase_linux_test.go`
- Modify: `internal/toolchain/toolchain.go` (`RunResult` :76, `RunArgs` :133)
- Modify: `internal/workspace/project.go` (`ProjectConfig` :41, `NormalizeProjectConfig` :114), `internal/workspace/workspace_test.go`
- Create: `internal/app/test_actions.go`, `internal/app/test_actions_test.go`
- Modify: `internal/app/commands.go`, `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`
- Docs: `docs/configuration.md`, `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Produces in `internal/toolchain`:
  ```go
  // RunResult gains: Truncated bool // stdout or stderr hit the 1 MiB cap
  // RunInput is RunArgs with stdin fed from a byte slice.
  func RunInput(ctx context.Context, binaryPath string, args []string, workDir string, stdin []byte, timeout time.Duration) (*RunResult, error)

  type Testcase struct {
      Name       string // file name without extension
      Stdin      []byte // NAME.in; empty when the file is absent
      WantStdout []byte // NAME.out
      WantExit   int    // NAME.exit; 0 when the file is absent
  }
  type TestResult struct {
      Name      string
      Pass      bool
      ExitCode  int
      WantExit  int
      TimedOut  bool
      Truncated bool
      Diff      string // "" when Pass
      Duration  time.Duration
  }
  // LoadTestcases reads every NAME.out in dir (not recursive), sorted by name.
  func LoadTestcases(dir string) ([]Testcase, error)
  // RunTestcase runs binaryPath once with tc's stdin and compares the result.
  func RunTestcase(ctx context.Context, binaryPath string, tc Testcase, workDir string, timeout time.Duration) (TestResult, error)
  // DiffOutput describes the first difference between want and got, or "".
  func DiffOutput(want, got []byte) string
  ```
- `LoadTestcases` errors: `dir` unreadable; a `NAME.exit` that is not a decimal integer in 0..255 (`<file>: exit code must be 0-255`). No `.out` file is an empty slice, not an error.
- Comparison is exact, byte for byte. `Diff` text, parts joined with `"; "` in this order:
  - timeout: `timed out after <timeout>` (nothing else is compared);
  - truncation: `output exceeded 1 MiB` (stdout is not compared);
  - stdout, from `DiffOutput`: `stdout: missing final newline` or `stdout: unexpected final newline` when that is the only difference; otherwise for the first differing 1-based line `stdout line <n>: expected <%q>, got <%q>`, `stdout line <n>: expected <%q>, got end of output`, or `stdout line <n>: expected end of output, got <%q>`;
  - exit code: `exit code: expected <w>, got <g>`, with ` (killed by a signal)` appended when `g == -1`.
- `ProjectConfig` gains `TestsDir string` with tag `json:"tests_dir,omitempty"`; `NormalizeProjectConfig` validates it exactly like `entry_file` (relative, inside the root) and leaves it empty when unset; the effective directory is `tests_dir` or `tests`.
- Produces in `internal/app/test_actions.go`: `func (c *Controller) RunTestcases(src string)`; command `CmdRunTestcases CommandID = "run.testcases"`, title `Run Testcases`, key `""`.
- `RunTestcases` behaviour: same guards and build path as `RunBuildAndExec` (`busy`, `prepareBuildLocked`, `reportBuild`, cleanup). Per-case timeout: `toolchain.run_timeout_sec` seconds, or 10 s when that is 0. Console lines: `[test] PASS <name> (<ms> ms)`, `[test] FAIL <name>: <Diff>`, then `[test] <p>/<n> testcases passed`; status `Testcases: <p>/<n> passed` as `ok` when all pass, else `err`. With no folder open: `[test] open a folder to run testcases (expects a tests/ directory)`. With no cases: `[test] no testcases in <dir>/ (add NAME.out, optional NAME.in and NAME.exit)`.

- [ ] **Step 1: Write failing pure tests** in `internal/toolchain/testcase_test.go`:
  - `TestDiffOutput` (table): equal → `""`; `"7\n"` vs `"7"` → `stdout: missing final newline`; `"7"` vs `"7\n"` → `stdout: unexpected final newline`; `"1\n2\n"` vs `"1\n3\n"` → `stdout line 2: expected "2", got "3"`; `"1\n2\n"` vs `"1\n"` → `stdout line 2: expected "2", got end of output`; `"1\n"` vs `"1\n2\n"` → `stdout line 2: expected end of output, got "2"`; `""` vs `""` → `""`.
  - `TestLoadTestcases`: a directory with `b.out`, `a.out`, `a.in`, `a.exit` (`3\n`), `notes.txt` and a subdirectory → two cases in order `a`, `b`; `a` has its stdin and `WantExit == 3`; `b` has empty stdin and `WantExit == 0`.
  - `TestLoadTestcasesBadExit`: `a.exit` containing `x` or `256` → the error names the file.
  - `TestLoadTestcasesEmptyDir` → empty slice, nil error; a missing directory → error.
- [ ] **Step 2: Write failing run tests** in `internal/toolchain/testcase_linux_test.go` (build with `buildGAS`; use the bundled `io64.s` for I/O):
  - `TestRunInputFeedsStdin`: a program echoing one number read with `GET_DEC` prints it for `stdin = "42\n"`.
  - `TestRunTestcasePassAndFail`: the same binary passes `{Stdin: "42\n", WantStdout: "42\n"}`, fails `WantStdout: "43\n"` with the `stdout line 1` diff, and fails `WantExit: 2` with `exit code: expected 2, got 0`.
  - `TestRunTestcaseTimesOut`: a `jmp`-to-self binary with a 300 ms timeout → `TimedOut`, `Pass == false`, `Diff == "timed out after 300ms"`, returned within 3 s.
  - `TestRunTestcaseTruncatedOutputFails`: a binary that writes more than 1 MiB in a loop and exits 0, with `WantStdout` equal to its first mebibyte → `Truncated`, `Pass == false`, `Diff` starting `output exceeded 1 MiB`.
  - `TestRunTestcaseSignalExit`: a binary that executes `ud2` → `Diff` contains `got -1 (killed by a signal)`.
- [ ] **Step 3: Run** `go test -tags novulkan ./internal/toolchain -run 'TestDiffOutput|TestLoadTestcases|TestRunInput|TestRunTestcase'`. Expected: FAIL (undefined).
- [ ] **Step 4: Implement** `RunInput` on the existing unexported `run` (stdin from `bytes.NewReader`), `RunResult.Truncated` from the two `limitedBuffer`s in both `RunArgs` and `RunInput`, and `testcase.go`.
- [ ] **Step 5: Run** the Step 3 command. Expected: PASS.
- [ ] **Step 6: Write failing workspace and app tests.**
  - `internal/workspace/workspace_test.go` — `TestProjectConfigTestsDir`: `tests_dir: "cases"` round-trips through `SaveProjectConfig`/`LoadProjectConfig`; `tests_dir: "../x"` and an absolute path are dropped with a warning, like `entry_file`.
  - `internal/app/test_actions_test.go` (real temp workspace with a `tests/` directory and the real GAS backend, as `runGAS` does): `TestRunTestcasesLogsResults` (one passing and one failing case → the two `[test]` lines, the `1/2` summary, status kind `err`); `TestRunTestcasesAllPassStatusOK`; `TestRunTestcasesNoFolder`; `TestRunTestcasesNoCases`; `TestRunTestcasesUsesTestsDir` (`tests_dir: "cases"`); `TestRunTestcasesBuildErrorReportsDiagnostics` (no `[test]` result lines, diagnostics populated).
- [ ] **Step 7: Implement** `TestsDir`, `RunTestcases`, the command row and the `Shell.dispatch` case.
- [ ] **Step 8: Docs.** `docs/configuration.md`: the `tests_dir` key and the `NAME.out` / `NAME.in` / `NAME.exit` layout; `docs/shortcuts.md` row; `CHANGELOG.md`.
- [ ] **Step 9: Run** `go test -race -tags novulkan ./internal/toolchain ./internal/workspace ./internal/app ./internal/ui/panels` and `make ci`. Expected: PASS, zero skips.
- [ ] **Step 10: Commit.**
  ```bash
  git add internal/toolchain internal/workspace internal/app internal/ui/panels docs CHANGELOG.md
  git commit -m "feat(toolchain,app,ui): testcase runner with stdin fixtures and output diff"
  ```

---

### Task 4: Batch Grader (`ayra-ide --grade`)

**Files:**
- Create: `internal/headless/grade.go`, `internal/headless/grade_linux_test.go`
- Create: `internal/headless/testdata/grade/programs/ok.s`, `wrong.asm`, `broken.s`, `lib.inc`; `internal/headless/testdata/grade/tests/double.in`, `double.out`, `status.out`, `status.exit`
- Modify: `cmd/ayra-ide/cli.go`, `cmd/ayra-ide/cli_test.go`
- Docs: `CHANGELOG.md`

**Interfaces:**
- Consumes: `toolchain.LoadTestcases`, `toolchain.RunTestcase` (Task 3); `capture`, `SnapshotOptions`, `Deps` (Task 2); `app.NewHeadlessSnapshot`, `app.FormatHeadlessText`, `app.HeadlessSnapshot` (Task 1); `toolchain.Backend.Build`.
- Produces in `internal/headless/grade.go`:
  ```go
  type GradeOptions struct {
      ProgramsDir string
      TestsDir    string
      Assembler   string        // "" = by extension, per file
      Dump        bool          // add the final debugger state to every case
      MemExpr     string        // memory section of the dump; "" = none
      MemLen      int
      Format      string        // "json" (default) or "text"
      Timeout     time.Duration // per testcase; 0 = 5s
  }
  type GradeReport struct {
      Schema         int            `json:"schema"`
      Programs       []ProgramGrade `json:"programs"`
      PassedPrograms int            `json:"passed_programs"`
      TotalPrograms  int            `json:"total_programs"`
  }
  type ProgramGrade struct {
      File      string      `json:"file"`
      Assembler string      `json:"assembler"`
      BuildOK   bool        `json:"build_ok"`
      BuildLog  string      `json:"build_log,omitempty"`
      Passed    int         `json:"passed"`
      Total     int         `json:"total"`
      Cases     []CaseGrade `json:"cases"`
  }
  type CaseGrade struct {
      Name       string                `json:"name"`
      Pass       bool                  `json:"pass"`
      ExitCode   int                   `json:"exit_code"`
      WantExit   int                   `json:"want_exit"`
      TimedOut   bool                  `json:"timed_out,omitempty"`
      Truncated  bool                  `json:"truncated,omitempty"`
      Diff       string                `json:"diff,omitempty"`
      DurationMS int64                 `json:"duration_ms"`
      Final      *app.HeadlessSnapshot `json:"final,omitempty"` // Dump only
      FinalError string                `json:"final_error,omitempty"`
  }
  // RunGrade builds every program in ProgramsDir, runs every testcase against
  // each, writes one report to stdout, and returns the process exit code.
  func RunGrade(ctx context.Context, opts GradeOptions, deps Deps, stdout, stderr io.Writer) int
  ```
- CLI: `ayra-ide --grade --tests TESTS_DIR [--assembler A] [--dump] [--mem EXPR] [--mem-len N] [--format json|text] [--timeout SEC] PROGRAMS_DIR`. New flags: `--grade`, `--tests`, `--dump`.

**Grader contract:**
- Programs are the regular files directly in `ProgramsDir` with extension `.s`, `.S`, `.asm` or `.nasm`, sorted by name; each is one standalone program. `ProgramsDir` is the build's `WorkDir`, so sibling `.inc` files resolve.
- Each program is built once with a 10 s timeout through its `toolchain.Backend` (`SourcePath` set, `Source` empty), run against every testcase in order, and its build directory removed. Programs are graded one after another.
- A build failure gives `build_ok: false`, the assembler output in `build_log`, `total` equal to the number of testcases and `passed: 0`, `cases: []`. Grading continues with the next program.
- A program passes when it builds and every case passes.
- With `Dump`, each case additionally runs once under the debugger through `capture` (`UntilExit: true`, the case's stdin, `MemExpr`, `MemLen`, the same timeout) and stores `NewHeadlessSnapshot` in `final`. A failed capture sets `final_error` and never changes `pass`.
- Text format, one block per program, then a summary:
  ```
  broken.s  BUILD FAILED
    <first line of the build log>
  ok.s  2/2  PASS
    PASS double (3 ms)
    PASS status (2 ms)
  wrong.asm  1/2  FAIL
    FAIL double: stdout line 1: expected "42", got "43"
    PASS status (2 ms)
  1/3 programs passed
  ```
  With `Dump`, each case line is followed by `FormatHeadlessText` of its final state, indented four spaces.
- Exit codes: `0` when every program passes; `1` when any program fails to build or fails a case; `2` for a missing or unreadable directory, no program files, no testcases (`no testcases (*.out) in <dir>`), or a bad `Format`.

**Fixtures** (`testdata/grade`): `double` feeds `21\n` and expects `42\n`; `status` has no stdin, expects empty stdout and exit code 3 — so every program reads a number only when input is present. Simplest shape for all three programs: read a number with `GET_DEC`; when it is 0 (no input) exit with status 3, otherwise print the doubled value with `PRINT_DEC` and `NEWLINE` and exit 0. `ok.s` (GAS, `.include "io64.s"`) does this correctly; `wrong.asm` (NASM, `%include "io64.inc"` and `%include "lib.inc"`) prints the value plus one; `broken.s` contains an unknown mnemonic.

- [ ] **Step 1: Write the fixtures and the failing tests** in `internal/headless/grade_linux_test.go`:
  - `TestRunGradeFolder`: JSON over the fixtures → exit code 1; `total_programs == 3`, `passed_programs == 1`; programs in order `broken.s`, `ok.s`, `wrong.asm`; `ok.s` has `build_ok`, `passed == 2`; `wrong.asm` has `passed == 1` and its `double` case `diff == "stdout line 1: expected \"42\", got \"43\""`.
  - `TestRunGradeContinuesAfterBuildFailure`: `broken.s` has `build_ok == false`, a non-empty `build_log`, `total == 2`, and the programs after it are still graded.
  - `TestRunGradeAllPassExitsZero`: a temp copy holding only `ok.s` → exit code 0.
  - `TestRunGradeTextFormat`: output contains `ok.s  2/2  PASS`, `broken.s  BUILD FAILED` and ends with `1/3 programs passed\n`.
  - `TestRunGradeDumpAddsFinalState`: `Dump: true`, only `ok.s` → the `double` case's `final.stop_reason == "syscall-entry"` and `final.registers` contains `rdi` with value `0x0000000000000000`; the `status` case's `rdi` is `0x0000000000000003`.
  - `TestRunGradeReportRoundTrips`: the JSON report unmarshals into `GradeReport` and marshals back byte-identically.
  - `TestRunGradeUsageErrors` (table): missing programs dir, empty programs dir, tests dir with no `.out`, `Format: "xml"` → exit code 2, nothing on stdout.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/headless -run TestRunGrade`. Expected: FAIL (undefined `RunGrade`).
- [ ] **Step 3: Implement** `grade.go`.
- [ ] **Step 4: Run** `go test -race -tags novulkan ./internal/headless`. Expected: PASS.
- [ ] **Step 5: Wire the CLI.** Add `--grade`, `--tests`, `--dump` to `runCLI`; tests in `cli_test.go`: `TestRunCLIGradeNeedsTests` (`["--grade", "dir"]` → code 2 naming `--tests`), `TestRunCLIGradeDispatches` (over the fixtures → code 1 and a JSON report on stdout).
- [ ] **Step 6: Run** `make ci`. Expected: PASS, zero skips.
- [ ] **Step 7: Commit.**
  ```bash
  git add internal/headless cmd/ayra-ide CHANGELOG.md
  git commit -m "feat(headless,cmd): ayra-ide --grade batch grader with final-state dump"
  ```

---

### Task 5: Size Report (Sections & Symbols)

**Files:**
- Create: `internal/toolchain/sizereport.go`, `internal/toolchain/sizereport_linux_test.go`
- Create: `internal/headless/size.go`, `internal/headless/size_linux_test.go`
- Modify: `internal/app/test_actions.go`, `internal/app/test_actions_test.go`, `internal/app/commands.go`
- Modify: `internal/ui/panels/shell.go`, `internal/ui/panels/shortcuts_test.go`, `cmd/ayra-ide/cli.go`, `cmd/ayra-ide/cli_test.go`
- Docs: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Produces in `internal/toolchain/sizereport.go`:
  ```go
  type SectionSize struct {
      Name string `json:"name"`
      Kind string `json:"kind"` // "code", "data", "rodata", "bss"
      Addr uint64 `json:"addr"`
      Size uint64 `json:"size"`
  }
  type SymbolSize struct {
      Name    string `json:"name"`
      Section string `json:"section"`
      Addr    uint64 `json:"addr"`
      Size    uint64 `json:"size"`
  }
  type SizeReport struct {
      Schema   int           `json:"schema"`
      Sections []SectionSize `json:"sections"` // file order
      Symbols  []SymbolSize  `json:"symbols"`  // largest first, then by name
      Total    uint64        `json:"total"`    // sum of Sections
  }
  // AnalyzeSizes reads the loadable sections and symbols of an ELF64 binary.
  func AnalyzeSizes(binaryPath string) (SizeReport, error)
  // FormatSizeReport renders r as two aligned tables.
  func FormatSizeReport(r SizeReport) string
  ```
- Rules (stdlib `debug/elf`; addresses here stay below 2^48, so plain JSON numbers are exact):
  - Sections: those with `SHF_ALLOC` and a non-zero size. `Kind`: `SHF_EXECINSTR` → `code`; `SHT_NOBITS` → `bss`; `SHF_WRITE` → `data`; otherwise `rodata`.
  - Symbols: named symbols whose address lies inside a reported section (`Addr <= a < Addr+Size`); this drops `_end`, `_edata`, `__bss_start` and debug symbols.
  - A symbol's size is the distance from its address to the next higher symbol address in the same section, or to the section's end. The ELF `st_size` field is ignored (ruling 2). Symbols sharing an address get the same size.
  - A symbol named `<P>.<x>`, where `<P>` is another symbol of the same section, is folded into `<P>` (NASM local labels) and not listed.
- `FormatSizeReport` layout: a `section  kind  addr  size` table, a blank line, a `symbol  section  size` table, then `total <n> bytes`; addresses as `0x%x`, sizes in decimal.
- Produces in `internal/app`: `func (c *Controller) ShowSizeReport(src string)` — builds like `RunBuildAndExec` without running, logs each `FormatSizeReport` line prefixed `[size] `, cleans the build up; command `CmdSizeReport CommandID = "build.sizeReport"`, title `Show Size Report (Sections & Symbols)`, key `""`.
- Produces in `internal/headless`: `type SizeOptions struct { Path, Assembler, Format string }` and `func RunSize(ctx context.Context, opts SizeOptions, deps Deps, stdout, stderr io.Writer) int` (build with a 10 s timeout, print the report as JSON or text; exit `0`, `1` on build failure with the build log on stderr, `2` on usage error). CLI: `ayra-ide --size [--assembler A] [--format json|text] FILE`.

- [ ] **Step 1: Write failing tests** in `internal/toolchain/sizereport_linux_test.go`, on this NASM program built through `NASMBackend` (`.text` is 48 bytes, `.data` 7; every instruction has a single possible encoding length, so the sizes hold on any NASM version):
  ```asm
  section .data
  msg: db "hi", 10
  buf: times 4 db 0
  section .text
  global _start
  _start:
      mov ecx, 3
  .loop:
      add rax, rcx
      mov rdi, 0x1122334455667788
      dec rcx
      jnz .loop
      call helper
      mov eax, 60
      xor edi, edi
      syscall
  helper:
      lea rsi, [rel msg]
      inc rbx
      ret
  ```
  - `TestAnalyzeSizesNASM`: sections are exactly `.text` (`code`, 48) and `.data` (`data`, 7); `Total == 55`; symbols are exactly `_start` 37, `helper` 11, `buf` 4, `msg` 3 in that order; no `_start.loop`, `_end`, `_edata` or `__bss_start`.
  - `TestAnalyzeSizesGASWithBSS`: a GAS program with a `.bss` `.space 64` buffer reports a `bss` section of 64 and a symbol of 64.
  - `TestAnalyzeSizesNotELF`: a text file → error; a missing file → error.
  - `TestFormatSizeReport`: for the NASM report, the output has the two header rows, a `_start` row ending in `37`, and ends with `total 55 bytes\n`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/toolchain -run 'TestAnalyzeSizes|TestFormatSizeReport'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `sizereport.go`. Run the Step 2 command. Expected: PASS.
- [ ] **Step 4: Write failing app, driver and CLI tests.** `TestShowSizeReportLogsTables` in `internal/app/test_actions_test.go` (real GAS build → Console holds `[size] ` lines including a `.text` row and a `total` line, and the build directory is gone); `TestRunSizeJSON` and `TestRunSizeBuildError` in `internal/headless/size_linux_test.go` (`schema == 1`, the `.text` section present; exit code 1 with stderr holding the assembler error); `TestRunCLISizeNeedsFile` in `cli_test.go`.
- [ ] **Step 5: Implement** `ShowSizeReport`, the command row and dispatch case, `RunSize`, and the `--size` flag.
- [ ] **Step 6: Docs.** `docs/shortcuts.md` row; `CHANGELOG.md`.
- [ ] **Step 7: Run** `make ci`. Expected: PASS, zero skips.
- [ ] **Step 8: Commit.**
  ```bash
  git add internal/toolchain internal/headless internal/app internal/ui/panels cmd/ayra-ide docs CHANGELOG.md
  git commit -m "feat(toolchain,headless,app): per-section and per-symbol size report"
  ```

---

### Task 6: Docs, No-Display Exit Check & Milestone 9 Close-Out

**Files:**
- Create: `docs/headless.md`
- Modify: `Makefile`, `README.md`, `AGENTS.md`, `CHANGELOG.md`, `docs/tech-debt.md`, `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`

**Interfaces:**
- Consumes: the three CLI modes and the fixtures in `internal/headless/testdata/grade`.

- [ ] **Step 1: Add the exit check to `make ci`**, after the `--doctor` line. The fixture folder fails on purpose, so the step asserts exit code 1 and the summary line:
  ```make
  	@out=$$(env -u DISPLAY -u WAYLAND_DISPLAY ./$(BIN) --grade --format text \
  		--tests internal/headless/testdata/grade/tests internal/headless/testdata/grade/programs); \
  	code=$$?; echo "$$out"; \
  	if [ $$code -ne 1 ] || ! echo "$$out" | grep -q '^1/3 programs passed$$'; then \
  		echo "make ci: headless grading without a display failed (exit $$code)"; exit 1; fi
  ```
- [ ] **Step 2: Run** `make ci`. Expected: PASS, the grader's text report printed, zero skipped tests. Then run `make ci` once from a shell with no display at all (`env -u DISPLAY -u WAYLAND_DISPLAY make ci`); the three CLI modes must pass (UI panel tests already run headless).
- [ ] **Step 3: Write `docs/headless.md`:** the three modes with one example each; every flag with its default; the exit codes; the snapshot JSON schema (field table, `Hex64` and `HexBytes` encodings, `schema: 1` and the rule that changes bump it); the testcase layout and exact-match rule with the diff messages; the grade report schema; the size report rules (gap-based symbol sizes, NASM local labels folded); limits (`--stdin` and `--dump` feed a terminal: lines up to 4095 bytes; output capped at 1 MiB per stream; memory dump up to 4096 bytes; "final state" is the entry of `exit`/`exit_group` or the crash stop).
- [ ] **Step 4: Update the other docs.**
  - `README.md`: a short "Command line" section with the three commands, linking to `docs/headless.md` (no flag table).
  - `AGENTS.md` rule 1 and the architecture spec's directory tree and boundary rule: add `internal/headless` to the headless-core list.
  - `docs/tech-debt.md`: "Debugger-fed stdin goes through a terminal" (where: `internal/headless/snapshot.go`; ceilings: the 4095-byte line limit and echoed input in the console section; upgrade path: an engine option to attach a pipe as inferior stdin) and "Symbol sizes are estimated from address gaps" (where: `internal/toolchain/sizereport.go`; ceiling: alignment padding is charged to the preceding symbol; upgrade path: honor `st_size` when an assembler sets it reliably).
  - Roadmap: mark "Milestone 9" `— **Complete (<date>)**` only if the 9a plan's close-out commit is already on the branch; otherwise extend the split line 9a added (or add it) with `9b complete <date>`. Add one sentence under Milestone 9 recording the size-report deviation: sizes come from the ELF file through `debug/elf` because `nm -S` reports no size for assembly labels and `ld -Map` adds nothing for single-object programs.
  - `CHANGELOG.md`: confirm one `[Unreleased]` entry per feature of Tasks 1–5.
- [ ] **Step 5: Run** `make ci` and `make gdb-matrix`. Expected: both PASS with zero skips (the headless driver tests run in every container).
- [ ] **Step 6: Commit.**
  ```bash
  git add Makefile README.md AGENTS.md CHANGELOG.md docs
  git commit -m "docs: headless CLI reference, no-display exit check, Milestone 9b complete"
  ```
