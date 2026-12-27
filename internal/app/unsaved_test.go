package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

func TestControllerHoldsActionsThatWouldLoseUnsavedEdits(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	pathA := filepath.Join(dir, "a.s")
	for _, p := range []string{pathA, filepath.Join(dir, "b.s"), filepath.Join(other, "c.s")} {
		require.NoError(t, os.WriteFile(p, []byte("; saved\n"), 0o600), "WriteFile(%s)", p)
	}
	readA := func() string {
		t.Helper()
		data, err := os.ReadFile(pathA)
		require.NoError(t, err, "ReadFile(a.s)")
		return string(data)
	}

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	// Clean state never prompts.
	require.True(t, ctrl.RequestQuit(), "RequestQuit() = false with no unsaved edits")
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "a.s opened", func() bool { return ctrl.Snapshot().ActiveRelPath == "a.s" })
	require.NoError(t, ctrl.OpenFile("b.s"), "OpenFile(b.s)")
	require.True(t, ctrl.CloseTab("b.s"), "CloseTab(clean b.s) = false, want true")

	// Closing a dirty tab is held back, and Cancel keeps the edits.
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited\n")
	require.False(t, ctrl.CloseTab("a.s"), "CloseTab(dirty a.s) = true, want it held back")
	prompt := ctrl.Snapshot().Unsaved
	require.NotNil(t, prompt, "Unsaved prompt = %+v, want one saveable tab a.s", prompt)
	require.True(t, prompt.CanSave, "Unsaved prompt = %+v, want one saveable tab a.s", prompt)
	require.Len(t, prompt.Tabs, 1, "Unsaved prompt = %+v, want one saveable tab a.s", prompt)
	require.Equal(t, "a.s", prompt.Tabs[0], "Unsaved prompt = %+v, want one saveable tab a.s", prompt)
	quit, err := ctrl.ResolveUnsaved(UnsavedCancel)
	require.False(t, quit, "ResolveUnsaved(Cancel) = (%v, %v)", quit, err)
	require.NoError(t, err, "ResolveUnsaved(Cancel) = (%v, %v)", quit, err)
	snap := ctrl.Snapshot()
	require.Nil(t, snap.Unsaved, "after Cancel: unsaved=%+v content=%q tabs=%+v", snap.Unsaved, snap.ActiveContent, snap.Tabs)
	require.Equal(t, "; edited\n", snap.ActiveContent, "after Cancel: unsaved=%+v content=%q tabs=%+v", snap.Unsaved, snap.ActiveContent, snap.Tabs)
	require.True(t, snap.Tabs[0].Dirty, "after Cancel: unsaved=%+v content=%q tabs=%+v", snap.Unsaved, snap.ActiveContent, snap.Tabs)

	// Save writes the file, then closes the tab.
	ctrl.CloseTab("a.s")
	_, err = ctrl.ResolveUnsaved(UnsavedSave)
	require.NoError(t, err, "ResolveUnsaved(Save)")
	got := readA()
	require.Equal(t, "; edited\n", got, "a.s on disk = %q, want the saved edit", got)
	snap = ctrl.Snapshot()
	require.Nil(t, snap.Unsaved, "after Save")
	require.NotEqual(t, "a.s", snap.ActiveRelPath, "after Save")

	// Opening another folder is held back; Discard proceeds without writing.
	require.NoError(t, ctrl.OpenFile("a.s"), "OpenFile(a.s)")
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; thrown away\n")
	root := ctrl.Snapshot().WorkspaceRoot
	ctrl.OpenFolder(other)
	snap = ctrl.Snapshot()
	require.NotNil(t, snap.Unsaved, "OpenFolder with dirty tab")
	require.Equal(t, root, snap.WorkspaceRoot, "OpenFolder with dirty tab")
	_, err = ctrl.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err, "ResolveUnsaved(Discard)")
	waitUntil(t, 2*time.Second, "other folder opened", func() bool { return ctrl.Snapshot().ActiveRelPath == "c.s" })
	got = readA()
	require.Equal(t, "; edited\n", got, "a.s on disk = %q after Discard, want it untouched", got)

	// Quit with a dirty scratch buffer: Save cannot help, Discard confirms.
	ctrl.NewScratchTab("")
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; scratch notes\n")
	require.False(t, ctrl.RequestQuit(), "RequestQuit() = true with a dirty scratch tab")
	p := ctrl.Snapshot().Unsaved
	require.NotNil(t, p, "quit prompt = %+v, want CanSave=false for scratch-only edits", p)
	require.False(t, p.CanSave, "quit prompt = %+v, want CanSave=false for scratch-only edits", p)
	quit, err = ctrl.ResolveUnsaved(UnsavedSave)
	require.False(t, quit, "ResolveUnsaved(Save) on scratch = (%v, %v), want prompt still pending", quit, err)
	require.NoError(t, err, "ResolveUnsaved(Save) on scratch = (%v, %v), want prompt still pending", quit, err)
	require.NotNil(t, ctrl.Snapshot().Unsaved, "ResolveUnsaved(Save) on scratch = (%v, %v), want prompt still pending", quit, err)
	quit, err = ctrl.ResolveUnsaved(UnsavedDiscard)
	require.True(t, quit, "ResolveUnsaved(Discard) = (%v, %v), want quit", quit, err)
	require.NoError(t, err, "ResolveUnsaved(Discard) = (%v, %v), want quit", quit, err)
	require.True(t, ctrl.RequestQuit(), "RequestQuit() = false after the quit was confirmed")
}

