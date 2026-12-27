package panels

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/key"
	"gioui.org/layout"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingBackend reports each build it is asked for, and fails it.
type recordingBackend struct{ reqs chan toolchain.BuildRequest }

func (b recordingBackend) Kind() toolchain.Kind { return toolchain.KindGAS }
func (b recordingBackend) Available() bool      { return true }
func (b recordingBackend) Build(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	b.reqs <- req
	return nil, errors.New("not built in this test")
}

const (
	shownSrc = "_start:\n    nop\n    ret\n"
	otherSrc = "other:\n    nop\n    nop\n    ret\n"
)

// shownTabShell returns a shell that shows main.s, with other.s and third.s open
// in the tabs after it, and the folder they are in.
func shownTabShell(t *testing.T) (*testShell, recordingBackend, string) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "tests"), 0o755))
	for name, text := range map[string]string{
		"main.s": shownSrc, "other.s": otherSrc, "third.s": otherSrc, "tests/one.out": "",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o600))
	}
	backend := recordingBackend{reqs: make(chan toolchain.BuildRequest, 8)}
	ts := &testShell{t: t, dbg: newStubDebugEngine(), w: 1280, h: 800}
	ts.ctrl = app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, ts.dbg, nil)
	t.Cleanup(ts.ctrl.Close)
	ts.ctrl.OpenFolder(root)
	waitUntilTrue(t, "folder opened", func() bool { return ts.ctrl.Snapshot().ActiveTabID == "main.s" })
	require.NoError(t, ts.ctrl.OpenFile("other.s"))
	require.NoError(t, ts.ctrl.OpenFile("third.s"))
	require.True(t, ts.ctrl.SelectTab("main.s"))
	ts.shell = NewShell(ts.ctrl, uitheme.NewFontRegistry())
	t.Cleanup(ts.shell.Close)
	ts.frame()
	require.Equal(t, "main.s", ts.shell.loadedTabID)
	return ts, backend, root
}

// edit types text at the caret of the tab shown.
func (ts *testShell) edit(text string) {
	ts.shell.editor.Insert(text)
	ts.ctrl.UpdateTabContent(ts.shell.loadedTabID, ts.shell.editor.Text())
}

func (ts *testShell) gtx() layout.Context {
	return newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
}

// behind runs command after swap has changed the tabs without a frame, as a
// debugger stop does from its goroutine. A shortcut is dispatched with the snapshot
// the frame began with, a click or the palette with a fresh one.
func (ts *testShell) behind(fresh bool, swap func(), command func(*testShell, app.StateSnapshot)) {
	snap := ts.ctrl.Snapshot()
	swap()
	if fresh {
		snap = ts.ctrl.Snapshot()
	}
	command(ts, snap)
}

func eachSnapshot(t *testing.T, test func(t *testing.T, fresh bool)) {
	t.Helper()
	t.Run("shortcut", func(t *testing.T) { test(t, false) })
	t.Run("click", func(t *testing.T) { test(t, true) })
}

// buildCommands are the commands that build the text on screen.
var buildCommands = map[string]func(ts *testShell, snap app.StateSnapshot){
	"run":          dispatches(app.CmdRun),
	"testcases":    dispatches(app.CmdRunTestcases),
	"size report":  dispatches(app.CmdSizeReport),
	"debug":        dispatches(app.CmdDebugContinue),
	"restart":      dispatches(app.CmdDebugRestart),
	"replay":       dispatches(app.CmdRecordReplay),
	"through line": dispatches(app.CmdRunThroughLine),
	"trace": func(ts *testShell, snap app.StateSnapshot) {
		dispatches(app.CmdTraceLine)(ts, snap)
		ts.shell.traceCols.SetText("rax")
		ts.shell.setTrace(snap)
	},
}

func dispatches(id app.CommandID) func(*testShell, app.StateSnapshot) {
	return func(ts *testShell, snap app.StateSnapshot) { ts.shell.dispatch(ts.gtx(), id, snap) }
}

// fakeRR puts an rr on PATH, which Record and Replay looks for before it builds.
func fakeRR(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "rr"), []byte("#!/bin/sh\n"), 0o700))
	t.Setenv("PATH", dir)
}

