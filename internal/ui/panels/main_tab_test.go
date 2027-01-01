package panels

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openedBinary shows the listing of a small executable in the inspector.
func openedBinary(t testing.TB) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	ts.ctrl.OpenBinary(buildCFGBinary(t))
	waitAnalysis(t, ts.ctrl)
	ts.shell.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	return ts
}

// mainDisasm is openedBinary with the panel moved to the main panel.
func mainDisasm(t testing.TB) *testShell {
	t.Helper()
	ts := openedBinary(t)
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	require.True(t, ts.shell.disasmMain, "not moved to the main panel")
	require.True(t, ts.shell.disasmFront, "not moved to the main panel")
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
		require.FailNow(ts.t, fmt.Sprintf("no button %q in %q", label, labels(&ts.router)))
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
	require.Equal(t, inspectorTabStack, s.activeInspectorTab)
	require.True(t, ts.focused(&s.mainFocus), "main focused")
	l := labels(&ts.router)
	require.Contains(t, l, "Disassembly")
	require.Contains(t, l, "Dock")
	require.NotContains(t, l, "Disasm")
	ts.command(app.CmdToggleDisasmMain)
	require.False(t, s.disasmMain, "after docking: main")
	require.False(t, s.disasmFront, "after docking: front")
	require.Equal(t, inspectorTabDisasm, s.activeInspectorTab, "after docking: tab")
	require.True(t, ts.focused(&s.subFocus), "after docking: focused")
	docked := labels(&ts.router)
	require.Contains(t, docked, "Open in main")
	require.NotContains(t, docked, "Disassembly")
}

func TestMoveKeepsOtherInspectorTab(t *testing.T) {
	ts := openedBinary(t)
	ts.shell.activeInspectorTab = inspectorTabMemory
	ts.command(app.CmdToggleDisasmMain)
	require.True(t, ts.shell.disasmFront, "front %v, inspector tab %d", ts.shell.disasmFront, ts.shell.activeInspectorTab)
	require.Equal(t, inspectorTabMemory, ts.shell.activeInspectorTab, "front %v, inspector tab %d", ts.shell.disasmFront, ts.shell.activeInspectorTab)
}

func TestMoveKeepsStaticState(t *testing.T) {
	ts := openedBinary(t)
	s := ts.shell
	ts.ctrl.SelectInsn(5)
	s.showBinaryView(ts.ctrl.Snapshot().Analysis, viewSymbols)
	ts.frame()
	for range 2 { // to the main panel, then back
		ts.command(app.CmdToggleDisasmMain)
		require.Equal(t, 5, ts.ctrl.Snapshot().Analysis.Selected, "main %v: selected", s.disasmMain)
		require.Equal(t, viewSymbols, s.binaryView, "main %v: view", s.disasmMain)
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
		n := s.disasmList.Position
		require.Equal(t, 6, n.First, "scrolled to %+v", n)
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
	require.True(t, ts.shell.disasmFront, "disasm front")
	require.Contains(t, labels(&ts.router), "Build, debug or open a binary to view disassembly.")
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
			require.False(t, ts.shell.disasmMain, "main %v, tab %d, %d source tabs", ts.shell.disasmMain, ts.shell.activeInspectorTab, len(snap.Tabs))
			require.Equal(t, inspectorTabDisasm, ts.shell.activeInspectorTab, "main %v, tab %d, %d source tabs", ts.shell.disasmMain, ts.shell.activeInspectorTab, len(snap.Tabs))
			require.Len(t, snap.Tabs, tabs, "main %v, tab %d, %d source tabs", ts.shell.disasmMain, ts.shell.activeInspectorTab, len(snap.Tabs))
			require.NotNil(t, snap.Analysis.Listing, "main %v, tab %d, %d source tabs", ts.shell.disasmMain, ts.shell.activeInspectorTab, len(snap.Tabs))
			ts.ctrl.SelectInsn(1)
			ts.frame()
			ts.press(key.NameDownArrow, 0)
			require.Equal(t, 2, ts.ctrl.Snapshot().Analysis.Selected, "Down moved the selection from 1")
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
		require.True(t, s.disasmFront, "view %d: front", view)
		require.Equal(t, active, ts.ctrl.Snapshot().ActiveTabID, "view %d: active tab", view)
		require.True(t, ts.focused(want), "view %d: focused", view)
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
			require.NotEqual(t, viewGraph, ts.shell.binaryView)
			require.True(t, ts.shell.disasmFront, "disasm front")
			require.True(t, ts.focused(&ts.shell.mainFocus), "main focused")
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
			assert.True(t, s.disasmVisible(), "main %v, %s: visible", inMain, c.id)
			assert.Equal(t, inMain, s.disasmMain, "main %v, %s: main", inMain, c.id)
			assert.False(t, c.tag != nil && !ts.focused(c.tag), "main %v, %s: not focused", inMain, c.id)
		}
	}
}

