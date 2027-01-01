package panels

import (
	"fmt"
	"image"
	"path/filepath"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const lastBannerLine = "ZF=0  the result was not zero"

// withBanners adds the crash and flag banners to a stop.
func withBanners(snap *debug.Snapshot) {
	snap.Crash = &debug.CrashInfo{Signal: "SIGSEGV", Summary: "The program read memory it does not own.", Hint: "Check the address in the register."}
	snap.FlagReasons = []debug.FlagReason{
		{Flag: "CF", Insn: "sub rax, rbx", Reason: "the subtraction borrowed"},
		{Flag: "ZF", Insn: "sub rax, rbx", Reason: "the result was not zero"},
	}
}

func flagBanner(snap *debug.Snapshot) {
	snap.FlagReasons = []debug.FlagReason{{Flag: "ZF", Insn: "sub rax, rbx", Reason: "the result was not zero"}}
}

// bannersEnd reports whether the banners above the registers are
// scrolled to their first line, and whether their last one shows.
func (ts *testShell) bannersEnd() (atStart, atEnd bool) {
	pos := ts.shell.regCols.top.list.Position
	return pos.First == 0 && pos.Offset == 0, pos.OffsetLast >= 0
}

// wholeRegRows returns how many register rows show at their full height.
func (ts *testShell) wholeRegRows() int {
	pos := ts.shell.regList.Position
	if pos.Count > 0 && pos.OffsetLast < 0 {
		return pos.Count - 1
	}
	return pos.Count
}

func TestBannersLeaveMemoryRows(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}} {
		for name, banners := range map[string]func(*debug.Snapshot){"flags": flagBanner, "crash": withBanners} {
			t.Run(fmt.Sprintf("%dx%d@%v/%s", tt.w, tt.h, tt.scale, name), func(t *testing.T) {
				ts := memoryShell(t, tt.w, tt.h, tt.scale, banners)
				assert.GreaterOrEqual(t, ts.wholeMemRows(), 2, "whole memory rows")
			})
		}
	}
}

// longRegs fills the registers with addresses, the longest values common in them.
func longRegs(snap *debug.Snapshot) {
	for _, r := range placeholderRegEntries {
		snap.Registers = append(snap.Registers, debug.RegisterEntry{Name: r.Name, Value: 0x7fffffffe000})
	}
	snap.Registers[0].Value = 0x7fffffffe042
}

func changedReg(i int) func(*debug.Snapshot) {
	return func(snap *debug.Snapshot) {
		snap.Registers[i].Changed = true
		snap.Registers[i].PrevValue = 0x7fffffffe043
	}
}

// At rest a short inspector shows a whole register row. At 250% a row with a
// previous value is taller than the column can give it, and shows the whole
// current value.
func TestShortInspectorShowsARegisterRow(t *testing.T) {
	for _, tt := range []struct {
		w, h                int
		scale               float32
		whole, wholeChanged bool // with an unchanged row, and with one that also shows its previous value
		memRows             int
	}{
		{860, 540, 1, true, true, 2},
		{1280, 800, 1, true, true, 2},
		{1280, 800, 1.5, true, true, 2},
		{1280, 800, 2, true, true, 1},
		{1280, 800, 2.5, true, false, 0},
	} {
		for _, c := range []struct {
			name   string
			mutate []func(*debug.Snapshot)
			whole  bool
		}{
			{"plain", []func(*debug.Snapshot){longRegs}, tt.whole},
			{"flags", []func(*debug.Snapshot){longRegs, flagBanner}, tt.whole},
			{"crash", []func(*debug.Snapshot){longRegs, withBanners}, tt.whole},
			{"changed", []func(*debug.Snapshot){longRegs, changedReg(0), withBanners}, tt.wholeChanged},
		} {
			t.Run(fmt.Sprintf("%dx%d@%v/%s", tt.w, tt.h, tt.scale, c.name), func(t *testing.T) {
				ts := memoryShell(t, tt.w, tt.h, tt.scale, c.mutate...)
				if c.whole {
					assert.GreaterOrEqual(t, ts.wholeRegRows(), 1, "whole register rows")
				}
				assert.GreaterOrEqual(t, ts.wholeMemRows(), tt.memRows, "whole memory rows")
				assert.GreaterOrEqual(t, ts.lastBounds("0x00007FFFFFFFE042").Dy(), ts.lineHeight(), "height shown of the value of RAX")
			})
		}
	}
}

