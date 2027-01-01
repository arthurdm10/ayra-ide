package panels

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// liveMain is liveShell with the focus on the disassembly.
func liveMain(t testing.TB) *testShell {
	t.Helper()
	ts := liveShell(t)
	ts.command(app.CmdFocusDisassembly)
	return ts
}

func (ts *testShell) lastLog() string {
	logs := ts.ctrl.Snapshot().Logs
	if len(logs) == 0 {
		return ""
	}
	return logs[len(logs)-1]
}

var sourceOnly = []app.CommandID{
	app.CmdEditBreakpoint, app.CmdToggleBreakpointEnabled, app.CmdRunThroughLine, app.CmdTraceLine, app.CmdReplace,
	app.CmdRenameSymbol, app.CmdUndoRename, app.CmdFormatDocument, app.CmdToggleComment, app.CmdGotoDefinition, app.CmdFindReferences, app.CmdExplain,
}

func TestDisasmFrontNeverTouchesSource(t *testing.T) {
	for name, open := range map[string]func(testing.TB) *testShell{"static": mainDisasm, "live": liveMain} {
		t.Run(name, func(t *testing.T) {
			ts := open(t)
			s := ts.shell
			const text = "_start:\n      nop\n jmp _start\n"
			s.editor.SetText(text)
			ts.ctrl.UpdateTabContent(s.loadedTabID, text)
			s.editor.SetCaret(strings.Index(text, "_start\n"), strings.Index(text, "_start\n"))
			caret, _ := s.editor.Selection()
			refs := ts.ctrl.Snapshot().RefVersion
			for _, id := range append([]app.CommandID{
				app.CmdToggleBreakpoint, app.CmdRunToCursor, app.CmdSetNextInstruction, app.CmdFind,
			}, sourceOnly...) {
				ts.command(id)
				snap := ts.ctrl.Snapshot()
				at, _ := s.editor.Selection()
				assert.Equal(t, text, s.editor.Text(), "%s changed the source or its caret", id)
				assert.Equal(t, text, snap.ActiveContent, "%s changed the source or its caret", id)
				assert.Equal(t, caret, at, "%s changed the source or its caret", id)
				assert.Empty(t, snap.Breakpoints, "%s acted on the source: breakpoints", id)
				assert.False(t, s.bpDialog.IsOpen(), "%s acted on the source: dialog open", id)
				assert.False(t, s.findBar.Open(), "%s acted on the source: find bar open", id)
				assert.False(t, s.explorerPromptOpen(), "%s acted on the source: prompt open", id)
				assert.Equal(t, refs, snap.RefVersion, "%s acted on the source: RefVersion", id)
				require.True(t, s.disasmFront, "%s brought the source to the front", id)
				if name == "live" && snap.DebugState != app.DebugStopped { // Run to Cursor resumed it
					pushStop(t, ts, liveSnap(0x401005), len(snap.History)+1)
					ts.frame()
				}
			}
		})
	}
}

func TestStaticCommandsUseSelection(t *testing.T) {
	ts := mainDisasm(t)
	insns := ts.ctrl.Snapshot().Analysis.Listing.Insns
	ts.ctrl.SelectInsn(3)
	ts.frame()
	ts.press(key.NameF9, 0)
	bps := ts.ctrl.Snapshot().BinaryBreakpoints
	require.Equal(t, []uint64{insns[3].Addr}, bps, "F9 set %x, want 0x%x", bps, insns[3].Addr)
	startBinary(t, ts, insns[0].Addr)
	ts.ctrl.SelectInsn(3)
	ts.command(app.CmdRunToCursor)
	waitUntilTrue(t, "run to the selection", func() bool { return ts.dbg.ranTo.Load() == insns[3].Addr })
	pushStop(t, ts, debug.Snapshot{RIP: insns[3].Addr, LoadBiasKnown: true}, len(ts.ctrl.Snapshot().History)+1)
	ts.frame()
	ts.command(app.CmdSetNextInstruction)
	waitUntilTrue(t, "set next instruction", func() bool { return ts.dbg.setPCs.Load() == 1 })
}

func TestFindSearchesStaticDisasm(t *testing.T) {
	ts := mainDisasm(t)
	ts.press("F", key.ModCtrl)
	ts.frame()
	require.Equal(t, viewSearch, ts.shell.binaryView)
	require.True(t, ts.focused(&ts.shell.binaryFilter), "filter focused")
	require.False(t, ts.shell.findBar.Open(), "find bar open")
}

// Only the listing and the graph show which instruction is selected.
func TestStaticCommandsNeedVisibleSelection(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	addr := ts.ctrl.Snapshot().Analysis.Listing.Insns[3].Addr
	ts.ctrl.SelectInsn(3)
	for v := range viewCount {
		s.showBinaryView(ts.ctrl.Snapshot().Analysis, v)
		ts.frame()
		before := len(ts.ctrl.Snapshot().BinaryBreakpoints)
		ts.command(app.CmdToggleBreakpoint)
		bps := ts.ctrl.Snapshot().BinaryBreakpoints
		if v == viewListing || v == viewGraph {
			assert.NotEqual(t, before, len(bps), "%s: breakpoints %x", viewNames[v], bps)
			assert.False(t, len(bps) == 1 && bps[0] != addr, "%s: breakpoints %x", viewNames[v], bps)
		} else {
			assert.Len(t, bps, before, "%s: breakpoints", viewNames[v])
			assert.Equal(t, "[disasm] select an instruction first", ts.lastLog(), "%s: log", viewNames[v])
		}
	}
}