func TestMainDisasmFocus(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	// With Binary Context active, Ctrl+F6 skips the unrendered lower CPU inspector.
	for i, tag := range []event.Tag{&s.regFocus, &s.consoleFocus, &s.explorerFocus, &s.mainFocus} {
		ts.press(key.NameF6, key.ModCtrl)
		ts.frame()
		require.True(t, ts.focused(tag), "Binary Context Ctrl+F6 number %d went elsewhere", i+1)
	}
	// With CPU Inspector active, Ctrl+F6 visits all five panels.
	s.binaryDock.showCPU = true
	ts.frame()
	for i, tag := range []event.Tag{&s.regFocus, &s.subFocus, &s.consoleFocus, &s.explorerFocus, &s.mainFocus} {
		ts.press(key.NameF6, key.ModCtrl)
		ts.frame()
		require.True(t, ts.focused(tag), "CPU Inspector Ctrl+F6 number %d went elsewhere", i+1)
	}
	d := ts.ctrl.Snapshot().Analysis.Listing
	ts.ctrl.SelectInsn(insnWith(t, d, "call") - 1)
	ts.frame()
	ts.press(key.NameDownArrow, 0)
	from := ts.ctrl.Snapshot().Analysis.Selected
	require.Equal(t, insnWith(t, d, "call"), from, "Down selected")
	ts.press(key.NameReturn, 0)
	ts.frame()
	require.NotEqual(t, from, ts.ctrl.Snapshot().Analysis.Selected, "Enter did not follow the call")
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
	require.Greater(t, s.disasmList.Position.First, before, "PgDn did not scroll the live window")
}

func TestGraphInMain(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	s.disasmFront = false
	ts.frame()
	require.Nil(t, ts.ctrl.Snapshot().Analysis.Graph, "graph kept behind the source")
	s.disasmFront = true
	ts.frame()
	waitGraph(t, ts.ctrl)
	for _, end := range []func(){
		ts.startDebugSession,
		func() { ts.ctrl.StopDebug(); ts.command(app.CmdCloseBinary) },
	} {
		end()
		ts.settle()
		require.True(t, s.disasmMain, "main")
		require.True(t, s.disasmFront, "front")
		require.True(t, ts.focused(&s.mainFocus), "focused")
	}
}

func TestShowingDisasmClosesFindBar(t *testing.T) {
	ts := openedBinary(t)
	ts.shell.findBar.OpenFind("x")
	ts.frame()
	ts.command(app.CmdToggleDisasmMain)
	require.False(t, ts.shell.findBar.Open(), "the find bar stays open behind the disassembly")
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
	require.Contains(t, labels(&ts.router), "Disassembly", "the Disassembly tab is off screen")
}

