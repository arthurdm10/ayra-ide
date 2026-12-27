package panels

import (
	"fmt"
	"slices"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// liveSnap is a stop at rip inside a window of 40 one-byte instructions from 0x401000.
func liveSnap(rip uint64) debug.Snapshot {
	snap := debug.Snapshot{Line: 1, RIP: rip}
	for i := range uint64(40) {
		snap.Disasm = append(snap.Disasm, debug.DisasmLine{Address: 0x401000 + i, Opcodes: "90", Text: "nop"})
	}
	return snap
}

// liveShell shows the live disassembly of a session stopped at 0x401005.
func liveShell(t testing.TB) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.shell.activeInspectorTab = inspectorTabDisasm
	startStoppedWithRichSnap(t, ts, liveSnap(0x401005))
	ts.frame()
	return ts
}

func wantLive(t *testing.T, ts *testShell, addr uint64) {
	t.Helper()
	snap := ts.ctrl.Snapshot()
	i, ok := ts.shell.liveSelected(snap)
	require.True(t, ok, "nothing selected, want 0x%x", addr)
	require.Equal(t, addr, snap.Debug.Disasm[i].Address, "selected")
}

// selectLive clicks the row of addr.
func selectLive(t *testing.T, ts *testShell, addr uint64) {
	t.Helper()
	i := slices.IndexFunc(ts.ctrl.Snapshot().Debug.Disasm, func(l debug.DisasmLine) bool { return l.Address == addr })
	ts.shell.disasmRows[i].Click()
	ts.frame()
	ts.frame()
	wantLive(t, ts, addr)
}

// refreshStop re-reads the current stop, as a syntax change does.
func refreshStop(t *testing.T, ts *testShell, snap debug.Snapshot) {
	t.Helper()
	snap.StopReason = "refresh"
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
	waitUntilTrue(t, "refreshed window", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().Debug.Disasm) == len(snap.Disasm)
	})
}

func TestLiveSelectionStartsAtCurrentInstruction(t *testing.T) {
	wantLive(t, liveShell(t), 0x401005)
}

func TestLiveSelectionByClickAndArrows(t *testing.T) {
	ts := liveShell(t)
	s := ts.shell
	selectLive(t, ts, 0x401007)
	require.True(t, ts.focused(&s.subFocus), "a row click does not focus the panel")
	ts.press(key.NameDownArrow, 0)
	wantLive(t, ts, 0x401008)
	ts.press(key.NameUpArrow, 0)
	ts.press(key.NameUpArrow, 0)
	wantLive(t, ts, 0x401006)
	for range 60 {
		ts.press(key.NameDownArrow, 0)
	}
	ts.frame()
	wantLive(t, ts, 0x401027)
	pos := s.disasmList.Position
	require.GreaterOrEqual(t, pos.First+pos.Count, 40, "selection off screen: %+v", pos)
	ts.press(key.NameReturn, 0)
	wantLive(t, ts, 0x401027)
	require.Equal(t, app.DebugStopped, ts.ctrl.Snapshot().DebugState, "Enter changed the state")
}

func TestLiveSelectionFollowsEachStop(t *testing.T) {
	ts := liveShell(t)
	selectLive(t, ts, 0x401007)
	n := len(ts.ctrl.Snapshot().History)
	pushStop(t, ts, liveSnap(0x401005), n+1) // a loop: the same address again
	ts.frame()
	wantLive(t, ts, 0x401005)
}

func TestLiveSelectionSurvivesRefresh(t *testing.T) {
	ts := liveShell(t)
	selectLive(t, ts, 0x401007)
	snap := liveSnap(0x401005)
	snap.Disasm = snap.Disasm[1:]
	refreshStop(t, ts, snap)
	wantLive(t, ts, 0x401007)

	snap.Disasm = snap.Disasm[10:]
	refreshStop(t, ts, snap)
	i, ok := ts.shell.liveSelected(ts.ctrl.Snapshot())
	require.False(t, ok, "row %d selected after its address left the window", i)
}

func TestLiveSelectionFollowsHistory(t *testing.T) {
	ts := liveShell(t)
	pushStop(t, ts, liveSnap(0x401009), len(ts.ctrl.Snapshot().History)+1)
	ts.frame()
	run := func(id app.CommandID) {
		ts.ops.Reset()
		ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), id, ts.ctrl.Snapshot())
		ts.frame()
	}
	run(app.CmdHistoryBack)
	wantLive(t, ts, 0x401005)
	run(app.CmdHistoryLive)
	wantLive(t, ts, 0x401009)
}

func TestLiveRowButtonsSelectTheirRow(t *testing.T) {
	ts := liveShell(t)
	s := ts.shell
	s.disasmBPRows[3].Click()
	ts.frame()
	ts.frame()
	wantLive(t, ts, 0x401003)
	require.Contains(t, ts.ctrl.Snapshot().Debug.BreakpointAddrs, uint64(0x401003), "breakpoints")
	s.disasmAddrRows[4].Click()
	ts.frame()
	ts.frame()
	wantLive(t, ts, 0x401004)
	require.Equal(t, inspectorTabMemory, s.activeInspectorTab, "tab %d, want Memory", s.activeInspectorTab)
}

func TestLiveRowMarks(t *testing.T) {
	ts := liveShell(t)
	l := labels(&ts.router)
	for _, want := range []string{"›", "Current instruction", fmt.Sprintf("0x%x  ", 0x401005)} {
		assert.Contains(t, l, want, "no %q in %q", want, l)
	}
}