// A taller window must not lose the last whole row of either half where the flags
// and banners stop scrolling with the registers.
func TestInspectorKeepsRowsAsTheWindowGrows(t *testing.T) {
	for h := 800; h <= 1100; h += 20 {
		ts := memoryShell(t, 1280, h, 2, longRegs)
		assert.Positive(t, ts.wholeRegRows(), "whole register rows at height %d", h)
		assert.Positive(t, ts.wholeMemRows(), "whole memory rows at height %d", h)
	}
}

// At 250% the previous value of a changed register is below the pane, and
// scrolling the registers brings all of it in.
func TestShortInspectorScrollsToThePreviousValue(t *testing.T) {
	ts := memoryShell(t, 1280, 640, 2.5, longRegs, changedReg(0))
	top := func(label string) int {
		for _, n := range ts.router.AppendSemantics(nil) {
			if n.Desc.Label == label {
				return n.Desc.Bounds.Min.Y
			}
		}
		require.FailNow(t, "not on screen: "+label)
		return 0
	}
	const cur, prev = "0x00007FFFFFFFE042", "0x00007FFFFFFFE043"
	height := top(prev) - top(cur)
	pane := ts.lastBounds("Memory").Min.Y
	require.Greater(t, top(prev)+height, pane, "cut at rest")

	ts.shell.regList.Position.Offset = height
	ts.shell.regList.Position.BeforeEnd = true
	ts.settle()
	assert.LessOrEqual(t, top(prev)+height, pane)
}

// A later register that also shows its previous value is as whole as the first.
func TestShortInspectorFitsTheTallestRow(t *testing.T) {
	for _, scale := range []float32{1.5, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			ts := memoryShell(t, 1280, 800, scale, longRegs, changedReg(3), withBanners)
			ts.shell.regList.ScrollTo(3)
			ts.settle()
			assert.Equal(t, 3, ts.shell.regList.Position.First)
			assert.GreaterOrEqual(t, ts.wholeRegRows(), 1, "whole register rows")
		})
	}
}

// A short pane shows one value column, and its headings choose which.
func TestShortInspectorColumnHeadingsChooseTheColumn(t *testing.T) {
	const hex, dec = "0x00007FFFFFFFE042", "140737488347202"
	wide := memoryShell(t, 1280, 800, 1, longRegs)
	assert.Subset(t, labels(&wide.router), []string{hex, dec}, "both columns at 100%")

	ts := memoryShell(t, 1280, 800, 2, longRegs)
	assert.Contains(t, labels(&ts.router), hex)
	assert.NotContains(t, labels(&ts.router), dec)

	ts.shell.regCols.btns[1].Click()
	ts.settle()
	assert.Contains(t, labels(&ts.router), dec)
	assert.NotContains(t, labels(&ts.router), hex)
	assert.Equal(t, [3]bool{false, false, true}, ts.shell.regCols.hidden, "no column was hidden")

	ts.shell.regCols.btns[1].Click()
	ts.settle()
	assert.Contains(t, labels(&ts.router), hex, "hiding the column on screen shows another")
	assert.True(t, ts.shell.regCols.hidden[1])
}

// assertIdle checks that a settled shell asks for no further frame.
func (ts *testShell) assertIdle() {
	ts.t.Helper()
	frameDueNow(&ts.router) // clears earlier requests
	ts.frame()
	assert.False(ts.t, frameDueNow(&ts.router), "a settled shell asked for another frame")
}

