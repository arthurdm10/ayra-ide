package workspace

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFolderStateRoundTrip(t *testing.T) {
	session := filepath.Join(t.TempDir(), "ayra-ide", "session.json")
	root := t.TempDir()
	path := FolderStatePath(session, root)
	assert.Equal(t, filepath.Dir(session), filepath.Dir(filepath.Dir(path)), "beside session.json")
	assert.Equal(t, path, FolderStatePath(session, root+"/x/.."), "the path is cleaned")
	assert.NotEqual(t, path, FolderStatePath(session, root+"2"))

	got, err := LoadFolderState(path, root)
	require.NoError(t, err, "a missing file")
	assert.Equal(t, FolderState{}, got)

	want := FolderState{Folder: root, Breakpoints: map[string][]SavedBreakpoint{
		"main.s": {
			{Line: 3, Text: "\tmov rax, 1 # é"},
			{Line: 9, Text: "", Disabled: true, Condition: "$rcx == 2", IgnoreCount: 4, LogMessage: "rcx={$rcx}"},
		},
		"src/lib.inc": {{Line: 1, Text: "f:"}},
	}}
	require.NoError(t, SaveFolderState(path, want))
	got, err = LoadFolderState(path, root)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	require.NoError(t, SaveFolderState(path, FolderState{Folder: root}))
	emptied, err := LoadFolderState(path, root)
	require.NoError(t, err)
	assert.Equal(t, FolderState{Folder: root}, emptied, "the file stays, with nothing in it")

	never := FolderStatePath(session, filepath.Join(root, "never"))
	require.NoError(t, SaveFolderState(never, FolderState{Folder: root}))
	assert.NoFileExists(t, never, "a folder that had nothing to keep gets no file")
}

func TestFolderStateKeepsValuesAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	want := FolderState{Folder: "/p", Values: []SavedValue{
		{Expr: "rsi", Type: "hex"}, {Expr: "[msg]", Type: "string"}, {Expr: "arr", Type: "array", Count: 4, Size: 8},
	}}
	require.NoError(t, SaveFolderState(path, want))
	got, err := LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.Equal(t, want, got)

	want.Breakpoints = map[string][]SavedBreakpoint{"a.s": {{Line: 2, Text: "nop"}}}
	require.NoError(t, SaveFolderState(path, want))
	got, err = LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.Equal(t, want, got)

	require.NoError(t, SaveFolderState(path, FolderState{Folder: "/p"}))
	got, err = LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.Empty(t, got.Values)
}

func TestFolderStateInvalidUTF8(t *testing.T) {
	root := "/tmp/caf\xe9\xe9"
	path := FolderStatePath(filepath.Join(t.TempDir(), "session.json"), root)
	require.NoError(t, SaveFolderState(path, FolderState{Folder: root, Breakpoints: map[string][]SavedBreakpoint{
		"main.s": {{Line: 1, Text: "nop # \xe9"}},
	}}))
	got, err := LoadFolderState(path, root)
	require.NoError(t, err)
	assert.Len(t, got.Breakpoints["main.s"], 1)
}

func TestFolderStateKeepsPathsThatAreNotUTF8(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	want := FolderState{Folder: "/p", Breakpoints: map[string][]SavedBreakpoint{
		"src/50%/caf\xe9.s":   {{Line: 1, Text: "nop"}},
		"src/50%/caf\xe8.s":   {{Line: 2, Text: "nop"}},
		"src/50%/caf\uFFFD.s": {{Line: 3, Text: "nop"}},
		"caf%E9.s":            {{Line: 4, Text: "nop"}},
	}}
	require.NoError(t, SaveFolderState(path, want))
	got, err := LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestLoadFolderStateLeavesOtherAbsolutePaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	body := `{"folder": "/p", "breakpoints": {"/etc/a.s": [], "/%zz": [], "/a%2Fb.s": []}}`
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	got, err := LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"/etc/a.s", "/%zz", "/a%2Fb.s"}, slices.Collect(maps.Keys(got.Breakpoints)))
}

