package panels

import (
	"strings"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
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
	if ts.shell.palette.IsOpen() {
		ts.t.Fatalf("palette still open after running %q", query)
	}
}

func TestPaletteListsEveryCommand(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	openPalette(ts)
	if got, want := len(ts.shell.palette.matches), len(app.Commands()); got != want {
		t.Errorf("palette rows = %d, want %d (every command)", got, want)
	}
}

func TestPaletteRunsCommand(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.focus(s.editor)

	runInPalette(ts, "zoom in")
	if got := ts.scale(); got < 1.09 || got > 1.11 {
		t.Errorf("UIScale after palette Zoom In = %v, want 1.1", got)
	}
	if !ts.focused(s.editor) {
		t.Error("editor lost focus after a command that does not move focus")
	}

	runInPalette(ts, "focus memory")
	if !ts.focused(&s.subFocus) {
		t.Error(`palette "focus memory" did not focus the Inspector`)
	}

	runInPalette(ts, "find in file")
	if !ts.focused(&s.findBar.findInput) {
		t.Error(`palette "find in file" did not focus the find input`)
	}

	before := ts.scale()
	openPalette(ts)
	ts.shell.palette.input.SetText("zoom in")
	ts.frame()
	ts.press(key.NameEscape, 0)
	ts.frame()
	if s.palette.IsOpen() {
		t.Error("Escape did not close the palette")
	}
	if ts.scale() != before {
		t.Error("Escape ran the highlighted command")
	}
}

func TestPaletteArrowKeysMoveSelection(t *testing.T) {
	ts := newTestShell(t, nil)
	openPalette(ts)
	p := ts.shell.palette
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameDownArrow, 0)
	if p.selected != 2 {
		t.Errorf("selected after two Down = %d, want 2", p.selected)
	}
	for range 3 {
		ts.press(key.NameUpArrow, 0)
	}
	if p.selected != 0 {
		t.Errorf("selected after Up past the top = %d, want clamped 0", p.selected)
	}
}

func TestPaletteBlocksOtherShortcuts(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	openPalette(ts)
	ts.press(key.NameF9, 0)
	if ts.ctrl.HasBreakpoint(ts.ctrl.Snapshot().ActiveTabID, 0) {
		t.Error("F9 toggled a breakpoint while the palette was open")
	}
}

func TestTabNextPrevWrap(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.focus(ts.shell.editor)
	ts.ctrl.NewScratchTab("")
	ts.ctrl.NewScratchTab("")
	ts.frame()
	tabs := ts.ctrl.Snapshot().Tabs
	if len(tabs) != 3 {
		t.Fatalf("tabs = %d, want 3", len(tabs))
	}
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
				if strings.Contains(ln, "no handler for command") {
					t.Fatalf("dispatch has no handler for %s: %s", c.ID, ln)
				}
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
	if n := len(ts.ctrl.Snapshot().Logs); n != 0 {
		t.Errorf("Clear button left %d log lines", n)
	}
	s.btnConsoleMode.Click()
	ts.frame()
	if !s.gdbConsoleMode {
		t.Error("GDB console mode button did not toggle the mode")
	}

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
	if after := two.Snapshot().Assembler; after == before {
		t.Errorf("assembler button left the assembler at %v", before)
	}
}

func TestPaletteOpenResetsScroll(t *testing.T) {
	ts := newTestShell(t, nil)
	p := ts.shell.palette
	openPalette(ts)

	p.list.ScrollTo(10)
	ts.frame()
	if p.list.Position.First == 0 {
		t.Fatalf("expected scrolled palette list before reopen, got First=0")
	}

	p.Close()
	p.Open()
	ts.frame()
	if p.selected != 0 || p.list.Position.First != 0 {
		t.Fatalf("Open() did not reset selection/scroll: selected=%d First=%d", p.selected, p.list.Position.First)
	}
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
	if s.palette.IsOpen() {
		t.Fatal("palette still open after EditEvent + Return")
	}
	if got := ts.scale(); got < 0.89 || got > 0.91 {
		t.Fatalf("UIScale after same-frame 'zoom out' + Enter = %v, want 0.9", got)
	}
}
