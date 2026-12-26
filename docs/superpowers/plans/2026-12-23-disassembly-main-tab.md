# Disassembly Main Tab Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the user move the whole Disassembly panel into a tab of the main panel, and give the live debug view a selected instruction.

**Architecture:** Two booleans on `Shell` say whether the panel is in the main panel and whether its tab is in front; they replace `cfg.expanded`. The panel is still laid out once per frame, in one of two places. While it is in front, `dispatch` first offers each command to a disassembly handler, so nothing reaches the hidden editor.

**Tech Stack:** Go (version from `go.mod`), Gio, gvcode. No new dependency.

**Spec:** [2026-12-23-disassembly-main-tab-design.md](../specs/2026-12-23-disassembly-main-tab-design.md)

## Global Constraints

- Changes stay in `internal/ui`, apart from registering the command in `internal/app/commands.go`. The coordinator does not know about the tab.
- The panel is laid out in one place per frame. Its location changes only before layout, never during it.
- No allocation or document copy is added per frame. Colors come from `ResolvedTheme`, fonts from the typed sections.
- No state is shown by color alone. Nothing animates.
- The location is not persisted and has no setting.
- Labels use text or existing `components` icons, not symbols the built-in fonts may lack.
- Use the `use-modern-go` skill before editing `.go` files. Do not write comments starting with `ponytail:`.
- Work on branch `feat/disassembly-main-tab`. Every commit ends with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

## Review Focus

1. A debug stop lands in another source file: the active source tab changes underneath, and Disassembly stays in front (Task 3).
2. An old reveal was never applied, because its file could not be opened: moving Disassembly to main must not bounce straight back to source (Task 3).
3. **Dock** or `×` is clicked: the panel's widgets must not be laid out twice in that frame, or clicks and focus are lost (Task 2).
4. The binary is closed or a session starts while the Graph is in front: the tab stays, shows its new content, and takes keyboard focus normally (Task 2).
5. Many files are open in a narrow window: the Disassembly tab at the end of the strip scrolls into view (Task 2).

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/ui/panels/main_tab.go` (new) | Location state, moving, showing and focusing the panel, main-panel layout, source-to-front |
| `internal/ui/panels/disasm_commands.go` (new) | What each command does while Disassembly is in front |
| `internal/ui/panels/main_tab_test.go`, `disasm_commands_test.go`, `live_select_test.go` (new) | Tests |
| `internal/ui/panels/disasm.go` | Live selection: state, keys, rows |
| `internal/ui/panels/shell.go`, `focus.go`, `keymap.go`, `editor.go`, `inspector.go`, `cfg_view.go`, `binary_views.go`, `static_disasm.go`, `explorer.go`, `statusbar.go` | Use the new helpers |
| `internal/ui/components/tabs.go` | Scroll a tab into view |
| `internal/app/commands.go` | Register `view.toggleDisasmMain` |

Run tests with `go test -tags novulkan ./internal/ui/panels -run <Name> -count=1`, called **T(Name)** below.

---

### Task 1: Selected instruction in the live view

Ships alone: it works in the inspector as it is today.

**Files:**
- Modify: `internal/ui/panels/disasm.go`, `shell.go` (fields near line 212, `refreshState`, the disassembly loops in `handleClicks`)
- Test: `internal/ui/panels/live_select_test.go`

**Interfaces:**
- Produces, on `Shell`:
  - fields `liveSel uint64`, `liveSelOK bool`, `liveStop liveStopKey`, `liveScroll bool`, `disasmRows []widget.Clickable`
  - `type liveStopKey struct { seq uint64; cursor int }`
  - `func (s *Shell) syncLiveSelection(snap app.StateSnapshot)`
  - `func (s *Shell) liveSelected(snap app.StateSnapshot) (int, bool)`: index of the selection in `snap.Debug.Disasm`
  - `func (s *Shell) liveKeys(gtx layout.Context, snap app.StateSnapshot)`

- [ ] **Step 1: Write the failing tests**

Shared fixture:

```go
func liveSnap(rip uint64) debug.Snapshot {
	snap := debug.Snapshot{Line: 1, RIP: rip}
	for i := range uint64(40) {
		snap.Disasm = append(snap.Disasm, debug.DisasmLine{Address: 0x401000 + i, Opcodes: "90", Text: "nop"})
	}
	return snap
}

