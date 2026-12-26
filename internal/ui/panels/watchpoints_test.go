package panels

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestWatchpointsPanelAddRemoveAndLimit(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})

	runInPalette(ts, "focus watchpoints")
	require.Equal(t, inspectorTabWatch, s.activeInspectorTab, "activeInspectorTab = %v, want inspectorTabWatch", s.activeInspectorTab)
	ts.frame()

	s.btnWatchW4.Click()
	s.btnWatchKA.Click()
	ts.frame()
	require.Equal(t, 4, s.watchWidth)
	require.Equal(t, debug.WatchAccess, s.watchKind)

	s.watchExprInput.SetText("counter")
	s.btnWatchAdd.Click()
	ts.frame()
	waitUntilTrue(t, "watchpoint added", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().Watchpoints) == 1
	})
	require.Equal(t, app.DebugStopped, ts.ctrl.Snapshot().DebugState, "expected DebugStopped")

	s.watchRemoveBtns[0].Click()
	ts.frame()
	waitUntilTrue(t, "watchpoint removed", func() bool {
		ts.frame()
		return len(ts.ctrl.Snapshot().Watchpoints) == 0
	})
}