// At 250% the lower pane shows only its tabs until it has the focus. Then it
// takes the room, and gives it back when the registers get the focus. All of it
// by keyboard. The rows below wrap and are cut there, but scroll.
func TestShortInspectorSplitFollowsTheFocus(t *testing.T) {
	ts := memoryShell(t, 1280, 680, 2.5, longRegs, func(snap *debug.Snapshot) {
		for i := range 16 {
			snap.Stack = append(snap.Stack, debug.StackSlot{Offset: 8 * i, Address: 0x7fffffffe000 + uint64(8*i)})
		}
	})
	registers := ts.shell.inspectorSplit.Ratio
	require.Zero(t, ts.shell.memList.Position.Count, "no memory on screen")

	ts.focus(ts.shell.editor)
	cycleTo := func(tag event.Tag) {
		for range panelCount {
			if ts.focused(tag) {
				return
			}
			ts.press(key.NameF6, key.ModShortcut)
			ts.settle()
		}
		require.True(t, ts.focused(tag), "Ctrl+F6 reaches the panel")
	}
	cycleTo(&ts.shell.subFocus)
	require.Positive(t, ts.shell.memList.Position.Count, "memory on screen")
	first := ts.shell.memList.Position
	ts.press(key.NameDownArrow, 0)
	ts.settle()
	assert.NotEqual(t, first, ts.shell.memList.Position, "the memory scrolls")
	ts.assertIdle()

	ts.shell.activeInspectorTab = inspectorTabStack
	ts.settle()
	pos := ts.shell.stackList.Position
	assert.Positive(t, pos.Count, "stack on screen")
	ts.press(key.NameDownArrow, 0)
	ts.settle()
	assert.NotEqual(t, pos, ts.shell.stackList.Position, "the stack scrolls")

	lower := ts.shell.inspectorSplit.Ratio
	ts.focus(ts.shell.editor)
	ts.settle()
	assert.InDelta(t, lower, ts.shell.inspectorSplit.Ratio, 1e-6, "focus elsewhere leaves the divider")

	cycleTo(&ts.shell.regFocus)
	assert.InDelta(t, registers, ts.shell.inspectorSplit.Ratio, 1e-6)
	assert.GreaterOrEqual(t, ts.wholeRegRows(), 1, "whole register rows")
	ts.assertIdle()
}

// A click in the lower pane does what focus does, but the divider waits for the
// button to lift so that the click lands where it was aimed.
func TestShortInspectorSplitFollowsAClick(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2.5, longRegs)
	registers := ts.shell.inspectorSplit.Ratio
	require.Zero(t, ts.shell.inspectorTabs.Position.First-int(inspectorTabMemory), "the strip starts at Memory")
	at := center(ts.lastBounds("More tabs"))
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	for range 4 {
		ts.frame()
	}
	assert.InDelta(t, registers, ts.shell.inspectorSplit.Ratio, 1e-6, "still while the button is down")
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	ts.settle()
	assert.Greater(t, ts.shell.inspectorTabs.Position.First, int(inspectorTabMemory), "the click landed")
	assert.Less(t, ts.shell.inspectorSplit.Ratio, registers, "the lower pane took the room")
	ts.assertIdle()
}