func liveShell(t *testing.T) *testShell // newTestShell, Disasm tab active, startStoppedWithRichSnap(liveSnap(0x401005)), one frame

func wantLive(t *testing.T, ts *testShell, addr uint64) // liveSelected is ok and that line's Address == addr
```

Tests and assertions:

```go
TestLiveSelectionStartsAtCurrentInstruction // wantLive 0x401005
TestLiveSelectionByClickAndArrows
	// ts.shell.disasmRows[7].Click(); frame; frame -> wantLive 0x401007, focused(&s.subFocus)
	// press Down -> 0x401008; Up, Up -> 0x401006
	// 60x Down -> 0x401027 (clamped), and that index is within disasmList.Position
	// press Return -> selection and DebugState unchanged
TestLiveSelectionFollowsEachStop
	// select 0x401007; pushStop(liveSnap(0x401005)), the same RIP -> wantLive 0x401005
TestLiveSelectionSurvivesRefresh
	// select 0x401007; send EventStopped with StopReason "refresh" and Disasm[1:] -> wantLive 0x401007
	// then a refresh whose Disasm lacks 0x401007 -> liveSelected reports false
TestLiveSelectionFollowsHistory
	// stops at 0x401005 and 0x401009; CmdHistoryBack -> 0x401005; CmdHistoryLive -> 0x401009
TestLiveRowButtonsSelectTheirRow
	// disasmBPRows[3].Click() -> breakpoint toggled as before, wantLive 0x401003
	// disasmAddrRows[4].Click() -> activeInspectorTab == inspectorTabMemory, wantLive 0x401004
TestLiveRowMarks // with the current row selected, labels() has both "›" and "Current instruction"
```

- [ ] **Step 2: Run T(TestLive)**. Expected: build failure, `disasmRows` undefined.

- [ ] **Step 3: Implement the state**

`syncLiveSelection` is called at the end of `refreshState`:
- `DebugIdle`: clear the selection and `liveStop`.
- `{StopSeq, HistoryCursor}` differs from `liveStop` while `DebugStopped`: store it, select `snap.Debug.RIP`, set `liveScroll`.
- Otherwise, if stopped and the selected address is not in `Debug.Disasm`: set `liveSelOK = false`.

- [ ] **Step 4: Implement rows, clicks and keys**

- Wrap each live row in `disasmRows[i]`, grown with the other per-row slices. Read its clicks in `handleClicks` beside the other row loops: select, then focus `&s.subFocus`. The four button loops also select their row, but do not move focus.
- Draw the selected row as `layoutStaticRow` does: a 14 dp column holding `›`, `ActiveLineBg`, `Text` for the address and opcodes, bold instruction. `ActiveRIPBg` wins when the row is also current.
- `liveKeys` mirrors `staticKeys` for `Up` and `Down`, including its scrolling, and ignores `Enter`. Call it before the list is drawn. With nothing selected, an arrow selects the first visible row.
- Scroll to `max(0, i-3)` when `RIP` changed, as now, or when `liveScroll` is set, then clear it.

- [ ] **Step 5: Run T(TestLive), then `make test`**. Expected: PASS.

- [ ] **Step 6: Commit** `feat(ui): select instructions in the live disassembly`

---

### Task 2: Move the panel between the inspector and the main panel

**Files:**
- Create: `internal/ui/panels/main_tab.go`, `internal/ui/panels/main_tab_test.go`
- Modify: `internal/app/commands.go`, `docs/shortcuts.md` (command table; `commands_test.go` checks it), `internal/ui/components/tabs.go`, and in `panels`: `shell.go`, `focus.go`, `keymap.go`, `editor.go`, `inspector.go`, `cfg_view.go`, `binary_views.go`, `static_disasm.go`, `disasm.go`
- Test: also `components/split_tabs_test.go`, `cfg_view_test.go`, `binary_fixes_test.go`

**Interfaces:**
- Consumes: Task 1's `liveKeys`, `disasmRows`.
- Produces:
  - `app.CmdToggleDisasmMain CommandID = "view.toggleDisasmMain"`, title `Move Disassembly to/from Main Panel`, no key, listed after `CmdToggleSyntax`
  - `func (tb *TabBar) Reveal(id string)`: scroll that tab into view at the next `Layout`
  - `const disasmTabID = "\x00disassembly"` (no path contains NUL)
  - `Shell` fields `disasmMain bool`, `disasmFront bool` (front implies main), `mainFocus panelTag`, `stripAction components.TabActionKind`, `btnDisasmPlace`, `btnDisasmCopy widget.Clickable`, and `cfg.active bool`
  - `func (s *Shell) moveDisasm(gtx layout.Context, toMain bool)`
  - `func (s *Shell) showDisasm()`: make the panel visible where it is, without moving focus
  - `func (s *Shell) focusDisasm(gtx layout.Context, tag event.Tag)`: `showDisasm`, set `lastPanel`, focus `tag`
  - `func (s *Shell) disasmTag() event.Tag`: `&s.mainFocus` in main, else `&s.subFocus`
  - `func (s *Shell) disasmPanel() panelID`: `panelEditor` in main, else `panelInspector`
  - `func (s *Shell) disasmVisible() bool`: `disasmFront` in main, else `activeInspectorTab == inspectorTabDisasm`
  - `func (s *Shell) disasmScrollList(snap app.StateSnapshot) *widget.List`
  - `func (s *Shell) layoutTabStrip(gtx layout.Context, snap app.StateSnapshot) (layout.Dimensions, app.StateSnapshot)`
  - `func (s *Shell) layoutMainDisasm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions`

- [ ] **Step 1: Write the failing tests**

```go
func mainDisasm(t *testing.T) *testShell // newTestShell, buildCFGBinary opened and analyzed, Disasm tab, btnDisasmPlace.Click(), two frames

