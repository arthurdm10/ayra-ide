package panels

import (
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
)

func TestInspectorRendersAllModesAndSubTabsAcrossThemes(t *testing.T) {
	t.Parallel()

	themes := []string{"tokyo-night", "catppuccin-mocha", "gruvbox-dark", "paper-light", "high-contrast-dark", "high-contrast-light"}
	for _, themeID := range themes {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()
			cfg := config.DefaultConfig()
			cfg.Theme = themeID
			dbg := newStubDebugEngine()
			ctrl := app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
			defer ctrl.Close()
			shell := NewShell(ctrl, uitheme.NewFontRegistry())
			defer shell.Close()

			ctrl.StartDebug("nop")
			deadline := time.Now().Add(2 * time.Second)
			for ctrl.Snapshot().DebugState != app.DebugStopped && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}

			var router input.Router
			var ops op.Ops
			frame := func(w, h int) {
				ops.Reset()
				shell.Layout(newTestLayoutContext(&ops, &router, w, h))
				router.Frame(&ops)
			}

			for _, fmtMode := range []app.RegisterFormat{app.RegFmtHex, app.RegFmtDec, app.RegFmtUint, app.RegFmtBin} {
				ctrl.SetRegisterFormat(fmtMode)
				for _, tab := range []inspectorTab{inspectorTabStack, inspectorTabMemory, inspectorTabDisasm} {
					shell.activeInspectorTab = tab
					frame(1280, 800)
					frame(900, 650)
				}
			}
		})
	}
}

func TestInspectorCopyAndConsoleGDBToggle(t *testing.T) {
	dbg := newStubDebugEngine()
	ctrl := app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	ctrl.StartDebug("nop")
	deadline := time.Now().Add(2 * time.Second)
	for ctrl.Snapshot().DebugState != app.DebugStopped && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	frame()

	// Exercise Copy helper directly.
	gtx := newTestLayoutContext(&ops, &router, 1280, 800)
	regText := app.FormatRegistersText(debug.Snapshot{
		Registers: []debug.RegisterEntry{{Name: "RAX", Value: 0x42, PrevValue: 0, Changed: true}},
		Flags:     []debug.FlagEntry{{Name: "ZF", Set: true, Changed: true}},
	}, app.RegFmtHex)
	shell.copyText(gtx, "registers", regText)
	if !slices.ContainsFunc(ctrl.Snapshot().Logs, func(ln string) bool {
		return strings.Contains(ln, "[copy] copied registers")
	}) {
		t.Fatalf("expected [copy] log entry, got %v", ctrl.Snapshot().Logs)
	}

	// Switch console to (gdb) mode and submit a command.
	shell.gdbConsoleMode = true
	shell.consoleInput.SetText("info registers")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	frame()

	if err := ctrl.SendGDBCommand("info registers"); err != nil {
		t.Fatalf("SendGDBCommand: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for !slices.Contains(ctrl.Snapshot().Logs, "(gdb) info registers") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !slices.Contains(ctrl.Snapshot().Logs, "(gdb) info registers") {
		t.Fatalf("expected '(gdb) info registers' echo in logs, got %v", ctrl.Snapshot().Logs)
	}

	// Render Memory tab with gaps & grouping options.
	shell.activeInspectorTab = inspectorTabMemory
	ctrl.SetMemoryGroup(4)
	ctrl.ToggleMemoryASCII()
	frame()
	ctrl.SetMemoryGroup(8)
	ctrl.ToggleMemoryASCII()
	frame()

	// Render Disasm tab with flavor toggle.
	shell.activeInspectorTab = inspectorTabDisasm
	ctrl.ToggleDisassemblyFlavor()
	frame()
}

func TestInspectorBranchBannerAndStackSymbolRender(t *testing.T) {
	cfg := config.DefaultConfig()
	dbg := newStubDebugEngine()
	ctrl := app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, dbg, nil)
	defer ctrl.Close()
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	defer shell.Close()

	ctrl.StartDebug("nop")
	deadline := time.Now().Add(2 * time.Second)
	for ctrl.Snapshot().DebugState != app.DebugStopped && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	dbg.mu.Lock()
	if dbg.events != nil {
		dbg.events <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
			RIP: 0x401010,
			RSP: 0x7fff1000,
			Flags: []debug.FlagEntry{
				{Name: "ZF", Set: true, Changed: true},
				{Name: "CF", Set: false},
			},
			Registers: []debug.RegisterEntry{
				{Name: "RAX", Value: 0x42, PrevValue: 0x0, Changed: true},
			},
			Stack: []debug.StackSlot{
				{Offset: 0, Address: 0x7fff1000, Value: 0x401017, Symbol: "_start+0x5"},
			},
			Branch: &debug.BranchInfo{
				Mnemonic:  "je",
				Target:    "0x401020",
				Condition: "ZF == 1",
				FlagState: "ZF=1",
				Taken:     true,
			},
			Disasm: []debug.DisasmLine{
				{Address: 0x401010, Opcodes: "74 0e", Text: "je 0x401020", File: "main.s", Line: 1},
			},
		}}
	}
	dbg.mu.Unlock()

	var router input.Router
	var ops op.Ops
	for _, tab := range []inspectorTab{inspectorTabStack, inspectorTabMemory, inspectorTabDisasm} {
		shell.activeInspectorTab = tab
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
}

// Rows of the live disassembly stay one line tall in a narrow inspector: a
// library's long addresses leave the instruction little room.
func TestLiveDisasmRowsStayOneLine(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	snap := app.StateSnapshot{DebugState: app.DebugStopped}
	for i := range 40 {
		snap.Debug.Disasm = append(snap.Debug.Disasm, debug.DisasmLine{
			Address: 0x7ffff7fd3e60 + uint64(7*i),
			Opcodes: "48 2b 25 1d 8e 02 00",
			Text:    "sub    rsp,QWORD PTR [rip+0x28e1d]",
		})
	}
	var router input.Router
	var ops op.Ops
	shell.layoutDisasm(newTestLayoutContext(&ops, &router, 330, 400), snap)
	if n := shell.disasmList.Position.Count; n < 12 {
		t.Fatalf("%d rows fit in 400 px: their text wraps", n)
	}
}
