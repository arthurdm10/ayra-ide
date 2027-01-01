package panels

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/op"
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

// The tabs keep room beside the controls, which stay whole.
func TestEditorHeaderInANarrowPane(t *testing.T) {
	ts := newTestShell(t, nil)
	snap := ts.ctrl.Snapshot()
	snap.CoverageCount, snap.ShowInlays = 3, true
	snap.Breakpoints = []int{1, 2}
	snap.History = []app.StopHistoryEntry{{RIP: 0x401000}}
	snap.Tabs[0].Scratch, snap.Tabs[0].Dirty = false, true
	ts.shell.activeSyscallLabel = "sys_rt_sigprocmask"
	const width = 420
	var router input.Router
	var ops op.Ops
	ts.shell.layoutEditorHeaderRow(newTestLayoutContext(&ops, &router, width, 300), snap)
	router.Frame(&ops)
	for _, want := range []string{"2 breakpoints", "Inlays: on", "Clear Coverage (3)", "Save"} {
		x := labelStart(t, &router, want)
		assert.GreaterOrEqual(t, x, width*2/5, "%s takes the room of the tabs", want)
		assert.Less(t, x, width-20, want)
	}
}

func TestStaticHeaderWithALongName(t *testing.T) {
	ts := mainDisasm(t)
	a := ts.ctrl.Snapshot().Analysis
	a.Name = strings.Repeat("long-name-", 10)
	const width = 700
	var router input.Router
	var ops op.Ops
	ts.shell.layoutStaticHeader(newTestLayoutContext(&ops, &router, width, 100), a, "20 instructions", true)
	router.Frame(&ops)
	assert.Less(t, labelStart(t, &router, "Listing"), width/2)
	assert.Less(t, labelStart(t, &router, "Close binary"), width-10)
}

// labelStart returns the left edge of a label.
func labelStart(t *testing.T, router *input.Router, label string) int {
	t.Helper()
	nodes := router.AppendSemantics(nil)
	i := slices.IndexFunc(nodes, func(n input.SemanticNode) bool { return n.Desc.Label == label || n.Desc.Description == label })
	require.GreaterOrEqual(t, i, 0, "no %q among %q", label, labels(router))
	return nodes[i].Desc.Bounds.Min.X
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

// The numbers take the width of the whole text from the start.
func TestLineNumberWidthDoesNotFollowScrolling(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	text := strings.Repeat("nop\n", 1200)
	s.editor.SetText(text)
	ts.ctrl.UpdateTabContent(ts.ctrl.Snapshot().ActiveTabID, text)
	ts.settle()
	top := s.editor.GutterWidth()
	require.Positive(t, top)
	s.editor.SetCaret(len(text), len(text))
	ts.settle()
	assert.Equal(t, top, s.editor.GutterWidth())
}

// In a wide window a lesson leaves the divider at its default place, which then
// follows a resize during the lesson.
func TestLeavingALessonKeepsTheFittedEditor(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	ts.startLesson("flags-branches", "Flags and branches")
	s.openLearn()
	ts.settle()
	lesson := withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.FocusTarget = "registers" })
	s.learnLayout = learnLayout{}
	s.editorSplit.Ratio, s.editorFit.ratio = 0.7, 0.7
	s.syncLearnLayout(lesson)
	s.editorFit.fit(s.editorSplit, 0.65)
	s.syncLearnLayout(lesson)
	s.syncLearnLayout(app.StateSnapshot{})
	assert.Equal(t, float32(0.65), s.editorSplit.Ratio)
}