// workspaceDisasm has a.s (active) and b.s open, and the disassembly in front.
func workspaceDisasm(t *testing.T) (*testShell, string) {
	t.Helper()
	ts := openedBinary(t)
	dir := t.TempDir()
	for _, name := range []string{"a.s", "b.s"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(".globl _start\n_start:\n\tnop\n\tnop\n"), 0o600))
	}
	ts.ctrl.OpenFolder(dir)
	waitUntilTrue(t, "folder open", func() bool { ts.frame(); return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	for _, tab := range ts.ctrl.Snapshot().Tabs {
		ts.ctrl.CloseTab(tab.ID)
	}
	for _, name := range []string{"b.s", "a.s"} {
		require.NoError(t, ts.ctrl.OpenFile(name))
	}
	for _, tab := range ts.ctrl.Snapshot().Tabs {
		if tab.ID != "a.s" && tab.ID != "b.s" {
			ts.ctrl.CloseTab(tab.ID)
		}
	}
	ts.frame()
	ts.command(app.CmdToggleDisasmMain)
	opened := ts.ctrl.Snapshot()
	require.Len(t, opened.Tabs, 2)
	require.Equal(t, "a.s", opened.ActiveTabID, "active tab")
	require.True(t, ts.shell.disasmFront, "disasm front")
	return ts, dir
}

// TestNewTabHasNoNameOrText: a new tab is blank, the tab strip has no button for
// it, and saving it asks for a name without suggesting one.
func TestNewTabHasNoNameOrText(t *testing.T) {
	ts := newTestShell(t, nil)
	assert.NotContains(t, labels(&ts.router), "New tab")

	ts.ctrl.OpenFolder(t.TempDir())
	waitUntilTrue(t, "folder opened", func() bool { return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	ts.settle()
	ts.press("N", key.ModCtrl)
	ts.settle()
	assert.Empty(t, ts.shell.editor.Text())
	assert.Contains(t, labels(&ts.router), "Untitled")

	asked := answerDialog(ts.shell.explorer, "", filedialog.ErrCanceled)
	ts.press("S", key.ModCtrl)
	ts.settle()
	req := <-asked
	assert.Equal(t, filedialog.SaveFile, req.Mode, "Ctrl+S asks for a name")
	assert.Empty(t, req.Name, "suggested name")
}

// TestCloseLastTab: the starter tab closes for good, the empty editor takes no
// text and the shortcuts still work.
func TestCloseLastTab(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	ts.clickLabel("main.s", tabCloseDx)
	ts.settle()
	require.Empty(t, ts.ctrl.Snapshot().Tabs)
	assert.NotContains(t, labels(&ts.router), "main.s")
	assert.Contains(t, labels(&ts.router), "No file open. New tab (Ctrl+N) or open a file (Ctrl+O)")

	typeText := func() {
		ts.focus(ts.shell.editor)
		ts.router.Queue(key.EditEvent{Text: "nop"})
		ts.settle()
	}
	typeText()
	assert.Empty(t, ts.shell.editor.Text(), "text typed with no tab open")
	for _, id := range []app.CommandID{app.CmdTabClose, app.CmdTabNext, app.CmdFileSave, app.CmdFileSaveAs, app.CmdEditBreakpoint, app.CmdFormatDocument, app.CmdToggleComment} {
		ts.command(id)
	}
	require.Empty(t, ts.ctrl.Snapshot().Tabs)

	ts.press("N", key.ModCtrl)
	ts.settle()
	require.Len(t, ts.ctrl.Snapshot().Tabs, 1)
	typeText()
	assert.Equal(t, "nop", ts.shell.editor.Text())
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
		"new file": func(t *testing.T, ts *testShell) {
			e := ts.shell.explorer
			root := ts.ctrl.Snapshot().WorkspaceRoot
			answerDialog(e, filepath.Join(root, "c.s"), nil)
			e.OpenNewFilePrompt()
			e.createFile(ts.ctrl, root)
			waitDialog(t, e)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ts, _ := workspaceDisasm(t)
			act(t, ts)
			for range 4 {
				ts.frame()
			}
			s := ts.shell
			require.False(t, s.disasmFront, "front %v, main %v", s.disasmFront, s.disasmMain)
			require.True(t, s.disasmMain, "front %v, main %v", s.disasmFront, s.disasmMain)
			require.False(t, ts.focused(&ts.shell.mainFocus), "focus stays on the hidden disassembly")
		})
	}
}

func TestRevealBehindDisasmReachesEditor(t *testing.T) {
	ts, _ := workspaceDisasm(t)
	ts.ctrl.RevealLocation("a.s", 3, 1)
	for range 4 {
		ts.frame()
	}
	line, _ := ts.shell.editor.CaretPos()
	require.Equal(t, 2, line, "caret line")
	require.True(t, ts.focused(ts.shell.editor), "editor focused")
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
			require.NoError(t, ts.ctrl.RenameFile("a.s", "c.s"))
		},
		"build": func(_ *testing.T, ts *testShell, _ string) {
			ts.ctrl.RunBuildAndExec(ts.shell.editor.Text(), ts.shell.loadedTabID)
		},
		"binary from the explorer": func(t *testing.T, ts *testShell, dir string) {
			exe, err := os.ReadFile(ts.ctrl.Snapshot().Analysis.Path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "prog"), exe, 0o600))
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
			require.True(t, ts.shell.disasmFront, "the source came to the front")
		})
	}
}