// At 250% a row is taller than its pane, and the keys reach all of it.
func TestShortInspectorKeysReadTallRows(t *testing.T) {
	ts := memoryShell(t, 1280, 760, 2.5, longRegs, changedReg(0), func(snap *debug.Snapshot) {
		for i := range 16 {
			snap.Stack = append(snap.Stack, debug.StackSlot{Offset: 8 * i, Address: 0x7fffffffe000 + uint64(8*i)})
		}
	})
	top := func(label string) int {
		for _, n := range ts.router.AppendSemantics(nil) {
			if n.Desc.Label == label {
				return n.Desc.Bounds.Min.Y
			}
		}
		require.FailNow(t, "not on screen: "+label)
		return 0
	}
	const cur, prev = "0x00007FFFFFFFE042", "0x00007FFFFFFFE043"
	start, height := top(cur), top(prev)-top(cur)
	pane := ts.lastBounds("Memory").Min.Y

	ts.focus(&ts.shell.regFocus)
	for range 10 {
		if top(prev)+height <= pane {
			break
		}
		ts.press(key.NameDownArrow, 0)
		ts.settle()
	}
	assert.LessOrEqual(t, top(prev)+height, pane, "the end of the previous value")
	assert.GreaterOrEqual(t, top(prev), start, "the start of the previous value")

	ts.shell.activeInspectorTab = inspectorTabStack
	ts.focus(&ts.shell.subFocus)
	list := &ts.shell.stackList.Position
	require.Negative(t, list.OffsetLast, "the first row is cut")
	for range 20 {
		if list.Count > 1 || list.OffsetLast >= 0 {
			break
		}
		ts.press(key.NameDownArrow, 0)
		ts.settle()
	}
	assert.Zero(t, list.First, "no part of the first row was skipped")
	assert.True(t, list.Count > 1 || list.OffsetLast >= 0, "the bottom of the first row")
}

// A button of a row counts as its half.
func TestShortInspectorSplitFollowsRowButtons(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2.5, longRegs)
	registers := ts.shell.inspectorSplit.Ratio
	ts.focus(&ts.shell.btnMemWrite)
	ts.settle()
	lower := ts.shell.inspectorSplit.Ratio
	assert.Less(t, lower, registers, "a memory button")
	ts.focus(&ts.shell.regValRows[0])
	ts.settle()
	assert.InDelta(t, registers, ts.shell.inspectorSplit.Ratio, 1e-6, "a register's value")
}

// With the lower pane focused, a click on what is left of the registers brings
// them back: on the strip above them, and on their rows, also after Tab left the
// registers for a button of the lower pane.
func TestShortInspectorClickReopensTheRegisters(t *testing.T) {
	for name, fromBar := range map[string]float32{"strip": 36, "rows": 5} {
		t.Run(name, func(t *testing.T) {
			ts := memoryShell(t, 1280, 800, 2.5, longRegs)
			registers := ts.shell.inspectorSplit.Ratio
			ts.focus(&ts.shell.regFocus)
			ts.focus(&ts.shell.btnTabMemory)
			ts.settle()
			require.Less(t, ts.shell.inspectorSplit.Ratio, registers)

			// The divider ends just above the tab bar's padding.
			tab := ts.lastBounds("Memory").Min
			at := f32.Pt(float32(tab.X), float32(tab.Y)-10-12-fromBar)
			ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
			ts.frame()
			ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
			ts.settle()
			assert.InDelta(t, registers, ts.shell.inspectorSplit.Ratio, 1e-6)
			ts.assertIdle()
		})
	}
}

// The registers get more than their share only while the column is too short.
func TestShortInspectorSplit(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2.5, longRegs)
	assert.Greater(t, ts.shell.inspectorSplit.Ratio, float32(0.52))
	ts.resize(4000, 2000)
	assert.InDelta(t, 0.52, ts.shell.inspectorSplit.Ratio, 1e-6, "a tall column has the usual split")

	for _, scale := range []float32{1, 2} {
		assert.InDelta(t, 0.52, memoryShell(t, 1280, 800, scale, longRegs).shell.inspectorSplit.Ratio, 1e-6, "at %v", scale)
	}
}

func TestShortInspectorKeepsADraggedDivider(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 2.5}} { // the second one starts from a moved divider
		t.Run(fmt.Sprint(tt.scale), func(t *testing.T) {
			testDraggedDivider(t, tt.w, tt.h, tt.scale)
		})
	}
}

