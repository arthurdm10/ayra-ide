package toolchain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestDiffOutput(t *testing.T) {
	cases := []struct{ want, got, diff string }{
		{"7\n", "7\n", ""},
		{"", "", ""},
		{"7\n", "7", "stdout: missing final newline"},
		{"7", "7\n", "stdout: unexpected final newline"},
		{"1\n2\n", "1\n3\n", `stdout line 2: expected "2", got "3"`},
		{"1\n2\n", "1\n", `stdout line 2: expected "2", got end of output`},
		{"1\n", "1\n2\n", `stdout line 2: expected end of output, got "2"`},
		{"1\n\n", "1\n", `stdout line 2: expected "", got end of output`},
		{"a\nb", "a\nb\nc", `stdout line 2: expected "b", got "b\n"`},
		{"a\nb\nc", "a\nb", `stdout line 2: expected "b\n", got "b"`},
	}
	for _, c := range cases {
		got := toolchain.DiffOutput([]byte(c.want), []byte(c.got))
		assert.Equal(t, c.diff, got, "DiffOutput(%q, %q)", c.want, c.got)
	}
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	return dir
}

func TestLoadTestcases(t *testing.T) {
	dir := writeFiles(t, map[string]string{"b.out": "B", "a.out": "A", "a.in": "in", "a.exit": "3\n", "notes.txt": "x"})
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub.out"), 0o755))
	cases, err := toolchain.LoadTestcases(os.DirFS(dir), ".")
	require.NoError(t, err)
	require.Len(t, cases, 2)
	a, b := cases[0], cases[1]
	assert.Equal(t, "a", a.Name)
	assert.Equal(t, "in", string(a.Stdin))
	assert.Equal(t, "A", string(a.WantStdout))
	assert.Equal(t, 3, a.WantExit)
	assert.Equal(t, "b", b.Name)
	assert.Empty(t, b.Stdin)
	assert.Equal(t, 0, b.WantExit)
}

func TestLoadTestcasesBadExit(t *testing.T) {
	for _, bad := range []string{"x", "256", "-1"} {
		_, err := toolchain.LoadTestcases(os.DirFS(writeFiles(t, map[string]string{"a.out": "", "a.exit": bad})), ".")
		if assert.Error(t, err, "%q", bad) {
			assert.Contains(t, err.Error(), "a.exit: exit code must be 0-255", "%q", bad)
		}
	}
}

func TestLoadTestcasesEmptyDir(t *testing.T) {
	cases, err := toolchain.LoadTestcases(os.DirFS(t.TempDir()), ".")
	require.NoError(t, err)
	require.Empty(t, cases)
	_, err = toolchain.LoadTestcases(os.DirFS(t.TempDir()), "nope")
	require.Error(t, err, "missing directory: want error")
}

func TestDiffOutputCutsLongLines(t *testing.T) {
	zeros := strings.Repeat("\x00", 1_000_000)
	for name, c := range map[string]struct{ want, got, show string }{
		"start":   {"42", zeros, `expected "42", got "\x00`},
		"middle":  {zeros + "a" + zeros, zeros + "b" + zeros, `b\x00`},
		"end":     {zeros + "a", zeros, `a"`},
		"newline": {zeros + "\n", zeros + "\nx", `got "x"`},
	} {
		d := toolchain.DiffOutput([]byte(c.want), []byte(c.got))
		assert.LessOrEqual(t, len(d), 2000, "%s", name)
		assert.Contains(t, d, c.show, "%s", name)
	}
}

func TestLoadTestcasesTooLarge(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.out": "", "b.out": ""})
	// Sparse files: each fits, but not both.
	for _, name := range []string{"a.out", "b.out"} {
		require.NoError(t, os.Truncate(filepath.Join(dir, name), 40<<20))
	}
	_, err := toolchain.LoadTestcases(os.DirFS(dir), ".")
	require.ErrorContains(t, err, "b.out: the test files are larger than 64 MiB together")
}
