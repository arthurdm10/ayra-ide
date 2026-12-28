package panels

import (
	"fmt"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/font"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pxPerDps are the metrics of real desktops at common UI scales.
var pxPerDps = []float32{1, 1.25, 2, 2.5, 3.125}

// shortShell is stopped in a window whose inspector is as short as that of a
// 1280×800 one at 200%, whatever the metric. Above the largest ui_scale the
// desktop's own scaling makes up the rest.
func shortShell(t *testing.T, pxPerDp float32) *testShell {
	ui := min(pxPerDp, 2.5)
	ts := memoryShell(t, int(640*pxPerDp), int(400*pxPerDp), ui, longRegs)
	if ui < pxPerDp {
		ts.desktop = pxPerDp / ui
		ts.settle()
	}
	return ts
}

// lineHeight returns the height of one line of a register value.
func (ts *testShell) lineHeight() int {
	var ops op.Ops
	gtx := newTestLayoutContext(&ops, &ts.router, 1<<20, 1<<20)
	m := ts.scale() * max(ts.desktop, 1)
	gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = m, m
	gtx.Constraints.Min.X = 0
	return ts.shell.th.Label(config.SectionRegisters, font.Bold, "0").Layout(gtx).Size.Y
}

// A short pane fits a 64-bit value on one line beside its edit pencil, which
// keeps its size.
func TestShortInspectorValueFitsOneLine(t *testing.T) {
	for _, m := range pxPerDps {
		t.Run(fmt.Sprint(m), func(t *testing.T) {
			ts := shortShell(t, m)
			require.True(t, ts.shell.regCols.compact)
			assert.Equal(t, ts.lineHeight(), ts.lastBounds("0x00007FFFFFFFE042").Dy(), "one line")
			pencil := ts.lastBounds("Edit RAX")
			icon := int(float32(ts.shell.th.Section(config.SectionRegisters).Size) * m)
			assert.InDelta(t, float32(icon)+6*m, float32(pencil.Dx()), 2, "width of the hit target")
			assert.InDelta(t, icon, pencil.Dy(), 1, "height of the hit target")
		})
	}
}

// A changed row whose wrapped lines were cut by a few pixels now fits.
func TestShortInspectorShowsTheWholeChangedRow(t *testing.T) {
	ts := memoryShell(t, 1600, 820, 2.5, longRegs, changedReg(0))
	assert.GreaterOrEqual(t, ts.shell.regList.Position.OffsetLast, 0, "pixels of the row below the pane")
}
