package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func newTestController(t *testing.T, cfg config.Config, backends []toolchain.Backend, dbg debug.Engine) *Controller {
	t.Helper()
	ctrl := NewController(cfg, "", "", backends, dbg, nil)
	t.Cleanup(ctrl.Close)
	return ctrl
}

// activeTab is the tab to act on in a test whose editor would show the active one.
func activeTab(c *Controller) string { return c.Snapshot().ActiveTabID }

func TestRegisterFormatCycleAndFormatting(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), nil, nil)
	require.Equal(t, RegFmtHex, ctrl.Snapshot().RegisterFormat, "initial RegisterFormat = %v, want HEX", ctrl.Snapshot().RegisterFormat)
	wantOrder := []RegisterFormat{RegFmtDec, RegFmtUint, RegFmtBin, RegFmtHex}
	for _, want := range wantOrder {
		ctrl.CycleRegisterFormat()
		require.Equal(t, want, ctrl.Snapshot().RegisterFormat, "after cycle")
	}

	const allOnes = ^uint64(0)
	assert.Equal(t, "0xFFFFFFFFFFFFFFFF", FormatRegisterValue(allOnes, RegFmtHex), "HEX")
	assert.Equal(t, "-1", FormatRegisterValue(allOnes, RegFmtDec), "DEC")
	assert.Equal(t, "18446744073709551615", FormatRegisterValue(allOnes, RegFmtUint), "UINT")
	wantBin := "11111111 11111111 11111111 11111111 11111111 11111111 11111111 11111111"
	assert.Equal(t, wantBin, FormatRegisterValue(allOnes, RegFmtBin))
}

func TestFormatRegistersTextColumns(t *testing.T) {
	t.Parallel()
	snap := debug.Snapshot{Registers: []debug.RegisterEntry{{Name: "RAX", Value: ^uint64(0)}, {Name: "RBX", Value: 5}}}
	want := "  RAX  -1                    0xFFFFFFFFFFFFFFFF\n" +
		"  RBX  5                     0x0000000000000005\n"
	assert.Equal(t, want, FormatRegistersText(snap, RegFmtDec, RegFmtHex))
}

func TestFormatTraceValue(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		v    uint64
		bits int
		f    RegisterFormat
		want string
	}{
		{0xfffffff9, 32, RegFmtDec, "-7"},
		{0xfffffff9, 32, RegFmtHex, "0xFFFFFFF9"},
		{0xfffffff9, 32, RegFmtUint, "4294967289"},
		{0xff, 8, RegFmtDec, "-1"},
		{0xff, 8, RegFmtUint, "255"},
		{1, 1, RegFmtDec, "1"},
		{^uint64(0), 64, RegFmtDec, "-1"},
		{5, 64, RegFmtBin, "0b101"},
		{0, 64, RegFmtHex, "0x0"},
	} {
		assert.Equal(t, tc.want, FormatTraceValue(tc.v, tc.bits, tc.f), "FormatTraceValue(%#x, %d, %v)", tc.v, tc.bits, tc.f)
	}
}

func TestStepDeltaLogAppendedOnStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug starting", func() bool { return dbg.startCalls.Load() == 1 })

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "entry",
		RIP:        0x401000,
		Registers:  []debug.RegisterEntry{{Name: "RAX", Value: 0, Changed: false}},
	}})
	waitUntil(t, 2*time.Second, "entry stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	for _, ln := range ctrl.Snapshot().Logs {
		require.False(t, strings.HasPrefix(ln, "[step]"), "unexpected [step] log on entry stop: %q", ln)
	}

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "end-stepping-range",
		RIP:        0x401005,
		Registers:  []debug.RegisterEntry{{Name: "RAX", Value: 5, PrevValue: 0, Changed: true}},
		Flags:      []debug.FlagEntry{{Name: "ZF", Set: true, Changed: true}},
	}})
	waitUntil(t, 2*time.Second, "step delta logged", func() bool {
		for _, ln := range ctrl.Snapshot().Logs {
			if strings.Contains(ln, "[step]") && strings.Contains(ln, "RAX: 0x0→0x5") && strings.Contains(ln, "ZF: 0→1") {
				return true
			}
		}
		return false
	})
}

