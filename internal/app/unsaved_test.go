package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/workspace"
)

func TestControllerHoldsActionsThatWouldLoseUnsavedEdits(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	pathA := filepath.Join(dir, "a.s")
	for _, p := range []string{pathA, filepath.Join(dir, "b.s"), filepath.Join(other, "c.s")} {
		if err := os.WriteFile(p, []byte("; saved\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", p, err)
		}
	}
	readA := func() string {
		t.Helper()
		data, err := os.ReadFile(pathA)
		if err != nil {
			t.Fatalf("ReadFile(a.s): %v", err)
		}
		return string(data)
	}

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	// Clean state never prompts.
	if !ctrl.RequestQuit() {
		t.Fatal("RequestQuit() = false with no unsaved edits")
	}
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "a.s opened", func() bool { return ctrl.Snapshot().ActiveRelPath == "a.s" })
	if err := ctrl.OpenFile("b.s"); err != nil {
		t.Fatalf("OpenFile(b.s): %v", err)
	}
	if !ctrl.CloseTab("b.s") {
		t.Fatal("CloseTab(clean b.s) = false, want true")
	}

	// Closing a dirty tab is held back, and Cancel keeps the edits.
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited\n")
	if ctrl.CloseTab("a.s") {
		t.Fatal("CloseTab(dirty a.s) = true, want it held back")
	}
	prompt := ctrl.Snapshot().Unsaved
	if prompt == nil || !prompt.CanSave || len(prompt.Tabs) != 1 || prompt.Tabs[0] != "a.s" {
		t.Fatalf("Unsaved prompt = %+v, want one saveable tab a.s", prompt)
	}
	if quit, err := ctrl.ResolveUnsaved(UnsavedCancel); quit || err != nil {
		t.Fatalf("ResolveUnsaved(Cancel) = (%v, %v)", quit, err)
	}
	if snap := ctrl.Snapshot(); snap.Unsaved != nil || snap.ActiveContent != "; edited\n" || !snap.Tabs[0].Dirty {
		t.Fatalf("after Cancel: unsaved=%+v content=%q tabs=%+v", snap.Unsaved, snap.ActiveContent, snap.Tabs)
	}

	// Save writes the file, then closes the tab.
	ctrl.CloseTab("a.s")
	if _, err := ctrl.ResolveUnsaved(UnsavedSave); err != nil {
		t.Fatalf("ResolveUnsaved(Save): %v", err)
	}
	if got := readA(); got != "; edited\n" {
		t.Fatalf("a.s on disk = %q, want the saved edit", got)
	}
	if snap := ctrl.Snapshot(); snap.Unsaved != nil || snap.ActiveRelPath == "a.s" {
		t.Fatalf("after Save: unsaved=%+v active=%q, want a.s closed", snap.Unsaved, snap.ActiveRelPath)
	}

	// Opening another folder is held back; Discard proceeds without writing.
	if err := ctrl.OpenFile("a.s"); err != nil {
		t.Fatalf("OpenFile(a.s): %v", err)
	}
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; thrown away\n")
	root := ctrl.Snapshot().WorkspaceRoot
	ctrl.OpenFolder(other)
	if snap := ctrl.Snapshot(); snap.Unsaved == nil || snap.WorkspaceRoot != root {
		t.Fatalf("OpenFolder with dirty tab: unsaved=%+v root=%q, want held back", snap.Unsaved, snap.WorkspaceRoot)
	}
	if _, err := ctrl.ResolveUnsaved(UnsavedDiscard); err != nil {
		t.Fatalf("ResolveUnsaved(Discard): %v", err)
	}
	waitUntil(t, 2*time.Second, "other folder opened", func() bool { return ctrl.Snapshot().ActiveRelPath == "c.s" })
	if got := readA(); got != "; edited\n" {
		t.Fatalf("a.s on disk = %q after Discard, want it untouched", got)
	}

	// Quit with a dirty scratch buffer: Save cannot help, Discard confirms.
	ctrl.NewScratchTab("")
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; scratch notes\n")
	if ctrl.RequestQuit() {
		t.Fatal("RequestQuit() = true with a dirty scratch tab")
	}
	if p := ctrl.Snapshot().Unsaved; p == nil || p.CanSave {
		t.Fatalf("quit prompt = %+v, want CanSave=false for scratch-only edits", p)
	}
	if quit, err := ctrl.ResolveUnsaved(UnsavedSave); quit || err != nil || ctrl.Snapshot().Unsaved == nil {
		t.Fatalf("ResolveUnsaved(Save) on scratch = (%v, %v), want prompt still pending", quit, err)
	}
	if quit, err := ctrl.ResolveUnsaved(UnsavedDiscard); !quit || err != nil {
		t.Fatalf("ResolveUnsaved(Discard) = (%v, %v), want quit", quit, err)
	}
	if !ctrl.RequestQuit() {
		t.Fatal("RequestQuit() = false after the quit was confirmed")
	}
}

