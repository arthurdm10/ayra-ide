package panels

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInspectorRendersAllModesAndSubTabsAcrossThemes(t *testing.T) {
	t.Parallel()

	themes := []string{"tokyo-night", "catppuccin-mocha", "gruvbox-dark", "paper-light", "high-contrast-dark", "high-contrast-light"}
	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()
			cfg := config.DefaultConfig()
			cfg.Theme = themeID
			dbg := newStubDebugEngine()
			ctrl := app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
			defer ctrl.Close()
			shell := NewShell(ctrl, uitheme.NewFontRegistry())
			defer shell.Close()

			ctrl.StartDebug("nop", ctrl.Snapshot().ActiveTabID)
			waitUntilTrue(t, "stopped", func() bool { return ctrl.Snapshot().DebugState == app.DebugStopped })

			var router input.Router
			var ops op.Ops
			frame := func(w, h int) {
				ops.Reset()
				shell.Layout(newTestLayoutContext(&ops, &router, w, h))
				router.Frame(&ops)
			}

			for col := range regColumnModes {
				shell.regCols.toggle(col)
				for _, tab := range []inspectorTab{inspectorTabStack, inspectorTabMemory} {
					shell.activeInspectorTab = tab
					frame(1280, 800)
					frame(900, 650)
				}
				shell.showDisasm()
				frame(1280, 800)
				frame(900, 650)
			}
		})
	}
}

func TestInspectorCopyAndConsoleGDBToggle(t *testing.T) {
	dbg := newStubDebugEngine()
	ctrl := app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	ctrl.StartDebug("nop", ctrl.Snapshot().ActiveTabID)
	waitUntilTrue(t, "stopped", func() bool { return ctrl.Snapshot().DebugState == app.DebugStopped })
	frame()

	// Exercise Copy helper directly.
	gtx := newTestLayoutContext(&ops, &router, 1280, 800)
	regText := app.FormatRegistersText(debug.Snapshot{
		Registers: []debug.RegisterEntry{{Name: "RAX", Value: 0x42, PrevValue: 0, Changed: true}},
		Flags:     []debug.FlagEntry{{Name: "ZF", Set: true, Changed: true}},
	}, app.RegFmtHex)
	shell.copyText(gtx, "registers", regText)
	require.True(t, slices.ContainsFunc(ctrl.Snapshot().Logs, func(ln string) bool {
		return strings.Contains(ln, "[copy] copied registers")
	}), "expected [copy] log entry, got %v", ctrl.Snapshot().Logs)

	// Switch console to (gdb) mode and submit a command.
	shell.gdbConsoleMode = true
	shell.consoleInput.SetText("info registers")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	frame()

	require.NoError(t, ctrl.SendGDBCommand("info registers"), "SendGDBCommand")
	waitUntilTrue(t, "'(gdb) info registers' echo in logs", func() bool {
		return slices.Contains(ctrl.Snapshot().Logs, "(gdb) info registers")
	})

	// Render Memory tab with gaps & grouping options.
	shell.activeInspectorTab = inspectorTabMemory
	ctrl.SetMemoryGroup(4)
	ctrl.ToggleMemoryASCII()
	frame()
	ctrl.SetMemoryGroup(8)
	ctrl.ToggleMemoryASCII()
	frame()

	// Render the disassembly with flavor toggle.
	shell.showDisasm()
	ctrl.ToggleDisassemblyFlavor()
	frame()
}

func TestInspectorBranchBannerAndStackSymbolRender(t *testing.T) {
	cfg := config.DefaultConfig()
	dbg := newStubDebugEngine()
	ctrl := app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	ctrl.StartDebug("nop", ctrl.Snapshot().ActiveTabID)
	waitUntilTrue(t, "stopped", func() bool { return ctrl.Snapshot().DebugState == app.DebugStopped })

	dbg.mu.Lock()
	if dbg.events != nil {
		dbg.events <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
			RIP: 0x401010,
			RSP: 0x7fff1000,
			Flags: []debug.FlagEntry{
				{Name: "ZF", Set: true, Changed: true},
				{Name: "CF", Set: false},
			},
			Registers: []debug.RegisterEntry{
				{Name: "RAX", Value: 0x42, PrevValue: 0x0, Changed: true},
			},
			Stack: []debug.StackSlot{
				{Offset: 0, Address: 0x7fff1000, Value: 0x401017, Symbol: "_start+0x5"},
			},
			Branch: &debug.BranchInfo{
				Mnemonic:  "je",
				Target:    "0x401020",
				Condition: "ZF == 1",
				FlagState: "ZF=1",
				Taken:     true,
			},
			Disasm: []debug.DisasmLine{
				{Address: 0x401010, Opcodes: "74 0e", Text: "je 0x401020", File: "main.s", Line: 1},
			},
		}}
	}
	dbg.mu.Unlock()

	var router input.Router
	var ops op.Ops
	for _, tab := range []inspectorTab{inspectorTabStack, inspectorTabMemory} {
		shell.activeInspectorTab = tab
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	shell.showDisasm()
	ops.Reset()
	shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
	router.Frame(&ops)
}

