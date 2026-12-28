package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
)

// setTrace traces 1-based line of the active tab and fails on an error.
func setTrace(t *testing.T, ctrl *Controller, line int, columns string, skip int) TraceState {
	t.Helper()
	id := ctrl.Snapshot().ActiveTabID
	require.NoError(t, ctrl.TraceLine(throughSrc, activeTab(ctrl), TraceSpec{DocID: id, Line: line, Columns: columns, Skip: skip}), "TraceLine(%d, %q)", line, columns)
	return ctrl.Snapshot().Trace
}

func sendHit(dbg *fakeDebugEngine, id uint32, values ...uint64) {
	dbg.send(debug.Event{Kind: debug.EventTrace, Trace: debug.TraceHit{ID: id, Values: values}})
}

func traceBPs(bps []debug.Breakpoint) []debug.Breakpoint {
	return slices.DeleteFunc(bps, func(bp debug.Breakpoint) bool { return bp.TraceID == 0 })
}

// startTraced starts a trace on line 6 with no session and returns once the
// program runs past its entry stop.
func startTraced(t *testing.T, columns string, skip int) (*Controller, *fakeDebugEngine) {
	t.Helper()
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	setTrace(t, ctrl, 6, columns, skip)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == 1 })
	return ctrl, dbg
}

func waitRows(t *testing.T, ctrl *Controller, n int) []TraceRow {
	t.Helper()
	waitUntil(t, 5*time.Second, "trace rows", func() bool { return len(ctrl.Snapshot().Trace.Rows) >= n })
	rows := ctrl.Snapshot().Trace.Rows
	require.Len(t, rows, n, "%d rows, want %d", len(rows), n)
	return rows
}

func TestTraceLineStartsAndContinues(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	tr := setTrace(t, ctrl, 4, "rax, ZF", 2) // the _start: label
	assert.Equal(t, 5, tr.Spec.Line, "trace line = %d, want 5, the instruction after the label", tr.Spec.Line)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	got := traceBPs(dbg.getLastSpec().Breakpoints)
	if assert.Len(t, got, 1, "launch traces") {
		assert.Equal(t, 5, got[0].Line, "launch traces")
		assert.Equal(t, 2, got[0].IgnoreCount, "launch traces")
		assert.Equal(t, tr.ID, got[0].TraceID, "launch traces")
		assert.Equal(t, "(long)$rax\n$eflags>>6&1", got[0].TraceExprs, "launch traces")
	}
	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == 1 })
	// Only the entry stop is passed; a later one is the user's.
	sendStop(dbg, 6)
	waitStopped(t, ctrl)
	time.Sleep(50 * time.Millisecond)
	n := dbg.countCalls("continue")
	assert.Equal(t, 1, n, "%d continues, want 1", n)
}

func TestTraceLineInLiveSessionDoesNotResume(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	ctrl.StartDebug(throughSrc, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	sendEntry(dbg, 5)
	waitStopped(t, ctrl)

	setTrace(t, ctrl, 6, "rax", 0)
	waitUntil(t, 2*time.Second, "trace sent", func() bool {
		bps, _ := dbg.lastBreakpoints()
		return len(traceBPs(bps)) == 1
	})
	if assert.Equal(t, 0, dbg.countCalls("continue")) {
		assert.Equal(t, int32(1), dbg.startCalls.Load())
	}
}

func TestTraceRowsNumberedAndKeptAfterExit(t *testing.T) {
	ctrl, dbg := startTraced(t, "rax", 2)
	id := ctrl.Snapshot().Trace.ID
	sendHit(dbg, id, 5)
	sendHit(dbg, id, 8)
	dbg.send(debug.Event{Kind: debug.EventExited})
	waitUntil(t, 2*time.Second, "exit", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })

	rows := waitRows(t, ctrl, 2)
	if assert.Equal(t, 3, rows[0].Hit, "rows = %+v", rows) && assert.Equal(t, 4, rows[1].Hit, "rows = %+v", rows) {
		assert.Equal(t, uint64(5), rows[0].Values[0], "rows = %+v", rows)
		assert.Equal(t, uint64(8), rows[1].Values[0], "rows = %+v", rows)
	}

	ctrl.StartDebug(throughSrc, activeTab(ctrl))
	tr := ctrl.Snapshot().Trace
	assert.Empty(t, tr.Rows, "after a new start")
	assert.NotZero(t, tr.ID, "after a new start")
	assert.Equal(t, "rax", tr.Spec.Columns, "after a new start")
}