func TestCloseFolderCommand(t *testing.T) {
	ts, dir := workspaceDisasm(t)
	require.Equal(t, "Folder: "+filepath.Base(dir), explorerTitle(ts.ctrl.Snapshot().WorkspaceName))

	ts.command(app.CmdCloseFolder)
	for range 4 {
		ts.frame()
	}
	snap := ts.ctrl.Snapshot()
	require.Empty(t, snap.WorkspaceRoot)
	require.Equal(t, "No folder open", explorerTitle(snap.WorkspaceName))
	require.NotEmpty(t, snap.ActiveContent)
	require.Equal(t, snap.ActiveContent, ts.shell.editor.Text(), "the editor must show the scratch tab")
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
	require.False(t, s.disasmFront, "a step about the editor leaves it hidden")
	ts.command(app.CmdFocusDisassembly)
	require.True(t, s.disasmFront, "the same step hides the disassembly again")
	ts.ctrl.LessonGoto(1) // the console
	step(1)
	require.True(t, s.disasmFront, "a step about the console hides the disassembly")

	ts.ctrl.LessonGoto(0)
	step(0)
	ts.command(app.CmdFocusDisassembly)
	s.explorer.activeTab = explorerTabFiles
	ts.settle()
	s.explorer.OpenLearn()
	ts.settle()
	require.True(t, s.disasmFront, "coming back to the Learn tab hides the disassembly")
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
	require.False(t, s.disasmFront, "a lesson opened again leaves the editor hidden")
}

func TestDisasmStepShowsDisassembly(t *testing.T) {
	for _, inMain := range []bool{false, true} {
		ts, _ := newLearnTestShell(t, nil)
		s := ts.shell
		s.explorer.OpenLearn()
		if inMain {
			ts.command(app.CmdToggleDisasmMain)
			s.showSource()
		} else {
			s.activeInspectorTab = inspectorTabDisasm
		}
		snap := ts.ctrl.Snapshot()
		snap.Tutorial = &app.TutorialState{Active: &app.LessonView{Title: "L", Syntax: "gas", Step: 1, FocusTarget: "disasm"}}

		s.syncMainTab(snap)
		assert.True(t, s.disasmMain, "in main before: %v", inMain)
		assert.True(t, s.disasmFront, "in main before: %v", inMain)
		assert.NotEqual(t, inspectorTabDisasm, s.activeInspectorTab, "the inspector shows the panel a second time")

		s.showSource()
		s.syncMainTab(snap)
		assert.False(t, s.disasmFront, "the same step hides the source again")

		snap.Tutorial.Active.Syntax = "nasm"
		s.syncMainTab(snap)
		assert.True(t, s.disasmFront, "the step in the other syntax leaves the disassembly hidden")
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
	require.True(t, s.disasmFront, "a lesson not on display hid the disassembly")
	s.explorer.OpenLearn()
	ts.settle()
	require.False(t, s.disasmFront, "the lesson opened again leaves the editor hidden")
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
	require.True(t, ts.shell.disasmFront, "an old reveal brought the source back")
}

func TestShowSourceWhenDocked(t *testing.T) {
	ts, _ := workspaceDisasm(t)
	ts.command(app.CmdToggleDisasmMain)
	ts.focus(ts.shell.editor)
	ts.command(app.CmdFind)
	in := &ts.shell.findBar.findInput
	require.True(t, ts.focused(in), "find bar not focused")
	ts.press(key.NameTab, key.ModCtrl)
	ts.frame()
	require.False(t, ts.shell.focusEditor, "Ctrl+Tab took the focus from the find bar")
	require.True(t, ts.focused(in), "Ctrl+Tab took the focus from the find bar")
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
			require.Equal(t, want, at(), "%v press %d", c.mods, i+1)
		}
	}
	require.True(t, ts.focused(&ts.shell.mainFocus), "cycling to the disassembly does not focus it")
}

