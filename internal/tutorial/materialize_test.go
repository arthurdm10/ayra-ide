package tutorial

import (
	"os"
	"path/filepath"
	"testing"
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
					".asmide.json":    []byte(`{"assembler":"gas","entry_file":"main.s"}`),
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
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	if dir != Dir(base, l, "gas") {
		t.Fatalf("dir = %q, want %q", dir, Dir(base, l, "gas"))
	}
	for rel, want := range l.Variants[0].Files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("missing file %s: %v", rel, err)
		}
		if string(got) != string(want) {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "solution")); !os.IsNotExist(err) {
		t.Fatalf("solution directory should not be materialized")
	}

	// Edit main.s and call Materialize again: edit must survive.
	mainPath := filepath.Join(dir, "main.s")
	if err := os.WriteFile(mainPath, []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Materialize(base, l, "gas"); err != nil {
		t.Fatalf("second Materialize: %v", err)
	}
	got, err := os.ReadFile(mainPath)
	if err != nil || string(got) != "edited\n" {
		t.Fatalf("main.s = %q (%v), want edited", got, err)
	}

	// Unknown syntax creates nothing.
	if _, err := Materialize(base, l, "nasm"); err == nil {
		t.Fatal("expected error for unknown syntax")
	}
	if _, err := os.Stat(Dir(base, l, "nasm")); !os.IsNotExist(err) {
		t.Fatal("unknown syntax should not create directory")
	}
}

func TestMaterializeWriteFailureLeavesNoPartialDir(t *testing.T) {
	base := t.TempDir()
	l := sampleLesson()
	l.Variants[0].Files["../escape.s"] = []byte("bad")

	if _, err := Materialize(base, l, "gas"); err == nil {
		t.Fatal("expected error for escaping file path")
	}
	if _, err := os.Stat(Dir(base, l, "gas")); !os.IsNotExist(err) {
		t.Fatal("failed Materialize left target directory behind")
	}
}

func TestReset(t *testing.T) {
	base := t.TempDir()
	l := sampleLesson()

	dir, err := Materialize(base, l, "gas")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.s"), []byte("extra\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Reset restores starter and removes extra files.
	if _, err := Reset(base, l, "gas"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "main.s"))
	if err != nil || string(got) != "starter\n" {
		t.Fatalf("main.s after Reset = %q (%v), want starter", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "extra.s")); !os.IsNotExist(err) {
		t.Fatal("extra.s should have been removed by Reset")
	}

	// Failing Reset keeps old folder intact.
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte("keep-me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := sampleLesson()
	bad.Variants[0].Files["../escape.s"] = []byte("bad")
	if _, err := Reset(base, bad, "gas"); err == nil {
		t.Fatal("expected error from failing Reset")
	}
	got, err = os.ReadFile(filepath.Join(dir, "main.s"))
	if err != nil || string(got) != "keep-me\n" {
		t.Fatalf("old folder was not preserved after failed Reset: %q (%v)", got, err)
	}
}

func TestMatch(t *testing.T) {
	realBase := t.TempDir()
	linkBase := filepath.Join(t.TempDir(), "lessons-link")
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Fatal(err)
	}
	l := sampleLesson()
	dir, err := Materialize(realBase, l, "gas")
	if err != nil {
		t.Fatal(err)
	}

	got, syn, ok := Match(linkBase, dir, []Lesson{l})
	if !ok || got.ID != l.ID || syn != "gas" {
		t.Fatalf("Match via symlink = %q, %q, %v; want %q, gas, true", got.ID, syn, ok, l.ID)
	}
	for _, reject := range []string{
		realBase,
		filepath.Dir(dir),
		filepath.Join(dir, "tests"),
		t.TempDir(),
	} {
		if _, _, ok := Match(linkBase, reject, []Lesson{l}); ok {
			t.Errorf("Match unexpectedly accepted %q", reject)
		}
	}
}
