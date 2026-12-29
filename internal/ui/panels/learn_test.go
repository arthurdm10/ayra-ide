package panels

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLearnTestShell(t testing.TB, mutate func(*config.Config)) (*testShell, string) {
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

// learnFrame draws only the Learn panel, w wide, with a lesson state of the
// test's own, and returns the labels on it.
func (ts *testShell) learnFrame(snap app.StateSnapshot, w int) []string {
	ts.t.Helper()
	ts.ops.Reset()
	ts.shell.explorer.learn.layout(newTestLayoutContext(&ts.ops, &ts.router, w, 4000), ts.ctrl, ts.shell.th, snap)
	ts.router.Frame(&ts.ops)
	return labels(&ts.router)
}

// withLesson returns the snapshot with a changed copy of the open lesson.
func withLesson(snap app.StateSnapshot, change func(*app.LessonView)) app.StateSnapshot {
	tut, active := *snap.Tutorial, *snap.Tutorial.Active
	change(&active)
	tut.Active = &active
	snap.Tutorial = &tut
	return snap
}

// openTestLesson opens the first lesson, which has more than two steps.
func openTestLesson(t *testing.T) (*testShell, *LearnPanel) {
	t.Helper()
	ts, _ := newLearnTestShell(t, nil)
	ts.shell.explorer.OpenLearn()
	ts.startLesson("first-program", "Your first program")
	require.Greater(t, ts.ctrl.Snapshot().Tutorial.Active.Steps, 2, "setup")
	return ts, &ts.shell.explorer.learn
}

func TestLearnCatalogPacks(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	lp := &ts.shell.explorer.learn
	snap := app.StateSnapshot{Tutorial: &app.TutorialState{Syntax: "gas", Catalog: []app.LessonSummary{
		{PackID: "a", PackTitle: "First", ID: "a1", Title: "A one", Completed: true, Started: true},
		{PackID: "a", PackTitle: "First", ID: "a2", Title: "A two", Completed: true, Started: true},
		{PackID: "b", PackTitle: "Second", ID: "b1", Title: "B one", Completed: true, Started: true},
		{PackID: "b", PackTitle: "Second", ID: "b2", Title: "B two"},
		{PackID: "c", PackTitle: "Third", ID: "c1", Title: "C one"},
	}}}

	got := ts.learnFrame(snap, 400)
	for _, want := range []string{"First", "2 / 2 completed", "Second", "1 / 2 completed", "Third", "0 / 1 completed", "B one", "B two"} {
		assert.Contains(t, got, want)
	}
	assert.NotContains(t, got, "A one", "a completed pack is open")
	assert.NotContains(t, got, "C one", "a later pack is open")

	lp.packBtns[0].Click()
	lp.packBtns[1].Click()
	got = ts.learnFrame(snap, 400)
	assert.Contains(t, got, "A one", "the click did not open the pack")
	assert.NotContains(t, got, "B two", "the click did not close the pack")
	assert.Contains(t, got, "Second", "a closed pack lost its heading")

	// The open lesson decides, but not over what the user chose.
	snap.Tutorial.Active = &app.LessonView{PackID: "c", ID: "c1", Title: "C one", Syntax: "gas"}
	lp.showCatalog = true
	got = ts.learnFrame(snap, 400)
	assert.Contains(t, got, "C one", "the pack of the open lesson is closed")
	assert.Contains(t, got, "A one")
	assert.NotContains(t, got, "B two")
}

func TestLearnHeadsEachPackOnce(t *testing.T) {
	packs, _, err := tutorial.LoadEmbedded()
	require.NoError(t, err)
	var want []string
	for _, p := range packs {
		want = append(want, p.Title)
	}
	ts, _ := newLearnTestShell(t, nil)
	var titles []string
	for _, l := range ts.learnFrame(ts.ctrl.Snapshot(), 400) {
		if slices.ContainsFunc(ts.ctrl.Snapshot().Tutorial.Catalog, func(c app.LessonSummary) bool { return c.PackTitle == l }) {
			titles = append(titles, l)
		}
	}
	assert.Equal(t, want, titles, "headings")
}

func TestLessonInProgress(t *testing.T) {
	catalog := []app.LessonSummary{
		{PackID: "a", ID: "1", Title: "Done", Syntax: "gas", Started: true, Completed: true},
		{PackID: "a", ID: "2", Title: "Open", Syntax: "gas"},
		{PackID: "a", ID: "3", Title: "Begun", Syntax: "gas", Started: true},
		{PackID: "b", ID: "4", Title: "Open", Syntax: "gas", Started: true},
	}
	begun := app.LessonLink{PackID: "a", ID: "3", Title: "Begun", Syntax: "gas"}
	for name, tc := range map[string]struct {
		catalog []app.LessonSummary
		active  *app.LessonView
		want    app.LessonLink
		ok      bool
	}{
		"nothing begun":         {catalog[:2], nil, app.LessonLink{}, false},
		"first begun":           {catalog, nil, begun, true},
		"open lesson first":     {catalog, &app.LessonView{PackID: "b", ID: "4", Title: "Open", Syntax: "nasm"}, app.LessonLink{PackID: "b", ID: "4", Title: "Open", Syntax: "nasm"}, true},
		"open lesson completed": {catalog, &app.LessonView{PackID: "a", ID: "1", Title: "Done", Syntax: "gas", Completed: true}, begun, true},
	} {
		got, ok := lessonInProgress(&app.TutorialState{Catalog: tc.catalog, Active: tc.active})
		assert.Equal(t, tc.ok, ok, name)
		assert.Equal(t, tc.want, got, name)
	}
}

func TestLessonHeading(t *testing.T) {
	catalog := []app.LessonSummary{{PackID: "a", ID: "1"}, {PackID: "a", ID: "2"}, {PackID: "b", ID: "1"}}
	for name, tc := range map[string]struct {
		active app.LessonView
		want   string
	}{
		"second of its pack": {app.LessonView{PackID: "a", ID: "2", Title: "T"}, "Lesson 2 · T"},
		"count starts again": {app.LessonView{PackID: "b", ID: "1", Title: "T"}, "Lesson 1 · T"},
		"not in the catalog": {app.LessonView{PackID: "c", ID: "1", Title: "T"}, "T"},
	} {
		assert.Equal(t, tc.want, lessonHeading(&app.TutorialState{Catalog: catalog, Active: &tc.active}), name)
	}

	ts, _ := openTestLesson(t)
	assert.Contains(t, labels(&ts.router), "Lesson 1 · Your first program")
}

func TestLearnContinueButton(t *testing.T) {
	ts, lp := openTestLesson(t)
	lp.btnLessons.Click()
	ts.settle()
	require.True(t, lp.showCatalog, "setup")
	require.Contains(t, labels(&ts.router), "Continue: Your first program")
	lp.list.ScrollTo(3)
	ts.settle()
	require.Contains(t, labels(&ts.router), "Continue: Your first program", "the button scrolled away")
	ts.clickLabel("Continue: Your first program", 0)
	require.False(t, lp.showCatalog, "Continue did not open the lesson")
}

func TestLearnStepBar(t *testing.T) {
	ts, lp := openTestLesson(t)
	step := func() int { return ts.ctrl.Snapshot().Tutorial.Active.Step }
	assert.NotContains(t, labels(&ts.router), "← Prev", "step 0 offers a step before it")

	ts.clickLabel("3", 0)
	assert.Equal(t, 2, step(), "clicked step")
	ts.focus(&lp.stepBtns[1])
	require.True(t, ts.focused(&lp.stepBtns[1]), "a step button takes the keyboard focus")
	ts.press(key.NameReturn, 0)
	ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
	ts.settle()
	assert.Equal(t, 1, step(), "step chosen with the keyboard")
	lp.btnPrev.Click()
	ts.settle()
	assert.Equal(t, 0, step(), "Prev")

	// The step on display keeps its hints.
	for ts.ctrl.Snapshot().Tutorial.Active.HintTotal == 0 && step() < ts.ctrl.Snapshot().Tutorial.Active.Steps-1 {
		ts.ctrl.LessonGoto(step() + 1)
	}
	require.Positive(t, ts.ctrl.Snapshot().Tutorial.Active.HintTotal, "setup")
	ts.ctrl.LessonRevealHint()
	ts.settle()
	lp.stepBtns[step()].Click()
	ts.settle()
	assert.Len(t, ts.ctrl.Snapshot().Tutorial.Active.Hints, 1, "clicking the step on display hid its hints")

	// A narrow panel puts the buttons on more lines and keeps them inside it.
	const width = 160
	snap := withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.Steps = 14 })
	got := ts.learnFrame(snap, width)
	assert.Contains(t, got, "14")
	lines := map[int]bool{}
	for i := range 14 {
		b := ts.buttonBounds(strconv.Itoa(i + 1))
		assert.LessOrEqual(t, b.Max.X, width, "step button %d is cut off", i+1)
		lines[b.Min.Y] = true
	}
	assert.Greater(t, len(lines), 1, "the step buttons are on one line")
}

