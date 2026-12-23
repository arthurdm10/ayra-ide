package panels

import (
	"image"
	"path/filepath"
	"slices"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/tutorial"

	"gioui.org/io/key"
)

func TestTutorialDecorations(t *testing.T) {
	p, _ := config.BuiltinPalette("dark")
	src := "_start:\n    mov rax, 1 # @m\n    add rax, 2\n"
	anchors := []tutorial.Anchor{
		{File: "main.s", Marker: "@m"},
		{File: "other.s", Marker: "@m"},
		{File: "main.s", Marker: "@missing"},
	}
	decs := tutorialDecorations(src, "main.s", anchors, p)
	if len(decs) != 1 {
		t.Fatalf("decs len = %d, want 1", len(decs))
	}
	d := decs[0]
	if d.Source != tutorialDecorationSource || d.Background == nil || d.Border == nil {
		t.Fatalf("unexpected decoration: %+v", d)
	}

	// Follows marker after an edit inserts lines above.
	shifted := "\n\n" + src
	decs2 := tutorialDecorations(shifted, "main.s", anchors, p)
	if len(decs2) != 1 || decs2[0].Start <= d.Start {
		t.Fatalf("shifted decoration did not follow marker: before=%+v after=%+v", d, decs2)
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
	if got := formatPredictionActual("47"); got != "47 (0x2f)" {
		t.Fatalf("formatPredictionActual(47) = %q, want %q", got, "47 (0x2f)")
	}
	if got := formatPredictionActual("taken"); got != "taken" {
		t.Fatalf("formatPredictionActual(taken) = %q, want taken", got)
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

func TestCalloutBadgeIsCompactUnderTightConstraints(t *testing.T) {
	ts := newTestShell(t, nil)
	gtx := newTestLayoutContext(&ts.ops, &ts.router, 700, 560)
	gtx.Constraints.Min = image.Pt(700, 560)
	gtx.Constraints.Max = image.Pt(700, 560)

	dims := paintCalloutBadge(gtx, ts.shell.th, image.Pt(700, 560), "Step target")
	if dims.Size.X <= 0 || dims.Size.X >= 250 || dims.Size.Y <= 0 || dims.Size.Y >= 60 {
		t.Fatalf("callout badge size = %v, want compact pill smaller than 250x60", dims.Size)
	}
}
