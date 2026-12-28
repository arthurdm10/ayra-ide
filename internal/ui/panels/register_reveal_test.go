package panels

import (
	"fmt"
	"slices"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/font"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pxPerDps are the metrics of real desktops at common UI scales.
var pxPerDps = []float32{1, 1.25, 2, 2.5, 3.125}

// shortShell is stopped in a window whose inspector is as short as that of a
// 1280×800 one at 200%, whatever the metric. Above the largest ui_scale the
// desktop's own scaling makes up the rest.
func shortShell(t *testing.T, pxPerDp float32) *testShell {
	ui := min(pxPerDp, 2.5)
	ts := memoryShell(t, int(640*pxPerDp), int(400*pxPerDp), ui, longRegs)
	if ui < pxPerDp {
		ts.desktop = pxPerDp / ui
		ts.settle()
	}
	return ts
}

func regIndex(name string) int {
	return slices.IndexFunc(placeholderRegEntries, func(r debug.RegisterEntry) bool { return r.Name == name })
}

// changedValue is the new value stop gives the register name, unlike any other.
func changedValue(name string) uint64 { return 0x1000 + uint64(regIndex(name)) }

func changedLabel(name string) string { return fmt.Sprintf("0x%016X", changedValue(name)) }

// stop delivers the next debugger stop, in which the named registers changed.
func (ts *testShell) stop(changed ...string) {
	ts.t.Helper()
	snap := debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fffffffe000}
	for _, f := range placeholderFlagEntries {
		snap.Flags = append(snap.Flags, debug.FlagEntry{Name: f.Name})
	}
	longRegs(&snap)
	for _, name := range changed {
		r := &snap.Registers[regIndex(name)]
		r.Changed, r.Value, r.PrevValue = true, changedValue(name), 1
	}
	seq := ts.ctrl.Snapshot().StopSeq
	ts.dbg.mu.Lock()
	ch := ts.dbg.events
	ts.dbg.mu.Unlock()
	require.NotNil(ts.t, ch)
	ch <- debug.Event{Kind: debug.EventStopped, Snapshot: snap}
	waitUntilTrue(ts.t, "next stop", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().StopSeq > seq
	})
	ts.settle()
}

// lineHeight returns the height of one line of a register value.
func (ts *testShell) lineHeight() int {
	var ops op.Ops
	gtx := newTestLayoutContext(&ops, &ts.router, 1<<20, 1<<20)
	m := ts.scale() * max(ts.desktop, 1)
	gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = m, m
	gtx.Constraints.Min.X = 0
	return ts.shell.th.Label(config.SectionRegisters, font.Bold, "0").Layout(gtx).Size.Y
}

// rowWhole reports whether the value of the changed register name and the value
// before it are both laid out in full above the lower pane.
func (ts *testShell) rowWhole(name string) bool {
	line := ts.lineHeight()
	var nameTop, top int
	var prevs []int
	for _, n := range ts.router.AppendSemantics(nil) {
		b := n.Desc.Bounds
		switch n.Desc.Label {
		case name:
			nameTop = b.Min.Y
		case changedLabel(name):
			top = b.Min.Y
		case "0x0000000000000001":
			prevs = append(prevs, b.Min.Y)
		}
	}
	prevs = slices.DeleteFunc(prevs, func(y int) bool { return y <= top })
	if nameTop == 0 || top == 0 || len(prevs) == 0 {
		return false
	}
	return ts.lastBounds(changedLabel(name)).Dy() >= line &&
		slices.Min(prevs)+line <= ts.lastBounds("Memory").Min.Y
}

// A short pane fits a 64-bit value on one line beside its edit pencil, which
// keeps its size.
func TestShortInspectorValueFitsOneLine(t *testing.T) {
	for _, m := range pxPerDps {
		t.Run(fmt.Sprint(m), func(t *testing.T) {
			ts := shortShell(t, m)
			require.True(t, ts.shell.regCols.compact)
			assert.Equal(t, ts.lineHeight(), ts.lastBounds("0x00007FFFFFFFE042").Dy(), "one line")
			pencil := ts.lastBounds("Edit RAX")
			icon := int(float32(ts.shell.th.Section(config.SectionRegisters).Size) * m)
			assert.InDelta(t, float32(icon)+6*m, float32(pencil.Dx()), 2, "width of the hit target")
			assert.InDelta(t, icon, pencil.Dy(), 1, "height of the hit target")
		})
	}
}

