package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

func newTestController(t *testing.T, cfg config.Config, backends []toolchain.Backend, dbg debug.Engine) *Controller {
	t.Helper()
	ctrl := NewController(cfg, "", "", backends, dbg, nil)
	t.Cleanup(ctrl.Close)
	return ctrl
}

func TestRegisterFormatCycleAndFormatting(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), nil, nil)
	if ctrl.Snapshot().RegisterFormat != RegFmtHex {
		t.Fatalf("initial RegisterFormat = %v, want HEX", ctrl.Snapshot().RegisterFormat)
	}
	wantOrder := []RegisterFormat{RegFmtDec, RegFmtUint, RegFmtBin, RegFmtHex}
	for _, want := range wantOrder {
		ctrl.CycleRegisterFormat()
		if got := ctrl.Snapshot().RegisterFormat; got != want {
			t.Fatalf("after cycle got %v, want %v", got, want)
		}
	}

	const allOnes = ^uint64(0)
	if got := FormatRegisterValue(allOnes, RegFmtHex); got != "0xFFFFFFFFFFFFFFFF" {
		t.Errorf("HEX = %q", got)
	}
	if got := FormatRegisterValue(allOnes, RegFmtDec); got != "-1" {
		t.Errorf("DEC = %q", got)
	}
	if got := FormatRegisterValue(allOnes, RegFmtUint); got != "18446744073709551615" {
		t.Errorf("UINT = %q", got)
	}
	wantBin := "11111111 11111111 11111111 11111111 11111111 11111111 11111111 11111111"
	if got := FormatRegisterValue(allOnes, RegFmtBin); got != wantBin {
		t.Errorf("BIN = %q, want %q", got, wantBin)
	}
}

func TestFormatRegistersTextColumns(t *testing.T) {
	t.Parallel()
	snap := debug.Snapshot{Registers: []debug.RegisterEntry{{Name: "RAX", Value: ^uint64(0)}, {Name: "RBX", Value: 5}}}
	want := "  RAX  -1                    0xFFFFFFFFFFFFFFFF\n" +
		"  RBX  5                     0x0000000000000005\n"
	if got := FormatRegistersText(snap, RegFmtDec, RegFmtHex); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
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
		if got := FormatTraceValue(tc.v, tc.bits, tc.f); got != tc.want {
			t.Errorf("FormatTraceValue(%#x, %d, %v) = %q, want %q", tc.v, tc.bits, tc.f, got, tc.want)
		}
	}
}

func TestStepDeltaLogAppendedOnStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop")
	waitUntil(t, 2*time.Second, "debug starting", func() bool { return dbg.startCalls.Load() == 1 })

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "entry",
		RIP:        0x401000,
		Registers:  []debug.RegisterEntry{{Name: "RAX", Value: 0, Changed: false}},
	}})
	waitUntil(t, 2*time.Second, "entry stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	for _, ln := range ctrl.Snapshot().Logs {
		if strings.HasPrefix(ln, "[step]") {
			t.Fatalf("unexpected [step] log on entry stop: %q", ln)
		}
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
		if (err != nil) != tc.wantErr {
			t.Errorf("ResolveAddressExpr(%q) err=%v, wantErr=%v", tc.expr, err, tc.wantErr)
			continue
		}
		if needsEngine != tc.wantEngine || addr != tc.wantAddr {
			t.Errorf("ResolveAddressExpr(%q) = (0x%x, %v), want (0x%x, %v)", tc.expr, addr, needsEngine, tc.wantAddr, tc.wantEngine)
		}
	}
}

func TestMemoryFollowsRSPOnEveryStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	if ctrl.Snapshot().MemoryExpr != "rsp" {
		t.Fatalf("default MemoryExpr = %q, want rsp", ctrl.Snapshot().MemoryExpr)
	}

	ctrl.StartDebug("nop")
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

func TestControllerAddressBreakpointsClearedOnEnd(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop")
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
	if slices.Contains(ctrl.Snapshot().AddressBreakpoints, 0x40100d) {
		t.Fatal("mid-instruction address should not be kept in AddressBreakpoints")
	}

	ctrl.StopDebug()
	if len(ctrl.Snapshot().AddressBreakpoints) != 0 {
		t.Fatalf("AddressBreakpoints not cleared on StopDebug: %v", ctrl.Snapshot().AddressBreakpoints)
	}
}

