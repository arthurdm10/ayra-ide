package workspace_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/workspace"
)

func TestManagerOpenSwitchDirtySaveClose(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "main.s")
	utilPath := filepath.Join(root, "src", "util.s")
	if err := os.MkdirAll(filepath.Dir(utilPath), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(mainPath, []byte(".global _start\n"), 0o644); err != nil {
		t.Fatalf("write main.s: %v", err)
	}
	if err := os.WriteFile(utilPath, []byte("nop\n"), 0o644); err != nil {
		t.Fatalf("write util.s: %v", err)
	}

	m := workspace.NewManager()
	if m.Root() != "" || m.Name() != "" || m.ActiveID() != "" {
		t.Fatalf("expected empty initial manager state, got root=%q name=%q active=%q", m.Root(), m.Name(), m.ActiveID())
	}
	if _, ok := m.Active(); ok {
		t.Fatalf("expected no active document before opening workspace")
	}
	if _, err := m.OpenFile("main.s"); !errors.Is(err, workspace.ErrNoWorkspace) {
		t.Fatalf("OpenFile without workspace: got %v, want ErrNoWorkspace", err)
	}
	if err := m.RefreshTree(); !errors.Is(err, workspace.ErrNoWorkspace) {
		t.Fatalf("RefreshTree without workspace: got %v, want ErrNoWorkspace", err)
	}

	warnings, err := m.OpenFolder(root)
	if err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected OpenFolder warnings: %v", warnings)
	}
	evalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("eval root: %v", err)
	}
	if m.Root() != evalRoot {
		t.Fatalf("Root() = %q, want %q", m.Root(), evalRoot)
	}
	if m.Name() != filepath.Base(evalRoot) {
		t.Fatalf("Name() = %q, want %q", m.Name(), filepath.Base(evalRoot))
	}
	if m.Tree() == nil {
		t.Fatalf("expected non-nil Tree() after OpenFolder")
	}

	// Open two files.
	docMain, err := m.OpenFile("main.s")
	if err != nil {
		t.Fatalf("OpenFile main.s: %v", err)
	}
	if docMain.ID != "main.s" || docMain.Title != "main.s" || docMain.RelPath != "main.s" || docMain.Dirty || docMain.Scratch {
		t.Fatalf("unexpected docMain: %+v", docMain)
	}
	if docMain.Content != ".global _start\n" || docMain.SavedContent != ".global _start\n" {
		t.Fatalf("unexpected docMain content: %+v", docMain)
	}

	docUtil, err := m.OpenFile("src/util.s")
	if err != nil {
		t.Fatalf("OpenFile src/util.s: %v", err)
	}
	if docUtil.ID != "src/util.s" || docUtil.Title != "util.s" || m.ActiveID() != "src/util.s" {
		t.Fatalf("unexpected docUtil or activeID: doc=%+v active=%q", docUtil, m.ActiveID())
	}

	// Edit main.s and verify Dirty toggles cleanly.
	if !m.UpdateContent("main.s", ".global _start\n_start:\n  ret\n") {
		t.Fatalf("expected UpdateContent to report change")
	}
	if m.UpdateContent("main.s", ".global _start\n_start:\n  ret\n") {
		t.Fatalf("expected identical UpdateContent to report no change")
	}
	if m.UpdateContent("missing.s", "x") {
		t.Fatalf("expected UpdateContent on missing tab to return false")
	}

	editedMain, ok := m.DocumentByID("main.s")
	if !ok || !editedMain.Dirty {
		t.Fatalf("expected main.s to be dirty, got ok=%v doc=%+v", ok, editedMain)
	}

	// Re-opening main.s focuses it without clobbering unsaved edits.
	reopenedMain, err := m.OpenFile("./main.s")
	if err != nil {
		t.Fatalf("re-open main.s: %v", err)
	}
	if m.ActiveID() != "main.s" {
		t.Fatalf("expected active tab main.s, got %q", m.ActiveID())
	}
	if !reopenedMain.Dirty || reopenedMain.Content != ".global _start\n_start:\n  ret\n" {
		t.Fatalf("re-opening clobbered unsaved edits: %+v", reopenedMain)
	}
	if len(m.Tabs()) != 2 {
		t.Fatalf("expected 2 tabs, got %d", len(m.Tabs()))
	}

	// Reverting content back to SavedContent clears Dirty.
	if !m.UpdateContent("main.s", ".global _start\n") {
		t.Fatalf("expected reverting content to report change")
	}
	if cleanMain, ok := m.DocumentByID("main.s"); !ok || cleanMain.Dirty {
		t.Fatalf("expected Dirty=false after reverting content, got %+v", cleanMain)
	}

	// Edit again and SaveDocument atomically writes disk & clears Dirty.
	const updatedSource = ".global _start\n_start:\n  mov $60, %rax\n  syscall\n"
	m.UpdateContent("main.s", updatedSource)
	if err := m.SaveDocument("main.s"); err != nil {
		t.Fatalf("SaveDocument main.s: %v", err)
	}
	savedMain, ok := m.DocumentByID("main.s")
	if !ok || savedMain.Dirty || savedMain.SavedContent != updatedSource || savedMain.Content != updatedSource {
		t.Fatalf("unexpected state after SaveDocument: %+v", savedMain)
	}
	diskBytes, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatalf("read saved main.s: %v", err)
	}
	if string(diskBytes) != updatedSource {
		t.Fatalf("disk content = %q, want %q", string(diskBytes), updatedSource)
	}

	if err := m.SaveDocument("nonexistent.s"); !errors.Is(err, workspace.ErrDocumentNotFound) {
		t.Fatalf("SaveDocument missing: got %v, want ErrDocumentNotFound", err)
	}

	// Scratch document cannot be saved without a file path.
	scratch := m.NewScratch("", "xor %eax, %eax\n")
	if !scratch.Scratch || scratch.ID != "scratch:1" || scratch.Title != "untitled-1.s" || scratch.Dirty {
		t.Fatalf("unexpected scratch doc: %+v", scratch)
	}
	if m.ActiveID() != scratch.ID {
		t.Fatalf("expected active tab %q, got %q", scratch.ID, m.ActiveID())
	}
	if err := m.SaveDocument(scratch.ID); !errors.Is(err, workspace.ErrScratchDocument) {
		t.Fatalf("SaveDocument scratch: got %v, want ErrScratchDocument", err)
	}

	// Switch active tab and close tabs down to zero, checking neighbor selection.
	if !m.SetActive("src/util.s") || m.ActiveID() != "src/util.s" {
		t.Fatalf("SetActive src/util.s failed; active=%q", m.ActiveID())
	}
	if m.SetActive("nope.s") {
		t.Fatalf("SetActive nonexistent tab should return false")
	}

	// Order is [main.s, src/util.s, scratch:1]; active is index 1 (src/util.s).
	// Closing index 1 selects neighbor at index 1 (scratch:1).
	if !m.CloseTab("src/util.s") {
		t.Fatalf("CloseTab src/util.s returned false")
	}
	if m.ActiveID() != scratch.ID {
		t.Fatalf("after closing middle tab, active = %q, want %q", m.ActiveID(), scratch.ID)
	}

	// Order is [main.s, scratch:1]; closing last tab selects previous neighbor (main.s).
	if !m.CloseTab(scratch.ID) {
		t.Fatalf("CloseTab scratch returned false")
	}
	if m.ActiveID() != "main.s" {
		t.Fatalf("after closing last tab, active = %q, want main.s", m.ActiveID())
	}

	// Closing remaining tab leaves 0 tabs and empty activeID.
	if !m.CloseTab("main.s") {
		t.Fatalf("CloseTab main.s returned false")
	}
	if m.CloseTab("main.s") {
		t.Fatalf("closing already-closed tab should return false")
	}
	if len(m.Tabs()) != 0 || m.ActiveID() != "" {
		t.Fatalf("expected 0 tabs and empty activeID, got tabs=%d active=%q", len(m.Tabs()), m.ActiveID())
	}
}

