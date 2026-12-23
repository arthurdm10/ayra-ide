package panels

import (
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"

	"gioui.org/unit"
)

func TestHistoryTabAndReverseCommands(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.activeInspectorTab = inspectorTabHistory
	ts.frame()
	if ts.shell.activeInspectorTab != inspectorTabHistory {
		t.Fatal("History tab did not stay active")
	}
	for _, id := range []app.CommandID{
		app.CmdToggleRecord, app.CmdReverseStepInto, app.CmdReverseStepOver,
		app.CmdReverseContinue, app.CmdHistoryBack, app.CmdHistoryForward,
		app.CmdHistoryLive, app.CmdToggleInlays, app.CmdClearCoverage,
		app.CmdFocusHistory, app.CmdFocusVMMap,
	} {
		ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), id, ts.ctrl.Snapshot())
	}
}

// pushStop sends one stopped snapshot into the running stub session and waits
// until the controller has recorded n history entries.
func pushStop(t *testing.T, ts *testShell, snap debug.Snapshot, n int) {
	t.Helper()
	ts.dbg.mu.Lock()
	events := ts.dbg.events
	ts.dbg.mu.Unlock()
	events <- debug.Event{Kind: debug.EventStopped, Snapshot: snap}
	waitForCondition(t, 2*time.Second, "history entry", func() bool { return len(ts.ctrl.Snapshot().History) == n })
}

// The history commands and the History tab's buttons move the controller's
// browsing cursor, and the reverse commands reach the engine only while
// recording is on.
func TestHistoryCommandsAndButtonsDriveController(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.ctrl.StartDebug("nop")
	waitForCondition(t, 2*time.Second, "stopped", func() bool { return len(ts.ctrl.Snapshot().History) == 1 })
	pushStop(t, ts, debug.Snapshot{Line: 2, RIP: 0x401001}, 2)
	pushStop(t, ts, debug.Snapshot{Line: 3, RIP: 0x401002}, 3)

	run := func(id app.CommandID) {
		ts.ops.Reset()
		s.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), id, ts.ctrl.Snapshot())
	}
	cursor := func() int { return ts.ctrl.Snapshot().HistoryCursor }

	run(app.CmdHistoryBack)
	if cursor() != 1 {
		t.Fatalf("after CmdHistoryBack cursor = %d, want 1", cursor())
	}
	run(app.CmdHistoryBack)
	run(app.CmdHistoryForward)
	if cursor() != 1 {
		t.Fatalf("after Back, Back, Forward cursor = %d, want 1", cursor())
	}
	run(app.CmdHistoryLive)
	if cursor() != -1 {
		t.Fatalf("after CmdHistoryLive cursor = %d, want -1", cursor())
	}

	s.activeInspectorTab = inspectorTabHistory
	ts.frame()
	s.btnHistPrev.Click()
	ts.frame()
	if cursor() != 1 {
		t.Fatalf("◀ button: cursor = %d, want 1", cursor())
	}
	s.btnHistLive.Click()
	ts.frame()
	if cursor() != -1 {
		t.Fatalf("Live button: cursor = %d, want -1", cursor())
	}

	run(app.CmdFocusHistory)
	if s.activeInspectorTab != inspectorTabHistory {
		t.Fatalf("CmdFocusHistory tab = %v", s.activeInspectorTab)
	}
	run(app.CmdFocusVMMap)
	if s.activeInspectorTab != inspectorTabVMMap {
		t.Fatalf("CmdFocusVMMap tab = %v", s.activeInspectorTab)
	}

	// Recording off: the reverse commands refuse and never reach the engine.
	run(app.CmdReverseStepInto)
	time.Sleep(50 * time.Millisecond)
	if n := ts.dbg.steps.Load(); n != 0 {
		t.Fatalf("reverse step reached the engine %d times with recording off", n)
	}
	// Recording on: ←Step, ←Next and ←Cont each call their engine method.
	pushStop(t, ts, debug.Snapshot{Line: 4, RIP: 0x401003, Record: debug.RecordStatus{Mode: debug.RecordFull, Max: 200000}}, 4)
	run(app.CmdReverseStepInto)
	waitForCondition(t, 2*time.Second, "reverse step", func() bool { return ts.dbg.steps.Load() == 1 })
	// The reverse step reports its own stop; wait for it, or it races the next one.
	waitForCondition(t, 2*time.Second, "reverse stop", func() bool { return len(ts.ctrl.Snapshot().History) == 5 })
	pushStop(t, ts, debug.Snapshot{Line: 5, RIP: 0x401004, Record: debug.RecordStatus{Mode: debug.RecordFull, Max: 200000}}, 6)
	s.btnRevNext.Click()
	ts.frame()
	waitForCondition(t, 2*time.Second, "reverse next", func() bool { return ts.dbg.nexts.Load() == 1 })
}

