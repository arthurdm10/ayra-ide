package panels

import (
	"fmt"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		assert.Equal(t, tc.want, cyclePanel(tc.cur, tc.dir), "cyclePanel(%d, %d)", tc.cur, tc.dir)
	}
}

func TestPanelFocusKeys(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.focus(s.editor)

	ts.press(key.NameF6, key.ModCtrl)
	require.True(t, ts.focused(&s.regFocus), "Ctrl+F6 from the editor did not focus Registers")
	ts.press(key.NameF6, key.ModCtrl)
	require.True(t, ts.focused(&s.subFocus), "Ctrl+F6 from Registers did not focus the Inspector")
	ts.press(key.NameF6, key.ModCtrl|key.ModShift)
	require.True(t, ts.focused(&s.regFocus), "Ctrl+Shift+F6 from the Inspector did not focus Registers")

	ts.press("M", key.ModCtrl|key.ModAlt)
	assert.True(t, ts.focused(&s.subFocus), "Ctrl+Alt+M: subFocus")
	assert.Equal(t, inspectorTabMemory, s.activeInspectorTab, "Ctrl+Alt+M")
	ts.press("D", key.ModCtrl|key.ModAlt)
	assert.True(t, ts.focused(&s.mainFocus), "Ctrl+Alt+D did not focus the disassembly")
	ts.press("K", key.ModCtrl|key.ModAlt)
	assert.Equal(t, inspectorTabStack, s.activeInspectorTab, "Ctrl+Alt+K tab = %d, want Stack", s.activeInspectorTab)
	ts.press("G", key.ModCtrl|key.ModAlt)
	assert.True(t, ts.focused(&s.regFocus), "Ctrl+Alt+G did not focus Registers")
	ts.press("W", key.ModCtrl)
	ts.focus(&s.regFocus)
	ts.press(key.NameEscape, 0)
	assert.True(t, ts.focused(s.editor), "Escape from a panel did not return focus to the editor")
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
		require.True(t, ts.focused(tag), "%s: focus did not move", name)
		ts.press("=", key.ModCtrl)
		got := ts.scale()
		assert.Greater(t, got, before, "%s: Ctrl+= left UIScale at %v (was %v)", name, got, before)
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
	require.Positive(t, s.consoleList.Position.First, "PageDown left the console at First")
	ts.press(key.NameHome, 0)
	ts.frame()
	assert.Equal(t, 0, s.consoleList.Position.First, "Home left the console at First")
}

func TestEscapeOrderKeepsExplorerPrompt(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.explorer.OpenNewFilePrompt()
	ts.frame()
	ts.focus(&s.regFocus)

	ts.press(key.NameEscape, 0)
	require.False(t, s.explorerPromptOpen(), "first Escape did not close the explorer prompt")
	require.False(t, ts.focused(s.editor), "first Escape moved focus to the editor instead of closing the prompt")
	ts.press(key.NameEscape, 0)
	assert.True(t, ts.focused(s.editor), "second Escape did not focus the editor")
}

func TestDimUnfocusedConfig(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.SetSettingsOpen(true)
	ts.frame()

	ts.shell.settings.btnDimUnfocused.Click()
	ts.frame()
	require.True(t, ts.ctrl.Snapshot().Config.Accessibility.DimUnfocused, "Settings toggle did not enable DimUnfocused in the config and theme")
	require.True(t, ts.shell.th.DimUnfocused, "Settings toggle did not enable DimUnfocused in the config and theme")
	saved, _, err := config.Load(ts.cfgPath)
	require.NoError(t, err, "dim_unfocused did not round-trip through config.json: %v, %+v", err, saved.Accessibility)
	require.True(t, saved.Accessibility.DimUnfocused, "dim_unfocused did not round-trip through config.json: %v, %+v", err, saved.Accessibility)
}

func TestDimThemeFollowsThemeChange(t *testing.T) {
	ts := newTestShell(t, func(c *config.Config) { c.Accessibility.DimUnfocused = true })
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Theme = "gruvbox-dark" })
	ts.frame()

	s := ts.shell
	require.Equal(t, "gruvbox-dark", s.th.Palette.ID, "theme = %q, want gruvbox-dark", s.th.Palette.ID)
	assert.Equal(t, s.th.Palette.Bg, s.dimTh.Palette.HeaderBg, "dimTh HeaderBg = %v, want Bg %v", s.dimTh.Palette.HeaderBg, s.th.Palette.Bg)
	assert.NotSame(t, s.dimTh, s.th, "s.th was left pointing at the dimmed theme")
}

func TestPointerPressFocusesPanel(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)

	// Registers sits in the upper right of the default layout below RFLAGS and its idle card.
	pos := f32.Pt(float32(ts.w)-60, 240)
	ts.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos},
	)
	ts.frame()
	ts.frame()
	ts.frame()
	require.False(t, ts.focused(ts.shell.editor), "click on a side panel left focus in the editor")
	assert.NotEqual(t, panelEditor, ts.shell.lastPanel, "lastPanel = editor after clicking a side panel")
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
	require.True(t, clicked, "pointer click inside panelFrame did not reach child widget")
}

func TestScrollEmptyPanelDoesNotCorruptOffset(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	s.activeInspectorTab = inspectorTabStack
	ts.focus(&s.subFocus)

	require.Equal(t, 0, s.stackList.Position.Count, "expected empty stack list, got Count")
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NamePageDown, 0)
	require.Equal(t, 0, s.stackList.Position.Offset, "scrolling empty list corrupted position")
	require.Equal(t, 0, s.stackList.Position.First, "scrolling empty list corrupted position")
}