func TestToggleDisasmBreakpointUnified(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop\nnop\nnop\nnop\n")
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.ToggleDisasmBreakpoint(debug.DisasmLine{
		Address: 0x401010,
		File:    dbg.srcFile,
		Line:    4,
	})
	if !ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 3) {
		t.Fatal("expected mapped disassembly line to toggle source BP at line 4 (0-based 3)")
	}

	ctrl.ToggleDisasmBreakpoint(debug.DisasmLine{Address: 0x7fff1234})
	waitUntil(t, 2*time.Second, "unmapped disasm line toggles address BP", func() bool {
		return slices.Contains(ctrl.Snapshot().AddressBreakpoints, 0x7fff1234)
	})
}

func TestStepOutDisabledLogsReason(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop")
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "entry",
		StepOut:    debug.StepOutState{Method: debug.StepOutDisabled, Reason: "at entry point (_start)"},
	}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.StepOutDebug()
	if dbg.countCalls("stepout") != 0 {
		t.Fatal("StepOut must not be called when Disabled")
	}
	found := false
	for _, ln := range ctrl.Snapshot().Logs {
		if strings.Contains(ln, "step out unavailable") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected disabled reason logged, got %v", ctrl.Snapshot().Logs)
	}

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

	ctrl.StartDebug("nop\nnop\nnop\nnop\nnop\n")
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.RunToCursor(ctrl.Snapshot().ActiveTabID, 4)
	waitUntil(t, 2*time.Second, "runToLocation called", func() bool { return dbg.countCalls("run-to:5") == 1 })
}

func TestSendGDBCommand(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	if err := ctrl.SendGDBCommand("info reg"); !errors.Is(err, debug.ErrNotActive) {
		t.Fatalf("idle SendGDBCommand = %v, want ErrNotActive", err)
	}

	ctrl.StartDebug("nop")
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	if err := ctrl.SendGDBCommand("info reg"); err != nil {
		t.Fatalf("SendGDBCommand: %v", err)
	}
	waitUntil(t, 2*time.Second, "evalConsole called", func() bool { return dbg.countCalls("eval-console") == 1 })
	found := false
	for _, ln := range ctrl.Snapshot().Logs {
		if ln == "(gdb) info reg" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected '(gdb) info reg' echo in logs: %v", ctrl.Snapshot().Logs)
	}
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
	if !strings.Contains(regText, "*ZF=1") || !strings.Contains(regText, "BRANCH:") || !strings.Contains(regText, "<- 0x0000000000000000") {
		t.Errorf("unexpected FormatRegistersText:\n%s", regText)
	}

	stackText := FormatStackText(snap)
	if !strings.Contains(stackText, "<_start+0x5>") {
		t.Errorf("unexpected FormatStackText:\n%s", stackText)
	}

	mem := debug.MemoryRegion{
		Address: 0x400000,
		Data:    []byte{0x7f, 'E', 'L', 'F'},
		Valid:   []bool{false, true, true, true},
	}
	memText := FormatMemoryText(mem, 2, true)
	if !strings.Contains(memText, "??45 4C46") || !strings.Contains(memText, "?ELF") {
		t.Errorf("unexpected FormatMemoryText:\n%s", memText)
	}

	disasmText := FormatDisassemblyText([]debug.DisasmLine{
		{Address: 0x401000, Opcodes: "48 31 c0", Text: "xor rax, rax"},
	}, 0x401000, []uint64{0x401000})
	if !strings.Contains(disasmText, "●▶") {
		t.Errorf("unexpected FormatDisassemblyText:\n%s", disasmText)
	}
}

func TestLiveBreakpointAddrsUpdatedWhilePaused(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop\nnop\nnop\nnop\n")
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
	if !slices.Contains(ctrl.Snapshot().Debug.BreakpointAddrs, 0x401000) {
		t.Fatalf("expected source BP line 1 to add 0x401000, got %v", ctrl.Snapshot().Debug.BreakpointAddrs)
	}
	ctrl.ToggleBreakpoint(activeID, 0)
	if slices.Contains(ctrl.Snapshot().Debug.BreakpointAddrs, 0x401000) {
		t.Fatalf("expected removing source BP line 1 to clear 0x401000, got %v", ctrl.Snapshot().Debug.BreakpointAddrs)
	}

	ctrl.ToggleAddressBreakpoint(0x401001)
	if !slices.Contains(ctrl.Snapshot().Debug.BreakpointAddrs, 0x401001) {
		t.Fatalf("expected address BP add to appear in Debug.BreakpointAddrs, got %v", ctrl.Snapshot().Debug.BreakpointAddrs)
	}
	ctrl.ToggleAddressBreakpoint(0x401001)
	if slices.Contains(ctrl.Snapshot().Debug.BreakpointAddrs, 0x401001) {
		t.Fatalf("expected address BP remove to clear Debug.BreakpointAddrs, got %v", ctrl.Snapshot().Debug.BreakpointAddrs)
	}
}

