# Milestone 3b — Daily Loop: Diagnostics & Data Safety Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build errors become clickable, navigable, underlined source locations; open files survive outside edits, deletion, and corrupt settings; scratch buffers can be saved; every built-in theme passes WCAG 2.2 contrast checks.

**Architecture:** `internal/toolchain` parses one tool output line into a `Diagnostic`. `internal/app` maps diagnostics to documents with the existing `docForFile`, owns the list, the F8 cursor, and a one-shot caret "reveal" request in `StateSnapshot`. `internal/ui/panels` draws Console rows, squiggles (gvcode decorations), and a second gutter column from the snapshot. Disk safety lives in `workspace.Manager` (stamps, `CheckDisk`, conflict-aware save) and is driven by a Controller ticker. The contrast check is a pure-Go test over `config.BuiltinPalette`.

**Tech Stack:** Go 1.27.5, Gio v0.10.3, gvcode v0.8.2 (`textstyle/decoration`, `gutter`), GNU as / NASM / ld. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 3b: Daily Loop — Diagnostics & Data Safety" (line 102). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

## Global Constraints

- `internal/config`, `internal/workspace`, `internal/toolchain`, `internal/debug` import no `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md boundary rule 1).
- Panels read every color from `th.Palette`; no hardcoded colors. Labels use the section fonts (`config.SectionConsole`, `SectionEditor`, …).
- Disk writes are atomic (temp file → sync → `os.Rename`): reuse `workspace.atomicWriteFile`; `config.Save` already is.
- Subprocesses: arguments straight to `exec.CommandContext`, never `sh -c`.
- Build and test with `-tags novulkan`; `go test -race -tags novulkan ./...` and `make ci` must pass with zero skips.
- Contrast thresholds (spec, verbatim): **≥ 4.5:1 text, ≥ 7:1 on the high-contrast themes, ≥ 3:1 focus rings and gutter markers.**
- Diagnostic keys (spec): `F8` next diagnostic, `Shift+F8` previous; both go in the command table (`internal/app/commands.go`). `TestShortcutsDocMatchesTable` forces `docs/shortcuts.md` to match the table.
- Diagnostic fields (spec): `Diagnostic{File, Line, Col, Severity, Message}`.
- Gutter markers are told apart by shape as well as color: `●` breakpoint (exists), `▶` active PC (exists), plus a distinct diagnostic icon.
- Every user-visible change gets a line under `CHANGELOG.md` `[Unreleased]`; every exported identifier gets a GoDoc comment saying why, not what.
- Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Comments never start with `ponytail:`.

## Rulings (decisions the spec leaves open)

1. **`◆` disabled breakpoint is not built here.** Breakpoints have no disabled state today, so no `◆` marker can be drawn. It lands with the M9 breakpoint dialog. Cost if wrong: one marker branch in `gutter.go` later.
2. **Save As needs an open folder.** Every document path is workspace-relative (`SafeJoin`). Without a folder, Save As says "Open a folder first". Cost if wrong: an absolute-path document model, a larger change.
3. **Disk changes are found by polling** (`Controller.WatchDisk`, every 2 s), comparing size + mtime, then content. No fsnotify dependency. Ceiling: an edit with the same size inside one mtime tick is missed.
4. **Diagnostic lines do not follow edits for F8.** Squiggles move with edits (gvcode markers); F8 jumps to the line the tool reported until the next build.
5. **A clean tab whose file changed on disk reloads silently** (logged in the Console). A dirty one keeps the user's text, is marked "changed on disk", and Save asks Overwrite / Reload / Cancel.
6. **`CheckDisk` runs under `c.mu`**, the same lock `Snapshot()` takes each frame. That matches the existing precedent: `SaveDocument` and `ResolveUnsaved` already do workspace I/O under `c.mu`. Each poll costs one `stat` per open tab, plus a read (capped at 4 MiB) only for a file whose stamp changed.
   - Ceiling: a slow or network filesystem can stall a frame.
   - Upgrade path: copy paths and stamps under the lock, stat and read outside it, and re-check the stamp before applying.

## Review Focus

1. **Dirty and scratch builds.** The assembler reports a staged temp path (`/tmp/ayra-ide-*/main.s`). Its diagnostics must land on the tab, not as unclickable temp paths. Test: `TestBuildDiagnosticsMapStagedSourceToTab` (Task 3).
2. **Errors in an include file that is not open.** Clicking or F8 must open it. Test: `TestGotoDiagnosticOpensIncludeFile` (Task 3).
3. **A diagnostic line past the end of the text** (lines deleted after the build). Caret moves and squiggles clamp; nothing panics. Tests: `TestLineColOffsetClamps` (Task 4), `TestDiagnosticDecorationsSkipLinesPastEnd` (Task 5).
4. **The IDE's own save must not look like an outside change.** Test: `TestCheckDiskIgnoresOwnSave` (Task 8).
5. **An outside rewrite of a file with unsaved edits** must never lose either version silently. Tests: `TestCheckDiskMarksConflictOnDirtyTab` (Task 8), `TestSaveConflictOverwriteAndReload` (Task 9).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/config/contrast_test.go` | create | WCAG luminance, compositing, pair table over built-in themes |
| `internal/config/theme.go` | modify | retuned palette hex values |
| `internal/config/config.go` | modify | `Load` moves a corrupt file aside |
| `internal/toolchain/diagnostics.go` | create | `Severity`, `Diagnostic`, `ParseDiagnostic` |
| `internal/toolchain/gas_linux.go`, `nasm_linux.go` | modify | `SourcePath` on failed builds; NASM `-Xgnu` |
| `internal/app/diagnostics.go` | create | `app.Diagnostic`, `Reveal`, `reportBuild`, navigation |
| `internal/app/run_actions.go`, `debug_actions.go` | modify | call `reportBuild` |
| `internal/app/commands.go` | modify | `diag.next`, `diag.prev`, `file.saveAs` |
| `internal/app/workspace_actions.go` | modify | `SaveAs`, `retargetDocLocked`, `CheckDisk`, `WatchDisk` |
| `internal/app/unsaved.go` | modify | `SaveAsTab`, `Conflict`, `UnsavedSaveAs`, disk-conflict pending kind |
| `internal/workspace/manager.go` | modify | `SaveAs`, disk stamps, `CheckDisk`, `ReloadDocument`, `OverwriteDocument` |
| `internal/ui/panels/diagnostics.go` | create | `lineColOffset`, `diagnosticDecorations`, reveal, Console row clicks |
| `internal/ui/panels/diag_gutter.go` | create | `DiagnosticGutter` provider |
| `internal/ui/panels/console.go`, `shell.go`, `editor.go`, `explorer.go`, `unsaved.go` | modify | wiring |
| `cmd/ayra-ide/main.go` | modify | `ctrl.WatchDisk(2 * time.Second)` |
| `docs/theming.md`, `docs/configuration.md`, `docs/shortcuts.md`, `CHANGELOG.md` | modify | user docs |