func TestManagerCreateAndRenameFile(t *testing.T) {
	root := t.TempDir()
	m := workspace.NewManager()
	if _, err := m.OpenFolder(root); err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}

	// CreateFile creates nested directory, opens tab, updates tree.
	doc, err := m.CreateFile("src/helper.s", "helper:\n  ret\n")
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	if doc.ID != "src/helper.s" || doc.Title != "helper.s" || doc.RelPath != "src/helper.s" || doc.Dirty {
		t.Fatalf("unexpected created doc: %+v", doc)
	}
	if m.ActiveID() != "src/helper.s" {
		t.Fatalf("expected active tab src/helper.s, got %q", m.ActiveID())
	}
	if !treeContainsRel(m.Tree(), "src/helper.s") {
		t.Fatalf("expected workspace tree to contain src/helper.s after CreateFile")
	}

	// Refuse overwrite and traversal.
	if _, err := m.CreateFile("src/helper.s", "overwrite"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("CreateFile existing: got %v, want os.ErrExist", err)
	}
	if _, err := m.CreateFile("../escape.s", "bad"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
		t.Fatalf("CreateFile traversal: got %v, want ErrPathOutsideRoot", err)
	}

	// Create another file to test rename collision refusal.
	if _, err := m.CreateFile("src/existing.s", "nop\n"); err != nil {
		t.Fatalf("CreateFile existing.s: %v", err)
	}
	m.SetActive("src/helper.s")

	// Make unsaved edits on src/helper.s before renaming.
	const unsaved = "helper:\n  mov $1, %rax\n  ret\n"
	m.UpdateContent("src/helper.s", unsaved)

	// Rename refuses overwrite and traversal.
	if _, err := m.RenameFile("src/helper.s", "src/existing.s"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("RenameFile onto existing: got %v, want os.ErrExist", err)
	}
	if _, err := m.RenameFile("src/helper.s", "../outside.s"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
		t.Fatalf("RenameFile traversal dst: got %v, want ErrPathOutsideRoot", err)
	}
	if _, err := m.RenameFile("../outside.s", "src/math.s"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
		t.Fatalf("RenameFile traversal src: got %v, want ErrPathOutsideRoot", err)
	}

	// Rename src/helper.s -> src/math.s preserves unsaved edits and Dirty: true.
	renamed, err := m.RenameFile("src/helper.s", "src/math.s")
	if err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	evalRoot, _ := filepath.EvalSymlinks(root)
	wantAbs := filepath.Join(evalRoot, "src", "math.s")
	if renamed.ID != "src/math.s" || renamed.Title != "math.s" || renamed.RelPath != "src/math.s" || renamed.AbsPath != wantAbs {
		t.Fatalf("unexpected renamed doc metadata: %+v", renamed)
	}
	if !renamed.Dirty || renamed.Content != unsaved || renamed.SavedContent != "helper:\n  ret\n" {
		t.Fatalf("RenameFile did not preserve unsaved edits: %+v", renamed)
	}
	if m.ActiveID() != "src/math.s" {
		t.Fatalf("activeID = %q, want src/math.s", m.ActiveID())
	}
	if _, ok := m.DocumentByID("src/helper.s"); ok {
		t.Fatalf("old tab ID src/helper.s should no longer exist")
	}
	if _, err := os.Stat(filepath.Join(root, "src", "helper.s")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected old file on disk to be moved, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "math.s")); err != nil {
		t.Fatalf("expected renamed file on disk: %v", err)
	}
	if !treeContainsRel(m.Tree(), "src/math.s") || treeContainsRel(m.Tree(), "src/helper.s") {
		t.Fatalf("tree was not updated after RenameFile")
	}

	// Same-path rename is a clean no-op without forcing active tab focus.
	m.SetActive("src/existing.s")
	sameDoc, err := m.RenameFile("src/math.s", "./src/math.s")
	if err != nil {
		t.Fatalf("same-path RenameFile: %v", err)
	}
	if sameDoc.ID != "src/math.s" || !sameDoc.Dirty {
		t.Fatalf("unexpected same-path rename result: %+v", sameDoc)
	}
	if m.ActiveID() != "src/existing.s" {
		t.Fatalf("same-path RenameFile changed activeID to %q, want src/existing.s", m.ActiveID())
	}
	if _, err := m.RenameFile("does-not-exist.s", "./does-not-exist.s"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("same-path RenameFile on missing file: got %v, want os.ErrNotExist", err)
	}

	// Rename an unopened file moves it on disk and returns metadata without auto-opening a tab.
	unopenedPath := filepath.Join(root, "notes.s")
	if err := os.WriteFile(unopenedPath, []byte("; notes\n"), 0o644); err != nil {
		t.Fatalf("write notes.s: %v", err)
	}
	tabsBefore := len(m.Tabs())
	movedUnopened, err := m.RenameFile("notes.s", "docs/notes.s")
	if err != nil {
		t.Fatalf("RenameFile unopened: %v", err)
	}
	wantMovedAbs := filepath.Join(evalRoot, "docs", "notes.s")
	if movedUnopened.ID != "docs/notes.s" || movedUnopened.Title != "notes.s" || movedUnopened.RelPath != "docs/notes.s" || movedUnopened.AbsPath != wantMovedAbs {
		t.Fatalf("unexpected unopened rename metadata: %+v", movedUnopened)
	}
	if len(m.Tabs()) != tabsBefore {
		t.Fatalf("RenameFile on unopened file should not auto-open a tab: before=%d after=%d", tabsBefore, len(m.Tabs()))
	}
	if _, ok := m.DocumentByID("docs/notes.s"); ok {
		t.Fatalf("unopened renamed file should not appear in open tabs")
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "notes.s")); err != nil {
		t.Fatalf("expected renamed unopened file on disk: %v", err)
	}

	// If a stale tab already occupies the destination ID, renaming closes the stale tab.
	if _, err := m.CreateFile("stale.s", "old\n"); err != nil {
		t.Fatalf("CreateFile stale.s: %v", err)
	}
	if err := os.Remove(filepath.Join(root, "stale.s")); err != nil {
		t.Fatalf("remove stale.s externally: %v", err)
	}
	if _, err := m.RenameFile("docs/notes.s", "stale.s"); err != nil {
		t.Fatalf("RenameFile onto stale tab ID: %v", err)
	}
	if _, ok := m.DocumentByID("stale.s"); ok {
		t.Fatalf("expected stale destination tab to be closed on unopened rename")
	}
}