// buttonBounds returns the bounds of the button around label. The label itself
// reports the space it was given.
func (ts *testShell) buttonBounds(label string) image.Rectangle {
	ts.t.Helper()
	nodes := map[input.SemanticID]input.SemanticNode{}
	var n input.SemanticNode
	for _, node := range ts.router.AppendSemantics(nil) {
		nodes[node.ID] = node
		if node.Desc.Label == label {
			n = node
		}
	}
	for n.ID != 0 && n.Desc.Gestures&input.ClickGesture == 0 {
		n = nodes[n.ParentID]
	}
	require.NotZero(ts.t, n.ID, "no button %q", label)
	return n.Desc.Bounds
}

// A second click in the same place must hit the button whose label the first one
// made longer.
func TestLearnConfirmButtonsStayInPlace(t *testing.T) {
	for _, width := range []int{240, 320, 360, 384, 480} {
		for _, tc := range []struct {
			button func(*LearnPanel) *widget.Clickable
			label  string
			armed  string
		}{
			{func(lp *LearnPanel) *widget.Clickable { return &lp.btnSolution }, "Show Solution", "Press again to open solution"},
			{func(lp *LearnPanel) *widget.Clickable { return &lp.btnReset }, "Reset Lesson", "Press again to delete your changes"},
		} {
			ts, lp := openTestLesson(t)
			snap := withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.Step, a.HasTestObjective, a.HintTotal = 1, true, 2 })
			ts.learnFrame(snap, width)
			before := ts.buttonBounds(tc.label).Min
			tc.button(lp).Click()
			ts.learnFrame(snap, width)
			ts.learnFrame(snap, width)
			assert.Equal(t, before, ts.buttonBounds(tc.armed).Min, "%s at width %d", tc.label, width)
		}
	}
}