// Rows of the live disassembly stay one line tall in a narrow window: a
// library's long addresses leave the instruction little room.
func TestLiveDisasmRowsStayOneLine(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	snap := app.StateSnapshot{DebugState: app.DebugStopped}
	for i := range 40 {
		snap.Debug.Disasm = append(snap.Debug.Disasm, debug.DisasmLine{
			Address: 0x7ffff7fd3e60 + uint64(7*i),
			Opcodes: "48 2b 25 1d 8e 02 00",
			Text:    "sub    rsp,QWORD PTR [rip+0x28e1d]",
		})
	}
	var router input.Router
	var ops op.Ops
	shell.layoutDisasm(newTestLayoutContext(&ops, &router, 330, 400), snap)
	n := shell.disasmList.Position.Count
	require.GreaterOrEqual(t, n, 12, "%d rows fit in 400 px: their text wraps", n)
}

func TestRegisterColumns(t *testing.T) {
	for v, want := range map[uint64]string{0: "00000000", 0x1ff: "00000001 11111111"} {
		assert.Equal(t, want, regColumnText(regColumnBin, v), "BIN column of %#x", v)
	}

	ts := newTestShell(t, nil)
	c := &ts.shell.regCols
	check := func(step string, order [3]int, modes ...app.RegisterFormat) {
		t.Helper()
		assert.Equal(t, order, c.order, "%s: order", step)
		got := c.copyModes()
		assert.True(t, slices.Equal(got, modes), "%s: copy modes = %v, want %v", step, got, modes)
	}
	click := func(col int) {
		c.btns[col].Click()
		ts.frame()
	}
	check("start", [3]int{0, 1, 2}, app.RegFmtHex, app.RegFmtDec)
	click(0)
	check("hide HEX", [3]int{1, 2, 0}, app.RegFmtDec)
	click(2)
	check("show BIN", [3]int{1, 2, 0}, app.RegFmtDec, app.RegFmtBin)
	click(0)
	check("show HEX", [3]int{0, 1, 2}, app.RegFmtHex, app.RegFmtDec, app.RegFmtBin)
	click(1)
	check("hide DEC", [3]int{0, 2, 1}, app.RegFmtHex, app.RegFmtBin)
	click(0)
	click(2)
	check("hide all", [3]int{1, 0, 2}, app.RegFmtHex, app.RegFmtDec, app.RegFmtBin)

	ts.shell.regCols = newRegColumns()
	gtx := newTestLayoutContext(&ts.ops, &ts.router, 1280, 800)
	regs := []debug.RegisterEntry{{Name: "RAX", Value: 1 << 63}}
	full := ts.shell.fitRegColumns(gtx, regs, 1<<20)
	tight := ts.shell.fitRegColumns(gtx, regs, full.w[0]+full.w[1]+2*full.gap+40)
	assert.Equal(t, full.w[0], tight.w[0], "tight widths = %v, want %v", tight.w, full.w)
	assert.Equal(t, full.w[1], tight.w[1], "tight widths = %v, want %v", tight.w, full.w)
	assert.Zero(t, full.w[regColumnBin], "hidden BIN reserves no width")
	assert.Zero(t, tight.w[regColumnBin], "hidden BIN reserves no width")
}

func TestDimHexPrefixRunes(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"0x0000000000000000", 17},
		{"0x0000000000000042", 16},
		{"0x00000000 00000000", 18},
		{"0x00000000 00000042", 17},
		{"0x00007FFF FFFFE042", 6},
		{"0xFFFFFFFFFFFFFFFF", 2},
		{"12345", 0},
		{"0x", 0},
	} {
		assert.Equal(t, tc.want, dimHexPrefixRunes(tc.in), "dimHexPrefixRunes(%q)", tc.in)
	}
}

