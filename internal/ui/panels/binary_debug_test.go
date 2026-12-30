package panels

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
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
	require.Contains(t, labels(&ts.router), "Breakpoint", "no breakpoint mark")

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

func TestBinaryArgsField(t *testing.T) {
	ts := openedBinary(t)
	first := ts.ctrl.Snapshot().Analysis.Path
	second := buildCFGBinary(t)
	field := &ts.shell.binaryArgs
	replaceText := func(text string) {
		ts.router.Queue(key.EditEvent{Range: key.Range{End: field.Len()}, Text: text})
		ts.frame()
	}
	tab := func() { // what the window does on Tab
		ts.router.MoveFocus(key.FocusForward)
		ts.frame()
		ts.frame()
	}
	for i := 0; i < 100 && !ts.focused(field); i++ {
		tab()
	}
	require.True(t, ts.focused(field), "Tab does not reach the field")
	require.Equal(t, panelInspector, ts.shell.lastPanel, "the field does not count as its panel")

	// Keys typed in the field are text: none moves or follows the selection.
	ts.ctrl.SelectInsn(1)
	replaceText(`-n "a b"`)
	for _, name := range []key.Name{key.NameDownArrow, key.NameUpArrow, key.NameUpArrow, key.NameReturn, "G", "B", key.NameSpace} {
		ts.press(name, 0)
	}
	s := ts.ctrl.Snapshot()
	require.Equal(t, `-n "a b"`, s.BinaryArgs)
	require.Equal(t, 1, s.Analysis.Selected, "typing moved the selection")
	require.Equal(t, app.DebugIdle, s.DebugState)
	require.True(t, ts.focused(field), "typing moved the focus")

	// Tab goes on to the button the arguments are for.
	tab()
	require.True(t, ts.focused(&ts.shell.btnDebugBinary))

	open := func(path string) {
		t.Helper()
		ts.ctrl.OpenBinary(path)
		waitAnalysis(t, ts.ctrl)
		ts.settle()
	}
	open(second)
	require.Empty(t, field.Text(), "arguments of the other file")
	require.Empty(t, ts.ctrl.Snapshot().BinaryArgs)
	open(first)
	require.Equal(t, `-n "a b"`, field.Text())

	// The last edit counts even when the button is pressed in the same frame.
	ts.focus(field)
	ts.router.Queue(key.EditEvent{Range: key.Range{End: field.Len()}, Text: "'open"})
	ts.shell.btnDebugBinary.Click()
	ts.frame()
	s = ts.ctrl.Snapshot()
	require.Empty(t, s.BinaryConfirm)
	require.Contains(t, s.StatusText, "unclosed '")
}

// A narrow pane shortens the field, never the button.
func TestBinaryArgsFitNarrowPane(t *testing.T) {
	ts := openedBinary(t)
	full := 0
	for _, width := range []int{700, 300, 220} {
		var router input.Router
		var ops op.Ops
		ts.shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, width, 600), ts.ctrl.Snapshot())
		router.Frame(&ops)
		nodes := router.AppendSemantics(nil)
		field := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Class == semantic.Editor })
		button := slices.IndexFunc(nodes, func(n input.SemanticNode) bool {
			return len(n.Children) == 1 && n.Children[0].Desc.Label == "Debug Binary"
		})
		require.GreaterOrEqual(t, field, 0, "width %d: no field", width)
		require.GreaterOrEqual(t, button, 0, "width %d: no button", width)
		f, b := nodes[field].Desc.Bounds, nodes[button].Desc.Bounds
		full = max(full, b.Dx())
		assert.Greater(t, f.Dx(), 50, "width %d: field %v", width, f)
		assert.Less(t, f.Max.X, b.Min.X, "width %d: field %v, button %v", width, f, b)
		assert.Equal(t, full, b.Dx(), "width %d: button cut to %v", width, b)
		assert.LessOrEqual(t, b.Max.X, width, "width %d: button %v", width, b)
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