func testDraggedDivider(t *testing.T, w, h int, scale float32) {
	ts := memoryShell(t, w, h, scale, longRegs)
	auto := ts.shell.inspectorSplit.Ratio
	before := ts.lastBounds("Memory").Min
	// The bar ends just above the tab bar's padding.
	grab := f32.Pt(float32(before.X+2), float32(before.Y)-7*scale)
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: grab})
	ts.frame()
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: grab.Sub(f32.Pt(0, 40))})
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: grab.Sub(f32.Pt(0, 40))})
	ts.settle()
	dragged := ts.shell.inspectorSplit.Ratio
	require.Less(t, dragged, auto)

	ts.frame()
	ts.resize(4000, 2000)
	ts.resize(w, h)
	assert.InDelta(t, dragged, ts.shell.inspectorSplit.Ratio, 1e-6)
}

// The measured row heights are remembered for the registers' values, not for
// the slice that holds them.
func TestShortInspectorMeasuresChangedRegisters(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2, longRegs)
	gtx := newTestLayoutContext(&ts.ops, &ts.router, 420, 800)
	tbl := ts.shell.registerTable(gtx, ts.ctrl.Snapshot())
	height := ts.shell.tallestRowHeight(gtx, tbl, false)
	tbl.regs[3].Changed, tbl.regs[3].PrevValue = true, 1
	assert.Greater(t, ts.shell.tallestRowHeight(gtx, tbl, false), height, "a register changed")
	tbl.regs[3].Changed = false
	assert.Equal(t, height, ts.shell.tallestRowHeight(gtx, tbl, false), "and changed back")
}

// The strip of a lesson's callout takes from the registers' pane too.
func TestShortInspectorCountsTheCalloutStrip(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2)
	dir := t.TempDir()
	ts.ctrl.SetTutorialPaths(filepath.Join(dir, "lessons"), filepath.Join(dir, "progress.json"))
	waitUntilTrue(t, "tutorial loaded", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial != nil
	})
	ts.ctrl.StartLesson("first-steps", "registers-arithmetic", "gas")
	waitUntilTrue(t, "lesson active", func() bool {
		ts.frame()
		tut := ts.ctrl.Snapshot().Tutorial
		return tut != nil && tut.Active != nil
	})
	ts.shell.openLearn()
	ts.settle()
	require.Contains(t, labels(&ts.router), "Step target")
	// Starting a lesson ends the session, so stop again.
	snap := debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fffffffe000}
	longRegs(&snap)
	changedReg(0)(&snap)
	startStoppedWithRichSnap(t, ts, snap)
	ts.settle()
	require.Contains(t, labels(&ts.router), "Step target")
	assert.GreaterOrEqual(t, ts.wholeRegRows(), 1, "whole register rows")
}

func TestBannersLeaveTheLowerPaneAtHighZoom(t *testing.T) {
	for _, scale := range []float32{2, 2.5} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			ts := memoryShell(t, 4000, 2000, scale, withBanners)
			tab := ts.lastBounds("Memory").Dy()
			ts.resize(1280, 800)
			assert.Equal(t, tab, ts.lastBounds("Memory").Dy(), "height of the lower pane's tabs")
		})
	}
}

func TestBannerTextByKeyboardAndWheel(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2}, {1280, 800, 2.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := memoryShell(t, tt.w, tt.h, tt.scale, withBanners)
			check := func(start, end bool, msg string) {
				ts.settle()
				atStart, atEnd := ts.bannersEnd()
				assert.Equal(t, start, atStart, "%s: first line", msg)
				assert.Equal(t, end, atEnd, "%s: last line", msg)
			}
			check(true, false, "at first")

			top := &ts.shell.regCols.top.tag
			ts.focus(top)
			require.True(t, ts.focused(top), "the banners take the focus")
			ts.press(key.NameEnd, 0)
			check(false, true, "End")
			ts.press(key.NameHome, 0)
			check(true, false, "Home")
			for range 100 {
				ts.press(key.NameDownArrow, 0)
			}
			check(false, true, "down arrow")
			ts.press(key.NameHome, 0)
			ts.settle()

			// Just above the registers, and their header when that stays, is in the
			// banners.
			var row image.Point
			title := ts.h
			for _, n := range ts.router.AppendSemantics(nil) {
				switch n.Desc.Label {
				case "RAX":
					row = n.Desc.Bounds.Min
				case "REGISTERS":
					title = n.Desc.Bounds.Min.Y
				}
			}
			y := min(float32(row.Y)-8*tt.scale, float32(title)-12*tt.scale)
			at := f32.Pt(float32(row.X+4), y)
			ts.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, 4000)})
			check(false, true, "wheel")
		})
	}
}