func TestResolveAddressExpr(t *testing.T) {
	snap := debug.Snapshot{
		RIP: 0x401000,
		RSP: 0x7fff1000,
		RBP: 0x7fff1020,
		Registers: []debug.RegisterEntry{
			{Name: "RSP", Value: 0x7fff1000},
			{Name: "RBP", Value: 0x7fff1020},
			{Name: "RIP", Value: 0x401000},
		},
	}

	cases := []struct {
		expr       string
		wantAddr   uint64
		wantEngine bool
		wantErr    bool
	}{
		{"rsp", 0x7fff1000, false, false},
		{"$RSP", 0x7fff1000, false, false},
		{"rsp+16", 0x7fff1010, false, false},
		{"rbp-0x20", 0x7fff1000, false, false},
		{"0x401000", 0x401000, false, false},
		{"counter", 0, true, false},
		{"invalid???", 0, false, true},
		{"rsp+", 0, false, true},
	}
	for _, tc := range cases {
		addr, needsEngine, err := ResolveAddressExpr(tc.expr, snap)
		if !assert.Equal(t, tc.wantErr, err != nil, "ResolveAddressExpr(%q) err=%v", tc.expr, err) {
			continue
		}
		assert.Equal(t, tc.wantEngine, needsEngine, "ResolveAddressExpr(%q)", tc.expr)
		assert.Equal(t, tc.wantAddr, addr, "ResolveAddressExpr(%q)", tc.expr)
	}
}

func TestMemoryFollowsRSPOnEveryStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	require.Equal(t, "rsp", ctrl.Snapshot().MemoryExpr, "default MemoryExpr = %q, want rsp", ctrl.Snapshot().MemoryExpr)

	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "entry",
		RSP:        0x7fff1000,
		Registers:  []debug.RegisterEntry{{Name: "RSP", Value: 0x7fff1000}},
	}})
	waitUntil(t, 2*time.Second, "mem follows rsp 1", func() bool {
		return ctrl.Snapshot().MemoryRegion.Address == 0x7fff1000
	})

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "end-stepping-range",
		RSP:        0x7fff0ff8,
		Registers:  []debug.RegisterEntry{{Name: "RSP", Value: 0x7fff0ff8}},
	}})
	waitUntil(t, 2*time.Second, "mem follows rsp 2", func() bool {
		return ctrl.Snapshot().MemoryRegion.Address == 0x7fff0ff8
	})

	ctrl.JumpMemory("0x402000")
	waitUntil(t, 2*time.Second, "mem jumped to 0x402000", func() bool {
		return ctrl.Snapshot().MemoryRegion.Address == 0x402000
	})
}

func TestChangedBytes(t *testing.T) {
	reg := func(addr uint64, data ...byte) debug.MemoryRegion {
		return debug.MemoryRegion{Address: addr, Data: data, Valid: slices.Repeat([]bool{true}, len(data))}
	}
	prev := reg(0x1000, 1, 2, 3, 4)
	assert.Equal(t, []bool{false, true, false, false}, changedBytes(prev, reg(0x1000, 1, 9, 3, 4)))
	assert.Equal(t, []bool{false, false, true}, changedBytes(prev, reg(0x0FFE, 7, 7, 8)), "moved view: only the overlap counts")
	assert.Nil(t, changedBytes(prev, prev), "same bytes")
	assert.Nil(t, changedBytes(prev, reg(0x0FFE, 7, 7, 1, 2)), "moved view: overlap is equal, the rest is unknown")
	assert.Nil(t, changedBytes(prev, reg(0x9000, 5, 5)), "other address")
	assert.Nil(t, changedBytes(debug.MemoryRegion{}, prev), "first read")
	hole := reg(0x1000, 0, 2, 3, 4)
	hole.Valid[0] = false
	assert.Nil(t, changedBytes(hole, prev), "was unreadable")
	assert.Nil(t, changedBytes(prev, hole), "is unreadable")
}

