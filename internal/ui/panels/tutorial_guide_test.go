package panels

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/textstyle/decoration"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTutorialDecorations(t *testing.T) {
	p, _ := config.BuiltinPalette("dark")
	src := "_start:\n    mov rax, 1 # @m\n    add rax, 2\n"
	anchors := []tutorial.Anchor{
		{File: "main.s", Marker: "@m"},
		{File: "other.s", Marker: "@m"},
		{File: "main.s", Marker: "@missing"},
	}
	decs := tutorialDecorations(src, "main.s", "gas", anchors, p)
	require.Len(t, decs, 1, "decs len")
	d := decs[0]
	require.Equal(t, tutorialDecorationSource, d.Source, "unexpected decoration: %+v", d)
	require.NotNil(t, d.Background, "unexpected decoration: %+v", d)
	require.Nil(t, d.Border, "tutorial highlight should use calm background tint + gutter bar without border box: %+v", d)

	// Follows marker after an edit inserts lines above.
	shifted := "\n\n" + src
	decs2 := tutorialDecorations(shifted, "main.s", "gas", anchors, p)
	require.Len(t, decs2, 1, "shifted decoration did not follow marker")
	require.Greater(t, decs2[0].Start, d.Start, "shifted decoration did not follow marker")

	// The assembler, not the .s extension, says what is a comment.
	separated := "nop; # @m\nmov eax, 1 ; @m\n"
	gas := tutorialDecorations(separated, "main.s", "gas", anchors, p)
	nasm := tutorialDecorations("mov eax, 7 # @m\nmov eax, 1 ; @m\n", "main.s", "nasm", anchors, p)
	require.Len(t, gas, 1)
	require.Equal(t, 0, gas[0].Start)
	require.Len(t, nasm, 1)
	require.Equal(t, 16, nasm[0].Start)
}

func TestTutorialHighlightsClear(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorer.OpenLearn()
	ts.frame()

	ts.ctrl.StartLesson("first-steps", "first-program", "gas")
	// Wait on what the shell applied, not on the controller: the lesson can
	// become active after a frame took its snapshot.
	waitUntilTrue(t, "active tutorial highlights applied", func() bool {
		ts.frame()
		return s.tutorialPtr != nil && s.tutorialPtr.Active != nil
	})

	other := t.TempDir()
	ts.ctrl.OpenFolder(other)
	waitUntilTrue(t, "left lesson", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active == nil
	})
	// Ensure clearing tutorial highlights does not panic and leaves diag/find clearing intact.
	s.applyTutorialHighlights(ts.ctrl.Snapshot())
	require.Nil(t, s.tutorialPtr.Active, "expected nil Active after leaving lesson")
}