// TestBuildsUseTheShownTab: a stop in another file switches the active tab before
// the next frame shows it. A command given meanwhile builds the file on screen, and
// leaves the debugger's tab in front.
func TestBuildsUseTheShownTab(t *testing.T) {
	fakeRR(t)
	for name, command := range buildCommands {
		t.Run(name, func(t *testing.T) {
			eachSnapshot(t, func(t *testing.T, fresh bool) {
				ts, backend, root := shownTabShell(t)
				ts.edit("# typed\n")
				shown := ts.shell.editor.Text()

				ts.behind(fresh, func() { ts.ctrl.SelectTab("other.s") }, command)

				select {
				case req := <-backend.reqs:
					want, err := filepath.EvalSymlinks(filepath.Join(root, "main.s"))
					require.NoError(t, err)
					assert.Equal(t, want, req.SourcePath)
					assert.Equal(t, shown, req.Source)
				case <-time.After(2 * time.Second):
					require.FailNow(t, "nothing was built", "log: %q", ts.ctrl.Snapshot().Logs)
				}
				waitUntilTrue(t, "build over", func() bool { return !ts.ctrl.Snapshot().Busy })
				assert.Equal(t, "other.s", ts.ctrl.Snapshot().ActiveTabID)
			})
		})
	}
}

// TestBuildsRefuseAClosedTab: the tab on screen can be closed by then, too.
func TestBuildsRefuseAClosedTab(t *testing.T) {
	fakeRR(t)
	for name, command := range buildCommands {
		t.Run(name, func(t *testing.T) {
			eachSnapshot(t, func(t *testing.T, fresh bool) {
				ts, backend, _ := shownTabShell(t)

				ts.behind(fresh, func() { require.True(t, ts.ctrl.CloseTab("main.s")) }, command)

				waitUntilTrue(t, "command over", func() bool { return !ts.ctrl.Snapshot().Busy })
				assert.Empty(t, backend.reqs, "built another file")
				said := strings.Join(ts.ctrl.Snapshot().Logs, "\n") + ts.shell.traceErr
				assert.Contains(t, said, "not open")
			})
		})
	}
}

func TestSaveWritesTheShownTab(t *testing.T) {
	t.Parallel()
	eachSnapshot(t, func(t *testing.T, fresh bool) {
		ts, _, root := shownTabShell(t)
		ts.edit("# typed\n")
		ts.ctrl.UpdateTabContent("other.s", "# not saved\n")

		ts.behind(fresh, func() { ts.ctrl.SelectTab("other.s") }, dispatches(app.CmdFileSave))

		assert.Equal(t, ts.shell.editor.Text(), readText(t, root, "main.s"))
		assert.Equal(t, otherSrc, readText(t, root, "other.s"))
		assert.Equal(t, "other.s", ts.ctrl.Snapshot().ActiveTabID)
	})
}

func readText(t *testing.T, root, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, name))
	require.NoError(t, err)
	return string(raw)
}

func TestSaveOfAClosedTabIsLogged(t *testing.T) {
	t.Parallel()
	eachSnapshot(t, func(t *testing.T, fresh bool) {
		ts, _, root := shownTabShell(t)
		ts.ctrl.UpdateTabContent("other.s", "# not saved\n")

		ts.behind(fresh, func() { require.True(t, ts.ctrl.CloseTab("main.s")) }, dispatches(app.CmdFileSave))

		assert.Contains(t, strings.Join(ts.ctrl.Snapshot().Logs, "\n"), "save failed: document tab not found")
		assert.Equal(t, otherSrc, readText(t, root, "other.s"))
	})
}