---

### Task 1: WCAG contrast tests and palette retune

**Files:**
- Create: `internal/config/contrast_test.go`
- Modify: `internal/config/theme.go` (the five `*Palette()` constructors, lines ~491–674)
- Modify: `docs/theming.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes: `BuiltinPalette(id) (Palette, bool)`, `builtinThemeIDs`.
- Produces: nothing exported. Later tasks rely on `Danger` / `Warning` / `BreakpointDot` being ≥ 3:1 on `EditorBg` (gutter markers and squiggles).

A probe on `main` (1200b8d) found 47 failing pairs: muted text, line numbers, comments and flag-off in every non-HC theme, paper-light semantic colors, and a few HC pairs at 6.5–6.99.

- [ ] **Step 1: Write the failing test**

`TestBuiltinThemesMeetContrast` with subtests `t.Run(id+"/"+pair.name, ...)` and `t.Parallel()`. Helpers in the same file:
- `relativeLuminance(c color.NRGBA) float64`: WCAG 2.2. Each channel goes `v/255`, then `v/12.92` if `v <= 0.04045`, else `((v+0.055)/1.055)^2.4`. Weights are `0.2126 R + 0.7152 G + 0.0722 B`.
- `contrastRatio(a, b color.NRGBA) float64`: `(L1+0.05)/(L2+0.05)` with L1 the lighter.
- `over(fg, bg color.NRGBA) color.NRGBA`: alpha-composites a translucent token onto an opaque background, channel = `round(f*a + b*(1-a))`.

`text` is 7.0 for IDs starting with `high-contrast-`, else 4.5. `ui` is 3.0. The pairs are written as `{name, fg, bg, min}`, with `ed := p.EditorBg`:

```go
text pairs (min = text):
  Text on Bg, PanelBg, HeaderBg, EditorBg, over(SelectionBg,ed), over(ActiveLineBg,ed), over(ActiveRIPBg,ed)
  TextMuted on Bg, PanelBg, HeaderBg
  LineNum on EditorBg
  Accent, Success, Warning, Danger on PanelBg and on HeaderBg   // console rows, outlined buttons
  Bg on Accent, Success, Warning, Danger                         // filled buttons and pills
  RegChanged on PanelBg
  FlagOnFg on over(FlagOnBg, PanelBg); FlagOffFg on over(FlagOffBg, PanelBg)
  Mnemonic, Register, Directive, Label, Number, String, Comment on EditorBg and on over(ActiveLineBg, ed)
ui pairs (min = ui):
  FocusRing on Bg, PanelBg, HeaderBg, EditorBg
  BreakpointDot, Warning, Danger on each of                      // gutter markers and squiggles
    EditorBg, al := over(ActiveLineBg, ed), over(ActiveRIPBg, ed), over(ActiveRIPBg, al)