func TestMemoryChangedFollowsStops(t *testing.T) {
	var reads atomic.Int32
	var third atomic.Int32 // value of byte 2
	dbg := &fakeDebugEngine{available: true}
	dbg.readMemRangeFn = func(addr uint64, length int) (debug.MemoryRegion, error) {
		if addr == 0x7fff1000 { // not the bytes below the view
			defer reads.Add(1)
		}
		data := make([]byte, length)
		data[2] = byte(third.Load())
		return debug.MemoryRegion{Address: addr, Data: data, Valid: slices.Repeat([]bool{true}, length)}, nil
	}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })

	// after runs act and returns the indexes marked once its read is committed.
	after := func(what string, act func()) (marked []int) {
		t.Helper()
		n := reads.Load()
		act()
		waitUntil(t, 2*time.Second, what, func() bool { return reads.Load() == n+1 && !ctrl.Snapshot().MemoryPending })
		for i, c := range ctrl.Snapshot().MemoryChanged {
			if c {
				marked = append(marked, i)
			}
		}
		return marked
	}
	stop := func(reason string) func() {
		return func() {
			dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: reason, RIP: 0x401000, RSP: 0x7fff1000}})
		}
	}
	require.Empty(t, after("first stop", stop("entry")), "nothing to compare with")
	third.Store(7)
	assert.Equal(t, []int{2}, after("second stop", stop("end-stepping-range")))
	assert.Equal(t, []int{2}, after("same view again", func() { ctrl.JumpMemory("rsp") }))
	assert.Equal(t, []int{2}, after("refresh", stop("refresh")), "a refresh is the same stop")
	assert.Empty(t, after("third stop", stop("end-stepping-range")), "nothing changed since")
	third.Store(8)
	require.Equal(t, []int{2}, after("fourth stop", stop("end-stepping-range")))
	ctrl.StopDebug()
	waitUntil(t, 2*time.Second, "session end", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })
	assert.Nil(t, ctrl.Snapshot().MemoryChanged, "marks outlive the session")
}

// GDB can answer a read after the next step ran, when it queued behind the step.
// Those bytes are not the ones of the stop, so they must not hide the change.
func TestLateMemoryReadKeepsTheMarks(t *testing.T) {
	var written, hold atomic.Bool
	gate, held := make(chan struct{}), make(chan struct{}, 1)
	dbg := &fakeDebugEngine{available: true}
	dbg.readMemRangeFn = func(addr uint64, length int) (debug.MemoryRegion, error) {
		if addr == 0x7fff1000 && hold.Load() {
			select {
			case held <- struct{}{}:
			default:
			}
			<-gate
		}
		reg := debug.MemoryRegion{Address: addr, Data: make([]byte, length), Valid: slices.Repeat([]bool{true}, length)}
		if addr == 0x7fff1000 && written.Load() {
			reg.Data[2] = 7
		}
		return reg, nil
	}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	stop := func(seq uint64) {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "end-stepping-range", RIP: 0x401000, RSP: 0x7fff1000}})
		waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().StopSeq == seq })
	}
	read := func() bool { s := ctrl.Snapshot(); return s.DebugState == DebugStopped && !s.MemoryPending }
	stop(1)
	waitUntil(t, 2*time.Second, "memory of stop 1", read)
	hold.Store(true)
	stop(2)
	waitUntil(t, 2*time.Second, "the read of stop 2", func() bool { return len(held) == 1 })
	ctrl.StepDebug("si")
	require.Equal(t, DebugRunning, ctrl.Snapshot().DebugState)
	written.Store(true)
	hold.Store(false)
	close(gate)
	waitUntil(t, 2*time.Second, "the late read", func() bool { return ctrl.Snapshot().MemoryRegion.Data[2] == 7 })
	stop(3)
	waitUntil(t, 2*time.Second, "memory of stop 3", read)
	s := ctrl.Snapshot()
	require.Len(t, s.MemoryChanged, len(s.MemoryRegion.Data), "the write is not marked")
	assert.Equal(t, []bool{false, false, true, false}, s.MemoryChanged[:4])
}

