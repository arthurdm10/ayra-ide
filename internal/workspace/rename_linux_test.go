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
	for name, rename := range map[string]func(oldPath, newPath string) error{
		"system call": renameNoReplace, "hard link": renameByLink,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testRenameKeepsTarget(t, rename)
		})
	}
}

func testRenameKeepsTarget(t *testing.T, rename func(oldPath, newPath string) error) {
	t.Helper()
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
		require.ErrorIs(t, rename(src, dst), os.ErrExist)
		assert.FileExists(t, src)
		if !isDir {
			data, err := os.ReadFile(dst)
			require.NoError(t, err)
			assert.Equal(t, "b", string(data))
		}
		require.NoError(t, os.Remove(dst))
	}

	dst := filepath.Join(dir, "free")
	require.NoError(t, rename(src, dst))
	assert.NoFileExists(t, src)
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "a", string(data))
	require.NoError(t, os.Mkdir(src, 0o755))
	require.NoError(t, rename(src, filepath.Join(dir, "folder")))
	assert.DirExists(t, filepath.Join(dir, "folder"))
	require.ErrorIs(t, rename(src, filepath.Join(dir, "none")), os.ErrNotExist)
}

// Another program creating the target while a file is renamed must either make
// that fail or find the name already taken; it must never lose its file.
func TestRenameRacingCreator(t *testing.T) {
	t.Parallel()
	for name, rename := range map[string]func(m *Manager) error{
		"entry": func(m *Manager) error { _, err := m.RenameEntry("a.s", "b.s"); return err },
		"file":  func(m *Manager) error { _, err := m.RenameFile("a.s", "b.s", false); return err },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testRenameRacingCreator(t, rename)
		})
	}
}

func testRenameRacingCreator(t *testing.T, rename func(m *Manager) error) {
	t.Helper()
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
		renameErr := rename(m)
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