func TestManagerOpenFileRejectsOversizedAndDirectories(t *testing.T) {
	root := t.TempDir()
	subDir := filepath.Join(root, "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	bigFile := filepath.Join(root, "huge.s")
	if err := os.WriteFile(bigFile, bytes.Repeat([]byte("a"), (4<<20)+1), 0o644); err != nil {
		t.Fatalf("write huge.s: %v", err)
	}
	// Also create both relative and absolute in-root symlinks to confirm OpenFile supports both.
	realFile := filepath.Join(root, "subdir", "real.s")
	if err := os.WriteFile(realFile, []byte("nop\n"), 0o644); err != nil {
		t.Fatalf("write real.s: %v", err)
	}
	if err := os.Symlink(filepath.Join("subdir", "real.s"), filepath.Join(root, "link.s")); err != nil {
		t.Fatalf("symlink link.s: %v", err)
	}
	evalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("eval root: %v", err)
	}
	if err := os.Symlink(filepath.Join(evalRoot, "subdir", "real.s"), filepath.Join(root, "abs_link.s")); err != nil {
		t.Fatalf("symlink abs_link.s: %v", err)
	}

	m := workspace.NewManager()
	if _, err := m.OpenFolder(root); err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}

	if _, err := m.OpenFile("huge.s"); !errors.Is(err, workspace.ErrFileTooLarge) {
		t.Fatalf("OpenFile huge.s: got %v, want ErrFileTooLarge", err)
	}
	if _, err := m.OpenFile("subdir"); err == nil {
		t.Fatalf("OpenFile directory should return an error")
	}
	if _, err := m.OpenFile("../outside.s"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
		t.Fatalf("OpenFile traversal: got %v, want ErrPathOutsideRoot", err)
	}
	doc, err := m.OpenFile("link.s")
	if err != nil {
		t.Fatalf("OpenFile in-root relative symlink: %v", err)
	}
	if doc.Content != "nop\n" {
		t.Fatalf("in-root relative symlink content = %q, want %q", doc.Content, "nop\n")
	}
	absDoc, err := m.OpenFile("abs_link.s")
	if err != nil {
		t.Fatalf("OpenFile in-root absolute symlink: %v", err)
	}
	if absDoc.Content != "nop\n" {
		t.Fatalf("in-root absolute symlink content = %q, want %q", absDoc.Content, "nop\n")
	}
}