// A push writes below the memory the previous stop showed.
func TestPushedBytesAreMarked(t *testing.T) {
	var pushed atomic.Bool
	dbg := &fakeDebugEngine{available: true}
	dbg.readMemRangeFn = func(addr uint64, length int) (debug.MemoryRegion, error) {
		reg := debug.MemoryRegion{Address: addr, Data: make([]byte, length), Valid: slices.Repeat([]bool{true}, length)}
		for i := range reg.Data {
			if a := addr + uint64(i); pushed.Load() && a >= 0x7fff0ff8 && a < 0x7fff0ffb {
				reg.Data[i] = 0x41
			}
		}
		return reg, nil
	}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	stop := func(rsp uint64) {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "end-stepping-range", RIP: 0x401000, RSP: rsp}})
		waitUntil(t, 2*time.Second, "memory at rsp", func() bool {
			s := ctrl.Snapshot()
			return s.MemoryRegion.Address == rsp && !s.MemoryPending
		})
	}
	stop(0x7fff1000)
	require.Nil(t, ctrl.Snapshot().MemoryChanged)
	pushed.Store(true)
	stop(0x7fff0ff8)
	s := ctrl.Snapshot()
	require.Len(t, s.MemoryChanged, len(s.MemoryRegion.Data), "the push is not marked")
	assert.Equal(t, []bool{true, true, true, false, false}, s.MemoryChanged[:5])
}

func TestControllerAddressBreakpointsClearedOnEnd(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.ToggleAddressBreakpoint(0x40100b)
	waitUntil(t, 2*time.Second, "addr BP set", func() bool {
		return slices.Contains(ctrl.Snapshot().AddressBreakpoints, 0x40100b) && dbg.countCalls("set-addr-bp") >= 1
	})

	dbg.mu.Lock()
	dbg.setAddrBPErr = debug.ErrMidInstruction
	dbg.mu.Unlock()
	ctrl.ToggleAddressBreakpoint(0x40100d)
	waitUntil(t, 2*time.Second, "mid-insn BP rejected & logged", func() bool {
		for _, ln := range ctrl.Snapshot().Logs {
			if strings.Contains(ln, "instruction start") {
				return true
			}
		}
		return false
	})
	require.NotContains(t, ctrl.Snapshot().AddressBreakpoints, uint64(0x40100d), "mid-instruction address should not be kept in AddressBreakpoints")

	ctrl.StopDebug()
	require.Empty(t, ctrl.Snapshot().AddressBreakpoints, "AddressBreakpoints not cleared on StopDebug")
}

func TestToggleDisasmBreakpointUnified(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop\nnop\nnop\nnop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.ToggleDisasmBreakpoint(debug.DisasmLine{
		Address: 0x401010,
		File:    dbg.srcFile,
		Line:    4,
	})
	require.True(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 3), "expected mapped disassembly line to toggle source BP at line 4 (0-based 3)")

	ctrl.ToggleDisasmBreakpoint(debug.DisasmLine{Address: 0x7fff1234})
	waitUntil(t, 2*time.Second, "unmapped disasm line toggles address BP", func() bool {
		return slices.Contains(ctrl.Snapshot().AddressBreakpoints, 0x7fff1234)
	})
}

