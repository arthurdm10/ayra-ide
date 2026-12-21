package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/debug"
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
	if len(entries) != maxStopHistory {
		t.Fatalf("len(entries) = %d, want %d", len(entries), maxStopHistory)
	}
	if entries[0].Seq != 11 {
		t.Fatalf("oldest Seq = %d, want 11 after ring wrap", entries[0].Seq)
	}

	inlays := h.inlaysForDoc("main.s")
	if got := inlays[maxStopHistory+10]; !strings.Contains(got, "RAX") {
		t.Fatalf("inlay for latest line = %q, want RAX diff", got)
	}
	if _, ok := inlays[1]; ok {
		t.Fatal("evicted entry must not appear in inlays")
	}

	text := FormatHistoryText(entries[len(entries)-2:])
	if !strings.Contains(text, fmt.Sprintf("#%d", maxStopHistory+10)) {
		t.Fatalf("FormatHistoryText missing latest seq:\n%s", text)
	}
}

func TestHistoryBrowsingProjectsReadOnlyStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)
	base := len(ctrl.Snapshot().History)
	if base != 1 {
		t.Fatalf("entry stop recorded %d history entries, want 1", base)
	}

	stop := func(line int, rip uint64, rax uint64) {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
			Line: line, RIP: rip,
			Registers: []debug.RegisterEntry{{Name: "RAX", Value: rax, Changed: true}},
		}})
	}
	stop(3, 0x401003, 3)
	stop(4, 0x401004, 4)
	waitUntil(t, 2*time.Second, "two stops recorded", func() bool { return len(ctrl.Snapshot().History) == base+2 })
	if s := ctrl.Snapshot(); s.HistoryCursor != -1 || s.Debug.RIP != 0x401004 || !s.ShowInlays {
		t.Fatalf("live state = cursor %d rip 0x%x inlays %v, want -1, 0x401004, true", s.HistoryCursor, s.Debug.RIP, s.ShowInlays)
	}

	// The newest entry is the live stop itself, so the first Back skips it.
	ctrl.HistoryStepBack()
	if s := ctrl.Snapshot(); s.HistoryCursor != base || s.Debug.RIP != 0x401003 || s.ActiveLine != 3 {
		t.Fatalf("first back = cursor %d rip 0x%x active line %d, want entry %d at 0x401003 line 3", s.HistoryCursor, s.Debug.RIP, s.ActiveLine, base)
	}
	if got := ctrl.Snapshot().History[base].Snapshot.RIP; got != 0x401003 {
		t.Fatalf("history entry snapshot RIP = 0x%x, want 0x401003", got)
	}
	ctrl.HistoryStepBack()
	if s := ctrl.Snapshot(); s.HistoryCursor != 0 || s.Debug.RIP != 0x401000 {
		t.Fatalf("second back = cursor %d rip 0x%x, want the entry stop", s.HistoryCursor, s.Debug.RIP)
	}
	ctrl.HistoryStepBack() // already at the oldest stop
	if got := ctrl.Snapshot().HistoryCursor; got != 0 {
		t.Fatalf("back past the oldest = cursor %d, want 0", got)
	}
	ctrl.HistoryStepForward()
	if got := ctrl.Snapshot().HistoryCursor; got != base {
		t.Fatalf("forward from 0 = cursor %d, want %d", got, base)
	}
	ctrl.HistoryStepForward() // the next stop is the live one
	if s := ctrl.Snapshot(); s.HistoryCursor != -1 || s.Debug.RIP != 0x401004 {
		t.Fatalf("forward into the live stop = cursor %d rip 0x%x, want live", s.HistoryCursor, s.Debug.RIP)
	}

	ctrl.HistorySelect(base)
	if got := ctrl.Snapshot().HistoryCursor; got != base {
		t.Fatalf("HistorySelect cursor = %d, want %d", got, base)
	}
	stop(5, 0x401005, 5) // a new stop leaves history browsing
	waitUntil(t, 2*time.Second, "cursor reset by new stop", func() bool { return ctrl.Snapshot().HistoryCursor == -1 })

	// A refresh (register edit) updates the live state but is not a new stop.
	n := len(ctrl.Snapshot().History)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "refresh", RIP: 0x401005}})
	waitUntil(t, 2*time.Second, "refresh applied", func() bool { return ctrl.Snapshot().Debug.StopReason == "refresh" })
	if got := len(ctrl.Snapshot().History); got != n {
		t.Fatalf("refresh grew history from %d to %d", n, got)
	}

	ctrl.ToggleHistoryInlays()
	if ctrl.Snapshot().ShowInlays {
		t.Fatal("ToggleHistoryInlays left inlays on")
	}
}

