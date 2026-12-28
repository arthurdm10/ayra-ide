package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replayFolder records main.s of a folder holding files and returns a function
// that restarts the replay and reports whether it was recorded anew.
func replayFolder(t *testing.T, rr string, files map[string]string) (root string, restart func() bool) {
	t.Helper()
	installFakeRR(t, rr)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)
	root = t.TempDir()
	for name, text := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o600))
	}
	ctrl.OpenFolder(root)
	waitUntil(t, 5*time.Second, "folder", func() bool { return ctrl.Snapshot().WorkspaceRoot != "" })
	require.NoError(t, ctrl.OpenFile("main.s"))

	n := int32(0)
	start := func() string {
		t.Helper()
		n++
		waitUntil(t, 15*time.Second, "start", func() bool { return dbg.startCalls.Load() == n && !ctrl.Snapshot().Busy })
		return dbg.getLastSpec().ReplayTrace
	}
	ctrl.RecordAndReplay(files["main.s"], "main.s")
	trace := start()
	return root, func() bool {
		t.Helper()
		ctrl.RestartDebug("", "main.s")
		last := trace
		trace = start()
		return trace != last
	}
}

const incbinProgram = ".globl _start\n_start:\n mov $60, %eax\n xor %edi, %edi\n syscall\n.data\n"

func TestRestartNoticesAChangedIncbinFile(t *testing.T) {
	later := time.Now().Add(time.Hour)
	for name, files := range map[string]map[string]string{
		"in the source":       {"main.s": incbinProgram + ".incbin \"blob.bin\"\n", "blob.bin": "aa"},
		"in an included file": {"main.s": incbinProgram + ".include \"lib.inc\"\n", "lib.inc": ".incbin \"blob.bin\"\n", "blob.bin": "aa"},
	} {
		t.Run(name, func(t *testing.T) {
			root, restart := replayFolder(t, fakeRRRun, files)
			blob := filepath.Join(root, "blob.bin")
			assert.False(t, restart(), "recorded an unchanged program again")

			require.NoError(t, os.WriteFile(blob, []byte("bbbb"), 0o600))
			assert.True(t, restart(), "kept the recording of a resized file")
			assert.False(t, restart(), "recorded an unchanged program again")

			require.NoError(t, os.WriteFile(blob, []byte("cccc"), 0o600))
			require.NoError(t, os.Chtimes(blob, later, later))
			assert.True(t, restart(), "kept the recording of a rewritten file")
		})
	}
}

func TestRestartNoticesAnIncbinRewriteThatKeepsSizeAndTime(t *testing.T) {
	root, restart := replayFolder(t, fakeRRRun,
		map[string]string{"main.s": incbinProgram + ".incbin \"blob.bin\"\n", "blob.bin": "aa"})
	blob := filepath.Join(root, "blob.bin")
	st, err := os.Stat(blob)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(blob, []byte("bb"), 0o600))
	require.NoError(t, os.Chtimes(blob, st.ModTime(), st.ModTime()))
	assert.True(t, restart(), "kept the recording of other contents")
	assert.False(t, restart(), "recorded an unchanged program again")
}

func TestRestartNoticesAnIncbinFileChangedWhileRecording(t *testing.T) {
	blob := filepath.Join(t.TempDir(), "blob.bin")
	require.NoError(t, os.WriteFile(blob, []byte("a"), 0o600))
	// The program that rr runs grows the file, which the source names by its
	// absolute path.
	_, restart := replayFolder(t, "printf x >>'"+blob+"'\n"+fakeRRRun,
		map[string]string{"main.s": incbinProgram + ".incbin \"" + blob + "\"\n"})
	assert.True(t, restart())
}

func TestRestartRecordsAgainWhenAnIncbinNameIsUnknown(t *testing.T) {
	_, restart := replayFolder(t, fakeRRRun, map[string]string{
		"main.s":   incbinProgram + ".macro take f\n.incbin \"\\f\"\n.endm\ntake blob.bin\n",
		"blob.bin": "a",
	})
	assert.True(t, restart())
}
