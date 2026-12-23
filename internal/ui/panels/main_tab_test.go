package panels

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"asm-ide/internal/app"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
)

// openedBinary shows the listing of a small executable in the inspector.
func openedBinary(t *testing.T) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.ctrl.OpenBinary(buildCFGBinary(t))
	waitAnalysis(t, ts.ctrl)
	ts.shell.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	return ts
}

// mainDisasm is openedBinary with the panel moved to the main panel.
func mainDisasm(t *testing.T) *testShell {
	t.Helper()
	ts := openedBinary(t)
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	if !ts.shell.disasmMain || !ts.shell.disasmFront {
		t.Fatal("not moved to the main panel")
	}
	return ts
}

// command runs id as the palette does, and settles it.
func (ts *testShell) command(id app.CommandID) {
	ts.shell.paletteChosen = id
	ts.frame()
	ts.frame()
	ts.frame()
}

func (ts *testShell) settle() {
	for range 4 {
		ts.frame()
	}
}

// clickLabel clicks the middle of the button that holds label, or the point dx to
// the right of that button when dx is not 0.
func (ts *testShell) clickLabel(label string, dx float32) {
	ts.t.Helper()
	nodes := map[input.SemanticID]input.SemanticNode{}
	var target input.SemanticNode
	for _, n := range ts.router.AppendSemantics(nil) {
		nodes[n.ID] = n
		if n.Desc.Label == label {
			target = n
		}
	}
	for target.ID != 0 && target.Desc.Gestures&input.ClickGesture == 0 {
		target = nodes[target.ParentID]
	}
	if target.ID == 0 {
		ts.t.Fatalf("no button %q in %q", label, labels(&ts.router))
	}
	b := target.Desc.Bounds
	at := f32.Pt(float32(b.Min.X+b.Max.X)/2, float32(b.Min.Y+b.Max.Y)/2)
	if dx != 0 {
		at.X = float32(b.Max.X) + dx
	}
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	for range ts.heldFrames {
		ts.frame()
	}
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	for range 3 {
		ts.frame()
	}
}

// tabCloseDx is from the end of a tab's title to the middle of its close button.
const tabCloseDx = 10

func TestMoveDisasmToMainAndBack(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	if s.activeInspectorTab != inspectorTabStack || !ts.focused(&s.mainFocus) {
		t.Fatalf("inspector tab %d, main focused %v", s.activeInspectorTab, ts.focused(&s.mainFocus))
	}
	l := labels(&ts.router)
	if !slices.Contains(l, "Disassembly") || !slices.Contains(l, "Dock") || slices.Contains(l, "Disasm") {
		t.Fatalf("labels %q", l)
	}
	ts.command(app.CmdToggleDisasmMain)
	if s.disasmMain || s.disasmFront || s.activeInspectorTab != inspectorTabDisasm || !ts.focused(&s.subFocus) {
		t.Fatalf("after docking: main %v front %v tab %d focused %v", s.disasmMain, s.disasmFront, s.activeInspectorTab, ts.focused(&s.subFocus))
	}
	if l := labels(&ts.router); !slices.Contains(l, "Open in main") || slices.Contains(l, "Disassembly") {
		t.Fatalf("labels %q", l)
	}
}

func TestMoveKeepsOtherInspectorTab(t *testing.T) {
	ts := openedBinary(t)
	ts.shell.activeInspectorTab = inspectorTabMemory
	ts.command(app.CmdToggleDisasmMain)
	if !ts.shell.disasmFront || ts.shell.activeInspectorTab != inspectorTabMemory {
		t.Fatalf("front %v, inspector tab %d", ts.shell.disasmFront, ts.shell.activeInspectorTab)
	}
}

func TestMoveKeepsStaticState(t *testing.T) {
	ts := openedBinary(t)
	s := ts.shell
	ts.ctrl.SelectInsn(5)
	s.showBinaryView(ts.ctrl.Snapshot().Analysis, viewSymbols)
	ts.frame()
	for range 2 { // to the main panel, then back
		ts.command(app.CmdToggleDisasmMain)
		if sel := ts.ctrl.Snapshot().Analysis.Selected; sel != 5 || s.binaryView != viewSymbols {
			t.Fatalf("main %v: selected %d, view %d", s.disasmMain, sel, s.binaryView)
		}
	}
}