TestMoveDisasmToMainAndBack
	// after mainDisasm: disasmMain && disasmFront, activeInspectorTab == inspectorTabStack,
	//   focused(&s.mainFocus), labels has "Disassembly" and "Dock" and lacks "Disasm"
	// CmdToggleDisasmMain -> both false, activeInspectorTab == inspectorTabDisasm, focused(&s.subFocus)
TestMoveKeepsOtherInspectorTab // Memory active, move by command -> Memory still active
TestMoveKeepsStaticState       // selection 5, viewSymbols, binaryList position: equal after main and after Dock
TestMoveKeepsLiveState         // liveShell, select 0x401007, scroll: equal after main and after Dock
TestMoveFromEmptyState         // no binary, no session: moves; label "Build, debug or open a binary to view disassembly." shown
TestTabCloseDocksOnce
	// close the disasmTabID tab -> docked after two frames; snap.Tabs unchanged; the binary is still open
	// the same for btnDisasmPlace in main
	// after each, press Down moves the listing selection by exactly 1
TestDisasmTabClick
	// disasmFront = false, frame; click the disasmTabID tab; two frames -> disasmFront, ActiveTabID unchanged,
	//   focused(&s.mainFocus) with the Listing, focused(&s.cfg.tag) with the Graph
TestLeavingGraphKeepsFocus // Graph in front and focused: Escape, and separately btnCallers -> focused(&s.mainFocus) after two frames
TestEntryPointsFollowLocation
	// for inspector and main, with source in front in main: CmdFocusDisassembly, CmdBinaryGoto, CmdBinarySearch,
	//   CmdBinaryGraph, btnCallers -> disasmVisible(), disasmMain unchanged, expected tag focused
	//   (disasmTag, or cfg.tag for CmdFocusDisassembly on a Graph in main; gotoInput; binaryFilter; cfg.tag; disasmTag)
	// CmdOpenBinary -> disasmVisible()
TestMainDisasmFocus
	// Ctrl+F6 cycles Explorer, mainFocus, regFocus, subFocus, consoleFocus
	// gdb preset with a stopped session, mainFocus focused: "I" steps once; with gotoInput focused it does not
	// PgDn scrolls staticList; Down and Enter act on the listing