// Folder loads that do not go through OpenFolder (a path argument, session
// restore) and edits typed while a scan is running are caught where the
// workspace is swapped in.
func TestControllerFolderSwapNeverDropsEditsMadeBeforeItLands(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.s"), []byte("; saved\n"), 0o600), "WriteFile")
	sessionPath := filepath.Join(t.TempDir(), "session.json")
	require.NoError(t, workspace.SaveSession(sessionPath, workspace.SessionState{LastFolder: dir}), "SaveSession")

	for name, load := range map[string]func(*Controller){
		"OpenPath":       func(c *Controller) { c.OpenPath(dir) },
		"RestoreSession": func(c *Controller) { c.RestoreSession() },
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
			defer ctrl.Close()
			ctrl.SetSessionPath(sessionPath)
			ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; typed before the folder landed\n")

			load(ctrl)
			waitUntil(t, 2*time.Second, "folder swap held back", func() bool { return ctrl.Snapshot().Unsaved != nil })
			snap := ctrl.Snapshot()
			require.Empty(t, snap.WorkspaceRoot, "root=%q content=%q, want the scratch edits kept and no folder opened", snap.WorkspaceRoot, snap.ActiveContent)
			require.Equal(t, "; typed before the folder landed\n", snap.ActiveContent, "root=%q content=%q, want the scratch edits kept and no folder opened", snap.WorkspaceRoot, snap.ActiveContent)
			_, err := ctrl.ResolveUnsaved(UnsavedDiscard)
			require.NoError(t, err, "ResolveUnsaved(Discard)")
			waitUntil(t, 2*time.Second, "folder opened after Discard", func() bool { return ctrl.Snapshot().ActiveRelPath == "a.s" })
		})
	}
}

func TestCloseFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.s")
	require.NoError(t, os.WriteFile(path, []byte("; saved\n"), 0o600), "WriteFile")
	sessionPath := filepath.Join(t.TempDir(), "session.json")

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.SetSessionPath(sessionPath)
	before := ctrl.Snapshot()
	ctrl.CloseFolder()
	require.Equal(t, before.DocVersion, ctrl.Snapshot().DocVersion, "closing with no folder open must do nothing")

	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "session saved", func() bool {
		state, _, err := workspace.LoadSession(sessionPath)
		return err == nil && state.LastFolder != ""
	})

	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited\n")
	ctrl.CloseFolder()
	snap := ctrl.Snapshot()
	require.NotNil(t, snap.Unsaved, "a dirty tab must hold the close")
	require.Equal(t, "Closing the folder", snap.Unsaved.Action)
	require.NotEmpty(t, snap.WorkspaceRoot, "the folder must stay open while held")

	_, err := ctrl.ResolveUnsaved(UnsavedSave)
	require.NoError(t, err, "ResolveUnsaved(Save)")
	snap = ctrl.Snapshot()
	require.Nil(t, snap.Unsaved)
	require.Empty(t, snap.WorkspaceRoot)
	require.Len(t, snap.Tabs, 1)
	require.True(t, snap.Tabs[0].Scratch, "want the starter scratch tab")
	data, err := os.ReadFile(path)
	require.NoError(t, err, "ReadFile")
	require.Equal(t, "; edited\n", string(data))

	state, _, err := workspace.LoadSession(sessionPath)
	require.NoError(t, err, "LoadSession")
	require.Equal(t, workspace.SessionState{}, state, "the next launch must not reopen the folder")
}

