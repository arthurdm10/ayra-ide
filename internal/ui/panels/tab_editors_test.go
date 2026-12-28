package panels

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// show switches to tab id, which has to have text, and draws it.
func (ts *testShell) show(id, text string) {
	ts.t.Helper()
	require.True(ts.t, ts.ctrl.SelectTab(id), "tab %s", id)
	ts.frame()
	ts.frame()
	ts.assertShows(id, text)
}

func (ts *testShell) assertShows(id, text string) {
	ts.t.Helper()
	require.Equal(ts.t, id, ts.shell.loadedTabID)
	assert.Equal(ts.t, text, ts.shell.editor.Text(), "the editor")
	assert.Equal(ts.t, text, ts.tabText(id), "the tab")
}

func (ts *testShell) typeAtStart(text string) {
	ts.router.Queue(key.EditEvent{Text: text})
	ts.frame()
}

func (ts *testShell) undo() { ts.press("Z", key.ModShortcut) }
func (ts *testShell) redo() { ts.press("Z", key.ModShortcut|key.ModShift) }

func TestUndoHistorySurvivesTabSwitches(t *testing.T) {
	t.Parallel()
	ts, _, _ := shownTabShell(t)
	ts.focus(ts.shell.editor)
	ts.typeAtStart("# a\n")
	ts.assertShows("main.s", "# a\n"+shownSrc)

	ts.show("other.s", otherSrc)
	require.True(t, ts.focused(ts.shell.editor), "the focus stayed on the hidden editor")
	ts.undo()
	ts.assertShows("other.s", otherSrc) // nothing to undo here
	ts.typeAtStart("# b\n")
	ts.assertShows("other.s", "# b\n"+otherSrc)

	ts.show("main.s", "# a\n"+shownSrc)
	ts.undo()
	ts.assertShows("main.s", shownSrc)
	ts.show("other.s", "# b\n"+otherSrc)
	ts.show("main.s", shownSrc)
	ts.redo()
	ts.assertShows("main.s", "# a\n"+shownSrc)
	ts.show("other.s", "# b\n"+otherSrc)
	ts.undo()
	ts.assertShows("other.s", otherSrc)
	assert.Equal(t, "# a\n"+shownSrc, ts.tabText("main.s"))
}

// TestTextReplacedInAHiddenTabIsOneUndoStep: a reload from disk and a rename
// change the text of a tab whose editor is hidden.
func TestTextReplacedInAHiddenTabIsOneUndoStep(t *testing.T) {
	t.Parallel()
	const reloaded = "other:\n    hlt\n    ret\n# from disk\n"
	for name, tc := range map[string]struct {
		replace func(ts *testShell, root string)
		want    string
	}{
		"reload": {func(ts *testShell, root string) {
			require.NoError(ts.t, os.WriteFile(filepath.Join(root, "other.s"), []byte(reloaded), 0o600))
			ts.ctrl.CheckDisk()
		}, reloaded},
		"rename": {func(ts *testShell, _ string) {
			require.NoError(ts.t, ts.ctrl.RenameSymbol("other.s", 0, "another"))
		}, strings.Replace(otherSrc, "other", "another", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			ts, _, root := shownTabShell(t)
			ts.focus(ts.shell.editor)
			ts.show("other.s", otherSrc)
			ts.typeAtStart("x")
			ts.undo()
			ts.show("main.s", shownSrc)

			tc.replace(ts, root)
			ts.frame()
			ts.assertShows("main.s", shownSrc)

			ts.show("other.s", tc.want)
			ts.undo()
			ts.assertShows("other.s", otherSrc)
			ts.redo()
			ts.assertShows("other.s", tc.want)
		})
	}
}

func TestClosedTabsAndReplacedWorkspacesLeaveNoHistory(t *testing.T) {
	t.Parallel()
	for name, replace := range map[string]func(ts *testShell, root string){
		"closed": func(ts *testShell, _ string) {
			require.True(ts.t, ts.ctrl.CloseTab("other.s"))
			ts.show("third.s", otherSrc)
			require.NoError(ts.t, ts.ctrl.OpenFile("other.s"))
			ts.frame()
		},
		"folder opened again": func(ts *testShell, root string) {
			seq := ts.ctrl.Snapshot().WorkspaceSeq
			ts.ctrl.OpenFolder(root)
			waitUntilTrue(ts.t, "folder opened", func() bool { return ts.ctrl.Snapshot().WorkspaceSeq > seq })
			ts.frame()
			require.NoError(ts.t, ts.ctrl.OpenFile("other.s"))
			ts.frame()
		},
	} {
		t.Run(name, func(t *testing.T) {
			ts, _, root := shownTabShell(t)
			ts.focus(ts.shell.editor)
			ts.show("other.s", otherSrc)
			ts.typeAtStart("x")
			ts.undo() // the tab is clean, and has something to redo
			ts.show("main.s", shownSrc)

			replace(ts, root)

			ts.focus(ts.shell.editor)
			ts.redo()
			ts.assertShows("other.s", otherSrc)
		})
	}
}

func TestHiddenEditorsAreBounded(t *testing.T) {
	t.Parallel()
	ts, _, root := shownTabShell(t)
	for i := range maxHiddenEditors + 4 {
		name := fmt.Sprintf("n%d.s", i)
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(shownSrc), 0o600))
		require.NoError(t, ts.ctrl.OpenFile(name))
		ts.frame()
	}
	assert.Len(t, ts.shell.hidden, maxHiddenEditors)
	ts.show("main.s", shownSrc) // dropped first, and loaded again

	ts.ctrl.NewScratchTab("")
	ts.frame()
	big := strings.Repeat("nop\n", maxHiddenRunes/4+1)
	ts.shell.editor.SetText(big)
	ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, big)
	id := ts.shell.loadedTabID
	require.True(t, ts.ctrl.SelectTab("other.s"))
	ts.frame()
	assert.Empty(t, ts.shell.hidden, "an editor too large to keep, and all shown before it")
	assert.True(t, ts.tabText(id) == big, "the text of the tab")
}

// TestCompletionListDoesNotOutliveItsTab: the list takes Enter from its editor.
func TestCompletionListDoesNotOutliveItsTab(t *testing.T) {
	t.Parallel()
	ts, _, _ := shownTabShell(t)
	ts.focus(ts.shell.editor)
	ts.typeAtStart("m")
	ts.frame()
	require.True(t, ts.shell.completion.IsActive(), "no completion list")
	ts.show("other.s", otherSrc)
	ts.show("main.s", "m"+shownSrc)
	ts.press(key.NameReturn, 0)
	ts.assertShows("main.s", "m\n"+shownSrc)
}