TestGraphInMain
	// Graph in front: SetGraphOpen state follows disasmFront (Analysis.Graph nil after disasmFront = false and a frame)
	// startDebugSession and, separately, CmdCloseBinary: still main and front, focus reaches mainFocus after CmdFocusDisassembly
TestDismissReturnsFocusToMainDisasm // the palette, breakpoint-dialog and "after a dialog" cases of the old expanded-graph test
```

In `split_tabs_test.go`, `TestTabBarReveal`: 30 tabs at 400 px; `Reveal` of the last, then of the first, puts each within `list.Position` after two frames.

- [ ] **Step 2: Run T(TestMove) and the `components` tests**. Expected: build failure on the new names.

- [ ] **Step 3: Register the command**, its `docs/shortcuts.md` row and `TabBar.Reveal`. `layout.List` has no `ScrollTo`: set `Position.First` and zero `Position.Offset`, only when the tab is not fully inside the previous range.

- [ ] **Step 4: Implement `main_tab.go`**

- `moveDisasm(true)`: set both flags; if the Disasm inspector tab was active, select Stack; `showDisasm`; focus. `moveDisasm(false)`: clear both; select the Disasm inspector tab; focus. Focus goes to `&s.cfg.tag` if `cfg.active`, else `disasmTag()`. Invalidate.
- When `showDisasm` brings the tab to the front, it closes the find bar and clears its decorations, clears hover and signature help, and calls `tabBar.Reveal(disasmTabID)`.
- `btnDisasmPlace` goes through `dispatch` from `handleClicks`. The strip's clicks on `disasmTabID` are read during layout, so they only store `stripAction` (`TabSelect` or `TabClose`) and invalidate. `Layout` applies it right after `syncGraphView`, before anything is drawn: show and focus the panel, or dock it. That ID never reaches `ctrl.SelectTab` or `ctrl.CloseTab`.
- Showing the tab by a click, `Ctrl+Tab` or `CmdFocusDisassembly` in main focuses `panelTag(panelEditor)`, evaluated after `showDisasm`, so the Graph view gets `cfg.tag`.
- `layoutTabStrip` is taken out of `layoutEditorPane`. It appends the Disassembly item last when `disasmMain`; a source tab is active only when `!disasmFront`.
- `layoutMainDisasm`: tab strip, divider, a right-aligned row with **Copy** and **Dock**, divider, `layoutDisasm`.

- [ ] **Step 5: Route the existing code through the helpers**

- `layoutWorkspace`: draw `layoutMainDisasm` when `disasmFront`, else `layoutEditorPane`. Pass `disasmScrollList` to `panelFrame` when in front.
- Inspector: omit the Disasm tab when `disasmMain`, and look up the active tab's index instead of using its constant. Show **Open in main** beside **Copy** when the Disasm tab is active.
- Replace `cfg.expanded`, `setGraphExpanded`, `btnExpand` and the "shown in place of the editor" message. `cfg.active` is set in `syncGraphView`, which passes `active && s.disasmVisible()` to `SetGraphOpen`.
- `panelTag(panelEditor)`: `&s.cfg.tag` when in front and `cfg.active`; `&s.mainFocus` when in front; else the editor. `panelFrame` registers `&s.mainFocus` and its keys for `panelEditor` whenever `disasmFront`, with the graph showing or not, and compares `pressedTag` with that registered tag. `cfg.active` is refreshed only by `syncGraphView`, so leaving the graph and focusing `mainFocus` in one frame would otherwise lose the focus. `panelTag` only picks the focus target and the ring.
- `focusedPanel`: `cfg.tag`, `gotoInput` and `binaryFilter` map to `disasmPanel()`; `mainFocus` maps to `panelEditor`. `applyKeymap` adds `&s.mainFocus` to the panel tags.
- Every `activeInspectorTab = inspectorTabDisasm` except the tab's own click, and every disassembly use of `&s.subFocus` (`binary_views.go`, `cfg_view.go`, `static_disasm.go` including `staticKeys`, and Task 1's row clicks and `liveKeys`), uses `showDisasm`, `focusDisasm` or `disasmTag`. The SIMD use of `subFocus` in `shell.go` stays.

- [ ] **Step 6: Convert the old tests**

`expandGraph` becomes `mainGraph`, using `btnDisasmPlace`. `TestCFGViewExpandKeepsEditor` keeps its checks on the editor's text, selection and undo, docking instead of pressing `Escape`. `TestCFGViewStopsBuilding` expects the panel to stay in main. `TestCFGViewRender` loops over `disasmMain`/`disasmFront`. The find-bar dismissal case is dropped, because the bar closes when the tab comes to the front; assert that instead.

- [ ] **Step 7: Run `rg "expanded|btnExpand" internal/ui/panels/{cfg_view,focus,shell,static_disasm}.go`** (expected: no match), **then `make test`** (expected: PASS).

- [ ] **Step 8: Commit** `feat(ui): move the disassembly panel to a main tab`

---

### Task 3: Decide which tab is in front

**Files:**
- Modify: `main_tab.go`, `shell.go` (`refreshState`, `Layout`, Escape handling, tab commands), `editor.go` (strip actions), `explorer.go` (`CreateFile` and `OpenFile` successes)
- Test: `main_tab_test.go`

**Interfaces:**
- Consumes: Task 2's fields and helpers.
- Produces:
  - `func (s *Shell) showSource()`: does nothing unless `disasmFront`, so users who never move the panel see no focus change. Otherwise it clears `disasmFront`. If `lastPanel` is `panelEditor`, it sets `focusEditor`, so focus is not left on a tag that is no longer drawn.
  - `func (s *Shell) syncMainTab(snap app.StateSnapshot)`, called in `refreshState`
  - `Shell` fields `seenReveal uint64`, `seenStep lessonStep`; `type lessonStep struct { title string; step int }`
  - `ExplorerPanel.openedSource bool`, set on success and consumed by the shell after the explorer is laid out

- [ ] **Step 1: Write the failing tests**

```go
TestSourceComesToFront // each from mainDisasm with a workspace of a.s and b.s; expects !disasmFront, disasmMain, editor laid out next frame
	// click the active source tab; click the other source tab; explorer row of the active file; explorer row of b.s;
	// create file; CmdTabNew; strip "+"; CmdNewScratchpad; ctrl.RevealLocation in the active file (caret moved, editor focused);
	// ctrl.GotoDiagnostic; a lesson step change whose FocusTarget is "editor"
