package panels

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/io/key"
	"github.com/stretchr/testify/require"
)

// startBinary debugs exe, already open, with its entry stop at entry.
func startBinary(t *testing.T, ts *testShell, entry uint64) {
	t.Helper()
	ts.dbg.startSnap = debug.Snapshot{RIP: entry, LoadBiasKnown: true}
	ts.ctrl.DebugBinary(false)
	ts.ctrl.DebugBinary(true)
	waitStops(t, ts, 1)
}

// waitStops waits for the n-th stop and draws it.
func waitStops(t *testing.T, ts *testShell, n uint64) app.StateSnapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		s := ts.ctrl.Snapshot()
		if s.StopSeq >= n && s.DebugState == app.DebugStopped && !s.Busy && !s.Analysis.Busy && !s.Analysis.GraphBusy {
			ts.frame()
			ts.frame()
			return ts.ctrl.Snapshot()
		}
		require.False(t, time.Now().After(deadline), "no stop %d: state %v, stops %d, logs %q", n, s.DebugState, s.StopSeq, s.Logs)
		time.Sleep(5 * time.Millisecond)
	}
}

// markedAddr returns the address label of the row marked as current.
func markedAddr(t *testing.T, ts *testShell) string {
	t.Helper()
	l := labels(&ts.router)
	i := slices.Index(l, "Current instruction")
	require.GreaterOrEqual(t, i, 0, "no current instruction mark in %q", l)
	require.Less(t, i+1, len(l), "no current instruction mark in %q", l)
	return strings.TrimSpace(l[i+1])
}

func TestStaticDisasmFollowsRIP(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.ctrl.OpenBinary(buildCFGBinary(t))
	waitAnalysis(t, ts.ctrl)
	ts.shell.activeInspectorTab = inspectorTabDisasm
	d := ts.ctrl.Snapshot().Analysis.Listing
	first, call := d.Insns[0].Addr, d.Insns[insnWith(t, d, "call")].Addr

	// A breakpoint set while idle is marked by a sign, not by color alone.
	ts.frame()
	ts.shell.staticRowFor(1).bp.Click()
	ts.frame()
	ts.frame()
	require.Equal(t, []uint64{d.Insns[1].Addr}, ts.ctrl.Snapshot().BinaryBreakpoints, "breakpoints")
	require.Contains(t, labels(&ts.router), "●", "no breakpoint mark")

	startBinary(t, ts, first)
	got, want := markedAddr(t, ts), fmt.Sprintf("0x%x", first)
	require.Equal(t, want, got, "current instruction")
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: call, LoadBiasKnown: true}})
	s := waitStops(t, ts, 2)
	got, want = markedAddr(t, ts), fmt.Sprintf("0x%x", call)
	require.Equal(t, want, got, "current instruction")
	require.Equal(t, call, s.Analysis.Listing.Insns[s.Analysis.Selected].Addr, "selection did not follow")

	// The row actions of the live window are on the listing while paused.
	ts.shell.staticRowFor(s.Analysis.Selected).run.Click()
	ts.frame()
	for deadline := time.Now().Add(5 * time.Second); ts.dbg.ranTo.Load() != call; time.Sleep(5 * time.Millisecond) {
		require.False(t, time.Now().After(deadline), "run to here not sent")
	}

	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: 0x7f0000001000, LoadBiasKnown: true}})
	waitStops(t, ts, 3)
	l := labels(&ts.router)
	require.Contains(t, l, "Outside g", "outside the file the live window says so")
	require.NotContains(t, l, "Debug Binary", "outside the file the live window says so")
}

func TestGraphFollowsRIP(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	d := a.Listing
	entry := d.Insns[0].Addr
	startBinary(t, ts, entry)
	before := ts.ctrl.Snapshot().Analysis
	ret := insnWith(t, d, "ret")
	var s app.StateSnapshot
	for i := range 20 {
		// Alternates between _start and f.
		at := d.Insns[1].Addr
		if i%2 == 1 {
			at = d.Insns[ret].Addr
		}
		ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: at, LoadBiasKnown: true}})
		s = waitStops(t, ts, uint64(i+2))
	}
	require.Equal(t, before.CanBack, s.Analysis.CanBack, "stepping filled the history: %v", s.Analysis.CanBack)
	require.False(t, before.CanBack, "stepping filled the history: %v", s.Analysis.CanBack)
	g := s.Analysis.Graph
	require.NotNil(t, g, "graph did not follow")
	require.Equal(t, "f", g.Name, "graph did not follow")
	require.Equal(t, viewGraph, ts.shell.binaryView, "graph did not follow")
	require.Contains(t, labels(&ts.router), "Current instruction", "no current instruction mark in the graph")
}

func TestBinaryConfirmDefaultsToCancel(t *testing.T) {
	ts := newTestShell(t, nil)
	exe := buildCFGBinary(t)
	ts.ctrl.OpenBinary(exe)
	waitAnalysis(t, ts.ctrl)
	ts.shell.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	release := func(name key.Name) {
		ts.router.Queue(key.Event{Name: name, State: key.Release})
		ts.frame()
	}
	ask := func() {
		t.Helper()
		ts.focus(&ts.shell.btnDebugBinary)
		ts.press(key.NameReturn, 0)
		release(key.NameReturn)
		ts.frame()
		ts.frame()
		require.Equal(t, exe, ts.ctrl.Snapshot().BinaryConfirm, "asked without Cancel focused")
		require.True(t, ts.focused(&ts.shell.binaryPrompt.btnCancel), "asked without Cancel focused")
		require.Contains(t, labels(&ts.router), ts.shell.binaryPrompt.message(exe), "the question is not drawn")
	}
	refused := func(how string) {
		t.Helper()
		ts.frame()
		s := ts.ctrl.Snapshot()
		require.Empty(t, s.BinaryConfirm, "after %s", how)
		require.Equal(t, app.DebugIdle, s.DebugState, "after %s", how)
		require.Zero(t, ts.dbg.starts.Load(), "after %s", how)
	}

	ask()
	release(key.NameReturn) // the key that asked, released late
	require.NotEmpty(t, ts.ctrl.Snapshot().BinaryConfirm, "a stray release answered")
	ts.press(key.NameReturn, 0)
	ts.press(key.NameReturn, 0) // held down
	release(key.NameReturn)
	refused("Enter")

	ask()
	ts.press(key.NameSpace, 0)
	release(key.NameSpace)
	refused("Space")

	ask()
	ts.press(key.NameF5, 0) // no command acts behind the question
	ts.press(key.NameEscape, 0)
	refused("Escape")

	// Only choosing Run runs it.
	ask()
	ts.shell.binaryPrompt.btnRun.Click()
	ts.frame()
	waitStops(t, ts, 1)
	require.Equal(t, int32(1), ts.dbg.starts.Load(), "started")
}

func TestBinaryPromptMessageIsOneLine(t *testing.T) {
	got := (&binaryPrompt{}).message("/tmp/a\n\u202eb")
	want := "Debugging runs this program with your permissions. Ayra IDE does not sandbox it. Run /tmp/a??b?"
	require.Equal(t, want, got)
}
