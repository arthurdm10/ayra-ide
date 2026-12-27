# Debug Workspace Layout Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Keep the debugging workspace readable at the default window size, in a half-screen tile and at high zoom, and show which memory bytes changed.

**Architecture:** Almost every layout failure has one cause: a row of rigid buttons whose last label wraps letter by letter when the row runs out of width. Button and pill labels become single-line, and one new helper, `components.Flow`, moves buttons that do not fit to the next line. The memory view picks its columns from the measured width. Changed bytes are computed in `internal/app` and only drawn by the UI.

**Tech Stack:** Go (version in `go.mod`), Gio, testify.

**Spec:** There is no spec file. The Problems and Decisions sections record the critique of 2026-12-26 and are the spec.

**Branch:** `fix/debug-workspace-layout`, created from `main` (`ae218b3`).

## Problems

Seen in the running app (Tokyo Night theme, GAS program, stopped in GDB):

| # | Problem | Cause |
|---|---|---|
| 1 | At 1000 px and narrower, or 1280 px at 150% zoom, the debug toolbar fills much of the window; at 860 px Stop is gone | 13 rigid buttons in one `Flex` (`toolbar.go:161`), labels without `MaxLines` (`primitives.go:73`) |
| 2 | At 1280×800 each memory row is many lines tall | the ASCII label wraps in the width left over (`memory.go:327`) |
| 3 | Non-printable bytes show as `�` at every size | `WriteByte('·')` writes the byte `0xB7`, which is not valid UTF-8 (`memory.go:189`) |
| 4 | Changed memory is not marked | no such data exists |
| 5 | On a breakpoint line the current-instruction arrow is drawn over the dot | both use the same center (`gutter.go:166`) |
| 6 | Inspector tabs scroll out of view with no sign that there are more | `layoutInspectorTabBar` |
| 7 | "Learn" and the RFLAGS pills wrap inside their buttons | same as 1 |
| 8 | Zebra is one of the brightest buttons; Run stays the only filled button while debugging | styling |
| 9 | "Syntax: intel" in the warning color while debugging | `DisasmFlavor` is `"intel"`, `lang.SyntaxIntel` is `"Intel"` (`toolbar.go:66`) |
| 10 | "Ren", "→Sys", "→Call", "Clear Cov 7", "1 breakpoints" | wording |

## Decisions

| Decision | Reason |
|---|---|
| Wrap the toolbar onto more lines; no overflow menu | Every action stays visible and reachable with `Tab`, there is no menu state, and the same helper fixes problem 7 |
| Stop goes right after Continue (or Interrupt) | It stays on the first lines at any width |
| Memory shows 16, 8 or 4 bytes per row, and gives up ASCII before it goes below 8 bytes | Hex is the primary data |
| `editorSplit` default ratio 0.65 → 0.58 | At 1280 px the inspector then has room for 8 bytes plus ASCII. The editor goes from about 660 to 590 px |
| "Changed" compares with the last memory shown before this stop, by absolute address | `rsp` moves on every push, so comparing by row would mark everything |
| A changed row gets `*` after its address; changed bytes are bold in `RegChanged` | Same cue as the registers, and not color alone |
| A changed byte that a register points into keeps `Palette.Text` on its fill | `RegChanged` on `SelectionBg` has no contrast guarantee; the row's `*` still shows it |
| Remove the Zebra button, keep the command | `inspector.toggleZebra` stays in the Command Palette; a persisted setting is not needed |
| Keep the `←Step`, `←Next`, `←Cont` and `Rec` labels | Lessons and `docs/debugging.md` name them |

## Global Constraints

- Build and test with `-tags novulkan`.
- Run the `use-modern-go` skill before editing any `.go` file; do not change the Go version in `go.mod`.
- Tests use testify only: `require` for guards, `assert` otherwise. Never `t.Skip`.
- `internal/app` and `internal/debug` import no `gioui.org`.
- Panels take colors from `ResolvedTheme` and fonts from the typed sections.
- No document or history copies in `Layout`.
- No new dependency.
- Exported identifiers get a GoDoc comment that says why.
- Each task adds its user-visible change to `CHANGELOG.md` under `[Unreleased]`.

## Review Focus

- **Holding `F10`:** a stop arrives before the previous memory read ends. Marks must compare with the last region shown, never with a half-read one (Task 4).
- **Memory view moved to another address:** bytes with no earlier value are not "changed" (Task 4).
- **Unreadable bytes (`??`) that become readable:** not marked as changed (Task 4).
- **8-byte grouping in a very narrow inspector:** a row never splits a group and never has 0 bytes (Task 1).
- **250% zoom:** Stop stays on screen (Task 2).

