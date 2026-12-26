package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestStopHistoryRingBufferAndInlays(t *testing.T) {
	var h stopHistory
	for i := 1; i <= maxStopHistory+10; i++ {
		h.push(StopHistoryEntry{
			Seq:   uint64(i),
			DocID: "main.s",
			Line:  i,
			RIP:   uint64(0x401000 + i),
			RegDiffs: []RegDiff{{
				Name: "RAX", PrevValue: uint64(i - 1), Value: uint64(i),
			}},
		})
	}
	entries := h.entries()
	require.Len(t, entries, maxStopHistory)
	require.Equal(t, uint64(11), entries[0].Seq, "oldest Seq = %d, want 11 after ring wrap", entries[0].Seq)

	inlays := h.inlaysForDoc("main.s")
	got := inlays[maxStopHistory+10]
	require.Contains(t, got, "RAX", "inlay for latest line = %q, want RAX diff", got)
	_, ok := inlays[1]
	require.False(t, ok, "evicted entry must not appear in inlays")

	text := FormatHistoryText(entries[len(entries)-2:])
	require.Contains(t, text, fmt.Sprintf("#%d", maxStopHistory+10), "FormatHistoryText missing latest seq")
}

func TestHistoryBrowsingProjectsReadOnlyStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)
	base := len(ctrl.Snapshot().History)
	require.Equal(t, 1, base, "entry stop recorded %d history entries, want 1", base)

	stop := func(line int, rip uint64, rax uint64) {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
			Line: line, RIP: rip,
			Registers: []debug.RegisterEntry{{Name: "RAX", Value: rax, Changed: true}},
		}})
	}
	stop(3, 0x401003, 3)
	stop(4, 0x401004, 4)
	waitUntil(t, 2*time.Second, "two stops recorded", func() bool { return len(ctrl.Snapshot().History) == base+2 })
	s := ctrl.Snapshot()
	require.Equal(t, -1, s.HistoryCursor, "live state = cursor %d rip 0x%x inlays %v, want -1, 0x401004, true", s.HistoryCursor, s.Debug.RIP, s.ShowInlays)
	require.Equal(t, uint64(0x401004), s.Debug.RIP, "live state = cursor %d rip 0x%x inlays %v, want -1, 0x401004, true", s.HistoryCursor, s.Debug.RIP, s.ShowInlays)
	require.True(t, s.ShowInlays, "live state = cursor %d rip 0x%x inlays %v, want -1, 0x401004, true", s.HistoryCursor, s.Debug.RIP, s.ShowInlays)

	// The newest entry is the live stop itself, so the first Back skips it.
	ctrl.HistoryStepBack()
	s = ctrl.Snapshot()
	require.Equal(t, base, s.HistoryCursor, "first back = cursor")
	require.Equal(t, uint64(0x401003), s.Debug.RIP, "first back = cursor")
	require.Equal(t, 3, s.ActiveLine, "first back = cursor")
	require.Equal(t, uint64(0x401003), ctrl.Snapshot().History[base].Snapshot.RIP, "history entry snapshot RIP")
	ctrl.HistoryStepBack()
	s = ctrl.Snapshot()
	require.Equal(t, 0, s.HistoryCursor, "second back = cursor")
	require.Equal(t, uint64(0x401000), s.Debug.RIP, "second back = cursor")
	ctrl.HistoryStepBack() // already at the oldest stop
	require.Equal(t, 0, ctrl.Snapshot().HistoryCursor, "back past the oldest = cursor")
	ctrl.HistoryStepForward()
	require.Equal(t, base, ctrl.Snapshot().HistoryCursor, "forward from 0 = cursor")
	ctrl.HistoryStepForward() // the next stop is the live one
	s = ctrl.Snapshot()
	require.Equal(t, -1, s.HistoryCursor, "forward into the live stop = cursor")
	require.Equal(t, uint64(0x401004), s.Debug.RIP, "forward into the live stop = cursor")

	ctrl.HistorySelect(base)
	require.Equal(t, base, ctrl.Snapshot().HistoryCursor, "HistorySelect cursor")
	stop(5, 0x401005, 5) // a new stop leaves history browsing
	waitUntil(t, 2*time.Second, "cursor reset by new stop", func() bool { return ctrl.Snapshot().HistoryCursor == -1 })

	// A refresh (register edit) updates the live state but is not a new stop.
	n := len(ctrl.Snapshot().History)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "refresh", RIP: 0x401005}})
	waitUntil(t, 2*time.Second, "refresh applied", func() bool { return ctrl.Snapshot().Debug.StopReason == "refresh" })
	got := len(ctrl.Snapshot().History)
	require.Equal(t, n, got, "refresh grew history from %d to %d", n, got)

	ctrl.ToggleHistoryInlays()
	require.False(t, ctrl.Snapshot().ShowInlays, "ToggleHistoryInlays left inlays on")
}

// With a single recorded stop there is nothing older to inspect, so Back must
// not put the panels into a read-only view of the live stop.
func TestHistoryBackWithOneStopStaysLive(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)
	ctrl.HistoryStepBack()
	got := ctrl.Snapshot().HistoryCursor
	require.Equal(t, -1, got, "Back with one stop = cursor %d, want -1 (live)", got)
}

