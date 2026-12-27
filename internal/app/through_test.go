package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const throughSrc = ".intel_syntax noprefix\n.section .text\n.global _start\n_start:\n    mov rax, 5\n    add rax, 3\n    mov rax, 60\n    syscall\n"

func newThroughController(t *testing.T, dbg *fakeDebugEngine) *Controller {
	t.Helper()
	return newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()},
	}, dbg)
}

func waitStopped(t *testing.T, ctrl *Controller) {
	t.Helper()
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		return ctrl.Snapshot().DebugState == DebugStopped
	})
}

func sendEntry(dbg *fakeDebugEngine, line int) {
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", Line: line, RIP: 0x401000}})
}

func sendStop(dbg *fakeDebugEngine, line int) {
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "breakpoint-hit", Line: line, RIP: 0x401000 + uint64(line)}})
}

func TestRunThroughLineRunsThenSteps(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 5)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 })

	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "run-to:6", func() bool { return dbg.countCalls("run-to:6") == 1 })

	sendStop(dbg, 6)
	waitUntil(t, 2*time.Second, "ni", func() bool { return dbg.countCalls("ni") == 1 })

	calls := dbg.getCalls()
	n := len(calls)
	require.GreaterOrEqual(t, n, 2, "calls = %v, want ending with [run-to:6 ni]", calls)
	require.Equal(t, "run-to:6", calls[n-2], "calls = %v, want ending with [run-to:6 ni]", calls)
	require.Equal(t, "ni", calls[n-1], "calls = %v, want ending with [run-to:6 ni]", calls)
}

func TestRunThroughLineFirstInstruction(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 4)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 })

	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "ni", func() bool { return dbg.countCalls("ni") == 1 })

	calls := dbg.getCalls()
	for _, c := range calls {
		require.False(t, strings.HasPrefix(c, "run-to:"), "unexpected run-to call %q in %v", c, calls)
	}
}

func TestRunThroughLineFromLabel(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 3)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 })

	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "ni", func() bool { return dbg.countCalls("ni") == 1 })

	calls := dbg.getCalls()
	for _, c := range calls {
		require.False(t, strings.HasPrefix(c, "run-to:"), "unexpected run-to call %q in %v", c, calls)
	}
}

func TestRunThroughLineRelaunches(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.StartDebug(throughSrc, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "first start", func() bool { return dbg.startCalls.Load() == 1 })
	sendStop(dbg, 7)
	waitStopped(t, ctrl)

	ctrl.RunThroughLine(throughSrc, id, 5)
	waitUntil(t, 2*time.Second, "second start", func() bool { return dbg.startCalls.Load() == 2 })

	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "run-to:6", func() bool { return dbg.countCalls("run-to:6") == 1 })
}

func TestRunThroughLineNotReached(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 5)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 })
	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "run-to:6", func() bool { return dbg.countCalls("run-to:6") == 1 })

	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 0})
	waitUntil(t, 2*time.Second, "idle", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })

	snap := ctrl.Snapshot()
	require.Equal(t, "line 6 was not reached", snap.StatusText)
	require.Equal(t, statusWarn, snap.StatusKind)
	require.Contains(t, snap.Logs, "[debug] exited with code 0", "logs missing exit code line")
}

func TestRunThroughLineStopsAtUserBreakpoint(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 6)
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 })
	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "run-to:7", func() bool { return dbg.countCalls("run-to:7") == 1 })

	sendStop(dbg, 6)
	waitUntil(t, 2*time.Second, "before reaching log", func() bool {
		return slices.Contains(ctrl.Snapshot().Logs, "[debug] stopped at line 6 before reaching line 7")
	})

	require.Equal(t, 0, dbg.countCalls("ni"), "ni calls")
}

func TestRunThroughLineNoInstruction(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 8)
	require.Zero(t, dbg.startCalls.Load(), "startCalls")
	require.Contains(t, ctrl.Snapshot().Logs, "[debug] no instruction at or below line 9", "logs = %v, want no-instruction message", ctrl.Snapshot().Logs)
}

func TestStopClearsThrough(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newThroughController(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	ctrl.RunThroughLine(throughSrc, id, 5)
	waitUntil(t, 2*time.Second, "first start", func() bool { return dbg.startCalls.Load() == 1 })
	sendEntry(dbg, 5)
	waitUntil(t, 2*time.Second, "run-to:6", func() bool { return dbg.countCalls("run-to:6") == 1 })

	ctrl.StopDebug()
	beforeCalls := dbg.getCalls()

	ctrl.StartDebug(throughSrc, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "second start", func() bool { return dbg.startCalls.Load() == 2 })
	sendEntry(dbg, 5)
	waitStopped(t, ctrl)

	afterCalls := dbg.getCalls()[len(beforeCalls):]
	for _, c := range afterCalls {
		require.False(t, strings.HasPrefix(c, "run-to:"), "unexpected call %q after second start: %v", c, afterCalls)
		require.NotEqual(t, "ni", c, "unexpected call %q after second start: %v", c, afterCalls)
	}
}
