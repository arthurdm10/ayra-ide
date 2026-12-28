package tutorial

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
	"testing/fstest"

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

const mysteryDir = "builtin/level-7-find-the-bug/05-compiled-mystery"

// A program that comes with a lesson has to reach the learner byte for byte and
// executable, whichever syntax they chose and after Reset Lesson too.
func TestMaterializeKeepsBinaries(t *testing.T) {
	mystery, err := builtinFS.ReadFile(path.Join(mysteryDir, "gas/mystery"))
	require.NoError(t, err)
	onDisk, err := os.ReadFile(filepath.FromSlash(path.Join(mysteryDir, "gas/mystery")))
	require.NoError(t, err)
	require.Equal(t, onDisk, mystery, "embedding changed the file")

	programs := map[string][]byte{
		"mystery": mystery,
		// Bytes that would change if the file were treated as lesson text.
		"textual": []byte("\x7fELF main.s {{gas:a}}{{nasm:b}}\r\n\x00\xff\xfe"),
	}
	fsys := nasmPackFS()
	for name, data := range programs {
		fsys["builtin/demo/01-hello/gas/"+name] = &fstest.MapFile{Data: data}
	}
	_, lessons, err := load(fsys)
	require.NoError(t, err)
	require.Len(t, lessons, 1)

	for _, syntax := range []string{"gas", "nasm"} {
		t.Run(syntax, func(t *testing.T) {
			base := t.TempDir()
			check := func(dir string) {
				t.Helper()
				for name, want := range programs {
					file := filepath.Join(dir, name)
					got, err := os.ReadFile(file)
					require.NoError(t, err)
					assert.Equal(t, want, got, name)
					info, err := os.Stat(file)
					require.NoError(t, err)
					assert.Equal(t, fs.FileMode(0o755), info.Mode().Perm(), name)
				}
				info, err := os.Stat(filepath.Join(dir, "tests", "ok.out"))
				require.NoError(t, err)
				assert.Equal(t, fs.FileMode(0o644), info.Mode().Perm(), "only programs are executable")
			}
			dir, err := Materialize(base, lessons[0], syntax)
			require.NoError(t, err)
			check(dir)

			require.NoError(t, os.WriteFile(filepath.Join(dir, "mystery"), []byte("damaged"), 0o644))
			dir, err = Reset(base, lessons[0], syntax)
			require.NoError(t, err)
			check(dir)
		})
	}
}

// The hash is in the build script, so that a rebuilt program and the record of
// how it was built change together.
func TestMysteryMatchesBuildRecord(t *testing.T) {
	mystery, err := builtinFS.ReadFile(path.Join(mysteryDir, "gas/mystery"))
	require.NoError(t, err)
	script, err := builtinFS.ReadFile(path.Join(mysteryDir, "source/build.sh"))
	require.NoError(t, err)
	sum := sha256.Sum256(mystery)
	assert.Contains(t, string(script), hex.EncodeToString(sum[:]))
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

func TestLeftoversListsOnlyUnknownLessonFolders(t *testing.T) {
	base := t.TempDir()
	lessonsDir := filepath.Join(base, "lessons")
	kept := sampleLesson()
	_, err := Materialize(lessonsDir, kept, "gas")
	require.NoError(t, err)
	project := func(parts ...string) string {
		dir := filepath.Join(append([]string{lessonsDir}, parts...)...)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".ayra.json"), []byte("{}"), 0o600))
		return dir
	}
	want := []string{
		project("first-steps", "01-first-program", "nasm"), // the sample has no NASM variant
		project("first-steps", "99-removed", "gas"),
		project("gone-pack", "01-old", "nasm"),
	}

	// None of these is a lesson folder that Materialize wrote.
	project("first-steps", "99-removed", "my-notes")
	project("first-steps", "99-removed", ".lesson-123")
	project("mine", "gas")
	require.NoError(t, os.MkdirAll(filepath.Join(lessonsDir, "gone-pack", "02-no-project", "gas"), 0o755))
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(outside, "01-x", "gas"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "01-x", "gas", ".ayra.json"), []byte("{}"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(lessonsDir, "linked-pack")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "01-x"), filepath.Join(lessonsDir, "gone-pack", "03-linked")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "01-x", "gas"), filepath.Join(lessonsDir, "first-steps", "99-removed", "nasm")))

	got, err := Leftovers(lessonsDir, []Lesson{kept})
	require.NoError(t, err)
	assert.ElementsMatch(t, want, got)

	got, err = Leftovers(lessonsDir, nil)
	require.NoError(t, err)
	assert.Empty(t, got, "without lessons nothing is known to be abandoned")

	got, err = Leftovers(filepath.Join(base, "absent"), []Lesson{kept})
	require.NoError(t, err)
	assert.Empty(t, got)
}
