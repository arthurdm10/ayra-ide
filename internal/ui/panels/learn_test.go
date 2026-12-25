package panels

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"

	"gioui.org/io/key"
)

func newLearnTestShell(t *testing.T, mutate func(*config.Config)) (*testShell, string) {
	t.Helper()
	ts := newTestShell(t, mutate)
	dir := t.TempDir()
	lessonsDir := filepath.Join(dir, "lessons")
	progPath := filepath.Join(dir, "tutorials_progress.json")
	ts.ctrl.SetTutorialPaths(lessonsDir, progPath)
	waitUntilTrue(t, "tutorial loaded", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial != nil
	})
	return ts, lessonsDir
}

func TestLearnTabOpens(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorerSplit.Ratio = 0.20

	s.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdTutorialOpen, ts.ctrl.Snapshot())
	ts.frame()
	if s.explorer.activeTab != explorerTabLearn {
		t.Fatalf("activeTab = %v, want explorerTabLearn", s.explorer.activeTab)
	}
	if s.explorerSplit.Ratio < 0.30 {
		t.Fatalf("explorerSplit.Ratio = %v, want >= 0.30", s.explorerSplit.Ratio)
	}

	// Wider pane stays untouched.
	s.explorerSplit.Ratio = 0.42
	s.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdTutorialOpen, ts.ctrl.Snapshot())
	ts.frame()
	if s.explorerSplit.Ratio != 0.42 {
		t.Fatalf("wider pane ratio changed to %v, want 0.42", s.explorerSplit.Ratio)
	}
}

func TestLearnHeadsEachPackOnce(t *testing.T) {
	catalog := []app.LessonSummary{
		{PackID: "a", PackTitle: "First"},
		{PackID: "a", PackTitle: "First"},
		{PackID: "b", PackTitle: "Second"},
		{PackID: "b", PackTitle: "Second"},
	}
	want := []string{"First", "", "Second", ""}
	for i := range catalog {
		if got := packHeading(catalog, i); got != want[i] {
			t.Errorf("packHeading(%d) = %q, want %q", i, got, want[i])
		}
	}

	ts, _ := newLearnTestShell(t, nil)
	var titles []string
	shipped := ts.ctrl.Snapshot().Tutorial.Catalog
	for i := range shipped {
		if h := packHeading(shipped, i); h != "" {
			titles = append(titles, h)
		}
	}
	if want := []string{"First steps", "Numbers and bits", "Memory and data", "Functions and the stack", "Talking to Linux", "Reading compiled code", "Floating point and SIMD"}; !slices.Equal(titles, want) {
		t.Errorf("headings = %q, want %q", titles, want)
	}
}

func TestLearnStartsLesson(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	ts.shell.explorer.OpenLearn()
	ts.frame()

	ts.shell.explorer.learn.cardBtns[0].Click()
	ts.frame()
	waitUntilTrue(t, "lesson 1 started", func() bool {
		ts.frame()
		snap := ts.ctrl.Snapshot()
		return snap.Tutorial != nil && snap.Tutorial.Active != nil
	})

	// Return to catalog and verify card 0 reads Continue.
	ts.shell.explorer.learn.btnLessons.Click()
	ts.frame()
	if !ts.ctrl.Snapshot().Tutorial.Catalog[0].Started {
		t.Fatal("lesson 1 should be marked Started")
	}
}

