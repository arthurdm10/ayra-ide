//go:build linux

package app

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// stampRun describes a run of a main.s in root that takes in target.
func stampRun(ctx context.Context, root, target string) recordedRun {
	plan := buildPlan{DocID: "main.s", Assembler: toolchain.KindGAS,
		Req: toolchain.BuildRequest{Source: ".data\n.incbin \"" + target + "\"\n"}}
	return newRecordedRun(ctx, nil, plan, "", root)
}

func writeSparse(t *testing.T, path string, size int64) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	require.NoError(t, os.Truncate(path, size))
}

func TestRecordedRunIsUnsureOfAnIncbinItCannotCompare(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, path string){
		"missing":   func(*testing.T, string) {},
		"directory": func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path, 0o700)) },
		"FIFO":      func(t *testing.T, path string) { require.NoError(t, syscall.Mkfifo(path, 0o600)) },
		"device":    func(t *testing.T, path string) { require.NoError(t, os.Symlink("/dev/zero", path)) },
		"too large": func(t *testing.T, path string) { writeSparse(t, path, maxIncbinBytes+1) },
		"unreadable": func(t *testing.T, path string) {
			if os.Geteuid() == 0 {
				t.Skip("root reads every file")
			}
			require.NoError(t, os.WriteFile(path, []byte("a"), 0o000))
		},
		"no size reported": func(t *testing.T, path string) { require.NoError(t, os.Symlink("/proc/self/pagemap", path)) },
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			prepare(t, filepath.Join(root, "blob.bin"))
			assert.True(t, stampRun(t.Context(), root, "blob.bin").unsure)
		})
	}
}

// The first folder the build looks in holds a file that cannot be compared, a
// later one a file that can.
func TestRecordedRunIsUnsureWhenOnlyALaterIncbinCandidateCanBeCompared(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "src"), 0o700))
	writeSparse(t, filepath.Join(root, "src", "blob.bin"), maxIncbinBytes+1)
	require.NoError(t, os.WriteFile(filepath.Join(root, "blob.bin"), []byte("a"), 0o600))
	plan := buildPlan{DocID: "src/main.s", Assembler: toolchain.KindGAS,
		Req: toolchain.BuildRequest{Source: ".incbin \"blob.bin\"\n"}}
	assert.True(t, newRecordedRun(t.Context(), nil, plan, "", root).unsure)
}

func TestRecordedRunBoundsTheIncbinBytesOfAllFiles(t *testing.T) {
	root := t.TempDir()
	writeSparse(t, filepath.Join(root, "a.bin"), maxIncbinBytes/2+1)
	writeSparse(t, filepath.Join(root, "b.bin"), maxIncbinBytes/2+1)
	plan := buildPlan{DocID: "main.s", Assembler: toolchain.KindGAS,
		Req: toolchain.BuildRequest{Source: ".incbin \"a.bin\"\n.incbin \"a.bin\"\n"}}
	assert.False(t, newRecordedRun(t.Context(), nil, plan, "", root).unsure, "counted one file twice")
	plan.Req.Source += ".incbin \"b.bin\"\n"
	assert.True(t, newRecordedRun(t.Context(), nil, plan, "", root).unsure)
}

func TestRecordedRunStopsReadingWhenCancelled(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "blob.bin"), []byte("a"), 0o600))
	require.False(t, stampRun(t.Context(), root, "blob.bin").unsure)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.True(t, stampRun(ctx, root, "blob.bin").unsure)
}

func TestRecordedRunFollowsAnIncbinSymlink(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.bin"), []byte("a"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.bin"), []byte("b"), 0o600))
	link := filepath.Join(root, "blob.bin")
	require.NoError(t, os.Symlink("a.bin", link))
	before := stampRun(t.Context(), root, "blob.bin")
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink("b.bin", link))
	assert.NotEqual(t, before.incbins, stampRun(t.Context(), root, "blob.bin").incbins)
}