// Banners, the recording status line, register-pointer legend and the reverse
// toolbar render under every theme with a read-only, browsing, flag-reason stop.
func TestHistoryBannersRenderAcrossThemes(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.ctrl.StartDebug("nop")
	waitForCondition(t, 2*time.Second, "stopped", func() bool { return len(ts.ctrl.Snapshot().History) == 1 })
	ts.dbg.evalAddr.Store(0x7fff0000)
	pushStop(t, ts, debug.Snapshot{
		Line: 2, RIP: 0x401001, RSP: 0x7fff0000, RBP: 0x7fff0008,
		Registers: []debug.RegisterEntry{{Name: "RDI", Value: 0x7fff0004}, {Name: "RSI", Value: 0x7fff0000}},
		FlagReasons: []debug.FlagReason{
			{Flag: "ZF", Changed: true, Set: true, Insn: "cmp rax, 0", Reason: "result was zero"},
		},
		Record: debug.RecordStatus{Mode: debug.RecordReadOnly, Logged: 200000, Max: 200000, Message: "record cap reached"},
	}, 2)
	ts.ctrl.HistoryStepBack()

	for _, id := range config.ListThemes("") {
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = id })
		for _, tab := range []inspectorTab{inspectorTabStack, inspectorTabMemory, inspectorTabHistory, inspectorTabVMMap, inspectorTabTrace} {
			ts.shell.activeInspectorTab = tab
			ts.frame()
		}
	}
}

// Eight inspector tabs plus Copy cannot fit a narrow inspector side by side;
// the bar must scroll instead of wrapping its labels into a tall block that
// leaves the tab content no height.
func TestInspectorTabBarStaysOneRowWhenNarrow(t *testing.T) {
	ts := newTestShell(t, nil)
	for _, w := range []int{260, 360, 1280} {
		ts.ops.Reset()
		gtx := newTestLayoutContext(&ts.ops, &ts.router, w, 800)
		dims := ts.shell.layoutInspectorTabBar(gtx, ts.ctrl.Snapshot())
		if limit := gtx.Dp(unit.Dp(48)); dims.Size.Y > limit {
			t.Errorf("width %d: tab bar is %dpx tall, want one row (<= %d)", w, dims.Size.Y, limit)
		}
	}
}

func TestRecordStatusTextReplay(t *testing.T) {
	replay := debug.RecordStatus{Mode: debug.RecordReplay}
	start, end := replay, replay
	start.AtHistoryStart, end.AtHistoryEnd = true, true
	for _, tt := range []struct {
		rec  debug.RecordStatus
		want string
	}{
		{replay, "Replaying an rr recording: step backward freely; registers and memory are read-only"},
		{start, "Start of the recording"},
		{end, "End of the recording: step backward, or restart to record a new run"},
	} {
		if got := recordStatusText(tt.rec); got != tt.want {
			t.Errorf("recordStatusText(%+v) = %q, want %q", tt.rec, got, tt.want)
		}
	}
}