func TestMoveKeepsLiveState(t *testing.T) {
	ts := liveShell(t)
	s := ts.shell
	s.disasmList.ScrollTo(6)
	ts.frame()
	selectLive(t, ts, 0x401007)
	for range 2 {
		ts.command(app.CmdToggleDisasmMain)
		wantLive(t, ts, 0x401007)
		if n := s.disasmList.Position; n.First != 6 {
			t.Fatalf("scrolled to %+v", n)
		}
	}
	// The live rows and arrows work in the main panel too.
	ts.command(app.CmdToggleDisasmMain)
	selectLive(t, ts, 0x401009)
	ts.press(key.NameDownArrow, 0)
	wantLive(t, ts, 0x40100a)
}

func TestMoveFromEmptyState(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.command(app.CmdToggleDisasmMain)
	if !ts.shell.disasmFront || !slices.Contains(labels(&ts.router), "Build, debug or open a binary to view disassembly.") {
		t.Fatalf("front %v, labels %q", ts.shell.disasmFront, labels(&ts.router))
	}
}

func TestTabCloseDocksOnce(t *testing.T) {
	for name, dock := range map[string]func(*testShell){
		"tab":    func(ts *testShell) { ts.clickLabel("Disassembly", tabCloseDx) },
		"button": func(ts *testShell) { ts.clickLabel("Dock", 0) },
	} {
		t.Run(name, func(t *testing.T) {
			ts := mainDisasm(t)
			tabs := len(ts.ctrl.Snapshot().Tabs)
			dock(ts)
			snap := ts.ctrl.Snapshot()
			if ts.shell.disasmMain || ts.shell.activeInspectorTab != inspectorTabDisasm || len(snap.Tabs) != tabs || snap.Analysis.Listing == nil {
				t.Fatalf("main %v, tab %d, %d source tabs", ts.shell.disasmMain, ts.shell.activeInspectorTab, len(snap.Tabs))
			}
			ts.ctrl.SelectInsn(1)
			ts.frame()
			ts.press(key.NameDownArrow, 0)
			if sel := ts.ctrl.Snapshot().Analysis.Selected; sel != 2 {
				t.Fatalf("Down moved the selection from 1 to %d", sel)
			}
		})
	}
}

func TestDisasmTabClick(t *testing.T) {
	for _, view := range []binaryView{viewListing, viewGraph} {
		ts := mainDisasm(t)
		s := ts.shell
		want := event.Tag(&s.mainFocus)
		if view == viewGraph {
			ts.command(app.CmdBinaryGraph)
			waitGraph(t, ts.ctrl)
			want = &s.cfg.tag
		}
		active := ts.ctrl.Snapshot().ActiveTabID
		s.disasmFront = false
		ts.focus(s.editor)
		ts.clickLabel("Disassembly", 0)
		if !s.disasmFront || ts.ctrl.Snapshot().ActiveTabID != active || !ts.focused(want) {
			t.Fatalf("view %d: front %v, focused %v", view, s.disasmFront, ts.focused(want))
		}
	}
}

func TestLeavingGraphKeepsFocus(t *testing.T) {
	for name, leave := range map[string]func(*testShell){
		"Escape":  func(ts *testShell) { ts.press(key.NameEscape, 0) },
		"Callers": func(ts *testShell) { ts.shell.cfg.btnCallers.Click(); ts.frame() },
	} {
		t.Run(name, func(t *testing.T) {
			ts := mainDisasm(t)
			ts.command(app.CmdBinaryGraph)
			waitGraph(t, ts.ctrl)
			ts.frame()
			leave(ts)
			ts.frame()
			ts.frame()
			if s := ts.shell; s.binaryView == viewGraph || !s.disasmFront || !ts.focused(&s.mainFocus) {
				t.Fatalf("view %d, front %v, focused %v", s.binaryView, s.disasmFront, ts.focused(&s.mainFocus))
			}
		})
	}
}