// Folder loads that do not go through OpenFolder (a path argument, session
// restore) and edits typed while a scan is running are caught where the
// workspace is swapped in.
func TestControllerFolderSwapNeverDropsEditsMadeBeforeItLands(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.s"), []byte("; saved\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	sessionPath := filepath.Join(t.TempDir(), "session.json")
	if err := workspace.SaveSession(sessionPath, workspace.SessionState{LastFolder: dir}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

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
			if snap := ctrl.Snapshot(); snap.WorkspaceRoot != "" || snap.ActiveContent != "; typed before the folder landed\n" {
				t.Fatalf("root=%q content=%q, want the scratch edits kept and no folder opened", snap.WorkspaceRoot, snap.ActiveContent)
			}
			if _, err := ctrl.ResolveUnsaved(UnsavedDiscard); err != nil {
				t.Fatalf("ResolveUnsaved(Discard): %v", err)
			}
			waitUntil(t, 2*time.Second, "folder opened after Discard", func() bool { return ctrl.Snapshot().ActiveRelPath == "a.s" })
		})
	}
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
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n  ret\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })

	scratch := ctrl.ws.NewScratch("untitled-1.s", "foo\n")
	ctrl.ToggleBreakpoint(scratch.ID, 0)
	runBuildAndWait(t, ctrl)

	if err := ctrl.SaveAs(scratch.ID, "kept.s"); err != nil {
		t.Fatalf("SaveAs: %v", err)
	}
	snap := ctrl.Snapshot()
	if snap.ActiveTabID != "kept.s" {
		t.Fatalf("ActiveTabID = %q, want kept.s", snap.ActiveTabID)
	}
	if !slices.Equal(snap.Breakpoints, []int{1}) {
		t.Fatalf("Breakpoints = %v, want [1]", snap.Breakpoints)
	}
	if len(snap.Diagnostics) != 1 || snap.Diagnostics[0].DocID != "kept.s" {
		t.Fatalf("Diagnostics = %+v, want DocID kept.s", snap.Diagnostics)
	}
	if !slices.Contains(snap.Logs, "[workspace] saved untitled-1.s as kept.s") {
		t.Fatalf("Logs missing save-as line: %v", snap.Logs)
	}
	for _, tab := range snap.Tabs {
		if tab.ID == "kept.s" && tab.Scratch {
			t.Fatalf("kept.s tab should no longer be marked Scratch")
		}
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

	if err := ctrl.RenameFile("main.s", "entry.s"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	snap := ctrl.Snapshot()
	if snap.ActiveTabID != "entry.s" || !slices.Equal(snap.Breakpoints, []int{1}) {
		t.Fatalf("after rename: active=%q bps=%v", snap.ActiveTabID, snap.Breakpoints)
	}
	if len(snap.Diagnostics) != 1 || snap.Diagnostics[0].DocID != "entry.s" {
		t.Fatalf("Diagnostics after rename = %+v, want entry.s", snap.Diagnostics)
	}
}

func TestUnsavedPromptOffersSaveAsForScratch(t *testing.T) {
	// Without a folder open, SaveAsTab is empty.
	ctrlNoWS := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrlNoWS.Close()
	id0 := ctrlNoWS.Snapshot().ActiveTabID
	ctrlNoWS.UpdateTabContent(id0, "dirty\n")
	ctrlNoWS.CloseTab(id0)
	if p := ctrlNoWS.Snapshot().Unsaved; p == nil || p.SaveAsTab != "" {
		t.Fatalf("prompt without folder = %+v, want SaveAsTab empty", p)
	}

	// With a folder open, SaveAsTab names the scratch tab and SaveAs resolves the prompt.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.OpenFolder(dir)
	waitUntil(t, 2*time.Second, "main.s opened", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })

	scratch := ctrl.NewScratchTab("")
	ctrl.UpdateTabContent(scratch.ID, "keep me\n")
	if ctrl.CloseTab(scratch.ID) {
		t.Fatal("CloseTab(dirty scratch) = true, want held back")
	}
	p := ctrl.Snapshot().Unsaved
	if p == nil || p.SaveAsTab != scratch.ID {
		t.Fatalf("Unsaved = %+v, want SaveAsTab=%q", p, scratch.ID)
	}
	if quit, err := ctrl.ResolveUnsaved(UnsavedSaveAs); quit || err != nil {
		t.Fatalf("ResolveUnsaved(UnsavedSaveAs) = (%v, %v)", quit, err)
	}
	snap := ctrl.Snapshot()
	if snap.Unsaved != nil || snap.ActiveTabID != scratch.ID {
		t.Fatalf("after UnsavedSaveAs: unsaved=%+v active=%q, want cleared and scratch active", snap.Unsaved, snap.ActiveTabID)
	}
}