TestDisasmStaysInFront
	// a stop in b.s while a.s is active: ActiveTabID becomes b.s, disasmFront still true
	// also: closing a background source tab by its ×; RenameFile of the active file; a build;
	//   opening an ELF file from the explorer; a lesson step whose FocusTarget is "registers"
TestOldRevealDoesNotBounce // Reveal.Seq seen but never applied (revealSeq behind) -> move to main, three frames, disasmFront still true
TestShowSourceWhenDocked // docked, find bar input focused: Ctrl+Tab and a lesson step change leave focusEditor false
TestTabCyclingIncludesDisasm
	// tabs a, b: Ctrl+Tab from b -> Disassembly -> a; Ctrl+Shift+Tab reverses; one source tab alternates with Disassembly
	// not in main: unchanged from today
TestCtrlWDocks // in front: docks, snap.Tabs unchanged; source in front: closes the source tab, disasmMain stays
TestEscapeInMainDisasm
	// registers focused -> main panel focused, disasmFront true
	// graph focused -> viewListing, mainFocus focused; Escape again -> !disasmFront, disasmMain, editor focused
	// with the palette open, Escape only closes the palette
```

- [ ] **Step 2: Run T('TestSourceComes|TestDisasmStays|TestOldReveal|TestTabCycling|TestCtrlW|TestEscapeInMain')**. Expected: FAIL.

- [ ] **Step 3: Implement the triggers**

- `syncMainTab` calls `showSource` when `Reveal.Seq != seenReveal`, or when the lesson step changed and its `FocusTarget` is `"editor"`. It always stores the latest values, including while the panel is docked. It must not look at `ActiveTabID`.
- Strip select and new, the tab commands and `CmdNewScratchpad` call `showSource`.
- The explorer sets `openedSource` after `OpenFile` only if `ctrl.Snapshot().ActiveTabID` is the row's path, because `OpenFile` sends an ELF file to `OpenBinary`.
- `Layout` invalidates when `focusEditor` is still set at its end, so the focus request does not wait for the next input.

- [ ] **Step 4: Implement cycling, `Ctrl+W` and `Escape`**

- Cycling treats Disassembly as one extra position after the source tabs. Landing on it calls `focusDisasm`.
- `CmdTabClose` keeps its explorer-prompt guard, then docks when in front.
- `Escape`: with the graph focused, or in front with `cfg.active` and `lastPanel == panelEditor`, call `escapeGraph`, which now only returns to the listing. The final default case calls `showSource` if in front and `lastPanel == panelEditor`; otherwise it focuses the main panel as today.

- [ ] **Step 5: Run `make test`**. Expected: PASS.

- [ ] **Step 6: Commit** `feat(ui): choose between source and disassembly in the main panel`

---

### Task 4: Commands act on the disassembly in front

**Files:**
- Create: `internal/ui/panels/disasm_commands.go`, `internal/ui/panels/disasm_commands_test.go`
- Modify: `shell.go` (`dispatch`, `CmdCopyPanel`, `handleClicks`), `statusbar.go`

**Interfaces:**
- Consumes: `liveSelected`, `disasmFront`, `focusDisasm`.
- Produces:
  - `func (s *Shell) dispatchDisasm(gtx layout.Context, id app.CommandID, snap app.StateSnapshot) (handled, changed bool)`, called in `dispatch` after its modal guard when `disasmFront`
  - `func (s *Shell) copyDisasm(gtx layout.Context, snap app.StateSnapshot)`, taken out of the `CmdCopyPanel` case

- [ ] **Step 1: Write the failing tests**

```go
TestDisasmFrontNeverTouchesSource
	// static and live, caret on a source line. For CmdToggleBreakpoint, CmdEditBreakpoint, CmdToggleBreakpointEnabled,
	// CmdRunToCursor, CmdRunThroughLine, CmdSetNextInstruction, CmdFind, CmdReplace, CmdRenameSymbol,
	// CmdFormatDocument, CmdGotoDefinition, CmdFindReferences:
	//   editor text and caret, source breakpoints of the caret's line, bpDialog, findBar and explorer prompt all unchanged
	//   (live lines in this test have no File, so breakpoints are address breakpoints)
