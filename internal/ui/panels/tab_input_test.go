package panels

import (
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/text"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/textview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertSwitched checks that the frame brought other.s to the editor, untouched.
func (ts *testShell) assertSwitched() {
	ts.t.Helper()
	require.Equal(ts.t, "other.s", ts.shell.loadedTabID)
	assert.Equal(ts.t, otherSrc, ts.shell.editor.Text())
	assert.Zero(ts.t, ts.shell.editor.SelectionLen(), "selection in the new tab")
}

// queueClickAt is clickAt without the frames that handle the click.
func (ts *testShell) queueClickAt(at f32.Point) {
	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
	)
}

func (ts *testShell) tabText(id string) string {
	ts.t.Helper()
	text, ok := ts.ctrl.TabContent(id)
	require.True(ts.t, ok, "tab %s", id)
	return text
}

// TestFindBarInputStaysOnThePaintedTab: Enter and the buttons of the find bar,
// queued before a tab switch is drawn, act on the tab that was on screen.
func TestFindBarInputStaysOnThePaintedTab(t *testing.T) {
	t.Parallel()
	replaced := strings.Replace(shownSrc, "nop", "hlt", 1)
	enter := key.Event{Name: key.NameReturn, State: key.Press}
	for name, tc := range map[string]struct {
		queue func(ts *testShell)
		want  string // main.s afterwards
	}{
		"enter in find":    {func(ts *testShell) { ts.router.Queue(enter) }, shownSrc},
		"enter in replace": {func(ts *testShell) { ts.router.Queue(enter) }, replaced},
		"all button":       {func(ts *testShell) { ts.queueClickAt(center(ts.lastBounds("All"))) }, replaced},
	} {
		t.Run(name, func(t *testing.T) {
			ts, _, _ := shownTabShell(t)
			ts.command(app.CmdReplace)
			ts.shell.findBar.findInput.SetText("nop")
			ts.shell.findBar.replaceInput.SetText("hlt")
			field := &ts.shell.findBar.findInput
			if name == "enter in replace" {
				field = &ts.shell.findBar.replaceInput
			}
			ts.focus(field)

			require.True(t, ts.ctrl.SelectTab("other.s"))
			tc.queue(ts)
			ts.frame()

			ts.assertSwitched()
			assert.Equal(t, tc.want, ts.tabText("main.s"))
			assert.Equal(t, otherSrc, ts.tabText("other.s"))
		})
	}
}

// gutterAt returns where the marker of the 1-based line is in the gutter column
// after the providers in left.
func (ts *testShell) gutterAt(line int, column gutter.GutterProvider, left ...gutter.GutterProvider) image.Point {
	gtx := ts.gtx()
	width := func(p gutter.GutterProvider) int { return gtx.Dp(p.Width(gtx, nil, text.Parameters{}, 0)) }
	ed := ts.shell.editor
	x := width(column)/2 - ed.GutterWidth()
	for _, p := range left {
		x += width(p) + gtx.Dp(2)
	}
	start, _ := ed.ConvertPos(line-1, 0)
	return image.Pt(x, ed.TextView().RuneCoords(start).Round().Y-3)
}

func TestBreakpointClickStaysOnThePaintedTab(t *testing.T) {
	t.Parallel()
	ts, _, _ := shownTabShell(t)
	at := ts.gutterAt(2, ts.shell.bpGutter, ts.shell.diagGutter)

	require.True(t, ts.ctrl.SelectTab("other.s"))
	ts.queueTextClick(at)
	ts.frame()
	ts.frame()

	ts.assertSwitched()
	_, onShown := ts.ctrl.BreakpointAt("main.s", 1)
	_, onOther := ts.ctrl.BreakpointAt("other.s", 1)
	assert.True(t, onShown, "no breakpoint where the click was")
	assert.False(t, onOther, "breakpoint in the new tab")
}

func TestFoldClickStaysOnThePaintedTab(t *testing.T) {
	t.Parallel()
	ts, _, _ := shownTabShell(t)
	at := ts.gutterAt(1, ts.shell.folds.gutter, ts.shell.diagGutter, ts.shell.bpGutter, ts.shell.covGutter)

	require.True(t, ts.ctrl.SelectTab("other.s"))
	ts.queueTextClick(at)
	ts.frame()
	ts.frame()

	ts.assertSwitched()
	assert.Empty(t, ts.folds(), "the new tab was folded")
	require.True(t, ts.ctrl.SelectTab("main.s"))
	ts.frame()
	assert.Equal(t, []textview.FoldRange{{First: 1, Last: 2}}, ts.folds())
}

