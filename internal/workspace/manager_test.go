package workspace_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

func TestManagerOpenSwitchDirtySaveClose(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "main.s")
	utilPath := filepath.Join(root, "src", "util.s")
	require.NoError(t, os.MkdirAll(filepath.Dir(utilPath), 0o755), "mkdir src")
	require.NoError(t, os.WriteFile(mainPath, []byte(".global _start\n"), 0o644), "write main.s")
	require.NoError(t, os.WriteFile(utilPath, []byte("nop\n"), 0o644), "write util.s")

	m := workspace.NewManager()
	require.Empty(t, m.Root(), "expected empty initial manager state, got root")
	require.Empty(t, m.Name(), "expected empty initial manager state, got root")
	require.Empty(t, m.ActiveID(), "expected empty initial manager state, got root")
	_, ok := m.Active()
	require.False(t, ok, "expected no active document before opening workspace")
	_, err := m.OpenFile("main.s")
	require.ErrorIs(t, err, workspace.ErrNoWorkspace, "OpenFile without workspace")
	require.ErrorIs(t, m.RefreshTree(), workspace.ErrNoWorkspace, "RefreshTree without workspace")

	warnings, err := m.OpenFolder(root)
	require.NoError(t, err, "OpenFolder")
	require.Empty(t, warnings, "unexpected OpenFolder warnings")
	evalRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err, "eval root")
	require.Equal(t, evalRoot, m.Root())
	require.Equal(t, filepath.Base(evalRoot), m.Name())
	require.NotNil(t, m.Tree(), "expected non-nil Tree() after OpenFolder")

	// Open two files.
	docMain, err := m.OpenFile("main.s")
	require.NoError(t, err, "OpenFile main.s")
	require.Equal(t, "main.s", docMain.ID, "unexpected docMain: %+v", docMain)
	require.Equal(t, "main.s", docMain.Title, "unexpected docMain: %+v", docMain)
	require.Equal(t, "main.s", docMain.RelPath, "unexpected docMain: %+v", docMain)
	require.False(t, docMain.Dirty, "unexpected docMain: %+v", docMain)
	require.False(t, docMain.Scratch, "unexpected docMain: %+v", docMain)
	require.Equal(t, ".global _start\n", docMain.Content, "unexpected docMain content")
	require.Equal(t, ".global _start\n", docMain.SavedContent, "unexpected docMain content")

	docUtil, err := m.OpenFile("src/util.s")
	require.NoError(t, err, "OpenFile src/util.s")
	require.Equal(t, "src/util.s", docUtil.ID, "unexpected docUtil or activeID")
	require.Equal(t, "util.s", docUtil.Title, "unexpected docUtil or activeID")
	require.Equal(t, "src/util.s", m.ActiveID(), "unexpected docUtil or activeID")

	// Edit main.s and verify Dirty toggles cleanly.
	require.True(t, m.UpdateContent("main.s", ".global _start\n_start:\n  ret\n"), "expected UpdateContent to report change")
	require.False(t, m.UpdateContent("main.s", ".global _start\n_start:\n  ret\n"), "expected identical UpdateContent to report no change")
	require.False(t, m.UpdateContent("missing.s", "x"), "expected UpdateContent on missing tab to return false")

	editedMain, ok := m.DocumentByID("main.s")
	require.True(t, ok, "expected main.s to be dirty, got ok=%v doc=%+v", ok, editedMain)
	require.True(t, editedMain.Dirty, "expected main.s to be dirty, got ok=%v doc=%+v", ok, editedMain)

	// Re-opening main.s focuses it without clobbering unsaved edits.
	reopenedMain, err := m.OpenFile("./main.s")
	require.NoError(t, err, "re-open main.s")
	require.Equal(t, "main.s", m.ActiveID(), "expected active tab main.s")
	require.True(t, reopenedMain.Dirty, "re-opening clobbered unsaved edits: %+v", reopenedMain)
	require.Equal(t, ".global _start\n_start:\n  ret\n", reopenedMain.Content, "re-opening clobbered unsaved edits: %+v", reopenedMain)
	require.Len(t, m.Tabs(), 2, "expected 2 tabs")

	// Reverting content back to SavedContent clears Dirty.
	require.True(t, m.UpdateContent("main.s", ".global _start\n"), "expected reverting content to report change")
	cleanMain, ok := m.DocumentByID("main.s")
	require.True(t, ok, "main.s after reverting content")
	require.False(t, cleanMain.Dirty, "expected Dirty=false after reverting content, got %+v", cleanMain)

	// Edit again and SaveDocument atomically writes disk & clears Dirty.
	const updatedSource = ".global _start\n_start:\n  mov $60, %rax\n  syscall\n"
	m.UpdateContent("main.s", updatedSource)
	require.NoError(t, m.SaveDocument("main.s"), "SaveDocument main.s")
	savedMain, ok := m.DocumentByID("main.s")
	require.True(t, ok, "unexpected state after SaveDocument: %+v", savedMain)
	require.False(t, savedMain.Dirty, "unexpected state after SaveDocument: %+v", savedMain)
	require.Equal(t, updatedSource, savedMain.SavedContent, "unexpected state after SaveDocument: %+v", savedMain)
	require.Equal(t, updatedSource, savedMain.Content, "unexpected state after SaveDocument: %+v", savedMain)
	diskBytes, err := os.ReadFile(mainPath)
	require.NoError(t, err, "read saved main.s")
	require.Equal(t, updatedSource, string(diskBytes), "disk content")

	err = m.SaveDocument("nonexistent.s")
	require.ErrorIs(t, err, workspace.ErrDocumentNotFound, "SaveDocument missing: got %v, want ErrDocumentNotFound", err)

	// Scratch document cannot be saved without a file path.
	scratch := m.NewScratch("", "xor %eax, %eax\n")
	require.True(t, scratch.Scratch, "unexpected scratch doc: %+v", scratch)
	require.Equal(t, "scratch:1", scratch.ID, "unexpected scratch doc: %+v", scratch)
	require.Equal(t, "Untitled", scratch.Title, "unexpected scratch doc: %+v", scratch)
	require.False(t, scratch.Dirty, "unexpected scratch doc: %+v", scratch)
	require.Equal(t, scratch.ID, m.ActiveID(), "expected active tab")
	err = m.SaveDocument(scratch.ID)
	require.ErrorIs(t, err, workspace.ErrScratchDocument, "SaveDocument scratch: got %v, want ErrScratchDocument", err)

	// Switch active tab and close tabs down to zero, checking neighbor selection.
	require.True(t, m.SetActive("src/util.s"), "SetActive src/util.s failed")
	require.Equal(t, "src/util.s", m.ActiveID(), "SetActive src/util.s")
	require.False(t, m.SetActive("nope.s"), "SetActive nonexistent tab should return false")

	// Order is [main.s, src/util.s, scratch:1]; active is index 1 (src/util.s).
	// Closing index 1 selects neighbor at index 1 (scratch:1).
	require.True(t, m.CloseTab("src/util.s"), "CloseTab src/util.s returned false")
	require.Equal(t, scratch.ID, m.ActiveID(), "after closing middle tab, active")

	// Order is [main.s, scratch:1]; closing last tab selects previous neighbor (main.s).
	require.True(t, m.CloseTab(scratch.ID), "CloseTab scratch returned false")
	require.Equal(t, "main.s", m.ActiveID(), "after closing last tab, active")

	// Closing remaining tab leaves 0 tabs and empty activeID.
	require.True(t, m.CloseTab("main.s"), "CloseTab main.s returned false")
	require.False(t, m.CloseTab("main.s"), "closing already-closed tab should return false")
	require.Empty(t, m.Tabs(), "expected 0 tabs and empty activeID, got tabs")
	require.Empty(t, m.ActiveID(), "expected 0 tabs and empty activeID, got tabs")
}

