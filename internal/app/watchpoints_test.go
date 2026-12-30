package app

import (
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var copyGuard = debug.StackGuard{Slot: 0x7ffc0018, Entry: 0x401000, ReturnSlot: 0x7ffc0018, Func: "copy", What: "return address"}

func startGuardSession(t *testing.T) (*Controller, *fakeDebugEngine) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000})}
	ctrl, _ := startStoppedSession(t, dbg)
	return ctrl, dbg
}

func waitWatchpoints(t *testing.T, ctrl *Controller, n int) {
	t.Helper()
	waitUntil(t, 2*time.Second, "watchpoints", func() bool { return len(ctrl.Snapshot().Watchpoints) == n })
}

func TestGuardSlot(t *testing.T) {
	ctrl, dbg := startGuardSession(t)
	saved := copyGuard
	saved.Slot, saved.What = saved.Slot-8, "saved rbx"

	ctrl.GuardSlot(copyGuard)
	waitWatchpoints(t, ctrl, 1)
	assert.Equal(t, copyGuard, ctrl.Snapshot().Watchpoints[0].Spec.Guard)
	ctrl.GuardSlot(saved)
	waitWatchpoints(t, ctrl, 2)
	ctrl.GuardSlot(copyGuard)
	waitWatchpoints(t, ctrl, 1)
	assert.Equal(t, saved, ctrl.Snapshot().Watchpoints[0].Spec.Guard)

	// All four used: refused with the message of any other watchpoint.
	for _, name := range []string{"a", "b", "c"} {
		ctrl.AddWatchpoint(name, 8, debug.WatchWrite)
	}
	waitWatchpoints(t, ctrl, 4)
	ctrl.GuardSlot(copyGuard)
	waitUntil(t, 2*time.Second, "limit logged", func() bool {
		return hasLogContaining(ctrl.Snapshot().Logs, "[watch] "+debug.ErrWatchpointLimit.Error())
	})
	assert.Len(t, dbg.Watchpoints(), 4)

	// Nothing to guard while the program runs or after it ended.
	dbg.send(debug.Event{Kind: debug.EventRunning})
	waitUntil(t, 2*time.Second, "running", func() bool { return ctrl.Snapshot().DebugState == DebugRunning })
	ctrl.GuardSlot(saved)
	dbg.send(debug.Event{Kind: debug.EventExited})
	waitUntil(t, 2*time.Second, "exited", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })
	ctrl.GuardSlot(saved)
	ctrl.Close()
	ctrl.GuardSlot(saved)
	assert.Len(t, dbg.Watchpoints(), 4)
}

// A second click before the first one took effect must not use up another debug
// register.
func TestGuardSlotTwiceAtOnce(t *testing.T) {
	ctrl, dbg := startGuardSession(t)
	dbg.watchGate, dbg.watchEntered = make(chan struct{}), make(chan struct{}, 2)
	ctrl.GuardSlot(copyGuard)
	ctrl.GuardSlot(copyGuard)
	<-dbg.watchEntered
	close(dbg.watchGate)
	waitUntil(t, 2*time.Second, "removed", func() bool { return hasLogContaining(ctrl.Snapshot().Logs, "[watch] removed #1") })
	assert.Empty(t, dbg.Watchpoints())
	assert.Empty(t, ctrl.Snapshot().Watchpoints)
}

func TestConsoleDeleteRemovesWatchpoints(t *testing.T) {
	ctrl, dbg := startGuardSession(t)
	ctrl.GuardSlot(copyGuard)
	waitWatchpoints(t, ctrl, 1)
	require.NoError(t, dbg.RemoveWatchpoint(1)) // as delete in the GDB console does
	dbg.send(debug.Event{Kind: debug.EventBreakpointsDeleted, WatchpointsDeleted: true})
	waitWatchpoints(t, ctrl, 0)
}

