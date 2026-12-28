package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func writeSources(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
	}
}

func scanPlan(includePaths ...string) buildPlan {
	return buildPlan{
		DocID: "main.s", Assembler: toolchain.KindGAS,
		Req: toolchain.BuildRequest{IncludePaths: includePaths},
	}
}

func sourceFiles(sources []annotatedSource) []string {
	var out []string
	for _, s := range sources {
		out = append(out, s.file)
	}
	return out
}

func TestIncludedSourcesFollowsAbsolutePaths(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	abs := filepath.Join(outside, "abs.inc")
	lib := filepath.Join(outside, "lib")
	writeSources(t, outside, map[string]string{
		"abs.inc": "# LOG a\n.include \"nested.inc\"\n", "lib/nested.inc": "# LOG b\n",
	})
	writeSources(t, root, map[string]string{"in.inc": "# LOG c\n"})
	// The same file under a second name is read once.
	src := fmt.Sprintf(".include %q\n.include \"in.inc\"\n.include %q\n", abs, filepath.Join(root, "in.inc"))

	got, skipped := includedSources(scanPlan(lib), src, root)

	assert.Equal(t, []string{abs, filepath.Join(lib, "nested.inc"), filepath.Join(root, "in.inc")}, sourceFiles(got))
	assert.Empty(t, skipped)
}

// Nothing is said about what the build itself does not read from disk: the
// bundled io64 files and a missing file of a conditional block.
func TestIncludedSourcesQuietForBundledAndMissing(t *testing.T) {
	root, extra := t.TempDir(), t.TempDir()
	writeSources(t, extra, map[string]string{"io64.s": "# LOG shadowed\n"})
	plan := scanPlan()
	plan.Req.ExtraAsm = []string{"-I", extra}
	src := ".include \"io64.s\"\n.if 0\n.include \"/no/such.inc\"\n.include \"none.inc\"\n.endif\n"

	got, skipped := includedSources(plan, src, root)

	assert.Empty(t, got)
	assert.Empty(t, skipped)

	writeSources(t, root, map[string]string{"io64.s": "# LOG own\n"})
	got, _ = includedSources(plan, src, root)
	assert.Equal(t, []string{filepath.Join(root, "io64.s")}, sourceFiles(got))
}

func TestIncludedSourcesNamesWhatItSkips(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("\n", maxListingBytes+1)
	writeSources(t, root, map[string]string{"big.inc": big, "macro.inc": ".include \"\\name\"\n"})
	src := ".include \"big.inc\"\n.include \"macro.inc\"\n.incbin \"\\blob\"\n"

	_, skipped := includedSources(scanPlan(), src, root)

	assert.Equal(t, []string{
		"[annotation] big.inc: not scanned: past 16 MiB of included text",
		`[annotation] macro.inc:1: included file not scanned, its name cannot be read: .include "\name"`,
	}, skipped)
}

func TestIncludedSourcesCapsSkippedLines(t *testing.T) {
	src := strings.Repeat(".include \"\\name\"\n", maxMoveNotes+3)

	_, skipped := includedSources(scanPlan(), src, t.TempDir())

	require.Len(t, skipped, maxMoveNotes+1)
	assert.Equal(t, "[annotation] 3 more includes were not scanned", skipped[maxMoveNotes])
}
