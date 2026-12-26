# Milestone 8 — History, Reverse Stepping & Deep Inspection Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a bounded stop-snapshot ring buffer with end-of-line history inlays and per-instruction "Why Flag Changed", tier-1 reverse stepping via GDB `record full` (`--reverse`, 200k cap handling, GDB 12–13 `no-history` fallback, and AVX/unsupported-instruction degradation), executed-line coverage with non-color gutter ticks and Clear, telescoping stack inspection with `vmmap` classification, and register-pointer memory coloring for `RSP`/`RBP`/`RSI`/`RDI`.

**Architecture:** `internal/debug` stays pure Go and stdlib-only (zero UI or `internal/lang` imports), extending `debug.Engine` and `GDBEngine` with `record full` control, `--reverse` stepping, `info record` cap checks, pure-Go flag-change explanations (`ExplainFlagChanges`), and `vmmap`/pointer telescoping (`ClassifyPointer`, `TelescopePointer`). `internal/app` owns the bounded 256-entry stop-snapshot ring buffer, read-only history navigation, executed-line coverage tracker, and inlay projection, keeping `StateSnapshot` immutable for the UI thread. `internal/ui/panels` adds `CoverageGutter` (also caching visible paragraph geometry for zero-fork EOL history inlays via `TextView.RuneCoords`), the History and VMMap inspector tabs, telescoping stack rows, Why-Flag-Changed and History banners, reverse-stepping toolbar controls, and register-pointer colored memory hex groups using only existing `ResolvedTheme.Palette` tokens.

**Tech Stack:** Go 1.27.5, Gio v0.10.3, gvcode v0.8.2, GNU GDB 12–18 (MI3), GNU `as` + `ld`, NASM 2.16+.

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Gates" (`gvcode inlay spike` line 77, `AVX instructions under record full` line 80) and "Milestone 8: History, Reverse Stepping & Deep Inspection" (lines 162–170). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

---

## Global Constraints

