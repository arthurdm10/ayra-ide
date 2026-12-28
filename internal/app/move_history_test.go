package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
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