---

### Task 1: Memory rows that fit

**Files:**
- Modify: `internal/ui/panels/memory.go:163-213`, `:299-342`
- Modify: `internal/ui/panels/shell.go:378` (ratio), `internal/ui/panels/shell_test.go:775-777` (its comment and x positions)
- Test: `internal/ui/panels/memory_color_test.go`

**Interfaces:**
- Produces: `func memRowFit(cols, group int, ascii bool) (bytesPerRow int, showASCII bool)`
- Produces: `func memASCII(mem debug.MemoryRegion, start, end int) string`

- [ ] **Step 1: Write the failing tests**

```go
func TestMemRowFit(t *testing.T) {
	for _, tt := range []struct {
		cols, group int
		ascii       bool
		bytes       int
		show        bool
	}{
		{85, 1, true, 16, true},   // 20 address + 48 hex + 17 ASCII
		{84, 1, true, 8, true},    // 8 with ASCII beats 16 without it
		{53, 1, true, 8, true},    // 20 + 24 + 9
		{52, 1, true, 8, false},   // ASCII goes before hex does
		{43, 1, true, 4, true},    // 20 + 12 + 5
		{36, 1, true, 4, false},
		{68, 1, false, 16, false},
		{44, 1, false, 8, false},
		{10, 1, true, 4, false},   // never 0 bytes
		{10, 8, true, 8, false},   // never splits a group
	} {
		b, show := memRowFit(tt.cols, tt.group, tt.ascii)
		assert.Equal(t, tt.bytes, b, "%+v", tt)
		assert.Equal(t, tt.show, show, "%+v", tt)
	}
}

func TestMemASCII(t *testing.T) {
	mem := debug.MemoryRegion{Data: []byte{'A', 0, 0xFF, 'z'}, Valid: []bool{true, true, true, false}}
	got := memASCII(mem, 0, 4)
	assert.Equal(t, " A··?", got)
	assert.True(t, utf8.ValidString(got))
}

func TestMemoryRowsAreOneLineAtDefaultSize(t *testing.T) {
	ts := newTestShell(t, nil) // 1280×800
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fff0000})
	ts.shell.activeInspectorTab = inspectorTabMemory
	waitUntilTrue(t, "memory read", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().MemoryRegion.Data) > 0
	})
	ts.settle()
	addr := regexp.MustCompile(`^0x[0-9A-F]{16}  $`)
	rows := 0
	for _, l := range labels(&ts.router) {
		if addr.MatchString(l) {
			rows++
		}
	}
	assert.GreaterOrEqual(t, rows, 4)
}
```

- [ ] **Step 2: Run them; they fail**

Run: `go test -tags novulkan -count=1 -run 'TestMemRowFit|TestMemASCII|TestMemoryRows' ./internal/ui/panels/`
Expected: build failure, `undefined: memRowFit`

- [ ] **Step 3: Implement**

`memRowFit`: widths in characters are address 20, hex `n/group*(2*group+1)`, ASCII `1+n`. With ASCII asked for, take the first that fits of: 16 with ASCII, 8 with, 8 without, 4 with, 4 without. Without it: 16, 8, 4. Skip any n below `group`. If nothing fits, return the smallest allowed n without ASCII.

`cols` is the row width inside its insets and scrollbar, divided by the width of one measured `0` in `SectionMemory`. Measure once per `layoutMemory` call, into a discarded macro. Replace the `560` dp rule. Set `MaxLines = 1` on every label in `layoutMemRow`. Set `editorSplit` `Ratio` to `0.58`.

- [ ] **Step 4: Run the package tests; they pass**

Run: `go test -tags novulkan -count=1 ./internal/ui/panels/`
Expected: `ok`. `TestShellMultiTabSyncSaveAndClose` clicks at positions that assume 0.65; recompute them from the new ratio.

- [ ] **Step 5: Commit** `fix(memory): keep each row on one line and draw non-printable bytes`

---

### Task 2: A toolbar that wraps

**Files:**
- Modify: `internal/ui/components/primitives.go` (`CompactButton`, `CompactButtonWithIcon`, `Pill`; new `Flow`)
- Modify: `internal/ui/panels/toolbar.go:36-48`, `:116-162`
- Modify: `docs/tech-debt.md`
- Test: `internal/ui/components/primitives_test.go`, `internal/ui/panels/shell_test.go`

**Interfaces:**
- Produces: `func Flow(gtx layout.Context, gap unit.Dp, children ...layout.Widget) layout.Dimensions` in `components`

- [ ] **Step 1: Write the failing tests**

