package workspace_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// openTree writes files (path -> content) into a new folder and opens it.
func openTree(t *testing.T, files map[string]string) (*workspace.Manager, string) {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	scan, _, err := workspace.ScanFolder(root)
	require.NoError(t, err)
	m := workspace.NewManager()
	m.ApplyFolderScan(scan)
	return m, root
}

func listing(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		out = append(out, p)
		return err
	}))
	return out
}

func requireContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(got))
}

func TestCreateEntry(t *testing.T) {
	t.Parallel()
	m, root := openTree(t, map[string]string{"src/main.s": "ret\n"})

	rel, err := m.CreateEntry("src", "a.s", false)
	require.NoError(t, err)
	assert.Equal(t, "src/a.s", rel)
	assert.Equal(t, "src/a.s", m.ActiveID())
	requireContent(t, filepath.Join(root, "src", "a.s"), "")

	rel, err = m.CreateEntry("", "lib", true)
	require.NoError(t, err)
	assert.Equal(t, "lib", rel)
	assert.DirExists(t, filepath.Join(root, "lib"))
	assert.Equal(t, "src/a.s", m.ActiveID(), "a folder opens no tab")
}

func TestEntryNameRefused(t *testing.T) {
	t.Parallel()
	m, root := openTree(t, map[string]string{"src/main.s": "ret\n"})
	before := listing(t, root)
	for _, name := range []string{"", " ", ".", "..", "a/b", "a\x00", "target"} {
		_, err := m.CreateEntry("", name, true)
		assert.Error(t, err, "create %q", name)
		_, _, err = m.RenameEntry("src", name)
		assert.Error(t, err, "rename to %q", name)
	}
	assert.Equal(t, before, listing(t, root))
}

func TestEntriesNeverReplace(t *testing.T) {
	t.Parallel()
	m, root := openTree(t, map[string]string{"a.s": "a", "b.s": "b", "dir/c.s": "c"})
	for _, name := range []string{"b.s", "dir"} {
		_, err := m.CreateEntry("", name, false)
		require.ErrorIs(t, err, workspace.ErrExists)
		_, err = m.CreateEntry("", name, true)
		require.ErrorIs(t, err, workspace.ErrExists)
		_, _, err = m.RenameEntry("a.s", name)
		require.ErrorIs(t, err, workspace.ErrExists)
	}
	requireContent(t, filepath.Join(root, "a.s"), "a")
	requireContent(t, filepath.Join(root, "b.s"), "b")
	requireContent(t, filepath.Join(root, "dir", "c.s"), "c")
}

func TestRenameFolderMovesTabs(t *testing.T) {
	t.Parallel()
	m, root := openTree(t, map[string]string{"src/main.s": "ret\n", "src2/x.s": "nop\n"})
	_, err := m.OpenFile("src2/x.s")
	require.NoError(t, err)
	_, err = m.OpenFile("src/main.s")
	require.NoError(t, err)
	require.True(t, m.UpdateContent("src/main.s", "edited\n"))

	rel, moved, err := m.RenameEntry("src", "lib")
	require.NoError(t, err)
	assert.Equal(t, "lib", rel)
	require.Len(t, moved, 1)
	assert.Equal(t, "src/main.s", moved[0].OldID)
	assert.Equal(t, "lib/main.s", moved[0].Doc.ID)

	doc, ok := m.Active()
	require.True(t, ok)
	assert.Equal(t, "lib/main.s", doc.ID)
	assert.Equal(t, "edited\n", doc.Content)
	assert.True(t, doc.Dirty)
	_, ok = m.DocumentByID("src2/x.s")
	assert.True(t, ok, "the sibling's tab stays")
	requireContent(t, filepath.Join(root, "lib", "main.s"), "ret\n")

	require.NoError(t, m.SaveDocument("lib/main.s"), "a rename is no disk conflict")
	requireContent(t, filepath.Join(root, "lib", "main.s"), "edited\n")
}

func TestRenameEntrySameName(t *testing.T) {
	t.Parallel()
	m, _ := openTree(t, map[string]string{"a.s": "a"})
	rel, moved, err := m.RenameEntry("a.s", "a.s")
	require.NoError(t, err)
	assert.Equal(t, "a.s", rel)
	assert.Empty(t, moved)
}

func TestMoveEntry(t *testing.T) {
	t.Parallel()
	m, root := openTree(t, map[string]string{"src/main.s": "ret\n", "lib/x.s": "x", "lib/taken.s": "1", "taken.s": "2"})
	_, err := m.OpenFile("src/main.s")
	require.NoError(t, err)
	require.True(t, m.UpdateContent("src/main.s", "edited\n"))

	rel, moved, err := m.MoveEntry("src/main.s", "lib")
	require.NoError(t, err)
	assert.Equal(t, "lib/main.s", rel)
	assert.Len(t, moved, 1)
	rel, _, err = m.MoveEntry("lib/main.s", "")
	require.NoError(t, err)
	assert.Equal(t, "main.s", rel)
	doc, ok := m.DocumentByID("main.s")
	require.True(t, ok)
	assert.True(t, doc.Dirty)
	assert.Equal(t, "edited\n", doc.Content)

	_, err = m.OpenFile("lib/x.s")
	require.NoError(t, err)
	rel, moved, err = m.MoveEntry("lib", "src")
	require.NoError(t, err)
	assert.Equal(t, "src/lib", rel)
	require.Len(t, moved, 1)
	assert.Equal(t, "src/lib/x.s", moved[0].Doc.ID)

	_, _, err = m.MoveEntry("src/lib/taken.s", "")
	require.ErrorIs(t, err, workspace.ErrExists)
	requireContent(t, filepath.Join(root, "taken.s"), "2")
	_, _, err = m.MoveEntry("main.s", "missing")
	require.Error(t, err)
	_, _, err = m.MoveEntry("main.s", "taken.s")
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(root, "main.s"))
}