func TestLearnResetNeedsConfirm(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	ts.shell.explorer.OpenLearn()
	ts.frame()

	ts.ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntilTrue(t, "lesson 1 active", func() bool {
		ts.frame()
		snap := ts.ctrl.Snapshot()
		return snap.Tutorial != nil && snap.Tutorial.Active != nil
	})
	mainPath := filepath.Join(ts.ctrl.Snapshot().WorkspaceRoot, "main.s")
	if err := os.WriteFile(mainPath, []byte("# edited by learner\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// First press arms confirmation and leaves the edited file untouched.
	ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdTutorialReset, ts.ctrl.Snapshot())
	ts.frame()
	if !ts.shell.explorer.learn.resetArmed {
		t.Fatal("first Reset press should arm confirmation")
	}
	if got, err := os.ReadFile(mainPath); err != nil || string(got) != "# edited by learner\n" {
		t.Fatalf("first Reset press modified main.s: %q (%v)", got, err)
	}

	// Opening another step cancels confirmation.
	ts.ctrl.LessonGoto(1)
	ts.frame()
	if ts.shell.explorer.learn.resetArmed {
		t.Fatal("step change should cancel reset confirmation")
	}

	// Pressing twice resets the file.
	ts.shell.explorer.learn.btnReset.Click()
	ts.frame()
	if !ts.shell.explorer.learn.resetArmed {
		t.Fatal("button first press should arm confirmation")
	}
	ts.shell.explorer.learn.btnReset.Click()
	ts.frame()
	waitUntilTrue(t, "lesson reset restored main.s", func() bool {
		ts.frame()
		b, err := os.ReadFile(mainPath)
		return err == nil && string(b) != "# edited by learner\n"
	})
}

func TestLearnScrollsWithKeys(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	ts.shell.explorerSplit.Ratio = 0.35
	ts.shell.explorer.OpenLearn()
	ts.frame()
	ts.focus(&ts.shell.explorerFocus)
	ts.frame()

	before := ts.shell.explorer.learn.list.Position
	ts.press(key.NamePageDown, 0)
	ts.frame()
	after := ts.shell.explorer.learn.list.Position
	if after == before {
		t.Fatalf("Page Down did not move Learn list (pos stayed %+v)", after)
	}
}

func TestLearnOpensPagesAtTheTop(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	ts.shell.explorerSplit.Ratio = 0.20
	ts.shell.explorer.OpenLearn()
	ts.frame()
	lp := &ts.shell.explorer.learn

	lp.list.ScrollTo(3)
	ts.frame()
	inCatalog := lp.list.Position.First
	if inCatalog == 0 {
		t.Fatal("the lesson list did not scroll")
	}
	first := ts.ctrl.Snapshot().Tutorial.Catalog[0]
	ts.ctrl.StartLesson(first.PackID, first.ID, "gas")
	waitUntilTrue(t, "lesson open", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active != nil
	})
	ts.frame()
	if pos := lp.list.Position; pos.First != 0 || pos.Offset != 0 {
		t.Errorf("lesson opened at row %d offset %d, want the top", pos.First, pos.Offset)
	}

	lp.list.ScrollTo(3)
	ts.frame()
	if lp.list.Position.First == 0 {
		t.Fatal("the lesson page did not scroll")
	}
	ts.ctrl.LessonGoto(1)
	ts.frame()
	if pos := lp.list.Position; pos.First != 0 || pos.Offset != 0 {
		t.Errorf("next step opened at row %d offset %d, want the top", pos.First, pos.Offset)
	}

	lp.showCatalog = true
	ts.frame()
	if got := lp.list.Position.First; got != inCatalog {
		t.Errorf("lesson list came back at row %d, want %d", got, inCatalog)
	}
}

func TestLearnRendersEveryStep(t *testing.T) {
	for _, themeID := range config.ListThemes("") {
		for _, scale := range []float32{1.0, 2.0} {
			ts, _ := newLearnTestShell(t, func(c *config.Config) {
				c.Theme = themeID
				c.Accessibility.UIScale = scale
				c.Accessibility.ReduceMotion = true
			})
			ts.shell.explorerSplit.Ratio = 0.35
			ts.shell.explorer.OpenLearn()
			ts.frame()

			for _, card := range ts.ctrl.Snapshot().Tutorial.Catalog {
				ts.ctrl.StartLesson(card.PackID, card.ID, card.Syntaxes[0])
				waitUntilTrue(t, "lesson active "+card.ID, func() bool {
					ts.frame()
					a := ts.ctrl.Snapshot().Tutorial.Active
					return a != nil && a.Title == card.Title
				})
				steps := ts.ctrl.Snapshot().Tutorial.Active.Steps
				for i := range steps {
					ts.ctrl.LessonGoto(i)
					ts.frame()
				}
			}
		}
	}
}