// Tab has to bring a flag button that is scrolled away back into view.
func TestBannerAreaRevealsFocusedFlag(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 2.5, withBanners)
	ts.focus(&ts.shell.regCols.top.tag)
	ts.press(key.NameEnd, 0)
	ts.settle()
	ts.router.MoveFocus(key.FocusForward)
	ts.router.RevealFocus(image.Rect(0, 0, ts.w, ts.h))
	ts.settle()
	require.True(t, ts.focused(&ts.shell.flagBtns[0]), "Tab goes to the first flag")
	ts.assertShown(&ts.shell.flagBtns[0], "CF=0", ts.lastBounds("CF=0").Dy(), "focused flag")
	assert.Positive(t, ts.lastBounds("CF=0").Dy(), "focused flag")
}

func TestBannersAllShowInTallPane(t *testing.T) {
	plain := memoryShell(t, 1280, 800, 1).lastBounds("Memory").Min.Y
	ts := memoryShell(t, 1280, 800, 1, withBanners)
	assert.Greater(t, ts.lastBounds("Memory").Min.Y, plain, "both halves of the split share the cost")
	assert.Contains(t, labels(&ts.router), lastBannerLine)
	assert.Zero(t, ts.shell.regCols.top.list.Position, "the list is not used")
	ts.focus(&ts.shell.flagBtns[6])
	ts.router.MoveFocus(key.FocusForward)
	ts.settle()
	assert.True(t, ts.focused(&ts.shell.regCols.btns[0]), "nothing to scroll, so no Tab stop for the banners")
}

// In a short window the banners take from the registers only: the tabs below
// stay where they are.
func TestBannersDoNotMoveTheLowerPane(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2}, {1280, 800, 2.5}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			plain := memoryShell(t, tt.w, tt.h, tt.scale).lastBounds("Memory")
			assert.Positive(t, plain.Dy(), "the lower pane has height")
			assert.Equal(t, plain, memoryShell(t, tt.w, tt.h, tt.scale, withBanners).lastBounds("Memory"))
		})
	}
}

// The divider below the banners still moves.
func TestInspectorDividerDragsBelowBanners(t *testing.T) {
	ts := memoryShell(t, 860, 540, 1, withBanners)
	before := ts.lastBounds("Memory").Min
	// The bar ends just above the tab bar's padding.
	grab := f32.Pt(float32(before.X+2), float32(before.Y-4-3))
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: grab})
	ts.frame()
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: grab.Sub(f32.Pt(0, 40))})
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: grab.Sub(f32.Pt(0, 40))})
	ts.settle()
	assert.Less(t, ts.lastBounds("Memory").Min.Y, before.Y, "the divider moved up")
}

// A window that grows until the banners stop scrolling leaves no banner region
// to focus, so the focus moves on to the registers below.
func TestBannerFocusMovesToRegistersWhenTheyFit(t *testing.T) {
	ts := memoryShell(t, 860, 540, 1, withBanners)
	ts.focus(&ts.shell.regCols.top.tag)
	require.True(t, ts.focused(&ts.shell.regCols.top.tag), "the banners take the focus")
	ts.resize(1280, 1600)
	assert.True(t, ts.focused(&ts.shell.regFocus), "the registers take the focus")
}