func TestManagerSessionStateAndRestoreTabs(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"a.s", "src/b.s", "c.s"} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("; "+rel+"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	m := workspace.NewManager()
	if _, err := m.OpenFolder(root); err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}
	if _, err := m.OpenFile("a.s"); err != nil {
		t.Fatalf("OpenFile a.s: %v", err)
	}
	scratch := m.NewScratch("scratch.s", "ret\n")
	if _, err := m.OpenFile("src/b.s"); err != nil {
		t.Fatalf("OpenFile src/b.s: %v", err)
	}
	m.SetActive(scratch.ID)

	// When active tab is scratch, ActiveTab in SessionState must be empty and scratch excluded.
	state := m.SessionState()
	if state.LastFolder != m.Root() {
		t.Fatalf("LastFolder = %q, want %q", state.LastFolder, m.Root())
	}
	if !slices.Equal(state.OpenTabs, []string{"a.s", "src/b.s"}) {
		t.Fatalf("OpenTabs = %v, want [a.s src/b.s]", state.OpenTabs)
	}
	if state.ActiveTab != "" {
		t.Fatalf("ActiveTab = %q, want empty when scratch is active", state.ActiveTab)
	}

	// Switch active to a.s and verify ActiveTab is captured.
	m.SetActive("a.s")
	state = m.SessionState()
	if state.ActiveTab != "a.s" {
		t.Fatalf("ActiveTab = %q, want a.s", state.ActiveTab)
	}

	// Simulate deleting c.s before restoring tabs in a fresh manager.
	if err := os.Remove(filepath.Join(root, "c.s")); err != nil {
		t.Fatalf("remove c.s: %v", err)
	}

	m2 := workspace.NewManager()
	if _, err := m2.OpenFolder(root); err != nil {
		t.Fatalf("m2.OpenFolder: %v", err)
	}
	warns := m2.RestoreTabs([]string{"a.s", "c.s", "../escape.s", "src/b.s"}, "a.s")
	if len(warns) != 2 {
		t.Fatalf("expected 2 warnings for missing/invalid restored tabs, got %d: %v", len(warns), warns)
	}
	tabs := m2.Tabs()
	if len(tabs) != 2 || tabs[0].ID != "a.s" || tabs[1].ID != "src/b.s" {
		t.Fatalf("unexpected restored tabs: %+v", tabs)
	}
	if m2.ActiveID() != "a.s" {
		t.Fatalf("restored ActiveID = %q, want a.s", m2.ActiveID())
	}

	// Re-opening another folder clears previous workspace tabs and resets activeID.
	root2 := t.TempDir()
	if _, err := m2.OpenFolder(root2); err != nil {
		t.Fatalf("OpenFolder root2: %v", err)
	}
	if len(m2.Tabs()) != 0 || m2.ActiveID() != "" {
		t.Fatalf("expected tabs cleared after opening new folder, got tabs=%d active=%q", len(m2.Tabs()), m2.ActiveID())
	}
}

func TestSessionSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "nested", "session.json")

	// Missing file returns zero state with no warnings or error.
	got, warns, err := workspace.LoadSession(sessionPath)
	if err != nil {
		t.Fatalf("LoadSession missing: %v", err)
	}
	if len(warns) != 0 || got.LastFolder != "" || len(got.OpenTabs) != 0 || got.ActiveTab != "" {
		t.Fatalf("unexpected missing session result: state=%+v warns=%v", got, warns)
	}

	// Malformed JSON returns warning without error so startup is never blocked.
	if err := os.MkdirAll(filepath.Dir(sessionPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(sessionPath, []byte("{broken json"), 0o644); err != nil {
		t.Fatalf("write malformed session: %v", err)
	}
	got, warns, err = workspace.LoadSession(sessionPath)
	if err != nil {
		t.Fatalf("LoadSession malformed: expected nil error, got %v", err)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "parse") {
		t.Fatalf("expected 1 parse warning, got %v", warns)
	}
	if got.LastFolder != "" || len(got.OpenTabs) != 0 || got.ActiveTab != "" {
		t.Fatalf("expected zero state on malformed JSON, got %+v", got)
	}

	// Valid save & load round-trip with deduplication and 0600 permissions.
	want := workspace.SessionState{
		LastFolder: "  /tmp/project  ",
		OpenTabs:   []string{"main.s", " ", "src/util.s", "main.s", "src/math.s", "src/util.s"},
		ActiveTab:  " src/util.s ",
	}
	if err := workspace.SaveSession(sessionPath, want); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(sessionPath)
		if err != nil {
			t.Fatalf("stat saved session: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("session.json mode = %#o, want 0o600", perm)
		}
	}

	loaded, warns, err := workspace.LoadSession(sessionPath)
	if err != nil {
		t.Fatalf("LoadSession round-trip: %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings on valid session: %v", warns)
	}
	if loaded.LastFolder != "/tmp/project" {
		t.Fatalf("LastFolder = %q, want /tmp/project", loaded.LastFolder)
	}
	if !slices.Equal(loaded.OpenTabs, []string{"main.s", "src/util.s", "src/math.s"}) {
		t.Fatalf("OpenTabs = %v, want [main.s src/util.s src/math.s]", loaded.OpenTabs)
	}
	if loaded.ActiveTab != "src/util.s" {
		t.Fatalf("ActiveTab = %q, want src/util.s", loaded.ActiveTab)
	}

	// DefaultSessionPath returns a path ending in asm-ide/session.json.
	defPath, err := workspace.DefaultSessionPath()
	if err != nil {
		t.Fatalf("DefaultSessionPath: %v", err)
	}
	if filepath.Base(defPath) != "session.json" || filepath.Base(filepath.Dir(defPath)) != "asm-ide" {
		t.Fatalf("unexpected DefaultSessionPath: %q", defPath)
	}

	// Oversized session.json returns ErrFileTooLarge and directories are rejected.
	bigSession := filepath.Join(dir, "huge-session.json")
	if err := os.WriteFile(bigSession, bytes.Repeat([]byte(" "), (1<<20)+1), 0o600); err != nil {
		t.Fatalf("write huge session: %v", err)
	}
	if _, _, err := workspace.LoadSession(bigSession); !errors.Is(err, workspace.ErrFileTooLarge) {
		t.Fatalf("LoadSession oversized: got %v, want ErrFileTooLarge", err)
	}
	if _, _, err := workspace.LoadSession(dir); err == nil {
		t.Fatalf("LoadSession directory should fail")
	}
}

func TestManagerDefensiveCopiesAndSecurityGuards(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	subDir := filepath.Join(root, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	filePath := filepath.Join(root, "main.s")
	if err := os.WriteFile(filePath, []byte("nop\n"), 0o640); err != nil {
		t.Fatalf("write main.s: %v", err)
	}

	m := workspace.NewManager()
	scan, warns, err := workspace.ScanFolder(root)
	if err != nil || len(warns) != 0 {
		t.Fatalf("ScanFolder: err=%v warns=%v", err, warns)
	}
	scan.Project = workspace.ProjectConfig{
		Assembler:    "nasm",
		IncludePaths: []string{"inc"},
	}
	scan.Tree = &workspace.FileNode{Name: "root", IsDir: true}
	m.ApplyFolderScan(scan)

	// Mutating inputs after ApplyFolderScan/SetProject/SetTree must not affect Manager.
	scan.Project.IncludePaths[0] = "mutated"
	scan.Tree.Name = "mutated"
	if got := m.Project(); !slices.Equal(got.IncludePaths, []string{"inc"}) {
		t.Fatalf("Project() was mutated through caller input: %+v", got)
	}
	if got := m.Tree(); got.Name != "root" {
		t.Fatalf("Tree() was mutated through caller input: %+v", got)
	}

	proj2 := workspace.ProjectConfig{Assembler: "gas", Args: []string{"--flag"}}
	m.SetProject(proj2)
	proj2.Args[0] = "changed"
	if got := m.Project(); !slices.Equal(got.Args, []string{"--flag"}) {
		t.Fatalf("SetProject did not clone input: %+v", got)
	}

	tree2 := &workspace.FileNode{Name: "fresh", IsDir: true}
	m.SetTree(tree2)
	tree2.Name = "mutated2"
	if got := m.Tree(); got.Name != "fresh" {
		t.Fatalf("SetTree did not clone input: %+v", got)
	}

	// RefreshTree reflects new files written on disk.
	if err := os.WriteFile(filepath.Join(root, "added.s"), []byte("ret\n"), 0o644); err != nil {
		t.Fatalf("write added.s: %v", err)
	}
	if err := m.RefreshTree(); err != nil {
		t.Fatalf("RefreshTree: %v", err)
	}
	if !treeContainsRel(m.Tree(), "added.s") {
		t.Fatalf("expected RefreshTree to include added.s")
	}

	// RenameFile rejects non-regular sources (directory).
	if _, err := m.RenameFile("sub", "sub2"); err == nil {
		t.Fatalf("RenameFile should reject directory source")
	}

	// Open and save preserves existing file mode, and re-checks SafeJoin before save.
	if _, err := m.OpenFile("main.s"); err != nil {
		t.Fatalf("OpenFile main.s: %v", err)
	}
	m.UpdateContent("main.s", "ret\n")
	if err := m.SaveDocument("main.s"); err != nil {
		t.Fatalf("SaveDocument main.s: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filePath)
		if err != nil {
			t.Fatalf("stat main.s: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o640 {
			t.Fatalf("SaveDocument changed file mode to %#o, want 0o640", perm)
		}
	}

	// If main.s is replaced externally by an escaping symlink, SaveDocument refuses to write.
	if err := os.Remove(filePath); err != nil {
		t.Fatalf("remove main.s: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "pwn.s"), filePath); err != nil {
		t.Fatalf("symlink escaping main.s: %v", err)
	}
	m.UpdateContent("main.s", "evil\n")
	if err := m.SaveDocument("main.s"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
		t.Fatalf("SaveDocument through escaping symlink: got %v, want ErrPathOutsideRoot", err)
	}

	// If main.s is replaced externally by a directory, SaveDocument fails fast without creating a temp file.
	if err := os.Remove(filePath); err != nil {
		t.Fatalf("remove symlink main.s: %v", err)
	}
	if err := os.Mkdir(filePath, 0o755); err != nil {
		t.Fatalf("mkdir main.s: %v", err)
	}
	if err := m.SaveDocument("main.s"); err == nil {
		t.Fatalf("SaveDocument onto directory target should fail")
	}
}

func TestManagerSaveAs(t *testing.T) {
	m := workspace.NewManager()
	scratch := m.NewScratch("untitled-1.s", "x\n")
	if _, err := m.SaveAs(scratch.ID, "new.s"); !errors.Is(err, workspace.ErrNoWorkspace) {
		t.Fatalf("SaveAs without folder = %v, want ErrNoWorkspace", err)
	}

	root := t.TempDir()
	if _, err := m.OpenFolder(root); err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}
	scratch = m.NewScratch("untitled-1.s", "x\n")
	if _, err := m.SaveAs(scratch.ID, "../x.s"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
		t.Fatalf("SaveAs outside root = %v, want ErrPathOutsideRoot", err)
	}
	if _, err := m.SaveAs("missing", "x.s"); !errors.Is(err, workspace.ErrDocumentNotFound) {
		t.Fatalf("SaveAs missing = %v, want ErrDocumentNotFound", err)
	}

	doc, err := m.SaveAs(scratch.ID, "sub/new.s")
	if err != nil {
		t.Fatalf("SaveAs scratch: %v", err)
	}
	if doc.ID != "sub/new.s" || doc.Scratch || doc.Dirty || doc.SavedContent != "x\n" {
		t.Fatalf("SaveAs doc = %+v, want sub/new.s clean non-scratch", doc)
	}
	data, err := os.ReadFile(filepath.Join(m.Root(), "sub", "new.s"))
	if err != nil || string(data) != "x\n" {
		t.Fatalf("saved file = %q (err=%v), want %q", string(data), err, "x\n")
	}
	if m.ActiveID() != "sub/new.s" {
		t.Fatalf("ActiveID = %q, want sub/new.s", m.ActiveID())
	}
	if _, ok := m.DocumentByID(scratch.ID); ok {
		t.Fatalf("old scratch ID %q still open", scratch.ID)
	}
	if _, err := m.SaveAs("sub/new.s", "sub/new.s"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("SaveAs onto existing file = %v, want ErrExist", err)
	}

	// Saving a file tab as a new path leaves the original untouched.
	if _, err := m.CreateFile("a.s", "orig\n"); err != nil {
		t.Fatalf("CreateFile(a.s): %v", err)
	}
	m.UpdateContent("a.s", "edited\n")
	docB, err := m.SaveAs("a.s", "b.s")
	if err != nil {
		t.Fatalf("SaveAs(a.s -> b.s): %v", err)
	}
	if docB.ID != "b.s" || docB.Dirty || docB.Content != "edited\n" {
		t.Fatalf("SaveAs b.s = %+v", docB)
	}
	origData, err := os.ReadFile(filepath.Join(m.Root(), "a.s"))
	if err != nil || string(origData) != "orig\n" {
		t.Fatalf("original a.s = %q (err=%v), want unchanged %q", string(origData), err, "orig\n")
	}
}

func writeWithFutureMtime(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("Chtimes(%s): %v", path, err)
	}
}

func openTestManagerWithFile(t *testing.T, name, content string) (*workspace.Manager, string) {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	m := workspace.NewManager()
	if _, err := m.OpenFolder(root); err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}
	if _, err := m.OpenFile(name); err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	return m, filepath.Join(m.Root(), name)
}

func TestCheckDiskIgnoresOwnSave(t *testing.T) {
	m, _ := openTestManagerWithFile(t, "a.s", "one\n")
	m.NewScratch("untitled-1.s", "scratch\n")
	m.UpdateContent("a.s", "two\n")
	if err := m.SaveDocument("a.s"); err != nil {
		t.Fatalf("SaveDocument: %v", err)
	}
	if ch := m.CheckDisk(); ch != nil {
		t.Fatalf("CheckDisk after own save = %+v, want nil", ch)
	}
	if ch := m.CheckDisk(); ch != nil {
		t.Fatalf("second CheckDisk = %+v, want nil", ch)
	}
}

func TestCheckDiskReloadsCleanTab(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "old\n")
	writeWithFutureMtime(t, p, "new\n")

	ch := m.CheckDisk()
	if len(ch) != 1 || ch[0].ID != "a.s" || ch[0].Kind != workspace.DiskReloaded {
		t.Fatalf("CheckDisk = %+v, want [{a.s DiskReloaded}]", ch)
	}
	doc, _ := m.DocumentByID("a.s")
	if doc.Content != "new\n" || doc.SavedContent != "new\n" || doc.Dirty {
		t.Fatalf("doc after reload = %+v, want new/clean", doc)
	}
	if ch := m.CheckDisk(); ch != nil {
		t.Fatalf("second CheckDisk = %+v, want nil", ch)
	}
}

func TestCheckDiskTouchOnlyIsNoChange(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "same\n")
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	if ch := m.CheckDisk(); ch != nil {
		t.Fatalf("CheckDisk after touch-only = %+v, want nil", ch)
	}
}

