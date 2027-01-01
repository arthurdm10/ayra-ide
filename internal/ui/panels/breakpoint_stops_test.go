package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A breakpoint on a line without code has its own mark, says why in the gutter
// and the Debug sidebar, and follows edits.
func TestBreakpointOnALineWithoutCode(t *testing.T) {
	t.Parallel()
	ts := newTestShell(t, nil)
	s, id := ts.shell, ts.shell.loadedTabID
	edit := func(text string) {
		s.editor.SetText(text)
		ts.ctrl.UpdateTabContent(id, text)
		ts.settle()
	}
	edit("# start\n\tmovq   $1, %rax\n# end\n")
	for line := range 3 {
		ts.ctrl.ToggleBreakpoint(id, line)
	}
	s.rail.btnDebug.Click()
	ts.settle()

	marks := func() (out []app.BreakpointMark) {
		for _, item := range s.debugSide.bpItems {
			out = append(out, item.mark)
		}
		return out
	}
	const below, never = "No code here: applies to the next instruction", "No code from here on: never reached"
	assert.Equal(t, []app.BreakpointMark{app.BreakpointBelow, app.PlainBreakpoint, app.BreakpointNever}, marks())
	drawn := labels(&ts.router)
	for _, want := range []string{"# start", "movq $1, %rax", "# end", below, never} {
		assert.Contains(t, drawn, want)
	}
	assert.Contains(t, s.bpGutter.HandleHover(0).Text, below)
	assert.NotContains(t, s.bpGutter.HandleHover(1).Text, "No code")
	assert.Contains(t, s.bpGutter.HandleHover(2).Text, never)

	require.NoError(t, ts.ctrl.SetBreakpointOptions(id, 0, app.BreakpointOptions{Disabled: true}))
	edit("# start\n\tmovq   $1, %rax\n\tret\n")
	assert.Equal(t, []app.BreakpointMark{app.DisabledBreakpoint, app.PlainBreakpoint, app.PlainBreakpoint}, marks())
	assert.Contains(t, labels(&ts.router), "ret")

	// The buttons lie on the card, which is a button too.
	ts.clickLabel("Edit Line 2", 0)
	ts.settle()
	assert.True(t, s.bpDialog.IsOpen())
	ts.press(key.NameEscape, 0)
	ts.settle()
	ts.clickLabel("Remove Line 2", 0)
	ts.settle()
	assert.Equal(t, []int{1, 3}, ts.ctrl.Snapshot().Breakpoints)
	ts.clickLabel("ret", 0)
	ts.settle()
	line, _ := s.editor.CaretPos()
	assert.Equal(t, 2, line, "a click on the code goes to the line")
}

func TestDisabledBreakpointHasItsOwnColor(t *testing.T) {
	t.Parallel()
	for _, id := range config.ListThemes("") {
		p := config.LoadTheme(id, "").Palette
		assert.NotEqual(t, breakpointColor(p, app.PlainBreakpoint), breakpointColor(p, app.DisabledBreakpoint), id)
	}
}

func TestFoldedBreakpoints(t *testing.T) {
	t.Parallel()
	snap := app.StateSnapshot{
		Breakpoints:    []int{3, 5, 9},
		BreakpointOpts: map[int]app.BreakpointOptions{3: {Disabled: true}, 5: {}, 9: {}},
	}
	assert.Equal(t, app.NoBreakpoint, foldedBreakpoints(snap, 6, 8))
	assert.Equal(t, app.DisabledBreakpoint, foldedBreakpoints(snap, 1, 4))
	assert.Equal(t, app.PlainBreakpoint, foldedBreakpoints(snap, 3, 5))
}
