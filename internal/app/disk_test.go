package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

func rewriteFuture(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600), "WriteFile(%s)", path)
	future := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(path, future, future), "Chtimes(%s)", path)
}

func openDiskTestWorkspace(t *testing.T, initial string) (*Controller, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "main.s")
	require.NoError(t, os.WriteFile(p, []byte(initial), 0o600), "WriteFile")
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "main.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "main.s"
	})
	return ctrl, filepath.Join(ctrl.Snapshot().WorkspaceRoot, "main.s")
}

func TestControllerCheckDiskReloadsAndLogs(t *testing.T) {
	ctrl, p := openDiskTestWorkspace(t, "old\n")
	v0 := ctrl.Snapshot().DocVersion

	rewriteFuture(t, p, "new\n")
	ctrl.CheckDisk()
	snap := ctrl.Snapshot()
	require.Equal(t, v0+1, snap.DocVersion, "after CheckDisk: ver=%d (was %d) content=%q", snap.DocVersion, v0, snap.ActiveContent)
	require.Equal(t, "new\n", snap.ActiveContent, "after CheckDisk: ver=%d (was %d) content=%q", snap.DocVersion, v0, snap.ActiveContent)
	wantLog := "[workspace] reloaded main.s (changed on disk)"
	require.Contains(t, snap.Logs, wantLog, "Logs missing")

	ctrl.CheckDisk()
	snap2 := ctrl.Snapshot()
	require.Equal(t, snap.DocVersion, snap2.DocVersion, "second CheckDisk unexpectedly changed state")
	require.Len(t, snap2.Logs, len(snap.Logs), "second CheckDisk unexpectedly changed state")
}

func TestSaveConflictOverwriteAndReload(t *testing.T) {
	// Overwrite path
	ctrl, p := openDiskTestWorkspace(t, "orig\n")
	ctrl.UpdateTabContent("main.s", "mine\n")
	rewriteFuture(t, p, "theirs\n")
	ctrl.CheckDisk()

	snap := ctrl.Snapshot()
	require.Len(t, snap.Tabs, 1, "expected Conflict on main.s tab: %+v", snap.Tabs)
	require.True(t, snap.Tabs[0].Conflict, "expected Conflict on main.s tab: %+v", snap.Tabs)
	err := ctrl.SaveTab(activeTab(ctrl))
	require.NoError(t, err, "SaveTab on conflict returned err = %v, want nil (prompt held)", err)
	pr := ctrl.Snapshot().Unsaved
	require.NotNil(t, pr, "Unsaved = %+v, want conflict prompt for main.s", pr)
	require.True(t, pr.Conflict, "Unsaved = %+v, want conflict prompt for main.s", pr)
	require.True(t, pr.CanSave, "Unsaved = %+v, want conflict prompt for main.s", pr)
	require.Equal(t, []string{"main.s"}, pr.Tabs, "Unsaved = %+v, want conflict prompt for main.s", pr)
	_, err = ctrl.ResolveUnsaved(UnsavedSave)
	require.NoError(t, err, "ResolveUnsaved(Save)")
	raw, _ := os.ReadFile(p)
	require.Equal(t, "mine\n", string(raw), "disk after overwrite = %q, want mine", string(raw))

	// Cancel path keeps both versions
	ctrl.UpdateTabContent("main.s", "mine2\n")
	rewriteFuture(t, p, "theirs2\n")
	ctrl.CheckDisk()
	require.NoError(t, ctrl.SaveTab(activeTab(ctrl)), "SaveTab (cancel case)")
	_, err = ctrl.ResolveUnsaved(UnsavedCancel)
	require.NoError(t, err, "ResolveUnsaved(Cancel)")
	raw, _ = os.ReadFile(p)
	require.Equal(t, "theirs2\n", string(raw), "disk changed on Cancel")
	require.Equal(t, "mine2\n", ctrl.Snapshot().ActiveContent, "tab changed on Cancel")

	// Reload path takes disk text and clears dirty
	vBefore := ctrl.Snapshot().DocVersion
	require.NoError(t, ctrl.SaveTab(activeTab(ctrl)), "SaveTab (reload case)")
	_, err = ctrl.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err, "ResolveUnsaved(Discard/Reload)")
	snap = ctrl.Snapshot()
	require.Equal(t, vBefore+1, snap.DocVersion, "after reload: ver")
	require.Equal(t, "theirs2\n", snap.ActiveContent, "after reload: content")
	require.False(t, snap.Tabs[0].Dirty, "after reload: tab=%+v", snap.Tabs[0])
	require.False(t, snap.Tabs[0].Conflict, "after reload: tab=%+v", snap.Tabs[0])
}