func TestRegisterHeaderFormatChipsAndZeroHiddenWidth(t *testing.T) {
	ts := newTestShell(t, nil)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{
		Line: 1,
		RIP:  0x401000,
		Registers: []debug.RegisterEntry{
			{Name: "RAX", Value: 0x42},
			{Name: "RIP", Value: 0x401000},
		},
	})
	ts.settle()
	// Format toggle chips live in the REGISTERS header row (same vertical band as REGISTERS and its Copy button on wide screens).
	nodes := map[input.SemanticID]input.SemanticNode{}
	var regLabel, regCopy image.Rectangle
	for _, n := range ts.router.AppendSemantics(nil) {
		nodes[n.ID] = n
		if n.Desc.Label == "REGISTERS" {
			regLabel = n.Desc.Bounds
		}
	}
	for _, n := range nodes {
		if n.Desc.Label != "Copy" {
			continue
		}
		target := n
		for target.ID != 0 && target.Desc.Gestures&input.ClickGesture == 0 {
			target = nodes[target.ParentID]
		}
		if target.ID != 0 && (regCopy.Empty() || target.Desc.Bounds.Min.Y < regCopy.Min.Y) {
			regCopy = target.Desc.Bounds
		}
	}
	require.False(t, regLabel.Empty(), "REGISTERS label not found")
	require.False(t, regCopy.Empty(), "REGISTERS Copy button not found")
	regCopyCenterY := regCopy.Min.Y + regCopy.Dy()/2
	assert.Less(t, regLabel.Min.Y, regCopy.Max.Y, "REGISTERS shares title row with Copy")
	for _, chip := range []string{"HEX", "DEC", "BIN"} {
		b := ts.lastBounds(chip)
		assert.InDelta(t, regCopyCenterY, b.Min.Y+b.Dy()/2, 2, "%s chip shares REGISTERS title row", chip)
	}

	// Toggle BIN on and back off through header chip.
	ts.shell.regCols.btns[regColumnBin].Click()
	ts.settle()
	assert.False(t, ts.shell.regCols.hidden[regColumnBin])
	ts.shell.regCols.btns[regColumnBin].Click()
	ts.settle()
	assert.True(t, ts.shell.regCols.hidden[regColumnBin])

	// Edit RAX stays focusable and clickable even when resting cue is hidden.
	ts.focus(&ts.shell.regEditBtns[0])
	ts.settle()
	assert.True(t, ts.focused(&ts.shell.regEditBtns[0]))
	ts.shell.regEditBtns[0].Click()
	ts.settle()
	assert.Equal(t, 0, ts.shell.regEditIdx)
}

func TestHiddenRegisterColumnShowsNoValues(t *testing.T) {
	ts := newTestShell(t, nil)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000, Registers: []debug.RegisterEntry{
		{Name: "RAX", Value: 0xb7, PrevValue: 0xa5, Changed: true},
	}})
	ts.settle()
	for col, mode := range regColumnModes {
		for _, hidden := range []bool{true, false} {
			if ts.shell.regCols.hidden[col] != hidden {
				ts.shell.regCols.btns[col].Click()
				ts.settle()
			}
			got := labels(&ts.router)
			for _, v := range []uint64{0xb7, 0xa5} {
				assert.Equal(t, !hidden, slices.Contains(got, regColumnText(col, v)), "%s value of %#x, hidden = %v", mode, v, hidden)
			}
		}
	}

	gtx := newTestLayoutContext(&ts.ops, &ts.router, 1280, 800)
	ts.shell.regCols = newRegColumns()
	small := ts.shell.fitRegColumns(gtx, []debug.RegisterEntry{{Value: 0}}, 1<<20)
	large := ts.shell.fitRegColumns(gtx, []debug.RegisterEntry{{Value: 1 << 63}}, 1<<20)
	assert.Zero(t, small.w[regColumnBin], "a hidden column reserves no width")
	assert.Zero(t, large.w[regColumnBin], "a hidden column reserves no width")
}