```

gvcode paints line highlights at full width, under the gutter as well as the text (`gutter.go` `paintProviderHighlights`). Markers therefore sit on these:
- the caret line (`ActiveLineBg`)
- the stop line (`ActiveRIPBg`)
- both at once, when the caret is on the stop line

After F8 the caret is always on the squiggled line.

The failure message names the theme, the pair, the ratio to 2 decimals, and the minimum.

- [ ] **Step 2: Run the test and watch it fail**

Run: `go test -tags novulkan -run TestBuiltinThemesMeetContrast ./internal/config`
Expected: FAIL, about 47 or more subtests (for example `tokyo-night/LineNum on EditorBg: 1.91 < 4.50`).

- [ ] **Step 3: Retune the failing foreground tokens in `theme.go`**

Change only foreground tokens; backgrounds and alphas stay. For each failing token, mix it toward white (dark themes) or black (light themes) by the smallest `t` in steps of 0.01 that passes **all** of that token's pairs. Then hard-code the resulting hex.

Do the mixing with a throwaway helper kept in the scratchpad, never committed. List old → new hex per token in the commit body.

Where a token must also hold as a background (`Bg on Success` in paper-light), darkening it satisfies both directions. Check with the test, not by eye.

- [ ] **Step 4: Run it again and expect a pass**

Run: `go test -tags novulkan ./internal/config ./internal/ui/...`
Expected: PASS. Resolver and theme tests that pin hex values get the new values.

- [ ] **Step 5: Update the docs**

- `docs/theming.md`: add one short section. It says built-in themes are tested at ≥ 4.5:1 text, ≥ 7:1 high-contrast, ≥ 3:1 focus rings and gutter markers, and that custom themes are not checked. It points to `contrast_test.go` for the pair list.
- `CHANGELOG.md` (Changed): "Built-in theme colors adjusted to meet WCAG 2.2 contrast; a test now enforces it."

- [ ] **Step 6: Commit**

`git commit -m "feat(config): WCAG 2.2 contrast test for built-in themes, retune palettes"`

---

### Task 2: Diagnostic parser in the toolchain

**Files:**
- Create: `internal/toolchain/diagnostics.go`, `internal/toolchain/diagnostics_test.go`
- Modify: `internal/toolchain/gas_linux.go` (`buildELF64` failure returns, lines 109–148), `internal/toolchain/nasm_linux.go:28`
- Test: `internal/toolchain/toolchain_linux_test.go`

**Interfaces:**
- Produces:
  ```go
  type Severity uint8
  const (
      SeverityError Severity = iota + 1
      SeverityWarning
  )
  func (s Severity) String() string // "error", "warning"
  type Diagnostic struct {
      File     string // as the tool printed it
      Line     int    // 1-based
      Col      int    // 1-based; 0 when the tool gave none
      Severity Severity
      Message  string
  }
  func ParseDiagnostic(line string) (Diagnostic, bool)
  ```
- Produces: `BuildResult.SourcePath` is set on assemble and link **failures** too: the file the assembler read, possibly a staged copy. `WorkDir` stays empty on failure, because the directory is removed. Update the `BuildResult` doc comment.

- [ ] **Step 1: Write the failing table test `TestParseDiagnostic`**

Inputs are copied verbatim from GNU as 2.47, NASM 3.02 and GNU ld:

| line | ok | File | Line | Col | Sev | Message |
| --- | --- | --- | --- | --- | --- | --- |
| ``bad.s:5: Error: no such instruction: `foo rax'`` | ✓ | bad.s | 5 | 0 | Error | ``no such instruction: `foo rax'`` |
| `bad.s:6: Warning: missing operand; zero assumed` | ✓ | bad.s | 6 | 0 | Warning | `missing operand; zero assumed` |
| `x.s:2: Fatal error: can't open y.s for reading` | ✓ | x.s | 2 | 0 | Error | `can't open y.s for reading` |
| ``bad.asm:5: error: instruction expected, found `foo rax'`` | ✓ | bad.asm | 5 | 0 | Error | … |
| ``mac.asm:7: warning: label `bogus' alone on a line without a colon might be in error [-w+label-orphan]`` | ✓ | mac.asm | 7 | 0 | Warning | … |
| `a.asm:3:9: error: x` | ✓ | a.asm | 3 | 9 | Error | `x` |
| ``/w/link.s:3:(.text+0x1): undefined reference to `nothere'`` | ✓ | /w/link.s | 3 | 0 | Error | ``undefined reference to `nothere'`` |
| `/w/l.s:4:(.text+0x9): warning: w` | ✓ | /w/l.s | 4 | 0 | Warning | `w` |
| `bad.s: Assembler messages:` | ✗ | | | | | |
| ``/usr/bin/ld: link.o: in function `_start':`` | ✗ | | | | | |
| ``mac.asm:2: ... from macro `m' defined here`` | ✗ | | | | | |
| ``nasm: fatal: unable to open input file `nofile.asm' No such file or directory`` | ✗ | | | | | |
| `collect2: error: ld returned 1 exit status` | ✗ | | | | | |
| `f.s:0: Error: x` | ✗ (line < 1) | | | | | |

- [ ] **Step 2: Run the test and watch it fail**

Run: `go test -tags novulkan -run TestParseDiagnostic ./internal/toolchain`, expecting FAIL (undefined: ParseDiagnostic).

- [ ] **Step 3: Implement `ParseDiagnostic`**

Use two package-level `regexp.MustCompile` patterns:
- assembler: `^(.+?):(\d+):(?:(\d+):)? ?(?i:(fatal error|error|warning|fatal|panic)): (.*)$`. `fatal`, `fatal error` and `panic` map to `SeverityError`.
- linker: `^(.+?):(\d+):\([^)]*\): (.*)$` gives `SeverityError`, unless the message starts with `warning: `. That prefix is stripped and the severity becomes `SeverityWarning`.

Strip a trailing `\r`. Reject a line or column that does not parse or is < 1 (column 0 means "none").

- [ ] **Step 4: Write the failing integration test `TestBuildDiagnosticsFromRealTools`**

It goes in `toolchain_linux_test.go` and follows that file's tool-presence pattern.

Subtests (each `t.Parallel()`):
- GAS, `Source: ".globl _start\n_start:\n  foo %rax\n"` with `SourcePath` empty:
  - `Build` errors
  - `res.SourcePath != ""`
  - some `BuildLog` line parses to `{File: res.SourcePath, Line: 3, Severity: SeverityError}`
- NASM, `"section .text\nglobal _start\n_start:\n  foo rax\n"`: the same, Line 4.
- ld, GAS `".globl _start\n_start:\n  call nothere\n"`: some line parses to Line 3, `SeverityError`, a message containing `undefined reference`, and `File == res.SourcePath`.

- [ ] **Step 5: Run the test and watch it fail**

Expected: FAIL on `res.SourcePath == ""`.

- [ ] **Step 6: Make the build failures carry the path**

In `buildELF64`, add `SourcePath: srcPath` to all three failure `BuildResult`s. In `NASMBackend.Build`, the base args become `"-Xgnu", "-f", "elf64", "-g", "-F", "dwarf"`.

- [ ] **Step 7: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./internal/toolchain`
Expected: PASS, no skips.

- [ ] **Step 8: Commit**

`git commit -m "feat(toolchain): parse assembler and linker diagnostics"`

---

### Task 3: Controller diagnostics, Console rows, and F8 navigation