func TestStepOutDisabledLogsReason(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "entry",
		StepOut:    debug.StepOutState{Method: debug.StepOutDisabled, Reason: "at entry point (_start)"},
	}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.StepOutDebug()
	require.Equal(t, 0, dbg.countCalls("stepout"), "StepOut must not be called when Disabled")
	found := false
	for _, ln := range ctrl.Snapshot().Logs {
		if strings.Contains(ln, "step out unavailable") {
			found = true
			break
		}
	}
	require.True(t, found, "expected disabled reason logged, got %v", ctrl.Snapshot().Logs)

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "end-stepping-range",
		StepOut:    debug.StepOutState{Method: debug.StepOutFinish, Reason: "unwind"},
	}})
	waitUntil(t, 2*time.Second, "stepout enabled", func() bool {
		return ctrl.Snapshot().Debug.StepOut.Method == debug.StepOutFinish
	})
	ctrl.StepOutDebug()
	waitUntil(t, 2*time.Second, "stepout called", func() bool { return dbg.countCalls("stepout") == 1 })
}

func TestRunToCursorMapsDirtyAndIncludePaths(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop\nnop\nnop\nnop\nnop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.RunToCursor(ctrl.Snapshot().ActiveTabID, 4)
	waitUntil(t, 2*time.Second, "runToLocation called", func() bool { return dbg.countCalls("run-to:5") == 1 })
}

func TestSendGDBCommand(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	err := ctrl.SendGDBCommand("info reg")
	require.ErrorIs(t, err, debug.ErrNotActive, "idle SendGDBCommand = %v, want ErrNotActive", err)

	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	require.NoError(t, ctrl.SendGDBCommand("info reg"), "SendGDBCommand")
	waitUntil(t, 2*time.Second, "evalConsole called", func() bool { return dbg.countCalls("eval-console") == 1 })
	found := false
	for _, ln := range ctrl.Snapshot().Logs {
		if ln == "(gdb) info reg" {
			found = true
			break
		}
	}
	require.True(t, found, "expected '(gdb) info reg' echo in logs: %v", ctrl.Snapshot().Logs)
}

func TestCopyPanelFormatters(t *testing.T) {
	snap := debug.Snapshot{
		RIP: 0x401000,
		Flags: []debug.FlagEntry{
			{Name: "ZF", Set: true, Changed: true},
			{Name: "CF", Set: false},
		},
		Branch: &debug.BranchInfo{
			Mnemonic:  "je",
			Target:    "0x401020",
			Condition: "ZF == 1",
			FlagState: "ZF=1",
			Taken:     true,
		},
		Registers: []debug.RegisterEntry{
			{Name: "RAX", Value: 0x42, PrevValue: 0x0, Changed: true},
		},
		Stack: []debug.StackSlot{
			{Offset: 0, Address: 0x7fff1000, Value: 0x401017, Symbol: "_start+0x5"},
		},
	}

	regText := FormatRegistersText(snap, RegFmtHex)
	assert.Contains(t, regText, "*ZF=1", "unexpected FormatRegistersText")
	assert.Contains(t, regText, "BRANCH:", "unexpected FormatRegistersText")
	assert.Contains(t, regText, "<- 0x0000000000000000", "unexpected FormatRegistersText")

	stackText := FormatStackText(snap)
	assert.Contains(t, stackText, "<_start+0x5>", "unexpected FormatStackText")

	mem := debug.MemoryRegion{
		Address: 0x400000,
		Data:    []byte{0x7f, 'E', 'L', 'F'},
		Valid:   []bool{false, true, true, true},
	}
	memText := FormatMemoryText(mem, 2, true)
	assert.Contains(t, memText, "??45 4C46", "unexpected FormatMemoryText")
	assert.Contains(t, memText, "?ELF", "unexpected FormatMemoryText")

	disasmText := FormatDisassemblyText([]debug.DisasmLine{
		{Address: 0x401000, Opcodes: "48 31 c0", Text: "xor rax, rax"},
	}, 0x401000, []uint64{0x401000})
	assert.Contains(t, disasmText, "●▶", "unexpected FormatDisassemblyText")
}

