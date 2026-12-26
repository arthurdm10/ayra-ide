package panels

import (
	"encoding/binary"
	"image"
	"math"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.Equal(t, inspectorTabSIMD, s.activeInspectorTab, "activeInspectorTab = %v, want inspectorTabSIMD", s.activeInspectorTab)
	ts.frame()

	// Format cycle button.
	s.btnSIMDFmt.Click()
	ts.frame()
	got := ts.ctrl.Snapshot().SIMDFormat
	require.Equal(t, debug.SIMDFmtF64, got, "SIMDFormat after click = %v, want f64", got)
	ts.ctrl.SetSIMDFormat(debug.SIMDFmtF32)
	ts.frame()

	// Click lane 0, edit and submit with Enter.
	s.simdLaneBtns[0][0].Click()
	ts.frame()
	require.Equal(t, "XMM0", s.simdEditReg, "edit target")
	require.Equal(t, 0, s.simdEditLane, "edit target")
	ts.press(key.NameEscape, 0)
	require.Empty(t, s.simdEditReg, "Escape did not cancel SIMD lane edit")
	s.simdLaneBtns[0][0].Click()
	ts.frame()
	s.simdEditInput.SetText("3.5")
	ts.focus(&s.simdEditInput)
	ts.press(key.NameReturn, 0)
	waitUntilTrue(t, "SIMD lane write", func() bool { return ts.dbg.writeSIMDs.Load() == 1 })
	require.Equal(t, app.DebugStopped, ts.ctrl.Snapshot().DebugState, "expected DebugStopped after SIMD edit")
}

// layoutSIMDIn lays out the SIMD tab alone in a w by h panel and returns the
// label texts that ended up inside it.
func layoutSIMDIn(s *Shell, snap app.StateSnapshot, w, h int) map[string]bool {
	var ops op.Ops
	var router input.Router
	s.layoutSIMD(layout.Context{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(w, h))}, snap)
	router.Frame(&ops)
	visible := map[string]bool{}
	for _, n := range router.AppendSemantics(nil) {
		if n.Desc.Label != "" && !n.Desc.Bounds.Intersect(image.Rect(0, 0, w, h)).Empty() {
			visible[n.Desc.Label] = true
		}
	}
	return visible
}

func TestSIMDTabScrollsFPControlRowsWithVectors(t *testing.T) {
	ts := newTestShell(t, func(cfg *config.Config) { cfg.Accessibility.UIScale = 1.25 })
	var vecs []debug.SIMDRegister
	for _, name := range []string{"XMM0", "XMM1", "XMM2", "XMM3"} {
		vecs = append(vecs, debug.SIMDRegister{Name: name, Width: 16, Bytes: make([]byte, 16)})
	}
	fp := debug.DecodeFPControl(0x1f80, 0x37f, 0, [3]uint64{}, false)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000, FPControl: fp, SIMD: vecs})
	runInPalette(ts, "focus simd")
	snap := ts.ctrl.Snapshot()
	s := ts.shell

	got := layoutSIMDIn(s, snap, 320, 102)
	require.True(t, got["MXCSR"], "first FP row not visible at the top: %v", got)
	s.simdList.ScrollTo(len(fp) + 1)
	got = layoutSIMDIn(s, snap, 320, 102)
	require.True(t, got["XMM1"], "vector row XMM1 not visible after scrolling to it: %v", got)
	s.simdLaneBtns[1][2].Click()
	layoutSIMDIn(s, snap, 320, 102)
	require.Equal(t, "XMM1", s.simdEditReg, "edit target")
	require.Equal(t, 2, s.simdEditLane, "edit target")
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
		got := layoutSIMDIn(ts.shell, snap, 320, 400)
		want := "XMM0"
		if tc.simd == nil {
			want = "Start Debug to inspect live XMM/YMM/ZMM registers."
		}
		assert.True(t, got["MXCSR"], "layoutSIMD(%d vec, cursor %d) shows %v, want MXCSR, FSW and %q", len(tc.simd), tc.cursor, got, want)
		assert.True(t, got["FSW"], "layoutSIMD(%d vec, cursor %d) shows %v, want MXCSR, FSW and %q", len(tc.simd), tc.cursor, got, want)
		assert.True(t, got[want], "layoutSIMD(%d vec, cursor %d) shows %v, want MXCSR, FSW and %q", len(tc.simd), tc.cursor, got, want)
	}
}

func TestSIMDTabWrapsFPControlFields(t *testing.T) {
	ts := newTestShell(t, nil)
	regs := debug.DecodeFPControl(0xffff, 0x37f, 0, [3]uint64{}, false)
	height := func(width int) int {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(width, 1000)}}
		return ts.shell.layoutFPControlRow(gtx, regs[0]).Size.Y
	}
	narrow, wide := height(240), height(2000)
	require.Greater(t, narrow, wide, "height at 240px = %d, at 2000px = %d; want the fields to wrap", narrow, wide)
}