// The column chips sit in the register header, which scrolls with the banners
// in a short column, so Tab has to bring them into view.
func TestShortInspectorRevealsFocusedColumnHeading(t *testing.T) {
	height := memoryShell(t, 4000, 2000, 2).lastBounds("HEX").Dy()
	ts := memoryShell(t, 1280, 720, 2, withBanners)
	hex := &ts.shell.regCols.btns[0]
	ts.focus(&ts.shell.flagBtns[6])
	ts.router.MoveFocus(key.FocusForward)
	ts.router.RevealFocus(image.Rect(0, 0, ts.w, ts.h))
	ts.settle()
	require.True(t, ts.focused(hex), "Tab goes from the last flag to HEX")
	ts.assertShown(hex, "HEX", height, "focused heading")
}

func TestFlagReasonsBannerHidesMinorFlagsByDefaultAndToggles(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 1, func(snap *debug.Snapshot) {
		snap.FlagReasons = []debug.FlagReason{
			{Flag: "CF", Insn: "add rbx, 4", Set: false, Reason: "no carry"},
			{Flag: "PF", Insn: "add rbx, 4", Set: false, Reason: "odd parity"},
			{Flag: "AF", Insn: "add rbx, 4", Set: true, Reason: "half carry"},
			{Flag: "SF", Insn: "add rbx, 4", Set: false, Reason: "positive"},
		}
	})
	got := labels(&ts.router)
	assert.Contains(t, got, "CF=0  no carry")
	assert.Contains(t, got, "SF=0  positive")
	assert.Contains(t, got, "+ PF/AF")
	assert.NotContains(t, got, "PF=0  odd parity")
	assert.NotContains(t, got, "AF=1  half carry")

	ts.shell.btnToggleMinorFlags.Click()
	ts.settle()
	got = labels(&ts.router)
	assert.Contains(t, got, "Hide PF/AF")
	assert.Contains(t, got, "PF=0  odd parity")
	assert.Contains(t, got, "AF=1  half carry")

	ts.shell.btnToggleMinorFlags.Click()
	ts.settle()
	got = labels(&ts.router)
	assert.Contains(t, got, "+ PF/AF")
	assert.NotContains(t, got, "PF=0  odd parity")

	// Minor-only stop renders a compact header row with the toggle.
	tsMinor := memoryShell(t, 1280, 800, 1, func(snap *debug.Snapshot) {
		snap.FlagReasons = []debug.FlagReason{
			{Flag: "PF", Insn: "add rax, 1", Set: true, Reason: "even parity"},
		}
	})
	gotMinor := labels(&tsMinor.router)
	assert.Contains(t, gotMinor, "+ PF")
	assert.NotContains(t, gotMinor, "PF=1  even parity")
}

// RIP stays on screen while the other registers scroll, and keeps one line.
func TestRIPStaysBelowTheRegisters(t *testing.T) {
	ts := memoryShell(t, 1520, 1020, 1.3, longRegs, func(d *debug.Snapshot) {
		rip := &d.Registers[len(d.Registers)-1]
		require.Equal(t, "RIP", rip.Name)
		rip.PrevValue, rip.Changed = rip.Value-1, true
	})
	s := ts.shell
	require.Positive(t, s.regList.Position.Count)
	require.Less(t, s.regList.Position.Count, len(s.ctrl.Snapshot().Debug.Registers)-1, "the list scrolls")
	rip := func() image.Rectangle {
		i := len(s.ctrl.Snapshot().Debug.Registers) - 1
		return ts.lastBounds(fmt.Sprintf("0x%016X", s.ctrl.Snapshot().Debug.Registers[i].Value))
	}
	at := rip()
	assert.GreaterOrEqual(t, at.Dy(), ts.lineHeight())
	assert.LessOrEqual(t, at.Max.Y, ts.lastBounds("Memory").Min.Y)

	s.regList.Position = layout.Position{First: 6, BeforeEnd: true}
	ts.settle()
	assert.Equal(t, at, rip(), "scrolling the others leaves it in place")
}