func TestGuardLog(t *testing.T) {
	ctrl, dbg := startGuardSession(t)
	ctrl.GuardSlot(copyGuard)
	waitWatchpoints(t, ctrl, 1)

	hit := debug.GuardHit{Guard: copyGuard, Insn: "mov [rdi+rcx], al", File: "/tmp/copy.s", Line: 14, OldText: "main+0x12", New: 0x41}
	stop := debug.Snapshot{Line: 2, RIP: 0x401005, StopReason: "breakpoint-hit", GuardHit: &hit}
	dbg.send(stoppedAt(stop)[0])
	stop.StopReason = "refresh" // as after an edited register
	dbg.send(stoppedAt(stop)[0])

	require.NoError(t, dbg.RemoveWatchpoint(1)) // the engine does this itself
	dbg.send(stoppedAt(debug.Snapshot{Line: 3, RIP: 0x401009, GuardsReleased: []debug.StackGuard{copyGuard}})[0])
	waitWatchpoints(t, ctrl, 0)
	dbg.send(stoppedAt(debug.Snapshot{Line: 4, RIP: 0x401010, Backward: true, GuardsReleased: []debug.StackGuard{copyGuard}})[0])
	want := []string{
		"[guard] Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)",
		"[guard] was main+0x12, now 0x41",
		"[guard] return address of copy released: the function returned",
		"[guard] return address of copy released: the function is not running here",
	}
	waitUntil(t, 2*time.Second, "guard lines", func() bool { return len(logsWith(ctrl, "[guard]")) >= len(want) })
	assert.Equal(t, want, logsWith(ctrl, "[guard]"))
}

func TestGuardHitText(t *testing.T) {
	ret := debug.GuardHit{Guard: copyGuard, Insn: "mov [rdi+rcx], al", File: "/tmp/copy.s", Line: 14, Old: 0x401012, OldText: "main+0x12", New: 0x4141414141414141}
	for name, c := range map[string]struct {
		change   func(*debug.GuardHit)
		backward bool
		want     string
	}{
		"proven":         {want: "Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)\nwas main+0x12, now 0x4141414141414141"},
		"padded":         {change: func(h *debug.GuardHit) { h.Insn = "mov    BYTE PTR [rdi+rcx*1],al" }, want: "Return address of copy overwritten by  mov BYTE PTR [rdi+rcx*1],al  (copy.s:14)\nwas main+0x12, now 0x4141414141414141"},
		"no instruction": {change: func(h *debug.GuardHit) { h.Insn, h.File, h.Line = "", "", 0 }, want: "Return address of copy overwritten\nwas main+0x12, now 0x4141414141414141"},
		"no source":      {change: func(h *debug.GuardHit) { h.File, h.Line = "", 0 }, want: "Return address of copy overwritten by  mov [rdi+rcx], al\nwas main+0x12, now 0x4141414141414141"},
		"saved register": {change: func(h *debug.GuardHit) { h.Guard.What, h.OldText, h.Old = "saved rbx", "", 0x2a }, want: "Saved rbx of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)\nwas 0x2a, now 0x4141414141414141"},
		"unproven":       {change: func(h *debug.GuardHit) { h.Unproven = true }, want: "Guarded slot written: return address of copy, by  mov [rdi+rcx], al  (copy.s:14)\nwas main+0x12, now 0x4141414141414141; copy may already have returned"},
		"unproven, no instruction": {change: func(h *debug.GuardHit) { h.Unproven, h.Insn, h.File, h.Line = true, "", "", 0 },
			want: "Guarded slot written: return address of copy\nwas main+0x12, now 0x4141414141414141; copy may already have returned"},
		"last stop":           {change: func(h *debug.GuardHit) { h.FromLastStop = true }, want: "Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)\nwas main+0x12 at the last stop, now 0x4141414141414141"},
		"last stop, backward": {change: func(h *debug.GuardHit) { h.FromLastStop = true }, backward: true, want: "Return address of copy overwritten by  mov [rdi+rcx], al  (copy.s:14)\nwas main+0x12, now 0x4141414141414141 at the last stop"},
	} {
		h := ret
		if c.change != nil {
			c.change(&h)
		}
		title, detail := GuardHitText(h, c.backward)
		assert.Equal(t, strings.Split(c.want, "\n"), []string{title, detail}, name)
	}
}
