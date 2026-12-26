package panels

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/key"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.Equal(t, explorerTabLearn, s.explorer.activeTab, "activeTab = %v, want explorerTabLearn", s.explorer.activeTab)
	require.GreaterOrEqual(t, s.explorerSplit.Ratio, float32(0.30), "explorerSplit.Ratio = %v, want >= 0.30", s.explorerSplit.Ratio)

	// Wider pane stays untouched.
	s.explorerSplit.Ratio = 0.42
	s.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdTutorialOpen, ts.ctrl.Snapshot())
	ts.frame()
	require.Equal(t, float32(0.42), s.explorerSplit.Ratio, "wider pane ratio changed")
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
		assert.Equal(t, want[i], packHeading(catalog, i), "packHeading(%d)", i)
	}

	ts, _ := newLearnTestShell(t, nil)
	var titles []string
	shipped := ts.ctrl.Snapshot().Tutorial.Catalog
	for i := range shipped {
		if h := packHeading(shipped, i); h != "" {
			titles = append(titles, h)
		}
	}
	assert.Equal(t, []string{"First steps", "Numbers and bits", "Memory and data", "Functions and the stack", "Talking to Linux", "Reading compiled code", "Floating point and SIMD"}, titles, "headings")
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
	require.True(t, ts.ctrl.Snapshot().Tutorial.Catalog[0].Started, "lesson 1 should be marked Started")
}

func TestLearnChoosesAssembler(t *testing.T) {
	ts, lessonsDir := newLearnTestShell(t, nil)
	ts.shell.explorer.OpenLearn()
	ts.frame()
	require.Equal(t, "gas", ts.ctrl.Snapshot().Tutorial.Syntax)

	ts.shell.explorer.learn.btnNASM.Click()
	ts.frame()
	require.Equal(t, "nasm", ts.ctrl.Snapshot().Tutorial.Syntax)
	ts.shell.explorer.learn.cardBtns[0].Click()
	ts.frame()
	waitUntilTrue(t, "NASM lesson started", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active != nil
	})
	snap := ts.ctrl.Snapshot()
	assert.Equal(t, "nasm", snap.Tutorial.Active.Syntax)
	assert.Equal(t, "main.asm", snap.Tutorial.Active.EntryFile)
	assert.Equal(t, filepath.Join(lessonsDir, "first-steps", "01-first-program", "nasm"), snap.WorkspaceRoot)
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
	require.NoError(t, os.WriteFile(mainPath, []byte("# edited by learner\n"), 0o644))

	// First press arms confirmation and leaves the edited file untouched.
	ts.shell.dispatch(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), app.CmdTutorialReset, ts.ctrl.Snapshot())
	ts.frame()
	require.True(t, ts.shell.explorer.learn.resetArmed, "first Reset press should arm confirmation")
	got, err := os.ReadFile(mainPath)
	require.NoError(t, err, "first Reset press modified main.s: %q", got)
	require.Equal(t, "# edited by learner\n", string(got), "first Reset press modified main.s: %q", got)

	// Opening another step cancels confirmation.
	ts.ctrl.LessonGoto(1)
	ts.frame()
	require.False(t, ts.shell.explorer.learn.resetArmed, "step change should cancel reset confirmation")

	// Pressing twice resets the file.
	ts.shell.explorer.learn.btnReset.Click()
	ts.frame()
	require.True(t, ts.shell.explorer.learn.resetArmed, "button first press should arm confirmation")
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
	require.NotEqual(t, before, after, "Page Down did not move Learn list (pos stayed")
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
	require.NotEqual(t, 0, inCatalog, "the lesson list did not scroll")
	first := ts.ctrl.Snapshot().Tutorial.Catalog[0]
	ts.ctrl.StartLesson(first.PackID, first.ID, "gas")
	waitUntilTrue(t, "lesson open", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active != nil
	})
	ts.frame()
	pos := lp.list.Position
	assert.Equal(t, 0, pos.First, "lesson opened at row")
	assert.Equal(t, 0, pos.Offset, "lesson opened at row")

	lp.list.ScrollTo(3)
	ts.frame()
	require.NotEqual(t, 0, lp.list.Position.First, "the lesson page did not scroll")
	ts.ctrl.LessonGoto(1)
	ts.frame()
	pos = lp.list.Position
	assert.Equal(t, 0, pos.First, "next step opened at row")
	assert.Equal(t, 0, pos.Offset, "next step opened at row")

	lp.showCatalog = true
	ts.frame()
	assert.Equal(t, inCatalog, lp.list.Position.First, "lesson list came back at row")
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

			for i, card := range ts.ctrl.Snapshot().Tutorial.Catalog {
				// Both versions have the same steps; alternate to draw both.
				syntax := []string{"gas", "nasm"}[i%2]
				ts.ctrl.StartLesson(card.PackID, card.ID, syntax)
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
