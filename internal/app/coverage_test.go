package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestCoverageTracker(t *testing.T) {
	var cov coverageTracker
	cov.mark("main.s", 5)
	cov.mark("main.s", 7)
	cov.mark("main.s", 5)
	cov.mark("lib.inc", 3)
	cov.mark("", 1)
	cov.mark("main.s", 0)

	require.Equal(t, 2, cov.count("main.s"))
	require.True(t, cov.lines("main.s")[5], "lines(main.s): %v", cov.lines("main.s"))
	require.True(t, cov.lines("main.s")[7], "lines(main.s): %v", cov.lines("main.s"))
	cov.clear()
	require.Equal(t, 0, cov.count("main.s"), "clear() did not remove all coverage marks")
	require.Equal(t, 0, cov.count("lib.inc"), "clear() did not remove all coverage marks")
}

func TestControllerCoverageFollowsStops(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 3, RIP: 0x401003}})
	// A refresh (register edit) re-publishes the same stop; it must not mark.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 9, RIP: 0x401003, StopReason: "refresh"}})
	waitUntil(t, 2*time.Second, "refresh applied", func() bool { return ctrl.Snapshot().Debug.StopReason == "refresh" })

	s := ctrl.Snapshot()
	require.Equal(t, 2, s.CoverageCount, "coverage = %v (count %d), want lines {1,3} only", s.CoverageLines, s.CoverageCount)
	require.True(t, s.CoverageLines[1], "coverage = %v (count %d), want lines {1,3} only", s.CoverageLines, s.CoverageCount)
	require.True(t, s.CoverageLines[3], "coverage = %v (count %d), want lines {1,3} only", s.CoverageLines, s.CoverageCount)
	require.False(t, s.CoverageLines[9], "coverage = %v (count %d), want lines {1,3} only", s.CoverageLines, s.CoverageCount)

	ctrl.ClearCoverage()
	s = ctrl.Snapshot()
	require.Zero(t, s.CoverageCount, "after ClearCoverage")
	require.Empty(t, s.CoverageLines, "after ClearCoverage")
}