// "Outside g" is about where the program is, not about what the tab shows.
func TestUnlistedBinaryIsNotOutside(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.ctrl.OpenBinary(buildCFGBinary(t))
	waitAnalysis(t, ts.ctrl)
	entry := ts.ctrl.Snapshot().Analysis.Info.Entry
	ts.shell.activeInspectorTab = inspectorTabDisasm
	startBinary(t, ts, entry)
	const unlisted = "g is not in the static listing"
	require.NotContains(t, labels(&ts.router), unlisted)

	ts.ctrl.CloseBinary()
	ts.frame()
	ts.frame()
	require.Contains(t, labels(&ts.router), unlisted)
	require.NotContains(t, labels(&ts.router), "Outside g")

	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: 0x7f0000001000, LoadBiasKnown: true}})
	waitStops(t, ts, 2)
	require.Contains(t, labels(&ts.router), "Outside g")
}

// The listing has file addresses, and the program of a PIE runs elsewhere.
func TestStaticActionsAddLoadBias(t *testing.T) {
	const bias = 0x555555554000
	ts := mainDisasm(t)
	s := ts.shell
	insns := ts.ctrl.Snapshot().Analysis.Listing.Insns
	stop := debug.Snapshot{RIP: insns[0].Addr + bias, LoadBias: bias, LoadBiasKnown: true}
	ts.dbg.startSnap = stop
	ts.ctrl.DebugBinary(false)
	ts.ctrl.DebugBinary(true)
	waitStops(t, ts, 1)
	require.Equal(t, fmt.Sprintf("0x%x", insns[0].Addr), markedAddr(t, ts))

	ts.ctrl.SelectInsn(3)
	ts.frame()
	jumps := int32(0)
	for name, tc := range map[string]struct {
		row        int
		run, setPC func()
	}{
		"row buttons": {2, s.staticRowFor(2).run.Click, s.staticRowFor(2).setPC.Click},
		"commands":    {3, func() { ts.command(app.CmdRunToCursor) }, func() { ts.command(app.CmdSetNextInstruction) }},
	} {
		want := insns[tc.row].Addr + bias
		stops := ts.ctrl.Snapshot().StopSeq
		tc.setPC()
		ts.frame()
		jumps++
		waitUntilTrue(t, name+": set next instruction", func() bool { return ts.dbg.setPCs.Load() == jumps })
		assert.Equal(t, want, ts.dbg.setPC.Load(), "%s: set next instruction", name)
		waitStops(t, ts, stops+1)
		ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: stop})
		waitStops(t, ts, stops+2)
		ts.ctrl.SelectInsn(3)
		ts.frame()

		tc.run()
		ts.frame()
		waitUntilTrue(t, name+": run", func() bool { return ts.dbg.ranTo.Load() == want })
		ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: stop})
		waitStops(t, ts, stops+3)
		ts.ctrl.SelectInsn(3)
		ts.frame()
	}
}

func TestStaticRowShowsWhereABreakpointGoes(t *testing.T) {
	ts := openedBinary(t)
	require.Zero(t, ts.countLabel("No breakpoint yet"), "nothing is selected yet")
	ts.ctrl.SelectInsn(1)
	ts.frame()
	require.Equal(t, 1, ts.countLabel("No breakpoint yet"), "rings, want one on the selected row")
	ts.shell.staticRowFor(1).bp.Click()
	ts.frame()
	ts.frame()
	require.Equal(t, 1, ts.countLabel("Breakpoint"))
	require.Zero(t, ts.countLabel("No breakpoint yet"))
}

// A listing that may start inside an instruction refuses breakpoints.
func TestStaticRowWithoutAlignmentHasNoRing(t *testing.T) {
	ts := openedBinary(t)
	ts.ctrl.SelectInsn(0)
	for _, anchored := range []bool{true, false} {
		snap := ts.ctrl.Snapshot()
		snap.Analysis.Listing = &toolchain.Disassembly{Insns: snap.Analysis.Listing.Insns, Anchored: anchored}
		draw := func() {
			ts.ops.Reset()
			ts.shell.layoutStaticDisasm(ts.gtx(), snap)
			ts.router.Frame(&ts.ops)
		}
		draw()
		cell := ts.breakpointCells()[1]
		ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: ts.pointAt(cell)})
		draw()
		want := 0
		if anchored {
			want = 2 // the selected row and the one under the pointer
		}
		require.Equal(t, want, ts.countLabel("No breakpoint yet"), "anchored %v", anchored)
	}
}