// With a single recorded stop there is nothing older to inspect, so Back must
// not put the panels into a read-only view of the live stop.
func TestHistoryBackWithOneStopStaysLive(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: []debug.Event{{
		Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "entry"},
	}}}
	ctrl, _ := startStoppedSession(t, dbg)
	ctrl.HistoryStepBack()
	if got := ctrl.Snapshot().HistoryCursor; got != -1 {
		t.Fatalf("Back with one stop = cursor %d, want -1 (live)", got)
	}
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
	if got := ctrl.Snapshot().HistoryCursor; got != 0 {
		t.Fatalf("cursor = %d, want 0", got)
	}

	ctrl.WriteRegister("rax", 5)
	ctrl.ToggleFlag("ZF")
	ctrl.WriteMemoryBytes(0x402000, []byte{1})
	ctrl.WriteMemoryExpr("rsp", "01")
	ctrl.WriteSIMDLane("XMM0", 0, "1")
	ctrl.SetNextInstruction(0x401004)
	ctrl.SetNextInstructionAtLine(ctrl.Snapshot().ActiveTabID, 1)
	time.Sleep(50 * time.Millisecond)
	if calls := dbg.getCalls(); slices.ContainsFunc(calls, func(c string) bool {
		return strings.HasPrefix(c, "write-") || strings.HasPrefix(c, "toggle-") || strings.HasPrefix(c, "set-pc")
	}) {
		t.Fatalf("edits reached the live process while browsing history: %v", calls)
	}
	if logs := strings.Join(ctrl.Snapshot().Logs, "\n"); !strings.Contains(logs, "Live") {
		t.Fatalf("refused edit gave no hint to return to Live; logs:\n%s", logs)
	}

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
	if got := ctrl.Snapshot().HistoryCursor; got != -1 {
		t.Fatalf("selecting the newest entry = cursor %d, want -1 (live)", got)
	}
	ctrl.HistorySelect(0)
	if got := ctrl.Snapshot().HistoryCursor; got != 0 {
		t.Fatalf("selecting an older entry = cursor %d, want 0", got)
	}
}

// Snapshot is called several times per frame, so it must not copy the 256-entry
// ring each time, and readers must stay safe while stops keep arriving.
func TestSnapshotHistoryIsSharedAndRaceFree(t *testing.T) {
	var h stopHistory
	h.push(StopHistoryEntry{})
	a := h.entries()
	b := h.entries()
	if &a[0] != &b[0] {
		t.Fatal("entries() copied the ring instead of sharing the immutable backing array")
	}
	for range maxStopHistory + 5 {
		h.push(StopHistoryEntry{})
	}
	if len(a) != 1 {
		t.Fatalf("an earlier view changed length to %d", len(a))
	}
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
	if got := len(h.entries()); got != maxStopHistory {
		t.Fatalf("ring holds %d entries, want %d", got, maxStopHistory)
	}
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
	if sc := ctrl.Snapshot().LastSyscall; sc == nil || sc.Name != "write" || sc.Number != 1 {
		t.Fatalf("browsing write stop with live read stop: LastSyscall = %+v, want write (1)", sc)
	}
	ctrl.HistoryReturnToLive()
	if sc := ctrl.Snapshot().LastSyscall; sc == nil || sc.Name != "read" || sc.Number != 0 {
		t.Fatalf("live stop: LastSyscall = %+v, want read (0)", sc)
	}

	// Live stop is not a syscall: browsing back to stop 0 must still enrich write.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 3, RIP: 0x401004}})
	waitUntil(t, 2*time.Second, "non-syscall stop", func() bool { return len(ctrl.Snapshot().History) == 3 })
	ctrl.HistorySelect(0)
	if sc := ctrl.Snapshot().LastSyscall; sc == nil || sc.Name != "write" || len(sc.ArgNames) == 0 {
		t.Fatalf("browsing write stop with non-syscall live stop: LastSyscall = %+v, want enriched write", sc)
	}
	// Browsing a non-syscall stop while live is unchanged must project nil LastSyscall.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 4, RIP: 0x401006,
		Syscall: &debug.SyscallEvent{Phase: "entry", Number: 0, Name: "read"},
	}})
	waitUntil(t, 2*time.Second, "live syscall stop", func() bool { return len(ctrl.Snapshot().History) == 4 })
	ctrl.HistorySelect(2)
	if sc := ctrl.Snapshot().LastSyscall; sc != nil {
		t.Fatalf("browsing non-syscall stop with live syscall stop: LastSyscall = %+v, want nil", sc)
	}
}
