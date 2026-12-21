package panels

import (
	"fmt"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"
)

func TestCyclePanelWraps(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		cur  panelID
		dir  int
		want panelID
	}{
		{panelConsole, 1, panelExplorer},
		{panelExplorer, -1, panelConsole},
		{panelEditor, 1, panelRegisters},
		{panelRegisters, -1, panelEditor},
	} {
		if got := cyclePanel(tc.cur, tc.dir); got != tc.want {
			t.Errorf("cyclePanel(%d, %d) = %d, want %d", tc.cur, tc.dir, got, tc.want)
		}
	}
}

func TestPanelFocusKeys(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.focus(s.editor)

	ts.press(key.NameF6, key.ModCtrl)
	if !ts.focused(&s.regFocus) {
		t.Fatal("Ctrl+F6 from the editor did not focus Registers")
	}
	ts.press(key.NameF6, key.ModCtrl)
	if !ts.focused(&s.subFocus) {
		t.Fatal("Ctrl+F6 from Registers did not focus the Inspector")
	}
	ts.press(key.NameF6, key.ModCtrl|key.ModShift)
	if !ts.focused(&s.regFocus) {
		t.Fatal("Ctrl+Shift+F6 from the Inspector did not focus Registers")
	}

	ts.press("M", key.ModCtrl|key.ModAlt)
	if !ts.focused(&s.subFocus) || s.activeInspectorTab != inspectorTabMemory {
		t.Errorf("Ctrl+Alt+M: subFocus=%v tab=%d, want Memory", ts.focused(&s.subFocus), s.activeInspectorTab)
	}
	ts.press("D", key.ModCtrl|key.ModAlt)
	if s.activeInspectorTab != inspectorTabDisasm {
		t.Errorf("Ctrl+Alt+D tab = %d, want Disassembly", s.activeInspectorTab)
	}
	ts.press("K", key.ModCtrl|key.ModAlt)
	if s.activeInspectorTab != inspectorTabStack {
		t.Errorf("Ctrl+Alt+K tab = %d, want Stack", s.activeInspectorTab)
	}
	ts.press("G", key.ModCtrl|key.ModAlt)
	if !ts.focused(&s.regFocus) {
		t.Error("Ctrl+Alt+G did not focus Registers")
	}
	ts.press(key.NameEscape, 0)
	if !ts.focused(s.editor) {
		t.Error("Escape from a panel did not return focus to the editor")
	}
}

func TestGlobalKeysFromEveryFocusTarget(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	// Program Input only exists while a session runs; Memory input on its tab.
	s.activeInspectorTab = inspectorTabMemory
	ts.focus(s.editor)
	ts.press(key.NameF5, 0)
	waitUntilTrue(t, "debug session stopped", func() bool {
		ts.frame()
		return ts.ctrl.Snapshot().DebugState == app.DebugStopped
	})
	targets := map[string]event.Tag{
		"editor":       s.editor,
		"explorer":     &s.explorerFocus,
		"registers":    &s.regFocus,
		"inspector":    &s.subFocus,
		"console":      &s.consoleFocus,
		"programInput": &s.consoleInput,
		"memInput":     &s.memInput,
	}
	for name, tag := range targets {
		before := ts.scale()
		ts.focus(tag)
		if !ts.focused(tag) {
			t.Fatalf("%s: focus did not move", name)
		}
		ts.press("=", key.ModCtrl)
		if got := ts.scale(); got <= before {
			t.Errorf("%s: Ctrl+= left UIScale at %v (was %v)", name, got, before)
		}
	}

	// A debugger step key reaches the debugger from a panel region.
	ts.focus(&s.regFocus)
	ts.press(key.NameF10, 0)
	waitUntilTrue(t, "F10 from Registers to step over", func() bool {
		ts.frame()
		return ts.dbg.nexts.Load() == 1
	})
}

