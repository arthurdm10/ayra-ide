package panels

import (
	"fmt"
	"image"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// topRow lists the buttons of the toolbar's first row in Tab order.
func topRow(s *Shell) (btns []*widget.Clickable, labels []string) {
	return []*widget.Clickable{&s.btnRun, &s.btnDebug, &s.btnAsm, &s.btnSyntax, &s.btnLearn, &s.btnSettings},
		[]string{s.keyLabel("Run", app.CmdRun), s.keyLabel("Debug", app.CmdDebugContinue), "ASM: GAS", "Syntax: Intel", "Learn", "Settings"}
}

// topBounds returns the screen area of the highest button that holds label:
// the Explorer has a "Learn" button too, below the toolbar.
func (ts *testShell) topBounds(label string) image.Rectangle {
	ts.t.Helper()
	nodes := map[input.SemanticID]input.SemanticNode{}
	var found []input.SemanticNode
	for _, n := range ts.router.AppendSemantics(nil) {
		nodes[n.ID] = n
		if n.Desc.Label == label {
			found = append(found, n)
		}
	}
	require.NotEmpty(ts.t, found, "no %q on screen", label)
	var top image.Rectangle
	for i, n := range found {
		for n.ID != 0 && n.Desc.Gestures&input.ClickGesture == 0 {
			n = nodes[n.ParentID]
		}
		if i == 0 || n.Desc.Bounds.Min.Y < top.Min.Y {
			top = n.Desc.Bounds
		}
	}
	return top
}

// Narrow windows and high zoom leave the top row less width than it needs, so
// it wraps instead of cutting its labels.
func TestTopToolbarRowFits(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{1280, 800, 1}, {860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2}, {1280, 800, 2.5}, {640, 540, 1}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = tt.scale })
			ts.w, ts.h = 4000, tt.h
			ts.settle()
			_, names := topRow(ts.shell)
			natural := map[string]image.Point{}
			for _, l := range names {
				natural[l] = ts.topBounds(l).Size()
			}
			ts.w = tt.w
			ts.settle()
			window := image.Rect(0, 0, tt.w, tt.h)
			for _, l := range names {
				b := ts.topBounds(l)
				assert.True(t, b.In(window), "%s at %v is outside the window", l, b)
				assert.Equal(t, natural[l], b.Size(), "%s is cut", l)
			}
		})
	}
}

func TestTopToolbarRowKeepsItsPlaceWhenWide(t *testing.T) {
	ts := newTestShell(t, nil)
	_, names := topRow(ts.shell)
	run := ts.topBounds(names[0])
	for _, l := range names {
		assert.Equal(t, run.Min.Y, ts.topBounds(l).Min.Y, "%s is on the one line", l)
	}
	assert.Equal(t, 1280-12, ts.topBounds("Settings").Max.X, "Settings ends at the right inset")
}

func TestToolbarBrandIcon(t *testing.T) {
	ts := newTestShell(t, nil)
	assert.Equal(t, image.Pt(128, 128), ts.shell.brandIcon.Size())
}

func TestTopToolbarRowTabOrder(t *testing.T) {
	for _, w := range []int{1280, 500} {
		ts := newTestShell(t, nil)
		ts.w = w
		ts.settle()
		btns, names := topRow(ts.shell)
		ts.focus(btns[0])
		for i := 1; i < len(btns); i++ {
			ts.router.MoveFocus(key.FocusForward)
			ts.settle()
			assert.True(t, ts.focused(btns[i]), "width %d: Tab reaches %s", w, names[i])
		}
	}
}
