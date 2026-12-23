package panels

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"

	"gioui.org/io/key"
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
		if time.Now().After(deadline) {
			t.Fatalf("no stop %d: state %v, stops %d, logs %q", n, s.DebugState, s.StopSeq, s.Logs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// markedAddr returns the address label of the row marked as current.
func markedAddr(t *testing.T, ts *testShell) string {
	t.Helper()
	l := labels(&ts.router)
	i := slices.Index(l, "Current instruction")
	if i < 0 || i+1 >= len(l) {
		t.Fatalf("no current instruction mark in %q", l)
	}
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
	if bps := ts.ctrl.Snapshot().BinaryBreakpoints; !slices.Equal(bps, []uint64{d.Insns[1].Addr}) {
		t.Fatalf("breakpoints %x", bps)
	}
	if !slices.Contains(labels(&ts.router), "●") {
		t.Fatal("no breakpoint mark")
	}

	startBinary(t, ts, first)
	if got, want := markedAddr(t, ts), fmt.Sprintf("0x%x", first); got != want {
		t.Fatalf("current instruction at %s, want %s", got, want)
	}
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: call, LoadBiasKnown: true}})
	s := waitStops(t, ts, 2)
	if got, want := markedAddr(t, ts), fmt.Sprintf("0x%x", call); got != want {
		t.Fatalf("current instruction at %s, want %s", got, want)
	}
	if s.Analysis.Listing.Insns[s.Analysis.Selected].Addr != call {
		t.Fatal("selection did not follow")
	}

	// The row actions of the live window are on the listing while paused.
	ts.shell.staticRowFor(s.Analysis.Selected).run.Click()
	ts.frame()
	for deadline := time.Now().Add(5 * time.Second); ts.dbg.ranTo.Load() != call; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("run to here not sent")
		}
	}

	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: 0x7f0000001000, LoadBiasKnown: true}})
	waitStops(t, ts, 3)
	l := labels(&ts.router)
	if !slices.Contains(l, "Outside g") || slices.Contains(l, "Debug Binary") {
		t.Fatalf("outside the file the live window says so: %q", l)
	}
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
	if s.Analysis.CanBack != before.CanBack || before.CanBack {
		t.Fatalf("stepping filled the history: %v", s.Analysis.CanBack)
	}
	if g := s.Analysis.Graph; g == nil || g.Name != "f" || ts.shell.binaryView != viewGraph {
		t.Fatalf("graph did not follow: %+v", g)
	}
	if !slices.Contains(labels(&ts.router), "Current instruction") {
		t.Fatal("no current instruction mark in the graph")
	}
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
		if ts.ctrl.Snapshot().BinaryConfirm != exe || !ts.focused(&ts.shell.binaryPrompt.btnCancel) {
			t.Fatal("asked without Cancel focused")
		}
		if !slices.Contains(labels(&ts.router), ts.shell.binaryPrompt.message(exe)) {
			t.Fatal("the question is not drawn")
		}
	}
	refused := func(how string) {
		t.Helper()
		ts.frame()
		if s := ts.ctrl.Snapshot(); s.BinaryConfirm != "" || s.DebugState != app.DebugIdle || ts.dbg.starts.Load() != 0 {
			t.Fatalf("after %s: confirm %q, started %d", how, s.BinaryConfirm, ts.dbg.starts.Load())
		}
	}

	ask()
	release(key.NameReturn) // the key that asked, released late
	if ts.ctrl.Snapshot().BinaryConfirm == "" {
		t.Fatal("a stray release answered")
	}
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
	if ts.dbg.starts.Load() != 1 {
		t.Fatalf("started %d", ts.dbg.starts.Load())
	}
}

func TestBinaryPromptMessageIsOneLine(t *testing.T) {
	got := (&binaryPrompt{}).message("/tmp/a\n\u202eb")
	if want := "Debugging runs this program with your permissions. ASM-IDE does not sandbox it. Run /tmp/a??b?"; got != want {
		t.Fatalf("%q", got)
	}
}