- Headless core (`internal/config`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty`, `internal/app`) MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md rule 1).
- `internal/debug` stays stdlib-only — do NOT import `internal/lang`.
- Every new method on `debug.Engine` MUST also be implemented on the two test doubles: `fakeDebugEngine` (`internal/app/app_test.go`) and `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`).
- No hardcoded colors or fonts in UI panels: read colors strictly from existing `ResolvedTheme.Palette` tokens (do not add new theme keys) and typography from the 7 typed `config.FontSection`s. Pair every color cue with a non-color cue (glyph, bold weight, or explicit tag text).
- Every new user action gets a `CommandID` in `internal/app/commands.go`, a handler in `Shell.dispatch`, and a matching row in `docs/shortcuts.md` (`TestShortcutsDocMatchesTable` and `TestEveryCommandHasHandler` enforce parity).
- Subprocess arguments go directly to `exec.CommandContext` (never `sh -c`). Validate/sanitize all values passed to GDB/MI3 commands.
- Build and test with `-tags novulkan`. `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`, zero `--- SKIP`) must pass after every task. Follow Go 1.27 idioms (`use-modern-go`).
- Record user-visible changes under `CHANGELOG.md` `[Unreleased]` and write concise intent-focused GoDoc on every exported type, interface, and function.

---

## Empirically Verified Rulings

1. **GDB `record full`, `--reverse` stepping, 200k cap, and AVX gate (probed on GNU GDB 18.1, x86-64 Linux):**
   - **Enable/disable:** `-interpreter-exec console "record full"` emits `=record-started,thread-group="i1",method="full"` + `^done`. `-interpreter-exec console "record stop"` emits `=record-stopped,thread-group="i1"` + `^done`. Optional cap override before `record full`: `-gdb-set record full insn-number-max <N>` (GDB default is `200000`).
   - **Reverse exec MI commands:** `-exec-step-instruction --reverse`, `-exec-next-instruction --reverse`, `-exec-continue --reverse`. Verified across `call`/`ret` pairs: registers (`RAX`, `RSP`, `RIP`) restore accurately.
   - **Start-of-history quirk (GDB 14–18 vs GDB 12–13):**
     - GDB 14–18 emit `*stopped,reason="no-history",frame={...}` and `~"Reached end of recorded history; stopping.\nBackward execution from here not possible.\n"`.
     - **Verified GDB 18.1 quirk:** Sending another `-exec-step-instruction --reverse` *after* stopping at `no-history` causes GDB 18.1 to step **forward** one instruction. Guard against this with `atHistoryStart bool` on `gdbSession`, refusing further `--reverse` exec commands with `ErrNoHistory` until any forward exec runs.
     - **Forward replay boundary:** When continuing forward after rewinding, GDB emits `*stopped,reason="no-history"` with `~"Following forward execution will be added to history.\n"`. Distinguish backward start-of-history (`lastExecReverse == true`) from forward replay boundary (`lastExecReverse == false`, where `atHistoryStart` stays `false`).
     - **GDB 12–13 fallback:** GDB 12–13 lack `reason="no-history"`. Track `sawNoHistoryText` on `~`/`&` stream lines matching `"no more reverse-execution history"`, `"reached end of recorded history"`, or `"backward execution from here not possible"`. When `lastExecReverse == true` and (`reason == "no-history"` OR `sawNoHistoryText` OR (`reason == ""` && `snap.RIP == prevRIP`)), normalize `StopReason = "no-history"` and set `atHistoryStart = true`.
   - **200k-instruction cap (`stop-at-limit` + `confirm off` discovery):**
     - Under `--interpreter=mi3` with `-gdb-set confirm off`, GDB auto-answers `y` to its `stop-at-limit` prompt and silently wraps (dropping oldest entries) instead of halting.
     - Verified via `-interpreter-exec console "info record"` output:
       ```text
       Active record target: record-full
       Record mode:
       Lowest recorded instruction number is 3.
       Highest recorded instruction number is 7.
       Log contains 5 instructions.
       Max logged instructions is 6.
       ```
     - Query `info record` after stops while recording is active (local GDB query, no target ptrace). When `Lowest > 1` or (`Max > 0 && Logged >= Max`), stop GDB recording (`record stop`) and transition `RecordStatus.Mode = RecordReadOnly` with `"Record cap reached (<Max> instructions); live reverse stepping stopped — browsing read-only stop history"`.
   - **AVX / unsupported VEX instructions (closes M8 AVX gate):**
     - Verified on GDB 18.1: basic AVX/AVX2 instructions (`vmovq`, `vpbroadcastq`, `vpaddd`, `vpaddq`, `vzeroupper`) **succeed** under `record full` and `-exec-step-instruction --reverse` restores `YMM` registers (`$ymm1.v4_int64[3]` reverted from `574908040` to `0`).
     - Verified on GDB 18.1 with FMA (`vfmadd213ps ymm0, ymm1, ymm2`) — and similarly for AVX/AVX2 on older GDB 12–16: GDB emits `^running` + `*running`, then `&"Process record does not support VEX instruction 0xa8 at address 0x401007.\n"` followed by `^error,msg="Process record: failed to record execution log."`, leaving the target stopped at the instruction.
     - Catch `"process record does not support"` / `"failed to record execution log"` on `&` / `^error`: stop `record full`, transition `RecordStatus.Mode = RecordReadOnly` with the unsupported-instruction message, and re-publish stop so forward stepping is never wedged.
   - **Shadow call stack:** Invalidate `s.shadow.invalidate("shadow stack cleared by reverse execution")` before any `--reverse` command.

2. **`gvcode` v0.8.2 inlay spike (closes M8 gvcode inlay gate):**
   - `gvcode@v0.8.2` lacks a built-in `InlayText` decoration, **but** `s.editor.TextView()` is exported and exposes `RuneCoords(runeIdx int) f32.Point` (baseline coordinates already adjusted by `-scrollOff`), `Viewport() image.Rectangle`, and `s.editor.GutterWidth() int`.
   - `CoverageGutter` receives visible `ctx.Paragraphs []gutter.Paragraph` (`Index`, `StartY`, `EndY`, `Ascent`, `Descent`, `RuneOff`, `Runes`) and `ctx.Viewport` during `s.editor.Layout(gtx, s.th.Shaper)` and caches them per frame.
   - `paintHistoryInlays` runs immediately after `s.editor.Layout` in `layoutEditorPane`: for each visible paragraph with an entry in `snap.HistoryInlays[para.Index+1]`, compute `endRune` (excluding trailing `\n`/`\r`), `x := int(tv.RuneCoords(endRune).X) + gutterW + gtx.Dp(unit.Dp(16))`, `y := para.StartY - viewport.Min.Y - para.Ascent.Ceil()`, clip to `image.Rect(gutterW, 0, dims.Size.X, dims.Size.Y)`, and render a single-line `s.th.Label(config.SectionEditor, font.Normal, text)` in `p.TextMuted` (or `p.RegChanged` for the most recently executed line). Zero gvcode fork, O(visible lines), exact baseline alignment, zero input interference.

3. **Telescoping stack & `vmmap`:**
   - Reuse existing `debug.ProcMap` (`maps_linux.go` / `maps_other.go`) and `elfSymbols` (`elfsyms.go`). Extract `s.ensureInferiorPID(ctx)` in `gdb_mi.go` so both `Crash` and `VMMap` share it.
   - Populate `Snapshot.VMMap` from `readProcMaps(pid)` on every stop.
   - Classify pointers into `"code"` (`x` perm), `"stack"` (`[stack]`), `"heap"` (`[heap]`), `"rodata"` (`r--*`), `"data"` (`rw-*` non-stack/heap), `"vdso"` (`[vdso]`/`[vvar]`/`[vsyscall]`), `"mapped"`, or `""`.
   - Dereference stack qwords 1–2 levels (`maxDepth = 2`) with cycle detection (`visited` map) and per-stop address memoization (`map[uint64][]byte`), extracting printable ASCII string previews (≥3 printable ASCII bytes, up to 32 chars) when pointing into readable data/rodata/stack. Always pair color with explicit text tags (`[code]`, `[stack]`, `[heap]`, `[ro]`, `[data]`, `[vdso]`).

4. **Register-pointer memory coloring (`RSP`, `RBP`, `RSI`, `RDI`):**
   - Use existing `ResolvedTheme.Palette` tokens only: `RSP` → `p.Accent`, `RBP` → `p.Warning`, `RSI` → `p.Success`, `RDI` → `p.Directive`.
   - Render each byte group individually so groups containing `RSP`/`RBP`/`RSI`/`RDI` get bold + colored foreground + subtle tinted `p.SelectionBg` background, and always append non-color row tags (e.g., `[RSP]`, `[RSI,RDI]`) plus a clickable `RSP | RBP | RSI | RDI | RIP` legend bar above the hex dump.

5. **Commands & Keymaps (zero conflicts across `vscode`, `jetbrains`, `gdb`):**
   - Add 11 commands to `internal/app/commands.go` (matching rows in `docs/shortcuts.md`, handlers in `Shell.dispatch`):
     - `CmdToggleRecord` (`"debug.toggleRecord"`, `"Toggle Execution Recording (record full)"`, `""`)
     - `CmdReverseStepInto` (`"debug.reverseStepInto"`, `"Reverse Step Into (rsi)"`, `"Alt+F11"`)
     - `CmdReverseStepOver` (`"debug.reverseStepOver"`, `"Reverse Step Over (rni)"`, `"Alt+F10"`)
     - `CmdReverseContinue` (`"debug.reverseContinue"`, `"Reverse Continue"`, `"Alt+F5"`)
     - `CmdHistoryBack` (`"debug.historyBack"`, `"Inspect Previous Stop Snapshot"`, `""`)
     - `CmdHistoryForward` (`"debug.historyForward"`, `"Inspect Next Stop Snapshot"`, `""`)
     - `CmdHistoryLive` (`"debug.historyLive"`, `"Return to Live Debug State"`, `""`)
     - `CmdToggleInlays` (`"view.toggleHistoryInlays"`, `"Toggle History Inlays"`, `""`)
     - `CmdClearCoverage` (`"debug.clearCoverage"`, `"Clear Executed-Line Coverage"`, `""`)
     - `CmdFocusHistory` (`"focus.history"`, `"Focus History"`, `""`)
     - `CmdFocusVMMap` (`"focus.vmmap"`, `"Focus Memory Map (vmmap)"`, `""`)

---

## Review Focus

1. **GDB 18.1 `no-history` reverse-becomes-forward quirk.** After hitting start-of-history, issuing another `--reverse` command advances *forward* in GDB 18.1. `atHistoryStart` must refuse further reverse commands with `ErrNoHistory` until a forward exec runs, and forward replay boundary `reason="no-history"` must NOT set `atHistoryStart`. → `TestGDBEngineReverseStepCallRet` (Task 1).
2. **Silent ring-wrap under `confirm off`.** `confirm off` auto-answers GDB's `stop-at-limit` prompt and drops oldest entries silently. Polling `info record` and checking `Lowest > 1 || (Max > 0 && Logged >= Max)` stops recording and degrades to `RecordReadOnly` with a clear message. → `TestGDBEngineRecordCapDegradesToReadOnly` (Task 1).
3. **Unsupported VEX/FMA instructions.** `vfmadd213ps` triggers `&"Process record does not support ..."` + `^error` and leaves the inferior stopped. Catching this stops recording, transitions to `RecordReadOnly`, and re-publishes the stop so forward stepping never wedges. → `TestGDBEngineRecordAVXAndUnsupported` (Task 1).
4. **Inlay coordinate drift and clipping.** `paintHistoryInlays` must skip lines outside the viewport, strip trailing `\n`/`\r` before calling `RuneCoords`, and clip strictly to `[gutterW, dims.Size.X]`. → `TestCoverageGutterAndHistoryInlays` (Task 3).
5. **Telescoping cycles and unreadable pointers.** Cyclic stack pointers (`a -> b -> a`) must terminate cleanly at `maxDepth = 2` with zero infinite loops or redundant memory reads. → `TestTelescopePointerAndClassify` (Task 4).
6. **Non-color cues across every new view.** Coverage ticks (`✓`), history inlays (`←`), `vmmap` tags (`[code]`/`[stack]`/`[heap]`/`[ro]`/`[data]`/`[vdso]`), and memory pointer badges (`[RSP]`/`[RBP]`/`[RSI]`/`[RDI]`) must remain distinguishable without color across all 6 built-in themes. → Tests in Tasks 3, 4, and 5.

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/debug/record.go`, `record_test.go` | create | `RecordMode`, `RecordStatus`, `parseInfoRecord`, `no-history` & unsupported-insn matchers |
| `internal/debug/debug.go` | modify | `ErrNoHistory`, `ErrRecordUnsupported`, `RecordMode`, `RecordStatus`, `FlagReason`, `TelescopeHop`, `StackSlot.Class`/`Chain`, `LaunchSpec.RecordMaxInsns`, `Snapshot` fields, `Engine` record/reverse methods |
| `internal/debug/mi.go` | modify | forward `=record-started` and `=record-stopped` notifications if needed (keep `handleRecord` synchronous) |
| `internal/debug/gdb_mi.go` | modify | `SetRecording`, `ReverseStepInstruction`, `ReverseNextInstruction`, `ReverseContinue`, `atHistoryStart` guard, `info record` cap check, unsupported-insn downgrade, `ensureInferiorPID`, `VMMap` + telescoping stack in `snapshot()`, `FlagReasons` |
| `internal/debug/flagexplain.go`, `flagexplain_test.go` | create | pure-Go `ExplainFlagChanges` for x86-64 instructions |
| `internal/debug/vmmap.go`, `vmmap_test.go` | create | `ClassifyPointer`, `ExtractASCIIPreview`, `TelescopePointer` |
| `internal/debug/gdb_mi_linux_test.go` | modify | real GDB tests for reverse call/ret, record cap, AVX/FMA, telescoping stack & `vmmap` |
| `internal/app/app.go` | modify | `StateSnapshot` fields for recording, history, inlays, coverage; controller fields |
| `internal/app/history.go`, `history_test.go` | create | `StopHistoryEntry`, `RegDiff`, `FlagDiff`, 256-entry ring buffer, `LineInlaysForDoc`, `HistoryStepBack`/`Forward`/`Select`/`ReturnToLive`, `ToggleHistoryInlays`, `ToggleRecording`, `ReverseStepDebug` |
| `internal/app/coverage.go`, `coverage_test.go` | create | per-doc executed-line coverage tracker and `ClearCoverage` |
| `internal/app/debug_actions.go` | modify | record stop history + coverage on `EventStopped`, reset on session end |
| `internal/app/export.go` | modify | `FormatHistoryText`, `FormatVMMapText`, telescoping details in `FormatStackText` |
| `internal/app/commands.go` | modify | 11 new `CommandID`s and table entries |
| `internal/app/app_test.go` | modify | add `SetRecording`, `ReverseStepInstruction`, `ReverseNextInstruction`, `ReverseContinue` to `fakeDebugEngine` |
| `internal/ui/panels/coverage_gutter.go` | create | `CoverageGutter` (`✓` tick, hover, visible paragraph cache) |
| `internal/ui/panels/inlays.go` | create | `paintHistoryInlays` overlay renderer using `TextView.RuneCoords` |
| `internal/ui/panels/coverage_inlays_test.go` | create | headless Gio tests for `CoverageGutter` and `paintHistoryInlays` |
| `internal/ui/panels/vmmap.go`, `vmmap_test.go` | create | `inspectorTabVMMap` view and tests |
| `internal/ui/panels/history.go`, `history_test.go` | create | `inspectorTabHistory` view, banners, and tests |
| `internal/ui/panels/memory.go`, `memory_color_test.go` | create/modify | register-pointer coloring (`RSP`/`RBP`/`RSI`/`RDI`), non-color row tags, clickable legend |
| `internal/ui/panels/toolbar.go` | modify | `Rec`, `←Step`, `←Next`, `←Cont` controls |
| `internal/ui/panels/inspector.go` | modify | `History` & `VMMap` tabs, `layoutFlagReasonsBanner`, `layoutHistoryBanner`, telescoping `layoutStack` |
| `internal/ui/panels/editor.go` | modify | call `paintHistoryInlays`, add `Clear Cov` and `Inlays` controls in info bar |
| `internal/ui/panels/shell.go` | modify | wire `CoverageGutter`, new widgets/tabs, `dispatch`, `handleClicks` |
| `internal/ui/panels/shortcuts_test.go` | modify | add new `Engine` methods to `stubDebugEngine` |
| `docs/shortcuts.md` | modify | 11 command rows + `✓` coverage gutter marker |
| `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` | modify | close `gvcode inlay spike` and `AVX instructions under record full` gates; mark M8 complete |
| `docs/tech-debt.md` | modify | document EOL inlay horizontal-clipping note |
| `CHANGELOG.md` | modify | record M8 changes under `[Unreleased]` |

---

### Task 1: Reverse Stepping Engine (`record full` + `--reverse`, Cap & GDB 12–13 Fallback, AVX Gate)

**Files:**
- Create: `internal/debug/record.go`
- Create: `internal/debug/record_test.go`
- Modify: `internal/debug/debug.go`
- Modify: `internal/debug/gdb_mi.go`
- Modify: `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/app_test.go`
- Modify: `internal/ui/panels/shortcuts_test.go`

- [ ] **Step 1: Write failing unit tests in `internal/debug/record_test.go`**

```go
package debug

import "testing"

func TestParseInfoRecord(t *testing.T) {
	raw := `Active record target: record-full
Record mode:
Lowest recorded instruction number is 3.
Highest recorded instruction number is 7.
Log contains 5 instructions.
Max logged instructions is 6.
`
	info := parseInfoRecord(raw)
	if !info.active {
		t.Fatal("active = false, want true")
	}
	if info.lowest != 3 || info.highest != 7 || info.logged != 5 || info.max != 6 {
		t.Fatalf("got %+v, want lowest=3 highest=7 logged=5 max=6", info)
	}
	if !info.atCap() {
		t.Fatal("atCap() = false, want true when lowest > 1")
	}

	okInfo := parseInfoRecord(`Active record target: record-full
Lowest recorded instruction number is 1.
Highest recorded instruction number is 4.
Log contains 4 instructions.
Max logged instructions is 200000.
`)
	if okInfo.atCap() {
		t.Fatal("atCap() = true, want false below cap")
	}

	hitMax := parseInfoRecord(`Active record target: record-full
Lowest recorded instruction number is 1.
Highest recorded instruction number is 6.
Log contains 6 instructions.
Max logged instructions is 6.
`)
	if !hitMax.atCap() {
		t.Fatal("atCap() = false, want true when logged >= max")
	}

	inactive := parseInfoRecord("No active record target.\n")
	if inactive.active || inactive.atCap() {
		t.Fatalf("unexpected inactive info: %+v", inactive)
	}
}

func TestRecordStreamMatchers(t *testing.T) {
	noHistCases := []string{
		"Reached end of recorded history; stopping.\n",
		"Backward execution from here not possible.\n",
		"No more reverse-execution history.\n",
	}
	for _, s := range noHistCases {
		if !isNoHistoryMsg(s) {
			t.Errorf("isNoHistoryMsg(%q) = false, want true", s)
		}
	}
	if isNoHistoryMsg("Following forward execution will be added to history.\n") {
		t.Error("forward replay boundary must not match isNoHistoryMsg")
	}

	unsupCases := []string{
		"Process record does not support VEX instruction 0xa8 at address 0x401007.\n",
		"Process record: failed to record execution log.",
	}
	for _, s := range unsupCases {
		if !isRecordUnsupportedMsg(s) {
			t.Errorf("isRecordUnsupportedMsg(%q) = false, want true", s)
		}
	}
	if isRecordUnsupportedMsg("Continuing.\n") {
		t.Error("ordinary text matched isRecordUnsupportedMsg")
	}
}

func TestRecordModeString(t *testing.T) {
	if got := RecordOff.String(); got != "off" {
		t.Errorf("RecordOff.String() = %q, want off", got)
	}
	if got := RecordFull.String(); got != "full" {
		t.Errorf("RecordFull.String() = %q, want full", got)
	}
	if got := RecordReadOnly.String(); got != "readonly" {
		t.Errorf("RecordReadOnly.String() = %q, want readonly", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags novulkan -v ./internal/debug -run 'TestParseInfoRecord|TestRecordStreamMatchers|TestRecordModeString'`
Expected: FAIL with undefined `parseInfoRecord`, `isNoHistoryMsg`, `isRecordUnsupportedMsg`, `RecordOff`, `RecordFull`, `RecordReadOnly`.

- [ ] **Step 3: Create `internal/debug/record.go`**

```go
package debug

import (
	"regexp"
	"strconv"
	"strings"
)

// defaultRecordMaxInsns matches GDB's built-in `record full insn-number-max`.
const defaultRecordMaxInsns = 200000

// RecordMode tracks the lifecycle of GDB's `record full` execution log.
type RecordMode uint8

// Execution recording states reported in Snapshot.Record.
const (
	RecordOff      RecordMode = iota // recording is disabled
	RecordFull                       // GDB `record full` is active
	RecordReadOnly                   // cap or unsupported instruction stopped live recording; history remains browsable
)

// String returns a concise lowercase label for m.
func (m RecordMode) String() string {
	switch m {
	case RecordFull:
		return "full"
	case RecordReadOnly:
		return "readonly"
	default:
		return "off"
	}
}

// RecordStatus summarizes the active execution-recording state attached to each
// stopped Snapshot so UIs can show progress, cap warnings, and history bounds.
type RecordStatus struct {
	Mode           RecordMode
	Logged         int
	Max            int
	AtHistoryStart bool
	Message        string
}

type recordInfo struct {
	active  bool
	lowest  int
	highest int
	logged  int
	max     int
}

func (r recordInfo) atCap() bool {
	if !r.active {
		return false
	}
	return r.lowest > 1 || (r.max > 0 && r.logged >= r.max)
}

var (
	reRecLowest  = regexp.MustCompile(`Lowest recorded instruction number is (\d+)\.`)
	reRecHighest = regexp.MustCompile(`Highest recorded instruction number is (\d+)\.`)
	reRecLogged  = regexp.MustCompile(`Log contains (\d+) instructions?\.`)
	reRecMax     = regexp.MustCompile(`Max logged instructions is (\d+)\.`)
)

func parseInfoRecord(text string) recordInfo {
	var info recordInfo
	if strings.Contains(text, "Active record target: record-full") {
		info.active = true
	}
	if m := reRecLowest.FindStringSubmatch(text); len(m) == 2 {
		info.lowest, _ = strconv.Atoi(m[1])
	}
	if m := reRecHighest.FindStringSubmatch(text); len(m) == 2 {
		info.highest, _ = strconv.Atoi(m[1])
	}
	if m := reRecLogged.FindStringSubmatch(text); len(m) == 2 {
		info.logged, _ = strconv.Atoi(m[1])
	}
	if m := reRecMax.FindStringSubmatch(text); len(m) == 2 {
		info.max, _ = strconv.Atoi(m[1])
	}
	return info
}

func isNoHistoryMsg(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "no more reverse-execution history") ||
		strings.Contains(low, "reached end of recorded history") ||
		strings.Contains(low, "backward execution from here not possible")
}

func isRecordUnsupportedMsg(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "process record does not support") ||
		strings.Contains(low, "failed to record execution log")
}
```

- [ ] **Step 4: Update `internal/debug/debug.go` with sentinels, `FlagReason`, `TelescopeHop`, `Snapshot` fields, `LaunchSpec.RecordMaxInsns`, and `Engine` methods**

Add sentinels right after `ErrWatchpointLimit`:

```go
// ErrNoHistory is returned when a reverse execution command is issued while
// recording is disabled or already parked at the start of recorded history.
var ErrNoHistory = errors.New("no recorded reverse-execution history")

// ErrRecordUnsupported is returned when GDB process recording encounters an
// instruction it cannot log (such as certain VEX/FMA/AVX-512 opcodes) and
// degrades to read-only stop history.
var ErrRecordUnsupported = errors.New("process record does not support instruction")
```

Add `FlagReason` and `TelescopeHop` structs (used in Tasks 2 & 4 so `debug.go` is updated once):

```go
// FlagReason explains how the just-executed instruction modified a status flag.
type FlagReason struct {
	Flag    string
	Changed bool
	Set     bool
	Insn    string
	Reason  string
}

// TelescopeHop is one dereferenced step in a telescoping stack slot chain.
type TelescopeHop struct {
	Address uint64
	Class   string // "code", "stack", "heap", "rodata", "data", "vdso", "mapped", ""
	Symbol  string
	ASCII   string
}
```

Extend `StackSlot`:

```go
type StackSlot struct {
	Offset  int
	Address uint64
	Value   uint64
	Symbol  string         // nearest ELF symbol (e.g. "_start+0x12" or "helper"), "" if none
	Class   string         // pointer classification from VMMap
	Chain   []TelescopeHop // 1–2 dereference hops when Value points to readable memory
}
```

Extend `Snapshot`:

```go
	CurrentInsn   string       // disassembled instruction text at RIP
	PreviousInsn  string       // instruction executed prior to this stop (when available)
	FlagReasons   []FlagReason // plain-language explanations for changed flags
	Record        RecordStatus
	VMMap         []ProcMap
```

Extend `LaunchSpec`:

```go
	RecordMaxInsns int // optional override for GDB `record full insn-number-max`; 0 = GDB default (200000)
```

Extend `Engine` before `Stop()`:

```go
	// SetRecording enables or disables GDB `record full` execution logging for
	// live reverse stepping.
	SetRecording(enabled bool) error
	// ReverseStepInstruction steps backward by one executed machine instruction
	// (-exec-step-instruction --reverse). Returns ErrNoHistory at history start.
	ReverseStepInstruction() error
	// ReverseNextInstruction steps backward over a call instruction
	// (-exec-next-instruction --reverse). Returns ErrNoHistory at history start.
	ReverseNextInstruction() error
	// ReverseContinue resumes execution backward until a breakpoint, signal, or
	// the start of recorded history (-exec-continue --reverse).
	ReverseContinue() error
```

- [ ] **Step 5: Implement recording, reverse stepping, cap checks, and unsupported-instruction downgrade in `internal/debug/gdb_mi.go`**

Add fields to `gdbSession`:

```go
	recordMaxInsns    int
	recordMu          sync.Mutex
	recordMode        RecordMode
	recordLogged      int
	recordMax         int
	recordMsg         string
	atHistoryStart    bool
	lastExecReverse   bool
	lastInsnText      string
	sawNoHistoryText  atomic.Bool
	sawRecordUnsup    atomic.Bool
	recordUnsupMsg    atomic.Value // string
	inferiorPID       atomic.Int64 // already present
```

In `Start`, initialize `recordMaxInsns: spec.RecordMaxInsns` and `recordMax: defaultRecordMaxInsns` (or `spec.RecordMaxInsns` when `> 0`).

In `handleRecord`, add:

```go
	if rec.Kind == '~' || rec.Kind == '&' {
		if isNoHistoryMsg(rec.Text) {
			s.sawNoHistoryText.Store(true)
		}
		if isRecordUnsupportedMsg(rec.Text) {
			s.sawRecordUnsup.Store(true)
			s.recordUnsupMsg.Store(strings.TrimSpace(rec.Text))
		}
	}
```

And in the `case '=':` switch of `handleRecord`:

```go
	case "record-started":
		s.recordMu.Lock()
		s.recordMode = RecordFull
		s.recordMsg = ""
		s.atHistoryStart = false
		s.recordMu.Unlock()
	case "record-stopped":
		s.recordMu.Lock()
		if s.recordMode == RecordFull {
			s.recordMode = RecordOff
		}
		s.recordMu.Unlock()
```

Add `SetRecording` and the three `Reverse*` methods on `*GDBEngine`:

```go
// SetRecording enables or disables GDB `record full` execution recording.
func (e *GDBEngine) SetRecording(enabled bool) error {
	s := e.currentSession()
	if s == nil || s.ended.Load() {
		return ErrNotActive
	}
	if s.running.Load() {
		return ErrRunning
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	if enabled {
		maxInsns := s.recordMaxInsns
		if maxInsns <= 0 {
			maxInsns = defaultRecordMaxInsns
		}
		if _, err := s.conn.command(ctx, fmt.Sprintf("-gdb-set record full insn-number-max %d", maxInsns)); err != nil {
			return fmt.Errorf("set record limit: %w", err)
		}
		s.recordMu.Lock()
		s.recordMax = maxInsns
		s.recordLogged = 0
		s.recordMsg = ""
		s.atHistoryStart = false
		s.recordMu.Unlock()
		if _, err := s.conn.command(ctx, `-interpreter-exec console "record full"`); err != nil {
			return fmt.Errorf("start recording: %w", err)
		}
		s.recordMu.Lock()
		s.recordMode = RecordFull
		s.recordMu.Unlock()
		s.republishEdit(true)
		return nil
	}
	if _, err := s.conn.command(ctx, `-interpreter-exec console "record stop"`); err != nil {
		return fmt.Errorf("stop recording: %w", err)
	}
	s.recordMu.Lock()
	s.recordMode = RecordOff
	s.recordLogged = 0
	s.recordMsg = ""
	s.atHistoryStart = false
	s.recordMu.Unlock()
	s.republishEdit(true)
	return nil
}

func (e *GDBEngine) runReverseExec(mi string) error {
	return e.runExecWithPrep(func(s *gdbSession) (string, string, error) {
		s.recordMu.Lock()
		mode := s.recordMode
		atStart := s.atHistoryStart
		s.recordMu.Unlock()
		if mode != RecordFull {
			return "", "", fmt.Errorf("%w: recording is not active", ErrNoHistory)
		}
		if atStart {
			return "", "", fmt.Errorf("%w: already at the start of recorded history", ErrNoHistory)
		}
		s.sawNoHistoryText.Store(false)
		s.recordMu.Lock()
		s.lastExecReverse = true
		s.recordMu.Unlock()
		s.gatherMu.Lock()
		s.shadow.invalidate("shadow stack cleared by reverse execution")
		s.gatherMu.Unlock()
		return mi, "", nil
	})
}

// ReverseStepInstruction steps backward by one executed machine instruction.
func (e *GDBEngine) ReverseStepInstruction() error {
	return e.runReverseExec("-exec-step-instruction --reverse")
}

// ReverseNextInstruction steps backward over a call instruction.
func (e *GDBEngine) ReverseNextInstruction() error {
	return e.runReverseExec("-exec-next-instruction --reverse")
}

// ReverseContinue continues execution backward toward the start of recorded history.
func (e *GDBEngine) ReverseContinue() error {
	return e.runReverseExec("-exec-continue --reverse")
}
```

In `runExecWithPrep`, before calling `s.conn.command(ctx, mi)`:
- Clear `s.sawRecordUnsup.Store(false)` and `s.recordUnsupMsg.Store("")`.
- When `!strings.Contains(mi, "--reverse")`, clear `s.recordMu.Lock(); s.lastExecReverse = false; s.atHistoryStart = false; s.recordMu.Unlock()`.
- After `s.conn.command` returns an error, check `if s.sawRecordUnsup.Load() || isRecordUnsupportedMsg(err.Error())`:
  - Call `s.degradeRecordingLocked(reason)` which runs `-interpreter-exec console "record stop"` (best-effort) and sets `recordMode = RecordReadOnly` and `recordMsg = reason`.
  - Wrap `err = fmt.Errorf("%w: %s", ErrRecordUnsupported, reason)`.
  - Ensure `s.publishStop(last, true)` still runs so forward stepping is never wedged.

In `runEvents` `case '^':` (`rec.Class == "error"`), also check `if s.sawRecordUnsup.Load() || isRecordUnsupportedMsg(msg)`: call `s.degradeRecording(...)` so async `mi-async` recording failures (like FMA `vfmadd213ps`) stop `record full`, transition to `RecordReadOnly`, emit a clear `EventOutput`, and re-publish the stop.

In `snapshot()`, after reading `snap.Disasm` and resolving `currentInsn`:
- Record `snap.CurrentInsn = currentInsn` and `snap.PreviousInsn = s.lastInsnText` (updating `s.lastInsnText = currentInsn` when `!preserveDelta`).
- Check `no-history`:

```go
	sawNoHist := s.sawNoHistoryText.Swap(false)
	s.recordMu.Lock()
	wasRev := s.lastExecReverse
	prevRIP := s.lastRIP
	if wasRev && (snap.StopReason == "no-history" || sawNoHist || (snap.StopReason == "" && prevRIP != 0 && snap.RIP == prevRIP)) {
		snap.StopReason = "no-history"
		s.atHistoryStart = true
		s.recordMsg = "Reached start of recorded history"
	} else if !wasRev && snap.StopReason == "no-history" {
		s.atHistoryStart = false
	}
	mode := s.recordMode
	s.recordMu.Unlock()
```

- When `mode == RecordFull && !preserveDelta`, run `info record` and parse it (local GDB query):

```go
	if mode == RecordFull && !preserveDelta {
		if irRec, irErr := s.queryInfoRecord(ctx); irErr == nil {
			s.recordMu.Lock()
			s.recordLogged = irRec.logged
			if irRec.max > 0 {
				s.recordMax = irRec.max
			}
			atCap := irRec.atCap()
			maxVal := s.recordMax
			s.recordMu.Unlock()
			if atCap {
				msg := fmt.Sprintf("Record cap reached (%d instructions); live reverse stepping stopped — browsing read-only stop history", maxVal)
				s.degradeRecording(ctx, msg)
			}
		}
	}
	snap.Record = s.currentRecordStatus()
```

- Implement `queryInfoRecord(ctx)` capturing `~` lines emitted during `-interpreter-exec console "info record"` (via a temporary slice protected by `recordMu` inside `handleRecord` while `capturingInfoRecord` is true), and `degradeRecording(ctx, msg)` issuing `-interpreter-exec console "record stop"` and setting `recordMode = RecordReadOnly`, `recordMsg = msg`.

- [ ] **Step 6: Update `fakeDebugEngine` (`internal/app/app_test.go`) and `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`)**

