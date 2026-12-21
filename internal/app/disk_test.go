package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"asm-ide/internal/config"
)

func rewriteFuture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("Chtimes(%s): %v", path, err)
	}
}

func openDiskTestWorkspace(t *testing.T, initial string) (*Controller, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "main.s")
	if err := os.WriteFile(p, []byte(initial), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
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
	if snap.DocVersion != v0+1 || snap.ActiveContent != "new\n" {
		t.Fatalf("after CheckDisk: ver=%d (was %d) content=%q", snap.DocVersion, v0, snap.ActiveContent)
	}
	wantLog := "[workspace] reloaded main.s (changed on disk)"
	if !slices.Contains(snap.Logs, wantLog) {
		t.Fatalf("Logs missing %q: %v", wantLog, snap.Logs)
	}

	ctrl.CheckDisk()
	if snap2 := ctrl.Snapshot(); snap2.DocVersion != snap.DocVersion || len(snap2.Logs) != len(snap.Logs) {
		t.Fatalf("second CheckDisk unexpectedly changed state")
	}
}

func TestSaveConflictOverwriteAndReload(t *testing.T) {
	// Overwrite path
	ctrl, p := openDiskTestWorkspace(t, "orig\n")
	ctrl.UpdateTabContent("main.s", "mine\n")
	rewriteFuture(t, p, "theirs\n")
	ctrl.CheckDisk()

	snap := ctrl.Snapshot()
	if len(snap.Tabs) != 1 || !snap.Tabs[0].Conflict {
		t.Fatalf("expected Conflict on main.s tab: %+v", snap.Tabs)
	}
	if err := ctrl.SaveActiveTab(); err != nil {
		t.Fatalf("SaveActiveTab on conflict returned err = %v, want nil (prompt held)", err)
	}
	pr := ctrl.Snapshot().Unsaved
	if pr == nil || !pr.Conflict || !pr.CanSave || !slices.Equal(pr.Tabs, []string{"main.s"}) {
		t.Fatalf("Unsaved = %+v, want conflict prompt for main.s", pr)
	}
	if _, err := ctrl.ResolveUnsaved(UnsavedSave); err != nil {
		t.Fatalf("ResolveUnsaved(Save): %v", err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "mine\n" {
		t.Fatalf("disk after overwrite = %q, want mine", string(raw))
	}

	// Cancel path keeps both versions
	ctrl.UpdateTabContent("main.s", "mine2\n")
	rewriteFuture(t, p, "theirs2\n")
	ctrl.CheckDisk()
	if err := ctrl.SaveActiveTab(); err != nil {
		t.Fatalf("SaveActiveTab (cancel case): %v", err)
	}
	if _, err := ctrl.ResolveUnsaved(UnsavedCancel); err != nil {
		t.Fatalf("ResolveUnsaved(Cancel): %v", err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "theirs2\n" {
		t.Fatalf("disk changed on Cancel: %q", string(raw))
	}
	if got := ctrl.Snapshot().ActiveContent; got != "mine2\n" {
		t.Fatalf("tab changed on Cancel: %q", got)
	}

	// Reload path takes disk text and clears dirty
	vBefore := ctrl.Snapshot().DocVersion
	if err := ctrl.SaveActiveTab(); err != nil {
		t.Fatalf("SaveActiveTab (reload case): %v", err)
	}
	if _, err := ctrl.ResolveUnsaved(UnsavedDiscard); err != nil {
		t.Fatalf("ResolveUnsaved(Discard/Reload): %v", err)
	}
	snap = ctrl.Snapshot()
	if snap.DocVersion != vBefore+1 || snap.ActiveContent != "theirs2\n" || snap.Tabs[0].Dirty || snap.Tabs[0].Conflict {
		t.Fatalf("after reload: ver=%d (was %d) content=%q tab=%+v", snap.DocVersion, vBefore, snap.ActiveContent, snap.Tabs[0])
	}
}

func TestDeletedFileKeepsEditsAndCloseAsks(t *testing.T) {
	ctrl, p := openDiskTestWorkspace(t, "orig\n")
	if err := os.Remove(p); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	ctrl.CheckDisk()
	snap := ctrl.Snapshot()
	if !snap.Tabs[0].Deleted || !snap.Tabs[0].Dirty {
		t.Fatalf("expected Deleted and Dirty: %+v", snap.Tabs[0])
	}
	if ctrl.CloseTab("main.s") {
		t.Fatal("CloseTab on deleted file returned true, want held prompt")
	}
	if ctrl.Snapshot().Unsaved == nil {
		t.Fatal("expected Unsaved prompt for deleted file")
	}
	if _, err := ctrl.ResolveUnsaved(UnsavedCancel); err != nil {
		t.Fatalf("ResolveUnsaved(Cancel): %v", err)
	}
	if err := ctrl.SaveActiveTab(); err != nil {
		t.Fatalf("SaveActiveTab recreate: %v", err)
	}
	if raw, err := os.ReadFile(p); err != nil || string(raw) != "orig\n" {
		t.Fatalf("recreated file = %q (err=%v), want orig", string(raw), err)
	}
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
		t.Fatal("Close did not finish within 2s after WatchDisk")
	}
}

func TestCheckDiskInactiveTabReloadDoesNotBumpDocVersion(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.s")
	pathB := filepath.Join(dir, "b.s")
	for p, body := range map[string]string{pathA: "oldA\n", pathB: "oldB\n"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", p, err)
		}
	}
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "a.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "a.s"
	})
	if err := ctrl.OpenFile("b.s"); err != nil {
		t.Fatalf("OpenFile(b.s): %v", err)
	}
	v0 := ctrl.Snapshot().DocVersion

	rewriteFuture(t, filepath.Join(ctrl.Snapshot().WorkspaceRoot, "a.s"), "newA\n")
	ctrl.CheckDisk()

	snap := ctrl.Snapshot()
	if snap.DocVersion != v0 {
		t.Fatalf("inactive tab reload bumped DocVersion %d -> %d", v0, snap.DocVersion)
	}
	if !ctrl.SelectTab("a.s") {
		t.Fatal("SelectTab(a.s) returned false")
	}
	if got := ctrl.Snapshot().ActiveContent; got != "newA\n" {
		t.Fatalf("a.s content after reload = %q, want newA", got)
	}
}

func TestResolveUnsavedSaveTransitionsToConflictPrompt(t *testing.T) {
	ctrl, p := openDiskTestWorkspace(t, "orig\n")
	ctrl.UpdateTabContent("main.s", "mine\n")
	rewriteFuture(t, p, "theirs\n")

	if ctrl.CloseTab("main.s") {
		t.Fatal("CloseTab on dirty main.s returned true, want held prompt")
	}
	if pr := ctrl.Snapshot().Unsaved; pr == nil || pr.Conflict {
		t.Fatalf("initial Unsaved = %+v, want normal unsaved prompt", pr)
	}
	quit, err := ctrl.ResolveUnsaved(UnsavedSave)
	if quit || err != nil {
		t.Fatalf("ResolveUnsaved(UnsavedSave) = (%v, %v), want (false, nil)", quit, err)
	}
	pr := ctrl.Snapshot().Unsaved
	if pr == nil || !pr.Conflict || !pr.CanSave || !slices.Equal(pr.Tabs, []string{"main.s"}) {
		t.Fatalf("Unsaved after conflict = %+v, want conflict prompt for main.s", pr)
	}
}