func TestLoadFolderStateRefusesBadFiles(t *testing.T) {
	const root = "/work/project"
	many := strings.Repeat(`{"line":1,"text":"nop"},`, maxSavedBreakpoints) + `{"line":1,"text":"nop"}`
	for name, body := range map[string]string{
		"malformed":    `{"folder": "/work/project", "breakpoints": `,
		"wrong type":   `{"folder": "/work/project", "breakpoints": {"main.s": [{"line": "x"}]}}`,
		"empty":        ``,
		"other folder": `{"folder": "/work/other", "breakpoints": {"main.s": [{"line": 1, "text": "nop"}]}}`,
		"too large":    `{"folder": "/work/project"}` + strings.Repeat(" ", maxFolderStateBytes),
		"too many":     `{"folder": "/work/project", "breakpoints": {"main.s": [` + many + `]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			got, err := LoadFolderState(path, root)
			require.Error(t, err)
			assert.Equal(t, FolderState{}, got)
		})
	}

	_, err := LoadFolderState(t.TempDir(), root)
	require.Error(t, err, "a directory")
}

func TestLoadFolderStateIgnoresUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"folder": "/p", "watches": [{"expr": "rsi"}], "breakpoints": {"a.s": [{"line": 2, "text": "nop", "color": "red"}]}}`), 0o600))
	got, err := LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.Equal(t, []SavedBreakpoint{{Line: 2, Text: "nop"}}, got.Breakpoints["a.s"])
}

func TestSaveFolderStateStaysLoadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	lines := make([]SavedBreakpoint, maxSavedBreakpoints)
	for i := range lines {
		lines[i].Line = i + 1
	}
	err := SaveFolderState(path, FolderState{Folder: "/p", Breakpoints: map[string][]SavedBreakpoint{"a.s": lines, "b.s": lines[:5], "c.s": lines[:5]}})
	require.Error(t, err, "it says that not every breakpoint was saved")
	got, err := LoadFolderState(path, "/p")
	require.NoError(t, err)
	assert.Equal(t, map[string][]SavedBreakpoint{"a.s": lines}, got.Breakpoints)

	huge := []SavedBreakpoint{{Line: 1, Text: strings.Repeat("x", maxFolderStateBytes)}}
	err = SaveFolderState(path, FolderState{Folder: "/p", Breakpoints: map[string][]SavedBreakpoint{"a.s": huge}})
	require.ErrorIs(t, err, ErrFileTooLarge)
	again, err := LoadFolderState(path, "/p")
	require.NoError(t, err, "the last good file stays")
	assert.Equal(t, got, again)
}

func TestSaveFolderStateRemovesOldestFiles(t *testing.T) {
	session := filepath.Join(t.TempDir(), "session.json")
	dir := filepath.Dir(FolderStatePath(session, "/"))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	foreign := filepath.Join(dir, "notes.json")
	require.NoError(t, os.WriteFile(foreign, nil, 0o600))
	now := time.Now()
	require.NoError(t, os.Chtimes(foreign, now.Add(-time.Hour*9999), now.Add(-time.Hour*9999)))

	var paths []string
	for i := range maxFolderStates + 2 {
		folder := fmt.Sprintf("/p%d", i)
		path := FolderStatePath(session, folder)
		require.NoError(t, SaveFolderState(path, FolderState{Folder: folder, Breakpoints: map[string][]SavedBreakpoint{"a.s": {{Line: 1}}}}))
		if i <= maxFolderStates {
			old := now.Add(time.Duration(i-1000) * time.Minute)
			require.NoError(t, os.Chtimes(path, old, old))
		}
		paths = append(paths, path)
	}
	assert.NoFileExists(t, paths[0])
	assert.NoFileExists(t, paths[1])
	assert.FileExists(t, paths[2])
	assert.FileExists(t, paths[len(paths)-1])
	assert.FileExists(t, foreign, "not one of these files")
}

func TestReadSourceStaysInside(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.s")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.s"), []byte("nop\n"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "link.s")))

	text, err := ReadSource(root, "a.s")
	require.NoError(t, err)
	assert.Equal(t, "nop\n", text)
	for _, rel := range []string{"", ".", "../secret.s", outside, "link.s", "missing.s", "./a.s", "x/../a.s"} {
		_, err := ReadSource(root, rel)
		require.Error(t, err, "%q", rel)
	}
}