func TestDeletedFileKeepsEditsAndCloseAsks(t *testing.T) {
	ctrl, p := openDiskTestWorkspace(t, "orig\n")
	require.NoError(t, os.Remove(p), "Remove")
	ctrl.CheckDisk()
	snap := ctrl.Snapshot()
	require.True(t, snap.Tabs[0].Deleted, "expected Deleted and Dirty: %+v", snap.Tabs[0])
	require.True(t, snap.Tabs[0].Dirty, "expected Deleted and Dirty: %+v", snap.Tabs[0])
	require.False(t, ctrl.CloseTab("main.s"), "CloseTab on deleted file returned true, want held prompt")
	require.NotNil(t, ctrl.Snapshot().Unsaved, "expected Unsaved prompt for deleted file")
	_, err := ctrl.ResolveUnsaved(UnsavedCancel)
	require.NoError(t, err, "ResolveUnsaved(Cancel)")
	require.NoError(t, ctrl.SaveTab(activeTab(ctrl)), "SaveTab recreate")
	raw, err := os.ReadFile(p)
	require.NoError(t, err, "recreated file")
	require.Equal(t, "orig\n", string(raw), "recreated file")
}

func TestWatchDiskStopsOnClose(t *testing.T) {
	ctrl, p := openDiskTestWorkspace(t, "old\n")
	ctrl.WatchDisk(5 * time.Millisecond)

	rewriteFuture(t, p, "watched\n")
	waitUntil(t, 2*time.Second, "watch reload", func() bool {
		return slices.Contains(ctrl.Snapshot().Logs, "[workspace] reloaded main.s (changed on disk)")
	})

	done := make(chan struct{})
	go func() {
		ctrl.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "Close did not finish within 2s after WatchDisk")
	}
}

func TestCheckDiskInactiveTabReloadDoesNotBumpDocVersion(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.s")
	pathB := filepath.Join(dir, "b.s")
	for p, body := range map[string]string{pathA: "oldA\n", pathB: "oldB\n"} {
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600), "WriteFile(%s)", p)
	}
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "a.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "a.s"
	})
	require.NoError(t, ctrl.OpenFile("b.s"), "OpenFile(b.s)")
	v0 := ctrl.Snapshot().DocVersion

	rewriteFuture(t, filepath.Join(ctrl.Snapshot().WorkspaceRoot, "a.s"), "newA\n")
	ctrl.CheckDisk()

	snap := ctrl.Snapshot()
	require.Equal(t, v0, snap.DocVersion, "inactive tab reload bumped DocVersion %d -> %d", v0, snap.DocVersion)
	require.True(t, ctrl.SelectTab("a.s"), "SelectTab(a.s) returned false")
	got := ctrl.Snapshot().ActiveContent
	require.Equal(t, "newA\n", got, "a.s content after reload = %q, want newA", got)
}

func TestResolveUnsavedSaveTransitionsToConflictPrompt(t *testing.T) {
	ctrl, p := openDiskTestWorkspace(t, "orig\n")
	ctrl.UpdateTabContent("main.s", "mine\n")
	rewriteFuture(t, p, "theirs\n")

	require.False(t, ctrl.CloseTab("main.s"), "CloseTab on dirty main.s returned true, want held prompt")
	initial := ctrl.Snapshot().Unsaved
	require.NotNil(t, initial, "initial Unsaved, want normal unsaved prompt")
	require.False(t, initial.Conflict, "initial Unsaved = %+v, want normal unsaved prompt", initial)
	quit, err := ctrl.ResolveUnsaved(UnsavedSave)
	require.False(t, quit, "ResolveUnsaved(UnsavedSave) = (%v, %v), want (false, nil)", quit, err)
	require.NoError(t, err, "ResolveUnsaved(UnsavedSave) = (%v, %v), want (false, nil)", quit, err)
	pr := ctrl.Snapshot().Unsaved
	require.NotNil(t, pr, "Unsaved after conflict = %+v, want conflict prompt for main.s", pr)
	require.True(t, pr.Conflict, "Unsaved after conflict = %+v, want conflict prompt for main.s", pr)
	require.True(t, pr.CanSave, "Unsaved after conflict = %+v, want conflict prompt for main.s", pr)
	require.Equal(t, []string{"main.s"}, pr.Tabs, "Unsaved after conflict = %+v, want conflict prompt for main.s", pr)
}
