package panels

import (
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openPalette(ts *testShell) {
	ts.t.Helper()
	ts.press("P", key.ModCtrl|key.ModShift)
	ts.frame()
	if !ts.shell.palette.IsOpen() || !ts.focused(&ts.shell.palette.input) {
		ts.t.Fatalf("Ctrl+Shift+P: open=%v inputFocused=%v", ts.shell.palette.IsOpen(), ts.focused(&ts.shell.palette.input))
	}
}

func runInPalette(ts *testShell, query string) {
	ts.t.Helper()
	openPalette(ts)
	ts.shell.palette.input.SetText(query)
	ts.frame()
	ts.press(key.NameReturn, 0)
	ts.frame()
	ts.frame()
	require.False(ts.t, ts.shell.palette.IsOpen(), "palette still open after running %q", query)
}

func TestPaletteListsEveryCommand(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	openPalette(ts)
	got, want := len(ts.shell.palette.matches), len(app.Commands())
	assert.Equal(t, want, got, "palette rows = %d, want %d (every command)", got, want)
}

func TestPaletteRunsCommand(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.focus(s.editor)

	runInPalette(ts, "zoom in")
	got := ts.scale()
	assert.GreaterOrEqual(t, got, float32(1.09), "UIScale after palette Zoom In")
	assert.LessOrEqual(t, got, float32(1.11), "UIScale after palette Zoom In")
	assert.True(t, ts.focused(s.editor), "editor lost focus after a command that does not move focus")

	runInPalette(ts, "focus memory")
	assert.True(t, ts.focused(&s.subFocus), `palette "focus memory" did not focus the Inspector`)

	runInPalette(ts, "find in file")
	assert.True(t, ts.focused(&s.findBar.findInput), `palette "find in file" did not focus the find input`)

	before := ts.scale()
	openPalette(ts)
	ts.shell.palette.input.SetText("zoom in")
	ts.frame()
	ts.press(key.NameEscape, 0)
	ts.frame()
	assert.False(t, s.palette.IsOpen(), "Escape did not close the palette")
	assert.Equal(t, before, ts.scale(), "Escape ran the highlighted command")
}

func TestPaletteArrowKeysMoveSelection(t *testing.T) {
	ts := newTestShell(t, nil)
	openPalette(ts)
	p := ts.shell.palette
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameDownArrow, 0)
	assert.Equal(t, 2, p.selected, "selected after two Down")
	for range 3 {
		ts.press(key.NameUpArrow, 0)
	}
	assert.Equal(t, 0, p.selected, "selected after Up past the top = %d, want clamped 0", p.selected)
}

func TestPaletteBlocksOtherShortcuts(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	openPalette(ts)
	ts.press(key.NameF9, 0)
	assert.False(t, ts.ctrl.HasBreakpoint(ts.ctrl.Snapshot().ActiveTabID, 0), "F9 toggled a breakpoint while the palette was open")
}

func TestTabNextPrevWrap(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	ts.ctrl.NewScratchTab("")
	ts.ctrl.NewScratchTab("")
	ts.frame()
	tabs := ts.ctrl.Snapshot().Tabs
	require.Len(t, tabs, 3)
	active := func() string { return ts.ctrl.Snapshot().ActiveTabID }
	if active() != tabs[2].ID {
		t.Fatalf("active tab = %q, want the last tab", active())
	}
	ts.press(key.NameTab, key.ModCtrl)
	ts.frame()
	if active() != tabs[0].ID {
		t.Errorf("Ctrl+Tab from the last tab selected %q, want the first %q", active(), tabs[0].ID)
	}
	ts.press(key.NameTab, key.ModCtrl|key.ModShift)
	ts.frame()
	if active() != tabs[2].ID {
		t.Errorf("Ctrl+Shift+Tab from the first tab selected %q, want the last %q", active(), tabs[2].ID)
	}
}

func TestEveryCommandHasHandler(t *testing.T) {
	for _, c := range app.Commands() {
		t.Run(string(c.ID), func(t *testing.T) {
			ts := newTestShell(t, nil)
			ts.ops.Reset()
			gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
			ts.shell.dispatch(gtx, c.ID, ts.ctrl.Snapshot())
			for _, ln := range ts.ctrl.Snapshot().Logs {
				require.NotContains(t, ln, "no handler for command", "dispatch has no handler for %s", c.ID)
			}
		})
	}
}

func TestToolbarButtonsRouteThroughDispatch(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.ctrl.AppendLog("a log line")

	s.btnClearLogs.Click()
	ts.frame()
	n := len(ts.ctrl.Snapshot().Logs)
	assert.Equal(t, 0, n, "Clear button left %d log lines", n)
	s.btnConsoleMode.Click()
	ts.frame()
	assert.True(t, s.gdbConsoleMode, "GDB console mode button did not toggle the mode")

	// The assembler button cycles exactly once per click.
	two := app.NewController(config.DefaultConfig(), "", "",
		[]toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}, stubToolchainBackend{kind: toolchain.KindNASM}},
		newStubDebugEngine(), nil)
	defer two.Close()
	shell := NewShell(two, uitheme.NewFontRegistry())
	defer shell.Close()
	var ops op.Ops
	var router input.Router
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	frame()
	before := two.Snapshot().Assembler
	shell.btnAsm.Click()
	frame()
	assert.NotEqual(t, before, two.Snapshot().Assembler, "assembler button left the assembler at")
}

func TestPaletteOpenResetsScroll(t *testing.T) {
	ts := newTestShell(t, nil)
	p := ts.shell.palette
	openPalette(ts)

	p.list.ScrollTo(10)
	ts.frame()
	require.NotEqual(t, 0, p.list.Position.First, "expected scrolled palette list before reopen, got First=0")

	p.Close()
	p.Open()
	ts.frame()
	require.Equal(t, 0, p.selected, "Open() did not reset selection/scroll")
	require.Equal(t, 0, p.list.Position.First, "Open() did not reset selection/scroll")
}

func TestPaletteSameFrameEditAndEnterPicksNewMatch(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.focus(s.editor)
	openPalette(ts)

	ts.router.Queue(
		key.EditEvent{Text: "zoom out"},
		key.Event{Name: key.NameReturn, State: key.Press},
	)
	ts.frame()
	ts.frame()
	require.False(t, s.palette.IsOpen(), "palette still open after EditEvent + Return")
	got := ts.scale()
	require.GreaterOrEqual(t, got, float32(0.89), "UIScale after same-frame 'zoom out' + Enter")
	require.LessOrEqual(t, got, float32(0.91), "UIScale after same-frame 'zoom out' + Enter")
}