func TestLiveBreakpointAddrsUpdatedWhilePaused(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop\nnop\nnop\nnop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.mu.Lock()
	srcFile := dbg.srcFile
	dbg.mu.Unlock()
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "entry",
		RIP:        0x401000,
		Disasm: []debug.DisasmLine{
			{Address: 0x401000, File: srcFile, Line: 1, Text: "nop"},
			{Address: 0x401001, File: srcFile, Line: 2, Text: "nop"},
		},
		BreakpointAddrs: []uint64{0x401000},
	}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	// Source breakpoint line 1 was not set locally yet, so reconciliation removes 0x401000.
	activeID := ctrl.Snapshot().ActiveTabID
	ctrl.ToggleBreakpoint(activeID, 0)
	require.Contains(t, ctrl.Snapshot().Debug.BreakpointAddrs, uint64(0x401000), "expected source BP line 1 to add 0x401000")
	ctrl.ToggleBreakpoint(activeID, 0)
	require.NotContains(t, ctrl.Snapshot().Debug.BreakpointAddrs, uint64(0x401000), "expected removing source BP line 1 to clear 0x401000")

	ctrl.ToggleAddressBreakpoint(0x401001)
	require.Contains(t, ctrl.Snapshot().Debug.BreakpointAddrs, uint64(0x401001), "expected address BP add to appear in Debug.BreakpointAddrs")
	ctrl.ToggleAddressBreakpoint(0x401001)
	require.NotContains(t, ctrl.Snapshot().Debug.BreakpointAddrs, uint64(0x401001), "expected address BP remove to clear Debug.BreakpointAddrs")
}

func TestDisasmBreakpointMarks(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	id := ctrl.Snapshot().ActiveTabID
	ctrl.StartDebug("nop\nnop\nnop\nnop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.mu.Lock()
	srcFile := dbg.srcFile
	dbg.mu.Unlock()
	snap := debug.Snapshot{StopReason: "entry", RIP: 0x401000}
	for i := range 4 {
		snap.Disasm = append(snap.Disasm, debug.DisasmLine{Address: 0x401000 + uint64(i), File: srcFile, Line: i + 1, Text: "nop"})
	}
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	require.NoError(t, ctrl.SetBreakpointOptions(id, 0, BreakpointOptions{}))
	require.NoError(t, ctrl.SetBreakpointOptions(id, 1, BreakpointOptions{Condition: "$rax"}))
	require.NoError(t, ctrl.SetBreakpointOptions(id, 2, BreakpointOptions{Condition: "$rax", Disabled: true}))
	ctrl.ToggleAddressBreakpoint(0x401003)
	got := ctrl.Snapshot()
	assert.Equal(t, map[uint64]BreakpointMark{
		0x401000: PlainBreakpoint, 0x401001: BreakpointWithOptions, 0x401002: DisabledBreakpoint, 0x401003: PlainBreakpoint,
	}, got.DisasmBreakpoints)
	assert.Equal(t, []uint64{0x401000, 0x401001, 0x401003}, got.Debug.BreakpointAddrs, "a disabled breakpoint stops nothing")

	// An address breakpoint on the line of a disabled one still stops the program.
	ctrl.ToggleAddressBreakpoint(0x401002)
	assert.Equal(t, PlainBreakpoint, ctrl.Snapshot().DisasmBreakpoints[0x401002])

	ctrl.StopDebug()
	waitUntil(t, 2*time.Second, "idle", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })
	assert.Nil(t, ctrl.Snapshot().DisasmBreakpoints)
}