TestStaticCommandsUseSelection
	// F9 on selection 3 -> Snapshot().BinaryBreakpoints == [Insns[3].Addr]
	// startBinary; CmdRunToCursor -> dbg.ranTo == Insns[3].Addr; CmdSetNextInstruction -> setPCs == 1
	// Ctrl+F -> viewSearch, binaryFilter focused
TestStaticCommandsNeedVisibleSelection
	// selection 3, then viewOverview, viewSymbols, viewStrings, viewRefs, viewSearch: F9 leaves BinaryBreakpoints empty and logs
	//   "[disasm] select an instruction first"; in viewGraph, F9 toggles Insns[3].Addr
TestLiveCommandsUseSelection
	// F9 on 0x401007 -> 0x401007 in Snapshot().Debug.BreakpointAddrs
	// a line that maps to an open file -> that file's source breakpoint toggles instead
	// F9 right after a stop, without selecting -> the current instruction
	// CmdRunToCursor -> dbg.ranTo == 0x401007; CmdSetNextInstruction -> setPCs == 1
TestDisasmCommandMessages // last log line, exact text from the table in Step 3
TestCopyWithMainDisasm
	// main panel focused, CmdCopyPanel -> log "copied disassembly" (live) ; btnDisasmCopy the same from any focus
	// Stack focused, CmdCopyPanel -> "copied stack"; inspector's btnSubCopy -> "copied stack" even if the main panel was focused last
