package tutorial

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sampleLesson() Lesson {
	return Lesson{
		PackID: "first-steps",
		Dir:    "01-first-program",
		ID:     "first-program",
		Variants: []Variant{
			{
				Syntax:    "gas",
				EntryFile: "main.s",
				Files: map[string][]byte{
					"main.s":          []byte("starter\n"),
					".ayra.json":      []byte(`{"assembler":"gas","entry_file":"main.s"}`),
					"tests/exit.out":  []byte(""),
					"tests/exit.exit": []byte("42\n"),
				},
				Solution: map[string][]byte{
					"main.s": []byte("solution\n"),
				},
			},
		},
	}
}

func TestMaterializeAndPreserveEdits(t *testing.T) {
	base := t.TempDir()
	l := sampleLesson()

	dir, err := Materialize(base, l, "gas")
	require.NoError(t, err, "Materialize")
	require.Equal(t, Dir(base, l, "gas"), dir)
	for rel, want := range l.Variants[0].Files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		require.NoError(t, err, "missing file %s", rel)
		assert.Equal(t, string(want), string(got), "%s = %q, want %q", rel, got, want)
	}
	_, err = os.Stat(filepath.Join(dir, "solution"))
	require.True(t, os.IsNotExist(err), "solution directory should not be materialized")

	// Edit main.s and call Materialize again: edit must survive.
	mainPath := filepath.Join(dir, "main.s")
	require.NoError(t, os.WriteFile(mainPath, []byte("edited\n"), 0o600))
	_, err = Materialize(base, l, "gas")
	require.NoError(t, err, "second Materialize")
	got, err := os.ReadFile(mainPath)
	require.NoError(t, err, "main.s = %q", got)
	require.Equal(t, "edited\n", string(got), "main.s = %q", got)

	// Unknown syntax creates nothing.
	_, err = Materialize(base, l, "nasm")
	require.Error(t, err, "expected error for unknown syntax")
	_, err = os.Stat(Dir(base, l, "nasm"))
	require.True(t, os.IsNotExist(err), "unknown syntax should not create directory")
}

func TestMaterializeWriteFailureLeavesNoPartialDir(t *testing.T) {
	base := t.TempDir()
	l := sampleLesson()
	l.Variants[0].Files["../escape.s"] = []byte("bad")

	_, err := Materialize(base, l, "gas")
	require.Error(t, err, "expected error for escaping file path")
	_, err = os.Stat(Dir(base, l, "gas"))
	require.True(t, os.IsNotExist(err), "failed Materialize left target directory behind")
}

func TestReset(t *testing.T) {
	base := t.TempDir()
	l := sampleLesson()

	dir, err := Materialize(base, l, "gas")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("edited\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "extra.s"), []byte("extra\n"), 0o600))

	// Reset restores starter and removes extra files.
	_, err = Reset(base, l, "gas")
	require.NoError(t, err, "Reset")
	got, err := os.ReadFile(filepath.Join(dir, "main.s"))
	require.NoError(t, err, "main.s after Reset = %q", got)
	require.Equal(t, "starter\n", string(got), "main.s after Reset = %q", got)
	_, err = os.Stat(filepath.Join(dir, "extra.s"))
	require.True(t, os.IsNotExist(err), "extra.s should have been removed by Reset")

	// Failing Reset keeps old folder intact.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("keep-me\n"), 0o600))
	bad := sampleLesson()
	bad.Variants[0].Files["../escape.s"] = []byte("bad")
	_, err = Reset(base, bad, "gas")
	require.Error(t, err, "expected error from failing Reset")
	got, err = os.ReadFile(filepath.Join(dir, "main.s"))
	require.NoError(t, err, "old folder was not preserved after failed Reset: %q", got)
	require.Equal(t, "keep-me\n", string(got), "old folder was not preserved after failed Reset: %q", got)
}

func TestMatch(t *testing.T) {
	realBase := t.TempDir()
	linkBase := filepath.Join(t.TempDir(), "lessons-link")
	require.NoError(t, os.Symlink(realBase, linkBase))
	l := sampleLesson()
	dir, err := Materialize(realBase, l, "gas")
	require.NoError(t, err)

	got, syn, ok := Match(linkBase, dir, []Lesson{l})
	require.True(t, ok, "Match via symlink = %q, %q, %v; want %q, gas, true", got.ID, syn, ok, l.ID)
	require.Equal(t, l.ID, got.ID, "Match via symlink = %q, %q, %v; want %q, gas, true", got.ID, syn, ok, l.ID)
	require.Equal(t, "gas", syn, "Match via symlink = %q, %q, %v; want %q, gas, true", got.ID, syn, ok, l.ID)
	for _, reject := range []string{
		realBase,
		filepath.Dir(dir),
		filepath.Join(dir, "tests"),
		t.TempDir(),
	} {
		_, _, ok := Match(linkBase, reject, []Lesson{l})
		assert.False(t, ok, "Match unexpectedly accepted %q", reject)
	}
}