func TestManagerCreateAndRenameFile(t *testing.T) {
	root := t.TempDir()
	m := workspace.NewManager()
	_, err := m.OpenFolder(root)
	require.NoError(t, err, "OpenFolder")

	// CreateFile creates nested directory, opens tab, updates tree.
	doc, err := m.CreateFile("src/helper.s", "helper:\n  ret\n")
	require.NoError(t, err, "CreateFile")
	require.Equal(t, "src/helper.s", doc.ID, "unexpected created doc: %+v", doc)
	require.Equal(t, "helper.s", doc.Title, "unexpected created doc: %+v", doc)
	require.Equal(t, "src/helper.s", doc.RelPath, "unexpected created doc: %+v", doc)
	require.False(t, doc.Dirty, "unexpected created doc: %+v", doc)
	require.Equal(t, "src/helper.s", m.ActiveID(), "expected active tab src/helper.s")
	require.True(t, treeContainsRel(m.Tree(), "src/helper.s"), "expected workspace tree to contain src/helper.s after CreateFile")

	// Refuse traversal.
	_, err = m.CreateFile("../escape.s", "bad")
	require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "CreateFile traversal: got %v, want ErrPathOutsideRoot", err)

	// Create another file to test rename collisions.
	_, err = m.CreateFile("src/existing.s", "nop\n")
	require.NoError(t, err, "CreateFile existing.s")
	m.SetActive("src/helper.s")

	// Make unsaved edits on src/helper.s before renaming.
	const unsaved = "helper:\n  mov $1, %rax\n  ret\n"
	m.UpdateContent("src/helper.s", unsaved)

	// Rename refuses to lose another tab's edits, and traversal.
	m.UpdateContent("src/existing.s", "edited\n")
	_, err = m.RenameFile("src/helper.s", "src/existing.s", true)
	require.ErrorIs(t, err, workspace.ErrUnsavedTarget, "RenameFile onto a dirty tab")
	m.UpdateContent("src/existing.s", "nop\n")
	_, err = m.RenameFile("src/helper.s", "../outside.s", false)
	require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "RenameFile traversal dst: got %v, want ErrPathOutsideRoot", err)
	_, err = m.RenameFile("../outside.s", "src/math.s", false)
	require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "RenameFile traversal src: got %v, want ErrPathOutsideRoot", err)

	// Rename src/helper.s -> src/math.s preserves unsaved edits and Dirty: true.
	renamed, err := m.RenameFile("src/helper.s", "src/math.s", false)
	require.NoError(t, err, "RenameFile")
	evalRoot, _ := filepath.EvalSymlinks(root)
	wantAbs := filepath.Join(evalRoot, "src", "math.s")
	require.Equal(t, "src/math.s", renamed.ID, "unexpected renamed doc metadata")
	require.Equal(t, "math.s", renamed.Title, "unexpected renamed doc metadata")
	require.Equal(t, "src/math.s", renamed.RelPath, "unexpected renamed doc metadata")
	require.Equal(t, wantAbs, renamed.AbsPath, "unexpected renamed doc metadata")
	require.True(t, renamed.Dirty, "RenameFile did not preserve unsaved edits: %+v", renamed)
	require.Equal(t, unsaved, renamed.Content, "RenameFile did not preserve unsaved edits: %+v", renamed)
	require.Equal(t, "helper:\n  ret\n", renamed.SavedContent, "RenameFile did not preserve unsaved edits: %+v", renamed)
	require.Equal(t, "src/math.s", m.ActiveID(), "activeID")
	_, ok := m.DocumentByID("src/helper.s")
	require.False(t, ok, "old tab ID src/helper.s should no longer exist")
	_, err = os.Stat(filepath.Join(root, "src", "helper.s"))
	require.ErrorIs(t, err, os.ErrNotExist, "expected old file on disk to be moved, stat err")
	_, err = os.Stat(filepath.Join(root, "src", "math.s"))
	require.NoError(t, err, "expected renamed file on disk")
	require.True(t, treeContainsRel(m.Tree(), "src/math.s"), "tree was not updated after RenameFile")
	require.False(t, treeContainsRel(m.Tree(), "src/helper.s"), "tree was not updated after RenameFile")

	// Same-path rename is a clean no-op without forcing active tab focus.
	m.SetActive("src/existing.s")
	sameDoc, err := m.RenameFile("src/math.s", "./src/math.s", false)
	require.NoError(t, err, "same-path RenameFile")
	require.Equal(t, "src/math.s", sameDoc.ID, "unexpected same-path rename result: %+v", sameDoc)
	require.True(t, sameDoc.Dirty, "unexpected same-path rename result: %+v", sameDoc)
	require.Equal(t, "src/existing.s", m.ActiveID(), "same-path RenameFile changed activeID")
	_, err = m.RenameFile("does-not-exist.s", "./does-not-exist.s", false)
	require.ErrorIs(t, err, os.ErrNotExist, "same-path RenameFile on missing file: got %v, want os.ErrNotExist", err)

	// Rename an unopened file moves it on disk and returns metadata without auto-opening a tab.
	unopenedPath := filepath.Join(root, "notes.s")
	require.NoError(t, os.WriteFile(unopenedPath, []byte("; notes\n"), 0o644), "write notes.s")
	tabsBefore := len(m.Tabs())
	movedUnopened, err := m.RenameFile("notes.s", "docs/notes.s", false)
	require.NoError(t, err, "RenameFile unopened")
	wantMovedAbs := filepath.Join(evalRoot, "docs", "notes.s")
	require.Equal(t, "docs/notes.s", movedUnopened.ID, "unexpected unopened rename metadata")
	require.Equal(t, "notes.s", movedUnopened.Title, "unexpected unopened rename metadata")
	require.Equal(t, "docs/notes.s", movedUnopened.RelPath, "unexpected unopened rename metadata")
	require.Equal(t, wantMovedAbs, movedUnopened.AbsPath, "unexpected unopened rename metadata")
	require.Len(t, m.Tabs(), tabsBefore, "RenameFile on unopened file should not auto-open a tab")
	_, ok = m.DocumentByID("docs/notes.s")
	require.False(t, ok, "unopened renamed file should not appear in open tabs")
	_, err = os.Stat(filepath.Join(root, "docs", "notes.s"))
	require.NoError(t, err, "expected renamed unopened file on disk")

	// If a stale tab already occupies the destination ID, renaming closes the stale tab.
	_, err = m.CreateFile("stale.s", "old\n")
	require.NoError(t, err, "CreateFile stale.s")
	require.NoError(t, os.Remove(filepath.Join(root, "stale.s")), "remove stale.s externally")
	_, err = m.RenameFile("docs/notes.s", "stale.s", false)
	require.NoError(t, err, "RenameFile onto stale tab ID")
	_, ok = m.DocumentByID("stale.s")
	require.False(t, ok, "expected stale destination tab to be closed on unopened rename")
}