func TestTraceStopsAtLimit(t *testing.T) {
	ctrl, dbg := startTraced(t, "rax", 0)
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 6)
	id := ctrl.Snapshot().Trace.ID
	for i := range MaxTraceRows + 1 {
		sendHit(dbg, id, uint64(i))
	}
	waitUntil(t, 5*time.Second, "trace removed", func() bool {
		bps, _ := dbg.lastBreakpoints()
		return ctrl.Snapshot().Trace.Full && len(bps) == 1 && bps[0].TraceID == 0 && bps[0].Line == 7
	})
	// The extra hit has been handled once a later event has.
	sendStop(dbg, 7)
	waitStopped(t, ctrl)
	rows := ctrl.Snapshot().Trace.Rows
	if assert.Len(t, rows, MaxTraceRows) {
		assert.Equal(t, uint64(MaxTraceRows-1), rows[MaxTraceRows-1].Values[0])
	}
}

func TestTraceDropsHitsOfReplacedTrace(t *testing.T) {
	ctrl, dbg := startTraced(t, "rax", 0)
	old := ctrl.Snapshot().Trace.ID
	sendHit(dbg, old, 1)
	waitRows(t, ctrl, 1)
	cur := setTrace(t, ctrl, 6, "rcx", 0).ID
	sendHit(dbg, old, 2)
	sendHit(dbg, cur, 3)
	rows := waitRows(t, ctrl, 1)
	assert.Equal(t, uint64(3), rows[0].Values[0], "rows = %+v, want only the new trace's", rows)
	assert.Equal(t, 1, rows[0].Hit, "rows = %+v, want only the new trace's", rows)
}

// sendTraceFailure is what the engine reports when trace id cannot be evaluated.
func sendTraceFailure(dbg *fakeDebugEngine, id uint32) {
	dbg.send(debug.Event{Kind: debug.EventTrace, Trace: debug.TraceHit{ID: id, Err: `No symbol "nosuch" in current context.`}})
	sendTraceStop(dbg, 6)
}

func sendTraceStop(dbg *fakeDebugEngine, line int) {
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "logpoint-error", Line: line, RIP: 0x401010}})
}

func TestTraceUnreadableKeepsTrace(t *testing.T) {
	ctrl, dbg := startTraced(t, "rcx, [rsi]", 0)
	id := ctrl.Snapshot().Trace.ID
	sendHit(dbg, id, 5, 12)
	sendHit(dbg, id, 4)
	sendTraceStop(dbg, 6)
	waitStopped(t, ctrl)
	tr := ctrl.Snapshot().Trace
	if assert.Len(t, tr.Rows, 2) {
		assert.Len(t, tr.Rows[1].Values, 1)
		assert.Empty(t, tr.Err)
	}
	_, before := dbg.lastBreakpoints()
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 6)
	waitUntil(t, 2*time.Second, "next set", func() bool { _, n := dbg.lastBreakpoints(); return n > before })
	bps, _ := dbg.lastBreakpoints()
	assert.Len(t, traceBPs(bps), 1, "the trace left the set after an unreadable value: %+v", bps)
}

func TestTraceUnknownNameTurnsTraceOff(t *testing.T) {
	ctrl, dbg := startTraced(t, "[nosuch]", 0)
	sendTraceFailure(dbg, ctrl.Snapshot().Trace.ID)
	waitUntil(t, 2*time.Second, "trace off", func() bool {
		bps, n := dbg.lastBreakpoints()
		return n > 0 && len(traceBPs(bps)) == 0
	})
	got, want := ctrl.Snapshot().Trace.Err, `the trace is off: No symbol "nosuch" in current context.`
	assert.Equal(t, want, got, "Err")
	// Another run tries again: the program may have the name now.
	ctrl.StartDebug(throughSrc, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "restart", func() bool { return dbg.startCalls.Load() == 2 })
	bps := dbg.getLastSpec().Breakpoints
	if assert.Len(t, traceBPs(bps), 1, "after a restart: traces %+v, Err", bps) {
		assert.Empty(t, ctrl.Snapshot().Trace.Err, "after a restart: traces %+v, Err", bps)
	}
}