Add to `fakeDebugEngine` (`internal/app/app_test.go`):

```go
func (e *fakeDebugEngine) SetRecording(enabled bool) error {
	e.record(fmt.Sprintf("record:%v", enabled))
	return e.execErr
}
func (e *fakeDebugEngine) ReverseStepInstruction() error {
	e.record("rsi")
	return e.execErr
}
func (e *fakeDebugEngine) ReverseNextInstruction() error {
	e.record("rni")
	return e.execErr
}
func (e *fakeDebugEngine) ReverseContinue() error {
	e.record("rcontinue")
	return e.execErr
}
```

Add to `stubDebugEngine` (`internal/ui/panels/shortcuts_test.go`):

```go
func (e *stubDebugEngine) SetRecording(bool) error { return nil }
func (e *stubDebugEngine) ReverseStepInstruction() error {
	e.steps.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) ReverseNextInstruction() error {
	e.nexts.Add(1)
	e.stopped()
	return nil
}
func (e *stubDebugEngine) ReverseContinue() error {
	e.continues.Add(1)
	return nil
}
```

- [ ] **Step 7: Add real GDB integration tests in `internal/debug/gdb_mi_linux_test.go`**

Append:
- `TestGDBEngineReverseStepCallRet`: assemble a GAS `_start` calling `helper` (`add rax, 40; ret`), `SetRecording(true)`, step into `helper`, step through `ret`, assert `RAX == 41`, call `ReverseStepInstruction()` twice, assert `RAX == 1` restored, call `ReverseContinue()`, assert `StopReason == "no-history"` and `Record.AtHistoryStart == true`, call `ReverseStepInstruction()` again and assert `errors.Is(err, ErrNoHistory)` (proving the GDB 18.1 reverse-becomes-forward guard).
- `TestGDBEngineRecordCapDegradesToReadOnly`: launch with `LaunchSpec{RecordMaxInsns: 6}`, enable recording, step a loop past 6 instructions, assert `Record.Mode == RecordReadOnly` and `strings.Contains(Record.Message, "Record cap reached")`.
- `TestGDBEngineRecordAVXAndUnsupported`: step `vmovq`/`vpbroadcastq`/`vpaddq` under `record full`, verify `ReverseStepInstruction()` restores `YMM1` from non-zero back to zero; then step `vfmadd213ps ymm0, ymm1, ymm2`, assert recording degrades to `RecordReadOnly` with a clear unsupported-instruction message and subsequent forward stepping still succeeds (or `t.Skip` only outside ci? No — remember `make ci` forbids skips; build an explicit `vfmadd213ps` test binary and note in test comment that GDB checks opcode decoding under `record full` before executing, or guard against `SIGILL` only if host lacks AVX/FMA).

