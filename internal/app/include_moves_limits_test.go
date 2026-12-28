package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeUnder(t *testing.T, root, name, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o644))
}

func TestMoveEntryFollowsSourcesPastTheTreeLimits(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	deep := strings.Repeat("d/", 14) + "main.s"
	writeUnder(t, root, deep, ".include \"src/lib.inc\"\n")
	for i := range 2100 {
		writeUnder(t, root, fmt.Sprintf("many/%04d.txt", i), "")
	}
	writeUnder(t, root, "zz/last.s", ".include \"src/lib.inc\"\n")

	require.NoError(t, ctrl.RenameEntry(root, "src/lib.inc", "moved.inc"))
	for _, id := range []string{deep, "zz/last.s"} {
		require.NoError(t, ctrl.OpenFile(id))
		assert.Equal(t, ".include \"src/moved.inc\"\n", ctrl.Snapshot().ActiveContent, id)
	}
}

func TestMoveEntryReportsWhatItCannotRewrite(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	writeUnder(t, root, "data/blob.bin", "a")
	writeUnder(t, root, "data/stays.bin", "a")
	src := fmt.Sprintf(".incbin %q\n.incbin %q\n.incbin \"da\\ta\"\n.macro m f\n.incbin \"\\f\"\n.endm\n",
		filepath.Join(root, "data/blob.bin"), filepath.Join(root, "src/lib.inc"))
	writeUnder(t, root, "uses.s", src)

	require.NoError(t, ctrl.RenameEntry(root, "data", "assets"))
	log := logText(ctrl)
	assert.Contains(t, log, "uses.s:1:")
	assert.Contains(t, log, "by its absolute path")
	assert.NotContains(t, log, "uses.s:2:", "an unmoved file is not reported")
	assert.Contains(t, log, "uses.s:3: could not be checked")
	assert.Contains(t, log, "uses.s:5: could not be checked")
	got, err := os.ReadFile(filepath.Join(root, "uses.s"))
	require.NoError(t, err)
	assert.Equal(t, src, string(got))
	assert.Len(t, ctrl.Snapshot().Tabs, 1, "nothing was rewritten")
}

// Every move reports these lines, so a source full of them must not flood the log.
func TestMoveEntryCapsUnreadableIncludes(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	writeUnder(t, root, "data/blob.bin", "a")
	writeUnder(t, root, "uses.s", strings.Repeat(".incbin \"da\\ta\"\n", maxMoveNotes+3))

	require.NoError(t, ctrl.RenameEntry(root, "data", "assets"))
	log := logText(ctrl)
	assert.Equal(t, maxMoveNotes, strings.Count(log, "could not be checked, the file name"))
	assert.Contains(t, log, "3 more lines could not be checked")
}

func TestReadSourcesSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeUnder(t, root, "a.s", "nop\n")
	writeUnder(t, root, "b.s", strings.Repeat("nop\n", 100))
	writeUnder(t, root, ".git/c.s", "nop\n")
	writeUnder(t, root, "d.txt", "nop\n")
	require.NoError(t, os.Symlink("gone", filepath.Join(root, "e.s")))

	files, notes := readSources(context.Background(), root, nil, 16, 100)
	assert.Equal(t, map[string]string{"a.s": "nop\n"}, files)
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "b.s")

	for i := range 15 {
		writeUnder(t, root, fmt.Sprintf("big%02d.s", i), strings.Repeat("nop\n", 100))
	}
	_, notes = readSources(context.Background(), root, nil, 16, 100)
	require.Len(t, notes, maxMoveNotes+1)
	assert.Contains(t, notes[maxMoveNotes], "6 more")

	_, notes = readSources(context.Background(), root, nil, 1<<20, 3)
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "too many files")
}