func TestPredictionPrompt(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorerSplit.Ratio = 0.35
	s.explorer.OpenLearn()
	ts.frame()

	ts.ctrl.StartLesson("first-steps", "registers-arithmetic", "gas")
	waitUntilTrue(t, "lesson 2 active", func() bool {
		ts.frame()
		a := ts.ctrl.Snapshot().Tutorial.Active
		return a != nil && a.Title == "Registers and arithmetic"
	})
	ts.ctrl.LessonGoto(1) // step "predict": @mov in explore.s line 8
	ts.startDebugSession()
	explorePath := filepath.Join(ts.ctrl.Snapshot().WorkspaceRoot, "explore.s")
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008}})
	waitUntilTrue(t, "prediction Ask", func() bool {
		ts.frame()
		p := ts.ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == app.PredictionAsk
	})

	// Bad input shows error beside field.
	s.explorer.learn.predInput.SetText("abc")
	s.explorer.learn.btnPredSubmit.Click()
	ts.frame()
	require.NotEmpty(t, s.explorer.learn.predErr, "expected inline error for abc")
	p := ts.ctrl.Snapshot().Tutorial.Active.Prediction
	require.NotNil(t, p, "expected Ask state after bad input")
	require.Equal(t, app.PredictionAsk, p.State, "expected Ask state after bad input")

	// Valid hex submits and transitions to Waiting.
	s.explorer.learn.predInput.SetText("0x2a")
	s.explorer.learn.btnPredSubmit.Click()
	waitUntilTrue(t, "prediction Waiting", func() bool {
		ts.frame()
		p := ts.ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == app.PredictionWaiting && p.Answer == "42"
	})

	// Format helper check for revealed row.
	for _, c := range []struct{ value, answer, actual string }{
		{"47", "47", "47 (0x2f)"},
		{"taken", "taken", "taken"},
		{"9223372036854775807", "9223372036854775807", "9223372036854775807 (0x7fffffffffffffff)"},
		{"18446744073709551607", "-9", "-9 (0xfffffffffffffff7)"}, // -9 as progress stores it
	} {
		assert.Equal(t, c.answer, formatPrediction(c.value, false, false), "answer %s is shown", c.value)
		assert.Equal(t, c.actual, formatPrediction(c.value, true, false), "actual %s is shown", c.value)
	}
	// A "uint" answer keeps its sign bit as part of the number.
	assert.Equal(t, "18446744073709551607", formatPrediction("18446744073709551607", false, true))
	assert.Equal(t, "18446744073709551607 (0xfffffffffffffff7)", formatPrediction("18446744073709551607", true, true))
	assert.Equal(t, "1000.0", formatPrediction("1000.0", true, false), "float text stays as it is")

	// Test branch prompt renders Taken / Not taken cleanly.
	ts.ctrl.StartLesson("first-steps", "flags-branches", "gas")
	waitUntilTrue(t, "lesson 3 active", func() bool {
		ts.frame()
		a := ts.ctrl.Snapshot().Tutorial.Active
		return a != nil && a.Title == "Flags and branches"
	})
	ts.ctrl.LessonGoto(2) // step "predict-jumps" (branch predictions)
	ts.frame()
}

func TestPredictionInputCountsAsExplorerFocus(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorerSplit.Ratio = 0.35
	s.explorer.OpenLearn()
	ts.frame()

	ts.ctrl.StartLesson("first-steps", "registers-arithmetic", "gas")
	waitUntilTrue(t, "lesson 2 active", func() bool {
		ts.frame()
		a := ts.ctrl.Snapshot().Tutorial.Active
		return a != nil && a.Title == "Registers and arithmetic"
	})
	ts.ctrl.LessonGoto(1)
	ts.frame() // a tab the lesson opened during a frame is loaded by the next one
	ts.startDebugSession()
	explorePath := filepath.Join(ts.ctrl.Snapshot().WorkspaceRoot, "explore.s")
	ts.dbg.sendEvent(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "breakpoint-hit", File: explorePath, Line: 8, RIP: 0x401008}})
	waitUntilTrue(t, "prediction Ask", func() bool {
		ts.frame()
		p := ts.ctrl.Snapshot().Tutorial.Active.Prediction
		return p != nil && p.State == app.PredictionAsk
	})

	ts.focus(&s.explorer.learn.predInput)
	gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	got := s.focusedPanel(gtx)
	require.Equal(t, panelExplorer, got, "focusedPanel = %v, want panelExplorer", got)
	// Ctrl+F6 cycles from Explorer to Editor.
	ts.press(key.NameF6, key.ModCtrl)
	ts.frame()
	require.True(t, ts.focused(s.editor), "Ctrl+F6 from prediction input should focus Editor")
}