func TestManagerOpenFileRejectsOversizedAndDirectories(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "subdir")
	require.NoError(t, os.MkdirAll(subDir, 0o755), "mkdir subdir")
	bigFile := filepath.Join(root, "huge.s")
	require.NoError(t, os.WriteFile(bigFile, bytes.Repeat([]byte("a"), (4<<20)+1), 0o644), "write huge.s")
	// Also create both relative and absolute in-root symlinks to confirm OpenFile supports both.
	realFile := filepath.Join(root, "subdir", "real.s")
	require.NoError(t, os.WriteFile(realFile, []byte("nop\n"), 0o644), "write real.s")
	require.NoError(t, os.Symlink(filepath.Join("subdir", "real.s"), filepath.Join(root, "link.s")), "symlink link.s")
	evalRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err, "eval root")
	require.NoError(t, os.Symlink(filepath.Join(evalRoot, "subdir", "real.s"), filepath.Join(root, "abs_link.s")), "symlink abs_link.s")

	m := workspace.NewManager()
	_, err = m.OpenFolder(root)
	require.NoError(t, err, "OpenFolder")

	_, err = m.OpenFile("huge.s")
	require.ErrorIs(t, err, workspace.ErrFileTooLarge, "OpenFile huge.s: got %v, want ErrFileTooLarge", err)
	_, err = m.OpenFile("subdir")
	require.Error(t, err, "OpenFile directory should return an error")
	_, err = m.OpenFile("../outside.s")
	require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "OpenFile traversal: got %v, want ErrPathOutsideRoot", err)
	doc, err := m.OpenFile("link.s")
	require.NoError(t, err, "OpenFile in-root relative symlink")
	require.Equal(t, "nop\n", doc.Content, "in-root relative symlink content")
	absDoc, err := m.OpenFile("abs_link.s")
	require.NoError(t, err, "OpenFile in-root absolute symlink")
	require.Equal(t, "nop\n", absDoc.Content, "in-root absolute symlink content")
}