func TestCheckDiskMarksConflictOnDirtyTab(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")
	writeWithFutureMtime(t, p, "theirs\n")

	ch := m.CheckDisk()
	if len(ch) != 1 || ch[0].Kind != workspace.DiskConflict {
		t.Fatalf("CheckDisk = %+v, want DiskConflict", ch)
	}
	doc, _ := m.DocumentByID("a.s")
	if doc.Content != "mine\n" || !doc.Conflict {
		t.Fatalf("doc after conflict = %+v, want mine/Conflict", doc)
	}
	if ch := m.CheckDisk(); ch != nil {
		t.Fatalf("second CheckDisk = %+v, want nil (reported once)", ch)
	}
	if err := m.SaveDocument("a.s"); !errors.Is(err, workspace.ErrDiskConflict) {
		t.Fatalf("SaveDocument = %v, want ErrDiskConflict", err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "theirs\n" {
		t.Fatalf("disk content overwritten: %q", string(raw))
	}
	if err := m.OverwriteDocument("a.s"); err != nil {
		t.Fatalf("OverwriteDocument: %v", err)
	}
	doc, _ = m.DocumentByID("a.s")
	if doc.Conflict || doc.Dirty {
		t.Fatalf("doc after OverwriteDocument = %+v, want clean/no conflict", doc)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "mine\n" {
		t.Fatalf("disk content after overwrite = %q, want mine", string(raw))
	}
}

func TestSaveDetectsChangeBetweenPolls(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")
	writeWithFutureMtime(t, p, "theirs\n")

	if err := m.SaveDocument("a.s"); !errors.Is(err, workspace.ErrDiskConflict) {
		t.Fatalf("SaveDocument = %v, want ErrDiskConflict", err)
	}
	doc, _ := m.DocumentByID("a.s")
	if !doc.Conflict {
		t.Fatalf("expected Conflict set on SaveDocument")
	}
}

func TestReloadDocumentTakesDiskText(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")
	writeWithFutureMtime(t, p, "theirs\n")
	_ = m.CheckDisk()

	if err := m.ReloadDocument("a.s"); err != nil {
		t.Fatalf("ReloadDocument: %v", err)
	}
	doc, _ := m.DocumentByID("a.s")
	if doc.Content != "theirs\n" || doc.SavedContent != "theirs\n" || doc.Dirty || doc.Conflict {
		t.Fatalf("doc after ReloadDocument = %+v", doc)
	}

	if err := os.Remove(p); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := m.ReloadDocument("a.s"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReloadDocument deleted file = %v, want ErrNotExist", err)
	}
}

func TestCheckDiskDeletedFile(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	if err := os.Remove(p); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	ch := m.CheckDisk()
	if len(ch) != 1 || ch[0].Kind != workspace.DiskDeleted {
		t.Fatalf("CheckDisk = %+v, want DiskDeleted", ch)
	}
	doc, _ := m.DocumentByID("a.s")
	if !doc.Deleted || !doc.Dirty {
		t.Fatalf("doc after delete = %+v, want Deleted and Dirty", doc)
	}
	if ch := m.CheckDisk(); ch != nil {
		t.Fatalf("second CheckDisk = %+v, want nil", ch)
	}
	if err := m.SaveDocument("a.s"); err != nil {
		t.Fatalf("SaveDocument to recreate: %v", err)
	}
	doc, _ = m.DocumentByID("a.s")
	if doc.Deleted || doc.Dirty {
		t.Fatalf("doc after recreate save = %+v, want clean", doc)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "orig\n" {
		t.Fatalf("recreated file = %q, want orig", string(raw))
	}

	// Restored variant: writing the same text back emits DiskRestored.
	if err := os.Remove(p); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	_ = m.CheckDisk()
	writeWithFutureMtime(t, p, "orig\n")
	ch = m.CheckDisk()
	if len(ch) != 1 || ch[0].Kind != workspace.DiskRestored {
		t.Fatalf("CheckDisk after restore = %+v, want DiskRestored", ch)
	}
	doc, _ = m.DocumentByID("a.s")
	if doc.Deleted || doc.Dirty {
		t.Fatalf("doc after restore = %+v, want clean", doc)
	}
}

func TestSaveDocumentRefusesOverwriteWhenExternalFileExceedsLimit(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")

	huge := strings.Repeat("x", (4<<20)+1)
	writeWithFutureMtime(t, p, huge)

	if err := m.SaveDocument("a.s"); !errors.Is(err, workspace.ErrDiskConflict) {
		t.Fatalf("SaveDocument on oversized external file = %v, want ErrDiskConflict", err)
	}
	doc, _ := m.DocumentByID("a.s")
	if !doc.Conflict {
		t.Fatalf("expected Conflict set on oversized external file")
	}
	if st, err := os.Stat(p); err != nil || st.Size() != int64(len(huge)) {
		t.Fatalf("external file was overwritten: size=%d err=%v, want %d", st.Size(), err, len(huge))
	}

	// Fresh tab sees DiskConflict once from CheckDisk and updates its stamp so
	// subsequent polls do not re-read the oversized file.
	m2, p2 := openTestManagerWithFile(t, "b.s", "orig\n")
	writeWithFutureMtime(t, p2, huge)
	ch := m2.CheckDisk()
	if len(ch) != 1 || ch[0].Kind != workspace.DiskConflict {
		t.Fatalf("CheckDisk on oversized file = %+v, want DiskConflict", ch)
	}
	if ch := m2.CheckDisk(); ch != nil {
		t.Fatalf("second CheckDisk on unchanged oversized file = %+v, want nil", ch)
	}
}

func TestCheckDiskClearsConflictWhenRevertedToSavedContent(t *testing.T) {
	m, p := openTestManagerWithFile(t, "a.s", "orig\n")
	m.UpdateContent("a.s", "mine\n")

	writeWithFutureMtime(t, p, "theirs\n")
	ch := m.CheckDisk()
	if len(ch) != 1 || ch[0].Kind != workspace.DiskConflict {
		t.Fatalf("CheckDisk = %+v, want DiskConflict", ch)
	}

	writeWithFutureMtime(t, p, "orig\n")
	ch = m.CheckDisk()
	if len(ch) != 1 || ch[0].Kind != workspace.DiskRestored {
		t.Fatalf("CheckDisk after revert = %+v, want DiskRestored", ch)
	}
	doc, _ := m.DocumentByID("a.s")
	if doc.Conflict {
		t.Fatalf("expected Conflict cleared after disk reverted to SavedContent")
	}
	if !doc.Dirty {
		t.Fatalf("expected tab to remain Dirty because local edits are unsaved")
	}
	if err := m.SaveDocument("a.s"); err != nil {
		t.Fatalf("SaveDocument after revert failed: %v", err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != "mine\n" {
		t.Fatalf("disk after save = %q, want mine", string(raw))
	}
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