// A press on Reset Lesson followed by a click where Prev or Next was must not
// delete the learner's work.
func TestLearnFooterStaysInPlace(t *testing.T) {
	ts, lp := openTestLesson(t)
	for _, width := range []int{320, 384, 520} {
		at := func(step int) app.StateSnapshot {
			return withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.Step, a.Steps = step, 4 })
		}
		ts.learnFrame(at(0), width)
		first := ts.buttonBounds("Next →")
		ts.learnFrame(at(2), width)
		assert.Equal(t, first, ts.buttonBounds("Next →"), "Next on another step, width %d", width)
		ts.learnFrame(at(1), width)
		prev, next := ts.buttonBounds("← Prev"), ts.buttonBounds("Next →")
		assert.Equal(t, first, next, "Next on another step, width %d", width)

		reset, height := ts.buttonBounds("Reset Lesson"), lp.list.Position.Length
		lp.btnReset.Click()
		ts.learnFrame(at(1), width)
		ts.learnFrame(at(1), width)
		armed := ts.buttonBounds("Press again to delete your changes")
		assert.False(t, armed.Overlaps(prev), "Reset covers Prev at width %d", width)
		assert.False(t, armed.Overlaps(next), "Reset covers Next at width %d", width)
		assert.Equal(t, prev, ts.buttonBounds("← Prev"), "arming Reset moved Prev at width %d", width)
		assert.Equal(t, next, ts.buttonBounds("Next →"), "arming Reset moved Next at width %d", width)
		assert.Equal(t, reset.Min, armed.Min, "arming Reset moved it at width %d", width)
		assert.Equal(t, reset.Dy(), armed.Dy(), "arming Reset changed its height at width %d", width)
		assert.Equal(t, height, lp.list.Position.Length, "arming Reset changed the footer at width %d", width)
	}
}

