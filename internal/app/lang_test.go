package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/lang"
)

func newTempWorkspaceController(t *testing.T) (*Controller, string) {
	t.Helper()
	dir := t.TempDir()
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	return ctrl, dir
}

func waitForWorkspaceOpen(t *testing.T, ctrl *Controller, dir string) {
	t.Helper()
	ctrl.OpenFolder(dir)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap := ctrl.Snapshot()
		if snap.WorkspaceRoot == dir && snap.FileTree != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for workspace %s to open", dir)
}

func TestControllerGotoDefinitionAcrossInclude(t *testing.T) {
	t.Parallel()

	ctrl, dir := newTempWorkspaceController(t)
	mainSrc := `.include "lib.s"
.text
_start:
    call helper
`
	libSrc := `.text
helper:
    ret
`
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForWorkspaceOpen(t, ctrl, dir)
	if err := ctrl.OpenFile("main.s"); err != nil {
		t.Fatal(err)
	}

	// GotoDefinition on helper jumps to lib.s line 2.
	helperOff := strings.Index(mainSrc, "helper") + 1
	if !ctrl.GotoDefinition("main.s", helperOff) {
		t.Fatal("GotoDefinition(helper) returned false")
	}
	snap := ctrl.Snapshot()
	if snap.ActiveTabID != "lib.s" || snap.Reveal.DocID != "lib.s" || snap.Reveal.Line != 2 {
		t.Fatalf("after GotoDefinition(helper): active=%q reveal=%+v", snap.ActiveTabID, snap.Reveal)
	}

	// GotoDefinition on .include "lib.s" opens lib.s at line 1.
	incOff := len(".include \"") + 1
	if !ctrl.GotoDefinition("main.s", incOff) {
		t.Fatal("GotoDefinition(include) returned false")
	}
	snap = ctrl.Snapshot()
	if snap.Reveal.DocID != "lib.s" || snap.Reveal.Line != 1 {
		t.Fatalf("after GotoDefinition(include): reveal=%+v", snap.Reveal)
	}
}

func TestControllerFindReferences(t *testing.T) {
	t.Parallel()

	ctrl, dir := newTempWorkspaceController(t)
	mainSrc := "call helper\n"
	libSrc := "helper:\n    ret\n"
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForWorkspaceOpen(t, ctrl, dir)
	if err := ctrl.OpenFile("main.s"); err != nil {
		t.Fatal(err)
	}

	before := ctrl.Snapshot().RefVersion
	count := ctrl.FindReferences("main.s", strings.Index(mainSrc, "helper")+1)
	if count != 2 {
		t.Fatalf("FindReferences count = %d, want 2", count)
	}
	snap := ctrl.Snapshot()
	if snap.RefSymbol != "helper" || len(snap.References) != 2 || snap.RefVersion <= before {
		t.Fatalf("Ref snapshot = sym=%q refs=%+v ver=%d", snap.RefSymbol, snap.References, snap.RefVersion)
	}
}

func TestControllerSearchWorkspaceAsyncAndCancel(t *testing.T) {
	t.Parallel()

	ctrl, dir := newTempWorkspaceController(t)
	if err := os.WriteFile(filepath.Join(dir, "a.s"), []byte("mov rax, 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.s"), []byte("; needle_disk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte("abc\x00needle_bin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForWorkspaceOpen(t, ctrl, dir)
	if err := ctrl.OpenFile("a.s"); err != nil {
		t.Fatal(err)
	}
	ctrl.UpdateTabContent("a.s", "; needle_dirty\n")

	ctrl.SearchWorkspace("needle", lang.SearchOptions{})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !ctrl.Snapshot().SearchBusy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	snap := ctrl.Snapshot()
	if snap.SearchBusy {
		t.Fatal("SearchWorkspace did not finish")
	}
	if len(snap.SearchResults) != 2 {
		t.Fatalf("SearchResults = %+v, want 2 (dirty + disk, skipping binary)", snap.SearchResults)
	}

	// Rapid successive searches must not race or keep stale results.
	ctrl.SearchWorkspace("needle_dirty", lang.SearchOptions{})
	ctrl.SearchWorkspace("needle_disk", lang.SearchOptions{})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !ctrl.Snapshot().SearchBusy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	snap = ctrl.Snapshot()
	if len(snap.SearchResults) != 1 || snap.SearchResults[0].RelPath != "b.s" {
		t.Fatalf("stale search result overwrite: %+v", snap.SearchResults)
	}
}

func TestControllerSearchDeterministicAndClearedOnFolderSwitch(t *testing.T) {
	t.Parallel()

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	for _, name := range []string{"z.s", "a.s", "m.s"} {
		body := "call common_tok\n"
		if name == "m.s" {
			body = "common_tok:\n    ret\n"
		}
		if err := os.WriteFile(filepath.Join(dir1, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir2, "other.s"), []byte("nop\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	waitForWorkspaceOpen(t, ctrl, dir1)
	if err := ctrl.OpenFile("a.s"); err != nil {
		t.Fatal(err)
	}

	// Search ordering must be deterministic across repeated runs.
	var firstOrder []string
	for i := range 5 {
		ctrl.SearchWorkspace("common_tok", lang.SearchOptions{})
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if !ctrl.Snapshot().SearchBusy {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		snap := ctrl.Snapshot()
		if len(snap.SearchResults) != 3 {
			t.Fatalf("run %d: got %d results, want 3", i, len(snap.SearchResults))
		}
		got := []string{snap.SearchResults[0].DocID, snap.SearchResults[1].DocID, snap.SearchResults[2].DocID}
		if i == 0 {
			firstOrder = got
			if got[0] != "a.s" || got[1] != "m.s" || got[2] != "z.s" {
				t.Fatalf("got unsorted order %v, want [a.s m.s z.s]", got)
			}
		} else if got[0] != firstOrder[0] || got[1] != firstOrder[1] || got[2] != firstOrder[2] {
			t.Fatalf("run %d: non-deterministic order %v != %v", i, got, firstOrder)
		}
	}

	// Populate references too, then switch folders: both must be cleared.
	if got := ctrl.FindReferences("a.s", strings.Index("call common_tok\n", "common_tok")+1); got == 0 {
		t.Fatal("expected references before folder switch")
	}
	ctrl.OpenFolder(dir2)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap := ctrl.Snapshot()
		if snap.WorkspaceRoot == dir2 && snap.FileTree != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	snap := ctrl.Snapshot()
	if snap.RefSymbol != "" || len(snap.References) != 0 {
		t.Fatalf("references not cleared on folder switch: sym=%q refs=%+v", snap.RefSymbol, snap.References)
	}
	if snap.SearchQuery != "" || len(snap.SearchResults) != 0 || snap.SearchBusy {
		t.Fatalf("search state not cleared on folder switch: query=%q busy=%v results=%+v", snap.SearchQuery, snap.SearchBusy, snap.SearchResults)
	}

	// Also ensure an in-flight search from dir1 cannot commit after wsGen advances.
	waitForWorkspaceOpen(t, ctrl, dir1)
	ctrl.SearchWorkspace("common_tok", lang.SearchOptions{})
	ctrl.OpenFolder(dir2)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap = ctrl.Snapshot()
		if snap.WorkspaceRoot == dir2 && snap.FileTree != nil && !snap.SearchBusy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	snap = ctrl.Snapshot()
	if len(snap.SearchResults) != 0 || snap.SearchQuery != "" {
		t.Fatalf("stale search committed after folder switch: query=%q results=%+v", snap.SearchQuery, snap.SearchResults)
	}
}