// A past stop is shown read-only, so an edit must never reach the live process
// the user is not looking at.
func TestHistoryBrowsingBlocksLiveEdits(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 2, RIP: 0x401001}})
	waitUntil(t, 2*time.Second, "second stop", func() bool { return len(ctrl.Snapshot().History) == 2 })
	ctrl.HistoryStepBack()
	require.Equal(t, 0, ctrl.Snapshot().HistoryCursor, "cursor")

	ctrl.WriteRegister("rax", 5)
	ctrl.ToggleFlag("ZF")
	ctrl.WriteMemoryBytes(0x402000, []byte{1})
	ctrl.WriteMemoryExpr("rsp", "01")
	ctrl.WriteSIMDLane("XMM0", 0, "1")
	ctrl.SetNextInstruction(0x401004)
	ctrl.SetNextInstructionAtLine(ctrl.Snapshot().ActiveTabID, 1)
	time.Sleep(50 * time.Millisecond)
	calls := dbg.getCalls()
	require.False(t, slices.ContainsFunc(calls, func(c string) bool {
		return strings.HasPrefix(c, "write-") || strings.HasPrefix(c, "toggle-") || strings.HasPrefix(c, "set-pc")
	}), "edits reached the live process while browsing history: %v", calls)
	require.Contains(t, strings.Join(ctrl.Snapshot().Logs, "\n"), "Live", "refused edit gave no hint to return to Live; logs")

	ctrl.HistoryReturnToLive()
	ctrl.WriteRegister("rax", 5)
	waitUntil(t, 2*time.Second, "live edit", func() bool { return slices.Contains(dbg.getCalls(), "write-reg:rax=0x5") })
}

// The newest entry is the live stop, so selecting its row means live.
func TestHistorySelectNewestMeansLive(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 2, RIP: 0x401001}})
	waitUntil(t, 2*time.Second, "second stop", func() bool { return len(ctrl.Snapshot().History) == 2 })
	ctrl.HistorySelect(1)
	got := ctrl.Snapshot().HistoryCursor
	require.Equal(t, -1, got, "selecting the newest entry = cursor %d, want -1 (live)", got)
	ctrl.HistorySelect(0)
	require.Equal(t, 0, ctrl.Snapshot().HistoryCursor, "selecting an older entry = cursor")
}

// Snapshot is called several times per frame, so it must not copy the 256-entry
// ring each time, and readers must stay safe while stops keep arriving.
func TestSnapshotHistoryIsSharedAndRaceFree(t *testing.T) {
	var h stopHistory
	h.push(StopHistoryEntry{})
	a := h.entries()
	b := h.entries()
	require.Same(t, &b[0], &a[0], "entries() copied the ring instead of sharing the immutable backing array")
	for range maxStopHistory + 5 {
		h.push(StopHistoryEntry{})
	}
	require.Len(t, a, 1, "an earlier view changed length")
	view := h.entries()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			for i := range view {
				_ = view[i].Seq
			}
		}
	}()
	for range 1000 {
		h.push(StopHistoryEntry{})
	}
	<-done
	got := len(h.entries())
	require.Equal(t, maxStopHistory, got, "ring holds %d entries, want %d", got, maxStopHistory)
}

func TestHistoryBrowsingProjectsHistoricalSyscall(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{
			Line: 1, RIP: 0x401000, StopReason: "entry",
			Syscall: &debug.SyscallEvent{Phase: "entry", Number: 1, Name: "write", Args: [6]uint64{1, 0x402000, 5}},
		},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)

	// Live stop is a different syscall (read, 0).
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 2, RIP: 0x401002,
		Syscall: &debug.SyscallEvent{Phase: "entry", Number: 0, Name: "read", Args: [6]uint64{0, 0x403000, 8}},
	}})
	waitUntil(t, 2*time.Second, "second syscall stop", func() bool { return len(ctrl.Snapshot().History) == 2 })

	ctrl.HistoryStepBack()
	sc := ctrl.Snapshot().LastSyscall
	require.NotNil(t, sc, "browsing write stop with live read stop")
	require.Equal(t, "write", sc.Name, "browsing write stop with live read stop")
	require.Equal(t, 1, sc.Number, "browsing write stop with live read stop")
	ctrl.HistoryReturnToLive()
	sc = ctrl.Snapshot().LastSyscall
	require.NotNil(t, sc, "live stop")
	require.Equal(t, "read", sc.Name, "live stop")
	require.Equal(t, 0, sc.Number, "live stop")

	// Live stop is not a syscall: browsing back to stop 0 must still enrich write.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 3, RIP: 0x401004}})
	waitUntil(t, 2*time.Second, "non-syscall stop", func() bool { return len(ctrl.Snapshot().History) == 3 })
	ctrl.HistorySelect(0)
	sc = ctrl.Snapshot().LastSyscall
	require.NotNil(t, sc, "browsing write stop with non-syscall live stop")
	require.Equal(t, "write", sc.Name, "browsing write stop with non-syscall live stop")
	require.NotEmpty(t, sc.ArgNames, "browsing write stop with non-syscall live stop")
	// Browsing a non-syscall stop while live is unchanged must project nil LastSyscall.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 4, RIP: 0x401006,
		Syscall: &debug.SyscallEvent{Phase: "entry", Number: 0, Name: "read"},
	}})
	waitUntil(t, 2*time.Second, "live syscall stop", func() bool { return len(ctrl.Snapshot().History) == 4 })
	ctrl.HistorySelect(2)
	require.Nil(t, ctrl.Snapshot().LastSyscall, "browsing non-syscall stop with live syscall stop: LastSyscall")
}