func TestCtrlWDocks(t *testing.T) {
	ts, _ := workspaceDisasm(t)
	ts.press("W", key.ModCtrl)
	ts.frame()
	n := len(ts.ctrl.Snapshot().Tabs)
	require.False(t, ts.shell.disasmMain, "main %v, %d source tabs", ts.shell.disasmMain, n)
	require.Equal(t, 2, n, "main %v, %d source tabs", ts.shell.disasmMain, n)
	ts.command(app.CmdToggleDisasmMain)
	ts.clickLabel("a.s", 0)
	ts.press("W", key.ModCtrl)
	ts.frame()
	n = len(ts.ctrl.Snapshot().Tabs)
	require.True(t, ts.shell.disasmMain, "source in front: main %v, %d source tabs", ts.shell.disasmMain, n)
	require.Equal(t, 1, n, "source in front: main %v, %d source tabs", ts.shell.disasmMain, n)
}

func TestEscapeInMainDisasm(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	escape := func() { ts.press(key.NameEscape, 0); ts.frame(); ts.frame() }

	ts.focus(&s.regFocus)
	escape()
	require.True(t, s.disasmFront, "from Registers: front")
	require.True(t, ts.focused(&s.cfg.tag), "from Registers: graph focused")
	s.palette.Open()
	ts.frame()
	escape()
	require.False(t, s.palette.IsOpen(), "palette open")
	require.Equal(t, viewGraph, s.binaryView)
	escape()
	require.Equal(t, viewListing, s.binaryView, "from the graph: view %d, front %v", s.binaryView, s.disasmFront)
	require.True(t, s.disasmFront, "from the graph: view %d, front %v", s.binaryView, s.disasmFront)
	require.True(t, ts.focused(&s.mainFocus), "from the graph: view %d, front %v", s.binaryView, s.disasmFront)
	escape()
	require.False(t, s.disasmFront, "from the listing: front")
	require.True(t, s.disasmMain, "from the listing: main")
	require.True(t, ts.focused(s.editor), "from the listing: editor focused")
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
		assert.GreaterOrEqual(t, i, pos.First, "%d px: the Disasm tab is cut or off screen: %+v", w, pos)
		assert.Less(t, i, pos.First+pos.Count, "%d px: the Disasm tab is cut or off screen: %+v", w, pos)
		assert.False(t, i == pos.First+pos.Count-1 && pos.OffsetLast < 0, "%d px: the Disasm tab is cut or off screen: %+v", w, pos)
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
					require.True(t, ts.focused(ts.shell.disasmTag()), "focus lost")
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
	require.True(t, ts.shell.cfg.active, "graph shown")
	require.True(t, ts.focused(&ts.shell.cfg.tag), "graph focused")
}

func TestWorkspaceSearchIgnoresHiddenSelection(t *testing.T) {
	ts := mainDisasm(t)
	ts.shell.editor.SetCaret(0, 5)
	require.NotEmpty(t, singleLineSelection(ts.shell.editor), "nothing selected in the source")
	ts.command(app.CmdWorkspaceSearch)
	got := ts.shell.explorer.searchInput.Text()
	require.Empty(t, got, "search seeded with %q from the hidden source", got)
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
	_, ok := ts.router.WakeupTime()
	require.True(t, ok, "no frame requested")
	ts.frame()
	ts.router.WakeupTime()
	ts.settle()
	_, ok = ts.router.WakeupTime()
	require.False(t, ok, "still redrawing")
}