// drawnHighlights counts the lesson highlights the editor holds. gvcode offers no
// way to read decorations back, so this reaches into its unexported fields.
func drawnHighlights(t *testing.T, ed *gvcode.Editor) int {
	t.Helper()
	view := reflect.ValueOf(ed).Elem().FieldByName("text")
	require.True(t, view.IsValid(), "gvcode.Editor has no text view: update drawnHighlights")
	require.False(t, view.IsNil(), "gvcode.Editor has no text view: update drawnHighlights")
	field := view.Elem().FieldByName("decorations")
	require.True(t, field.IsValid(), "gvcode's text view has no decoration tree: update drawnHighlights")
	require.True(t, field.Type() == reflect.TypeFor[*decoration.DecorationTree](), "gvcode's text view has no decoration tree: update drawnHighlights")
	tree := *(**decoration.DecorationTree)(unsafe.Pointer(field.UnsafeAddr()))
	if tree == nil {
		return 0
	}
	n := 0
	for _, d := range tree.QueryRange(0, len(ed.Text())) {
		if d.Source == tutorialDecorationSource {
			n++
		}
	}
	return n
}

func TestLessonHighlightsLeaveTheEditor(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorerSplit.Ratio = 0.35
	ts.startLesson("first-program", "Your first program") // step 0 highlights _start
	want := func(when string, n int) {
		t.Helper()
		got := drawnHighlights(t, s.editor)
		require.Equal(t, n, got, "%s: %d highlights in the editor, want %d", when, got, n)
	}
	want("Files tab at startup", 0)
	ts.clickLabel("Learn", 0)
	want("Learn tab", 1)
	ts.clickLabel("Files", 0)
	want("Files tab", 0)
	ts.clickLabel("Learn", 0)
	want("Learn tab again", 1)
	ts.clickLabel("Lessons", 0)
	want("lesson catalog", 0)
}

// startLesson opens a built-in lesson and waits until the shell has drawn it.
func (ts *testShell) startLesson(id, title string) {
	ts.t.Helper()
	ts.ctrl.StartLesson("first-steps", id, "gas")
	waitUntilTrue(ts.t, "lesson "+id, func() bool {
		ts.frame()
		tut := ts.ctrl.Snapshot().Tutorial
		return tut.Active != nil && tut.Active.Title == title
	})
	ts.settle()
}

func TestLessonCommandsShowTheLesson(t *testing.T) {
	for _, tc := range []struct {
		id       app.CommandID
		wantStep int
	}{
		{app.CmdTutorialNext, 2},
		{app.CmdTutorialPrev, 0},
		{app.CmdTutorialHint, 1},
		{app.CmdTutorialReset, 1},
	} {
		for _, catalog := range []bool{false, true} {
			ts, _ := newLearnTestShell(t, nil)
			e := ts.shell.explorer
			ts.startLesson("first-program", "Your first program")
			ts.ctrl.LessonGoto(1)
			if catalog {
				e.OpenLearn()
				e.learn.showCatalog = true
			}
			ts.settle()

			ts.command(tc.id)
			assert.Equal(t, explorerTabLearn, e.activeTab, "%s, catalog %v: the lesson is not on display", tc.id, catalog)
			assert.False(t, e.learn.showCatalog, "%s, catalog %v: the lesson is not on display", tc.id, catalog)
			assert.Equal(t, tc.wantStep, ts.ctrl.Snapshot().Tutorial.Active.Step, "%s, catalog %v: step", tc.id, catalog)
		}
	}

	ts, _ := newLearnTestShell(t, nil)
	ts.command(app.CmdTutorialNext)
	assert.Equal(t, explorerTabFiles, ts.shell.explorer.activeTab, "a lesson command without a lesson switched the Explorer tab")
}