func TestEntryPointsFollowLocation(t *testing.T) {
	for _, inMain := range []bool{false, true} {
		ts := openedBinary(t)
		s := ts.shell
		panel := event.Tag(&s.subFocus)
		if inMain {
			ts.command(app.CmdToggleDisasmMain)
			panel = &s.mainFocus
		}
		for _, c := range []struct {
			id  app.CommandID
			tag event.Tag
		}{
			{app.CmdFocusDisassembly, panel},
			{app.CmdBinaryGoto, &s.gotoInput},
			{app.CmdBinarySearch, &s.binaryFilter},
			{app.CmdBinaryGraph, &s.cfg.tag},
			{app.CmdOpenBinary, nil},
		} {
			s.disasmFront = false
			s.activeInspectorTab = inspectorTabStack
			ts.focus(s.editor)
			ts.command(c.id)
			if !s.disasmVisible() || s.disasmMain != inMain || (c.tag != nil && !ts.focused(c.tag)) {
				t.Errorf("main %v, %s: visible %v, main %v, focused %v", inMain, c.id, s.disasmVisible(), s.disasmMain, c.tag != nil && ts.focused(c.tag))
			}
		}
	}
}

func TestMainDisasmFocus(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	for i, tag := range []event.Tag{&s.regFocus, &s.subFocus, &s.consoleFocus, &s.explorerFocus, &s.mainFocus} {
		ts.press(key.NameF6, key.ModCtrl)
		ts.frame()
		if !ts.focused(tag) {
			t.Fatalf("Ctrl+F6 number %d went elsewhere", i+1)
		}
	}
	d := ts.ctrl.Snapshot().Analysis.Listing
	ts.ctrl.SelectInsn(insnWith(t, d, "call") - 1)
	ts.frame()
	ts.press(key.NameDownArrow, 0)
	from := ts.ctrl.Snapshot().Analysis.Selected
	if from != insnWith(t, d, "call") {
		t.Fatalf("Down selected %d", from)
	}
	ts.press(key.NameReturn, 0)
	ts.frame()
	if to := ts.ctrl.Snapshot().Analysis.Selected; to == from {
		t.Fatal("Enter did not follow the call")
	}
}

func TestMainDisasmPanelKeys(t *testing.T) {
	ts := presetShell(t, "gdb")
	s := ts.shell
	s.activeInspectorTab = inspectorTabDisasm
	startStoppedWithRichSnap(t, ts, liveSnap(0x401005))
	ts.command(app.CmdToggleDisasmMain)
	n := ts.dbg.steps.Load()
	ts.press("I", 0)
	waitUntilTrue(t, "a step from the main panel", func() bool { ts.frame(); return ts.dbg.steps.Load() == n+1 })

	ts.shell.focusPanel(newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h), panelEditor)
	pushStop(t, ts, liveSnap(0x401000), len(ts.ctrl.Snapshot().History)+1)
	ts.h = 400
	ts.frame()
	ts.frame()
	before := s.disasmList.Position.First
	ts.press(key.NamePageDown, 0)
	ts.frame()
	if s.disasmList.Position.First <= before {
		t.Fatal("PgDn did not scroll the live window")
	}
}

func TestGraphInMain(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	s.disasmFront = false
	ts.frame()
	if ts.ctrl.Snapshot().Analysis.Graph != nil {
		t.Fatal("graph kept behind the source")
	}
	s.disasmFront = true
	ts.frame()
	waitGraph(t, ts.ctrl)
	for _, end := range []func(){
		ts.startDebugSession,
		func() { ts.ctrl.StopDebug(); ts.command(app.CmdCloseBinary) },
	} {
		end()
		ts.settle()
		if !s.disasmMain || !s.disasmFront || !ts.focused(&s.mainFocus) {
			t.Fatalf("main %v front %v focused %v", s.disasmMain, s.disasmFront, ts.focused(&s.mainFocus))
		}
	}
}

func TestShowingDisasmClosesFindBar(t *testing.T) {
	ts := openedBinary(t)
	ts.shell.findBar.OpenFind("x")
	ts.frame()
	ts.command(app.CmdToggleDisasmMain)
	if ts.shell.findBar.Open() {
		t.Fatal("the find bar stays open behind the disassembly")
	}
}

// The tab is last in the strip, so with many files it starts off screen.
func TestDisasmTabScrollsIntoView(t *testing.T) {
	ts := openedBinary(t)
	for range 30 {
		ts.ctrl.NewScratchTab("")
	}
	ts.w, ts.h = 900, 650
	ts.frame()
	ts.command(app.CmdToggleDisasmMain)
	if !slices.Contains(labels(&ts.router), "Disassembly") {
		t.Fatal("the Disassembly tab is off screen")
	}
}