func TestOpenBinaryButton(t *testing.T) {
	const label = "Open Binary…"
	exe := buildCFGBinary(t)
	for _, inMain := range []bool{false, true} {
		for held := range 4 { // frames between press and release
			ts := newTestShell(t, nil)
			answerDialog(ts.shell.explorer, exe, nil)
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
			assert.True(t, ts.shell.disasmVisible(), "main %v, held %d: disassembly visible", inMain, held)
			assert.True(t, ts.focused(ts.shell.disasmTag()), "main %v, held %d: disassembly focused", inMain, held)
		}
	}

	ts := openedBinary(t)
	shown := func() bool {
		ts.settle()
		return slices.Contains(labels(&ts.router), label)
	}
	assert.False(t, shown(), "shown beside Debug Binary")
	ts.command(app.CmdCloseBinary)
	assert.True(t, shown(), "not back after closing the binary")
	startStoppedWithRichSnap(t, ts, liveSnap(0x401005))
	assert.False(t, shown(), "shown during a session")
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
		got := slices.Contains(labels(&router), "Open Binary…")
		assert.NotEqual(t, opened, got, "opened %v: button shown %v", opened, got)
	}
}

func TestOpenBinaryPickerOutcomes(t *testing.T) {
	for name, err := range map[string]error{"canceled": filedialog.ErrCanceled, "no dialog": errors.New("no dialog program")} {
		for held := range 4 {
			ts := newTestShell(t, nil)
			answerDialog(ts.shell.explorer, "", err)
			ts.shell.activeInspectorTab = inspectorTabDisasm
			ts.settle()
			ts.heldFrames = held
			ts.clickLabel("Open Binary…", 0)
			waitDialog(t, ts.shell.explorer)
			ts.settle()
			e := ts.shell.explorer
			assert.Equal(t, explorerModeNone, e.mode, "%s, held %d: mode", name, held)
			assert.Equal(t, name == "no dialog", e.inlineErr != "", "%s, held %d: error %q", name, held, e.inlineErr)
		}
	}
}

// The dialog starts in the open folder.
func TestOpenBinaryPickerStartsInWorkspace(t *testing.T) {
	ts := newTestShell(t, nil)
	root := t.TempDir()
	ts.ctrl.OpenFolder(root)
	waitUntilTrue(t, "folder open", func() bool { return ts.ctrl.Snapshot().WorkspaceRoot != "" })
	asked := answerDialog(ts.shell.explorer, "", filedialog.ErrCanceled)
	ts.command(app.CmdOpenBinary)
	require.Equal(t, ts.ctrl.Snapshot().WorkspaceRoot, (<-asked).Dir)
}

func TestMainDisasmConsolidatedHeader(t *testing.T) {
	ts := mainDisasm(t)
	ts.w, ts.h = 1600, 900
	ts.command(app.CmdBinaryGraph)
	waitGraph(t, ts.ctrl)
	ts.settle()

	nodes := ts.router.AppendSemantics(nil)
	boundsOf := func(label string) (image.Rectangle, bool) {
		for _, n := range nodes {
			if n.Desc.Label == label {
				return n.Desc.Bounds, true
			}
		}
		return image.Rectangle{}, false
	}

	tabB, ok := boundsOf("Disassembly")
	require.True(t, ok, "Disassembly tab")
	copyB, ok := boundsOf("Copy")
	require.True(t, ok, "Copy button")
	dockB, ok := boundsOf("Dock")
	require.True(t, ok, "Dock button")
	assert.InDelta(t, tabB.Min.Y, copyB.Min.Y, 6, "Copy should sit on the tab strip row")
	assert.InDelta(t, tabB.Min.Y, dockB.Min.Y, 6, "Dock should sit on the tab strip row")

	// Row 1 merges binary metadata, view tabs, and flavor toggle.
	listingB, ok := boundsOf("Listing")
	require.True(t, ok, "Listing view tab")
	flavorB, ok := boundsOf("Flavor: Intel")
	require.True(t, ok, "Flavor button")
	assert.InDelta(t, listingB.Min.Y, flavorB.Min.Y, 6, "View tabs and Flavor should share Row 1")

	// Row 2 merges Go-to/Back/Forward with Graph controls when wide.
	fitB, ok := boundsOf("Fit")
	require.True(t, ok, "Fit button")
	pctB, ok := boundsOf("100%")
	require.True(t, ok, "Zoom readout")
	assert.InDelta(t, fitB.Min.Y, pctB.Min.Y, 6, "Zoom percentage and Fit should share Row 2")
}