**Files:**
- Create: `internal/app/diagnostics.go`, `internal/app/diagnostics_test.go`
- Modify: `internal/app/app.go` (Controller fields, `StateSnapshot`, `Snapshot()`), `internal/app/run_actions.go:72-96`, `internal/app/debug_actions.go:97-112`, `internal/app/workspace_actions.go` (`openFolder` clears diagnostics), `internal/app/commands.go`, `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Consumes: `toolchain.ParseDiagnostic`, `toolchain.Severity`, `BuildResult.SourcePath` on failure (Task 2), `docForFile` (`breakpoints.go:119`), `showDocument` (`debug_actions.go:334`), `buildPlan` (`run_actions.go:156`).
- Produces:
  ```go
  type Diagnostic struct {
      DocID    string // document to open; "" when the file is outside the workspace
      Line     int    // 1-based
      Col      int    // 1-based; 0 when unknown
      Severity toolchain.Severity
      Message  string
      Row      string // the Console line that shows it
  }
  type Reveal struct {
      DocID     string
      Line, Col int
      Seq       uint64 // increments per request; the UI applies each Seq once
  }
  // StateSnapshot additions:
  Diagnostics []Diagnostic // last build's, in tool order
  DiagVersion uint64       // increments whenever Diagnostics is replaced
  Reveal      Reveal
  // Controller methods:
  func (c *Controller) GotoDiagnostic(i int)     // out-of-range i or DocID "" does nothing
  func (c *Controller) NextDiagnostic(step int)  // +1 / -1 over diagnostics with a DocID, wrapping
  // Commands:
  CmdDiagNext CommandID = "diag.next" // "Next Diagnostic", "F8"
  CmdDiagPrev CommandID = "diag.prev" // "Previous Diagnostic", "Shift+F8"
  ```
- Produces (unexported, used by Tasks 6 and 9): `c.diags []Diagnostic`, `c.diagVersion`, `c.diagCursor int` (−1 = none), `c.reveal Reveal`.

- [ ] **Step 1: Write the failing tests in `diagnostics_test.go`**

Use `newBreakpointWorkspace` and a `fakeBackend.buildFn` that returns `(&toolchain.BuildResult{SourcePath: staged, BuildLog: log}, errors.New("assemble failed"))`.

- `TestBuildDiagnosticsMapStagedSourceToTab`:
  - Make `main.s` dirty with `UpdateTabContent`.
  - `staged := filepath.Join(t.TempDir(), "main.s")`.
  - The log is two lines, like real GAS output: `staged + ": Assembler messages:\n" + staged + ":3: Error: no such instruction: `foo'"`.
  - Call `RunBuildAndExec("")` and wait for `!Busy`.
  - `Diagnostics` has length 1, with `{DocID: "main.s", Line: 3, Severity: SeverityError}`.
  - `Row == "main.s:3: error: no such instruction: `foo'"`, and `Logs` contains `Row`.
  - No log line contains `staged`; the header becomes `main.s: Assembler messages:`.
  - `DiagVersion` went up.
- `TestBuildDiagnosticsScratchTab`:
  - Scratch tab `untitled-1.s`, built with no folder open; the staged path is reported.
  - The `DocID` is the scratch ID.
  - `Row` starts with `untitled-1.s:` (the tab title).
- `TestGotoDiagnosticOpensIncludeFile`:
  - The log line is `root/lib.inc:2: Error: bad`, where `lib.inc` is not open.
  - `GotoDiagnostic(0)` makes `ActiveTabID == "lib.inc"` and sets `Reveal{DocID: "lib.inc", Line: 2}` with a higher `Seq`.
- `TestNextDiagnosticWrapsAndSkipsUnmapped`: three diagnostics, the middle with a file outside the root (`/elsewhere/x.s:1: Error: e`).
  - `NextDiagnostic(+1)` reveals #0, then #2, then #0 again.
  - `NextDiagnostic(-1)` from #0 reveals #2.
  - With no diagnostics, `NextDiagnostic` leaves `Reveal.Seq` unchanged.
- `TestBuildDiagnosticsWarningsOnSuccess`:
  - A successful build whose `BuildLog` holds `main.s:2: Warning: w` (absolute path) produces a Warning diagnostic.
  - Its `Row` appears in the logs after the `── Built` line.
- `TestSuccessfulBuildClearsDiagnostics`: a failing build, then a clean one, leaves `Diagnostics` empty and `DiagVersion` up by 2.
- `TestOpenFolderClearsDiagnostics`.

- [ ] **Step 2: Run the tests and watch them fail**

Run: `go test -tags novulkan -run 'Diagnostic' ./internal/app`, expecting FAIL (undefined).

- [ ] **Step 3: Implement `reportBuild` and navigation in `internal/app/diagnostics.go`**

Signature: `func (c *Controller) reportBuild(plan buildPlan, br *toolchain.BuildResult, buildErr error, okLine string)`. It replaces the duplicated error-printing blocks in `run_actions.go` and `debug_actions.go`. `okLine` is the `── Built …` line; on failure it is unused. The function does the following:
- **Parse:** go through each line of `br.BuildLog` (nil-safe) and call `toolchain.ParseDiagnostic`.
- **Map files:** `docForFile(d.File, plan.DocID, br.SourcePath, plan.WorkDir)`.
- **Display name:** the tab `Title` for a scratch ID, otherwise the doc ID, otherwise `d.File` unchanged.
- **Row format:** `name:line: sev: msg`, or `name:line:col: sev: msg` when there is a column.
- **On failure, log:**
  - the `── BUILD ERROR ──` banner
  - each log line, with parsed lines replaced by their `Row` and, in unparsed lines, `br.SourcePath` replaced by the display name of the built document (when `SourcePath` is non-empty)
  - `buildErr.Error()` when the log is empty
- **On success, log:** `okLine` when it is non-empty, then the `Row` of every diagnostic. The debug path passes `""`, because it prints no "Built" line today.
- **Store:** under `c.mu`, set `c.diags` and `c.diagCursor = -1`, and `c.diagVersion++`, before the logs are appended.

The status texts ("Build failed") stay where they are. In `startDebug`, the existing `isDebugGenStale(gen)` check stays **before** `reportBuild`, so a stale build neither logs nor replaces diagnostics.

`GotoDiagnostic`:
1. Under the lock, read the diagnostic and set `c.diagCursor`.
2. Unlock and call `c.showDocument(DocID)`.
3. Lock again and set `c.reveal = Reveal{DocID, Line, Col, c.reveal.Seq + 1}`.
4. Call `notify()`.

`openFolder` sets `c.diags = nil` and `c.diagVersion++` where it resets per-folder state.

- [ ] **Step 4: Add the commands**

Add `CmdDiagNext` and `CmdDiagPrev` to `commands.go`, after `CmdStepInto`. Add their rows to `docs/shortcuts.md`.

- [ ] **Step 5: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./internal/app`
Expected: PASS, including `TestShortcutsDocMatchesTable`, and existing build-error tests updated where they matched the raw temp-path log line.

- [ ] **Step 6: Commit**

`git commit -m "feat(app): map build diagnostics to documents, F8 navigation"`

---

### Task 4: Console diagnostic rows, F8 keys, and caret reveal in the UI

**Files:**
- Create: `internal/ui/panels/diagnostics.go`, `internal/ui/panels/diagnostics_test.go`
- Modify: `internal/ui/panels/console.go` (list item, lines 75–89), `internal/ui/panels/shell.go` (`Shell` fields, `Layout`, `dispatch`)

**Interfaces:**
- Consumes: `snap.Diagnostics`, `snap.Reveal`, `ctrl.GotoDiagnostic`, `ctrl.NextDiagnostic`, `app.CmdDiagNext` and `app.CmdDiagPrev` (Task 3).
- Produces: `func lineColOffset(text string, line, col int) int`. It returns the rune offset of 1-based `line` and `col`:
  - `col <= 0` means the first non-blank rune of the line
  - `line` is clamped to `[1, lineCount]`
  - `col` is clamped to the line's length

  Task 5 uses it.
- Produces: `Shell.revealSeq uint64`, `Shell.diagRows []widget.Clickable`.

- [ ] **Step 1: Write the failing tests**

- `TestLineColOffsetClamps`: for the text `"a\n  mov\nlast"`:
  - `(1,0)→0`
  - `(2,0)→4` (first non-blank)
  - `(2,3)→4`
  - `(3,99)→12` (end of the last line)
  - `(99,0)→8` (clamped to the last line)
  - `(0,0)→0`
  - a multi-byte case, `"é\nx"`: `(2,1)→2`
- `TestShellRevealMovesCaret` (headless, in the style of `shell_test.go`):
  - A workspace with `main.s` of 5 lines, and a build failing at line 4.
  - Call `ctrl.GotoDiagnostic(0)` and lay out one frame.
  - `s.editor.CaretPos()` returns line index 3.
  - A second frame with the same `Seq` leaves a caret moved by `SetCaret(0,0)` in between where it is.
