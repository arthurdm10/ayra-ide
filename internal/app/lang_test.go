package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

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
	require.FailNow(t, fmt.Sprintf("timed out waiting for workspace %s to open", dir))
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
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644))
	waitForWorkspaceOpen(t, ctrl, dir)
	require.NoError(t, ctrl.OpenFile("main.s"))

	// GotoDefinition on helper jumps to lib.s line 2.
	helperOff := strings.Index(mainSrc, "helper") + 1
	require.True(t, ctrl.GotoDefinition("main.s", helperOff), "GotoDefinition(helper) returned false")
	snap := ctrl.Snapshot()
	require.Equal(t, "lib.s", snap.ActiveTabID, "after GotoDefinition(helper)")
	require.Equal(t, "lib.s", snap.Reveal.DocID, "after GotoDefinition(helper)")
	require.Equal(t, 2, snap.Reveal.Line, "after GotoDefinition(helper)")

	// GotoDefinition on .include "lib.s" opens lib.s at line 1.
	incOff := len(".include \"") + 1
	require.True(t, ctrl.GotoDefinition("main.s", incOff), "GotoDefinition(include) returned false")
	snap = ctrl.Snapshot()
	require.Equal(t, "lib.s", snap.Reveal.DocID, "after GotoDefinition(include)")
	require.Equal(t, 1, snap.Reveal.Line, "after GotoDefinition(include)")
}

func TestControllerFindReferences(t *testing.T) {
	t.Parallel()

	ctrl, dir := newTempWorkspaceController(t)
	mainSrc := "call helper\n"
	libSrc := "helper:\n    ret\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644))
	waitForWorkspaceOpen(t, ctrl, dir)
	require.NoError(t, ctrl.OpenFile("main.s"))

	before := ctrl.Snapshot().RefVersion
	count := ctrl.FindReferences("main.s", strings.Index(mainSrc, "helper")+1)
	require.Equal(t, 2, count, "FindReferences count")
	snap := ctrl.Snapshot()
	require.Equal(t, "helper", snap.RefSymbol, "Ref snapshot = sym")
	require.Len(t, snap.References, 2, "Ref snapshot = sym")
	require.Greater(t, snap.RefVersion, before, "Ref snapshot = sym")
}

func TestControllerSearchWorkspaceAsyncAndCancel(t *testing.T) {
	t.Parallel()

	ctrl, dir := newTempWorkspaceController(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.s"), []byte("mov rax, 1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.s"), []byte("; needle_disk\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bin.dat"), []byte("abc\x00needle_bin\n"), 0o644))
	waitForWorkspaceOpen(t, ctrl, dir)
	require.NoError(t, ctrl.OpenFile("a.s"))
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
	require.False(t, snap.SearchBusy, "SearchWorkspace did not finish")
	require.Len(t, snap.SearchResults, 2, "SearchResults = %+v, want 2 (dirty + disk, skipping binary)", snap.SearchResults)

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
	require.Len(t, snap.SearchResults, 1, "stale search result overwrite")
	require.Equal(t, "b.s", snap.SearchResults[0].RelPath, "stale search result overwrite")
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
		require.NoError(t, os.WriteFile(filepath.Join(dir1, name), []byte(body), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir2, "other.s"), []byte("nop\n"), 0o644))

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	waitForWorkspaceOpen(t, ctrl, dir1)
	require.NoError(t, ctrl.OpenFile("a.s"))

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
		require.Len(t, snap.SearchResults, 3, "run %d: got %d results, want 3", i, len(snap.SearchResults))
		got := []string{snap.SearchResults[0].DocID, snap.SearchResults[1].DocID, snap.SearchResults[2].DocID}
		if i == 0 {
			firstOrder = got
			require.Equal(t, "a.s", got[0], "got unsorted order %v, want [a.s m.s z.s]", got)
			require.Equal(t, "m.s", got[1], "got unsorted order %v, want [a.s m.s z.s]", got)
			require.Equal(t, "z.s", got[2], "got unsorted order %v, want [a.s m.s z.s]", got)
		} else if got[0] != firstOrder[0] || got[1] != firstOrder[1] || got[2] != firstOrder[2] {
			t.Fatalf("run %d: non-deterministic order %v != %v", i, got, firstOrder)
		}
	}

	// Populate references too, then switch folders: both must be cleared.
	require.NotEqual(t, 0, ctrl.FindReferences("a.s", strings.Index("call common_tok\n", "common_tok")+1), "expected references before folder switch")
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
	require.Empty(t, snap.RefSymbol, "references not cleared on folder switch")
	require.Empty(t, snap.References, "references not cleared on folder switch")
	require.Empty(t, snap.SearchQuery, "search state not cleared on folder switch: query=%q busy=%v results=%+v", snap.SearchQuery, snap.SearchBusy, snap.SearchResults)
	require.Empty(t, snap.SearchResults, "search state not cleared on folder switch: query=%q busy=%v results=%+v", snap.SearchQuery, snap.SearchBusy, snap.SearchResults)
	require.False(t, snap.SearchBusy, "search state not cleared on folder switch: query=%q busy=%v results=%+v", snap.SearchQuery, snap.SearchBusy, snap.SearchResults)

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
	require.Empty(t, snap.SearchResults, "stale search committed after folder switch")
	require.Empty(t, snap.SearchQuery, "stale search committed after folder switch")
}
