package tutorial

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgressRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tutorials_progress.json")
	want := Progress{
		Version:  1,
		ReturnTo: "/home/user/proj",
		Lessons: map[string]LessonProgress{
			"first-steps/first-program/gas": {
				Step:   2,
				Passed: []string{"fix/builds"},
				Predictions: map[string]Prediction{
					"s/p1": {Answer: "5", Actual: "47", Right: false},
				},
				Completed: true,
			},
		},
	}
	if err := SaveProgress(path, want); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
	got, warn := LoadProgress(path)
	if warn != "" {
		t.Fatalf("unexpected warning: %q", warn)
	}
	if got.Version != 1 || got.ReturnTo != want.ReturnTo {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	lp := got.Lessons["first-steps/first-program/gas"]
	if lp.Step != 2 || !lp.Completed || len(lp.Passed) != 1 || lp.Passed[0] != "fix/builds" {
		t.Fatalf("unexpected lesson progress: %+v", lp)
	}
	if pr := lp.Predictions["s/p1"]; pr.Answer != "5" || pr.Actual != "47" || pr.Right {
		t.Fatalf("unexpected prediction: %+v", pr)
	}
}

func TestLoadProgressErrors(t *testing.T) {
	dir := t.TempDir()

	// Missing file -> empty progress, no warning.
	p, warn := LoadProgress(filepath.Join(dir, "missing.json"))
	if warn != "" || p.Version != 1 || len(p.Lessons) != 0 {
		t.Fatalf("missing: got %+v, warn=%q", p, warn)
	}

	// Corrupt JSON -> warning.
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, warn := LoadProgress(corrupt); warn == "" || len(p.Lessons) != 0 {
		t.Fatalf("corrupt: got %+v, warn=%q", p, warn)
	}

	// Oversized file (> 1 MiB) -> warning.
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, []byte(strings.Repeat(" ", (1<<20)+10)), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, warn := LoadProgress(big); warn == "" || len(p.Lessons) != 0 {
		t.Fatalf("big: got %+v, warn=%q", p, warn)
	}

	// Unknown version -> warning.
	badVer := filepath.Join(dir, "ver.json")
	if err := os.WriteFile(badVer, []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, warn := LoadProgress(badVer); warn == "" || len(p.Lessons) != 0 {
		t.Fatalf("bad version: got %+v, warn=%q", p, warn)
	}
}