func TestManagerSessionStateAndRestoreTabs(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"a.s", "src/b.s", "c.s"} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755), "mkdir")
		require.NoError(t, os.WriteFile(full, []byte("; "+rel+"\n"), 0o644), "write %s", rel)
	}

	m := workspace.NewManager()
	_, err := m.OpenFolder(root)
	require.NoError(t, err, "OpenFolder")
	_, err = m.OpenFile("a.s")
	require.NoError(t, err, "OpenFile a.s")
	scratch := m.NewScratch("scratch.s", "ret\n")
	_, err = m.OpenFile("src/b.s")
	require.NoError(t, err, "OpenFile src/b.s")
	m.SetActive(scratch.ID)

	// When active tab is scratch, ActiveTab in SessionState must be empty and scratch excluded.
	state := m.SessionState()
	require.Equal(t, m.Root(), state.LastFolder)
	require.Equal(t, []string{"a.s", "src/b.s"}, state.OpenTabs, "OpenTabs = %v, want [a.s src/b.s]", state.OpenTabs)
	require.Empty(t, state.ActiveTab, "ActiveTab = %q, want empty when scratch is active", state.ActiveTab)

	// Switch active to a.s and verify ActiveTab is captured.
	m.SetActive("a.s")
	state = m.SessionState()
	require.Equal(t, "a.s", state.ActiveTab, "ActiveTab = %q, want a.s", state.ActiveTab)

	// Simulate deleting c.s before restoring tabs in a fresh manager.
	require.NoError(t, os.Remove(filepath.Join(root, "c.s")), "remove c.s")

	m2 := workspace.NewManager()
	_, err = m2.OpenFolder(root)
	require.NoError(t, err, "m2.OpenFolder")
	warns := m2.RestoreTabs([]string{"a.s", "c.s", "../escape.s", "src/b.s"}, "a.s")
	require.Len(t, warns, 2, "expected 2 warnings for missing/invalid restored tabs")
	tabs := m2.Tabs()
	require.Len(t, tabs, 2, "unexpected restored tabs")
	require.Equal(t, "a.s", tabs[0].ID, "unexpected restored tabs")
	require.Equal(t, "src/b.s", tabs[1].ID, "unexpected restored tabs")
	require.Equal(t, "a.s", m2.ActiveID(), "restored ActiveID")

	// Re-opening another folder clears previous workspace tabs and resets activeID.
	root2 := t.TempDir()
	_, err = m2.OpenFolder(root2)
	require.NoError(t, err, "OpenFolder root2")
	require.Empty(t, m2.Tabs(), "expected tabs cleared after opening new folder, got tabs")
	require.Empty(t, m2.ActiveID(), "expected tabs cleared after opening new folder, got tabs")
}

func TestSessionSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "nested", "session.json")

	// Missing file returns zero state with no warnings or error.
	got, warns, err := workspace.LoadSession(sessionPath)
	require.NoError(t, err, "LoadSession missing")
	require.Empty(t, warns, "unexpected missing session result")
	require.Empty(t, got.LastFolder, "unexpected missing session result")
	require.Empty(t, got.OpenTabs, "unexpected missing session result")
	require.Empty(t, got.ActiveTab, "unexpected missing session result")

	// Malformed JSON returns warning without error so startup is never blocked.
	require.NoError(t, os.MkdirAll(filepath.Dir(sessionPath), 0o755), "mkdir")
	require.NoError(t, os.WriteFile(sessionPath, []byte("{broken json"), 0o644), "write malformed session")
	got, warns, err = workspace.LoadSession(sessionPath)
	require.NoError(t, err, "LoadSession malformed: expected nil error")
	require.Len(t, warns, 1, "expected 1 parse warning")
	require.Contains(t, warns[0], "parse", "expected 1 parse warning")
	require.Empty(t, got.LastFolder, "expected zero state on malformed JSON")
	require.Empty(t, got.OpenTabs, "expected zero state on malformed JSON")
	require.Empty(t, got.ActiveTab, "expected zero state on malformed JSON")

	// Valid save & load round-trip with deduplication and 0600 permissions.
	want := workspace.SessionState{
		LastFolder: "  /tmp/project  ",
		OpenTabs:   []string{"main.s", " ", "src/util.s", "main.s", "src/math.s", "src/util.s"},
		ActiveTab:  " src/util.s ",
	}
	require.NoError(t, workspace.SaveSession(sessionPath, want), "SaveSession")

	if runtime.GOOS != "windows" {
		info, err := os.Stat(sessionPath)
		require.NoError(t, err, "stat saved session")
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "session.json mode")
	}

	loaded, warns, err := workspace.LoadSession(sessionPath)
	require.NoError(t, err, "LoadSession round-trip")
	require.Empty(t, warns, "unexpected warnings on valid session")
	require.Equal(t, "/tmp/project", loaded.LastFolder, "LastFolder = %q, want /tmp/project", loaded.LastFolder)
	require.Equal(t, []string{"main.s", "src/util.s", "src/math.s"}, loaded.OpenTabs, "OpenTabs = %v, want [main.s src/util.s src/math.s]", loaded.OpenTabs)
	require.Equal(t, "src/util.s", loaded.ActiveTab, "ActiveTab = %q, want src/util.s", loaded.ActiveTab)

	// DefaultSessionPath returns a path ending in ayra-ide/session.json.
	defPath, err := workspace.DefaultSessionPath()
	require.NoError(t, err, "DefaultSessionPath")
	require.Equal(t, "session.json", filepath.Base(defPath), "unexpected DefaultSessionPath: %q", defPath)
	require.Equal(t, "ayra-ide", filepath.Base(filepath.Dir(defPath)), "unexpected DefaultSessionPath: %q", defPath)

	// Oversized session.json returns ErrFileTooLarge and directories are rejected.
	bigSession := filepath.Join(dir, "huge-session.json")
	require.NoError(t, os.WriteFile(bigSession, bytes.Repeat([]byte(" "), (1<<20)+1), 0o600), "write huge session")
	_, _, err = workspace.LoadSession(bigSession)
	require.ErrorIs(t, err, workspace.ErrFileTooLarge, "LoadSession oversized: got %v, want ErrFileTooLarge", err)
	_, _, err = workspace.LoadSession(dir)
	require.Error(t, err, "LoadSession directory should fail")
}

func TestManagerDefensiveCopiesAndSecurityGuards(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	subDir := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(subDir, 0o755), "mkdir sub")
	filePath := filepath.Join(root, "main.s")
	require.NoError(t, os.WriteFile(filePath, []byte("nop\n"), 0o640), "write main.s")

	m := workspace.NewManager()
	scan, warns, err := workspace.ScanFolder(root)
	require.NoError(t, err, "ScanFolder")
	require.Empty(t, warns, "ScanFolder")
	scan.Project = workspace.ProjectConfig{
		Assembler:    "nasm",
		IncludePaths: []string{"inc"},
	}
	scan.Tree = &workspace.FileNode{Name: "root", IsDir: true}
	m.ApplyFolderScan(scan)

	// Mutating inputs after ApplyFolderScan/SetProject/SetTree must not affect Manager.
	scan.Project.IncludePaths[0] = "mutated"
	scan.Tree.Name = "mutated"
	got := m.Project()
	require.Equal(t, []string{"inc"}, got.IncludePaths, "Project() was mutated through caller input: %+v", got)
	require.Equal(t, "root", m.Tree().Name, "Tree() was mutated through caller input")

	proj2 := workspace.ProjectConfig{Assembler: "gas", Args: []string{"--flag"}}
	m.SetProject(proj2)
	proj2.Args[0] = "changed"
	got = m.Project()
	require.Equal(t, []string{"--flag"}, got.Args, "SetProject did not clone input: %+v", got)

	tree2 := &workspace.FileNode{Name: "fresh", IsDir: true}
	m.SetTree(tree2)
	tree2.Name = "mutated2"
	require.Equal(t, "fresh", m.Tree().Name, "SetTree did not clone input")

	// RefreshTree reflects new files written on disk.
	require.NoError(t, os.WriteFile(filepath.Join(root, "added.s"), []byte("ret\n"), 0o644), "write added.s")
	require.NoError(t, m.RefreshTree(), "RefreshTree")
	require.True(t, treeContainsRel(m.Tree(), "added.s"), "expected RefreshTree to include added.s")

	// RenameFile rejects non-regular sources (directory).
	_, err = m.RenameFile("sub", "sub2", false)
	require.Error(t, err, "RenameFile should reject directory source")

	// Open and save preserves existing file mode, and re-checks SafeJoin before save.
	_, err = m.OpenFile("main.s")
	require.NoError(t, err, "OpenFile main.s")
	m.UpdateContent("main.s", "ret\n")
	require.NoError(t, m.SaveDocument("main.s"), "SaveDocument main.s")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filePath)
		require.NoError(t, err, "stat main.s")
		require.Equal(t, os.FileMode(0o640), info.Mode().Perm(), "SaveDocument changed file mode")
	}

	// If main.s is replaced externally by an escaping symlink, SaveDocument refuses to write.
	require.NoError(t, os.Remove(filePath), "remove main.s")
	require.NoError(t, os.Symlink(filepath.Join(outside, "pwn.s"), filePath), "symlink escaping main.s")
	m.UpdateContent("main.s", "evil\n")
	err = m.SaveDocument("main.s")
	require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "SaveDocument through escaping symlink: got %v, want ErrPathOutsideRoot", err)

	// If main.s is replaced externally by a directory, SaveDocument fails fast without creating a temp file.
	require.NoError(t, os.Remove(filePath), "remove symlink main.s")
	require.NoError(t, os.Mkdir(filePath, 0o755), "mkdir main.s")
	require.Error(t, m.SaveDocument("main.s"), "SaveDocument onto directory target should fail")
}

