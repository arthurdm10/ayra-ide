package panels

import (
	"slices"
	"testing"

	"asm-ide/internal/app"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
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
	click(&ts.router, at)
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
		if n := s.disasmList.Position; s.disasmMain && n.First > 6 {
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
	for name, end := range map[string]func(){
		"debug session": ts.startDebugSession,
		"closed binary": func() { ts.ctrl.StopDebug(); ts.command(app.CmdCloseBinary) },
	} {
		end()
		ts.frame()
		ts.command(app.CmdFocusDisassembly)
		if !s.disasmMain || !s.disasmFront || !ts.focused(&s.mainFocus) {
			t.Fatalf("%s: main %v front %v focused %v", name, s.disasmMain, s.disasmFront, ts.focused(&s.mainFocus))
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