func TestFocusedPanelScrollsWithKeys(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	for i := range 300 {
		ts.ctrl.AppendLog(fmt.Sprintf("log line %d", i))
	}
	ts.frame()
	ts.focus(&s.consoleFocus)

	ts.press(key.NamePageDown, 0)
	ts.frame()
	if s.consoleList.Position.First <= 0 {
		t.Fatalf("PageDown left the console at First=%d", s.consoleList.Position.First)
	}
	ts.press(key.NameHome, 0)
	ts.frame()
	if s.consoleList.Position.First != 0 {
		t.Errorf("Home left the console at First=%d, want 0", s.consoleList.Position.First)
	}
}

func TestEscapeOrderKeepsExplorerPrompt(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.explorer.OpenNewFilePrompt()
	ts.frame()
	ts.focus(&s.regFocus)

	ts.press(key.NameEscape, 0)
	if s.explorerPromptOpen() {
		t.Fatal("first Escape did not close the explorer prompt")
	}
	if ts.focused(s.editor) {
		t.Fatal("first Escape moved focus to the editor instead of closing the prompt")
	}
	ts.press(key.NameEscape, 0)
	if !ts.focused(s.editor) {
		t.Error("second Escape did not focus the editor")
	}
}

func TestDimUnfocusedConfig(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.frame()

	ts.shell.settings.btnDimUnfocused.Click()
	ts.frame()
	if !ts.ctrl.Snapshot().Config.Accessibility.DimUnfocused || !ts.shell.th.DimUnfocused {
		t.Fatal("Settings toggle did not enable DimUnfocused in the config and theme")
	}
	saved, _, err := config.Load(ts.cfgPath)
	if err != nil || !saved.Accessibility.DimUnfocused {
		t.Fatalf("dim_unfocused did not round-trip through config.json: %v, %+v", err, saved.Accessibility)
	}
}

func TestDimThemeFollowsThemeChange(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) { c.Accessibility.DimUnfocused = true })
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = "gruvbox-dark" })
	ts.frame()

	s := ts.shell
	if s.th.Palette.ID != "gruvbox-dark" {
		t.Fatalf("theme = %q, want gruvbox-dark", s.th.Palette.ID)
	}
	if s.dimTh.Palette.HeaderBg != s.th.Palette.Bg {
		t.Errorf("dimTh HeaderBg = %v, want Bg %v", s.dimTh.Palette.HeaderBg, s.th.Palette.Bg)
	}
	if s.th == s.dimTh {
		t.Error("s.th was left pointing at the dimmed theme")
	}
}

func TestPointerPressFocusesPanel(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)

	// Registers sits in the upper right of the default layout.
	pos := f32.Pt(float32(ts.w)-60, 150)
	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos},
	)
	ts.frame()
	ts.frame()
	ts.frame()
	if ts.focused(ts.shell.editor) {
		t.Fatal("click on a side panel left focus in the editor")
	}
	if got := ts.shell.lastPanel; got == panelEditor {
		t.Errorf("lastPanel = editor after clicking a side panel")
	}
}

func TestPanelFramePassesPointerEventsToChild(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	var btn widget.Clickable
	clicked := false

	render := func() {
		ts.ops.Reset()
		gtx := newTestLayoutContext(&ts.ops, &ts.router, 400, 200)
		s.panelFrame(gtx, panelConsole, &s.consoleList, func(gtx layout.Context) layout.Dimensions {
			if btn.Clicked(gtx) {
				clicked = true
			}
			return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		})
		ts.router.Frame(&ts.ops)
	}

	render()
	pos := f32.Pt(100, 100)
	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos},
	)
	render()
	if !clicked {
		t.Fatal("pointer click inside panelFrame did not reach child widget")
	}
}

func TestScrollEmptyPanelDoesNotCorruptOffset(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.activeInspectorTab = inspectorTabStack
	ts.focus(&s.subFocus)

	if s.stackList.Position.Count != 0 {
		t.Fatalf("expected empty stack list, got Count=%d", s.stackList.Position.Count)
	}
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NamePageDown, 0)
	if s.stackList.Position.Offset != 0 || s.stackList.Position.First != 0 {
		t.Fatalf("scrolling empty list corrupted position: %+v", s.stackList.Position)
	}
}