- [ ] **Step 8: Run tests and `make ci`**

Run: `go test -race -tags novulkan -v ./internal/debug -run 'TestParseInfoRecord|TestRecordStreamMatchers|TestRecordModeString|TestGDBEngineReverse|TestGDBEngineRecord' && make ci`
Expected: PASS with zero skips.

- [ ] **Step 9: Commit**

```bash
git add internal/debug/record.go internal/debug/record_test.go internal/debug/debug.go internal/debug/gdb_mi.go internal/debug/gdb_mi_linux_test.go internal/app/app_test.go internal/ui/panels/shortcuts_test.go
git commit -m "feat(debug): GDB record full, reverse stepping, cap & no-history guards"
```

---

### Task 2: Per-Instruction "Why Flag Changed", Stop-Snapshot Ring Buffer & Read-Only History Mode

**Files:**
- Create: `internal/debug/flagexplain.go`
- Create: `internal/debug/flagexplain_test.go`
- Create: `internal/app/history.go`
- Create: `internal/app/history_test.go`
- Modify: `internal/debug/gdb_mi.go`
- Modify: `internal/app/app.go`
- Modify: `internal/app/debug_actions.go`
- Modify: `internal/app/export.go`

- [ ] **Step 1: Write failing tests in `internal/debug/flagexplain_test.go` and `internal/app/history_test.go`**

`internal/debug/flagexplain_test.go`:

```go
package debug

import (
	"strings"
	"testing"
)

func TestExplainFlagChanges(t *testing.T) {
	flags := []FlagEntry{
		{Name: "CF", Set: false, Changed: true},
		{Name: "ZF", Set: true, Changed: true},
		{Name: "OF", Set: false, Changed: true},
		{Name: "SF", Set: false, Changed: false},
	}

	reasons := ExplainFlagChanges("xor eax, eax", flags)
	if len(reasons) != 3 {
		t.Fatalf("got %d reasons, want 3 changed flags", len(reasons))
	}
	byFlag := make(map[string]FlagReason, len(reasons))
	for _, r := range reasons {
		byFlag[r.Flag] = r
	}
	if !strings.Contains(strings.ToLower(byFlag["ZF"].Reason), "zero") {
		t.Errorf("ZF reason = %q, want mention of zero", byFlag["ZF"].Reason)
	}
	if !strings.Contains(strings.ToLower(byFlag["CF"].Reason), "cleared") {
		t.Errorf("CF reason = %q, want mention of cleared", byFlag["CF"].Reason)
	}

	cmpReasons := ExplainFlagChanges("cmp rax, rbx", []FlagEntry{{Name: "ZF", Set: true, Changed: true}})
	if len(cmpReasons) != 1 || !strings.Contains(strings.ToLower(cmpReasons[0].Reason), "equal") {
		t.Errorf("cmp ZF reason = %+v, want mention of equal", cmpReasons)
	}

	if got := ExplainFlagChanges("", flags); len(got) != 0 {
		t.Errorf("empty insn returned %+v, want nil", got)
	}
}
```

`internal/app/history_test.go`:

```go
package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestStopHistoryRingBufferAndInlays(t *testing.T) {
	var h stopHistory
	for i := 1; i <= maxStopHistory+10; i++ {
		h.push(StopHistoryEntry{
			Seq:   uint64(i),
			DocID: "main.s",
			Line:  i,
			RIP:   uint64(0x401000 + i),
			RegDiffs: []RegDiff{{
				Name: "RAX", PrevValue: uint64(i - 1), Value: uint64(i),
			}},
		})
	}
	entries := h.entries()
	if len(entries) != maxStopHistory {
		t.Fatalf("len(entries) = %d, want %d", len(entries), maxStopHistory)
	}
	if entries[0].Seq != 11 {
		t.Fatalf("oldest Seq = %d, want 11 after ring wrap", entries[0].Seq)
	}

	inlays := h.inlaysForDoc("main.s")
	if got := inlays[maxStopHistory+10]; !strings.Contains(got, "RAX") {
		t.Fatalf("inlay for latest line = %q, want RAX diff", got)
	}
	if _, ok := inlays[1]; ok {
		t.Fatal("evicted entry must not appear in inlays")
	}

	text := FormatHistoryText(entries[len(entries)-2:])
	if !strings.Contains(text, fmt.Sprintf("#%d", maxStopHistory+10)) {
		t.Fatalf("FormatHistoryText missing latest seq:\n%s", text)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -tags novulkan -v ./internal/debug -run TestExplainFlagChanges && go test -tags novulkan -v ./internal/app -run TestStopHistoryRingBufferAndInlays`
Expected: FAIL with undefined `ExplainFlagChanges`, `stopHistory`, `maxStopHistory`, `FormatHistoryText`.

- [ ] **Step 3: Create `internal/debug/flagexplain.go` and call it in `gdb_mi.go` `snapshot()`**

```go
package debug

import (
	"fmt"
	"strings"
)

// ExplainFlagChanges generates concise plain-language explanations for each
// changed architectural status flag based on the instruction that just ran.
func ExplainFlagChanges(prevInsn string, flags []FlagEntry) []FlagReason {
	prevInsn = strings.TrimSpace(prevInsn)
	if prevInsn == "" || len(flags) == 0 {
		return nil
	}
	mnem, _, _ := strings.Cut(prevInsn, " ")
	mnem = strings.ToLower(strings.TrimSpace(mnem))
	var out []FlagReason
	for _, f := range flags {
		if !f.Changed {
			continue
		}
		out = append(out, FlagReason{
			Flag:    f.Name,
			Changed: true,
			Set:     f.Set,
			Insn:    prevInsn,
			Reason:  describeFlagEffect(mnem, f.Name, f.Set),
		})
	}
	return out
}

func describeFlagEffect(mnem, flag string, set bool) string {
	bit := 0
	if set {
		bit = 1
	}
	switch mnem {
	case "cmp", "cmps", "cmpsb", "cmpsw", "cmpsd", "cmpsq", "cmpq", "cmpl":
		switch flag {
		case "ZF":
			if set {
				return "operands were equal (difference is zero)"
			}
			return "operands differed (difference is non-zero)"
		case "CF":
			if set {
				return "unsigned borrow occurred (left < right)"
			}
			return "no unsigned borrow (left >= right)"
		case "SF":
			if set {
				return "signed difference is negative"
			}
			return "signed difference is non-negative"
		case "OF":
			if set {
				return "signed subtraction overflowed"
			}
			return "no signed overflow"
		}
	case "test", "and", "or", "xor", "testq", "testl", "andq", "orq", "xorq":
		switch flag {
		case "CF", "OF":
			return fmt.Sprintf("always cleared to 0 by %s", mnem)
		case "ZF":
			if set {
				return "bitwise result is zero"
			}
			return "bitwise result is non-zero"
		case "SF":
			if set {
				return "most significant bit of result is 1"
			}
			return "most significant bit of result is 0"
		}
	case "add", "adc", "addq", "addl", "inc", "incq", "incl":
		switch flag {
		case "CF":
			if mnem == "inc" || mnem == "incq" || mnem == "incl" {
				return "CF preserved by inc"
			}
			if set {
				return "unsigned addition overflow (carry out)"
			}
			return "no unsigned carry out"
		case "ZF":
			if set {
				return "sum wrapped to zero"
			}
			return "sum is non-zero"
		case "OF":
			if set {
				return "signed addition overflow"
			}
			return "no signed overflow"
		}
	case "sub", "sbb", "subq", "subl", "dec", "decq", "decl", "neg":
		switch flag {
		case "CF":
			if set {
				return "borrow required / operand non-zero"
			}
			return "no borrow"
		case "ZF":
			if set {
				return "result is zero"
			}
			return "result is non-zero"
		case "OF":
			if set {
				return "signed subtraction overflow"
			}
			return "no signed overflow"
		}
	case "shl", "sal", "shr", "sar", "rol", "ror":
		if flag == "CF" {
			return fmt.Sprintf("last shifted-out bit moved into CF=%d", bit)
		}
	case "clc", "stc":
		return fmt.Sprintf("explicitly set CF=%d by %s", bit, mnem)
	case "cld", "std":
		return fmt.Sprintf("explicitly set DF=%d by %s", bit, mnem)
	}
	return fmt.Sprintf("%s became %d after %s", flag, bit, mnem)
}
```

