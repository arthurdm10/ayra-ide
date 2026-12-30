package panels

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/io/pointer"
	"github.com/oligo/gvcode/gutter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (ts *testShell) movePointer(at image.Point) {
	ts.t.Helper()
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: ts.textPoint(at)})
	ts.frame()
}

// ringLine returns the 0-based line that shows the ring under the pointer, or -1.
func (ts *testShell) ringLine() int {
	s := ts.shell
	return s.bpGutter.hoveredLine(gutter.GutterContext{
		Paragraphs: s.covGutter.visible, Viewport: s.covGutter.viewport, LineHeight: s.editor.TextView().GetLineHeight(),
	})
}

// A click puts the breakpoint on the line that showed the ring, wherever between
// two lines the pointer is, on the breakpoint column and on the line numbers.
func TestBreakpointRingShowsWhereAClickLands(t *testing.T) {
	t.Parallel()
	for _, scrolled := range []bool{false, true} {
		ts := newTestShell(t, nil)
		text := strings.Repeat("    nop\n", 200)
		ts.shell.editor.SetText(text)
		ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
		ts.settle()
		line := 10
		if scrolled {
			ts.caretAtLine(150)
			ts.settle()
			line = 148
			require.Positive(t, ts.shell.covGutter.viewport.Min.Y, "the editor did not scroll")
		}
		id := ts.shell.loadedTabID
		column := ts.gutterAt(line, ts.shell.bpGutter, ts.shell.diagGutter)
		number := image.Pt(-ts.gtx().Dp(14), column.Y)
		height := ts.shell.editor.TextView().GetLineHeight().Ceil()
		seen := map[int]bool{}
		for _, at := range []image.Point{column, number} {
			for dy := range 2 * height {
				at := at.Add(image.Pt(0, dy))
				where := fmt.Sprintf("scrolled %v, at %v", scrolled, at)
				ts.movePointer(at)
				ring := ts.ringLine()
				require.GreaterOrEqual(t, ring, 0, where)
				require.Equal(t, pointer.CursorPointer, ts.router.Cursor(), where)
				seen[ring] = true

				ts.queueTextClick(at)
				ts.frame()
				require.True(t, ts.ctrl.HasBreakpoint(id, ring), "%s: no breakpoint on line %d", where, ring)
				ts.ctrl.ToggleBreakpoint(id, ring)
				require.Empty(t, ts.ctrl.Snapshot().Breakpoints, where)
			}
		}
		assert.GreaterOrEqual(t, len(seen), 2, "the pointer crossed no line boundary")
	}
}

func TestBreakpointRingLeavesWithThePointer(t *testing.T) {
	t.Parallel()
	ts := newTestShell(t, nil)
	at := ts.gutterAt(3, ts.shell.bpGutter, ts.shell.diagGutter)
	ts.movePointer(at)
	require.Equal(t, 2, ts.ringLine())

	ts.movePointer(image.Pt(60, at.Y)) // over the text
	assert.Equal(t, -1, ts.ringLine())
	assert.Equal(t, pointer.CursorText, ts.router.Cursor())
}
