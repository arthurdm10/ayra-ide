package panels

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/text"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/textview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/math/fixed"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const foldSource = `.intel_syntax noprefix
.globl _start
_start:
    call first
    call second
    mov eax, 60
    syscall

# first does nothing.
first:
    nop
again:
    jnz again
    ret

second:
    nop
    ret
`

var (
	foldStart  = textview.FoldRange{First: 3, Last: 6}
	foldFirst  = textview.FoldRange{First: 10, Last: 13}
	foldAgain  = textview.FoldRange{First: 12, Last: 13}
	foldSecond = textview.FoldRange{First: 16, Last: 17}
)

// newFoldShell opens foldSource as main.s in a folder of its own.
func newFoldShell(t *testing.T) (ts *testShell, file string) {
	t.Helper()
	ts = newTestShell(t, nil)
	file = filepath.Join(t.TempDir(), "main.s")
	require.NoError(t, os.WriteFile(file, []byte(foldSource), 0o644))
	ts.ctrl.OpenPath(file)
	waitUntilTrue(t, "file open", func() bool { ts.frame(); return ts.ctrl.Snapshot().ActiveTabID == "main.s" })
	ts.frame()
	ts.focus(ts.shell.editor)
	return ts, file
}

func (ts *testShell) folds() []textview.FoldRange { return ts.shell.editor.TextView().Folds() }

// caretAtLine puts the caret at the start of the 1-based line.
func (ts *testShell) caretAtLine(line int) {
	off, _ := ts.shell.editor.ConvertPos(line-1, 0)
	ts.shell.editor.SetCaret(off, off)
	ts.frame()
}

// clickText clicks in the editor, at a place relative to where its text begins.
func (ts *testShell) clickText(at image.Point) {
	ts.t.Helper()
	ts.queueTextClick(at)
	ts.frame()
	ts.frame()
}

// queueTextClick is clickText without the frames that handle the click.
func (ts *testShell) queueTextClick(at image.Point) {
	ts.t.Helper()
	i := slices.IndexFunc(ts.router.AppendSemantics(nil), func(n input.SemanticNode) bool { return n.Desc.Class == semantic.Editor && n.Desc.Bounds.Dy() > 200 })
	require.GreaterOrEqual(ts.t, i, 0, "no editor on screen")
	p := layout.FPt(ts.router.AppendSemantics(nil)[i].Desc.Bounds.Min.Add(at))
	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
	)
}

func TestFoldKeysFoldOutwardAndUnfold(t *testing.T) {
	ts, _ := newFoldShell(t)
	mods := key.ModCtrl | key.ModAlt
	ts.caretAtLine(13)
	ts.press("[", mods)
	require.Equal(t, []textview.FoldRange{foldAgain}, ts.folds(), "the innermost region folds first")
	line, _ := ts.shell.editor.CaretPos()
	assert.Equal(t, 11, line, "the caret moves to the line that stays visible")

	ts.press("[", mods)
	require.Equal(t, []textview.FoldRange{foldFirst, foldAgain}, ts.folds())
	ts.press("]", mods)
	assert.Equal(t, []textview.FoldRange{foldAgain}, ts.folds())
	assert.Equal(t, foldSource, ts.shell.editor.Text(), "folding changed the text")
}

func TestFoldAllFunctions(t *testing.T) {
	ts, _ := newFoldShell(t)
	ts.caretAtLine(11)
	ts.command(app.CmdFoldOthers)
	assert.Equal(t, []textview.FoldRange{foldStart, foldSecond}, ts.folds())
	ts.command(app.CmdFoldFunctions)
	assert.Equal(t, []textview.FoldRange{foldStart, foldFirst, foldSecond}, ts.folds())
	ts.command(app.CmdUnfoldAll)
	assert.Empty(t, ts.folds())
}

func TestFoldFollowsTyping(t *testing.T) {
	ts, _ := newFoldShell(t)
	ts.caretAtLine(17)
	ts.command(app.CmdFold)
	require.Equal(t, []textview.FoldRange{foldSecond}, ts.folds())

	ts.caretAtLine(1)
	ts.router.Queue(key.EditEvent{Text: "\n"})
	ts.frame()
	assert.Equal(t, []textview.FoldRange{{First: 17, Last: 18}}, ts.folds())

	// Without its label the region is gone, and nothing may stay hidden.
	ts.caretAtLine(17)
	at, _ := ts.shell.editor.ConvertPos(16, 0)
	ts.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at + len("second:")}})
	ts.frame()
	ts.frame()
	assert.Empty(t, ts.folds())
}

func TestStopOpensFold(t *testing.T) {
	ts, file := newFoldShell(t)
	ts.command(app.CmdFoldFunctions)
	startStoppedWithRichSnap(t, ts, debug.Snapshot{File: file, Line: 11, RIP: 0x401000})
	waitUntilTrue(t, "stop shown", func() bool { ts.frame(); return ts.ctrl.Snapshot().ActiveLine == 11 })
	ts.frame()
	assert.Equal(t, []textview.FoldRange{foldStart, foldSecond}, ts.folds())
}

