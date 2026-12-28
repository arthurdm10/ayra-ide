package panels

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// typedTabShell is shownTabShell with the editor focused, ready for typing.
func typedTabShell(t *testing.T) (*testShell, string) {
	t.Helper()
	ts, _, root := shownTabShell(t)
	ts.focus(ts.shell.panelTag(panelEditor))
	ts.shell.editor.SetCaret(0, 0)
	ts.frame()
	require.Equal(t, shownSrc, ts.shell.editor.Text())
	return ts, root
}

// queueTypeAndSave queues a typed "#" and Ctrl+S, without a frame.
func (ts *testShell) queueTypeAndSave() {
	ts.router.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "#"},
		key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press},
	)
}

func (ts *testShell) content(id string) string {
	ts.t.Helper()
	require.True(ts.t, ts.ctrl.SelectTab(id) || ts.ctrl.Snapshot().ActiveTabID == id)
	return ts.ctrl.Snapshot().ActiveContent
}

// TestQueuedKeysStayOnTheShownTab: a debugger stop switches files before the
// next frame. Keys queued meanwhile act on the file that was on screen.
func TestQueuedKeysStayOnTheShownTab(t *testing.T) {
	t.Parallel()
	ts, root := typedTabShell(t)

	require.True(t, ts.ctrl.SelectTab("other.s"))
	ts.queueTypeAndSave()
	ts.frame()

	assert.Equal(t, "#"+shownSrc, readText(t, root, "main.s"))
	assert.Equal(t, otherSrc, readText(t, root, "other.s"))
	assert.Equal(t, otherSrc, ts.shell.editor.Text(), "the new tab is shown on the same frame")
	assert.Equal(t, "#"+shownSrc, ts.content("main.s"))
	assert.Equal(t, otherSrc, ts.content("other.s"))
}

func TestQueuedKeysOfAClosedTabReachNoOtherFile(t *testing.T) {
	t.Parallel()
	ts, root := typedTabShell(t)

	require.True(t, ts.ctrl.CloseTab("main.s"))
	ts.queueTypeAndSave()
	ts.frame()

	assert.Equal(t, shownSrc, readText(t, root, "main.s"))
	assert.Equal(t, otherSrc, readText(t, root, "other.s"))
	assert.Equal(t, otherSrc, ts.shell.editor.Text())
	assert.False(t, ts.ctrl.Snapshot().Tabs[0].Dirty)
}

func TestQueuedKeysDoNotOverwriteAReload(t *testing.T) {
	t.Parallel()
	ts, root := typedTabShell(t)
	const changed = "changed:\n    hlt\n"

	require.True(t, ts.ctrl.SelectTab("other.s"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte(changed), 0o600))
	ts.ctrl.CheckDisk()
	ts.queueTypeAndSave()
	ts.frame()

	assert.Equal(t, changed, readText(t, root, "main.s"))
	assert.Equal(t, otherSrc, readText(t, root, "other.s"))
	assert.Equal(t, changed, ts.content("main.s"))
	assert.Equal(t, otherSrc, ts.content("other.s"))
	assert.Contains(t, strings.Join(ts.ctrl.Snapshot().Logs, "\n"), "keys typed in main.s were not applied")
}

// TestQueuedRunBuildsTheReloadedText: the editor's replaced text is not built.
func TestQueuedRunBuildsTheReloadedText(t *testing.T) {
	t.Parallel()
	ts, backend, root := shownTabShell(t)
	ts.focus(ts.shell.panelTag(panelEditor))
	const changed = "changed:\n    hlt\n"

	require.True(t, ts.ctrl.SelectTab("other.s"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte(changed), 0o600))
	ts.ctrl.CheckDisk()
	ts.router.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "#"},
		key.Event{Name: key.NameF5, Modifiers: key.ModShortcut, State: key.Press},
	)
	ts.frame()

	select {
	case req := <-backend.reqs:
		assert.Equal(t, changed, cmp.Or(req.Source, readText(t, root, "main.s")), "built the replaced text")
	case <-time.After(2 * time.Second):
		require.FailNow(t, "nothing was built", "log: %q", ts.ctrl.Snapshot().Logs)
	}
}

// TestQueuedKeysDoNotUndoAPaletteFormat: a palette command of the same frame
// replaces the held tab's text.
func TestQueuedKeysDoNotUndoAPaletteFormat(t *testing.T) {
	t.Parallel()
	ts, _ := typedTabShell(t)
	const unformatted = "_start:\nnop\n      ret\n"
	ts.ctrl.UpdateTabContent("main.s", unformatted)
	ts.ctrl.SelectTab("other.s")
	ts.ctrl.SelectTab("main.s")
	ts.frame()
	require.Equal(t, unformatted, ts.shell.editor.Text())

	ts.shell.paletteChosen = app.CmdFormatDocument
	require.True(t, ts.ctrl.SelectTab("other.s"))
	ts.queueTypeAndSave()
	ts.frame()

	got := ts.content("main.s")
	assert.NotEqual(t, unformatted, got)
	assert.NotContains(t, got, "#")
}

// TestPaintedTextIsKeptUntilTheNextFrame: a switch that arrives after the editor
// is painted must not load the new tab under keys typed at the painted one.
func TestPaintedTextIsKeptUntilTheNextFrame(t *testing.T) {
	t.Parallel()
	ts, _ := typedTabShell(t)

	require.True(t, ts.ctrl.SelectTab("other.s"))
	ts.shell.refreshState() // as at the end of a frame

	assert.Equal(t, shownSrc, ts.shell.editor.Text())
	ts.frame()
	assert.Equal(t, otherSrc, ts.shell.editor.Text())
}

// TestAQueuedShortcutThatSwitchesTabsTakesTheNextKey: a command that itself
// brings up a tab hands it the keys after it.
func TestAQueuedShortcutThatSwitchesTabsTakesTheNextKey(t *testing.T) {
	t.Parallel()
	ts, root := typedTabShell(t)
	ts.ctrl.UpdateTabContent("third.s", "# third\n")

	require.True(t, ts.ctrl.SelectTab("other.s"))
	// Ctrl+Tab steps from main.s, which is on screen, to other.s, then on to third.s.
	next := key.Event{Name: key.NameTab, Modifiers: key.ModCtrl, State: key.Press}
	ts.router.Queue(next, next, key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press})
	ts.frame()

	assert.Equal(t, "# third\n", readText(t, root, "third.s"))
}