// TestInputAtAReplacedTextIsDropped: the tab that was on screen was read again
// from disk before the input for it is applied, so its places mean something else.
func TestInputAtAReplacedTextIsDropped(t *testing.T) {
	t.Parallel()
	const changed = "nop\n    hlt\n    nop\n"
	reload := func(ts *testShell, root string) {
		require.True(ts.t, ts.ctrl.SelectTab("other.s"))
		require.NoError(ts.t, os.WriteFile(filepath.Join(root, "main.s"), []byte(changed), 0o600))
		ts.ctrl.CheckDisk()
		require.Equal(ts.t, changed, ts.tabText("main.s"))
	}
	t.Run("replace", func(t *testing.T) {
		for _, label := range []string{"Enter", "All"} {
			ts, _, root := shownTabShell(t)
			ts.command(app.CmdReplace)
			ts.shell.findBar.findInput.SetText("nop")
			ts.shell.findBar.replaceInput.SetText("int3")
			ts.focus(&ts.shell.findBar.replaceInput)
			reload(ts, root)
			if label == "Enter" {
				ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
			} else {
				ts.queueClickAt(center(ts.lastBounds(label)))
			}
			ts.frame()

			ts.assertSwitched()
			assert.Equal(t, changed, ts.tabText("main.s"), label)
			assert.Equal(t, otherSrc, ts.tabText("other.s"), label)

			ts.press(key.NameReturn, 0) // for the tab now shown
			assert.Equal(t, strings.Replace(otherSrc, "nop", "int3", 1), ts.tabText("other.s"), label)
		}
	})
	t.Run("breakpoint click", func(t *testing.T) {
		ts, _, root := shownTabShell(t)
		at := ts.gutterAt(2, ts.shell.bpGutter, ts.shell.diagGutter)
		reload(ts, root)
		ts.queueTextClick(at)
		ts.frame()
		ts.frame()

		ts.assertSwitched()
		for _, id := range []string{"main.s", "other.s"} {
			_, set := ts.ctrl.BreakpointAt(id, 1)
			assert.False(t, set, id)
		}
	})
}

// clipboardArrives delivers the text that Ctrl+V asked for.
func (ts *testShell) clipboardArrives(text string) {
	ts.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser {
		return io.NopCloser(strings.NewReader(text))
	}})
	ts.frame()
}

var ctrlV = key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press}

// TestPasteOfAnotherTabIsDropped: the text arrives a frame after Ctrl+V, and
// another tab can be on screen by then.
func TestPasteOfAnotherTabIsDropped(t *testing.T) {
	t.Parallel()
	for name, clip := range map[string]string{"text": "hlt", "line": "    hlt\n"} {
		t.Run(name, func(t *testing.T) {
			ts, _, _ := shownTabShell(t)
			ts.focus(ts.shell.editor)
			ts.router.Queue(ctrlV)
			ts.frame()

			require.True(t, ts.ctrl.SelectTab("other.s"))
			ts.frame()
			ts.shell.editor.SetCaret(0, 5) // a paste would replace this
			ts.clipboardArrives(clip)

			assert.Equal(t, otherSrc, ts.shell.editor.Text())
			assert.Equal(t, 5, ts.shell.editor.SelectionLen())
			assert.Equal(t, shownSrc, ts.tabText("main.s"))
			assert.Equal(t, otherSrc, ts.tabText("other.s"))
			assert.Contains(t, strings.Join(ts.ctrl.Snapshot().Logs, "\n"), "paste into main.s was not applied")
		})
	}
}

func TestPasteIntoTheTabThatAskedForIt(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		away       bool // switch to another tab and back while the text is on its way
		clip, want string
	}{
		"text":          {false, "hlt ", "hlt " + shownSrc},
		"line":          {false, "    hlt\n", "    hlt\n" + shownSrc},
		"away and back": {true, "hlt ", "hlt " + shownSrc},
	} {
		t.Run(name, func(t *testing.T) {
			ts, _, _ := shownTabShell(t)
			ts.focus(ts.shell.editor)
			ts.router.Queue(ctrlV)
			ts.frame()
			if tc.away {
				require.True(t, ts.ctrl.SelectTab("other.s"))
				ts.frame()
				require.True(t, ts.ctrl.SelectTab("main.s"))
				ts.frame()
			}
			ts.clipboardArrives(tc.clip)

			assert.Equal(t, tc.want, ts.shell.editor.Text())
			assert.Equal(t, tc.want, ts.tabText("main.s"))
			ts.press("Z", key.ModShortcut)
			assert.Equal(t, shownSrc, ts.shell.editor.Text(), "undo of the paste")
		})
	}
}

// TestInputBeforeATabClickStaysOnThePaintedTab: the tab strip is laid out before
// the find bar and the editor, and can load another tab between them.
func TestInputBeforeATabClickStaysOnThePaintedTab(t *testing.T) {
	t.Parallel()
	t.Run("enter in replace", func(t *testing.T) {
		ts, _, _ := shownTabShell(t)
		ts.command(app.CmdReplace)
		ts.shell.findBar.findInput.SetText("nop")
		ts.shell.findBar.replaceInput.SetText("hlt")
		ts.focus(&ts.shell.findBar.replaceInput)
		tab := center(ts.lastBounds("other.s"))

		ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		ts.queueClickAt(tab)
		ts.frame()
		ts.frame()

		require.Equal(t, "other.s", ts.shell.loadedTabID, "the click missed the tab")
		assert.Equal(t, strings.Replace(shownSrc, "nop", "hlt", 1), ts.tabText("main.s"))
		assert.Equal(t, otherSrc, ts.tabText("other.s"))
	})
	t.Run("breakpoint click", func(t *testing.T) {
		ts, _, _ := shownTabShell(t)
		at := ts.gutterAt(2, ts.shell.bpGutter, ts.shell.diagGutter)
		tab := center(ts.lastBounds("other.s"))

		ts.queueTextClick(at)
		ts.queueClickAt(tab)
		ts.frame()
		ts.frame()

		require.Equal(t, "other.s", ts.shell.loadedTabID, "the click missed the tab")
		_, onShown := ts.ctrl.BreakpointAt("main.s", 1)
		_, onOther := ts.ctrl.BreakpointAt("other.s", 1)
		assert.True(t, onShown, "no breakpoint where the click was")
		assert.False(t, onOther, "breakpoint in the new tab")
	})
}