// workspaceDisasm has a.s (active) and b.s open, and the disassembly in front.
func workspaceDisasm(t *testing.T) (*testShell, string) {
	t.Helper()
	ts := openedBinary(t)
	dir := t.TempDir()
	for _, name := range []string{"a.s", "b.s"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(".globl _start\n_start:\n\tnop\n\tnop\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ts.ctrl.OpenFolder(dir)
	waitUntilTrue(t, "folder open", func() bool { ts.frame(); return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	for _, tab := range ts.ctrl.Snapshot().Tabs {
		ts.ctrl.CloseTab(tab.ID)
	}
	for _, name := range []string{"b.s", "a.s"} {
		if err := ts.ctrl.OpenFile(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, tab := range ts.ctrl.Snapshot().Tabs {
		if tab.ID != "a.s" && tab.ID != "b.s" {
			ts.ctrl.CloseTab(tab.ID)
		}
	}
	ts.frame()
	ts.command(app.CmdToggleDisasmMain)
	if snap := ts.ctrl.Snapshot(); len(snap.Tabs) != 2 || snap.ActiveTabID != "a.s" || !ts.shell.disasmFront {
		t.Fatalf("tabs %+v, active %q, front %v", snap.Tabs, snap.ActiveTabID, ts.shell.disasmFront)
	}
	return ts, dir
}

func TestSourceComesToFront(t *testing.T) {
	for name, act := range map[string]func(*testing.T, *testShell){
		"active tab":             func(_ *testing.T, ts *testShell) { ts.clickLabel("a.s", 0) },
		"other tab":              func(_ *testing.T, ts *testShell) { ts.clickLabel("b.s", 0) },
		"explorer, active file":  func(_ *testing.T, ts *testShell) { ts.shell.explorer.rowBtns["a.s"].Click() },
		"explorer, other file":   func(_ *testing.T, ts *testShell) { ts.shell.explorer.rowBtns["b.s"].Click() },
		"new tab":                func(_ *testing.T, ts *testShell) { ts.command(app.CmdTabNew) },
		"new scratchpad":         func(_ *testing.T, ts *testShell) { ts.command(app.CmdNewScratchpad) },
		"location, active file":  func(_ *testing.T, ts *testShell) { ts.ctrl.RevealLocation("a.s", 3, 1) },
		"location, another file": func(_ *testing.T, ts *testShell) { ts.ctrl.RevealLocation("b.s", 3, 1) },
		"new file": func(_ *testing.T, ts *testShell) {
			e := ts.shell.explorer
			e.RequestNewFile(ts.ctrl.Snapshot())
			e.submitPrompt(ts.ctrl, "c.s")
		},
	} {
		t.Run(name, func(t *testing.T) {
			ts, _ := workspaceDisasm(t)
			act(t, ts)
			for range 4 {
				ts.frame()
			}
			if s := ts.shell; s.disasmFront || !s.disasmMain {
				t.Fatalf("front %v, main %v", s.disasmFront, s.disasmMain)
			}
			if ts.focused(&ts.shell.mainFocus) {
				t.Fatal("focus stays on the hidden disassembly")
			}
		})
	}
}

func TestRevealBehindDisasmReachesEditor(t *testing.T) {
	ts, _ := workspaceDisasm(t)
	ts.ctrl.RevealLocation("a.s", 3, 1)
	for range 4 {
		ts.frame()
	}
	if line, _ := ts.shell.editor.CaretPos(); line != 2 || !ts.focused(ts.shell.editor) {
		t.Fatalf("caret line %d, editor focused %v", line, ts.focused(ts.shell.editor))
	}
}

func TestDisasmStaysInFront(t *testing.T) {
	for name, act := range map[string]func(*testing.T, *testShell, string){
		"stop in another file": func(t *testing.T, ts *testShell, dir string) {
			ts.startDebugSession()
			snap := liveSnap(0x401005)
			snap.File, snap.Line = filepath.Join(dir, "b.s"), 3
			pushStop(t, ts, snap, len(ts.ctrl.Snapshot().History)+1)
			waitUntilTrue(t, "b.s active", func() bool { ts.frame(); return ts.ctrl.Snapshot().ActiveTabID == "b.s" })
		},
		"background tab closed": func(_ *testing.T, ts *testShell, _ string) { ts.clickLabel("b.s", tabCloseDx) },
		"active tab closed":     func(_ *testing.T, ts *testShell, _ string) { ts.clickLabel("a.s", tabCloseDx) },
		"file renamed": func(t *testing.T, ts *testShell, _ string) {
			if err := ts.ctrl.RenameFile("a.s", "c.s"); err != nil {
				t.Fatal(err)
			}
		},
		"build": func(_ *testing.T, ts *testShell, _ string) { ts.ctrl.RunBuildAndExec(ts.shell.editor.Text()) },
		"binary from the explorer": func(t *testing.T, ts *testShell, dir string) {
			exe, err := os.ReadFile(ts.ctrl.Snapshot().Analysis.Path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "prog"), exe, 0o600); err != nil {
				t.Fatal(err)
			}
			ts.command(app.CmdRefreshWorkspace)
			waitUntilTrue(t, "prog listed", func() bool { ts.frame(); return ts.shell.explorer.rowBtns["prog"] != nil })
			ts.shell.explorer.rowBtns["prog"].Click()
			ts.frame()
			waitAnalysis(t, ts.ctrl)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ts, dir := workspaceDisasm(t)
			act(t, ts, dir)
			for range 4 {
				ts.frame()
			}
			if !ts.shell.disasmFront {
				t.Fatal("the source came to the front")
			}
		})
	}
}

func TestLessonStepAndFront(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorer.OpenLearn()
	ts.command(app.CmdToggleDisasmMain)
	ts.ctrl.StartLesson("first-steps", "first-program", "gas")
	step := func(n int) {
		t.Helper()
		waitUntilTrue(t, "lesson step", func() bool {
			ts.frame()
			tut := ts.ctrl.Snapshot().Tutorial
			return tut.Active != nil && tut.Active.Step == n
		})
		ts.frame()
	}
	step(0) // its target is the editor
	if s.disasmFront {
		t.Fatal("a step about the editor leaves it hidden")
	}
	ts.command(app.CmdFocusDisassembly)
	if !s.disasmFront {
		t.Fatal("the same step hides the disassembly again")
	}
	ts.ctrl.LessonGoto(1) // the console
	step(1)
	if !s.disasmFront {
		t.Fatal("a step about the console hides the disassembly")
	}

	ts.ctrl.LessonGoto(0)
	step(0)
	ts.command(app.CmdFocusDisassembly)
	s.explorer.activeTab = explorerTabFiles
	ts.settle()
	s.explorer.OpenLearn()
	ts.settle()
	if !s.disasmFront {
		t.Fatal("coming back to the Learn tab hides the disassembly")
	}
	s.explorer.activeTab = explorerTabFiles
	ts.ctrl.OpenFolder(t.TempDir())
	waitUntilTrue(t, "left lesson", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().Tutorial.Active == nil
	})
	ts.frame()
	s.explorer.OpenLearn()
	ts.ctrl.StartLesson("first-steps", "first-program", "gas")
	step(0)
	if s.disasmFront {
		t.Fatal("a lesson opened again leaves the editor hidden")
	}
}

// Another lesson opened meanwhile makes the first one new again, even if the Learn
// tab never showed the other.
func TestLessonOpenedAgainShowsSource(t *testing.T) {
	ts, _ := newLearnTestShell(t, nil)
	s := ts.shell
	s.explorer.OpenLearn()
	ts.command(app.CmdToggleDisasmMain)
	ts.startLesson("first-program", "Your first program") // step 0 is about the editor
	ts.command(app.CmdFocusDisassembly)
	s.explorer.activeTab = explorerTabFiles
	ts.startLesson("flags-branches", "Flags and branches")
	ts.startLesson("first-program", "Your first program")
	if !s.disasmFront {
		t.Fatal("a lesson not on display hid the disassembly")
	}
	s.explorer.OpenLearn()
	ts.settle()
	if s.disasmFront {
		t.Fatal("the lesson opened again leaves the editor hidden")
	}
}

// A reveal in a file that could not be opened is never applied. It must not
// send the user back to the source each time the disassembly is shown.
func TestOldRevealDoesNotBounce(t *testing.T) {
	ts := openedBinary(t)
	ts.ctrl.RevealLocation("missing.s", 1, 1)
	ts.frame()
	if snap := ts.ctrl.Snapshot(); snap.Reveal.Seq == ts.shell.revealSeq {
		t.Skip("the reveal was applied or dropped")
	}
	ts.command(app.CmdToggleDisasmMain)
	for range 3 {
		ts.frame()
	}
	if !ts.shell.disasmFront {
		t.Fatal("an old reveal brought the source back")
	}
}

func TestShowSourceWhenDocked(t *testing.T) {
	ts, _ := workspaceDisasm(t)
	ts.command(app.CmdToggleDisasmMain)
	ts.focus(ts.shell.editor)
	ts.command(app.CmdFind)
	in := &ts.shell.findBar.findInput
	if !ts.focused(in) {
		t.Fatal("find bar not focused")
	}
	ts.press(key.NameTab, key.ModCtrl)
	ts.frame()
	if ts.shell.focusEditor || !ts.focused(in) {
		t.Fatal("Ctrl+Tab took the focus from the find bar")
	}
}

func TestTabCyclingIncludesDisasm(t *testing.T) {
	ts, _ := workspaceDisasm(t) // the strip is b.s, a.s, Disassembly
	at := func() string {
		if ts.shell.disasmFront {
			return "disassembly"
		}
		return ts.ctrl.Snapshot().ActiveTabID
	}
	for _, c := range []struct {
		mods key.Modifiers
		want []string
	}{
		{key.ModCtrl, []string{"b.s", "a.s", "disassembly", "b.s"}},
		{key.ModCtrl | key.ModShift, []string{"disassembly", "a.s", "b.s", "disassembly"}},
	} {
		for i, want := range c.want {
			ts.press(key.NameTab, c.mods)
			ts.frame()
			ts.frame()
			if got := at(); got != want {
				t.Fatalf("%v press %d: %s, want %s", c.mods, i+1, got, want)
			}
		}
	}
	if !ts.focused(&ts.shell.mainFocus) {
		t.Fatal("cycling to the disassembly does not focus it")
	}
}

func TestCtrlWDocks(t *testing.T) {
	ts, _ := workspaceDisasm(t)
	ts.press("W", key.ModCtrl)
	ts.frame()
	if n := len(ts.ctrl.Snapshot().Tabs); ts.shell.disasmMain || n != 2 {
		t.Fatalf("main %v, %d source tabs", ts.shell.disasmMain, n)
	}
	ts.command(app.CmdToggleDisasmMain)
	ts.clickLabel("a.s", 0)
	ts.press("W", key.ModCtrl)
	ts.frame()
	if n := len(ts.ctrl.Snapshot().Tabs); !ts.shell.disasmMain || n != 1 {
		t.Fatalf("source in front: main %v, %d source tabs", ts.shell.disasmMain, n)
	}
}

func TestEscapeInMainDisasm(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	escape := func() { ts.press(key.NameEscape, 0); ts.frame(); ts.frame() }

	ts.focus(&s.regFocus)
	escape()
	if !s.disasmFront || !ts.focused(&s.cfg.tag) {
		t.Fatalf("from Registers: front %v, graph focused %v", s.disasmFront, ts.focused(&s.cfg.tag))
	}
	s.palette.Open()
	ts.frame()
	escape()
	if s.palette.IsOpen() || s.binaryView != viewGraph {
		t.Fatalf("palette open %v, view %d", s.palette.IsOpen(), s.binaryView)
	}
	escape()
	if s.binaryView != viewListing || !s.disasmFront || !ts.focused(&s.mainFocus) {
		t.Fatalf("from the graph: view %d, front %v", s.binaryView, s.disasmFront)
	}
	escape()
	if s.disasmFront || !s.disasmMain || !ts.focused(s.editor) {
		t.Fatalf("from the listing: front %v, main %v, editor focused %v", s.disasmFront, s.disasmMain, ts.focused(s.editor))
	}
}

// Open in main takes room from the inspector's strip when Disasm is chosen.
func TestActiveInspectorTabStaysVisible(t *testing.T) {
	for _, w := range []int{900, 1280} {
		ts := newTestShell(t, nil)
		ts.w, ts.h = w, 650
		ts.frame()
		ts.shell.activeInspectorTab = inspectorTabDisasm
		for range 4 {
			ts.frame()
		}
		pos := ts.shell.inspectorTabs.Position
		i := int(inspectorTabDisasm)
		if i < pos.First || i >= pos.First+pos.Count || (i == pos.First+pos.Count-1 && pos.OffsetLast < 0) {
			t.Errorf("%d px: the Disasm tab is cut or off screen: %+v", w, pos)
		}
	}
}

// What had the focus in the panel can go away with the binary, or when a
// session replaces it. The keyboard must stay in the panel.
func TestFocusSurvivesContentChange(t *testing.T) {
	starts := map[string]func(*testing.T, *testShell){
		"graph":  func(t *testing.T, ts *testShell) { ts.command(app.CmdBinaryGraph); waitGraph(t, ts.ctrl) },
		"search": func(_ *testing.T, ts *testShell) { ts.command(app.CmdBinarySearch) },
		"goto":   func(_ *testing.T, ts *testShell) { ts.command(app.CmdBinaryGoto) },
	}
	changes := map[string]func(*testing.T, *testShell){
		"session": func(t *testing.T, ts *testShell) { startStoppedWithRichSnap(t, ts, liveSnap(0x401005)) },
		"closed":  func(_ *testing.T, ts *testShell) { ts.ctrl.CloseBinary() },
		"palette": func(_ *testing.T, ts *testShell) { ts.command(app.CmdCloseBinary) },
		"button":  func(_ *testing.T, ts *testShell) { ts.shell.btnCloseBinary.Click() },
	}
	for name, start := range starts {
		for end, change := range changes {
			for _, inMain := range []bool{true, false} {
				if end == "palette" && !inMain {
					continue // the palette hands the focus to the source
				}
				t.Run(fmt.Sprintf("%s/%s/main=%v", name, end, inMain), func(t *testing.T) {
					ts := mainDisasm(t)
					if !inMain {
						ts.command(app.CmdToggleDisasmMain)
					}
					start(t, ts)
					ts.settle()
					change(t, ts)
					ts.settle()
					if !ts.focused(ts.shell.disasmTag()) {
						t.Fatal("focus lost")
					}
					if end == "session" {
						ts.press(key.NameDownArrow, 0)
						ts.settle()
						wantLive(t, ts, 0x401006)
					}
				})
			}
		}
	}
}

// The graph takes the keyboard back when the session that hid it ends.
func TestGraphRegainsFocus(t *testing.T) {
	ts := mainDisasm(t)
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	startStoppedWithRichSnap(t, ts, liveSnap(0x401005))
	ts.settle()
	ts.ctrl.StopDebug()
	waitUntilTrue(t, "session over", func() bool { return ts.ctrl.Snapshot().DebugState == app.DebugIdle })
	ts.settle()
	if !ts.shell.cfg.active || !ts.focused(&ts.shell.cfg.tag) {
		t.Fatalf("graph shown %v, focused %v", ts.shell.cfg.active, ts.focused(&ts.shell.cfg.tag))
	}
}

func TestWorkspaceSearchIgnoresHiddenSelection(t *testing.T) {
	ts := mainDisasm(t)
	ts.shell.editor.SetCaret(0, 5)
	if singleLineSelection(ts.shell.editor) == "" {
		t.Fatal("nothing selected in the source")
	}
	ts.command(app.CmdWorkspaceSearch)
	if got := ts.shell.explorer.searchInput.Text(); got != "" {
		t.Fatalf("search seeded with %q from the hidden source", got)
	}
}

// Focus moves in the frame after the graph went away, so that frame must come
// without the user doing anything.
func TestContentChangeRequestsFrame(t *testing.T) {
	ts := mainDisasm(t)
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	ts.settle()
	ts.router.WakeupTime() // reading it clears earlier requests
	ts.ctrl.CloseBinary()
	ts.frame()
	if _, ok := ts.router.WakeupTime(); !ok {
		t.Fatal("no frame requested")
	}
	ts.frame()
	ts.router.WakeupTime()
	ts.settle()
	if _, ok := ts.router.WakeupTime(); ok {
		t.Fatal("still redrawing")
	}
}

func TestOpenBinaryButton(t *testing.T) {
	const label = "Open Binary…"
	exe := buildCFGBinary(t)
	for _, inMain := range []bool{false, true} {
		for held := range 4 { // frames between press and release
			ts := newTestShell(t, nil)
			ts.shell.explorer.pickFile = func(context.Context, string) (string, error) { return exe, nil }
			ts.shell.activeInspectorTab = inspectorTabDisasm
			if inMain {
				ts.command(app.CmdToggleDisasmMain)
			}
			ts.settle()
			ts.heldFrames = held
			ts.clickLabel(label, 0)
			waitUntilTrue(t, "picked file listed", func() bool {
				ts.frame()
				a := ts.ctrl.Snapshot().Analysis
				return a.Opened && a.Path == exe && a.Listing != nil
			})
			ts.settle()
			if s := ts.shell; s.explorer.mode != explorerModeNone || !s.disasmVisible() || !ts.focused(s.disasmTag()) {
				t.Errorf("main %v, held %d: mode %v, disassembly focused %v", inMain, held, s.explorer.mode, ts.focused(s.disasmTag()))
			}
		}
	}

	ts := openedBinary(t)
	shown := func() bool {
		ts.settle()
		return slices.Contains(labels(&ts.router), label)
	}
	if shown() {
		t.Error("shown beside Debug Binary")
	}
	ts.command(app.CmdCloseBinary)
	if !shown() {
		t.Error("not back after closing the binary")
	}
	startStoppedWithRichSnap(t, ts, liveSnap(0x401005))
	if shown() {
		t.Error("shown during a session")
	}
}

// The listing of the user's own build has room for the button, which an opened
// binary uses for Debug Binary.
func TestOpenBinaryButtonBesideBuild(t *testing.T) {
	ts := newTestShell(t, nil)
	for _, opened := range []bool{false, true} {
		snap := testStaticSnapshot(testListing(3))
		snap.Analysis.Opened = opened
		var ops op.Ops
		var router input.Router
		ts.shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 330, 600), snap)
		router.Frame(&ops)
		if got := slices.Contains(labels(&router), "Open Binary…"); got == opened {
			t.Errorf("opened %v: button shown %v", opened, got)
		}
	}
}

func TestOpenBinaryPickerOutcomes(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		mode explorerMode
	}{
		"canceled":  {errPickerCanceled, explorerModeNone},
		"no dialog": {errors.New("no dialog program"), explorerModeOpenBinary},
	} {
		for held := range 4 {
			ts := newTestShell(t, nil)
			ts.shell.explorer.pickFile = func(context.Context, string) (string, error) { return "", c.err }
			ts.shell.activeInspectorTab = inspectorTabDisasm
			ts.settle()
			ts.heldFrames = held
			ts.clickLabel("Open Binary…", 0)
			waitUntilTrue(t, "dialog over", func() bool { return !ts.shell.explorer.pickerBusy.Load() })
			ts.settle()
			e := ts.shell.explorer
			asking := c.mode != explorerModeNone
			if e.mode != c.mode || ts.focused(&e.input) != asking || (e.inlineErr != "") != asking {
				t.Errorf("%s, held %d: mode %v, path field focused %v, error %q", name, held, e.mode, ts.focused(&e.input), e.inlineErr)
			}
		}
	}
}