```go
// components
func TestFlowWraps(t *testing.T) {
	box := func(w, h int) layout.Widget {
		return func(layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(w, h)} }
	}
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(100, 500)}}
	assert.Equal(t, image.Pt(100, 10), Flow(gtx, 10, box(45, 10), box(45, 10)).Size, "exact fit")
	assert.Equal(t, image.Pt(96, 30), Flow(gtx, 10, box(46, 10), box(40, 10), box(46, 10)).Size, "third child wraps")
	assert.Equal(t, image.Pt(45, 10), Flow(gtx, 10, box(45, 10), box(0, 0)).Size, "empty child takes no gap")
	assert.Equal(t, image.Point{}, Flow(gtx, 10).Size)
}

// panels
func TestDebugToolbarFits(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{1280, 800, 1}, {960, 800, 1}, {860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = tt.scale })
			ts.w, ts.h = tt.w, tt.h
			startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
			ts.settle()
			window := image.Rect(0, 0, tt.w, tt.h)
			step := ts.lastBounds("Step (F11)")
			for _, l := range []string{"Next (F10)", "Continue (F5)", "Stop (Shift+F5)", "←Cont"} {
				b := ts.lastBounds(l)
				assert.True(t, b.In(window), "%s at %v is outside the window", l, b)
				assert.InDelta(t, step.Dy(), b.Dy(), 4, "%s wraps inside its button", l)
			}
			assert.Less(t, ts.lastBounds("←Cont").Max.Y, tt.h/2, "toolbar takes over the window")
		})
	}
}
```

- [ ] **Step 2: Run them; they fail**

Run: `go test -tags novulkan -count=1 -run 'TestFlowWraps|TestDebugToolbarFits' ./internal/ui/components/ ./internal/ui/panels/`
Expected: `undefined: Flow`; after a stub, the 960, 860 and scaled cases fail.

- [ ] **Step 3: Implement**

`Flow` records each child in a macro with `Min` zero and the full `Max.X`, starts a new line when the child does not fit after `gap`, uses `gap` between lines too, and centers children vertically in their line. A zero-width child takes no gap. Labels in the two button functions and in `Pill` get `MaxLines = 1`.

`layoutDebugControls` builds `[]layout.Widget` for `Flow(gtx, 6, …)`. Order while stopped: Step, Next, Out, To Cursor, Continue, Stop, then Syscall, →Sys, →Call, Rec, ←Step, ←Next, ←Cont. Otherwise: Interrupt (when shown), Stop. Continue is filled. Run is filled only when `DebugState` is `DebugIdle`, so one button leads at a time.

- [ ] **Step 4: Record the remaining limit in `docs/tech-debt.md`**

The top row (Run, ASM, Syntax, Learn, Settings) does not wrap. Below about 670 dp, such as 1280 px at 200%, its last labels are cut with `…`; `Ctrl+,` and the Command Palette still reach them. Upgrade path: put the row in `Flow`.

- [ ] **Step 5: Run both packages; they pass**

Run: `go test -tags novulkan -count=1 ./internal/ui/...`
Expected: `ok`

- [ ] **Step 6: Commit** `fix(toolbar): wrap the debug buttons and keep Stop in view`

---

### Task 3: Sidebar tabs, flags and inspector tabs

**Files:**
- Modify: `internal/ui/panels/explorer_tabs.go:30-46`, `internal/ui/panels/inspector.go:228-265`, `:495-498`, `:519-580`
- Modify: `internal/ui/panels/shell.go` (remove `btnRegZebra` and its dispatch row; add `btnTabsLeft`, `btnTabsRight widget.Clickable`)
- Modify: `docs/shortcuts.md` (say that Zebra Striping is in the Command Palette)
- Test: `internal/ui/panels/inspector_test.go`

**Interfaces:**
- Consumes: `components.Flow` from Task 2

- [ ] **Step 1: Write the failing tests**

- `TestSidebarTabsStayOnOneLineEach`: at 1280×800 and 860×540, `lastBounds` of "Outline" and "Search" have the same height as "Files" (delta 2) and are inside the window.
- `TestFlagPillsStayOnOneLineEach`: stopped with all seven flags at 860×540, the flag buttons "CF=0" and "OF=0" have equal height.
- `TestInspectorTabArrows`: at 1280×800, stopped, Stack active: a clickable labeled "More tabs" exists and "Earlier tabs" does not; clicking "More tabs" until it is gone brings "Trace" on screen and shows "Earlier tabs"; `activeInspectorTab` is still `inspectorTabStack`. At 2560×1080 neither exists.
- `TestZebraCommandWithoutButton`: `labels` has no "Zebra"; `ts.command(app.CmdToggleZebra)` flips `Snapshot().ZebraRows`.