func TestLiveCommandsUseSelection(t *testing.T) {
	ts := liveMain(t)
	ts.press(key.NameF9, 0) // right after the stop: the current instruction
	ts.frame()
	require.Equal(t, []uint64{0x401005}, ts.ctrl.Snapshot().Debug.BreakpointAddrs, "breakpoints")
	selectLive(t, ts, 0x401007)
	ts.press(key.NameF9, 0)
	ts.frame()
	require.Contains(t, ts.ctrl.Snapshot().Debug.BreakpointAddrs, uint64(0x401007), "breakpoints")
	ts.command(app.CmdRunToCursor)
	waitUntilTrue(t, "run to the selection", func() bool { return ts.dbg.ranTo.Load() == 0x401007 })
	pushStop(t, ts, liveSnap(0x401007), len(ts.ctrl.Snapshot().History)+1)
	ts.frame()
	ts.command(app.CmdSetNextInstruction)
	waitUntilTrue(t, "set next instruction", func() bool { return ts.dbg.setPCs.Load() == 1 })
}

func TestLiveBreakpointOnSourceLine(t *testing.T) {
	ts, dir := workspaceDisasm(t)
	ts.startDebugSession()
	snap := liveSnap(0x401005)
	snap.File, snap.Line = filepath.Join(dir, "a.s"), 3
	snap.Disasm[7].File, snap.Disasm[7].Line = snap.File, 4
	pushStop(t, ts, snap, len(ts.ctrl.Snapshot().History)+1)
	ts.frame()
	selectLive(t, ts, 0x401007)
	ts.press(key.NameF9, 0)
	pressed := ts.ctrl.Snapshot()
	require.Equal(t, []int{4}, pressed.Breakpoints, "source breakpoints")
	require.Empty(t, pressed.AddressBreakpoints, "address breakpoints")
}

func TestDisasmCommandMessages(t *testing.T) {
	want := func(t *testing.T, ts *testShell, id app.CommandID, msg string) {
		t.Helper()
		ts.command(id)
		assert.Equal(t, msg, ts.lastLog(), "%s", id)
	}
	ts := mainDisasm(t)
	for _, id := range sourceOnly {
		want(t, ts, id, "[disasm] "+commandTitle(id)+" needs a source tab")
	}
	want(t, ts, app.CmdToggleBreakpoint, "[disasm] select an instruction first")
	want(t, ts, app.CmdRunToCursor, "[disasm] Run to Cursor needs a paused program")
	want(t, ts, app.CmdSetNextInstruction, "[disasm] Set Next Instruction needs a paused program")

	want(t, liveMain(t), app.CmdFind, "[disasm] Find in File needs a source tab")

	empty := newTestShell(t, nil)
	empty.command(app.CmdFocusDisassembly)
	want(t, empty, app.CmdToggleBreakpoint, "[disasm] select an instruction first")
	want(t, empty, app.CmdFind, "[disasm] Find in File needs a source tab")
}

// The listing of a build is a private copy, which has no breakpoints of its own.
func TestBreakpointInBuildListing(t *testing.T) {
	ts := mainDisasm(t)
	snap := ts.ctrl.Snapshot()
	snap.Analysis.Opened, snap.Analysis.Selected = false, 3
	ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdToggleBreakpoint, snap)
	require.Equal(t, "[disasm] open the binary to set breakpoints in its listing", ts.lastLog(), "log")
}

func TestCopyWithMainDisasm(t *testing.T) {
	ts := liveMain(t)
	s := ts.shell
	snap := liveSnap(0x401005)
	snap.Stack = []debug.StackSlot{debugStack(0, 0x7fff0000, 1)}
	pushStop(t, ts, snap, len(ts.ctrl.Snapshot().History)+1)
	ts.frame()
	copied := func(what, how string) {
		t.Helper()
		assert.Equal(t, "[copy] copied "+what+" to clipboard", ts.lastLog(), "%s", how)
		ts.ctrl.AppendLog("-")
	}
	ts.command(app.CmdCopyPanel)
	copied("disassembly", "command, main panel focused")
	s.btnSubCopy.Click()
	ts.frame()
	copied("stack", "the inspector's button, main panel focused")
	ts.focus(&s.subFocus)
	s.btnDisasmCopy.Click()
	ts.frame()
	copied("disassembly", "the main panel's button, Stack focused")
	ts.focus(&s.subFocus)
	ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdCopyPanel, ts.ctrl.Snapshot())
	copied("stack", "command, Stack focused")
}

func TestStatusBarHidesCaret(t *testing.T) {
	ts := mainDisasm(t)
	shown := func() bool {
		return slices.ContainsFunc(labels(&ts.router), func(l string) bool { return strings.HasPrefix(l, "Ln ") })
	}
	assert.False(t, shown(), "the caret of the hidden source is shown")
	ts.shell.disasmFront = false
	ts.frame()
	assert.True(t, shown(), "the caret is not shown with the source in front")
}