TestStatusBarHidesCaret // in front: no label contains "Ln "; source in front: one does
```

Read the log through `ts.ctrl.Snapshot().Logs`.

- [ ] **Step 2: Run T('TestDisasmFront|TestStaticCommands|TestLiveCommands|TestDisasmCommand|TestCopyWith|TestStatusBarHides')**. Expected: FAIL.

- [ ] **Step 3: Implement `dispatchDisasm`**

| Command | Static | Live |
| --- | --- | --- |
| `CmdToggleBreakpoint` | `ToggleBinaryBreakpoint(addr)` | `ToggleDisasmBreakpoint(line)` |
| `CmdRunToCursor` | `RunToAddress(addr + BinaryLoadBias)` | `RunToAddress(addr)` |
| `CmdSetNextInstruction` | `SetNextInstruction(addr + BinaryLoadBias)` | `SetNextInstruction(addr)` |
| `CmdFind` | dispatch `CmdBinarySearch` if there is a listing | source-only message |
| the other source commands in the first test | source-only message | source-only message |

Static run-to and set-next need `BinaryDebug`, `DebugStopped` and `BinaryPCInside`; live needs `DebugStopped`. Checks run in this order, logged with `AppendLog`; `<title>` comes from `app.Commands()`:

| Condition | Message |
| --- | --- |
| source-only command | `[disasm] <title> needs a source tab` |
| static breakpoint, listing is a build (`!Analysis.Opened`) | `[disasm] open the binary to set breakpoints in its listing` |
| run-to or set-next while not paused as above | `[disasm] <title> needs a paused program` |
| nothing selected, or the static view is not Listing or Graph, so the selection is not visible | `[disasm] select an instruction first` |

All other commands return `handled == false`.

- [ ] **Step 4: Implement copy and status bar**

`CmdCopyPanel` copies the disassembly when `disasmFront && lastPanel == panelEditor`, else the inspector's tab. `btnSubCopy` and `btnDisasmCopy` name their panel directly instead of depending on focus. The status bar drops the `Ln …, Col …  │  ` prefix while in front.

- [ ] **Step 5: Run `make test`**. Expected: PASS.

- [ ] **Step 6: Commit** `feat(ui): run breakpoint and cursor commands on the disassembly in front`

---

### Task 5: Documentation and full verification

**Files:**
- Modify: `docs/binary-analysis.md` (lines 3, 16, 73), `docs/shortcuts.md` (contextual keys), `docs/debugging.md`, `CHANGELOG.md`

- [ ] **Step 1: Update the docs**

- `binary-analysis.md`: Open in main, Dock, the tab's `×`; replace Expand/Collapse and its `Escape`.
- `shortcuts.md`: `Up`/`Down` select in the live view; `Ctrl+F6` order, `Ctrl+Tab`, `Ctrl+W` and `Escape` with Disassembly in main; the Task 4 command table in short form; the `gdb` letters also work there.
- `debugging.md`: the live view's selection, and that each stop moves it to the current instruction.
- `CHANGELOG.md`, `[Unreleased]`: under Added, the main tab and the live selection. Under Changed, arrows select instead of scrolling in the live view, and Open in main replaces the graph's Expand.

- [ ] **Step 2: Run `rg -n "Expand|Collapse|expanded graph" docs/*.md`**. Expected: no mention of the removed graph buttons.

- [ ] **Step 3: Run `make ci`**. Expected: exit 0, with no race and no lint finding.

- [ ] **Step 4: Check the app by hand** (`make build && ./ayra-ide`)

At 1280×800 and at about 900×650, in `high-contrast-dark` and one other theme:
1. Open a binary, open it in main, and use every view, `F9`, `Ctrl+F` and `Escape`.
2. Debug a two-file program with Disassembly in front. Step across files and confirm the tab stays in front with Stack beside it.
3. Open enough files to overflow the strip. Confirm `Ctrl+Alt+D` scrolls the Disassembly tab into view.
4. Dock with **Dock**, `×` and `Ctrl+W`.

- [ ] **Step 5: Commit** `docs: disassembly in the main panel and live selection`