- `TestF8DispatchesNextDiagnostic`: F8 through the router, as in `shortcuts_test.go`, raises `Reveal.Seq`.
- `TestConsoleDiagnosticRowClick`: clicking row 0's `Clickable` (`s.diagRows[0].Click()` or a pointer event, whichever `shell_test.go` already uses) reveals diagnostic 0.
- `TestConsoleRepeatedBuildRowsClickableOnce`:
  - Run two identical failing builds, so the Console holds the same `Row` twice.
  - `diagRowIndex(snap)` returns a map from log index to diagnostic index; test that function directly.
  - It maps only the second occurrence.
  - The earlier one is drawn as plain text.

- [ ] **Step 2: Run the tests and watch them fail**

Run: `go test -tags novulkan -run 'LineColOffset|Reveal|F8|DiagnosticRow' ./internal/ui/panels`

- [ ] **Step 3: Implement**

- **`dispatch`:** `CmdDiagNext` → `s.ctrl.NextDiagnostic(1)`, and `CmdDiagPrev` → `s.ctrl.NextDiagnostic(-1)`.
- **Reveal in `Layout`:** after every `refreshState` that precedes the editor layout, check `snap.Reveal.Seq != s.revealSeq && snap.Reveal.DocID == s.loadedTabID`. If so:
  - compute `off := lineColOffset(s.editor.Text(), Line, Col)`
  - call `s.editor.SetCaret(off, off)` (gvcode scrolls to the caret)
  - focus the editor with `gtx.Execute(key.FocusCmd{Tag: s.editor})`
  - store `s.revealSeq`

  Put it in one helper, `applyReveal(gtx, snap)`.
- **Console rows:**
  - Add `func diagRowIndex(snap app.StateSnapshot) map[int]int`, mapping log index to diagnostic index.
    - It scans `snap.Logs` from the end, matching each `Row`.
    - Each diagnostic takes only its latest occurrence, so one `Clickable` is never laid out twice.
  - Grow `s.diagRows` to `len(snap.Diagnostics)`.
  - A log line whose index has a `DocID` is laid out inside `s.diagRows[i].Layout`, with a pointer cursor.
  - It is drawn in `p.Danger` for errors and `p.Warning` for warnings.
  - When focused, it gets a `p.FocusRing` outline `th.FocusRingWidth` wide, as `CompactButton` draws it.
  - When clicked, it calls `ctrl.GotoDiagnostic(i)`.
  - A row with no `DocID` is colored but not clickable.

- [ ] **Step 4: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./internal/ui/...`
Expected: PASS.

- [ ] **Step 5: Commit**

`git commit -m "feat(ui): clickable diagnostic rows, F8/Shift+F8, caret reveal"`

---

### Task 5: Squiggles and the diagnostic gutter column

**Files:**
- Create: `internal/ui/panels/diag_gutter.go`
- Modify: `internal/ui/panels/diagnostics.go`, `internal/ui/panels/diagnostics_test.go`, `internal/ui/panels/shell.go` (`NewShell` gutter wiring, `syncDocument`, `syncTheme`), `CHANGELOG.md`, `docs/shortcuts.md` (a sentence about the markers, under contextual keys or a new "Gutter" note)

**Interfaces:**
- Consumes: `lineColOffset` (Task 4), `app.Diagnostic` (Task 3), `decoration.Decoration` and `decoration.Squiggle` (`github.com/oligo/gvcode/textstyle/decoration`), `Editor.AddDecorations`, `Editor.ClearDecorations(source string)`.
- Produces:
  ```go
  const diagDecorationSource = "asm-diagnostics"
  func diagnosticDecorations(text string, diags []app.Diagnostic, docID string, p config.Palette) []decoration.Decoration
  type DiagnosticGutter struct { /* th, marks map[int]diagMark (0-based line) */ }
  func NewDiagnosticGutter(th *uitheme.ResolvedTheme) *DiagnosticGutter
  func (g *DiagnosticGutter) SetTheme(th *uitheme.ResolvedTheme)
  func (g *DiagnosticGutter) SetDiagnostics(diags []app.Diagnostic, docID string)
  // gutter.InteractiveGutter: ID "asm-diagnostics", Priority 250 (left of the
  // breakpoint column; higher priority sits further from the text), Width 14dp × UI scale,
  // HandleClick returns false, HandleHover returns the line's messages joined by "\n".
  ```

- [ ] **Step 1: Write the failing tests**

- `TestDiagnosticDecorations`:
  - The text is `"a\n  mov x\n"`.
  - One error on line 2 with no column gives one decoration: `Start 4`, `End 9`, `Squiggle.Color` from `p.Danger`, and `Source == diagDecorationSource`.
  - A warning uses `p.Warning`.
  - Diagnostics of another `DocID` are ignored.
  - `Col 5` on line 2 starts at offset 6.
- `TestDiagnosticDecorationsSkipLinesPastEnd`: a diagnostic on line 9 of a 2-line text gives no decoration and does not panic. An empty line, where start equals end, also gives none.
- `TestDiagnosticGutterMarks`:
  - With an error and a warning on line 3 and a warning on line 5, `HandleHover(2)` returns both messages and `HandleHover(4)` returns the warning.
  - `HandleHover(0)` is nil.
  - The mark for line 3 has error severity (error wins).

- [ ] **Step 2: Run the tests and watch them fail**

- [ ] **Step 3: Implement**

- **Squiggles:** `diagnosticDecorations` goes from `lineColOffset(text, line, col)` to the end of that line. Colors go through `gvcolor.MakeColor`.
- **Re-applying them:** the Shell runs `applyDiagnostics(snap)`. It calls `s.editor.ClearDecorations(diagDecorationSource)`, then `AddDecorations(...)`, then `s.diagGutter.SetDiagnostics(...)`. It runs whenever:
  - `syncDocument` calls `SetText`
  - `snap.DiagVersion != s.diagVersion`
  - the theme changes in `syncTheme`

  Store `s.diagVersion`.
- **Gutter `Layout`:** draws per visible paragraph, aligned like `BreakpointGutter.Layout`:
  - errors: an `✕` made of two stroked diagonals, in `p.Danger`
  - warnings: an upward triangle `▲`, in `p.Warning`
  - stroke width and size scale with `th.UIScale`

  Register it in `NewShell` with `gvcode.WithGutter(diagGutter)`.

- [ ] **Step 4: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./internal/ui/...`

- [ ] **Step 5: Update the docs and commit**