- [ ] **Step 2: Run them; they fail**

Run: `go test -tags novulkan -count=1 -run 'TestSidebarTabs|TestFlagPills|TestInspectorTabArrows|TestZebraCommand' ./internal/ui/panels/`

- [ ] **Step 3: Implement**

Sidebar tabs use `Flow` with gap 4; the flag strip uses `Flow` with gap 3. The arrows are icon buttons with `IconChevronLeft` and `IconChevronRight`, the descriptions "Earlier tabs" and "More tabs", at the two ends of the tab strip. Each shows only while tabs are hidden on its side, read from `s.inspectorTabs.Position`, and scrolls the strip by the number of tabs in view. Clicking never changes the active tab. If showing an arrow changes the strip width, the existing `tabsWidth` check must not scroll back to the active tab: compare the width of the whole bar instead.

- [ ] **Step 4: Run the package tests; they pass**

Run: `go test -tags novulkan -count=1 ./internal/ui/panels/`

- [ ] **Step 5: Commit** `fix(inspector): show when more tabs exist and stop labels from wrapping`

---

### Task 4: Mark changed memory

**Files:**
- Modify: `internal/app/app.go` (`StateSnapshot`, controller fields), `internal/app/memory.go:201-212`, `internal/app/debug_actions.go:507` (new stop), `:651`, `:1200` (session end)
- Modify: `internal/ui/panels/memory.go` (`memRowSegments`, `layoutMemRow`)
- Modify: `docs/debugging.md` (one paragraph on the marks)
- Test: `internal/app/inspector_test.go`, `internal/ui/panels/memory_color_test.go`

**Interfaces:**
- Produces: `StateSnapshot.MemoryChanged []bool`: parallel to `MemoryRegion.Data`; nil when nothing changed
- Produces: `func changedBytes(prev, cur debug.MemoryRegion) []bool` in `internal/app`
- Changes: `memRowSegments(mem debug.MemoryRegion, changed []bool, start, end, group int, snap debug.Snapshot) (segs []memSegment, tags []string, hasGap, rowChanged bool)`; `memSegment` gains `changed bool`

- [ ] **Step 1: Write the failing tests**

```go
func TestChangedBytes(t *testing.T) {
	reg := func(addr uint64, data ...byte) debug.MemoryRegion {
		return debug.MemoryRegion{Address: addr, Data: data, Valid: slices.Repeat([]bool{true}, len(data))}
	}
	prev := reg(0x1000, 1, 2, 3, 4)
	assert.Equal(t, []bool{false, true, false, false}, changedBytes(prev, reg(0x1000, 1, 9, 3, 4)))
	assert.Nil(t, changedBytes(prev, prev), "same bytes")
	assert.Nil(t, changedBytes(prev, reg(0x0FFE, 7, 7, 1, 2)), "moved view: overlap is equal, the rest is unknown")
	assert.Nil(t, changedBytes(prev, reg(0x9000, 5, 5)), "other address")
	assert.Nil(t, changedBytes(debug.MemoryRegion{}, prev), "first read")
	hole := reg(0x1000, 0, 2, 3, 4)
	hole.Valid[0] = false
	assert.Nil(t, changedBytes(hole, prev), "was unreadable")
}
```

- `TestMemoryChangedFollowsStops` (`internal/app`, with `fakeDebugEngine.readMemRangeFn`): first stop, `MemoryChanged` is nil; the next stop changes byte 2, only index 2 is true; `JumpMemory` to the same expression in that stop keeps index 2 true; a "refresh" stop keeps it too; a third stop with the same bytes gives nil; ending the session gives nil.
- Extend `TestMemRowSegments`: with `changed[5]` true and group 4, the segments split so that only the group holding byte 5 has `changed`, and `rowChanged` is true. Existing expectations hold with `changed` nil.

- [ ] **Step 2: Run them; they fail**

Run: `go test -tags novulkan -count=1 -run 'TestChangedBytes|TestMemoryChanged|TestMemRowSegments' ./internal/app/ ./internal/ui/panels/`

- [ ] **Step 3: Implement**

The controller gains `memPrev debug.MemoryRegion` and `memChanged []bool`. In the `snap.StopReason != "refresh"` branch, set `memPrev = memRegion` (the last region committed). Where `refreshMemory` commits a region, set `memChanged = changedBytes(memPrev, reg)`. Clear both at the two session-end sites. `memChanged` is replaced, never modified, so `Snapshot` shares it without a copy.