// Only the failing trace is turned off: not its successor, and not a trace on a
// line where some other logpoint fails.
func TestTraceSurvivesFailuresOfOthers(t *testing.T) {
	ctrl, dbg := startTraced(t, "[nosuch]", 0)
	old := ctrl.Snapshot().Trace.ID
	setTrace(t, ctrl, 6, "rcx", 0)
	sendTraceFailure(dbg, old)
	waitStopped(t, ctrl)
	tr := ctrl.Snapshot().Trace
	assert.Empty(t, tr.Err)
	assert.NotEqual(t, old, tr.ID)
	assert.Empty(t, tr.Rows)
}

func TestTraceStartStopsAtEntryBreakpoint(t *testing.T) {
	for name, tc := range map[string]struct {
		opts      BreakpointOptions
		continues int32
	}{
		"plain":    {BreakpointOptions{}, 0},
		"disabled": {BreakpointOptions{Disabled: true}, 1},
		"log":      {BreakpointOptions{LogMessage: "x"}, 1},
		"skip":     {BreakpointOptions{IgnoreCount: 1}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			dbg := &fakeDebugEngine{available: true}
			ctrl := newThroughController(t, dbg)
			require.NoError(t, ctrl.SetBreakpointOptions(ctrl.Snapshot().ActiveTabID, 4, tc.opts))
			setTrace(t, ctrl, 6, "rcx", 0)
			waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
			sendEntry(dbg, 5)
			if tc.continues > 0 {
				waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == 1 })
				return
			}
			waitStopped(t, ctrl)
			time.Sleep(50 * time.Millisecond)
			n := dbg.countCalls("continue")
			assert.Equal(t, 0, n, "%d continues, want the program left at the breakpoint", n)
		})
	}
}

func TestTraceLineRejects(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	ctrl.StartDebug(throughSrc, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	want := setTrace(t, ctrl, 6, "rax", 0)
	id := ctrl.Snapshot().ActiveTabID
	for name, tc := range map[string]struct {
		spec TraceSpec
		want string
	}{
		"bare label":     {TraceSpec{DocID: id, Line: 6, Columns: "counter"}, "[counter]"},
		"negative skip":  {TraceSpec{DocID: id, Line: 6, Columns: "rax", Skip: -1}, "skip"},
		"assignment":     {TraceSpec{DocID: id, Line: 6, Columns: "rax", Condition: "$rcx = 1"}, "=="},
		"open bracket":   {TraceSpec{DocID: id, Line: 6, Columns: "rax", Condition: "($rcx < 1"}, "condition"},
		"no instruction": {TraceSpec{DocID: id, Line: 50, Columns: "rax"}, "no instruction"},
		"closed tab":     {TraceSpec{DocID: "gone.s", Line: 6, Columns: "rax"}, "not open"},
		"too long":       {TraceSpec{DocID: id, Line: 6, Columns: "$" + strings.Repeat("a", 250) + strings.Repeat(",$"+strings.Repeat("a", 250), 4)}, "too long"},
	} {
		err := ctrl.TraceLine(throughSrc, activeTab(ctrl), tc.spec)
		if assert.Error(t, err, "%s", name) {
			assert.Contains(t, err.Error(), tc.want, "%s", name)
		}
	}
	got := ctrl.Snapshot().Trace
	assert.Equal(t, want.ID, got.ID, "trace changed")
	assert.Equal(t, want.Spec, got.Spec, "trace changed")
}

func TestTraceCondition(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID
	require.NoError(t, ctrl.TraceLine(throughSrc, id, TraceSpec{DocID: id, Line: 6, Columns: "rcx", Condition: " $rcx < 3 "}))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	got := traceBPs(dbg.getLastSpec().Breakpoints)
	require.Len(t, got, 1)
	assert.Equal(t, "$rcx < 3", got[0].Condition)
}

// A trace shares its line with a user breakpoint: the refusal says which of the
// two it is about.
func TestTraceRefusedByTheDebugger(t *testing.T) {
	for name, tc := range map[string]struct {
		refuseTrace bool
		want        string
	}{
		"the trace":          {true, `the trace is off: No symbol "rcx" in current context.`},
		"another breakpoint": {false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dbg := &fakeDebugEngine{available: true}
			dbg.setBPFn = func(bps []debug.Breakpoint) error {
				for _, bp := range bps {
					if (bp.TraceID != 0) == tc.refuseTrace {
						return errors.Join(&debug.BreakpointError{Breakpoint: bp, Err: errors.New(`No symbol "rcx" in current context.`)})
					}
				}
				return nil
			}
			ctrl := newThroughController(t, dbg)
			id := activeTab(ctrl)
			ctrl.ToggleBreakpoint(id, 5)
			require.NoError(t, ctrl.TraceLine(throughSrc, id, TraceSpec{DocID: id, Line: 6, Columns: "rcx"}))
			waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
			waitUntil(t, 2*time.Second, "refusal", func() bool { return len(logsWith(ctrl, "[debug] breakpoint ")) > 0 })
			assert.Equal(t, tc.want, ctrl.Snapshot().Trace.Err)
		})
	}
}