- CHANGELOG (Added): "Build errors and warnings are underlined in the editor, marked in the gutter (✕ error, ▲ warning), clickable in the Console, and reachable with F8 / Shift+F8."
- `git commit -m "feat(ui): diagnostic squiggles and gutter markers"`

---

### Task 6: Save As

**Files:**
- Modify: `internal/workspace/manager.go`, `internal/workspace/manager_test.go`, `internal/app/workspace_actions.go` (`RenameFile` refactor, new `SaveAs`), `internal/app/unsaved.go`, `internal/app/unsaved_test.go`, `internal/app/commands.go`, `internal/ui/panels/explorer.go`, `internal/ui/panels/shell.go` (`dispatch`, `saveActiveTab`, `resolveUnsaved`), `internal/ui/panels/unsaved.go`, `docs/shortcuts.md`, `CHANGELOG.md`
- Test: `internal/ui/panels/explorer_test.go`

**Interfaces:**
- Consumes: `c.diags` (Task 3), `SafeJoin`, `atomicWriteFile`.
- Produces:
  ```go
  // workspace
  func (m *Manager) SaveAs(id, relPath string) (Document, error)
  // app
  func (c *Controller) SaveAs(id, relPath string) error
  func (c *Controller) retargetDocLocked(oldID, newID string) // breakpoints, debugBuiltID, stopDocID, diags[*].DocID, reveal.DocID
  CmdFileSaveAs CommandID = "file.saveAs" // "Save As…", "Ctrl+Shift+S"
  UnsavedSaveAs UnsavedChoice              // appended after UnsavedDiscard
  // UnsavedPrompt addition:
  SaveAsTab string // a scratch tab Save As can keep; "" when none or no folder is open
  // explorer
  func (e *ExplorerPanel) OpenSaveAsPrompt(id, suggested string)
  ```

- [ ] **Step 1: Write the failing workspace test `TestManagerSaveAs`**

Use a temp workspace:
- **Scratch tab with content `"x\n"`:** `SaveAs(scratchID, "sub/new.s")` gives:
  - `ID "sub/new.s"`, `Scratch false`, `Dirty false`, `SavedContent "x\n"`
  - the file exists with that content, and the parent directory was created
  - the tab is still active, at the same index
  - the old ID is gone
- **File tab `a.s`:** `SaveAs("a.s", "b.s")` writes `b.s`, leaves `a.s` unchanged on disk, and the tab now has ID `b.s`.
- **Errors:**
  - an existing target gives `os.ErrExist`
  - `"../x.s"` gives `ErrPathOutsideRoot`
  - an unknown ID gives `ErrDocumentNotFound`
  - no folder gives `ErrNoWorkspace`

- [ ] **Step 2: Run the test and watch it fail, then implement `Manager.SaveAs`**

Steps, mirroring `CreateFile` for the checks and `RenameFile` for the tab update:
1. `SafeJoin`.
2. Reject an existing path with `os.ErrExist`, using `os.Lstat`.
3. Reject an open tab that already has that ID.
4. `MkdirAll` the parent.
5. `atomicWriteFile`.
6. Turn the tab into a file document.
7. Refresh the tree on a best-effort basis.

Run: `go test -tags novulkan -run TestManagerSaveAs ./internal/workspace`, expecting PASS.

- [ ] **Step 3: Write the failing controller tests**

- `TestSaveAsRetargetsDocumentState`:
  - A scratch tab with a breakpoint on line 1, and a failed build that left a diagnostic on it.
  - After `SaveAs(id, "kept.s")`:
    - `Breakpoints` for the active tab is `[1]`
    - `Diagnostics[0].DocID == "kept.s"`
    - `Tabs` shows `kept.s` not scratch
    - `Logs` contains `[workspace] saved untitled-1.s as kept.s`
- `TestRenameFileStillRetargets`: the existing rename test keeps passing through `retargetDocLocked`.
- `TestUnsavedPromptOffersSaveAsForScratch`:
  - With a folder open and a dirty scratch tab, `CloseTab(scratch)` holds.
  - `Unsaved.SaveAsTab == scratchID`.
  - `ResolveUnsaved(UnsavedSaveAs)` clears the prompt, makes the scratch tab active, and leaves it open.
  - With no folder, `SaveAsTab == ""`.

- [ ] **Step 4: Implement**

**Controller:**
- `Controller.SaveAs` does the following, under the lock:
  - `ws.SaveAs`
  - `retargetDocLocked`
  - `delete(c.scratchLibc, oldID)`
  - `treeGen++` and `docVersion++`

  Then, outside the lock: `persistSession()` and the log line.
- `RenameFile` uses `retargetDocLocked` in place of its inline remap.

**Unsaved prompt:**
- `unsavedPromptLocked` sets `SaveAsTab` to the first affected scratch tab when `c.ws.Root() != ""`.
- `ResolveUnsaved(UnsavedSaveAs)` drops `c.pending`, does `ws.SetActive(SaveAsTab)`, and returns.

**Commands:** add `CmdFileSaveAs` after `CmdFileSave`, plus its `docs/shortcuts.md` row.

**UI:**
- `dispatch(CmdFileSaveAs)`:
  - With no `snap.WorkspaceRoot`, log `[workspace] open a folder first to save a file`.
  - Otherwise call `s.explorer.OpenSaveAsPrompt(snap.ActiveTabID, cmp.Or(snap.ActiveRelPath, activeTitle))`.
- `saveActiveTab` on a scratch tab (`ErrScratchDocument`) does the same in place of today's log line.
- Explorer:
  - a new `explorerModeSaveAs` stores `saveAsID`
  - its prompt label is "Save as"
  - submit calls `ctrl.SaveAs(e.saveAsID, value)`; an error becomes `inlineErr` and the prompt stays open, success closes it
  - `explorerPromptOpen` already covers the new mode
- `unsaved.go`:
  - when `p.SaveAsTab != ""`, add a "Save As…" button (`btnSaveAs`, `pal.Accent`, outlined) before Discard
  - the message's scratch sentence becomes "Use Save As to keep a scratch buffer."
  - `resolveUnsaved(UnsavedSaveAs)` then opens the explorer's Save As prompt for that tab
- Panels test `TestSaveAsPromptSavesScratch`:
  - Ctrl+Shift+S opens the prompt prefilled with `untitled-1.s`.
  - Submitting `kept.s` saves the file and closes the prompt.