func TestManagerSaveAs(t *testing.T) {
	m := workspace.NewManager()
	scratch := m.NewScratch("untitled-1.s", "x\n")
	_, err := m.SaveAs(scratch.ID, "new.s")
	require.ErrorIs(t, err, workspace.ErrNoWorkspace, "SaveAs without folder")

	root := t.TempDir()
	_, err = m.OpenFolder(root)
	require.NoError(t, err, "OpenFolder")
	scratch = m.NewScratch("untitled-1.s", "x\n")
	_, err = m.SaveAs(scratch.ID, "../x.s")
	require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "SaveAs outside root")
	_, err = m.SaveAs("missing", "x.s")
	require.ErrorIs(t, err, workspace.ErrDocumentNotFound, "SaveAs missing")

	doc, err := m.SaveAs(scratch.ID, "sub/new.s")
	require.NoError(t, err, "SaveAs scratch")
	require.Equal(t, "sub/new.s", doc.ID, "SaveAs doc = %+v, want sub/new.s clean non-scratch", doc)
	require.False(t, doc.Scratch, "SaveAs doc = %+v, want sub/new.s clean non-scratch", doc)
	require.False(t, doc.Dirty, "SaveAs doc = %+v, want sub/new.s clean non-scratch", doc)
	require.Equal(t, "x\n", doc.SavedContent, "SaveAs doc = %+v, want sub/new.s clean non-scratch", doc)
	data, err := os.ReadFile(filepath.Join(m.Root(), "sub", "new.s"))
	require.NoError(t, err, "saved file")
	require.Equal(t, "x\n", string(data), "saved file")
	require.Equal(t, "sub/new.s", m.ActiveID(), "ActiveID")
	_, ok := m.DocumentByID(scratch.ID)
	require.False(t, ok, "old scratch ID %q still open", scratch.ID)
	m.UpdateContent("sub/new.s", "y\n")
	doc, err = m.SaveAs("sub/new.s", "sub/new.s")
	require.NoError(t, err, "SaveAs onto itself")
	require.False(t, doc.Dirty)

	// Saving a file tab as a new path leaves the original untouched.
	_, err = m.CreateFile("a.s", "orig\n")
	require.NoError(t, err, "CreateFile(a.s)")
	m.UpdateContent("a.s", "edited\n")
	docB, err := m.SaveAs("a.s", "b.s")
	require.NoError(t, err, "SaveAs(a.s -> b.s)")
	require.Equal(t, "b.s", docB.ID, "SaveAs b.s = %+v", docB)
	require.False(t, docB.Dirty, "SaveAs b.s = %+v", docB)
	require.Equal(t, "edited\n", docB.Content, "SaveAs b.s = %+v", docB)
	origData, err := os.ReadFile(filepath.Join(m.Root(), "a.s"))
	require.NoError(t, err, "original a.s")
	require.Equal(t, "orig\n", string(origData), "original a.s")
}

// The file dialog confirms replacing a file, so the manager does it, but the
// dialog knows nothing of edits in that file's tab.
func TestManagerReplacesChosenFile(t *testing.T) {
	for name, replace := range map[string]func(*workspace.Manager) (workspace.Document, error){
		"create":  func(m *workspace.Manager) (workspace.Document, error) { return m.CreateFile("old.s", "new\n") },
		"save as": func(m *workspace.Manager) (workspace.Document, error) { return m.SaveAs("src.s", "old.s") },
		"rename":  func(m *workspace.Manager) (workspace.Document, error) { return m.RenameFile("src.s", "old.s", true) },
	} {
		t.Run(name, func(t *testing.T) {
			m := workspace.NewManager()
			_, err := m.OpenFolder(t.TempDir())
			require.NoError(t, err)
			_, err = m.CreateFile("old.s", "old\n")
			require.NoError(t, err)
			_, err = m.CreateFile("src.s", "new\n")
			require.NoError(t, err)
			path := filepath.Join(m.Root(), "old.s")

			m.UpdateContent("old.s", "unsaved\n")
			_, err = replace(m)
			require.ErrorIs(t, err, workspace.ErrUnsavedTarget)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "old\n", string(data))

			m.UpdateContent("old.s", "old\n")
			doc, err := replace(m)
			require.NoError(t, err)
			assert.Equal(t, "old.s", doc.ID)
			assert.Equal(t, "old.s", m.ActiveID())
			data, err = os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, "new\n", string(data))
			open := 0
			for _, tab := range m.Tabs() {
				if tab.ID == "old.s" {
					open++
					assert.Equal(t, "new\n", tab.Content)
				}
			}
			assert.Equal(t, 1, open, "tabs of the replaced file")
		})
	}
}