// The first lesson opened from a project folder adds the way back to the lesson
// list, above the place the list goes back to.
func TestLearnListKeepsPlaceWithWayBack(t *testing.T) {
	ts, lp := openTestLesson(t)
	ts.ctrl.LessonGoto(1) // begun, so the Continue button is there from the start
	project := t.TempDir()
	ts.ctrl.OpenFolder(project)
	waitUntilTrue(t, "project open", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().WorkspaceRoot == project
	})
	ts.settle()
	require.Empty(t, ts.ctrl.Snapshot().Tutorial.ReturnTo, "setup")
	lp.list.ScrollTo(3)
	ts.settle()
	title := ts.ctrl.Snapshot().Tutorial.Catalog[2].Title
	top := func() int {
		t.Helper()
		for _, n := range ts.router.AppendSemantics(nil) {
			if n.Desc.Label == title {
				return n.Desc.Bounds.Min.Y
			}
		}
		require.FailNow(t, "card out of view: "+title)
		return 0
	}
	before := top()

	ts.startLesson("first-program", "Your first program")
	ts.clickLabel("Lessons", 0)
	ts.settle()
	require.NotEmpty(t, ts.ctrl.Snapshot().Tutorial.ReturnTo, "setup")
	assert.Equal(t, before, top(), "the way back moved the lesson list")
}

// Opening a lesson of another pack changes which pack is open, and so the rows
// of the lesson list.
func TestLearnReturnsToThePackOfTheLesson(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	lp := &ts.shell.explorer.learn
	ts.shell.explorerSplit.Ratio = 0.30
	ts.shell.explorer.OpenLearn()
	ts.settle()
	lp.list.ScrollTo(5)
	ts.settle()
	ts.clickLabel("Memory and data", 0)
	catalog := ts.ctrl.Snapshot().Tutorial.Catalog
	i := slices.IndexFunc(catalog, func(c app.LessonSummary) bool { return c.Title == "Walking an array" })
	require.Positive(t, i, "setup")
	for range 20 {
		if slices.Contains(labels(&ts.router), "Walking an array") {
			break
		}
		lp.list.ScrollTo(lp.list.Position.First + 1)
		ts.settle()
	}
	require.Contains(t, labels(&ts.router), "Walking an array", "setup")
	lp.cardBtns[i].Click()
	waitUntilTrue(t, "lesson open", func() bool {
		ts.frame()
		a := ts.ctrl.Snapshot().Tutorial.Active
		return a != nil && a.Title == "Walking an array"
	})
	ts.settle()
	ts.clickLabel("Lessons", 0)
	ts.settle()
	require.Contains(t, labels(&ts.router), "Memory and data", "the pack of the lesson is out of view")
	// Above it are the choice of assembler and the two packs before it, closed.
	assert.Equal(t, 3, lp.list.Position.First, "the list is not at the pack of the lesson")
	assert.Zero(t, lp.list.Position.Offset)
}

func TestLearnLastStep(t *testing.T) {
	ts, lp := openTestLesson(t)
	next := &app.LessonLink{PackID: "first-steps", ID: "registers-arithmetic", Title: "Registers and arithmetic", Syntax: "gas"}
	last := func(completed bool, next *app.LessonLink) app.StateSnapshot {
		return withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) {
			a.Step, a.Completed, a.NextLesson = a.Steps-1, completed, next
		})
	}
	const nextLabel = "Next Lesson: Registers and arithmetic →"

	got := ts.learnFrame(withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.Completed, a.NextLesson = true, next }), 400)
	assert.Contains(t, got, "Next →")
	assert.NotContains(t, got, "Lesson completed", "badge before the last step")
	assert.NotContains(t, got, nextLabel, "next lesson before the last step")

	got = ts.learnFrame(last(false, nil), 400)
	assert.Contains(t, got, "All Lessons")
	assert.NotContains(t, got, "Next →")
	assert.NotContains(t, got, "Lesson completed")

	lp.btnNextLesson.Click()
	ts.learnFrame(last(true, nil), 400)
	assert.True(t, lp.showCatalog, "All Lessons did not open the lesson list")
	lp.showCatalog = false

	got = ts.learnFrame(last(true, next), 400)
	assert.Contains(t, got, "Lesson completed")
	assert.Contains(t, got, nextLabel)
	lp.btnNextLesson.Click()
	ts.learnFrame(last(true, next), 400)
	assert.False(t, lp.showCatalog)
	waitUntilTrue(t, "next lesson open", func() bool {
		a := ts.ctrl.Snapshot().Tutorial.Active
		return a != nil && a.Title == next.Title
	})
}

