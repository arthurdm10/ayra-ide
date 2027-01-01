package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActivityRailNavigationAndToggles(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.settle()

	got := labels(&ts.router)
	for _, want := range []string{"Code", "Debug", "Binary", "Learn", "Prefs"} {
		assert.Contains(t, got, want, "activity rail missing %q", want)
	}

	// Clicking Code while already in Code & source view collapses the sidebar; clicking again restores it.
	assert.False(t, s.sidebarHidden)
	s.rail.btnCode.Click()
	ts.settle()
	assert.True(t, s.sidebarHidden)
	s.rail.btnCode.Click()
	ts.settle()
	assert.False(t, s.sidebarHidden)

	// Switching to Debug shows Breakpoints, Watchpoints, and Syscall Catchpoints.
	s.rail.btnDebug.Click()
	ts.settle()
	assert.Equal(t, explorerTabDebug, s.explorer.activeTab)
	got = labels(&ts.router)
	for _, want := range []string{"BREAKPOINTS", "WATCHPOINTS", "SYSCALL CATCHPOINTS", "Catch Syscalls"} {
		assert.Contains(t, got, want, "debug sidebar missing %q", want)
	}

	// Toggling a breakpoint updates the Debug sidebar and badge.
	id := ts.ctrl.Snapshot().ActiveTabID
	ts.ctrl.ToggleBreakpoint(id, 0)
	ts.settle()
	assert.Contains(t, labels(&ts.router), "Line 1")
	assert.Equal(t, "1", s.rail.debugBadge)

	// Switching to Binary brings disassembly to the main panel.
	s.rail.btnBinary.Click()
	ts.settle()
	assert.True(t, s.disasmFront)

	// Switching to Learn opens the Learn tab in the sidebar.
	s.rail.btnLearn.Click()
	ts.settle()
	assert.Equal(t, explorerTabLearn, s.explorer.activeTab)
	assert.False(t, s.sidebarHidden)

	// Toggle Inspector button hides and shows the right inspector.
	s.btnToggleInspector.Click()
	ts.settle()
	assert.True(t, s.inspectorHidden)
	s.btnToggleInspector.Click()
	ts.settle()
	assert.False(t, s.inspectorHidden)

	// Inspector focus command re-opens a hidden inspector.
	s.inspectorHidden = true
	ts.command(app.CmdFocusRegisters)
	ts.settle()
	assert.False(t, s.inspectorHidden)
}

func TestExplorerSingleRowHeaderAt130Scale(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) {
		c.Accessibility.UIScale = 1.3
	})
	ts.ctrl.OpenFolder(t.TempDir())
	waitUntilTrue(t, "folder open", func() bool { return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	ts.w, ts.h = 1517, 1020
	ts.settle()

	openFolder := ts.lastBounds("Open Folder")
	refresh := ts.lastBounds("Refresh")
	require.Equal(t, openFolder.Min.Y, refresh.Min.Y, "workspace header icons should stay on one row")

	files := ts.lastBounds("Files")
	outline := ts.lastBounds("Outline")
	search := ts.lastBounds("Search")
	assert.Equal(t, files.Min.Y, outline.Min.Y, "Files and Outline share one row")
	assert.Equal(t, files.Min.Y, search.Min.Y, "Files and Search share one row")
}

// The editor gets the width that the side panes do not need, and a dragged
// divider stays where it is.
func TestDefaultPaneWidthsFollowTheWindow(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	editorShare := func(w int) float32 {
		ts.w, ts.h = w, 1020
		ts.settle()
		return s.editorSplit.Ratio
	}
	narrow, wide := editorShare(1280), editorShare(1920)
	assert.Greater(t, wide, narrow)
	assert.InDelta(t, narrow, editorShare(1280), 1e-4, "back at the first size")

	s.editorSplit.Ratio = 0.5
	ts.settle()
	assert.InDelta(t, 0.5, editorShare(1920), 1e-4, "a dragged divider stays")
}

func TestInspectorCanBeHiddenWhileDebugging(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.inspectorHidden = true
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
	ts.settle()
	require.False(t, s.inspectorHidden, "a session opens the inspector")
	s.btnToggleInspector.Click()
	ts.settle()
	assert.True(t, s.inspectorHidden)
}

func TestLearnGivesTheSidebarWidthBack(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.settle()
	before := s.explorerSplit.Ratio
	s.openLearn()
	ts.settle()
	require.Greater(t, s.explorerSplit.Ratio, before)
	s.explorer.activeTab = explorerTabFiles
	ts.settle()
	assert.InDelta(t, before, s.explorerSplit.Ratio, 1e-4)
}

func TestInspectorStartsClosed(t *testing.T) {
	ts := newTestShell(t, nil)
	s := NewShell(ts.ctrl, uitheme.NewFontRegistry())
	t.Cleanup(s.Close)
	ts.shell = s
	ts.settle()
	require.True(t, s.inspectorHidden, "its registers are all zero")
	snap := ts.ctrl.Snapshot()
	assert.Equal(t, panelConsole, s.stepPanel(snap, panelEditor, 1), "the closed inspector takes no focus")
	assert.Equal(t, panelEditor, s.stepPanel(snap, panelConsole, -1))

	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
	ts.settle()
	assert.False(t, s.inspectorHidden, "a session opens the inspector")
	assert.Equal(t, panelRegisters, s.stepPanel(ts.ctrl.Snapshot(), panelEditor, 1))
}

func TestLessonStepOpensTheInspector(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.explorer.activeTab = explorerTabLearn
	s.inspectorHidden = true
	s.syncLearnLayout(app.StateSnapshot{Tutorial: &app.TutorialState{Active: &app.LessonView{FocusTarget: "editor"}}})
	assert.True(t, s.inspectorHidden)
	s.syncLearnLayout(app.StateSnapshot{Tutorial: &app.TutorialState{Active: &app.LessonView{FocusTarget: "registers"}}})
	assert.False(t, s.inspectorHidden)
}