// Reset deletes the learner's work, so the command must not go through while its
// confirmation is off screen.
func TestResetCommandNeedsVisibleConfirmation(t *testing.T) {
	const confirm = "Press again to delete your changes"
	ts, _ := newLearnTestShell(t, nil)
	e := ts.shell.explorer
	ts.startLesson("memory-stack-output", "Memory, the stack and output")
	mainPath := filepath.Join(ts.ctrl.Snapshot().WorkspaceRoot, "main.s")
	const edit = "# edited by learner\n"
	require.NoError(t, os.WriteFile(mainPath, []byte(edit), 0o644))
	ts.command(app.CmdTutorialOpen)
	require.NotContains(t, labels(&ts.router), "Reset Lesson", "the step is too short to hide the Reset button")

	// Each round but the last hides the confirmation after arming, so none may reset.
	for _, leave := range []func(){
		func() { e.activeTab = explorerTabFiles },
		func() { e.learn.showCatalog = true },
		func() { e.learn.list.ScrollTo(0) },
		func() {},
	} {
		ts.command(app.CmdTutorialReset)
		require.Contains(t, labels(&ts.router), confirm, "the confirmation is not on screen")
		got, err := os.ReadFile(mainPath)
		require.NoError(t, err, "reset without a visible confirmation: %q", got)
		require.Equal(t, edit, string(got), "reset without a visible confirmation: %q", got)
		leave()
		ts.settle()
	}

	ts.command(app.CmdTutorialReset)
	waitUntilTrue(t, "confirmed reset", func() bool {
		ts.frame()
		b, err := os.ReadFile(mainPath)
		return err == nil && string(b) != edit
	})
}

func TestContinueOpenLessonKeepsSession(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorerSplit.Ratio = 0.35
	s.explorer.OpenLearn()
	ts.startLesson("first-program", "Your first program")
	ts.ctrl.ToggleBreakpoint(s.loadedTabID, 0)
	ts.startDebugSession()
	ts.settle()
	before := ts.ctrl.Snapshot()
	require.Len(t, before.Breakpoints, 1, "setup")
	require.NotEqual(t, app.DebugIdle, before.DebugState, "setup")

	ts.clickLabel("Lessons", 0)
	s.explorer.learn.cardBtns[0].Click()
	ts.settle()
	time.Sleep(100 * time.Millisecond) // a reload would run in the background
	ts.settle()
	after := ts.ctrl.Snapshot()
	assert.False(t, s.explorer.learn.showCatalog, "Continue did not return to the lesson")
	assert.Len(t, after.Breakpoints, 1, "Continue reloaded the open lesson")
	assert.NotEqual(t, app.DebugIdle, after.DebugState, "Continue reloaded the open lesson")
}

// The IDE reopens the last folder at startup, so a lesson can be active while the
// user is not looking at it.
func TestLessonGuidesOnlyWithLessonInLearnTab(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorerSplit.Ratio = 0.35
	guides := func() (badge, highlights bool) {
		return slices.Contains(labels(&ts.router), "Step target"), s.tutorialPtr != nil && s.tutorialPtr.Active != nil
	}
	want := func(when string, shown bool) {
		t.Helper()
		badge, highlights := guides()
		require.Equal(t, shown, badge, "%s", when)
		require.Equal(t, shown, highlights, "%s", when)
	}

	ts.ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntilTrue(t, "lesson active", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active != nil
	})
	ts.ctrl.LessonGoto(1) // about the console, which does not hold the focus
	ts.command(app.CmdToggleDisasmMain)
	want("Files tab at startup", false)
	ts.ctrl.LessonGoto(0) // about the editor
	ts.settle()
	require.True(t, s.disasmFront, "a step of a lesson not on display hid the disassembly")
	ts.ctrl.LessonGoto(1)
	ts.settle()

	ts.clickLabel("Learn", 0)
	want("Learn tab", true)
	ts.clickLabel("Lessons", 0)
	want("lesson catalog", false)
	s.explorer.learn.showCatalog = false
	ts.frame()
	want("back in the lesson", true)
	ts.clickLabel("Files", 0)
	want("Files tab", false)
}

