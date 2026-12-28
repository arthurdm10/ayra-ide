package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// recordStop puts one stop on line of document id into the history and coverage.
func recordStop(c *Controller, id string, line int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history.push(StopHistoryEntry{DocID: id, Line: line, RegDiffs: []RegDiff{{Name: "RAX", Value: 1}}})
	c.coverage.mark(id, line)
}

func historyDocs(s StateSnapshot) []string {
	var ids []string
	for _, e := range s.History {
		ids = append(ids, e.DocID)
	}
	return ids
}

func TestRenameFileMovesHistoryAndCoverage(t *testing.T) {
	t.Parallel()
	ctrl, _ := openEntryWorkspace(t, "{}")
	recordStop(ctrl, "src/main.s", 2)
	before := ctrl.Snapshot()

	require.NoError(t, ctrl.RenameFile("src/main.s", "src/start.s"))

	s := ctrl.Snapshot()
	assert.Equal(t, []string{"src/start.s"}, historyDocs(s))
	assert.Equal(t, map[int]bool{2: true}, s.CoverageLines)
	assert.Contains(t, s.HistoryInlays, 2)
	assert.Equal(t, []string{"src/main.s"}, historyDocs(before), "the earlier snapshot is immutable")
	assert.Equal(t, map[int]bool{2: true}, before.CoverageLines)
}

// No tab and no breakpoint names the file: history and coverage alone must
// bring it along with its folder.
func TestMoveFolderMovesHistoryAndCoverage(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	recordStop(ctrl, "src/lib.inc", 3)
	ctrl.mu.Lock()
	ctrl.coverage.mark("src/other.inc", 4) // coverage whose stop left the ring
	ctrl.mu.Unlock()
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/other.inc"), nil, 0o644))

	require.NoError(t, ctrl.RenameEntry(root, "src", "app"))

	assert.Equal(t, []string{"app/lib.inc"}, historyDocs(ctrl.Snapshot()))
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	assert.Equal(t, map[int]bool{3: true}, ctrl.coverage.lines("app/lib.inc"))
	assert.Equal(t, map[int]bool{4: true}, ctrl.coverage.lines("app/other.inc"))
	assert.Zero(t, ctrl.coverage.count("src/lib.inc"))
}

// The moved file's marks replace those of the file it replaced, as its
// breakpoints do; the replaced file's stops stay in the history without a file.
func TestRenameFileOverExistingReplacesHistoryAndCoverage(t *testing.T) {
	t.Parallel()
	ctrl, _ := openEntryWorkspace(t, "{}")
	recordStop(ctrl, "src/lib.inc", 1)
	recordStop(ctrl, "src/main.s", 2)

	require.NoError(t, ctrl.RenameFile("src/main.s", "src/lib.inc"))

	s := ctrl.Snapshot()
	assert.Equal(t, []string{"", "src/lib.inc"}, historyDocs(s))
	assert.Equal(t, map[int]bool{2: true}, s.CoverageLines)
}

// As with breakpoints, a file with no history or coverage of its own leaves
// those of the path it takes.
func TestRenameUnvisitedFileKeepsTargetHistory(t *testing.T) {
	t.Parallel()
	ctrl, _ := openEntryWorkspace(t, "{}")
	recordStop(ctrl, "src/lib.inc", 1)

	require.NoError(t, ctrl.RenameFile("src/main.s", "src/lib.inc"))

	s := ctrl.Snapshot()
	assert.Equal(t, []string{"src/lib.inc"}, historyDocs(s))
	assert.Equal(t, map[int]bool{1: true}, s.CoverageLines)
}