// assertWholeButtons checks that no labeled button is cut or wrapped at w×h: each
// is as large there as in a wide window.
func assertWholeButtons(t *testing.T, ts *testShell, w, h int, names ...string) {
	t.Helper()
	ts.w, ts.h = 2560, 1080
	ts.settle()
	want := map[string]image.Point{}
	for _, n := range names {
		want[n] = ts.lastBounds(n).Size()
	}
	ts.w, ts.h = w, h
	ts.settle()
	for _, n := range names {
		b := ts.lastBounds(n)
		assert.InDelta(t, want[n].X, b.Dx(), 2, "%dx%d: width of %s", w, h, n)
		assert.InDelta(t, want[n].Y, b.Dy(), 2, "%dx%d: height of %s", w, h, n)
		assert.True(t, b.In(image.Rect(0, 0, w, h)), "%dx%d: %s at %v is outside the window", w, h, n, b)
	}
}

func TestSidebarTabsAreWhole(t *testing.T) {
	ts := newTestShell(t, nil)
	assertWholeButtons(t, ts, 1280, 800, "Files", "Outline", "Search")
	assert.Equal(t, ts.lastBounds("Files").Min.Y, ts.lastBounds("Search").Min.Y, "one line at the default size")
	// A narrow sidebar has smaller, wrapped buttons, so only their place is checked.
	ts.w, ts.h = 860, 540
	ts.settle()
	window := image.Rect(0, 0, 860, 540)
	for _, n := range []string{"Files", "Outline", "Search"} {
		b := ts.lastBounds(n)
		assert.Positive(t, b.Dx(), "860x540: %s should have positive width", n)
		assert.True(t, b.In(window), "860x540: %s at %v is outside the window", n, b)
	}
}

func TestLowerInspectorTabsFitAt130Scale(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) {
		c.Accessibility.UIScale = 1.3
	})
	ts.w, ts.h = 1517, 1020
	ts.settle()
	sh := ts.shell
	got := labels(&ts.router)
	for _, want := range []string{"Stack", "Memory", "SIMD", "Watch", "More"} {
		assert.Contains(t, got, want, "missing %q at 1517x1020 @ 1.3 scale", want)
	}
	assert.False(t, sh.tabsHiddenLeft, "nothing hidden on left at 1517x1020 @ 1.3")
	assert.False(t, sh.tabsHiddenRight, "nothing hidden on right at 1517x1020 @ 1.3")

	// The arrows must not keep themselves on screen by the room they take.
	sh.tabsHiddenLeft, sh.tabsHiddenRight = true, true
	ts.settle()
	assert.False(t, sh.tabsHiddenLeft || sh.tabsHiddenRight, "arrows with every tab in view")
}

func TestExplorerActionsAreWhole(t *testing.T) {
	ts := newTestShell(t, nil)
	// Without a folder, the empty tree has an Open Folder button of its own.
	ts.ctrl.OpenFolder(t.TempDir())
	waitUntilTrue(t, "folder open", func() bool { return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	assertWholeButtons(t, ts, 1280, 800, "Open Folder", "Open File", "New File", "Refresh")
	assertWholeButtons(t, ts, 860, 540, "Open Folder", "Open File", "New File", "Refresh")
}

func TestFlagPillsAreWhole(t *testing.T) {
	ts := newTestShell(t, nil)
	var flags []debug.FlagEntry
	for _, n := range []string{"CF", "PF", "AF", "ZF", "SF", "DF", "OF"} {
		flags = append(flags, debug.FlagEntry{Name: n})
	}
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000, Flags: flags})
	ts.w, ts.h = 860, 540
	ts.settle()
	window := image.Rect(0, 0, 860, 540)
	cf := ts.lastBounds("CF=0")
	for _, name := range []string{"CF=0", "SF=0", "DF=0", "OF=0"} {
		b := ts.lastBounds(name)
		assert.True(t, b.In(window), "860x540: %s at %v is outside the window", name, b)
		assert.Positive(t, b.Dx(), "860x540: %s has positive width", name)
		assert.Equal(t, cf.Dy(), b.Dy(), "860x540: %s shares tile height", name)
		assert.Equal(t, cf.Min.Y, b.Min.Y, "860x540: %s stays on one row", name)
	}
}

