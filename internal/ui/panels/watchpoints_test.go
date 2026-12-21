package panels

import (
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"
)

func TestWatchpointsPanelAddRemoveAndLimit(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})

	runInPalette(ts, "focus watchpoints")
	if s.activeInspectorTab != inspectorTabWatch {
		t.Fatalf("activeInspectorTab = %v, want inspectorTabWatch", s.activeInspectorTab)
	}
	ts.frame()

	s.btnWatchW4.Click()
	s.btnWatchKA.Click()
	ts.frame()
	if s.watchWidth != 4 || s.watchKind != debug.WatchAccess {
		t.Fatalf("width=%d kind=%v, want 4 WatchAccess", s.watchWidth, s.watchKind)
	}

	s.watchExprInput.SetText("counter")
	s.btnWatchAdd.Click()
	ts.frame()
	waitUntilTrue(t, "watchpoint added", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().Watchpoints) == 1
	})
	if ts.ctrl.Snapshot().DebugState != app.DebugStopped {
		t.Fatalf("expected DebugStopped")
	}

	s.watchRemoveBtns[0].Click()
	ts.frame()
	waitUntilTrue(t, "watchpoint removed", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().Watchpoints) == 0
	})
}