// The two versions of a lesson have the same steps, but other text.
func TestLearnOtherSyntaxIsAnotherPage(t *testing.T) {
	ts, lp := openTestLesson(t)
	in := func(syntax string) app.StateSnapshot {
		return withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.Syntax = syntax })
	}
	ts.learnFrame(in("gas"), 400)
	lp.btnSolution.Click()
	ts.learnFrame(in("gas"), 400)
	require.Equal(t, actionSolution, lp.armed, "setup")
	ts.learnFrame(in("nasm"), 400)
	assert.Equal(t, actionNone, lp.armed, "the first press counts for the other version")
}

func TestLearnOpenFileButton(t *testing.T) {
	ts, lp := openTestLesson(t)
	root := ts.ctrl.Snapshot().WorkspaceRoot
	require.NoError(t, os.WriteFile(filepath.Join(root, "other.s"), []byte("nop\n"), 0o600))
	view := func(file string) app.StateSnapshot {
		return withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.OpenFile = file })
	}
	assert.False(t, slices.ContainsFunc(ts.learnFrame(view(""), 400), func(label string) bool {
		return strings.HasPrefix(label, "Open ")
	}), "a button without a file to open")
	shown := ts.ctrl.Snapshot().ActiveTabID
	assert.NotContains(t, ts.learnFrame(view(shown), 400), "Open "+shown, "the file is already shown")
	assert.Contains(t, ts.learnFrame(view("other.s"), 400), "Open other.s")

	ts.command(app.CmdFocusDisassembly)
	ts.command(app.CmdToggleDisasmMain)
	require.True(t, ts.shell.disasmFront, "setup")
	lp.btnOpenFile.Click()
	ts.learnFrame(view("other.s"), 400)
	assert.Equal(t, "other.s", ts.ctrl.Snapshot().ActiveTabID)
	ts.settle()
	assert.False(t, ts.shell.disasmFront, "the file opened behind the disassembly")
	assert.NotContains(t, ts.learnFrame(view("other.s"), 400), "Open other.s")

	// The active tab is not on display while the disassembly is in front of it.
	ts.command(app.CmdFocusDisassembly)
	require.True(t, ts.shell.disasmFront, "setup")
	require.Contains(t, ts.learnFrame(view("other.s"), 400), "Open other.s", "no way back to the hidden file")
	lp.btnOpenFile.Click()
	ts.learnFrame(view("other.s"), 400)
	ts.settle()
	assert.False(t, ts.shell.disasmFront, "the active file stays behind the disassembly")
}

// An executable opens in the disassembly, which the source must not cover.
func TestLearnOpenExecutableKeepsDisassembly(t *testing.T) {
	ts, lp := openTestLesson(t)
	exe, err := os.ReadFile(buildCFGBinary(t))
	require.NoError(t, err)
	path := filepath.Join(ts.ctrl.Snapshot().WorkspaceRoot, "prog")
	require.NoError(t, os.WriteFile(path, exe, 0o600))
	ts.command(app.CmdToggleDisasmMain)
	require.True(t, ts.shell.disasmFront, "setup")

	snap := withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.OpenFile = "prog" })
	require.Contains(t, ts.learnFrame(snap, 400), "Open prog")
	lp.btnOpenFile.Click()
	ts.learnFrame(snap, 400)
	waitAnalysis(t, ts.ctrl)
	ts.settle()
	require.Equal(t, path, ts.ctrl.Snapshot().Analysis.Path)
	assert.True(t, ts.shell.disasmFront, "the source came in front of the disassembly")
}