// A changed row whose wrapped lines were cut by a few pixels now fits.
func TestShortInspectorShowsTheWholeChangedRow(t *testing.T) {
	ts := memoryShell(t, 1600, 820, 2.5, longRegs, changedReg(0))
	assert.GreaterOrEqual(t, ts.shell.regList.Position.OffsetLast, 0, "pixels of the row below the pane")
}

// A stop that changes a register out of a short inspector's view scrolls to it,
// to the first of several, and not for RIP.
func TestShortInspectorRevealsTheChangedRegister(t *testing.T) {
	for _, m := range pxPerDps {
		t.Run(fmt.Sprint(m), func(t *testing.T) {
			ts := shortShell(t, m)

			ts.stop("RBX", "RIP")
			assert.True(t, ts.rowWhole("RBX"), "the register below")
			ts.stop("R12", "R14", "RIP")
			assert.True(t, ts.rowWhole("R12"), "the first of two far below")
			ts.stop("RCX")
			assert.True(t, ts.rowWhole("RCX"), "one above")

			pos := ts.shell.regList.Position
			ts.stop("RIP")
			assert.Equal(t, pos.First, ts.shell.regList.Position.First, "RIP alone")
			assert.Equal(t, pos.Offset, ts.shell.regList.Position.Offset, "RIP alone")
		})
	}
}

func TestShortInspectorRevealsOnlyOnce(t *testing.T) {
	ts := shortShell(t, 2)
	ts.stop("R12")
	require.True(t, ts.rowWhole("R12"))
	ts.shell.regList.ScrollTo(0)
	ts.settle()
	assert.Zero(t, ts.shell.regList.Position.First, "the user's scrolling stands")
	ts.assertIdle()
}

// A changed row already whole on screen keeps the list where it is.
func TestShortInspectorKeepsAVisibleChange(t *testing.T) {
	ts := shortShell(t, 2)
	ts.stop("R12")
	require.True(t, ts.rowWhole("R12"))
	pos := ts.shell.regList.Position
	ts.stop("RBX", "R12")
	assert.True(t, ts.rowWhole("R12"), "it stays, though RBX comes first")
	assert.Equal(t, pos.First, ts.shell.regList.Position.First)
	assert.Equal(t, pos.Offset, ts.shell.regList.Position.Offset)
}

func TestShortInspectorDoesNotMoveAListInUse(t *testing.T) {
	t.Run("focused value", func(t *testing.T) {
		ts := shortShell(t, 2)
		ts.focus(&ts.shell.regValRows[0])
		require.True(t, ts.focused(&ts.shell.regValRows[0]))
		ts.stop("R12")
		assert.Zero(t, ts.shell.regList.Position.First)
		assert.True(t, ts.focused(&ts.shell.regValRows[0]))
	})
	t.Run("editing", func(t *testing.T) {
		ts := shortShell(t, 2)
		ts.shell.regEditBtns[0].Click()
		ts.settle()
		require.Zero(t, ts.shell.regEditIdx)
		ts.focus(ts.shell.editor) // the field is still open
		ts.stop("R12")
		assert.Zero(t, ts.shell.regList.Position.First)
	})
}

// With room for many rows the list stays where the user has it.
func TestTallInspectorDoesNotScrollToChanges(t *testing.T) {
	ts := memoryShell(t, 1280, 800, 1, longRegs)
	ts.stop("R15")
	assert.Zero(t, ts.shell.regList.Position.First)
	assert.Zero(t, ts.shell.regList.Position.Offset)
}

// Looking at a past stop shows its changes too, and so does coming back.
func TestShortInspectorRevealsChangesInHistory(t *testing.T) {
	ts := shortShell(t, 2)
	ts.stop("R12")
	ts.stop("RBX")
	require.True(t, ts.rowWhole("RBX"))
	ts.ctrl.HistoryStepBack()
	ts.settle()
	assert.True(t, ts.rowWhole("R12"), "the past stop")
	ts.ctrl.HistoryReturnToLive()
	ts.settle()
	assert.True(t, ts.rowWhole("RBX"), "the live one again")
}