In the UI, a changed group is bold in `RegChanged`, unless a register points into it (see Decisions). In a changed row the address text ends in `* ` instead of two spaces, so the column count of Task 1 is unchanged.

- [ ] **Step 4: Run with the race detector; it passes**

Run: `go test -race -tags novulkan -count=1 ./internal/app/ ./internal/ui/panels/`

- [ ] **Step 5: Commit** `feat(memory): mark the bytes that changed since the last stop`

---

### Task 5: Arrow and breakpoint side by side

**Files:**
- Modify: `internal/ui/panels/gutter.go:166-212`
- Test: `internal/ui/panels/shell_test.go`

**Interfaces:**
- Produces: `func markerCenters(width float32, both bool) (bp, rip float32)`

- [ ] **Step 1: Write the failing test**

```go
func TestMarkerCenters(t *testing.T) {
	bp, rip := markerCenters(18, false)
	assert.Equal(t, []float32{9, 9}, []float32{bp, rip})
	bp, rip = markerCenters(18, true)
	assert.Equal(t, []float32{4.5, 13.5}, []float32{bp, rip})
}
```

- [ ] **Step 2: Run it; it fails** with `undefined: markerCenters`

Run: `go test -tags novulkan -count=1 -run TestMarkerCenters ./internal/ui/panels/`

- [ ] **Step 3: Implement**

On a line with both markers, the dot or diamond is on the left and the arrow on the right, each with a 4 dp radius so they fit the 18 dp gutter without touching. Lines with one marker look as before.

- [ ] **Step 4: Run the test; it passes**

- [ ] **Step 5: Commit** `fix(gutter): show the current-instruction arrow beside a breakpoint`

---

### Task 6: Labels

**Files:**
- Modify: `internal/ui/panels/toolbar.go:60-70`, `:144-148`, `internal/ui/panels/editor.go:286`, `:337`, `internal/ui/panels/explorer.go:894`
- Modify: `docs/debugging.md:71`, `docs/shortcuts.md:163`
- Test: `internal/ui/panels/shell_test.go`

**Interfaces:**
- Produces: `func flavorLabel(source lang.SyntaxFlavor, disasm string) (label string, intel bool)`

- [ ] **Step 1: Write the failing tests**

- `TestFlavorLabel`: `("Intel", "")` and `("AT&T", "intel")` give `"Intel", true`; `("Intel", "att")` and `("", "")` give `"AT&T", false`.
- `TestBreakpointCountLabel`: a stopped shell with one breakpoint shows "1 breakpoint", with two "2 breakpoints".

- [ ] **Step 2: Run them; they fail**

Run: `go test -tags novulkan -count=1 -run 'TestFlavorLabel|TestBreakpointCount' ./internal/ui/panels/`

- [ ] **Step 3: Implement**

| Old | New |
|---|---|
| `Syntax: intel` / `Syntax: att` | `Syntax: Intel` / `Syntax: AT&T` |
| `Ren` | `Rename` |
| `Syscall` | `Catch Syscalls` |
| `→Sys` | `To Syscall` |
| `→Call` | `To Call` |
| `Clear Cov 7` | `Clear Coverage (7)` |
| `1 breakpoints` | `1 breakpoint` |

`disasm.go` has a local variable named `flavorLabel`; rename it if the linter reports shadowing. Update the two docs lines that quote the old labels. `grep -rnE '→Sys|→Call|Clear Cov\b' internal docs/*.md` must then find nothing.

- [ ] **Step 4: Run the UI and tutorial tests; they pass**

Run: `go test -tags novulkan -count=1 ./internal/ui/... ./internal/tutorial/`

- [ ] **Step 5: Commit** `fix(ui): spell out abbreviated labels`

---

### Task 7: Check the real app

- [ ] **Step 1: Run the full gate**

Run: `make ci`
Expected: exit 0. `internal/debug` and `internal/headless` are not changed, so `make gdb-matrix` is not needed; run it if that stops being true.

- [ ] **Step 2: Look at it**

Run Ayra with a temporary `XDG_CONFIG_HOME` in a headless Sway session (`WLR_BACKENDS=headless`), stop on a breakpoint, step over a `push`, and take screenshots with `grim` at 1280×800, 960×1080, 860×540, and 1280×800 at 150%, each with the Memory tab open. With `wtype`, hold each key for about 80 ms; shorter presses are lost.

Confirm at every size: Stop is visible, no label is broken into letters, no `�`, and the pushed bytes are marked. Repeat 1280×800 in `high-contrast-light` and `cvd-safe-dark`.

- [ ] **Step 3: Commit** any fix this finds, with a test that would have caught it.