func TestLearnRunTestsOnlyWithTests(t *testing.T) {
	ts, lp := openTestLesson(t)
	view := func(step int, objective bool, tests *app.TestRun) app.StateSnapshot {
		snap := withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.Step, a.HasTestObjective = step, objective })
		snap.Tests = tests
		return snap
	}
	run := &app.TestRun{Passed: 1, Total: 1}
	assert.NotContains(t, ts.learnFrame(view(0, false, nil), 400), "Run Tests")
	assert.Contains(t, ts.learnFrame(view(0, false, run), 400), "Run Tests", "tests ran on this step")
	assert.NotContains(t, ts.learnFrame(view(1, false, run), 400), "Run Tests", "tests ran on another step")
	assert.Contains(t, ts.learnFrame(view(2, true, nil), 400), "Run Tests")

	require.Contains(t, ts.learnFrame(view(2, false, run), 400), "Run Tests", "setup")
	lp.showCatalog = true
	ts.learnFrame(view(2, false, run), 400)
	lp.showCatalog = false
	assert.Contains(t, ts.learnFrame(view(2, false, run), 400), "Run Tests", "the lesson list made the run an old one")
}

func TestLearnSolutionNeedsConfirm(t *testing.T) {
	const confirm = "Press again to open solution"
	ts, lp := openTestLesson(t)
	tabs := len(ts.ctrl.Snapshot().Tabs)
	press := func(btn *widget.Clickable) {
		btn.Click()
		ts.settle()
	}
	armed := func() bool {
		return slices.Contains(ts.learnFrame(ts.ctrl.Snapshot(), 400), confirm)
	}

	press(&lp.btnSolution)
	require.True(t, armed(), "the first press does not ask")
	require.Len(t, ts.ctrl.Snapshot().Tabs, tabs, "the first press opened the solution")

	ts.ctrl.LessonGoto(1)
	ts.settle()
	require.False(t, armed(), "another step keeps the confirmation")
	press(&lp.btnSolution)
	press(&lp.btnReset)
	require.False(t, armed(), "Reset Lesson keeps the confirmation of Show Solution")
	require.Equal(t, actionReset, lp.armed)
	press(&lp.btnSolution)
	require.Len(t, ts.ctrl.Snapshot().Tabs, tabs, "a press of another button confirmed the solution")
	press(&lp.btnSolution)
	require.Len(t, ts.ctrl.Snapshot().Tabs, tabs+1, "the second press did not open the solution")
	require.False(t, armed())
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
	require.Equal(t, actionReset, ts.shell.explorer.learn.armed, "first Reset press should arm confirmation")
	got, err := os.ReadFile(mainPath)
	require.NoError(t, err, "first Reset press modified main.s: %q", got)
	require.Equal(t, "# edited by learner\n", string(got), "first Reset press modified main.s: %q", got)

	// Opening another step cancels confirmation.
	ts.ctrl.LessonGoto(1)
	ts.frame()
	require.Equal(t, actionNone, ts.shell.explorer.learn.armed, "step change should cancel reset confirmation")

	// Pressing twice resets the file.
	ts.shell.explorer.learn.btnReset.Click()
	ts.frame()
	require.Equal(t, actionReset, ts.shell.explorer.learn.armed, "button first press should arm confirmation")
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
	for _, scale := range []float32{1.0, 2.0} {
		t.Run(fmt.Sprintf("scale %v", scale), func(t *testing.T) {
			t.Parallel() // only the scales: each shell needs much memory with the race detector
			for _, themeID := range config.ListThemes("") {
				t.Run(themeID, func(t *testing.T) {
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
				})
			}
		})
	}
}

// proseBlock is the block the lesson loader makes of spans.
func proseBlock(spans ...tutorial.InlineSpan) tutorial.Block {
	var text strings.Builder
	for _, s := range spans {
		text.WriteString(s.Text)
	}
	return tutorial.Block{Text: text.String(), Spans: spans}
}