In `internal/debug/gdb_mi.go` inside `snapshot()`, right after `snap.Flags` is populated and `snap.PreviousInsn` is assigned:

```go
	if !preserveDelta && snap.StopReason != "entry" && snap.PreviousInsn != "" {
		snap.FlagReasons = ExplainFlagChanges(snap.PreviousInsn, snap.Flags)
	}
```

- [ ] **Step 4: Create `internal/app/history.go`**

```go
package app

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

const maxStopHistory = 256

// RegDiff captures one register transition at a historical stop.
type RegDiff struct {
	Name      string
	PrevValue uint64
	Value     uint64
}

// FlagDiff captures one RFLAGS bit transition at a historical stop.
type FlagDiff struct {
	Name string
	Set  bool
}

// StopHistoryEntry is one immutable record in the bounded stop ring buffer.
type StopHistoryEntry struct {
	Seq       uint64
	DocID     string
	File      string
	Line      int
	RIP       uint64
	Insn      string
	RegDiffs  []RegDiff
	FlagDiffs []FlagDiff
	Snapshot  debug.Snapshot
}

// Summary formats a compact single-line inlay string describing the state
// delta produced when execution reached this stop.
func (e StopHistoryEntry) Summary() string {
	var parts []string
	for _, r := range e.RegDiffs {
		if r.Name == "RIP" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=0x%x", r.Name, r.Value))
		if len(parts) >= 3 {
			break
		}
	}
	for _, f := range e.FlagDiffs {
		if len(parts) >= 4 {
			break
		}
		bit := 0
		if f.Set {
			bit = 1
		}
		parts = append(parts, fmt.Sprintf("%s=%d", f.Name, bit))
	}
	if len(parts) == 0 {
		return ""
	}
	return "← " + strings.Join(parts, " ")
}

type stopHistory struct {
	buf     []StopHistoryEntry
	nextSeq uint64
}

func (h *stopHistory) reset() {
	h.buf = nil
	h.nextSeq = 0
}

func (h *stopHistory) push(e StopHistoryEntry) {
	if e.Seq == 0 {
		h.nextSeq++
		e.Seq = h.nextSeq
	} else if e.Seq > h.nextSeq {
		h.nextSeq = e.Seq
	}
	if len(h.buf) >= maxStopHistory {
		copy(h.buf, h.buf[1:])
		h.buf[len(h.buf)-1] = e
		return
	}
	h.buf = append(h.buf, e)
}

func (h *stopHistory) entries() []StopHistoryEntry {
	out := make([]StopHistoryEntry, len(h.buf))
	for i, e := range h.buf {
		e.RegDiffs = append([]RegDiff(nil), e.RegDiffs...)
		e.FlagDiffs = append([]FlagDiff(nil), e.FlagDiffs...)
		e.Snapshot = cloneDebugSnapshot(e.Snapshot)
		out[i] = e
	}
	return out
}

func (h *stopHistory) inlaysForDoc(docID string) map[int]string {
	if docID == "" || len(h.buf) == 0 {
		return nil
	}
	out := make(map[int]string)
	for _, e := range h.buf {
		if e.DocID != docID || e.Line <= 0 {
			continue
		}
		if s := e.Summary(); s != "" {
			out[e.Line] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func makeHistoryEntry(docID string, snap debug.Snapshot) StopHistoryEntry {
	var rdiffs []RegDiff
	for _, r := range snap.Registers {
		if r.Changed {
			rdiffs = append(rdiffs, RegDiff{Name: r.Name, PrevValue: r.PrevValue, Value: r.Value})
		}
	}
	var fdiffs []FlagDiff
	for _, f := range snap.Flags {
		if f.Changed {
			fdiffs = append(fdiffs, FlagDiff{Name: f.Name, Set: f.Set})
		}
	}
	return StopHistoryEntry{
		DocID:     docID,
		File:      snap.File,
		Line:      snap.Line,
		RIP:       snap.RIP,
		Insn:      snap.CurrentInsn,
		RegDiffs:  rdiffs,
		FlagDiffs: fdiffs,
		Snapshot:  cloneDebugSnapshot(snap),
	}
}

// ToggleRecording toggles GDB `record full` execution logging on the paused target.
func (c *Controller) ToggleRecording() {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		c.AppendLog("[record] toggle recording requires a paused debug session")
		return
	}
	enable := c.debugSnap.Record.Mode != debug.RecordFull
	dbg := c.dbg
	c.mu.Unlock()
	c.wg.Go(func() {
		if err := dbg.SetRecording(enable); err != nil {
			c.AppendLog("[record] " + err.Error())
		}
	})
}

// ReverseStepDebug issues a reverse execution step ("rsi", "rni", "rcontinue").
// When live recording is in RecordReadOnly mode, "rsi" degrades cleanly to
// read-only stop-snapshot browsing via HistoryStepBack.
func (c *Controller) ReverseStepDebug(action string) {
	c.mu.Lock()
	if c.closed || c.debugState != DebugStopped || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	if c.debugSnap.Record.Mode != debug.RecordFull {
		readOnly := c.debugSnap.Record.Mode == debug.RecordReadOnly
		msg := c.debugSnap.Record.Message
		c.mu.Unlock()
		if readOnly && action == "rsi" {
			c.HistoryStepBack()
			if msg != "" {
				c.AppendLog("[record] " + msg)
			}
			return
		}
		c.AppendLog("[record] enable recording (Rec) before stepping backward")
		return
	}
	var call func(debug.Engine) error
	switch action {
	case "rsi":
		call = debug.Engine.ReverseStepInstruction
	case "rni":
		call = debug.Engine.ReverseNextInstruction
	case "rcontinue":
		call = debug.Engine.ReverseContinue
	default:
		c.mu.Unlock()
		return
	}
	c.historyCursor = -1
	c.debugState = DebugRunning
	dbg := c.dbg
	gen := c.debugGen
	c.mu.Unlock()

	c.wg.Go(func() {
		err := call(dbg)
		if err == nil {
			return
		}
		c.mu.Lock()
		if !c.closed && c.debugGen == gen && c.debugState == DebugRunning {
			c.debugState = DebugStopped
		}
		c.mu.Unlock()
		c.AppendLog("[record] " + err.Error())
	})
	c.notify()
}

// HistoryStepBack moves the read-only history cursor one stop earlier.
func (c *Controller) HistoryStepBack() {
	c.mu.Lock()
	n := len(c.history.buf)
	if n == 0 {
		c.mu.Unlock()
		return
	}
	switch {
	case c.historyCursor < 0:
		c.historyCursor = n - 1
	case c.historyCursor > 0:
		c.historyCursor--
	}
	c.mu.Unlock()
	c.notify()
}

// HistoryStepForward moves the read-only history cursor one stop newer, or
// returns to the live snapshot past the end.
func (c *Controller) HistoryStepForward() {
	c.mu.Lock()
	n := len(c.history.buf)
	if c.historyCursor < 0 {
		c.mu.Unlock()
		return
	}
	if c.historyCursor+1 >= n {
		c.historyCursor = -1
	} else {
		c.historyCursor++
	}
	c.mu.Unlock()
	c.notify()
}

// HistorySelect jumps the read-only history view to entry index idx.
func (c *Controller) HistorySelect(idx int) {
	c.mu.Lock()
	if idx >= 0 && idx < len(c.history.buf) {
		c.historyCursor = idx
	}
	c.mu.Unlock()
	c.notify()
}

// HistoryReturnToLive exits read-only history inspection and restores the live stop state.
func (c *Controller) HistoryReturnToLive() {
	c.mu.Lock()
	c.historyCursor = -1
	c.mu.Unlock()
	c.notify()
}

// ToggleHistoryInlays shows or hides end-of-line history delta inlays in the editor.
func (c *Controller) ToggleHistoryInlays() {
	c.mu.Lock()
	c.showInlays = !c.showInlays
	c.mu.Unlock()
	c.notify()
}
```

- [ ] **Step 5: Wire history into `internal/app/app.go`, `internal/app/debug_actions.go`, and `internal/app/export.go`**

In `internal/app/app.go`:
- Add to `StateSnapshot`:
  ```go
	RecordStatus   debug.RecordStatus
	History        []StopHistoryEntry
	HistoryCursor  int            // -1 = live state
	HistoryInlays  map[int]string // 1-based line -> inlay summary for active tab
	ShowInlays     bool
  ```
- Add to `Controller`:
  ```go
	history       stopHistory
	historyCursor int
	showInlays    bool
  ```
- In `NewController`, initialize `historyCursor: -1` and `showInlays: true`.
- In `Snapshot()`, project the historical `debug.Snapshot` and `activeLine` when `c.historyCursor >= 0 && c.historyCursor < len(c.history.buf)`, populate `RecordStatus`, `History`, `HistoryCursor`, `ShowInlays`, and `HistoryInlays` (when `c.showInlays` is true).

In `internal/app/debug_actions.go`:
- On `debug.EventStopped` when `snap.StopReason != "refresh"`:
  - `c.history.push(makeHistoryEntry(docID, snap))`
  - `c.historyCursor = -1`
- On `endDebugLocked`: `c.history.reset(); c.historyCursor = -1`.

In `internal/app/export.go`, add `FormatHistoryText`:

```go
// FormatHistoryText renders recorded stop-history entries as plain text.
func FormatHistoryText(entries []StopHistoryEntry) string {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "#%d 0x%016X", e.Seq, e.RIP)
		if e.Line > 0 {
			fmt.Fprintf(&b, " (line %d)", e.Line)
		}
		if e.Insn != "" {
			fmt.Fprintf(&b, "  %s", e.Insn)
		}
		if s := e.Summary(); s != "" {
			fmt.Fprintf(&b, "  %s", s)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
```

- [ ] **Step 6: Run tests and `make ci`**

Run: `go test -race -tags novulkan -v ./internal/debug -run TestExplainFlagChanges && go test -race -tags novulkan -v ./internal/app -run TestStopHistoryRingBufferAndInlays && make ci`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/debug/flagexplain.go internal/debug/flagexplain_test.go internal/debug/gdb_mi.go internal/app/history.go internal/app/history_test.go internal/app/app.go internal/app/debug_actions.go internal/app/export.go
git commit -m "feat(debug,app): flag-change explainer, stop-history ring buffer & read-only mode"
```

---

### Task 3: Executed-Line Coverage Tracker, Non-Color Coverage Gutter & End-of-Line History Inlays

**Files:**
- Create: `internal/app/coverage.go`
- Create: `internal/app/coverage_test.go`
- Create: `internal/ui/panels/coverage_gutter.go`
- Create: `internal/ui/panels/inlays.go`
- Create: `internal/ui/panels/coverage_inlays_test.go`
- Modify: `internal/app/app.go`
- Modify: `internal/app/debug_actions.go`
- Modify: `internal/ui/panels/editor.go`
- Modify: `internal/ui/panels/shell.go`

- [ ] **Step 1: Write failing tests in `internal/app/coverage_test.go` and `internal/ui/panels/coverage_inlays_test.go`**

`internal/app/coverage_test.go`:

```go
package app