func TestFocusModeFollowsCaret(t *testing.T) {
	ts, _ := newFoldShell(t)
	ts.caretAtLine(4)
	ts.command(app.CmdToggleFocusMode)
	require.Equal(t, []textview.FoldRange{foldFirst, foldSecond}, ts.folds())

	ts.caretAtLine(11) // as a jump would
	ts.frame()
	assert.Equal(t, []textview.FoldRange{foldStart, foldSecond}, ts.folds())

	ts.shell.toggleFold(16)
	ts.frame()
	assert.Equal(t, []textview.FoldRange{foldStart}, ts.folds(), "another function can be opened by hand")

	ts.command(app.CmdToggleFocusMode)
	assert.Empty(t, ts.folds())
}

func TestFoldArrowAndLabelClicks(t *testing.T) {
	ts, _ := newFoldShell(t)
	ts.shell.folds.gutter.HandleClick(15, pointer.Mouse, 1, 0)
	ts.frame()
	require.Equal(t, []textview.FoldRange{foldSecond}, ts.folds())
	assert.False(t, ts.shell.folds.gutter.HandleClick(16, pointer.Mouse, 1, 0), "a line without an arrow took the click")

	ts.frame()
	require.Equal(t, 1, ts.shell.folds.shown, "labels on screen")
	assert.Equal(t, 16, ts.shell.folds.labels[0].line)
	end, _ := ts.shell.editor.ConvertPos(15, len("second:"))
	at := ts.shell.editor.TextView().RuneCoords(end).Round()
	ts.clickText(at.Add(image.Pt(30, -3)))
	assert.Empty(t, ts.folds())
}

// The editor hands over a click on an arrow after the folds of that frame were
// applied, so the next frame must come without the user doing anything.
func TestFoldArrowClickRequestsFrame(t *testing.T) {
	ts, _ := newFoldShell(t)
	ed, gtx := ts.shell.editor, newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	x := gtx.Dp(ts.shell.folds.gutter.Width(gtx, nil, text.Parameters{}, 0))/2 - ed.GutterWidth()
	for _, left := range []gutter.GutterProvider{ts.shell.diagGutter, ts.shell.bpGutter, ts.shell.covGutter} {
		x += gtx.Dp(left.Width(gtx, nil, text.Parameters{}, 0))
	}
	start, _ := ed.ConvertPos(15, 0)
	y := ed.TextView().RuneCoords(start).Round().Y - 3

	ts.router.WakeupTime() // reading it clears earlier requests
	ts.queueTextClick(image.Pt(x, y))
	ts.frame()
	at, ok := ts.router.WakeupTime()
	require.True(t, ok && at.IsZero(), "no frame requested at once")
	ts.frame()
	assert.Equal(t, []textview.FoldRange{foldSecond}, ts.folds())
	assert.Equal(t, 1, ts.shell.folds.shown, "labels on screen")
}

func TestFoldsSurviveTabsAndRestart(t *testing.T) {
	ts, file := newFoldShell(t)
	session := filepath.Join(t.TempDir(), "session.json")
	ts.ctrl.SetSessionPath(session)
	ts.caretAtLine(17)
	ts.command(app.CmdFold)

	ts.command(app.CmdTabNew)
	waitUntilTrue(t, "scratch tab", func() bool { ts.frame(); return ts.shell.loadedTabID != "main.s" })
	require.Empty(t, ts.folds(), "the folds of one tab showed in another")
	require.True(t, ts.ctrl.SelectTab("main.s"))
	waitUntilTrue(t, "main.s", func() bool { ts.frame(); return ts.shell.loadedTabID == "main.s" })
	require.Equal(t, []textview.FoldRange{foldSecond}, ts.folds())

	ts.command(app.CmdFoldFunctions)
	ts.ctrl.Close()
	state, warnings, err := workspace.LoadSession(session)
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Equal(t, map[string][]workspace.Fold{"main.s": {{Line: 3, Text: "_start:"}, {Line: 10, Text: "first:"}, {Line: 16, Text: "second:"}}}, state.Folds)

	// While the IDE is closed, another function takes the place of "second".
	require.NoError(t, os.WriteFile(file, []byte(strings.ReplaceAll(foldSource, "second", "third")), 0o644))
	next := newTestShell(t, nil)
	next.ctrl.SetSessionPath(session)
	next.ctrl.RestoreSession()
	waitUntilTrue(t, "session", func() bool { next.frame(); return next.shell.loadedTabID == "main.s" })
	assert.Equal(t, []textview.FoldRange{foldStart, foldFirst}, next.folds())
}

func TestInlayLeavesRoomForFoldLabel(t *testing.T) {
	g := inlayGeom{size: image.Pt(500, 100), taken: func(int) int { return 80 }}
	paras := []gutter.Paragraph{{Index: 0, StartY: 12, Ascent: fixed.I(10), Runes: 3}}
	got := placeInlays(paras, func(int) (rune, bool) { return 'x', true }, map[int]string{1: "rax=1"}, func(int) int { return 40 }, g)
	require.Len(t, got, 1)
	assert.Equal(t, 120, got[0].pos.X)
}
