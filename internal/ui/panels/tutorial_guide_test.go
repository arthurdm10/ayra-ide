package panels

import (
	"image"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
	"unsafe"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/tutorial"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/textstyle/decoration"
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
	if len(decs) != 1 {
		t.Fatalf("decs len = %d, want 1", len(decs))
	}
	d := decs[0]
	if d.Source != tutorialDecorationSource || d.Background == nil || d.Border == nil {
		t.Fatalf("unexpected decoration: %+v", d)
	}

	// Follows marker after an edit inserts lines above.
	shifted := "\n\n" + src
	decs2 := tutorialDecorations(shifted, "main.s", "gas", anchors, p)
	if len(decs2) != 1 || decs2[0].Start <= d.Start {
		t.Fatalf("shifted decoration did not follow marker: before=%+v after=%+v", d, decs2)
	}

	// The assembler, not the .s extension, says what is a comment.
	separated := "nop; # @m\nmov eax, 1 ; @m\n"
	gas := tutorialDecorations(separated, "main.s", "gas", anchors, p)
	nasm := tutorialDecorations("mov eax, 7 # @m\nmov eax, 1 ; @m\n", "main.s", "nasm", anchors, p)
	if len(gas) != 1 || gas[0].Start != 0 || len(nasm) != 1 || nasm[0].Start != 16 {
		t.Fatalf("decorations = %+v (gas), %+v (nasm), want the first and the second line", gas, nasm)
	}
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
	if s.tutorialPtr.Active != nil {
		t.Fatal("expected nil Active after leaving lesson")
	}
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
	if s.explorer.learn.predErr == "" {
		t.Fatal("expected inline error for abc")
	}
	if p := ts.ctrl.Snapshot().Tutorial.Active.Prediction; p == nil || p.State != app.PredictionAsk {
		t.Fatalf("expected Ask state after bad input, got %+v", p)
	}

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
		if got := formatPrediction(c.value, false); got != c.answer {
			t.Errorf("answer %s is shown as %q, want %q", c.value, got, c.answer)
		}
		if got := formatPrediction(c.value, true); got != c.actual {
			t.Errorf("actual %s is shown as %q, want %q", c.value, got, c.actual)
		}
	}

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
	if got := s.focusedPanel(gtx); got != panelExplorer {
		t.Fatalf("focusedPanel = %v, want panelExplorer", got)
	}
	// Ctrl+F6 cycles from Explorer to Editor.
	ts.press(key.NameF6, key.ModCtrl)
	ts.frame()
	if !ts.focused(s.editor) {
		t.Fatal("Ctrl+F6 from prediction input should focus Editor")
	}
}