func TestPanelCallout(t *testing.T) {
	for _, tc := range []struct {
		target    string
		wantPanel panelID
		wantLabel string
	}{
		{"registers", panelRegisters, "Step target"},
		{"stack", panelInspector, "Step target: Stack"},
		{"memory", panelInspector, "Step target: Memory"},
		{"console", panelConsole, "Step target"},
		{"editor", panelEditor, "Step target"},
		{"simd", panelInspector, "Step target: SIMD"},
		{"watch", panelInspector, "Step target: Watch"},
		{"trace", panelInspector, "Step target: Trace"},
		{"disasm", panelEditor, "Step target: Disassembly"},
	} {
		tut := &app.TutorialState{Active: &app.LessonView{FocusTarget: tc.target}}
		gotPanel, gotLabel, ok := tutorialCalloutTarget(tut)
		assert.True(t, ok, "%q: got (%v, %q, %v), want (%v, %q, true)", tc.target, gotPanel, gotLabel, ok, tc.wantPanel, tc.wantLabel)
		assert.Equal(t, tc.wantPanel, gotPanel, "%q: got (%v, %q, %v), want (%v, %q, true)", tc.target, gotPanel, gotLabel, ok, tc.wantPanel, tc.wantLabel)
		assert.Equal(t, tc.wantLabel, gotLabel, "%q: got (%v, %q, %v), want (%v, %q, true)", tc.target, gotPanel, gotLabel, ok, tc.wantPanel, tc.wantLabel)
	}
}

// The badge covers no button of the panel it marks, and a click on one works
// although the press gives that panel the focus.
func TestCalloutBadgeLeavesButtonsFree(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	ts.ctrl.StartLesson("first-steps", "first-program", "gas")
	waitUntilTrue(t, "lesson active", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active != nil
	})
	ts.clickLabel("Learn", 0)
	clearButton := func() image.Rectangle {
		t.Helper()
		nodes := map[input.SemanticID]input.SemanticNode{}
		var n input.SemanticNode
		for _, node := range ts.router.AppendSemantics(nil) {
			nodes[node.ID] = node
			if node.Desc.Label == "Clear" {
				n = node
			}
		}
		for n.ID != 0 && n.Desc.Gestures&input.ClickGesture == 0 {
			n = nodes[n.ParentID]
		}
		if n.ID == 0 {
			require.FailNow(t, fmt.Sprintf("no Clear button in %q", labels(&ts.router)))
		}
		return n.Desc.Bounds
	}

	ts.focus(s.editor)
	without := clearButton() // the first step is about the editor
	ts.ctrl.LessonGoto(1)    // about the console
	ts.focus(s.editor)
	before := clearButton()
	row := before.Min.Y - without.Min.Y
	assert.Positive(t, row, "the badge moves the Clear button down")
	assert.Less(t, row, 60, "the badge moves the Clear button down")
	require.NotEmpty(t, ts.ctrl.Snapshot().Logs, "nothing in the console to clear")
	ts.heldFrames = 3
	ts.clickLabel("Clear", 0)
	ts.settle()
	assert.Empty(t, ts.ctrl.Snapshot().Logs, "Clear did not work while the badge was shown")
	require.Equal(t, panelConsole, s.lastPanel, "focused panel = %v, want the console", s.lastPanel)
	after := clearButton()
	assert.Equal(t, before, after, "Clear moved from %v to %v when the panel took the focus", before, after)
}

