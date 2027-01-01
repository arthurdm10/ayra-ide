package panels

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"github.com/oligo/gvcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTipShell returns a shell with a running clock and 200 lines of text.
func newTipShell(t *testing.T) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	text := strings.Repeat("    nop\n", 200)
	ts.shell.editor.SetText(text)
	ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
	ts.settle()
	return ts
}

func (ts *testShell) wait(d time.Duration) {
	ts.now = ts.now.Add(d)
	ts.frame()
}

// rest moves the pointer to at and keeps it there until a card is due.
func (ts *testShell) rest(at image.Point) {
	ts.t.Helper()
	ts.movePointer(at)
	ts.wait(gutterTipDelay)
}

func (ts *testShell) setBreakpoint(line int, opts app.BreakpointOptions) {
	ts.t.Helper()
	require.NoError(ts.t, ts.ctrl.SetBreakpointOptions(ts.shell.loadedTabID, line-1, opts))
	ts.frame()
}

func (ts *testShell) setError(line int, message string) {
	ts.shell.diagGutter.SetDiagnostics([]app.Diagnostic{
		{DocID: ts.shell.loadedTabID, Line: line, Severity: toolchain.SeverityError, Message: message},
	}, ts.shell.loadedTabID)
}

// breakpointColumn is a point on the breakpoint column at 1-based line.
func (ts *testShell) breakpointColumn(line int) image.Point {
	return ts.gutterAt(line, ts.shell.bpGutter, ts.shell.diagGutter)
}

func TestGutterTipExplainsTheLine(t *testing.T) {
	t.Parallel()
	const want = "no such instruction: movv\nBreakpoint · if $rcx == 2\nCtrl+click to edit it"
	bp := func(ts *testShell) image.Point { return ts.breakpointColumn(3) }
	for name, at := range map[string]func(ts *testShell) image.Point{
		"diagnostic": func(ts *testShell) image.Point { return ts.gutterAt(3, ts.shell.diagGutter) },
		"breakpoint": bp,
		"number":     func(ts *testShell) image.Point { return image.Pt(-ts.gtx().Dp(14), bp(ts).Y) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := newTipShell(t)
			ts.setBreakpoint(3, app.BreakpointOptions{Condition: "$rcx == 2"})
			ts.setError(3, "no such instruction: movv")
			ts.movePointer(at(ts))
			ts.wait(gutterTipDelay - time.Millisecond)
			require.NotContains(t, labels(&ts.router), want, "shown too early")
			ts.wait(time.Millisecond)
			require.Contains(t, labels(&ts.router), want)
		})
	}
}

// The card opens beside the pointer, right below the line it explains, and not at
// the start of the text, which is a whole gutter away from the marker.
func TestGutterTipOpensBesideTheMarker(t *testing.T) {
	t.Parallel()
	for _, scale := range []float32{1, 1.3, 2} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
		ts.now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, strings.Repeat("nop\n", 5))
		ts.setBreakpoint(3, app.BreakpointOptions{})
		dp := func(v float32) int { return int(v * scale) } // ts.gtx is not scaled
		at := ts.breakpointColumn(3)
		width := ts.shell.editor.GutterWidth()
		at.X = dp(float32(at.X+width)) - width
		ts.rest(at)
		marker := ts.textPoint(at).Round()
		card := ts.tipBounds("Breakpoint\n")
		assert.Greater(t, card.Min.X, marker.X, "scale %v: under the pointer", scale)
		assert.LessOrEqual(t, card.Min.X, marker.X+dp(24), "scale %v: too far to the right", scale)
		assert.Greater(t, card.Min.Y, marker.Y, "scale %v: over the line", scale)
		assert.LessOrEqual(t, card.Min.Y, marker.Y+ts.shell.editor.TextView().GetLineHeight().Ceil()+dp(8), "scale %v: too far down", scale)
	}
}

// tipBounds is where the text of the card that starts with prefix is.
func (ts *testShell) tipBounds(prefix string) image.Rectangle {
	ts.t.Helper()
	nodes := ts.router.AppendSemantics(nil)
	i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return strings.HasPrefix(n.Desc.Label, prefix) })
	require.GreaterOrEqual(ts.t, i, 0, "no card")
	return nodes[i].Desc.Bounds
}

func TestGutterTipSaysHowToSetACondition(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	ts.setBreakpoint(3, app.BreakpointOptions{})
	at := ts.breakpointColumn(3)
	ts.rest(at)
	require.Contains(t, labels(&ts.router), "Breakpoint\nCtrl+click to add a condition")

	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: ts.textPoint(at), Modifiers: key.ModCtrl},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: ts.textPoint(at), Modifiers: key.ModCtrl},
	)
	ts.settle()
	require.True(t, ts.shell.bpDialog.IsOpen(), "Ctrl+click did not do what the card says")
	require.Contains(t, labels(&ts.router), conditionHelp)
}

func TestGutterTipOnlyWithSomethingToSay(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	ts.setBreakpoint(3, app.BreakpointOptions{Condition: "$rcx == 2"})
	at := ts.breakpointColumn(3)
	ts.rest(ts.breakpointColumn(5))
	assert.False(t, ts.shell.hoverActive, "a card on a line without markers")
	ts.rest(image.Pt(10, at.Y))
	assert.False(t, ts.shell.gutterTip.shown, "a card of the gutter over the text")
	ts.rest(at)
	assert.True(t, ts.shell.hoverActive, "no card on the marked line")
	ts.movePointer(image.Pt(10, at.Y))
	assert.False(t, ts.shell.hoverActive, "the card stayed after the pointer left the gutter")
}