import "testing"

func TestCoverageTracker(t *testing.T) {
	var cov coverageTracker
	cov.mark("main.s", 5)
	cov.mark("main.s", 7)
	cov.mark("main.s", 5)
	cov.mark("lib.inc", 3)
	cov.mark("", 1)
	cov.mark("main.s", 0)

	if cov.count("main.s") != 2 {
		t.Fatalf("count(main.s) = %d, want 2", cov.count("main.s"))
	}
	if !cov.lines("main.s")[5] || !cov.lines("main.s")[7] {
		t.Fatalf("unexpected lines(main.s): %v", cov.lines("main.s"))
	}
	cov.clear()
	if cov.count("main.s") != 0 || cov.count("lib.inc") != 0 {
		t.Fatal("clear() did not remove all coverage marks")
	}
}
```

`internal/ui/panels/coverage_inlays_test.go`:

```go
package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/theme"
)

func TestCoverageGutterAndHistoryInlays(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.covGutter.SetLines(map[int]bool{1: true, 2: true})
	if hi := s.covGutter.HandleHover(0); hi == nil {
		t.Fatal("expected hover info on covered line 0 (1-based line 1)")
	}
	if hi := s.covGutter.HandleHover(10); hi != nil {
		t.Fatalf("unexpected hover info on uncovered line: %+v", hi)
	}
	for _, id := range config.BuiltinThemeIDs() {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		ts.frame()
		if len(s.covGutter.visible) == 0 {
			t.Errorf("theme %s: CoverageGutter did not cache visible paragraphs", id)
		}
		_ = theme.Resolve
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -tags novulkan -v ./internal/app -run TestCoverageTracker && go test -tags novulkan -v ./internal/ui/panels -run TestCoverageGutterAndHistoryInlays`
Expected: FAIL with undefined `coverageTracker`, `covGutter`.

- [ ] **Step 3: Create `internal/app/coverage.go` and integrate into `app.go` and `debug_actions.go`**

```go
package app

import "maps"

type coverageTracker struct {
	byDoc map[string]map[int]bool
}

func (t *coverageTracker) mark(docID string, line1 int) {
	if docID == "" || line1 < 1 {
		return
	}
	if t.byDoc == nil {
		t.byDoc = make(map[string]map[int]bool)
	}
	set := t.byDoc[docID]
	if set == nil {
		set = make(map[int]bool)
		t.byDoc[docID] = set
	}
	set[line1] = true
}

func (t *coverageTracker) lines(docID string) map[int]bool {
	if t.byDoc == nil {
		return nil
	}
	return maps.Clone(t.byDoc[docID])
}

func (t *coverageTracker) count(docID string) int {
	if t.byDoc == nil {
		return 0
	}
	return len(t.byDoc[docID])
}

func (t *coverageTracker) clear() {
	clear(t.byDoc)
}

// ClearCoverage removes all recorded executed-line coverage markers.
func (c *Controller) ClearCoverage() {
	c.mu.Lock()
	c.coverage.clear()
	c.mu.Unlock()
	c.notify()
}
```

In `internal/app/app.go`:
- Add `CoverageLines map[int]bool` and `CoverageCount int` to `StateSnapshot`.
- Add `coverage coverageTracker` to `Controller`.
- Populate `CoverageLines: c.coverage.lines(activeID)` and `CoverageCount: c.coverage.count(activeID)` in `Snapshot()`.

In `internal/app/debug_actions.go`:
- On `debug.EventStopped` when `mapped && snap.Line > 0 && snap.StopReason != "refresh"`: `c.coverage.mark(docID, snap.Line)`.

- [ ] **Step 4: Create `internal/ui/panels/coverage_gutter.go` and `internal/ui/panels/inlays.go`**

`internal/ui/panels/coverage_gutter.go`:

```go
package panels

import (
	"fmt"
	"image"

	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
)

// CoverageGutter renders non-color checkmark ticks (✓) for lines executed during
// debugging and caches the visible paragraph geometry for EOL history inlays.
type CoverageGutter struct {
	th       *uitheme.ResolvedTheme
	lines    map[int]bool // 1-based executed lines
	visible  []gutter.Paragraph
	viewport image.Rectangle
}

var _ gutter.InteractiveGutter = (*CoverageGutter)(nil)

// NewCoverageGutter constructs a CoverageGutter styled from th.
func NewCoverageGutter(th *uitheme.ResolvedTheme) *CoverageGutter {
	return &CoverageGutter{th: th}
}

// SetTheme updates the resolved theme used to paint coverage ticks.
func (g *CoverageGutter) SetTheme(th *uitheme.ResolvedTheme) { g.th = th }

// SetLines replaces the 1-based executed line set for the displayed document.
func (g *CoverageGutter) SetLines(lines map[int]bool) { g.lines = lines }

// ID returns the unique gvcode gutter provider identifier.
func (g *CoverageGutter) ID() string { return "asm-coverage" }

// Priority places coverage ticks immediately next to the editor text (right of line numbers).
func (g *CoverageGutter) Priority() int { return 150 }

// Width reserves space for the ✓ coverage tick.
func (g *CoverageGutter) Width(_ layout.Context, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(12)
}

// HandleClick returns false because coverage ticks are informational.
func (g *CoverageGutter) HandleClick(_ int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	return false
}

// HandleHover reports whether the hovered 0-based editor line has executed.
func (g *CoverageGutter) HandleHover(line int) *gutter.HoverInfo {
	if line < 0 || !g.lines[line+1] {
		return nil
	}
	return &gutter.HoverInfo{Text: fmt.Sprintf("Executed line %d", line+1)}
}

// Layout caches visible paragraphs and draws a vector checkmark for executed lines.
func (g *CoverageGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	g.visible = append(g.visible[:0], ctx.Paragraphs...)
	g.viewport = ctx.Viewport

	w := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if g.th == nil || len(g.lines) == 0 {
		return layout.Dimensions{Size: image.Pt(w, h)}
	}
	cx := float32(w) * 0.5
	s := float32(gtx.Dp(unit.Dp(3.2)))
	strokeW := max(float32(gtx.Dp(unit.Dp(1.4))), 1.4)
	col := g.th.Palette.Success

	for _, para := range ctx.Paragraphs {
		if !g.lines[para.Index+1] {
			continue
		}
		ascent := float32(para.Ascent.Round())
		descent := float32(para.Descent.Round())
		baselineY := float32(para.StartY - ctx.Viewport.Min.Y)
		cy := baselineY - (ascent-descent)*0.45

		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(cx-s, cy))
		path.LineTo(f32.Pt(cx-s*0.2, cy+s*0.85))
		path.LineTo(f32.Pt(cx+s, cy-s*0.75))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: strokeW}.Op())
	}
	return layout.Dimensions{Size: image.Pt(w, h)}
}
```

`internal/ui/panels/inlays.go`:

```go
package panels

