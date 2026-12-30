package app

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLoadProjectTestsHostile gives a project test files that lead out of it or
// never end.
func TestLoadProjectTestsHostile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outside, []byte("secret"), 0o600))
	for name, tc := range map[string]struct {
		make func(path string) error
		err  string
	}{
		"symlink out of the project": {func(p string) error { return os.Symlink(outside, p) }, "escapes"},
		"symlink to a device":        {func(p string) error { return os.Symlink("/dev/zero", p) }, "escapes"},
		"fifo":                       {func(p string) error { return syscall.Mkfifo(p, 0o600) }, "not a regular file"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(root, "tests"), 0o755))
			require.NoError(t, tc.make(filepath.Join(root, "tests", "a.out")))
			cases, err := loadProjectTests(root, "tests")
			require.ErrorContains(t, err, tc.err)
			assert.Empty(t, cases)
		})
	}
}

// TestLoadProjectTestsSymlinkInside keeps fixtures shared within a project.
func TestLoadProjectTestsSymlinkInside(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "tests"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "shared.txt"), []byte("7\n"), 0o600))
	require.NoError(t, os.Symlink("../shared.txt", filepath.Join(root, "tests", "a.out")))
	cases, err := loadProjectTests(root, "tests")
	require.NoError(t, err)
	require.Len(t, cases, 1)
	assert.Equal(t, "7\n", string(cases[0].WantStdout))
	cases, err = loadProjectTests(root, "missing")
	require.NoError(t, err)
	assert.Empty(t, cases)
}