func TestRelInside(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	outside := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
	require.NoError(t, os.Symlink(root, filepath.Join(outside, "in")))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "out")))
	for path, want := range map[string]string{
		filepath.Join(root, "sub", "a.s"):     filepath.Join("sub", "a.s"),
		filepath.Join(root, "..a.s"):          "..a.s",
		filepath.Join(outside, "in", "a.s"):   "a.s",
		filepath.Join(root, "out", "a.s"):     "",
		filepath.Join(root, "missing", "a.s"): "",
		outside:                               "",
		root:                                  "",
	} {
		rel, ok := workspace.RelInside(root, path)
		assert.Equal(t, want != "", ok, path)
		if ok {
			assert.Equal(t, want, rel, path)
		}
	}
	_, ok := workspace.RelInside("", filepath.Join(outside, "a.s"))
	assert.False(t, ok, "no folder open")
}

func writeWithFutureMtime(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600), "WriteFile(%s)", path)
	future := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(path, future, future), "Chtimes(%s)", path)
}

func openTestManagerWithFile(t *testing.T, name, content string) (*workspace.Manager, string) {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600), "WriteFile")
	m := workspace.NewManager()
	_, err := m.OpenFolder(root)
	require.NoError(t, err, "OpenFolder")
	_, err = m.OpenFile(name)
	require.NoError(t, err, "OpenFile")
	return m, filepath.Join(m.Root(), name)
}

func TestCheckDiskIgnoresOwnSave(t *testing.T) {
	m, _ := openTestManagerWithFile(t, "a.s", "one\n")
	m.NewScratch("untitled-1.s", "scratch\n")
	m.UpdateContent("a.s", "two\n")
	require.NoError(t, m.SaveDocument("a.s"), "SaveDocument")
	require.Nil(t, m.CheckDisk(), "CheckDisk after own save")
	require.Nil(t, m.CheckDisk(), "second CheckDisk")
}

func TestCheckDiskReloadsCleanTab(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "old\n")
	writeWithFutureMtime(t, p, "new\n")

	ch := m.CheckDisk()
	require.Len(t, ch, 1)
	require.Equal(t, "a.s", ch[0].ID)
	require.Equal(t, workspace.DiskReloaded, ch[0].Kind)
	doc, _ := m.DocumentByID("a.s")
	require.Equal(t, "new\n", doc.Content, "doc after reload = %+v, want new/clean", doc)
	require.Equal(t, "new\n", doc.SavedContent, "doc after reload = %+v, want new/clean", doc)
	require.False(t, doc.Dirty, "doc after reload = %+v, want new/clean", doc)
	require.Nil(t, m.CheckDisk(), "second CheckDisk")
}

func TestCheckDiskTouchOnlyIsNoChange(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "same\n")
	future := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(p, future, future), "Chtimes")
	require.Nil(t, m.CheckDisk(), "CheckDisk after touch-only")
}

func TestCheckDiskMarksConflictOnDirtyTab(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")
	writeWithFutureMtime(t, p, "theirs\n")

	ch := m.CheckDisk()
	require.Len(t, ch, 1)
	require.Equal(t, workspace.DiskConflict, ch[0].Kind)
	doc, _ := m.DocumentByID("a.s")
	require.Equal(t, "mine\n", doc.Content, "doc after conflict = %+v, want mine/Conflict", doc)
	require.True(t, doc.Conflict, "doc after conflict = %+v, want mine/Conflict", doc)
	require.Nil(t, m.CheckDisk(), "second CheckDisk, want nil (reported once)")
	err := m.SaveDocument("a.s")
	require.ErrorIs(t, err, workspace.ErrDiskConflict, "SaveDocument = %v, want ErrDiskConflict", err)
	raw, _ := os.ReadFile(p)
	require.Equal(t, "theirs\n", string(raw), "disk content overwritten")
	require.NoError(t, m.OverwriteDocument("a.s"), "OverwriteDocument")
	doc, _ = m.DocumentByID("a.s")
	require.False(t, doc.Conflict, "doc after OverwriteDocument = %+v, want clean/no conflict", doc)
	require.False(t, doc.Dirty, "doc after OverwriteDocument = %+v, want clean/no conflict", doc)
	raw, _ = os.ReadFile(p)
	require.Equal(t, "mine\n", string(raw), "disk content after overwrite = %q, want mine", string(raw))
}

func TestSaveDetectsChangeBetweenPolls(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")
	writeWithFutureMtime(t, p, "theirs\n")

	err := m.SaveDocument("a.s")
	require.ErrorIs(t, err, workspace.ErrDiskConflict, "SaveDocument = %v, want ErrDiskConflict", err)
	doc, _ := m.DocumentByID("a.s")
	require.True(t, doc.Conflict, "expected Conflict set on SaveDocument")
}

