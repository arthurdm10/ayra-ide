package panels

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// What a file dialog gave must show although the explorer is not drawn.
func TestFileDialogsWithClosedSidebar(t *testing.T) {
	ts := newTestShell(t, nil)
	s, dir := ts.shell, t.TempDir()
	path := filepath.Join(dir, "other.s")
	require.NoError(t, os.WriteFile(path, []byte("nop\n"), 0o600))
	s.explorer.dialog = func(context.Context, filedialog.Request) (string, error) { return path, nil }
	s.sidebarHidden = true
	s.disasmFront = true
	s.explorer.OpenFile(ts.ctrl, dir)
	waitUntilTrue(t, "the source to show", func() bool { ts.frame(); return !s.disasmFront })
	assert.True(t, s.sidebarHidden, "opening a file opened the sidebar")

	path = filepath.Join(dir, "missing", "saved.s")
	snap := ts.ctrl.Snapshot()
	s.explorer.SaveAs(ts.ctrl, snap.WorkspaceRoot, snap.ActiveTabID, "saved.s")
	waitUntilTrue(t, "the failed save to show", func() bool { ts.frame(); return !s.sidebarHidden })
	assert.NotEmpty(t, s.explorer.inlineErr)
}

func TestCommandsOpenTheSidebarTheyShowIn(t *testing.T) {
	for id, tab := range map[app.CommandID]explorerTab{
		app.CmdWorkspaceSearch:  explorerTabSearch,
		app.CmdTutorialOpen:     explorerTabLearn,
		app.CmdRefreshWorkspace: explorerTabFiles, // says that no folder is open
	} {
		t.Run(string(id), func(t *testing.T) {
			ts := newTestShell(t, nil)
			ts.shell.sidebarHidden = true
			ts.command(id)
			assert.False(t, ts.shell.sidebarHidden)
			assert.Equal(t, tab, ts.shell.explorer.activeTab)
		})
	}
}

func TestTraceOpensTheInspector(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.inspectorHidden = true
	ts.command(app.CmdTraceLine)
	assert.False(t, s.inspectorHidden)
	assert.Equal(t, inspectorTabTrace, s.activeInspectorTab)
	assert.True(t, ts.focused(&s.traceCols))
}

// At its cap the log keeps its length, and here its first and last lines too.
func TestConsoleFilterSeesAFullLogChange(t *testing.T) {
	ts := newTestShell(t, nil)
	same := slices.Repeat([]string{"same"}, 500)
	ts.ctrl.AppendLog(same...)
	ts.shell.consoleFilter = consoleFilterErrors
	ts.settle()
	require.NotContains(t, labels(&ts.router), "ERROR: new")
	before := len(ts.ctrl.Snapshot().Logs)
	ts.ctrl.AppendLog("ERROR: new", "same")
	require.Len(t, ts.ctrl.Snapshot().Logs, before, "the log was not full")
	ts.settle()
	assert.Contains(t, labels(&ts.router), "ERROR: new")
}

func TestConsoleDebugFilterKeepsSyscallsAndRecording(t *testing.T) {
	for _, line := range []string{"[syscall] entry write (1)", "[record] stopped"} {
		assert.True(t, consoleLineMatches(line, false, consoleFilterDebug), line)
	}
}

func TestConsoleInputButtonHidesTheRowOfGDBMode(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.gdbConsoleMode = true // left on by a session that has ended
	ts.settle()
	require.Contains(t, labels(&ts.router), "(gdb)")
	s.btnConsoleInputToggle.Click()
	ts.settle()
	assert.NotContains(t, labels(&ts.router), "(gdb)")
}

func TestAddWatchpointShowsItsForm(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	for i := range 30 { // more than the tab shows
		require.NoError(t, ts.ctrl.SetValue(workspace.SavedValue{}, workspace.SavedValue{Expr: fmt.Sprintf("[rsi+%d]", i), Type: "hex", Size: 8}))
	}
	s.inspectorHidden = true
	s.explorer.activeTab = explorerTabDebug
	ts.settle()
	s.debugSide.btnWPAdd.Click()
	ts.settle()
	assert.False(t, s.inspectorHidden)
	assert.Contains(t, labels(&ts.router), "Add Watchpoint")
	assert.True(t, ts.focused(&s.watchExprInput))
}
