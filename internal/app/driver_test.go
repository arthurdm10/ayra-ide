package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func gasFake(t *testing.T, dbg debug.Engine) *Controller {
	t.Helper()
	return newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
}

func TestStopSeqCountsRealStops(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := gasFake(t, dbg)
	start := func(session int32) {
		ctrl.StartDebug("nop", activeTab(ctrl))
		waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == session && !ctrl.Snapshot().Busy })
	}
	stop := func(reason string) {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: reason}})
	}
	start(1)
	stop("entry")
	stop("refresh")
	stop("end-stepping-range")
	waitUntil(t, 2*time.Second, "two stops", func() bool { return ctrl.Snapshot().StopSeq == 2 })

	start(2)
	stop("entry")
	waitUntil(t, 2*time.Second, "third stop", func() bool { return ctrl.Snapshot().StopSeq == 3 })
}

func TestSetAssembler(t *testing.T) {
	dir := t.TempDir()
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: dir},
		&fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: dir},
	}, nil)
	for _, kind := range []toolchain.Kind{toolchain.KindNASM, toolchain.KindNASM} {
		require.True(t, ctrl.SetAssembler(kind), "SetAssembler(%s) failed", kind)
		require.Equal(t, kind, ctrl.Snapshot().Assembler, "SetAssembler(%s)", kind)
	}
	only := gasFake(t, nil)
	require.False(t, only.SetAssembler(toolchain.KindNASM), "unavailable assembler was selected")
	require.Equal(t, toolchain.KindGAS, only.Snapshot().Assembler, "unavailable assembler was selected")
}

func TestSetMemoryLengthClamps(t *testing.T) {
	lengths := make(chan int, 16)
	dbg := &fakeDebugEngine{available: true, readMemRangeFn: func(addr uint64, n int) (debug.MemoryRegion, error) {
		if addr != 0x1000-memBelowLen { // not the bytes below the view
			lengths <- n
		}
		return debug.MemoryRegion{Address: addr, Data: make([]byte, n), Valid: make([]bool, n)}, nil
	}}
	ctrl := gasFake(t, dbg)
	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry"}})
	waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	require.Equal(t, 128, <-lengths, "default read")
	for in, want := range map[int]int{0: 1, 5000: 4096} {
		ctrl.SetMemoryLength(in)
		ctrl.JumpMemory("0x1000")
		require.Equal(t, want, <-lengths, "SetMemoryLength(%d): read", in)
		waitUntil(t, 2*time.Second, "memory committed", func() bool { return !ctrl.Snapshot().MemoryPending })
	}
}

func TestMemoryPendingUntilNewRegionRead(t *testing.T) {
	gate := make(chan struct{})
	dbg := &fakeDebugEngine{available: true}
	ctrl := gasFake(t, dbg)
	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry"}})
	waitUntil(t, 2*time.Second, "first region", func() bool { s := ctrl.Snapshot(); return s.StopSeq == 1 && !s.MemoryPending })

	dbg.mu.Lock()
	dbg.readMemRangeFn = func(addr uint64, n int) (debug.MemoryRegion, error) {
		<-gate
		return debug.MemoryRegion{Address: addr, Data: make([]byte, n), Valid: make([]bool, n)}, nil
	}
	dbg.mu.Unlock()
	ctrl.JumpMemory("0x1000")
	require.True(t, ctrl.Snapshot().MemoryPending, "stale region reported as current")
	close(gate)
	waitUntil(t, 2*time.Second, "committed", func() bool { return !ctrl.Snapshot().MemoryPending })

	ctrl.StopDebug()
	require.False(t, ctrl.Snapshot().MemoryPending, "MemoryPending stayed true after StopDebug")
	ctrl.JumpMemory("0x2000")
	require.False(t, ctrl.Snapshot().MemoryPending, "MemoryPending became true while idle")
}