func TestFocusedLearnHeaderAndAdaptiveLayout(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	origEditor := s.editorSplit.Ratio
	origInspector := s.inspectorSplit.Ratio

	ts.startLesson("flags-branches", "Flags and branches")
	s.openLearn()
	ts.settle()

	got := labels(&ts.router)
	assert.Contains(t, got, "Lessons")
	assert.Contains(t, got, "Files")
	assert.Contains(t, got, s.explorer.learn.crumbText)
	assert.True(t, slices.ContainsFunc(got, func(l string) bool {
		return len(l) > len("Lesson ") && l[:7] == "Lesson "
	}), "expected Lesson N/M breadcrumb")
	assert.NotContains(t, got, "Outline", "focused Learn header should hide Outline tab")
	assert.NotContains(t, got, "Search", "focused Learn header should hide Search tab")
	assert.False(t, slices.ContainsFunc(got, func(l string) bool {
		return len(l) >= 8 && l[:8] == "Folder: "
	}), "focused Learn header should hide Folder: header")

	// Editor split widens during active lesson.
	assert.GreaterOrEqual(t, s.editorSplit.Ratio, float32(0.62), "active lesson should widen editor split")

	// Register-focused step raises inspectorSplit to collapse lower clutter.
	s.learnLayout.lastTarget = ""
	s.inspectorSplit.Ratio = origInspector
	s.regSplit.dragged = false
	snap := withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.FocusTarget = "registers" })
	s.syncLearnLayout(snap)
	assert.Equal(t, float32(0.72), s.inspectorSplit.Ratio, "registers target should prioritize upper registers")

	// Editor-focused step gives wider editor breathing room.
	snap = withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.FocusTarget = "editor" })
	s.syncLearnLayout(snap)
	assert.GreaterOrEqual(t, s.editorSplit.Ratio, float32(0.72), "editor target should widen editor split")
	assert.Equal(t, origInspector, s.inspectorSplit.Ratio, "non-registers target should restore inspector split")

	// Manual drag override is respected across target switches.
	s.learnLayout.editorDragged = true
	s.editorSplit.Ratio = 0.55
	snap = withLesson(ts.ctrl.Snapshot(), func(a *app.LessonView) { a.FocusTarget = "registers" })
	s.syncLearnLayout(snap)
	assert.Equal(t, float32(0.55), s.editorSplit.Ratio, "manual drag should not be overwritten")

	// Leaving Learn to Files restores non-dragged ratios.
	s.learnLayout.editorDragged = false
	ts.clickLabel("Files", 0)
	ts.settle()
	assert.Equal(t, origEditor, s.editorSplit.Ratio, "editor split should restore after leaving Learn")
	assert.Equal(t, origInspector, s.inspectorSplit.Ratio, "inspector split should restore after leaving Learn")
}

func TestTutorialAnchorConcealmentAndGutterBar(t *testing.T) {
	// Anchor-only comments conceal completely including prefix.
	toks := appendCommentTokens(nil, "# @mov", 10, true)
	require.Len(t, toks, 1)
	assert.Equal(t, uitheme.ScopeHiddenAnchor, toks[0].Scope)
	assert.Equal(t, 10, toks[0].Start)
	assert.Equal(t, 16, toks[0].End)

	// Inline comments keep prose visible and conceal trailing whitespace + @marker.
	comment := "# 7 - 7   @cmp-equal"
	toks = appendCommentTokens(nil, comment, 0, true)
	require.Len(t, toks, 2)
	assert.Equal(t, gvsyntax.Token{Start: 0, End: 7, Scope: uitheme.ScopeComment}, toks[0])
	assert.Equal(t, gvsyntax.Token{Start: 7, End: len(comment), Scope: uitheme.ScopeHiddenAnchor}, toks[1])

	// With conceal disabled, comment remains a single ScopeComment token.
	toks = appendCommentTokens(nil, comment, 0, false)
	require.Len(t, toks, 1)
	assert.Equal(t, gvsyntax.Token{Start: 0, End: len(comment), Scope: uitheme.ScopeComment}, toks[0])

	// Live lesson conceals anchors without mutating buffer text and sets gutter highlight lines.
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	ts.startLesson("first-program", "Your first program")
	origText := s.editor.Text()
	s.openLearn()
	ts.settle()
	assert.True(t, s.concealingAnchors, "active lesson should conceal @anchors by default")
	assert.NotEmpty(t, s.covGutter.tutorialLines, "active lesson should populate CoverageGutter.tutorialLines")
	assert.Equal(t, origText, s.editor.Text(), "buffer text must remain untouched for tutorial.Resolve")

	// Toggle @anchors button reveals them again.
	ts.clickLabel("@anchors", 0)
	ts.settle()
	assert.True(t, s.showTutorialAnchors)
	assert.False(t, s.concealingAnchors)

	// Leaving Learn clears gutter lines and disables concealment.
	ts.clickLabel("Files", 0)
	ts.settle()
	assert.Empty(t, s.covGutter.tutorialLines, "leaving Learn should clear gutter accent bar lines")
	assert.False(t, s.concealingAnchors, "leaving Learn should stop concealing anchors")
}