// The dialog starts in the open folder.
func TestOpenBinaryPickerStartsInWorkspace(t *testing.T) {
	ts := newTestShell(t, nil)
	root := t.TempDir()
	ts.ctrl.OpenFolder(root)
	waitUntilTrue(t, "folder open", func() bool { return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	got := make(chan string, 1)
	ts.shell.explorer.pickFile = func(_ context.Context, dir string) (string, error) {
		got <- dir
		return "", errPickerCanceled
	}
	ts.command(app.CmdOpenBinary)
	if dir := <-got; dir != ts.ctrl.Snapshot().WorkspaceRoot {
		t.Fatalf("starts in %q, want %q", dir, root)
	}
}

func TestPickerArgs(t *testing.T) {
	for _, c := range []struct {
		tool, dir string
		file      bool
		want      []string
	}{
		{"zenity", "", false, []string{"--file-selection", "--title=Open Workspace Folder", "--directory"}},
		{"zenity", "", true, []string{"--file-selection", "--title=Open Binary"}},
		{"zenity", "/w", true, []string{"--file-selection", "--title=Open Binary", "--filename=/w/"}},
		{"kdialog", "", false, []string{"--title", "Open Workspace Folder", "--getexistingdirectory", "."}},
		{"kdialog", "/w", true, []string{"--title", "Open Binary", "--getopenfilename", "/w"}},
	} {
		if got := pickerArgs(c.tool, c.dir, c.file); !slices.Equal(got, c.want) {
			t.Errorf("%s %q file %v: %q, want %q", c.tool, c.dir, c.file, got, c.want)
		}
	}
}