// A click on any row toggles the breakpoint of its source line, so the rows of a
// line that has one must not look free.
func TestDisasmBreakpointMarksCoverTheWholeLine(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := startBreakpointSession(t, dbg)
	dbg.mu.Lock()
	file := dbg.srcFile
	dbg.mu.Unlock()
	id := ctrl.Snapshot().ActiveTabID
	window := func(first uint64, lines ...int) debug.Snapshot {
		snap := debug.Snapshot{StopReason: "breakpoint-hit", File: file, Line: lines[0], RIP: first}
		for i, line := range lines {
			snap.Disasm = append(snap.Disasm, debug.DisasmLine{Address: first + uint64(i), File: file, Line: line, Text: "nop"})
		}
		return snap
	}
	stop := func(snap debug.Snapshot) {
		seq := ctrl.Snapshot().StopSeq
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: snap})
		waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().StopSeq > seq })
	}
	stop(window(0x401000, 1, 1, 2, 2, 3))
	require.NoError(t, ctrl.SetBreakpointOptions(id, 0, BreakpointOptions{Condition: "$rax"}))
	require.NoError(t, ctrl.SetBreakpointOptions(id, 1, BreakpointOptions{Condition: "$rax", Disabled: true}))
	want := map[uint64]BreakpointMark{
		0x401000: BreakpointWithOptions, 0x401001: BreakpointElsewhere,
		0x401002: DisabledBreakpoint, 0x401003: BreakpointElsewhere,
	}
	got := ctrl.Snapshot()
	require.Equal(t, want, got.DisasmBreakpoints)
	require.Equal(t, []uint64{0x401000}, got.Debug.BreakpointAddrs)

	// The listing of an earlier stop, whose rows are not in the live one.
	far := window(0x402000, 4)
	far.BreakpointAddrs = []uint64{0x401000}
	stop(far)
	ctrl.HistoryStepBack()
	got = ctrl.Snapshot()
	require.Len(t, got.Debug.Disasm, 5, "not in the history")
	require.Equal(t, want, got.DisasmBreakpoints)
	require.Equal(t, []uint64{0x401000}, got.Debug.BreakpointAddrs)
}

func TestToggleDisasmBreakpointUnopenedFileFallsBackToAddress(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.s")
	require.NoError(t, os.WriteFile(mainPath, []byte("nop\n"), 0o600))
	incPath := filepath.Join(dir, "helper.inc")
	require.NoError(t, os.WriteFile(incPath, []byte("nop\n"), 0o600))

	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "folder opened", func() bool { return ctrl.Snapshot().WorkspaceRoot != "" })
	require.NoError(t, ctrl.OpenFile("main.s"), "OpenFile")

	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.ToggleDisasmBreakpoint(debug.DisasmLine{
		Address: 0x401050,
		File:    incPath,
		Line:    1,
	})
	waitUntil(t, 2*time.Second, "fallback addr BP set", func() bool {
		return slices.Contains(ctrl.Snapshot().AddressBreakpoints, 0x401050)
	})
}

func TestDisasmFlavorForwardedAndResetOnSessionEnd(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	// Toggle while idle -> should be forwarded into LaunchSpec.Syntax.
	ctrl.ToggleDisassemblyFlavor()
	got := ctrl.Snapshot().DisasmFlavor
	require.Equal(t, "intel", got, "idle DisasmFlavor = %q, want intel", got)

	ctrl.StartDebug(".att_syntax\nnop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	got = dbg.getLastSpec().Syntax
	require.Equal(t, "intel", got, "LaunchSpec.Syntax = %q, want intel", got)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", DisasmFlavor: "intel"}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.StopDebug()
	require.Empty(t, ctrl.Snapshot().DisasmFlavor, "DisasmFlavor after StopDebug")
}

func TestRefreshMemorySequencePreventsStaleOverwrite(t *testing.T) {
	enteredFirst := make(chan struct{})
	releaseFirst := make(chan struct{})

	dbg := &fakeDebugEngine{available: true}
	dbg.readMemRangeFn = func(addr uint64, length int) (debug.MemoryRegion, error) {
		if addr == 0x1000 {
			close(enteredFirst)
			<-releaseFirst
		}
		return debug.MemoryRegion{Address: addr, Data: make([]byte, length), Valid: make([]bool, length)}, nil
	}

	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000, RSP: 0x2000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.JumpMemory("0x1000")
	<-enteredFirst

	ctrl.JumpMemory("0x3000")
	waitUntil(t, 2*time.Second, "newer memory read wins", func() bool {
		return ctrl.Snapshot().MemoryRegion.Address == 0x3000
	})

	close(releaseFirst)
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, uint64(0x3000), ctrl.Snapshot().MemoryRegion.Address, "stale read overwrote MemoryRegion.Address")
}