func TestProseBlockWrapsInlineStyles(t *testing.T) {
	ts := newTestShell(t, nil)
	long := "a_very_long_label_that_can_not_break_anywhere_at_all_in_a_narrow_panel"
	layoutAt := func(w int, spans ...tutorial.InlineSpan) (layout.Dimensions, []string) {
		ts.ops.Reset()
		gtx := newTestLayoutContext(&ts.ops, &ts.router, w, 4000)
		gtx.Constraints.Min = image.Point{}
		dims := layoutBodyBlock(gtx, ts.shell.th, proseBlock(spans...))
		ts.router.Frame(&ts.ops)
		return dims, labels(&ts.router)
	}
	mixed := []tutorial.InlineSpan{{Text: "Put it in "}, {Text: "rax", Code: true}, {Text: ", then "}, {Text: "run", Bold: true}, {Text: " it."}}

	wide, read := layoutAt(2000, mixed...)
	assert.Equal(t, []string{"Put it in rax, then run it."}, read, "one label for the paragraph")
	narrow, read := layoutAt(80, mixed...)
	assert.Equal(t, []string{"Put it in rax, then run it."}, read, "one label over several lines")
	assert.LessOrEqual(t, narrow.Size.X, 80)
	assert.Greater(t, narrow.Size.Y, 2*wide.Size.Y, "a narrow panel wraps")

	spaced, _ := layoutAt(2000, tutorial.InlineSpan{Text: "a b"})
	assert.InDelta(t, spaced.Size.Y, wide.Size.Y, 3, "mixed fonts stay on one line")

	broken, _ := layoutAt(200, tutorial.InlineSpan{Text: long, Code: true}, tutorial.InlineSpan{Text: ", done"})
	assert.LessOrEqual(t, broken.Size.X, 200)
	assert.Greater(t, broken.Size.Y, 2*wide.Size.Y, "a word wider than the panel breaks")

	item, read := layoutAt(2000, tutorial.InlineSpan{Text: "• ", Bullet: true}, tutorial.InlineSpan{Text: "one"})
	assert.Equal(t, []string{"• one"}, read)
	assert.InDelta(t, wide.Size.Y, item.Size.Y, 3, "the bullet shares the line")
}

// A code span wraps at its spaces, so what is glued to its last word stays
// with that word.
func TestProseCodeSpanKeepsItsComma(t *testing.T) {
	for _, scale := range []float32{1, 1.5} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = scale })
		code := tutorial.InlineSpan{Text: "a [rbp-8888888]", Code: true}
		height := func(width int, after string) int {
			ts.ops.Reset()
			gtx := newTestLayoutContext(&ts.ops, &ts.router, width, 4000)
			gtx.Constraints.Min = image.Point{}
			gtx.Metric = uitheme.ScaleMetric(gtx.Metric, ts.shell.th.UIScale) // as the shell does
			return layoutBodyBlock(gtx, ts.shell.th, proseBlock(code, tutorial.InlineSpan{Text: after})).Size.Y
		}
		// The narrowest panel that has the code on one line has no room for a comma.
		width, line := 60, height(2000, "")
		for width < 2000 && height(width, "") > line {
			width++
		}
		two := height(width, ",")
		assert.Greater(t, two, line, "scale %v: the comma wraps", scale)
		// "run" fits after a lone comma, but not after "[rbp-8888888],".
		assert.Greater(t, height(width, ", run"), two, "scale %v: the comma left the line of the code", scale)
	}
}

func TestProseLayoutAllocs(t *testing.T) {
	if raceEnabled() {
		t.Log("not measured: the race detector changes allocation counts")
		return
	}
	ts := newTestShell(t, nil)
	blk := proseBlock([]tutorial.InlineSpan{
		{Text: "• ", Bullet: true}, {Text: "Put the value in "}, {Text: "mov rax, 60", Code: true},
		{Text: ", then "}, {Text: "press Run", Bold: true}, {Text: " to see it."},
	}...)
	gtx := newTestLayoutContext(&ts.ops, &ts.router, 240, 4000)
	frame := func() {
		ts.ops.Reset()
		layoutProse(gtx, ts.shell.th, blk)
	}
	frame()
	frame()
	assert.Zero(t, testing.AllocsPerRun(50, frame))
}
