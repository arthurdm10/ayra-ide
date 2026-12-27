package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// openEntryWorkspace opens a folder with src/main.s, src/lib.inc and the given
// .ayra.json. Its trash moves nothing and fails, so a test that reaches it
// without replacing it is noticed.
func openEntryWorkspace(t *testing.T, project string) (*Controller, string) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "src"), 0o755))
	for name, body := range map[string]string{
		"src/main.s":              "_start:\n    nop\n    ret\n",
		"src/lib.inc":             "f:\n    ret\n",
		workspace.ProjectFileName: project,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.trash = func(context.Context, string) error { return errors.New("no trash in tests") }
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "folder open", func() bool { return ctrl.Snapshot().FileTree != nil })
	require.NoError(t, ctrl.OpenFile("src/main.s"))
	return ctrl, ctrl.Snapshot().WorkspaceRoot
}

func logText(c *Controller) string { return strings.Join(c.Snapshot().Logs, "\n") }

func treeHas(c *Controller, rel string) bool {
	var has func(n *workspace.FileNode) bool
	has = func(n *workspace.FileNode) bool {
		for _, ch := range n.Children {
			if ch.RelPath == rel || has(ch) {
				return true
			}
		}
		return false
	}
	return has(c.Snapshot().FileTree)
}

func TestCreateEntryOpensFile(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	require.NoError(t, ctrl.CreateEntry(root, "src", "a.s", false))
	assert.Equal(t, "src/a.s", ctrl.Snapshot().ActiveTabID)
	require.NoError(t, ctrl.CreateEntry(root, "", "empty", true))
	waitUntil(t, 2*time.Second, "new entries in the tree", func() bool { return treeHas(ctrl, "src/a.s") && treeHas(ctrl, "empty") })
}

func TestDuplicateFileShowsCopy(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	require.NoError(t, ctrl.DuplicateFile(root, "src/main.s"))
	waitUntil(t, 2*time.Second, "copy in the tree", func() bool { return treeHas(ctrl, "src/main-copy.s") })
	assert.Equal(t, "src/main.s", ctrl.Snapshot().ActiveTabID)
}

func TestRenameEntryKeepsBreakpoints(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	ctrl.ToggleBreakpoint("src/main.s", 1)
	require.NoError(t, ctrl.OpenFile("src/lib.inc"))
	ctrl.ToggleBreakpoint("src/lib.inc", 1)
	require.True(t, ctrl.CloseTab("src/lib.inc"), "its breakpoint outlives the tab")

	require.NoError(t, ctrl.RenameEntry(root, "src", "lib"))
	s := ctrl.Snapshot()
	assert.Equal(t, "lib/main.s", s.ActiveTabID)
	assert.Equal(t, []int{2}, s.Breakpoints)
	require.NoError(t, ctrl.OpenFile("lib/lib.inc"))
	assert.Equal(t, []int{2}, ctrl.Snapshot().Breakpoints, "closed file")
	waitUntil(t, 2*time.Second, "renamed folder in the tree", func() bool { return treeHas(ctrl, "lib/main.s") && !treeHas(ctrl, "src") })
}

func TestMoveEntryKeepsBreakpoints(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, `{"entry_file": "src/main.s"}`)
	ctrl.ToggleBreakpoint("src/main.s", 1)
	require.NoError(t, ctrl.MoveEntry(root, "src/main.s", ""))
	s := ctrl.Snapshot()
	assert.Equal(t, "main.s", s.ActiveTabID)
	assert.Equal(t, []int{2}, s.Breakpoints)

	waitUntil(t, 2*time.Second, "entry file follows", func() bool { return ctrl.Snapshot().Project.EntryFile == "main.s" })
	got, err := os.ReadFile(filepath.Join(root, workspace.ProjectFileName))
	require.NoError(t, err)
	assert.Equal(t, `{"entry_file": "main.s"}`, string(got))
	assert.Contains(t, logText(ctrl), "entry_file")
}

func TestMoveEntryLeavesEditedProjectFile(t *testing.T) {
	t.Parallel()
	const project = `{"entry_file": "src/main.s"}`
	ctrl, root := openEntryWorkspace(t, project)
	require.NoError(t, ctrl.OpenFile(workspace.ProjectFileName))
	ctrl.UpdateTabContent(workspace.ProjectFileName, "edited")

	require.NoError(t, ctrl.MoveEntry(root, "src/main.s", ""))
	assert.FileExists(t, filepath.Join(root, "main.s"))
	got, err := os.ReadFile(filepath.Join(root, workspace.ProjectFileName))
	require.NoError(t, err)
	assert.Equal(t, project, string(got))
	assert.Equal(t, "edited", ctrl.Snapshot().ActiveContent)
	assert.Contains(t, logText(ctrl), "entry_file")
}

