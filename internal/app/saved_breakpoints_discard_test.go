package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// Two ret lines, so that a line number of the edited text also fits the other one.
const twoRets = "a:\n    ret\nb:\n    ret\n"

// dirtyWithBreakpoint opens twoRets, adds two lines at the top and puts a
// breakpoint on the first ret, which the editor then has on line 4: in the file,
// line 4 is the second ret. The debounced save of that is on disk.
func dirtyWithBreakpoint(t *testing.T, session, root string) *Controller {
	t.Helper()
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	c.UpdateTabContent("main.s", "# one\n# two\n"+twoRets)
	c.ToggleBreakpoint("main.s", 3)
	c.saveBreakpoints() // what the debounced goroutine does
	require.Equal(t, []int{4}, savedLines(t, session, root))
	return c
}

func savedLines(t *testing.T, session, root string) (lines []int) {
	t.Helper()
	for _, bp := range savedState(t, session, root).Breakpoints["main.s"] {
		lines = append(lines, bp.Line)
	}
	return lines
}

// discardAndOpen runs action, which is held for the unsaved edits, discards them
// and waits until a folder is open again.
func discardAndOpen(t *testing.T, c *Controller, action func()) {
	t.Helper()
	const opened = "[workspace] opened "
	count := strings.Count(logText(c), opened)
	action()
	require.NotNil(t, c.Snapshot().Unsaved)
	_, err := c.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err)
	waitUntil(t, 5*time.Second, "folder open", func() bool { return strings.Count(logText(c), opened) > count })
}

func TestDiscardedEditsDoNotMoveSavedBreakpoints(t *testing.T) {
	other := sourceFolder(t, map[string]string{"main.s": "nop\n"})
	first := map[string]map[int]BreakpointOptions{"main.s": {2: {}}}
	for name, leave := range map[string]func(t *testing.T, c *Controller, root string){
		"quit": func(t *testing.T, c *Controller, _ string) {
			require.False(t, c.RequestQuit())
			quit, err := c.ResolveUnsaved(UnsavedDiscard)
			require.NoError(t, err)
			require.True(t, quit)
			c.Close()
		},
		"open another folder": func(t *testing.T, c *Controller, _ string) {
			discardAndOpen(t, c, func() { c.OpenFolder(other) })
		},
		"reopen the folder": func(t *testing.T, c *Controller, root string) {
			discardAndOpen(t, c, func() { c.OpenFolder(root) })
			assert.Equal(t, first, allBreakpoints(c))
		},
		"close the folder": func(t *testing.T, c *Controller, _ string) {
			c.CloseFolder()
			_, err := c.ResolveUnsaved(UnsavedDiscard)
			require.NoError(t, err)
			require.Empty(t, c.Snapshot().WorkspaceRoot)
		},
	} {
		t.Run(name, func(t *testing.T) {
			session := newSessionPath(t)
			root := sourceFolder(t, map[string]string{"main.s": twoRets})
			c := dirtyWithBreakpoint(t, session, root)
			leave(t, c, root)
			c.Close()
			assert.Equal(t, []int{2}, savedLines(t, session, root))

			next := sessionController(t, session)
			openFolderAndWait(t, next, root)
			assert.Equal(t, first, allBreakpoints(next))
		})
	}
}

func TestDiscardedLinesKeepNoBreakpoint(t *testing.T) {
	for name, tc := range map[string]struct {
		edit   func(c *Controller)
		stored []int
	}{
		"on a line only the edits have": {
			edit: func(c *Controller) {
				c.UpdateTabContent("main.s", "    ret\n"+twoRets)
				c.ToggleBreakpoint("main.s", 0)
			},
		},
		"on a line the edits removed": {
			edit: func(c *Controller) {
				c.ToggleBreakpoint("main.s", 3)
				c.saveBreakpoints()
				c.UpdateTabContent("main.s", "a:\n    ret\nb:\n")
			},
			stored: []int{4},
		},
	} {
		t.Run(name, func(t *testing.T) {
			session := newSessionPath(t)
			root := sourceFolder(t, map[string]string{"main.s": twoRets})
			c := sessionController(t, session)
			openFolderAndWait(t, c, root)
			tc.edit(c)
			c.saveBreakpoints()
			c.Close()
			assert.Equal(t, tc.stored, savedLines(t, session, root))
		})
	}
}

// The tabs stay when the action is cancelled, so their breakpoints must too.
func TestCancelledDiscardKeepsTheEditorsBreakpoints(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": twoRets})
	c := dirtyWithBreakpoint(t, session, root)
	editor := map[string]map[int]BreakpointOptions{"main.s": {4: {}}}

	c.CloseFolder()
	_, err := c.ResolveUnsaved(UnsavedCancel)
	require.NoError(t, err)
	assert.Equal(t, editor, allBreakpoints(c))
	assert.Equal(t, []int{4}, savedLines(t, session, root))

	// A folder that cannot be opened, after the edits were discarded for it.
	seq := c.Snapshot().WorkspaceSeq
	c.OpenFolder(filepath.Join(root, "main.s"))
	_, err = c.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err)
	waitUntil(t, 5*time.Second, "failed open", func() bool { return strings.Contains(logText(c), "failed to open folder") })
	assert.Equal(t, seq, c.Snapshot().WorkspaceSeq)
	assert.Equal(t, editor, allBreakpoints(c))
	assert.Equal(t, []int{4}, savedLines(t, session, root))
}

// A swap can be given up after the last save, as when another tab got unsaved
// edits while the folder was read.
func TestSaveAfterAGivenUpSwap(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": twoRets})
	c := dirtyWithBreakpoint(t, session, root)

	c.lockForSwap(true, func() {})
	c.mu.Unlock()
	require.Equal(t, []int{2}, savedLines(t, session, root))

	c.ToggleBreakpoint("main.s", 0)
	c.saveBreakpoints()
	assert.Equal(t, []int{1, 4}, savedLines(t, session, root))
}

// Save As outside the folder leaves the tab's own file as it was.
func TestSaveAsElsewhereKeepsTheLinesOfTheOldFile(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": twoRets})
	outside := sourceFolder(t, map[string]string{"keep": ""})
	c := dirtyWithBreakpoint(t, session, root)
	require.NoError(t, c.SaveAsFile("main.s", filepath.Join(outside, "copy.s")))
	waitUntil(t, 5*time.Second, "folder open", func() bool { return c.Snapshot().WorkspaceRoot == outside })
	assert.Equal(t, []workspace.SavedBreakpoint{{Line: 2, Text: "    ret"}}, savedState(t, session, root).Breakpoints["main.s"])
}
