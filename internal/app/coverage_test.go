package app

import (
	"testing"
	"time"

	"asm-ide/internal/debug"
)

func TestCoverageTracker(t *testing.T) {
	var cov coverageTracker
	cov.mark("main.s", 5)
	cov.mark("main.s", 7)
	cov.mark("main.s", 5)
	cov.mark("lib.inc", 3)
	cov.mark("", 1)
	cov.mark("main.s", 0)

	if cov.count("main.s") != 2 {
		t.Fatalf("count(main.s) = %d, want 2", cov.count("main.s"))
	}
	if !cov.lines("main.s")[5] || !cov.lines("main.s")[7] {
		t.Fatalf("unexpected lines(main.s): %v", cov.lines("main.s"))
	}
	cov.clear()
	if cov.count("main.s") != 0 || cov.count("lib.inc") != 0 {
		t.Fatal("clear() did not remove all coverage marks")
	}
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
	if s.CoverageCount != 2 || !s.CoverageLines[1] || !s.CoverageLines[3] || s.CoverageLines[9] {
		t.Fatalf("coverage = %v (count %d), want lines {1,3} only", s.CoverageLines, s.CoverageCount)
	}

	ctrl.ClearCoverage()
	if s := ctrl.Snapshot(); s.CoverageCount != 0 || len(s.CoverageLines) != 0 {
		t.Fatalf("after ClearCoverage = %v (count %d), want empty", s.CoverageLines, s.CoverageCount)
	}
}