func TestClearTrace(t *testing.T) {
	ctrl, dbg := startTraced(t, "rax", 0)
	sendHit(dbg, ctrl.Snapshot().Trace.ID, 1)
	waitRows(t, ctrl, 1)
	ctrl.ClearTrace()
	tr := ctrl.Snapshot().Trace
	assert.Zero(t, tr.ID)
	assert.Empty(t, tr.Rows)
	assert.Empty(t, tr.Columns)
	waitUntil(t, 2*time.Second, "trace removed", func() bool {
		bps, n := dbg.lastBreakpoints()
		return n > 0 && len(traceBPs(bps)) == 0
	})
}

func TestTraceFollowsRenameAndWorkspace(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.s"), []byte(throughSrc), 0o600))
	ctrl := newTestController(t, config.DefaultConfig(), nil, nil)
	open := func(dir string) {
		t.Helper()
		ctrl.OpenFolder(dir)
		waitUntil(t, 5*time.Second, "folder", func() bool { return ctrl.Snapshot().WorkspaceRoot == dir })
	}
	open(dir)
	require.NoError(t, ctrl.OpenFile("a.s"))
	require.NoError(t, ctrl.TraceLine(throughSrc, activeTab(ctrl), TraceSpec{DocID: "a.s", Line: 6, Columns: "rax"}))
	require.NoError(t, ctrl.RenameFile("a.s", "b.s"))
	got := ctrl.Snapshot().Trace.Spec.DocID
	assert.Equal(t, "b.s", got, "DocID after the rename = %q, want b.s", got)
	open(t.TempDir())
	tr := ctrl.Snapshot().Trace
	assert.Zero(t, tr.ID, "trace after opening another folder = %+v, want none", tr)
}

func TestTraceSnapshotRowsAreStable(t *testing.T) {
	ctrl, dbg := startTraced(t, "rax", 0)
	id := ctrl.Snapshot().Trace.ID
	for i := range 5 {
		sendHit(dbg, id, uint64(i))
	}
	rows := waitRows(t, ctrl, 5)
	for i := range 100 {
		sendHit(dbg, id, uint64(1000+i))
	}
	waitRows(t, ctrl, 105)
	ctrl.ClearTrace()
	id = setTrace(t, ctrl, 6, "rcx", 0).ID
	for range 5 {
		sendHit(dbg, id, 77)
	}
	waitRows(t, ctrl, 5)
	for i, r := range rows {
		if assert.Equal(t, i+1, r.Hit, "row %d of the old snapshot", i) {
			assert.Equal(t, uint64(i), r.Values[0], "row %d of the old snapshot", i)
		}
	}
	if assert.Len(t, rows, 5) {
		assert.Equal(t, 5, cap(rows))
	}
}

func TestFormatTraceText(t *testing.T) {
	t.Parallel()

	cols, err := ParseTraceColumns("rcx, dword [rsi]")
	require.NoError(t, err)
	tr := TraceState{ID: 1, Columns: cols, Rows: []TraceRow{{Hit: 1, Values: []uint64{5, 0xfffffff9}}, {Hit: 2, Values: []uint64{4}}}}
	want := "Hit\trcx\tdword [rsi]\n1\t5\t-7\n2\t4\tunreadable\n"
	assert.Equal(t, want, FormatTraceText(tr, RegFmtDec), "FormatTraceText")
	got := FormatTraceText(TraceState{}, RegFmtDec)
	assert.Empty(t, got, "no trace: %q, want nothing", got)
}