func TestStopAfterMoveIsRecordedUnderNewID(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _, root := newBreakpointWorkspace(t, dbg)
	require.NoError(t, os.Mkdir(filepath.Join(root, "dir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "dir", "lib.inc"), []byte("nop\nnop\nnop\n"), 0o644))
	ctrl.StartDebug("", "main.s")
	waitStopped(t, ctrl)

	require.NoError(t, ctrl.RenameEntry(root, "dir", "other"))
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: filepath.Join(root, "dir", "lib.inc"), Line: 2, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stop in the moved file", func() bool { return ctrl.Snapshot().ActiveTabID == "other/lib.inc" })

	s := ctrl.Snapshot()
	require.NotEmpty(t, s.History)
	assert.Equal(t, "other/lib.inc", s.History[len(s.History)-1].DocID)
	assert.Equal(t, map[int]bool{2: true}, s.CoverageLines)
}

func TestMoveRetargetsListingAndRunThrough(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	ctrl.mu.Lock()
	ctrl.listing = &builtListing{docID: "src/lib.inc"}
	ctrl.through = &throughTarget{docID: "src/lib.inc", line: 1}
	ctrl.mu.Unlock()

	require.NoError(t, ctrl.RenameEntry(root, "src", "app"))

	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	assert.Equal(t, "app/lib.inc", ctrl.listing.docID)
	assert.Equal(t, "app/lib.inc", ctrl.through.docID)
}

// resultDocs returns the documents named by Find References and by the workspace
// search, after checking that a match names one path.
func resultDocs(t *testing.T, s StateSnapshot) (refs, matches []string) {
	t.Helper()
	for _, r := range s.References {
		refs = append(refs, r.DocID)
	}
	for _, m := range s.SearchResults {
		assert.Equal(t, m.DocID, m.RelPath)
		matches = append(matches, m.DocID)
	}
	return refs, matches
}

func TestSearchResultsFollowMoves(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/main.s"), []byte("_start:\n    call f\n    ret\n"), 0o644))
	ctrl.CheckDisk()
	require.Equal(t, 2, ctrl.FindReferences("src/main.s", len("_start:\n    call ")))
	ctrl.SearchWorkspace("ret", lang.SearchOptions{})
	waitUntil(t, 2*time.Second, "search", func() bool { return !ctrl.Snapshot().SearchBusy })
	check := func(step string, want ...string) {
		t.Helper()
		refs, matches := resultDocs(t, ctrl.Snapshot())
		assert.Equal(t, want, refs, "%s: references", step)
		assert.Equal(t, want, matches, "%s: search", step)
	}
	check("before", "src/lib.inc", "src/main.s")
	before := ctrl.Snapshot()

	require.NoError(t, ctrl.RenameEntry(root, "src", "app"))
	check("folder renamed", "app/lib.inc", "app/main.s")
	require.NoError(t, ctrl.RenameFile("app/main.s", "start.s"))
	check("file renamed", "app/lib.inc", "start.s")
	require.NoError(t, ctrl.RenameFile("start.s", "app/lib.inc"))
	check("file replaced", "app/lib.inc")
	require.NoError(t, ctrl.DeleteEntry(root, "app", true))
	check("folder deleted")

	refs, _ := resultDocs(t, before)
	assert.Equal(t, []string{"src/lib.inc", "src/main.s"}, refs, "the earlier snapshot is immutable")
}

// A search that started before a move finds its matches under the old path.
func TestRunningSearchFollowsMove(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	ctrl.mu.Lock()
	ctrl.searchBusy = true
	ctrl.mu.Unlock()
	require.NoError(t, ctrl.RenameEntry(root, "src", "app"))
	require.NoError(t, ctrl.MoveEntry(root, "app/main.s", ""))

	matches := []lang.FileMatch{{DocID: "src/lib.inc"}, {DocID: "src/main.s"}}
	ctrl.mu.Lock()
	moveMatches(matches, ctrl.searchMoves)
	ctrl.mu.Unlock()
	assert.Equal(t, []lang.FileMatch{{DocID: "app/lib.inc", RelPath: "app/lib.inc"}, {DocID: "main.s", RelPath: "main.s"}}, matches)
}

func TestSaveAsMovesResultsOfScratchOnly(t *testing.T) {
	t.Parallel()
	ctrl, _ := openEntryWorkspace(t, "{}")
	scratch := ctrl.NewScratchTab("").ID
	ctrl.mu.Lock()
	ctrl.searchResults = []lang.FileMatch{{DocID: scratch, RelPath: scratch}, {DocID: "src/main.s", RelPath: "src/main.s"}}
	ctrl.mu.Unlock()

	require.NoError(t, ctrl.SaveAs(scratch, "new.s"))
	require.NoError(t, ctrl.SaveAs("src/main.s", "copy.s"))
	_, matches := resultDocs(t, ctrl.Snapshot())
	assert.Equal(t, []string{"new.s", "src/main.s"}, matches)
}

// A file moved to the path of a deleted one starts without its marks, even when
// it has none of its own.
func TestDeletedFileLeavesNoHistoryOrCoverage(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	recordStop(ctrl, "src/lib.inc", 1)
	before := ctrl.Snapshot()

	require.NoError(t, ctrl.DeleteEntry(root, "src/lib.inc", true))
	require.NoError(t, ctrl.RenameEntry(root, "src/main.s", "lib.inc"))

	s := ctrl.Snapshot()
	require.Equal(t, "src/lib.inc", s.ActiveTabID)
	assert.Empty(t, s.CoverageLines)
	assert.Empty(t, s.HistoryInlays)
	assert.Equal(t, []string{""}, historyDocs(s), "the stop itself stays")
	assert.Equal(t, []string{"src/lib.inc"}, historyDocs(before), "the earlier snapshot is immutable")
}
