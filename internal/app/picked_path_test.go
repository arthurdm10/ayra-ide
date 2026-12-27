package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newPickedPathWorkspace opens a folder with a clean main.s and an edited b.s, and
// returns a path in another folder.
func newPickedPathWorkspace(t *testing.T) (ctrl *Controller, root, outside string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"main.s", "b.s"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("disk\n"), 0o644))
	}
	ctrl = NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenPath(filepath.Join(dir, "main.s"))
	waitActive(t, ctrl, "main.s")
	require.NoError(t, ctrl.OpenFile("b.s"))
	ctrl.UpdateTabContent("b.s", "edited\n")
	return ctrl, ctrl.Snapshot().WorkspaceRoot, filepath.Join(t.TempDir(), "out.s")
}

func waitActive(t *testing.T, ctrl *Controller, rel string) {
	t.Helper()
	waitUntil(t, 2*time.Second, rel+" active", func() bool { return ctrl.Snapshot().ActiveRelPath == rel })
}

func waitHeld(t *testing.T, ctrl *Controller) *UnsavedPrompt {
	t.Helper()
	waitUntil(t, 2*time.Second, "unsaved prompt", func() bool { return ctrl.Snapshot().Unsaved != nil })
	return ctrl.Snapshot().Unsaved
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(data), path)
}

func TestSaveAsFileOutsideFolder(t *testing.T) {
	ctrl, root, outside := newPickedPathWorkspace(t)
	require.NoError(t, ctrl.SaveAsFile("b.s", outside))
	waitActive(t, ctrl, "out.s") // the edits are saved, so nothing is held back
	assert.Nil(t, ctrl.Snapshot().Unsaved)
	assertFile(t, outside, "edited\n")
	assertFile(t, filepath.Join(root, "b.s"), "disk\n")
}

func TestSaveAsFileOutsideFolderAsksAboutOtherTabs(t *testing.T) {
	for name, c := range map[string]struct {
		choice UnsavedChoice
		active string
		disk   string // main.s afterwards
	}{
		"save":   {UnsavedSave, "out.s", "other\n"},
		"cancel": {UnsavedCancel, "b.s", "disk\n"},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, root, outside := newPickedPathWorkspace(t)
			ctrl.UpdateTabContent("main.s", "other\n")
			require.NoError(t, ctrl.SaveAsFile("b.s", outside))
			assert.Equal(t, []string{"main.s"}, waitHeld(t, ctrl).Tabs)
			_, err := ctrl.ResolveUnsaved(c.choice)
			require.NoError(t, err)
			waitActive(t, ctrl, c.active)
			assertFile(t, outside, "edited\n")
			assertFile(t, filepath.Join(root, "main.s"), c.disk)
			assertFile(t, filepath.Join(root, "b.s"), "disk\n") // Save As leaves the original alone
		})
	}
}

func TestCreateFileAt(t *testing.T) {
	ctrl, root, outside := newPickedPathWorkspace(t)
	require.NoError(t, ctrl.CreateFileAt(filepath.Join(root, "in.s"), ""))
	waitActive(t, ctrl, "in.s")
	assert.Equal(t, root, ctrl.Snapshot().WorkspaceRoot)

	require.NoError(t, ctrl.CreateFileAt(outside, "gas-main"))
	waitHeld(t, ctrl)
	_, err := ctrl.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err)
	waitActive(t, ctrl, "out.s") // the file, not only its folder
	assertFile(t, outside, templateSource("gas-main"))
}

func TestOpenPathInsideFolderKeepsTabs(t *testing.T) {
	ctrl, root, _ := newPickedPathWorkspace(t)
	ctrl.OpenPath(filepath.Join(root, "main.s"))
	waitActive(t, ctrl, "main.s")
	snap := ctrl.Snapshot()
	assert.Nil(t, snap.Unsaved)
	assert.Len(t, snap.Tabs, 2)
}