import (
	"image"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// paintHistoryInlays draws end-of-line register/flag delta annotations directly
// over visible editor paragraphs using gvcode's exported TextView.RuneCoords,
// avoiding any fork of gvcode v0.8.2 (docs/tech-debt.md).
func (s *Shell) paintHistoryInlays(gtx layout.Context, snap app.StateSnapshot, editorSize image.Point) {
	if !snap.ShowInlays || len(snap.HistoryInlays) == 0 || s.covGutter == nil || len(s.covGutter.visible) == 0 {
		return
	}
	gutterW := s.editor.GutterWidth()
	if editorSize.X <= gutterW || editorSize.Y <= 0 {
		return
	}
	tv := s.editor.TextView()
	if tv == nil {
		return
	}
	clipStack := clip.Rect(image.Rect(gutterW, 0, editorSize.X, editorSize.Y)).Push(gtx.Ops)
	defer clipStack.Pop()

	gap := gtx.Dp(unit.Dp(16))
	p := s.th.Palette
	fullText := s.editor.Text()
	runes := []rune(fullText)

	for _, para := range s.covGutter.visible {
		line1 := para.Index + 1
		text, ok := snap.HistoryInlays[line1]
		if !ok || text == "" {
			continue
		}
		endRune := para.RuneOff + para.Runes
		if endRune > len(runes) {
			endRune = len(runes)
		}
		for endRune > para.RuneOff && (runes[endRune-1] == '\n' || runes[endRune-1] == '\r') {
			endRune--
		}
		pt := tv.RuneCoords(endRune)
		x := int(pt.X) + gutterW + gap
		y := para.StartY - s.covGutter.viewport.Min.Y - para.Ascent.Ceil()
		if x >= editorSize.X || y < -para.Ascent.Ceil() || y > editorSize.Y {
			continue
		}
		availW := editorSize.X - x - gtx.Dp(unit.Dp(4))
		if availW <= gtx.Dp(unit.Dp(20)) {
			continue
		}
		col := p.TextMuted
		if line1 == snap.ActiveLine {
			col = p.RegChanged
		}
		lblGtx := gtx
		lblGtx.Constraints = layout.Constraints{Max: image.Pt(availW, editorSize.Y-max(0, y))}
		l := s.th.Label(config.SectionEditor, font.Normal, strings.TrimSpace(text))
		l.Color = col
		l.MaxLines = 1
		stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		l.Layout(lblGtx)
		stack.Pop()
	}
}
```

- [ ] **Step 5: Wire `CoverageGutter`, `paintHistoryInlays`, and Editor Info Bar `Clear Cov` / `Inlays` buttons**

- In `internal/ui/panels/shell.go`: add `covGutter *CoverageGutter`, `btnClearCov widget.Clickable`, `btnToggleInlays widget.Clickable` to `Shell`. Construct `covGutter := NewCoverageGutter(th)` and register `gvcode.WithGutter(covGutter)` in `NewShell`. Update `covGutter.SetTheme(s.th)` in `syncTheme` and `covGutter.SetLines(snap.CoverageLines)` in `Layout`.
- In `internal/ui/panels/editor.go`: call `s.paintHistoryInlays(gtx, snap, dims.Size)` right after `s.paintSteadyCaret(gtx)`. In `layoutEditorInfoBar`, add `Inlays` toggle button (`btnToggleInlays`, active when `snap.ShowInlays`) and `Clear Cov` button (`btnClearCov`, shown when `snap.CoverageCount > 0`).

- [ ] **Step 6: Run tests and `make ci`**

Run: `go test -race -tags novulkan -v ./internal/app -run TestCoverageTracker && go test -race -tags novulkan -v ./internal/ui/panels -run TestCoverageGutterAndHistoryInlays && make ci`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/app/coverage.go internal/app/coverage_test.go internal/app/app.go internal/app/debug_actions.go internal/ui/panels/coverage_gutter.go internal/ui/panels/inlays.go internal/ui/panels/coverage_inlays_test.go internal/ui/panels/editor.go internal/ui/panels/shell.go
git commit -m "feat(app,ui): executed-line coverage gutter & EOL history inlays"
```

---

### Task 4: Telescoping Stack & `vmmap`

**Files:**
- Create: `internal/debug/vmmap.go`
- Create: `internal/debug/vmmap_test.go`
- Create: `internal/ui/panels/vmmap.go`
- Create: `internal/ui/panels/vmmap_test.go`
- Modify: `internal/debug/gdb_mi.go`
- Modify: `internal/debug/gdb_mi_linux_test.go`
- Modify: `internal/app/export.go`
- Modify: `internal/ui/panels/inspector.go`
- Modify: `internal/ui/panels/shell.go`

- [ ] **Step 1: Write failing tests in `internal/debug/vmmap_test.go` and `internal/ui/panels/vmmap_test.go`**

`internal/debug/vmmap_test.go`:

```go
package debug

import (
	"encoding/binary"
	"testing"
)

func TestTelescopePointerAndClassify(t *testing.T) {
	maps := []ProcMap{
		{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
		{Start: 0x402000, End: 0x403000, Perms: "r--p", Path: "/prog"},
		{Start: 0x403000, End: 0x404000, Perms: "rw-p", Path: "/prog"},
		{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
	}

	if got := ClassifyPointer(0x401010, maps); got != "code" {
		t.Errorf("code ptr class = %q, want code", got)
	}
	if got := ClassifyPointer(0x402010, maps); got != "rodata" {
		t.Errorf("rodata ptr class = %q, want rodata", got)
	}
	if got := ClassifyPointer(0x403010, maps); got != "data" {
		t.Errorf("data ptr class = %q, want data", got)
	}
	if got := ClassifyPointer(0x7fffffffe000, maps); got != "stack" {
		t.Errorf("stack ptr class = %q, want stack", got)
	}
	if got := ClassifyPointer(0x1234, maps); got != "" {
		t.Errorf("unmapped ptr class = %q, want empty", got)
	}

	mem := map[uint64][]byte{
		0x403000: makeQword(0x402000),
		0x402000: []byte("hello world\x00\x00\x00\x00\x00"),
		0x403010: makeQword(0x403018),
		0x403018: makeQword(0x403010), // cycle
	}
	read := func(addr uint64, n int) ([]byte, bool) {
		b, ok := mem[addr]
		return b, ok
	}
	resolve := func(addr uint64) string {
		if addr == 0x402000 {
			return "greeting"
		}
		return ""
	}
	class, chain := TelescopePointer(0x403000, maps, read, resolve)
	if class != "data" {
		t.Fatalf("class = %q, want data", class)
	}
	if len(chain) < 2 || chain[1].Symbol != "greeting" || chain[1].ASCII != "hello world" {
		t.Fatalf("unexpected chain: %+v", chain)
	}

	_, cyc := TelescopePointer(0x403010, maps, read, resolve)
	if len(cyc) > 2 {
		t.Fatalf("cyclic chain did not terminate within maxDepth=2: %+v", cyc)
	}
}

func makeQword(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}
```

`internal/ui/panels/vmmap_test.go`:

```go
package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestVMMapFormattingAndTab(t *testing.T) {
	maps := []debug.ProcMap{
		{Start: 0x401000, End: 0x402000, Perms: "r-xp", Path: "/prog"},
		{Start: 0x7ffffffde000, End: 0x7ffffffff000, Perms: "rw-p", Path: "[stack]"},
	}
	out := app.FormatVMMapText(maps)
	if out == "" {
		t.Fatal("FormatVMMapText returned empty output")
	}
	ts := newTestShell(t, nil)
	ts.shell.activeInspectorTab = inspectorTabVMMap
	ts.frame()
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -tags novulkan -v ./internal/debug -run TestTelescopePointerAndClassify && go test -tags novulkan -v ./internal/ui/panels -run TestVMMapFormattingAndTab`
Expected: FAIL with undefined `ClassifyPointer`, `TelescopePointer`, `FormatVMMapText`, `inspectorTabVMMap`.

- [ ] **Step 3: Create `internal/debug/vmmap.go`**

```go
package debug

import (
	"encoding/binary"
	"strings"
)

const (
	telescopeMaxDepth  = 2
	telescopeMinASCII  = 3
	telescopeMaxASCII  = 32
	telescopeReadBytes = 32
)

// ClassifyPointer maps addr against /proc/<pid>/maps permissions and paths.
func ClassifyPointer(addr uint64, maps []ProcMap) string {
	m, ok := findMapping(maps, addr)
	if !ok {
		return ""
	}
	switch m.Path {
	case "[stack]":
		return "stack"
	case "[heap]":
		return "heap"
	case "[vdso]", "[vvar]", "[vsyscall]":
		return "vdso"
	}
	hasR := strings.ContainsRune(m.Perms, 'r')
	hasW := strings.ContainsRune(m.Perms, 'w')
	hasX := strings.ContainsRune(m.Perms, 'x')
	switch {
	case hasX:
		return "code"
	case hasR && hasW:
		return "data"
	case hasR && !hasW:
		return "rodata"
	default:
		return "mapped"
	}
}

// ExtractASCIIPreview returns a printable ASCII string prefix from data if it
// contains at least 3 consecutive printable bytes (capped at 32 bytes).
func ExtractASCIIPreview(data []byte) string {
	n := min(len(data), telescopeMaxASCII)
	var b strings.Builder
	for i := range n {
		c := data[i]
		if c == 0 {
			break
		}
		if c < 0x20 || c > 0x7e {
			return ""
		}
		b.WriteByte(c)
	}
	if b.Len() < telescopeMinASCII {
		return ""
	}
	return b.String()
}

// TelescopePointer classifies addr against maps and dereferences readable
// non-code pointers up to 2 hops with cycle detection.
func TelescopePointer(
	addr uint64,
	maps []ProcMap,
	read func(addr uint64, n int) ([]byte, bool),
	resolve func(addr uint64) string,
) (string, []TelescopeHop) {
	class := ClassifyPointer(addr, maps)
	if class == "" || class == "code" || read == nil {
		return class, nil
	}
	visited := map[uint64]bool{addr: true}
	var chain []TelescopeHop
	cur := addr
	for range telescopeMaxDepth {
		data, ok := read(cur, telescopeReadBytes)
		if !ok || len(data) < 8 {
			break
		}
		if s := ExtractASCIIPreview(data); s != "" {
			if len(chain) == 0 {
				chain = append(chain, TelescopeHop{
					Address: cur,
					Class:   ClassifyPointer(cur, maps),
					Symbol:  resolve(cur),
					ASCII:   s,
				})
			} else {
				chain[len(chain)-1].ASCII = s
			}
			break
		}
		next := binary.LittleEndian.Uint64(data[:8])
		nextClass := ClassifyPointer(next, maps)
		if nextClass == "" || visited[next] {
			break
		}
		visited[next] = true
		hop := TelescopeHop{
			Address: next,
			Class:   nextClass,
			Symbol:  resolve(next),
		}
		if nextClass != "code" {
			if target, ok := read(next, telescopeReadBytes); ok {
				hop.ASCII = ExtractASCIIPreview(target)
			}
		}
		chain = append(chain, hop)
		if nextClass == "code" || hop.ASCII != "" {
			break
		}
		cur = next
	}
	return class, chain
}
```

- [ ] **Step 4: Extract `ensureInferiorPID` and populate `VMMap` + telescoping `Stack` in `internal/debug/gdb_mi.go`**

Extract from the existing fatal-signal block in `snapshot()`:

```go
func (s *gdbSession) ensureInferiorPID(ctx context.Context) int {
	if pid := int(s.inferiorPID.Load()); pid > 0 {
		return pid
	}
	if tgRec, tgErr := s.conn.command(ctx, "-list-thread-groups"); tgErr == nil {
		if pStr := extractField(tgRec.Line, "pid"); pStr != "" {
			if p, pErr := strconv.ParseInt(pStr, 10, 64); pErr == nil && p > 0 {
				s.inferiorPID.Store(p)
				return int(p)
			}
		}
	}
	return 0
}
```

In `snapshot()`:
- Call `pid := s.ensureInferiorPID(ctx)` and `maps, _ := readProcMaps(pid)`. Set `snap.VMMap = maps`.
- Reuse `maps` in `ExplainCrash` when `isFatalSignal(snap.Signal)`.
- Populate `StackSlot.Class` and `StackSlot.Chain` using a per-stop memo map `memo := make(map[uint64][]byte)` wrapping `s.readMemory(ctx, fmt.Sprintf("0x%x", addr), n)`.

- [ ] **Step 5: Update `internal/app/export.go` (`FormatStackText` + `FormatVMMapText`)**

Keep `FormatStackText` output identical when `slot.Class == "" && len(slot.Chain) == 0`; append ` [class]` and ` → 0x...` hops when present. Add:

```go
// FormatVMMapText renders /proc/<pid>/maps entries as aligned plain text.
func FormatVMMapText(maps []debug.ProcMap) string {
	var b strings.Builder
	for _, m := range maps {
		path := m.Path
		if path == "" {
			path = "[anonymous]"
		}
		fmt.Fprintf(&b, "0x%016X-0x%016X  %-4s  %s\n", m.Start, m.End, m.Perms, path)
	}
	return b.String()
}
```

- [ ] **Step 6: Create `internal/ui/panels/vmmap.go` and update `inspector.go` / `shell.go`**

`internal/ui/panels/vmmap.go`:

```go
package panels

import (
	"fmt"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func (s *Shell) layoutVMMap(gtx layout.Context, maps []debug.ProcMap, zebra bool) layout.Dimensions {
	p := s.th.Palette
	if len(maps) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionMemory, font.Normal, "Start Debug to inspect virtual memory mappings.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	return material.List(s.th.Material, &s.vmmapList).Layout(gtx, len(maps), func(gtx layout.Context, i int) layout.Dimensions {
		m := maps[i]
		bg := p.PanelBg
		if zebra && i%2 == 1 {
			bg = p.HeaderBg
		}
		path := m.Path
		if path == "" {
			path = "[anonymous]"
		}
		class := debug.ClassifyPointer(m.Start, maps)
		if class == "" {
			class = "mapped"
		}
		classCol := p.TextMuted
		switch class {
		case "code":
			classCol = p.Accent
		case "stack":
			classCol = p.Warning
		case "heap":
			classCol = p.Success
		case "data":
			classCol = p.Directive
		case "rodata":
			classCol = p.String
		}
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Bold, fmt.Sprintf("[%-6s] ", class))
							l.Color = classCol
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Normal, fmt.Sprintf("0x%x-0x%x  %s  ", m.Start, m.End, m.Perms))
							l.Color = p.LineNum
							return l.Layout(gtx)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionMemory, font.Normal, path)
							l.Color = p.Text
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
					)
				})
			},
		)
	})
}
```

In `internal/ui/panels/inspector.go`:
- Add `inspectorTabHistory` and `inspectorTabVMMap` to `inspectorTab`.
- Add `VMMap` tab button in `layoutInspectorTabBar` and case in `layoutInspectorPane`.
- Update `layoutStack` to display `[slot.Class]` and telescoping `→` hops (`hop.Symbol` or `0x...` + `"ascii"` preview).

In `internal/ui/panels/shell.go`: add `vmmapList widget.List` and `btnTabVMMap widget.Clickable` (plus `historyList`/`btnTabHistory` in Task 5 or here together).

- [ ] **Step 7: Add real GDB integration test `TestGDBEngineTelescopeStackAndVMMap` in `internal/debug/gdb_mi_linux_test.go`**

Push the address of a `.data` pointer holding the address of a `.rodata` `"hello"` string onto the stack, step once, assert `len(snap.VMMap) > 0` contains `[stack]` and the binary path, and assert the top `StackSlot` has `Class == "data"` and a telescoping `Chain` hop containing `"hello"`.

- [ ] **Step 8: Run tests and `make ci`**

Run: `go test -race -tags novulkan -v ./internal/debug -run 'TestTelescopePointerAndClassify|TestGDBEngineTelescopeStackAndVMMap' && go test -race -tags novulkan -v ./internal/ui/panels -run TestVMMapFormattingAndTab && make ci`
Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add internal/debug/vmmap.go internal/debug/vmmap_test.go internal/debug/gdb_mi.go internal/debug/gdb_mi_linux_test.go internal/app/export.go internal/ui/panels/vmmap.go internal/ui/panels/vmmap_test.go internal/ui/panels/inspector.go internal/ui/panels/shell.go
git commit -m "feat(debug,app,ui): telescoping stack pointers and vmmap tab"
```

---

### Task 5: Register-Pointer Memory Coloring, History Tab, Banners, Reverse Toolbar & Command Table Parity

**Files:**
- Create: `internal/ui/panels/history.go`
- Create: `internal/ui/panels/history_test.go`
- Create: `internal/ui/panels/memory_color_test.go`
- Modify: `internal/app/commands.go`
- Modify: `internal/ui/panels/memory.go`
- Modify: `internal/ui/panels/toolbar.go`
- Modify: `internal/ui/panels/inspector.go`
- Modify: `internal/ui/panels/shell.go`
- Modify: `docs/shortcuts.md`

- [ ] **Step 1: Write failing tests in `internal/ui/panels/memory_color_test.go` and `internal/ui/panels/history_test.go`**

`internal/ui/panels/memory_color_test.go`:

```go
package panels

import (
	"slices"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestMatchRegPointers(t *testing.T) {
	snap := debug.Snapshot{
		RSP: 0x7fff0000,
		RBP: 0x7fff0010,
		Registers: []debug.RegisterEntry{
			{Name: "RSI", Value: 0x7fff0000}, // aliases RSP
			{Name: "RDI", Value: 0x7fff0024},
		},
	}
	hits := matchRegPointers(0x7fff0000, 8, snap)
	if !slices.Equal(hits, []string{"RSP", "RSI"}) {
		t.Fatalf("hits at 0x7fff0000 = %v, want [RSP RSI]", hits)
	}
	hitsRDI := matchRegPointers(0x7fff0020, 8, snap)
	if !slices.Equal(hitsRDI, []string{"RDI"}) {
		t.Fatalf("hits at 0x7fff0020 = %v, want [RDI]", hitsRDI)
	}
	if empty := matchRegPointers(0x7fff0100, 8, snap); len(empty) != 0 {
		t.Fatalf("unexpected hits: %v", empty)
	}
}
```

`internal/ui/panels/history_test.go`:

```go
package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
)

func TestHistoryTabAndReverseCommands(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.activeInspectorTab = inspectorTabHistory
	ts.frame()
	if ts.shell.activeInspectorTab != inspectorTabHistory {
		t.Fatal("History tab did not stay active")
	}
	for _, id := range []app.CommandID{
		app.CmdToggleRecord, app.CmdReverseStepInto, app.CmdReverseStepOver,
		app.CmdReverseContinue, app.CmdHistoryBack, app.CmdHistoryForward,
		app.CmdHistoryLive, app.CmdToggleInlays, app.CmdClearCoverage,
		app.CmdFocusHistory, app.CmdFocusVMMap,
	} {
		ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), id, ts.ctrl.Snapshot())
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test -tags novulkan -v ./internal/ui/panels -run 'TestMatchRegPointers|TestHistoryTabAndReverseCommands'`
Expected: FAIL with undefined `matchRegPointers`, `inspectorTabHistory`, and new `CommandID`s.

- [ ] **Step 3: Add 11 commands to `internal/app/commands.go` and matching rows to `docs/shortcuts.md`**

Add to `internal/app/commands.go`:

```go
	CmdToggleRecord    CommandID = "debug.toggleRecord"
	CmdReverseStepInto CommandID = "debug.reverseStepInto"
	CmdReverseStepOver CommandID = "debug.reverseStepOver"
	CmdReverseContinue CommandID = "debug.reverseContinue"
	CmdHistoryBack     CommandID = "debug.historyBack"
	CmdHistoryForward  CommandID = "debug.historyForward"
	CmdHistoryLive     CommandID = "debug.historyLive"
	CmdToggleInlays    CommandID = "view.toggleHistoryInlays"
	CmdClearCoverage   CommandID = "debug.clearCoverage"
	CmdFocusHistory    CommandID = "focus.history"
	CmdFocusVMMap      CommandID = "focus.vmmap"
```

And table entries:

```go
	{CmdToggleRecord, "Toggle Execution Recording (record full)", ""},
	{CmdReverseStepInto, "Reverse Step Into (rsi)", "Alt+F11"},
	{CmdReverseStepOver, "Reverse Step Over (rni)", "Alt+F10"},
	{CmdReverseContinue, "Reverse Continue", "Alt+F5"},
	{CmdHistoryBack, "Inspect Previous Stop Snapshot", ""},
	{CmdHistoryForward, "Inspect Next Stop Snapshot", ""},
	{CmdHistoryLive, "Return to Live Debug State", ""},
	{CmdToggleInlays, "Toggle History Inlays", ""},
	{CmdClearCoverage, "Clear Executed-Line Coverage", ""},
	{CmdFocusHistory, "Focus History", ""},
	{CmdFocusVMMap, "Focus Memory Map (vmmap)", ""},
```

Add matching rows to `docs/shortcuts.md` (same key in VS Code and JetBrains columns since `jetbrainsKeys` does not override `Alt+F5`/`Alt+F10`/`Alt+F11`).

- [ ] **Step 4: Add register-pointer coloring to `internal/ui/panels/memory.go`**

Add helper:

```go
func matchRegPointers(start uint64, length int, snap debug.Snapshot) []string {
	end := start + uint64(length)
	var hits []string
	check := func(name string, val uint64) {
		if val != 0 && val >= start && val < end {
			hits = append(hits, name)
		}
	}
	check("RSP", snap.RSP)
	check("RBP", snap.RBP)
	for _, r := range snap.Registers {
		if r.Name == "RSI" || r.Name == "RDI" {
			check(r.Name, r.Value)
		}
	}
	return hits
}
```

In `layoutMemory`:
- Add a clickable `RDI` / `RSI` legend row alongside `RSP` / `RBP` / `RIP` buttons using colors `RSP`→`p.Accent`, `RBP`→`p.Warning`, `RSI`→`p.Success`, `RDI`→`p.Directive`.
- Render each byte group individually so groups matched by `matchRegPointers(mem.Address+uint64(i), gEnd-i, snap.Debug)` get bold weight, the matching register color, and a subtle `p.SelectionBg` fill.
- Append explicit non-color row tags (e.g. ` [RSP,RSI]`) for every row with matching registers.

- [ ] **Step 5: Create `internal/ui/panels/history.go`, update `toolbar.go`, `inspector.go`, and `shell.go`**

`internal/ui/panels/history.go`: renders the bounded stop-snapshot list with clickable rows calling `s.ctrl.HistorySelect(i)`, a `◀` / `▶` / `Live` header bar, and the recording status message (`snap.RecordStatus.Message`) when in `RecordReadOnly` mode.

In `internal/ui/panels/inspector.go`:
- Add `layoutHistoryBanner` (shown when `snap.HistoryCursor >= 0`) with a `HISTORY` pill, `#seq`, and `Live` button.
- Add `layoutFlagReasonsBanner` (shown when `len(dbg.FlagReasons) > 0`) listing each changed flag's plain-language explanation from `dbg.FlagReasons`.
- Add `History` and `VMMap` tabs to `layoutInspectorTabBar` and `layoutInspectorPane`.

In `internal/ui/panels/toolbar.go`:
- When `snap.DebugState == app.DebugStopped`, add `Rec` toggle (`btnRecord`, active when `snap.RecordStatus.Mode == debug.RecordFull`), `←Step` (`btnRevStep`), `←Next` (`btnRevNext`), and `←Cont` (`btnRevCont`). Color muted when recording is not `RecordFull` (and show `RO` suffix when `RecordReadOnly`).

In `internal/ui/panels/shell.go`:
- Add widget fields (`btnRecord`, `btnRevStep`, `btnRevNext`, `btnRevCont`, `btnTabHistory`, `btnTabVMMap`, `btnHistPrev`, `btnHistNext`, `btnHistLive`, `btnMemRSI`, `btnMemRDI`, `historyList`, `historyRows`, `vmmapList`).
- Wire all 11 commands in `Shell.dispatch`, button clicks in `Shell.handleClicks`, and `inspectorTabHistory` / `inspectorTabVMMap` in `CmdCopyPanel`.

- [ ] **Step 6: Run tests and `make ci`**

Run: `go test -race -tags novulkan -v ./internal/app -run 'TestCommandsUnique|TestShortcutsDocMatchesTable' && go test -race -tags novulkan -v ./internal/ui/panels -run 'TestEveryCommandHasHandler|TestMatchRegPointers|TestHistoryTabAndReverseCommands' && make ci`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/app/commands.go internal/ui/panels/history.go internal/ui/panels/history_test.go internal/ui/panels/memory.go internal/ui/panels/memory_color_test.go internal/ui/panels/toolbar.go internal/ui/panels/inspector.go internal/ui/panels/shell.go docs/shortcuts.md
git commit -m "feat(app,ui): history tab, flag reasons, reverse toolbar, memory pointer colors & commands"
```

---

### Task 6: Gate Closures, Docs, Tech Debt, Changelog & Full Verification

**Files:**
- Modify: `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`
- Modify: `docs/shortcuts.md`
- Modify: `docs/tech-debt.md`
- Modify: `CHANGELOG.md`

- [ ] **Step 1: Close M8 gates and mark Milestone 8 complete in `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`**

- Strike through `gvcode inlay spike` (line 77): `**Closed 2026-12-21.** gvcode v0.8.2 lacks InlayText decorations, so EOL history inlays paint as clipped overlays after Editor.Layout using CoverageGutter's cached visible paragraphs and TextView.RuneCoords (no fork).`
- Strike through `AVX instructions under record full` (line 80): `**Closed 2026-12-21.** Verified on GDB 18.1: basic AVX/AVX2 (vmovq, vpbroadcastq, vpaddd, vpaddq, vzeroupper) record and reverse-step YMM values cleanly; unsupported VEX/FMA (vfmadd213ps) emit "Process record does not support VEX instruction..." and ^error, which degrades recording to RecordReadOnly without wedging forward stepping. The 200k-instruction cap is polled via info record because confirm off auto-answers stop-at-limit.`
- Mark Milestone 8 heading `### Milestone 8: History, Reverse Stepping & Deep Inspection — **Complete (2026-12-21)**`.

- [ ] **Step 2: Update `docs/shortcuts.md`, `docs/tech-debt.md`, and `CHANGELOG.md`**

- `docs/shortcuts.md`: add `- ` + "`✓`" + ` Executed line (coverage marker; click Clear Cov to reset).` under `## Gutter markers`.
- `docs/tech-debt.md`: add `## EOL history inlays are drawn as overlays` explaining the `TextView.RuneCoords` approach and horizontal-clipping ceiling on long lines (upgrade path: native `InlayText` in gvcode).
- `CHANGELOG.md`: add concise bullet points under `[Unreleased]` → `### Added` for reverse stepping (`record full` + `--reverse`, cap/AVX graceful degradation), stop-snapshot ring buffer + EOL inlays + "Why Flag Changed", executed-line coverage gutter + Clear, telescoping stack + `vmmap` tab, and register-pointer memory coloring.

- [ ] **Step 3: Run full verification**

Run: `make ci && go test -race -tags novulkan ./...`
Expected: Exit 0, zero `--- SKIP`, all tests passing.
If `podman` or `docker` is available, also run: `make gdb-matrix`
Expected: Exit 0 across GDB 12–18 with zero skips (or note exact container availability if absent).

- [ ] **Step 4: Commit**

```bash
git add docs/superpowers/specs/2026-12-20-roadmap-milestones.md docs/shortcuts.md docs/tech-debt.md CHANGELOG.md
git commit -m "docs: mark Milestone 8 complete and close M8 gates"
```