func TestToggleDisasmBreakpointUnopenedFileFallsBackToAddress(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.s")
	if err := os.WriteFile(mainPath, []byte("nop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	incPath := filepath.Join(dir, "helper.inc")
	if err := os.WriteFile(incPath, []byte("nop\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "folder opened", func() bool { return ctrl.Snapshot().WorkspaceRoot != "" })
	if err := ctrl.OpenFile("main.s"); err != nil {
		t.Fatalf("OpenFile: %v", err)
	}

	ctrl.StartDebug("")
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
	if got := ctrl.Snapshot().DisasmFlavor; got != "intel" {
		t.Fatalf("idle DisasmFlavor = %q, want intel", got)
	}

	ctrl.StartDebug(".att_syntax\nnop\n")
	waitUntil(t, 2*time.Second, "debug start", func() bool { return dbg.startCalls.Load() == 1 })
	if got := dbg.getLastSpec().Syntax; got != "intel" {
		t.Fatalf("LaunchSpec.Syntax = %q, want intel", got)
	}
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "entry", DisasmFlavor: "intel"}})
	waitUntil(t, 2*time.Second, "stopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.StopDebug()
	if got := ctrl.Snapshot().DisasmFlavor; got != "" {
		t.Fatalf("DisasmFlavor after StopDebug = %q, want empty", got)
	}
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
	ctrl.StartDebug("nop")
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
	if got := ctrl.Snapshot().MemoryRegion.Address; got != 0x3000 {
		t.Fatalf("stale read overwrote MemoryRegion.Address: got 0x%x, want 0x3000", got)
	}
}

func TestAddressBreakpointCoalescedRollbackUsesFailedAddress(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg)

	ctrl.StartDebug("nop")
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
	if !slices.Contains(bps, 0x40100b) {
		t.Fatalf("valid address 0x40100b was wrongly rolled back: %v", bps)
	}
	if slices.Contains(bps, 0x40100d) {
		t.Fatalf("failed address 0x40100d should be rolled back: %v", bps)
	}
}

func TestFormatFPControlLine(t *testing.T) {
	regs := debug.DecodeFPControl(0x5f80, 0x37f, 0, [3]uint64{0x1f80, 0x37f, 0}, true)
	for i, want := range []string{
		"* MXCSR 0x00005f80  IM DM ZM OM UM PM RC=up",
		"  FCW   0x037f  IM DM ZM OM UM PM PC=64-bit RC=nearest",
	} {
		if got := FormatFPControlLine(regs[i]); got != want {
			t.Errorf("FormatFPControlLine = %q, want %q", got, want)
		}
	}
}

func TestFormatSIMDTextIncludesFPControl(t *testing.T) {
	fp := debug.DecodeFPControl(0x1f80, 0x37f, 0, [3]uint64{}, false)
	lines := FormatFPControlLine(fp[0]) + "\n" + FormatFPControlLine(fp[1]) + "\n" + FormatFPControlLine(fp[2]) + "\n\n"
	if got := FormatSIMDText(nil, fp, debug.SIMDFmtF32); got != lines {
		t.Errorf("FormatSIMDText without vectors = %q, want %q", got, lines)
	}
	regs := []debug.SIMDRegister{{Name: "XMM0", Width: 16, Bytes: make([]byte, 16)}}
	vec := FormatSIMDText(regs, nil, debug.SIMDFmtF32)
	if !strings.HasPrefix(vec, "  XMM0") {
		t.Errorf("FormatSIMDText without fp = %q", vec)
	}
	if got := FormatSIMDText(regs, fp, debug.SIMDFmtF32); got != lines+vec {
		t.Errorf("FormatSIMDText = %q, want %q", got, lines+vec)
	}
}

func TestCloneDebugSnapshotCopiesFPControl(t *testing.T) {
	orig := debug.Snapshot{FPControl: debug.DecodeFPControl(0x1f80, 0x37f, 0, [3]uint64{}, false)}
	clone := cloneDebugSnapshot(orig)
	clone.FPControl[0].Fields[0].Name = "mutated"
	clone.FPControl[1].Name = "mutated"
	if orig.FPControl[0].Fields[0].Name != "IE" || orig.FPControl[1].Name != "FCW" {
		t.Fatalf("clone shares FPControl with the original: %+v", orig.FPControl)
	}
}