func TestSaveAsRetargetsDocumentState(t *testing.T) {
	staged := filepath.Join(t.TempDir(), "untitled-1.s")
	backend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		buildFn: func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
			return &toolchain.BuildResult{
				Assembler:  toolchain.KindGAS,
				SourcePath: staged,
				BuildLog:   staged + ":1: Error: bad op\n",
			}, errors.New("assemble failed")
		},
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n  ret\n"), 0o644), "WriteFile")
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })

	scratch := ctrl.ws.NewScratch("untitled-1.s", "foo\n")
	ctrl.ToggleBreakpoint(scratch.ID, 0)
	runBuildAndWait(t, ctrl)

	require.NoError(t, ctrl.SaveAs(scratch.ID, "kept.s"), "SaveAs")
	snap := ctrl.Snapshot()
	require.Equal(t, "kept.s", snap.ActiveTabID, "ActiveTabID = %q, want kept.s", snap.ActiveTabID)
	require.Equal(t, []int{1}, snap.Breakpoints, "Breakpoints = %v, want [1]", snap.Breakpoints)
	require.Len(t, snap.Diagnostics, 1)
	require.Equal(t, "kept.s", snap.Diagnostics[0].DocID)
	require.Contains(t, snap.Logs, "[workspace] saved untitled-1.s as kept.s", "Logs missing save-as line")
	for _, tab := range snap.Tabs {
		require.False(t, tab.ID == "kept.s" && tab.Scratch, "kept.s tab should no longer be marked Scratch")
	}
}

func TestRenameFileStillRetargets(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	mainPath := filepath.Join(root, "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
			BuildLog:   mainPath + ":1: Error: err\n",
		}, errors.New("assemble failed")
	}
	ctrl.ToggleBreakpoint("main.s", 0)
	runBuildAndWait(t, ctrl)

	require.NoError(t, ctrl.RenameFile("main.s", "entry.s"), "RenameFile")
	snap := ctrl.Snapshot()
	require.Equal(t, "entry.s", snap.ActiveTabID, "after rename")
	require.Equal(t, []int{1}, snap.Breakpoints, "after rename")
	require.Len(t, snap.Diagnostics, 1, "Diagnostics after rename")
	require.Equal(t, "entry.s", snap.Diagnostics[0].DocID, "Diagnostics after rename")
}

func TestUnsavedPromptOffersSaveAsForScratch(t *testing.T) {
	// Save As works without a folder: it opens the one saved to.
	ctrlNoWS := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrlNoWS.Close()
	id0 := ctrlNoWS.Snapshot().ActiveTabID
	ctrlNoWS.UpdateTabContent(id0, "dirty\n")
	ctrlNoWS.CloseTab(id0)
	noFolder := ctrlNoWS.Snapshot().Unsaved
	require.NotNil(t, noFolder, "prompt without folder")
	require.Equal(t, id0, noFolder.SaveAsTab, "prompt without folder = %+v", noFolder)

	// With a folder open, SaveAsTab names the scratch tab and SaveAs resolves the prompt.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n"), 0o644), "WriteFile")
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })

	scratch := ctrl.NewScratchTab("")
	ctrl.UpdateTabContent(scratch.ID, "keep me\n")
	require.False(t, ctrl.CloseTab(scratch.ID), "CloseTab(dirty scratch) = true, want held back")
	p := ctrl.Snapshot().Unsaved
	require.NotNil(t, p)
	require.Equal(t, scratch.ID, p.SaveAsTab)
	quit, err := ctrl.ResolveUnsaved(UnsavedSaveAs)
	require.False(t, quit, "ResolveUnsaved(UnsavedSaveAs) = (%v, %v)", quit, err)
	require.NoError(t, err, "ResolveUnsaved(UnsavedSaveAs) = (%v, %v)", quit, err)
	snap := ctrl.Snapshot()
	require.Nil(t, snap.Unsaved, "after UnsavedSaveAs")
	require.Equal(t, scratch.ID, snap.ActiveTabID, "after UnsavedSaveAs")
}