func TestReloadDocumentTakesDiskText(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")
	writeWithFutureMtime(t, p, "theirs\n")
	_ = m.CheckDisk()

	require.NoError(t, m.ReloadDocument("a.s"), "ReloadDocument")
	doc, _ := m.DocumentByID("a.s")
	require.Equal(t, "theirs\n", doc.Content, "doc after ReloadDocument = %+v", doc)
	require.Equal(t, "theirs\n", doc.SavedContent, "doc after ReloadDocument = %+v", doc)
	require.False(t, doc.Dirty, "doc after ReloadDocument = %+v", doc)
	require.False(t, doc.Conflict, "doc after ReloadDocument = %+v", doc)

	require.NoError(t, os.Remove(p), "Remove")
	err := m.ReloadDocument("a.s")
	require.ErrorIs(t, err, os.ErrNotExist, "ReloadDocument deleted file = %v, want ErrNotExist", err)
}

func TestCheckDiskDeletedFile(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	require.NoError(t, os.Remove(p), "Remove")
	ch := m.CheckDisk()
	require.Len(t, ch, 1)
	require.Equal(t, workspace.DiskDeleted, ch[0].Kind)
	doc, _ := m.DocumentByID("a.s")
	require.True(t, doc.Deleted, "doc after delete = %+v, want Deleted and Dirty", doc)
	require.True(t, doc.Dirty, "doc after delete = %+v, want Deleted and Dirty", doc)
	require.Nil(t, m.CheckDisk(), "second CheckDisk")
	require.NoError(t, m.SaveDocument("a.s"), "SaveDocument to recreate")
	doc, _ = m.DocumentByID("a.s")
	require.False(t, doc.Deleted, "doc after recreate save = %+v, want clean", doc)
	require.False(t, doc.Dirty, "doc after recreate save = %+v, want clean", doc)
	raw, _ := os.ReadFile(p)
	require.Equal(t, "orig\n", string(raw), "recreated file = %q, want orig", string(raw))

	// Restored variant: writing the same text back emits DiskRestored.
	require.NoError(t, os.Remove(p), "Remove")
	_ = m.CheckDisk()
	writeWithFutureMtime(t, p, "orig\n")
	ch = m.CheckDisk()
	require.Len(t, ch, 1, "CheckDisk after restore")
	require.Equal(t, workspace.DiskRestored, ch[0].Kind, "CheckDisk after restore")
	doc, _ = m.DocumentByID("a.s")
	require.False(t, doc.Deleted, "doc after restore = %+v, want clean", doc)
	require.False(t, doc.Dirty, "doc after restore = %+v, want clean", doc)
}

func TestSaveDocumentRefusesOverwriteWhenExternalFileExceedsLimit(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")

	huge := strings.Repeat("x", (4<<20)+1)
	writeWithFutureMtime(t, p, huge)

	err := m.SaveDocument("a.s")
	require.ErrorIs(t, err, workspace.ErrDiskConflict, "SaveDocument on oversized external file = %v, want ErrDiskConflict", err)
	doc, _ := m.DocumentByID("a.s")
	require.True(t, doc.Conflict, "expected Conflict set on oversized external file")
	st, err := os.Stat(p)
	require.NoError(t, err, "external file was overwritten")
	require.Equal(t, int64(len(huge)), st.Size(), "external file was overwritten")

	// Fresh tab sees DiskConflict once from CheckDisk and updates its stamp so
	// subsequent polls do not re-read the oversized file.
	m2, p2 := openTestManagerWithFile(t, "b.s", "orig\n")
	writeWithFutureMtime(t, p2, huge)
	ch := m2.CheckDisk()
	require.Len(t, ch, 1, "CheckDisk on oversized file")
	require.Equal(t, workspace.DiskConflict, ch[0].Kind, "CheckDisk on oversized file")
	require.Nil(t, m2.CheckDisk(), "second CheckDisk on unchanged oversized file")
}

func TestCheckDiskClearsConflictWhenRevertedToSavedContent(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")

	writeWithFutureMtime(t, p, "theirs\n")
	ch := m.CheckDisk()
	require.Len(t, ch, 1)
	require.Equal(t, workspace.DiskConflict, ch[0].Kind)

	writeWithFutureMtime(t, p, "orig\n")
	ch = m.CheckDisk()
	require.Len(t, ch, 1, "CheckDisk after revert")
	require.Equal(t, workspace.DiskRestored, ch[0].Kind, "CheckDisk after revert")
	doc, _ := m.DocumentByID("a.s")
	require.False(t, doc.Conflict, "expected Conflict cleared after disk reverted to SavedContent")
	require.True(t, doc.Dirty, "expected tab to remain Dirty because local edits are unsaved")
	require.NoError(t, m.SaveDocument("a.s"), "SaveDocument after revert failed")
	raw, _ := os.ReadFile(p)
	require.Equal(t, "mine\n", string(raw), "disk after save = %q, want mine", string(raw))
}

func treeContainsRel(node *workspace.FileNode, target string) bool {
	if node == nil {
		return false
	}
	if node.RelPath == target {
		return true
	}
	for _, child := range node.Children {
		if treeContainsRel(child, target) {
			return true
		}
	}
	return false
}