- [ ] **Step 5: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./internal/workspace ./internal/app ./internal/ui/...`

- [ ] **Step 6: Commit**

- CHANGELOG (Added): "Save As (Ctrl+Shift+S) saves any tab, including scratch buffers, to a new workspace file; Ctrl+S on a scratch buffer opens it, and so does the unsaved-changes prompt."
- `git commit -m "feat: Save As for scratch buffers and files"`

---

### Task 7: Back up a corrupt `config.json`

**Files:**
- Modify: `internal/config/config.go` (`Load`, lines 299–321), `internal/config/config_test.go`, `docs/configuration.md`, `CHANGELOG.md`

**Interfaces:**
- Produces: `Load` moves an unparsable file to `<path>.corrupt-<YYYYMMDD-HHMMSS>` (local time, layout `20060102-150405`). It still returns `DefaultConfig()` with a nil error.

  The warning says: `failed to parse config %q (%v); moved it to %q and using defaults`.

  If the move fails, the warning says: `failed to parse config %q (%v); could not back it up (%v); using defaults`.

- [ ] **Step 1: Write the failing test `TestLoadBacksUpCorruptConfig`**

- Write `{"theme":` to `dir/config.json`.
- `Load` returns defaults, one warning containing `.corrupt-`, and a nil error.
- `config.json` no longer exists.
- Exactly one `config.json.corrupt-*` file exists, and its bytes equal the original.
- A following `Save` creates a fresh `config.json` and leaves the backup untouched.

- [ ] **Step 2: Run the test and watch it fail, then implement with `os.Rename`**

Rename, don't copy: the bytes stay intact and the next `Save` cannot overwrite them.

- [ ] **Step 3: Run the tests and expect a pass**

Run: `go test -tags novulkan ./internal/config`

- [ ] **Step 4: Update the docs and commit**

- `docs/configuration.md`: one sentence, where the file location is described.
- CHANGELOG (Fixed): "A config.json that fails to parse is kept as config.json.corrupt-<time> instead of being overwritten by the next settings change."
- `git commit -m "fix(config): keep a corrupt config.json instead of overwriting it"`

---

### Task 8: Workspace disk state: stamps, change detection, conflict-aware save

**Files:**
- Modify: `internal/workspace/manager.go`, `internal/workspace/manager_test.go`

**Interfaces:**
- Consumes: `Manager.SaveAs` (Task 6) must also stamp.
- Produces:
  ```go
  var ErrDiskConflict = errors.New("file changed on disk")
  // Document additions:
  Deleted  bool // the file is gone from disk; the tab keeps its text and counts as dirty
  Conflict bool // the file changed on disk while the tab had unsaved edits
  // unexported: stamp diskStamp{mod time.Time; size int64}, set whenever the manager reads or writes the file
  type DiskChangeKind uint8
  const (
      DiskReloaded DiskChangeKind = iota + 1 // clean tab took the new disk text
      DiskConflict                           // dirty tab; disk text not loaded
      DiskDeleted
      DiskRestored                           // a Deleted file is back with the saved text
  )
  type DiskChange struct { ID, RelPath string; Kind DiskChangeKind }
  func (m *Manager) CheckDisk() []DiskChange
  func (m *Manager) ReloadDocument(id string) error    // take disk text, clear Dirty/Conflict/Deleted
  func (m *Manager) OverwriteDocument(id string) error // SaveDocument without the conflict check
  ```
- Behavior changes:
  - `UpdateContent` computes `Dirty = content != SavedContent || Deleted`.
  - `SaveDocument` returns `ErrDiskConflict` in two cases:
    - when `Conflict` is set
    - when the file's current stat differs from `stamp` and its content differs from `SavedContent`; in this case it also sets `Conflict`
  - Saving a `Deleted` document recreates the file and clears `Deleted`.

- [ ] **Step 1: Write the failing tests**

Every test changes mtime explicitly with `os.Chtimes(path, t, t)`, using `t := time.Now().Add(time.Minute)` after writing, so mtime granularity cannot hide a change.

- `TestCheckDiskIgnoresOwnSave`: edit, `SaveDocument`, then `CheckDisk()` returns nil. Also call `CheckDisk()` twice with no change: nil.
- `TestCheckDiskReloadsCleanTab`:
  - An outside write of `"new\n"` gives `[{ID:"a.s", Kind: DiskReloaded}]`.
  - `Content`, `SavedContent` and `Dirty`: `"new\n"`, `"new\n"`, false.
  - A second `CheckDisk` returns nil.
- `TestCheckDiskTouchOnlyIsNoChange`: same content with a new mtime gives nil, and the stamp updates.
- `TestCheckDiskMarksConflictOnDirtyTab`:
  - A dirty tab plus an outside write gives `DiskConflict`.
  - `Content` keeps the user's text, and `Conflict` is true.
  - A second `CheckDisk` returns nil (reported once).
  - `SaveDocument` gives `ErrDiskConflict`, and the file still has the outside text.
  - `OverwriteDocument` writes the user's text and clears `Conflict`.
- `TestSaveDetectsChangeBetweenPolls`: a dirty tab plus an outside write, with no `CheckDisk`. `SaveDocument` gives `ErrDiskConflict` and sets `Conflict`.
- `TestReloadDocumentTakesDiskText`: a conflicted tab. `ReloadDocument` sets the disk text, clears `Dirty` and `Conflict`. On a deleted file it returns an error wrapping `os.ErrNotExist`.
- `TestCheckDiskDeletedFile`:
  - Remove the file: `DiskDeleted`, and `Deleted` and `Dirty` are true.
  - A second check returns nil.
  - `SaveDocument` recreates the file and clears `Deleted`.
  - In a variant, writing the same text back gives `DiskRestored`, with `Deleted` false and `Dirty` false.
- Scratch tabs are never reported.

- [ ] **Step 2: Run the tests and watch them fail**

Run: `go test -tags novulkan -run 'CheckDisk|Reload|DetectsChange' ./internal/workspace`

- [ ] **Step 3: Implement**

- **Stamps:** `stat → diskStamp` runs after every read or write in `OpenFile`, `CreateFile`, `RenameFile`, `SaveDocument`, `OverwriteDocument`, `SaveAs`, `ReloadDocument`, and `CheckDisk`.
- **`CheckDisk`:**
  - stats each non-scratch tab
  - reads with `readWorkspaceFile` only when the stamp differs
  - emits at most one change per tab per call
- Keep the methods' doc comments to the behavior table above.

- [ ] **Step 4: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./internal/workspace ./internal/app`. The app tests that save must still pass.

- [ ] **Step 5: Commit**

`git commit -m "feat(workspace): detect outside changes and refuse silent overwrites"`

---

### Task 9: Controller and UI for disk changes

**Files:**
- Modify: `internal/app/workspace_actions.go` (`CheckDisk`, `WatchDisk`, `SaveActiveTab`), `internal/app/unsaved.go`, `internal/app/app.go` (`TabSummary`), `internal/app/unsaved_test.go` or a new `internal/app/disk_test.go`, `internal/ui/panels/editor.go` (info bar), `internal/ui/panels/unsaved.go`, `cmd/ayra-ide/main.go`, `docs/configuration.md` (or README "Editing" note), `CHANGELOG.md`

**Interfaces:**
- Consumes: everything Task 8 produces.
- Produces:
  ```go
  func (c *Controller) CheckDisk()                       // one poll; logs each change, bumps docVersion when text was replaced, notifies
  func (c *Controller) WatchDisk(interval time.Duration) // ticker goroutine in c.wg until Close; call once
  // TabSummary additions:
  Deleted, Conflict bool
  // UnsavedPrompt addition:
  Conflict bool // the prompt is a disk conflict: Save overwrites the file, Discard reloads it
  ```
- Log lines (exact):
  - `[workspace] reloaded %s (changed on disk)`
  - `[workspace] %s changed on disk; your unsaved edits are kept`
  - `[workspace] %s was deleted on disk; save to recreate it`
  - `[workspace] %s is back on disk`

- [ ] **Step 1: Write the failing tests**

- `TestControllerCheckDiskReloadsAndLogs`:
  - Change `main.s` on disk while it is the clean active tab.
  - After `ctrl.CheckDisk()`:
    - `DocVersion` is up
    - `ActiveContent` holds the new text
    - the reload log line is present
  - A second `CheckDisk` changes nothing.
- `TestSaveConflictOverwriteAndReload`:
  - A dirty `main.s`, then an outside change, then `CheckDisk`.
  - `Tabs[...]` shows `Conflict`.
  - `SaveActiveTab()` returns nil, and `Unsaved` is `{Conflict: true, Tabs: ["main.s"], CanSave: true}`.
  - `ResolveUnsaved(UnsavedSave)` writes the user's text to disk.
  - The same setup again, then `ResolveUnsaved(UnsavedDiscard)` loads the disk text, with `DocVersion` up and not dirty.
  - `UnsavedCancel` keeps both versions.
- `TestDeletedFileKeepsEditsAndCloseAsks`:
  - Delete the file; `CheckDisk` marks `Deleted`.
  - `CloseTab` holds an unsaved prompt.
  - `SaveActiveTab` recreates the file.
- `TestWatchDiskStopsOnClose`:
  - Call `WatchDisk(5 * time.Millisecond)`, change a file, and wait until the reload log appears.
  - `Close()` returns within 2 s.
  - Runs under `-race`.

- [ ] **Step 2: Run the tests and watch them fail**

- [ ] **Step 3: Implement**

- **`CheckDisk`:** does `ws.CheckDisk()` under `c.mu`, and `docVersion++` if any change was `DiskReloaded`. After unlocking it logs and notifies.
- **`SaveActiveTab`:** on `errors.Is(err, workspace.ErrDiskConflict)`, set `c.pending = &pendingAction{kind: pendingDiskConflict, arg: id}`, notify, and return nil.
- **Pending conflict:**
  - `dirtyForLocked` returns the one open document for this kind.
  - `unsavedPromptLocked` sets `Conflict: true`, `CanSave: true`, and `Tabs` to that document's title.
  - `ResolveUnsaved` for this kind:
    - Save calls `ws.OverwriteDocument`.
    - Discard calls `ws.ReloadDocument` and `docVersion++`.
    - Both clear `pending` and log `[workspace] saved %s` or `[workspace] reloaded %s from disk`.
- **`WatchDisk`:** `c.wg.Go` running a `time.Ticker` loop. It exits on `<-c.baseCtx.Done()` and calls `c.CheckDisk()` on each tick. `main.go` calls `ctrl.WatchDisk(2 * time.Second)` right after `RestoreSession` / `OpenPath`.
- **UI:**
  - The info bar appends, in `p.Warning`, "deleted on disk" or "changed on disk" for the active tab.
  - When `p.Conflict`, `unsaved.go` shows:
    - the title "File changed on disk"
    - the message "%s changed on disk and has unsaved edits here. Overwrite the file with your edits, or reload it and lose them?"
    - buttons Cancel / Reload (`pal.Danger`) / Overwrite (`pal.Accent`, filled)
    - default focus on Cancel
  - Panels test `TestConflictPromptLabels` checks the title, the message, and the default focus on Cancel for a conflict prompt.

- [ ] **Step 4: Run the tests and expect a pass**

Run: `go test -race -tags novulkan ./...`

- [ ] **Step 5: Update the docs and commit**

- Docs: two sentences on outside changes (silent reload when clean; the prompt when dirty; polling every 2 s).
- CHANGELOG (Added): "Open files are watched: a clean tab reloads when the file changes on disk; a tab with unsaved edits is marked and Save asks to overwrite or reload; a deleted file's tab keeps its text and Save recreates it."
- `git commit -m "feat: watch open files for outside changes and deletion"`

---

### Task 10: Exit check and milestone close-out

**Files:**
- Modify: `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` (mark M3b complete; record Ruling 1 by moving `◆` under M9), `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md:271-273` (completion line), `README.md` only if it lists shipped features

- [ ] **Step 1: Run the full verification**

Run: `make ci`
Expected: exit 0, zero SKIP, lint clean.

- [ ] **Step 2: Run the GUI exit check**

Use a fresh `make build` and the `hyprctl`/`wtype`/`grim` method used for Milestone 3a. Keyboard only:
1. In a GAS file, type `foo %rax` on line 5 and press Ctrl+F5. The Console shows a `main.s:5: error:` row, the line is squiggled, and the gutter shows `✕`.
2. Press F8. The caret lands on line 5.
3. Fix the line, Ctrl+S, Ctrl+F5. The program runs, and the squiggle and marker are gone.
4. Press F9, then F5. Execution stops at the breakpoint; F10 steps.
5. Ctrl+N, type text, Ctrl+Shift+S, enter `kept.s`, Enter. `kept.s` exists on disk.
6. Change `kept.s` from a shell (`printf` to the file). Within about 2 s the tab shows the new text.

Take a screenshot per step into the scratchpad, and report what each showed.

- [ ] **Step 3: Close out the docs and commit**

- Roadmap and architecture spec: M3b complete (date 2026-12-21 or the actual day), and `◆` moved to M9.
- `git commit -m "docs: Milestone 3b complete"`