// drawnHighlights counts the lesson highlights the editor holds. gvcode offers no
// way to read decorations back, so this reaches into its unexported fields.
func drawnHighlights(t *testing.T, ed *gvcode.Editor) int {
	t.Helper()
	view := reflect.ValueOf(ed).Elem().FieldByName("text")
	if !view.IsValid() || view.IsNil() {
		t.Fatal("gvcode.Editor has no text view: update drawnHighlights")
	}
	field := view.Elem().FieldByName("decorations")
	if !field.IsValid() || field.Type() != reflect.TypeFor[*decoration.DecorationTree]() {
		t.Fatal("gvcode's text view has no decoration tree: update drawnHighlights")
	}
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
		if got := drawnHighlights(t, s.editor); got != n {
			t.Fatalf("%s: %d highlights in the editor, want %d", when, got, n)
		}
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
			if e.activeTab != explorerTabLearn || e.learn.showCatalog {
				t.Errorf("%s, catalog %v: the lesson is not on display", tc.id, catalog)
			}
			if got := ts.ctrl.Snapshot().Tutorial.Active.Step; got != tc.wantStep {
				t.Errorf("%s, catalog %v: step = %d, want %d", tc.id, catalog, got, tc.wantStep)
			}
		}
	}

	ts, _ := newLearnTestShell(t, nil)
	ts.command(app.CmdTutorialNext)
	if ts.shell.explorer.activeTab != explorerTabFiles {
		t.Error("a lesson command without a lesson switched the Explorer tab")
	}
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
	if err := os.WriteFile(mainPath, []byte(edit), 0o644); err != nil {
		t.Fatal(err)
	}
	ts.command(app.CmdTutorialOpen)
	if slices.Contains(labels(&ts.router), "Reset Lesson") {
		t.Fatal("the step is too short to hide the Reset button")
	}

	// Each round but the last hides the confirmation after arming, so none may reset.
	for _, leave := range []func(){
		func() { e.activeTab = explorerTabFiles },
		func() { e.learn.showCatalog = true },
		func() { e.learn.list.ScrollTo(0) },
		func() {},
	} {
		ts.command(app.CmdTutorialReset)
		if !slices.Contains(labels(&ts.router), confirm) {
			t.Fatal("the confirmation is not on screen")
		}
		if got, err := os.ReadFile(mainPath); err != nil || string(got) != edit {
			t.Fatalf("reset without a visible confirmation: %q (%v)", got, err)
		}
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
	if len(before.Breakpoints) != 1 || before.DebugState == app.DebugIdle {
		t.Fatalf("setup: breakpoints %v, debug state %v", before.Breakpoints, before.DebugState)
	}

	ts.clickLabel("Lessons", 0)
	s.explorer.learn.cardBtns[0].Click()
	ts.settle()
	time.Sleep(100 * time.Millisecond) // a reload would run in the background
	ts.settle()
	after := ts.ctrl.Snapshot()
	if s.explorer.learn.showCatalog {
		t.Error("Continue did not return to the lesson")
	}
	if len(after.Breakpoints) != 1 || after.DebugState == app.DebugIdle {
		t.Errorf("Continue reloaded the open lesson: breakpoints %v, debug state %v", after.Breakpoints, after.DebugState)
	}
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
		if badge, highlights := guides(); badge != shown || highlights != shown {
			t.Fatalf("%s: badge = %v, highlights = %v, want both %v", when, badge, highlights, shown)
		}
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
	if !s.disasmFront {
		t.Fatal("a step of a lesson not on display hid the disassembly")
	}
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
	} {
		tut := &app.TutorialState{Active: &app.LessonView{FocusTarget: tc.target}}
		gotPanel, gotLabel, ok := tutorialCalloutTarget(tut)
		if !ok || gotPanel != tc.wantPanel || gotLabel != tc.wantLabel {
			t.Errorf("%q: got (%v, %q, %v), want (%v, %q, true)", tc.target, gotPanel, gotLabel, ok, tc.wantPanel, tc.wantLabel)
		}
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
			t.Fatalf("no Clear button in %q", labels(&ts.router))
		}
		return n.Desc.Bounds
	}

	ts.focus(s.editor)
	without := clearButton() // the first step is about the editor
	ts.ctrl.LessonGoto(1)    // about the console
	ts.focus(s.editor)
	before := clearButton()
	if row := before.Min.Y - without.Min.Y; row <= 0 || row >= 60 {
		t.Errorf("the badge moves the Clear button down by %d, want a compact row of its own", row)
	}
	if len(ts.ctrl.Snapshot().Logs) == 0 {
		t.Fatal("nothing in the console to clear")
	}
	ts.heldFrames = 3
	ts.clickLabel("Clear", 0)
	ts.settle()
	if logs := ts.ctrl.Snapshot().Logs; len(logs) != 0 {
		t.Errorf("Clear did not work while the badge was shown: %q", logs)
	}
	if s.lastPanel != panelConsole {
		t.Fatalf("focused panel = %v, want the console", s.lastPanel)
	}
	if after := clearButton(); after != before {
		t.Errorf("Clear moved from %v to %v when the panel took the focus", before, after)
	}
}