func TestAddressBreakpointCoalescedRollbackUsesFailedAddress(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	// Hold bpSyncMu so both toggles coalesce into a single batch [0x40100b, 0x40100d]
	// where only 0x40100d fails with a prefixed error.
	ctrl.bpSyncMu.Lock()
	dbg.mu.Lock()
	dbg.setAddrBPErr = fmt.Errorf("0x40100d: %w", debug.ErrMidInstruction)
	dbg.mu.Unlock()
	ctrl.ToggleAddressBreakpoint(0x40100b)
	ctrl.ToggleAddressBreakpoint(0x40100d)
	ctrl.bpSyncMu.Unlock()

	waitUntil(t, 2*time.Second, "failed addr BP logged", func() bool {
		for _, ln := range ctrl.Snapshot().Logs {
			if strings.Contains(ln, "0x40100d") {
				return true
			}
		}
		return false
	})
	bps := ctrl.Snapshot().AddressBreakpoints
	require.Contains(t, bps, uint64(0x40100b), "valid address 0x40100b was wrongly rolled back")
	require.NotContains(t, bps, uint64(0x40100d), "failed address 0x40100d should be rolled back")
}

func TestFormatFPControlLine(t *testing.T) {
	regs := debug.DecodeFPControl(0x5f80, 0x37f, 0, [3]uint64{0x1f80, 0x37f, 0}, true)
	for i, want := range []string{
		"* MXCSR 0x00005f80  IM DM ZM OM UM PM RC=up",
		"  FCW   0x037f  IM DM ZM OM UM PM PC=64-bit RC=nearest",
	} {
		assert.Equal(t, want, FormatFPControlLine(regs[i]), "FormatFPControlLine")
	}
}

func TestFormatSIMDTextIncludesFPControl(t *testing.T) {
	fp := debug.DecodeFPControl(0x1f80, 0x37f, 0, [3]uint64{}, false)
	lines := FormatFPControlLine(fp[0]) + "\n" + FormatFPControlLine(fp[1]) + "\n" + FormatFPControlLine(fp[2]) + "\n\n"
	assert.Equal(t, lines, FormatSIMDText(nil, fp, debug.SIMDFmtF32), "FormatSIMDText without vectors")
	regs := []debug.SIMDRegister{{Name: "XMM0", Width: 16, Bytes: make([]byte, 16)}}
	vec := FormatSIMDText(regs, nil, debug.SIMDFmtF32)
	assert.True(t, strings.HasPrefix(vec, "  XMM0"), "FormatSIMDText without fp = %q", vec)
	assert.Equal(t, lines+vec, FormatSIMDText(regs, fp, debug.SIMDFmtF32), "FormatSIMDText")
}

func TestCloneDebugSnapshotCopiesFPControl(t *testing.T) {
	orig := debug.Snapshot{FPControl: debug.DecodeFPControl(0x1f80, 0x37f, 0, [3]uint64{}, false)}
	clone := cloneDebugSnapshot(orig)
	clone.FPControl[0].Fields[0].Name = "mutated"
	clone.FPControl[1].Name = "mutated"
	require.Equal(t, "IE", orig.FPControl[0].Fields[0].Name, "clone shares FPControl with the original: %+v", orig.FPControl)
	require.Equal(t, "FCW", orig.FPControl[1].Name, "clone shares FPControl with the original: %+v", orig.FPControl)
}
