package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMoveEntryRewritesIncbin(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/blob.bin"), []byte{0, 1, 2, 0}, 0o644))
	ctrl.UpdateTabContent("src/main.s", ".incbin \"blob.bin\", 1, 2\n")
	require.NoError(t, ctrl.RenameEntry(root, "src/blob.bin", "data.bin"))
	s := ctrl.Snapshot()
	assert.Equal(t, ".incbin \"data.bin\", 1, 2\n", s.ActiveContent)
	assert.Len(t, s.Tabs, 1, "the binary is not opened")
}

func TestMoveEntryReportsAmbiguousInclude(t *testing.T) {
	t.Parallel()
	ctrl, root := openEntryWorkspace(t, "{}")
	for name, body := range map[string]string{
		"a/main.s": ".include \"../common.inc\"\n", "a/x.bin": "a",
		"b/main.s": ".include \"../common.inc\"\n", "b/x.bin": "b",
		"common.inc": ".incbin \"x.bin\"\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(body), 0o644))
	}
	require.NoError(t, ctrl.RenameEntry(root, "b/x.bin", "y.bin"))
	assert.Contains(t, logText(ctrl), `common.inc:1: "x.bin" was left as it is: a/main.s needs "x.bin", b/main.s needs "y.bin"`)
	assert.NotContains(t, logText(ctrl), "include lines in")
}

func TestMoveEntryFollowsIncludeFoundThroughFlags(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "far.inc"), []byte("nop\n"), 0o644))
	ctrl, root := openEntryWorkspace(t, `{"extra_asm_flags": ["-Wa,-I,vendor", "-I`+outside+`"]}`)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "vendor"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "vendor/v.inc"), []byte("nop\n"), 0o644))
	ctrl.UpdateTabContent("src/main.s", ".include \"v.inc\"\n.include \"far.inc\"\n")

	require.NoError(t, ctrl.RenameEntry(root, "vendor/v.inc", "w.inc"))
	assert.Equal(t, ".include \"w.inc\"\n.include \"far.inc\"\n", ctrl.Snapshot().ActiveContent)

	// The flags keep naming the old folder, so the line cannot rely on them.
	require.NoError(t, ctrl.RenameEntry(root, "vendor", "deps"))
	assert.Equal(t, ".include \"../deps/w.inc\"\n.include \"far.inc\"\n", ctrl.Snapshot().ActiveContent)
}
