package panels

import (
	"encoding/binary"
	"math"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"

	"gioui.org/io/key"
)

func TestSIMDPanelFormatAndEdit(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	vec := make([]byte, 16)
	binary.LittleEndian.PutUint32(vec[0:4], math.Float32bits(1.0))
	binary.LittleEndian.PutUint32(vec[4:8], math.Float32bits(2.0))
	startStoppedWithRichSnap(t, ts, debug.Snapshot{
		Line: 1,
		RIP:  0x401000,
		SIMD: []debug.SIMDRegister{{Name: "XMM0", Width: 16, Bytes: vec, Changed: true}},
	})

	runInPalette(ts, "focus simd")
	if s.activeInspectorTab != inspectorTabSIMD {
		t.Fatalf("activeInspectorTab = %v, want inspectorTabSIMD", s.activeInspectorTab)
	}
	ts.frame()

	// Format cycle button.
	s.btnSIMDFmt.Click()
	ts.frame()
	if got := ts.ctrl.Snapshot().SIMDFormat; got != debug.SIMDFmtF64 {
		t.Fatalf("SIMDFormat after click = %v, want f64", got)
	}
	ts.ctrl.SetSIMDFormat(debug.SIMDFmtF32)
	ts.frame()

	// Click lane 0, edit and submit with Enter.
	s.simdLaneBtns[0][0].Click()
	ts.frame()
	if s.simdEditReg != "XMM0" || s.simdEditLane != 0 {
		t.Fatalf("edit target = %s[%d], want XMM0[0]", s.simdEditReg, s.simdEditLane)
	}
	ts.press(key.NameEscape, 0)
	if s.simdEditReg != "" {
		t.Fatalf("Escape did not cancel SIMD lane edit")
	}
	s.simdLaneBtns[0][0].Click()
	ts.frame()
	s.simdEditInput.SetText("3.5")
	ts.focus(&s.simdEditInput)
	ts.press(key.NameReturn, 0)
	waitUntilTrue(t, "SIMD lane write", func() bool { return ts.dbg.writeSIMDs.Load() == 1 })
	if ts.ctrl.Snapshot().DebugState != app.DebugStopped {
		t.Fatalf("expected DebugStopped after SIMD edit")
	}
}
