package panels

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/oligo/gvcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newScrollShell shows text, and returns the size of the view, which the bars are
// just outside of.
func newScrollShell(t *testing.T, text string) (*testShell, image.Point) {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.now = time.Now()
	ts.shell.editor.SetText(text)
	ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
	ts.settle()
	return ts, ts.shell.editor.TextView().Viewport().Size()
}

func longAndWideText() string {
	return strings.Repeat("    nop\n", 300) + "    # " + strings.Repeat("wide", 100) + strings.Repeat("\n    nop", 300)
}

// startDrag presses at from and moves to to, both relative to the text.
func (ts *testShell) startDrag(from, to image.Point) {
	ts.t.Helper()
	p, q := ts.textPoint(from), ts.textPoint(to)
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p})
	ts.frame()
	// The first movement only starts the drag.
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p})
	ts.frame()
	ts.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: q})
	ts.frame()
}

func (ts *testShell) dragBar(from, to image.Point) {
	ts.t.Helper()
	ts.startDrag(from, to)
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: ts.textPoint(to)})
	ts.frame()
	ts.frame()
}

func TestEditorScrollbarsScroll(t *testing.T) {
	t.Parallel()
	ts, view := newScrollShell(t, longAndWideText())
	ed := ts.shell.editor
	right, bottom := view.X+5, view.Y+5
	start, end := ed.Selection()

	ts.dragBar(image.Pt(right, 10), image.Pt(right, 10+view.Y/2))
	_, _, minY, _ := ed.ScrollRatio()
	assert.InDelta(t, 0.5, minY, 0.02, "dragged down by half the view")

	ts.dragBar(image.Pt(20, bottom), image.Pt(20+view.X/2, bottom))
	minX, _, _, _ := ed.ScrollRatio()
	assert.InDelta(t, 0.5, minX, 0.02, "dragged right by half the view")

	ts.dragBar(image.Pt(right, view.Y/2+5), image.Pt(right, 5000))
	_, _, _, maxY := ed.ScrollRatio()
	assert.InDelta(t, 1, maxY, 0.001, "dragged past the end")

	a, b := ed.Selection()
	assert.Equal(t, []int{start, end}, []int{a, b}, "the selection moved")
}

func TestEditorScrollbarTrackJumps(t *testing.T) {
	t.Parallel()
	ts, view := newScrollShell(t, longAndWideText())
	ts.queueTextClick(image.Pt(view.X+5, view.Y*3/4))
	ts.frame()
	ts.frame()
	_, _, minY, maxY := ts.shell.editor.ScrollRatio()
	require.InDelta(t, 0.75, (minY+maxY)/2, 0.02)
}

// In a long text the bar is drawn longer than the share of the text on screen.
// Taking hold of it anywhere must not move the text.
func TestEditorScrollbarHoldsStillWhenGrabbed(t *testing.T) {
	t.Parallel()
	ts, view := newScrollShell(t, strings.Repeat("    nop\n", 3000))
	ed := ts.shell.editor
	x := view.X + 5
	ts.dragBar(image.Pt(x, 25), image.Pt(x, 26))
	_, _, minY, _ := ed.ScrollRatio()
	assert.InDelta(t, 0, minY, 0.005, "grabbed at the top of the text")

	ts.dragBar(image.Pt(x, 25), image.Pt(x, 5000))
	_, _, _, maxY := ed.ScrollRatio()
	require.InDelta(t, 1, maxY, 0.001, "dragged past the end")
	ts.dragBar(image.Pt(x, view.Y-22), image.Pt(x, view.Y-23))
	_, _, _, maxY = ed.ScrollRatio()
	assert.InDelta(t, 1, maxY, 0.005, "grabbed at the end of the text")
}

func TestEditorScrollbarsOnlyWhenNeeded(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{"empty": "", "short": "    nop\n    nop\n    ret\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts, view := newScrollShell(t, text)
			for _, from := range []image.Point{{X: view.X + 5, Y: 10}, {X: 20, Y: view.Y + 5}} {
				ts.startDrag(from, from.Add(view.Div(2)))
				assert.False(t, ts.shell.editorVBar.Dragging() || ts.shell.editorHBar.Dragging(), "a bar at %v", from)
				ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: ts.textPoint(from)})
				ts.frame()
				assert.Zero(t, ts.shell.editor.TextView().ScrollOff())
			}
		})
	}
}

func TestEditorScrollbarFollowsTheWheel(t *testing.T) {
	t.Parallel()
	ts, _ := newScrollShell(t, longAndWideText())
	ts.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: ts.textPoint(image.Pt(40, 40)), Scroll: f32.Pt(0, 500)})
	ts.frame()
	_, _, minY, _ := ts.shell.editor.ScrollRatio()
	require.Positive(t, minY, "the wheel did not scroll")
	ts.assertIdle()
}

func TestEditorScrollbarClosesTheHoverCard(t *testing.T) {
	t.Parallel()
	ts, view := newScrollShell(t, longAndWideText())
	ts.shell.handleHoverEvent(gvcode.HoverEvent{Pos: gvcode.Position{Column: 5, Runes: 5}}, ts.ctrl.Snapshot())
	require.True(t, ts.shell.hoverActive)
	ts.startDrag(image.Pt(view.X+5, 10), image.Pt(view.X+5, 60))
	require.False(t, ts.shell.hoverActive, "the card floats over the moving text")
}

// A pane lower than the bar's width has no room for the vertical bar, which must
// not end up above the pane.
func TestEditorScrollbarStaysInASmallPane(t *testing.T) {
	t.Parallel()
	ts, _ := newScrollShell(t, longAndWideText())
	draw := func() {
		ts.ops.Reset()
		gtx := ts.gtx()
		defer op.Offset(image.Pt(0, 100)).Push(gtx.Ops).Pop()
		gtx.Constraints = layout.Exact(image.Pt(200, 5))
		ts.shell.layoutEditorScrollbars(gtx, 40)
	}
	frame := func() { draw(); ts.router.Frame(&ts.ops) }
	frame()
	for _, e := range []pointer.Event{
		{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(195, 97)},
		{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: f32.Pt(195, 98)},
	} {
		e.Source = pointer.Mouse
		ts.router.Queue(e)
		frame()
	}
	require.False(t, ts.shell.editorVBar.Dragging(), "a bar above the pane")
}