func TestInspectorTabArrows(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.settle()
	sh := ts.shell
	has := func(l string) bool { return slices.Contains(labels(&ts.router), l) }

	// At standard 1280x800 all 4 pinned primary tabs + More fit without scroll arrows.
	for _, want := range []string{"Stack", "Memory", "SIMD", "Watch", "More"} {
		assert.True(t, has(want), "expected %q in inspector tab bar at 1280x800", want)
	}
	assert.False(t, sh.tabsHiddenLeft, "nothing hidden on left at 1280x800")
	assert.False(t, sh.tabsHiddenRight, "nothing hidden on right at 1280x800")
	assert.False(t, has("Trace"), "Trace should live inside More menu")
	assert.False(t, has("History"), "History should live inside More menu")
	assert.False(t, has("VMMap"), "VMMap should live inside More menu")

	// Opening More shows overflow tabs without scrolling; Escape dismisses.
	ts.clickLabel("More", 0)
	ts.settle()
	assert.True(t, sh.inspectorMoreMenu.IsOpen(), "More menu did not open")
	for _, want := range []string{"Trace", "History", "VMMap"} {
		assert.True(t, has(want), "More menu missing %q", want)
	}
	ts.press(key.NameEscape, 0)
	ts.settle()
	assert.False(t, sh.inspectorMoreMenu.IsOpen(), "Escape did not close More menu")

	// Selecting Trace from More switches active tab and displays it on the trigger.
	ts.clickLabel("More", 0)
	ts.settle()
	ts.clickLabel("Trace", 0)
	ts.settle()
	assert.Equal(t, inspectorTabTrace, sh.activeInspectorTab, "Trace selection did not switch active tab")
	assert.Equal(t, "Trace", sh.inspectorLabels.moreLabel, "More trigger should name active overflow tab")

	// Return to Stack and check activity badge formatting via cache.
	sh.activeInspectorTab = inspectorTabStack
	sh.inspectorLabels.sync(app.StateSnapshot{
		Watchpoints: []debug.Watchpoint{{ID: 1}},
		Values:      []app.ValueEntry{{Expr: "rax"}},
		Trace:       app.TraceState{Rows: []app.TraceRow{{}, {}}},
		History:     []app.StopHistoryEntry{{}},
	}, inspectorTabStack)
	assert.Equal(t, "Watch (2)", sh.inspectorLabels.watchLabel)
	assert.Equal(t, "Trace (2)", sh.inspectorLabels.traceLabel)
	assert.Equal(t, "History (1)", sh.inspectorLabels.historyLabel)
	assert.Equal(t, "More (3)", sh.inspectorLabels.moreLabel)

	// On narrow/zoomed widths, scroll arrows appear for the pinned tabs and keep keyboard focus.
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = 2 })
	ts.w, ts.h = 1280, 800
	ts.settle()
	require.True(t, sh.tabsHiddenRight, "zoomed narrow inspector should hide pinned tabs on right")
	require.False(t, sh.tabsHiddenLeft, "nothing is hidden on left initially")

	enter := func(btn *widget.Clickable, hidden *bool) {
		ts.focus(btn)
		for range 8 {
			if !*hidden {
				break
			}
			ts.press(key.NameReturn, 0)
			ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
			ts.settle()
		}
		assert.False(t, *hidden, "at the end of the strip")
		assert.True(t, ts.focused(btn), "the arrow lost the focus")
	}
	enter(&sh.btnTabsRight, &sh.tabsHiddenRight)
	assert.True(t, has("Watch"))
	assert.Equal(t, inspectorTabStack, sh.activeInspectorTab, "scrolling chose a tab")
	enter(&sh.btnTabsLeft, &sh.tabsHiddenLeft)
	assert.True(t, has("Stack"))

	ts.clickLabel("More tabs", 0)
	assert.True(t, sh.tabsHiddenLeft, "a click scrolls too")

	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = 1.0 })
	ts.w, ts.h = 2560, 1080
	ts.settle()
	assert.False(t, has("More tabs"), "every pinned tab fits")
	assert.False(t, has("Earlier tabs"), "every pinned tab fits")
}

func TestZebraCommandWithoutButton(t *testing.T) {
	ts := newTestShell(t, nil)
	assert.NotContains(t, labels(&ts.router), "Zebra")
	before := ts.ctrl.Snapshot().ZebraRows
	ts.command(app.CmdToggleZebra)
	assert.NotEqual(t, before, ts.ctrl.Snapshot().ZebraRows)
}
