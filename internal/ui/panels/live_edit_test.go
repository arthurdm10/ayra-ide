package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/io/key"
	"github.com/stretchr/testify/require"
)

func startStoppedWithRichSnap(t testing.TB, ts *testShell, snap debug.Snapshot) {
	t.Helper()
	ts.ctrl.StartDebug("mov $0, %eax\n", ts.ctrl.Snapshot().ActiveTabID)
	waitUntilTrue(t, "debug stopped", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().DebugState == app.DebugStopped
	})
	ts.dbg.mu.Lock()
	ch := ts.dbg.events
	ts.dbg.mu.Unlock()
	if ch != nil {
		ch <- debug.Event{Kind: debug.EventStopped, Snapshot: snap}
	}
	waitUntilTrue(t, "rich snapshot delivered", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Debug.RIP == snap.RIP && len(ts.ctrl.Snapshot().Debug.Registers) == len(snap.Registers)
	})
}

func TestLiveEditControls(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	snap := debug.Snapshot{
		Line: 1,
		RIP:  0x401000,
		RSP:  0x7fff0000,
		Registers: []debug.RegisterEntry{
			{Name: "RAX", Value: 0x10},
			{Name: "RDI", Value: 0x20},
			{Name: "RIP", Value: 0x401000},
		},
		Flags: []debug.FlagEntry{
			{Name: "CF", Bit: 0},
			{Name: "PF", Bit: 2},
			{Name: "AF", Bit: 4},
			{Name: "ZF", Bit: 6, Set: true},
			{Name: "SF", Bit: 7},
			{Name: "DF", Bit: 10},
			{Name: "OF", Bit: 11},
		},
		Disasm: []debug.DisasmLine{
			{Address: 0x401000, Opcodes: "48 31 c0", Text: "xor rax, rax", Line: 1},
			{Address: 0x401003, Opcodes: "90", Text: "nop", Line: 2},
		},
	}
	startStoppedWithRichSnap(t, ts, snap)

	// 1. Click ZF flag pill toggles flag.
	s.flagBtns[3].Click()
	ts.frame()
	waitUntilTrue(t, "flag toggle", func() bool { return ts.dbg.toggleFlags.Load() == 1 })

	// 2. Open inline register edit, cancel with Escape (no write).
	startStoppedWithRichSnap(t, ts, snap)
	s.regEditBtns[0].Click()
	ts.frame()
	require.Equal(t, 0, s.regEditIdx)
	ts.press(key.NameEscape, 0)
	require.Equal(t, -1, s.regEditIdx, "after Escape")
	require.Zero(t, ts.dbg.writeRegs.Load(), "after Escape")

	// 3. Open inline register edit, submit with Enter.
	s.regEditBtns[1].Click()
	ts.frame()
	s.regEditInput.SetText("0x42")
	ts.focus(&s.regEditInput)
	ts.press(key.NameReturn, 0)
	waitUntilTrue(t, "register write", func() bool { return ts.dbg.writeRegs.Load() == 1 })

	// 4. Memory inline write submit.
	s.activeInspectorTab = inspectorTabMemory
	ts.frame()
	s.memWriteAddr.SetText("0x402000")
	s.memWriteHex.SetText("de ad")
	s.btnMemWrite.Click()
	ts.frame()
	waitUntilTrue(t, "memory write", func() bool { return ts.dbg.writeMems.Load() == 1 })

	// 5. Disasm Set PC button.
	startStoppedWithRichSnap(t, ts, snap)
	s.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	s.disasmSetPCRows[1].Click()
	ts.frame()
	waitUntilTrue(t, "set next instruction", func() bool { return ts.dbg.setPCs.Load() == 1 })
}
