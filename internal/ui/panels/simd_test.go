package panels

import (
	"encoding/binary"
	"image"
	"math"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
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

func TestSIMDTabLaysOutFPControlRows(t *testing.T) {
	ts := newTestShell(t, nil)
	fp := debug.DecodeFPControl(0x5f80, 0x37f, 0x3800, [3]uint64{0x1f80, 0x37f, 0}, true)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000, FPControl: fp})
	runInPalette(ts, "focus simd")

	snap := ts.ctrl.Snapshot()
	vec := []debug.SIMDRegister{{Name: "XMM0", Width: 16, Bytes: make([]byte, 16)}}
	for _, tc := range []struct {
		simd   []debug.SIMDRegister
		cursor int
	}{{nil, -1}, {vec, -1}, {vec, 0}} {
		snap.Debug.SIMD, snap.HistoryCursor = tc.simd, tc.cursor
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(320, 400))}
		if dims := ts.shell.layoutSIMD(gtx, snap); dims.Size.Y == 0 {
			t.Errorf("layoutSIMD(%d vec, cursor %d) laid out nothing", len(tc.simd), tc.cursor)
		}
	}
}

func TestSIMDTabWrapsFPControlFields(t *testing.T) {
	ts := newTestShell(t, nil)
	regs := debug.DecodeFPControl(0xffff, 0x37f, 0, [3]uint64{}, false)
	height := func(width int) int {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(width, 1000)}}
		return ts.shell.layoutFPControl(gtx, regs).Size.Y
	}
	if narrow, wide := height(240), height(2000); narrow <= wide {
		t.Fatalf("height at 240px = %d, at 2000px = %d; want the fields to wrap", narrow, wide)
	}
}