func TestCanMove(t *testing.T) {
	t.Parallel()
	m, root := openTree(t, map[string]string{"src/a.s": "", "src/sub/b.s": "", "src2/c.s": "", "a.s": ""})
	before := listing(t, root)
	for _, tc := range []struct {
		rel, dir string
		want     bool
	}{
		{"src/a.s", "src", false},
		{"src", "src", false},
		{"src", "src/sub", false},
		{"a.s", "", false},
		{"src", "src2", true},
		{"src/a.s", "", true},
	} {
		assert.Equal(t, tc.want, workspace.CanMove(tc.rel, tc.dir), "%q into %q", tc.rel, tc.dir)
		if !tc.want {
			_, _, err := m.MoveEntry(tc.rel, tc.dir)
			assert.Error(t, err, "%q into %q", tc.rel, tc.dir)
		}
	}
	assert.Equal(t, before, listing(t, root))
}

func TestDuplicateFile(t *testing.T) {
	t.Parallel()
	_, root := openTree(t, map[string]string{"src/main.s": "ret\n"})
	require.NoError(t, os.Chmod(filepath.Join(root, "src", "main.s"), 0o750))
	for _, want := range []string{"src/main-copy.s", "src/main-copy-2.s"} {
		rel, err := workspace.DuplicateFile(root, "src/main.s")
		require.NoError(t, err)
		assert.Equal(t, want, rel)
		requireContent(t, filepath.Join(root, rel), "ret\n")
		st, err := os.Stat(filepath.Join(root, rel))
		require.NoError(t, err)
		assert.Equal(t, fs.FileMode(0o750), st.Mode().Perm())
	}
	_, err := workspace.DuplicateFile(root, "src")
	require.Error(t, err, "a folder")
}

func TestDeleteEntrySymlink(t *testing.T) {
	t.Parallel()
	_, root := openTree(t, map[string]string{"src/main.s": "ret\n"})
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink("src", link))
	require.NoError(t, workspace.DeleteEntry(root, "link"))
	_, err := os.Lstat(link)
	require.ErrorIs(t, err, os.ErrNotExist)
	requireContent(t, filepath.Join(root, "src", "main.s"), "ret\n")

	require.Error(t, workspace.DeleteEntry(root, ""))
	require.Error(t, workspace.DeleteEntry(root, "../x"))
	require.Error(t, workspace.DeleteEntry(root, "missing"))
	require.NoError(t, workspace.DeleteEntry(root, "src"))
	assert.NoDirExists(t, filepath.Join(root, "src"))
}

func TestTrashReportsStderr(t *testing.T) {
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "gio"), []byte("#!/bin/sh\necho nope \"$@\" >&2\nexit 1\n"), 0o755))
	t.Setenv("PATH", bin)
	require.ErrorContains(t, workspace.Trash(t.Context(), "/x/-a.s"), "nope trash -- /x/-a.s")
}

func TestRetargetProjectPaths(t *testing.T) {
	t.Parallel()
	const before = "{\n    \"custom\": {\"entry_file\": \"src/main.s\"},\n\t\"entry_file\" : \"src/main.s\",\n  \"tests_dir\": \"src/tests\", \"include_paths\": [\"inc\", \"./src\",\"src2\"]\n}"
	const after = "{\n    \"custom\": {\"entry_file\": \"src/main.s\"},\n\t\"entry_file\" : \"lib/src/main.s\",\n  \"tests_dir\": \"lib/src/tests\", \"include_paths\": [\"inc\", \"lib/src\",\"src2\"]\n}"
	keys := []string{"entry_file", "tests_dir", "include_paths"}

	_, root := openTree(t, map[string]string{workspace.ProjectFileName: before})
	path := filepath.Join(root, workspace.ProjectFileName)

	got, err := workspace.RetargetProjectPaths(root, "src", "lib/src", false)
	require.NoError(t, err)
	assert.Equal(t, keys, got)
	requireContent(t, path, before)

	got, err = workspace.RetargetProjectPaths(root, "other", "x", true)
	require.NoError(t, err)
	assert.Empty(t, got)
	requireContent(t, path, before)

	got, err = workspace.RetargetProjectPaths(root, "src", "lib/src", true)
	require.NoError(t, err)
	assert.Equal(t, keys, got)
	requireContent(t, path, after)

	require.NoError(t, os.WriteFile(path, []byte(`{"entry_file": "src/main.s"`), 0o644))
	_, err = workspace.RetargetProjectPaths(root, "src", "lib", true)
	require.Error(t, err)
	requireContent(t, path, `{"entry_file": "src/main.s"`)

	require.NoError(t, os.Remove(path))
	got, err = workspace.RetargetProjectPaths(root, "src", "lib", true)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.NoFileExists(t, path)
}