func TestDeleteEntryTrashes(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	ctrl.ToggleBreakpoint("src/main.s", 1)
	ctrl.UpdateTabContent("src/main.s", "edited")
	var got string
	ctrl.trash = func(_ context.Context, p string) error {
		got = p
		return os.RemoveAll(p)
	}

	require.NoError(t, ctrl.DeleteEntry(root, "src", false))
	assert.Equal(t, filepath.Join(root, "src"), got)
	s := ctrl.Snapshot()
	require.NotEmpty(t, s.Tabs, "a scratch tab replaces the last one")
	for _, tab := range s.Tabs {
		assert.NotEqual(t, "src/main.s", tab.ID)
	}
	require.NoError(t, os.Mkdir(filepath.Join(root, "src"), 0o755))
	require.NoError(t, ctrl.CreateEntry(root, "src", "main.s", false))
	assert.Empty(t, ctrl.Snapshot().Breakpoints, "breakpoints of the deleted file")
}

func TestDeleteEntryTrashFails(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	ctrl.ToggleBreakpoint("src/main.s", 1)

	err := ctrl.DeleteEntry(root, "src/main.s", false)
	trashErr, ok := errors.AsType[*TrashError](err)
	require.True(t, ok, "got %v", err)
	assert.EqualError(t, trashErr.Err, "no trash in tests")
	assert.FileExists(t, filepath.Join(root, "src", "main.s"))
	assert.Equal(t, "src/main.s", ctrl.Snapshot().ActiveTabID)
	assert.Equal(t, []int{2}, ctrl.Snapshot().Breakpoints)

	require.NoError(t, ctrl.DeleteEntry(root, "src/main.s", true))
	assert.NoFileExists(t, filepath.Join(root, "src", "main.s"))
}

func TestEntryActionsRefuseAnotherFolder(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	const stale = "/another/folder"
	for name, act := range map[string]func() error{
		"create":    func() error { return ctrl.CreateEntry(stale, "", "a.s", false) },
		"rename":    func() error { return ctrl.RenameEntry(stale, "src", "lib") },
		"move":      func() error { return ctrl.MoveEntry(stale, "src/main.s", "") },
		"duplicate": func() error { return ctrl.DuplicateFile(stale, "src/main.s") },
		"trash":     func() error { return ctrl.DeleteEntry(stale, "src", false) },
		"delete":    func() error { return ctrl.DeleteEntry(stale, "src", true) },
	} {
		assert.ErrorIs(t, act(), ErrFolderChanged, name)
	}
	assert.NoFileExists(t, filepath.Join(root, "a.s"))
	assert.FileExists(t, filepath.Join(root, "src", "main.s"))
	assert.NoFileExists(t, filepath.Join(root, "src", "main-copy.s"))
}

// A folder opened while the trash is busy keeps its own tabs.
func TestDeleteEntryFolderSwitchedMeanwhile(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	other := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(other, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(other, "src", "main.s"), []byte("nop\n"), 0o644))
	ctrl.trash = func(context.Context, string) error {
		ctrl.OpenFolder(other)
		waitUntil(t, 2*time.Second, "other folder", func() bool { return ctrl.Snapshot().WorkspaceName == filepath.Base(other) })
		return ctrl.OpenFile("src/main.s")
	}
	require.NoError(t, ctrl.DeleteEntry(root, "src", false))
	assert.Equal(t, "src/main.s", ctrl.Snapshot().ActiveTabID)
}

// Edits typed while the trash works were not part of what the user agreed to
// lose.
func TestDeleteEntryKeepsEditsTypedMeanwhile(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	require.NoError(t, ctrl.OpenFile("src/lib.inc"))
	ctrl.trash = func(_ context.Context, p string) error {
		ctrl.UpdateTabContent("src/main.s", "typed meanwhile")
		return os.RemoveAll(p)
	}
	require.NoError(t, ctrl.DeleteEntry(root, "src", false))
	s := ctrl.Snapshot()
	require.Len(t, s.Tabs, 1)
	assert.Equal(t, "src/main.s", s.Tabs[0].ID)
	assert.True(t, s.Tabs[0].Dirty)
	assert.Equal(t, "typed meanwhile", s.ActiveContent)
}
