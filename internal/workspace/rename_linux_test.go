package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenameNoReplaceKeepsTarget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "a.s")
	require.NoError(t, os.WriteFile(src, []byte("a"), 0o644))

	for _, isDir := range []bool{false, true} {
		dst := filepath.Join(dir, "taken")
		if isDir {
			require.NoError(t, os.Mkdir(dst, 0o755))
		} else {
			require.NoError(t, os.WriteFile(dst, []byte("b"), 0o644))
		}
		require.ErrorIs(t, renameNoReplace(src, dst), os.ErrExist)
		assert.FileExists(t, src)
		if !isDir {
			data, err := os.ReadFile(dst)
			require.NoError(t, err)
			assert.Equal(t, "b", string(data))
		}
		require.NoError(t, os.Remove(dst))
	}
}

// Another program creating the target while RenameEntry runs must either make it
// fail or find the name already taken; it must never lose its file.
func TestRenameEntryRacingCreator(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	m := NewManager()
	_, err := m.OpenFolder(root)
	require.NoError(t, err)
	src, dst := filepath.Join(root, "a.s"), filepath.Join(root, "b.s")

	for range 5000 {
		require.NoError(t, os.WriteFile(src, nil, 0o644))
		created := make(chan error)
		go func() {
			f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err == nil {
				_, err = f.WriteString("theirs")
				_ = f.Close()
			}
			created <- err
		}()
		_, renameErr := m.RenameEntry("a.s", "b.s")
		createErr := <-created
		if createErr == nil {
			require.ErrorIs(t, renameErr, ErrExists)
			data, err := os.ReadFile(dst)
			require.NoError(t, err)
			require.Equal(t, "theirs", string(data))
		} else {
			require.ErrorIs(t, createErr, os.ErrExist)
			require.NoError(t, renameErr)
		}
		require.NoError(t, os.Remove(dst))
	}
}

func TestRenameEntryCaseOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.s"), []byte("ret\n"), 0o644))
	m := NewManager()
	_, err := m.OpenFolder(root)
	require.NoError(t, err)

	rel, err := m.RenameEntry("main.s", "Main.s")
	require.NoError(t, err)
	assert.Equal(t, "Main.s", rel)
	assert.FileExists(t, filepath.Join(root, "Main.s"))
	assert.NoFileExists(t, filepath.Join(root, "main.s"))
}