func TestGutterTipFollowsTheLineUnderThePointer(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	ts.setBreakpoint(3, app.BreakpointOptions{LogMessage: "a"})
	ts.setBreakpoint(6, app.BreakpointOptions{LogMessage: "b"})
	ts.rest(ts.breakpointColumn(3))
	require.Contains(t, labels(&ts.router), "Breakpoint · log: a\nCtrl+click to edit it")

	view := ts.shell.editor.TextView()
	view.ScrollRel(0, 3*view.GetLineHeight().Round())
	ts.frame()
	require.False(t, ts.shell.hoverActive, "the card of the line that scrolled away stayed")
	ts.wait(gutterTipDelay)
	require.Contains(t, labels(&ts.router), "Breakpoint · log: b\nCtrl+click to edit it")
}

func TestGutterTipStaysClosed(t *testing.T) {
	t.Parallel()
	for name, dismiss := range map[string]func(ts *testShell, at image.Point){
		"escape": func(ts *testShell, _ image.Point) {
			ts.rest(ts.breakpointColumn(3))
			require.True(ts.t, ts.shell.hoverActive)
			ts.press(key.NameEscape, 0)
		},
		"press": func(ts *testShell, at image.Point) {
			ts.rest(at)
			require.True(ts.t, ts.shell.hoverActive)
			ts.queueTextClick(at)
			ts.frame()
		},
		// The first event of the line is the press, as with a touch screen.
		"press on arrival": func(ts *testShell, at image.Point) {
			ts.setError(3, "still here")
			ts.queueTextClick(at)
			ts.frame()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := newTipShell(t)
			ts.setError(3, "still here")
			ts.setBreakpoint(3, app.BreakpointOptions{Condition: "$rcx == 2"})
			ts.setBreakpoint(6, app.BreakpointOptions{LogMessage: "b"})
			dismiss(ts, ts.breakpointColumn(3))
			ts.settle()
			ts.wait(time.Second)
			require.False(t, ts.shell.hoverActive, "the card came back: %q", ts.shell.hoverDoc.Summary)

			ts.rest(ts.breakpointColumn(6))
			require.Contains(t, labels(&ts.router), "Breakpoint · log: b\nCtrl+click to edit it")
		})
	}
}

func TestGutterTipReplacesTheTextCard(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	ts.shell.handleHoverEvent(gvcode.HoverEvent{Pos: gvcode.Position{Line: 0, Column: 5, Runes: 5}}, ts.ctrl.Snapshot())
	require.True(t, ts.shell.hoverActive, "no card for the instruction")
	ts.movePointer(ts.breakpointColumn(5))
	require.False(t, ts.shell.hoverActive)
}

// The card must not reach past the text area: gvcode cuts it off there.
func TestGutterTipFitsTheEditor(t *testing.T) {
	t.Parallel()
	for _, scale := range []float32{1, 1.5} {
		for _, scrolled := range []int{0, 300} {
			ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
			ts.now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			text := longAndWideText()
			ts.shell.editor.SetText(text)
			ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, text)
			ts.settle()
			view := ts.shell.editor.TextView()
			view.ScrollRel(scrolled, 0)
			ts.frame()
			message := strings.Repeat("too long ", 30)
			ts.setError(3, message)
			at := ts.breakpointColumn(3)
			at.X = -ts.gtx().Dp(14)
			ts.rest(at)
			nodes := ts.router.AppendSemantics(nil)
			i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Label == message })
			require.GreaterOrEqual(t, i, 0, "no card")
			got := nodes[i].Desc.Bounds
			left := ts.textPoint(image.Point{}).Round().X
			require.GreaterOrEqual(t, got.Min.X, left-ts.shell.editor.GutterWidth(), "scale %v, scrolled %d", scale, scrolled)
			require.LessOrEqual(t, got.Max.X, left+view.Viewport().Dx(), "scale %v, scrolled %d", scale, scrolled)
		}
	}
}

func TestGutterTipClosesUnderADialog(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	ts.setBreakpoint(3, app.BreakpointOptions{Condition: "$rcx == 2"})
	ts.rest(ts.breakpointColumn(3))
	require.True(t, ts.shell.hoverActive)
	ts.shell.SetSettingsOpen(true)
	ts.settle()
	ts.wait(time.Second)
	require.False(t, ts.shell.hoverActive, "the card is still open")
	require.Equal(t, -1, ts.ringLine(), "the ring is still there")
}

func TestGutterTipFitsTheWindow(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	message := strings.Repeat("too long ", 67)
	visible := ts.shell.covGutter.visible
	line := visible[len(visible)-2].Index + 1
	ts.setError(line, message)
	ts.rest(ts.breakpointColumn(line))
	nodes := ts.router.AppendSemantics(nil)
	i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Label == message })
	require.GreaterOrEqual(t, i, 0, "no card")
	got := nodes[i].Desc.Bounds
	require.Greater(t, got.Dy(), 40, "the message is cut off")
	require.True(t, got.In(image.Rect(0, 0, ts.w, ts.h)), "the card is at %v", got)
}

func TestPausedLineTipKeepsTheBreakpoint(t *testing.T) {
	t.Parallel()
	ts := newTipShell(t)
	ts.setBreakpoint(3, app.BreakpointOptions{Condition: "$rcx == 2"})
	g := ts.shell.bpGutter
	g.SetActiveLine(3)
	hi := g.HandleHover(2)
	require.NotNil(t, hi)
	require.Equal(t, "Active RIP (line 3)\nBreakpoint · if $rcx == 2\nCtrl+click to edit it", hi.Text)
}