// TestSaveConflictOfTheShownTab: the prompt is about the file on screen, and
// Reload does not make the editor load the other tab again, which would lose its
// caret and undo history.
func TestSaveConflictOfTheShownTab(t *testing.T) {
	t.Parallel()
	eachSnapshot(t, func(t *testing.T, fresh bool) {
		ts, _, root := shownTabShell(t)
		ts.edit("# typed\n")
		path := filepath.Join(root, "main.s")
		require.NoError(t, os.WriteFile(path, []byte("# theirs\n"), 0o600))
		later := time.Now().Add(time.Hour)
		require.NoError(t, os.Chtimes(path, later, later))

		ts.behind(fresh, func() { ts.ctrl.SelectTab("other.s") }, dispatches(app.CmdFileSave))

		before := ts.ctrl.Snapshot()
		require.NotNil(t, before.Unsaved, "no prompt")
		assert.True(t, before.Unsaved.Conflict)
		assert.Equal(t, []string{"main.s"}, before.Unsaved.Tabs)
		assert.Equal(t, "# theirs\n", readText(t, root, "main.s"), "overwritten before the answer")

		_, err := ts.ctrl.ResolveUnsaved(app.UnsavedDiscard)
		require.NoError(t, err)
		after := ts.ctrl.Snapshot()
		assert.Equal(t, "other.s", after.ActiveTabID)
		assert.Equal(t, before.DocVersion, after.DocVersion, "the other tab is loaded again")
		require.True(t, ts.ctrl.SelectTab("main.s"))
		assert.Equal(t, "# theirs\n", ts.ctrl.Snapshot().ActiveContent)
	})
}

// TestFileCommandsNameTheShownTab covers the commands that ask for a path: the
// dialog starts from the file on screen, and its answer applies to that file.
func TestFileCommandsNameTheShownTab(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		id      app.CommandID
		scratch bool // show a scratch tab instead of main.s
		suggest string
	}{
		{app.CmdFileSaveAs, false, "main.s"},
		{app.CmdRenameFile, false, "main.s"},
		{app.CmdFileSaveAs, true, ""},
		{app.CmdFileSave, true, ""},
	} {
		t.Run(string(tc.id), func(t *testing.T) {
			eachSnapshot(t, func(t *testing.T, fresh bool) {
				ts, _, root := shownTabShell(t)
				if tc.scratch {
					ts.ctrl.NewScratchTab("")
					ts.frame()
				}
				ts.edit("# typed\n")
				shown := ts.shell.editor.Text()
				asked := answerDialog(ts.shell.explorer, filepath.Join(root, "new.s"), nil)

				ts.behind(fresh, func() { ts.ctrl.SelectTab("other.s") }, dispatches(tc.id))
				waitDialog(t, ts.shell.explorer)

				require.Len(t, asked, 1, "dialogs")
				assert.Equal(t, tc.suggest, (<-asked).Name)
				snap := ts.ctrl.Snapshot()
				assert.Equal(t, "other.s", snap.ActiveTabID)
				require.True(t, ts.ctrl.SelectTab("new.s"), "tabs: %+v", snap.Tabs)
				assert.Equal(t, shown, ts.ctrl.Snapshot().ActiveContent)
			})
		})
	}
}

func TestTabSwitchStartsFromTheShownTab(t *testing.T) {
	t.Parallel()
	eachSnapshot(t, func(t *testing.T, fresh bool) {
		ts, _, _ := shownTabShell(t)
		ts.behind(fresh, func() { ts.ctrl.SelectTab("other.s") }, dispatches(app.CmdTabPrev))
		assert.Equal(t, "third.s", ts.ctrl.Snapshot().ActiveTabID)
	})
}

func TestCloseTabClosesTheShownTab(t *testing.T) {
	t.Parallel()
	eachSnapshot(t, func(t *testing.T, fresh bool) {
		ts, _, _ := shownTabShell(t)
		ts.behind(fresh, func() { ts.ctrl.SelectTab("other.s") }, dispatches(app.CmdTabClose))
		snap := ts.ctrl.Snapshot()
		assert.False(t, slices.ContainsFunc(snap.Tabs, func(tab app.TabSummary) bool { return tab.ID == "main.s" }), "still open")
		assert.Equal(t, "other.s", snap.ActiveTabID)
	})
}

// TestKeysOfOneFrameFollowTheTab: a slow frame gets several key presses at once.
// The ones after a tab command are meant for the tab it brought to the front.
func TestKeysOfOneFrameFollowTheTab(t *testing.T) {
	t.Parallel()
	ts, _, root := shownTabShell(t)
	ts.ctrl.UpdateTabContent("other.s", "# saved\n")
	ts.focus(ts.shell.editor)
	ts.router.Queue(
		key.Event{Name: key.NameTab, Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "S", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press},
	)
	ts.frame()
	assert.Equal(t, "# saved\n", readText(t, root, "other.s"))
	var open []string
	for _, tab := range ts.ctrl.Snapshot().Tabs {
		open = append(open, tab.ID)
	}
	assert.Equal(t, []string{"main.s", "third.s"}, open)
}
