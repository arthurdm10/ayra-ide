package panels

import (
	"fmt"
	"gioui.org/f32"
	"image"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// topRow lists the buttons of the toolbar's first row in Tab order.
func topRow(s *Shell) (btns []*widget.Clickable, labels []string) {
	return []*widget.Clickable{&s.btnRun, &s.btnDebug, &s.btnSyntax, &s.btnToggleInspector},
		[]string{s.keyLabel("Run", app.CmdRun), s.keyLabel("Debug", app.CmdDebugContinue), "Syntax: Intel", "Toggle Inspector"}
}

// topBounds returns the screen area of the highest button that holds label.
func (ts *testShell) topBounds(label string) image.Rectangle {
	ts.t.Helper()
	nodes := map[input.SemanticID]input.SemanticNode{}
	var found []input.SemanticNode
	for _, n := range ts.router.AppendSemantics(nil) {
		nodes[n.ID] = n
		if n.Desc.Label == label {
			found = append(found, n)
		}
	}
	require.NotEmpty(ts.t, found, "no %q on screen", label)
	var top image.Rectangle
	for i, n := range found {
		for n.ID != 0 && n.Desc.Gestures&input.ClickGesture == 0 {
			n = nodes[n.ParentID]
		}
		if i == 0 || n.Desc.Bounds.Min.Y < top.Min.Y {
			top = n.Desc.Bounds
		}
	}
	return top
}

// Narrow windows and high zoom leave the top row less width than it needs, so
// it wraps instead of cutting its labels.
func TestTopToolbarRowFits(t *testing.T) {
	for _, tt := range []struct {
		w, h  int
		scale float32
	}{{1280, 800, 1}, {860, 540, 1}, {1280, 800, 1.5}, {1280, 800, 2}, {1280, 800, 2.5}, {640, 540, 1}} {
		t.Run(fmt.Sprintf("%dx%d@%v", tt.w, tt.h, tt.scale), func(t *testing.T) {
			ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = tt.scale })
			ts.w, ts.h = 4000, tt.h
			ts.settle()
			_, names := topRow(ts.shell)
			natural := map[string]image.Point{}
			for _, l := range names {
				natural[l] = ts.topBounds(l).Size()
			}
			ts.w = tt.w
			ts.settle()
			window := image.Rect(0, 0, tt.w, tt.h)
			for _, l := range names {
				b := ts.topBounds(l)
				assert.True(t, b.In(window), "%s at %v is outside the window", l, b)
				assert.Equal(t, natural[l], b.Size(), "%s is cut", l)
			}
		})
	}
}

func TestTopToolbarRowKeepsItsPlaceWhenWide(t *testing.T) {
	ts := newTestShell(t, nil)
	_, names := topRow(ts.shell)
	run := ts.topBounds(names[0])
	runCenterY := run.Min.Y + run.Dy()/2
	for _, l := range names {
		b := ts.topBounds(l)
		assert.InDelta(t, runCenterY, b.Min.Y+b.Dy()/2, 2, "%s is vertically centered on the one line", l)
	}
	assert.Equal(t, 1280-12, ts.topBounds("Toggle Inspector").Max.X, "Toggle Inspector ends at the right inset")
}

func TestTopToolbarAssemblerAndStatusPill(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.ctrl.UpdateConfig(func(c *config.Config) {})
	var router input.Router
	var ops op.Ops
	snap := ts.ctrl.Snapshot()
	snap.AssemblerList = []toolchain.Kind{toolchain.KindGAS, toolchain.KindNASM, toolchain.KindClang}
	snap.Assembler = toolchain.KindGAS
	snap.StatusKind = "ok"
	snap.StatusText = "Ready"
	ts.shell.layoutToolbar(newTestLayoutContext(&ops, &router, 1280, 800), snap)
	router.Frame(&ops)
	got := labels(&router)
	for _, want := range []string{"Ayra IDE", "x86-64", "GAS", "Ready"} {
		assert.Contains(t, got, want)
	}
}

func TestToolbarBrandIcon(t *testing.T) {
	ts := newTestShell(t, nil)
	assert.Equal(t, image.Pt(128, 128), ts.shell.brandIcon.Size())
}

func TestTopToolbarRowTabOrder(t *testing.T) {
	for _, w := range []int{1280, 500} {
		ts := newTestShell(t, nil)
		ts.w = w
		ts.settle()
		btns, names := topRow(ts.shell)
		ts.focus(btns[0])
		for i := 1; i < len(btns); i++ {
			ts.router.MoveFocus(key.FocusForward)
			ts.settle()
			assert.True(t, ts.focused(btns[i]), "width %d: Tab reaches %s", w, names[i])
		}
	}
}

func TestTopToolbarShowsExecutionStatusAndConsoleDoesNotDuplicate(t *testing.T) {
	ts := newTestShell(t, nil)
	snap := ts.ctrl.Snapshot()
	snap.StatusKind = "ok"
	snap.StatusText = "Paused @ line 12 (RIP 0x401000)"

	var toolbarRouter input.Router
	var toolbarOps op.Ops
	ts.shell.layoutToolbar(newTestLayoutContext(&toolbarOps, &toolbarRouter, 1280, 800), snap)
	toolbarRouter.Frame(&toolbarOps)
	assert.Contains(t, labels(&toolbarRouter), snap.StatusText)

	var consoleRouter input.Router
	var consoleOps op.Ops
	ts.shell.layoutConsole(newTestLayoutContext(&consoleOps, &consoleRouter, 1280, 300), snap)
	consoleRouter.Frame(&consoleOps)
	assert.NotContains(t, labels(&consoleRouter), snap.StatusText)
}

func TestDebugToolbarClustersAndReverseDisclosure(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell

	laidOut := func(rec debug.RecordStatus, btn *widget.Clickable) (bool, []string) {
		var router input.Router
		var ops op.Ops
		snap := ts.ctrl.Snapshot()
		snap.DebugState = app.DebugStopped
		snap.RecordStatus = rec
		frame := func() {
			ops.Reset()
			s.layoutToolbar(newTestLayoutContext(&ops, &router, 1280, 800), snap)
			router.Frame(&ops)
		}
		frame()
		got := labels(&router)
		router.Source().Execute(key.FocusCmd{Tag: btn})
		frame()
		return router.Source().Focused(btn), got
	}

	ok, got := laidOut(debug.RecordStatus{Mode: debug.RecordOff}, &s.btnRevStep)
	assert.False(t, ok, "←Step hidden when recording is off")
	for _, want := range []string{"←Step", "←Next", "←Cont"} {
		assert.NotContains(t, got, want)
	}

	for _, mode := range []debug.RecordMode{debug.RecordFull, debug.RecordReplay, debug.RecordReadOnly} {
		ok, got = laidOut(debug.RecordStatus{Mode: mode}, &s.btnRevStep)
		assert.True(t, ok, "mode %v: ←Step laid out", mode)
		for _, want := range []string{"←Step", "←Next", "←Cont"} {
			assert.Contains(t, got, want)
		}
	}
}

func TestEditorHeaderMergesControlsWithoutDuplicateFilename(t *testing.T) {
	ts := newTestShell(t, nil)
	id := ts.ctrl.Snapshot().ActiveTabID
	ts.settle()
	assert.Equal(t, 1, countLabel(ts, "main.s"), "filename shown only in tab, not duplicated in a sub-bar")
	assert.NotContains(t, labels(&ts.router), "0 breakpoints")

	ts.ctrl.ToggleBreakpoint(id, 0)
	ts.settle()
	assert.Contains(t, labels(&ts.router), "1 breakpoint")

	ts.shell.editor.SetText("nop\n")
	ts.ctrl.UpdateTabContent(id, "nop\n")
	ts.settle()
	// Verify Save renders on the same row as the tab bar (editor header).
	snap := ts.ctrl.Snapshot()
	var router input.Router
	var ops op.Ops
	snap.CoverageCount = 3
	snap.History = []app.StopHistoryEntry{{RIP: 0x401000}}
	snap.ShowInlays = true
	dims, _ := ts.shell.layoutEditorHeaderRow(newTestLayoutContext(&ops, &router, 1280, 120), snap)
	router.Frame(&ops)
	got := labels(&router)
	assert.Positive(t, dims.Size.Y)
	assert.Contains(t, got, "1 breakpoint")
	assert.Contains(t, got, "Clear Coverage (3)")
	assert.Contains(t, got, "Inlays: on")
}

func TestStatusBarOmitsDuplicateAssemblerAndFlavor(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.ctrl.SetAssembler(toolchain.KindGAS)
	snap := ts.ctrl.Snapshot()
	snap.BinarySize = 4096

	var router input.Router
	var ops op.Ops
	ts.shell.layoutStatusBar(newTestLayoutContext(&ops, &router, 1280, 40), snap)
	router.Frame(&ops)
	got := labels(&router)
	require.NotEmpty(t, got)
	joined := got[0]
	assert.Contains(t, joined, "Ln ")
	assert.Contains(t, joined, "ELF64: 4096 B")
	assert.NotContains(t, joined, "GAS")
	assert.NotContains(t, joined, "Intel")
	assert.NotContains(t, joined, "AT&T")
	assert.Contains(t, got[len(got)-1], "Scale ")
}

// At the user scale of 130% a session keeps the toolbar on one row, with icons
// where the labels do not fit.
func TestDebugControlsShareTheTopRow(t *testing.T) {
	for _, tt := range []struct {
		w     int
		scale float32
		step  string
	}{{1520, 1.3, "Step (F11)"}, {1920, 1, "Step"}} {
		ts := newTestShell(t, func(c *config.Config) { c.Accessibility.UIScale = tt.scale })
		ts.w, ts.h = tt.w, 1020
		startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
		ts.settle()
		mid := func(l string) int { b := ts.topBounds(l); return (b.Min.Y + b.Max.Y) / 2 }
		for _, l := range []string{tt.step, "To Call", "Rec", "Toggle Inspector"} {
			assert.InDelta(t, mid("GAS"), mid(l), 2, "%dpx at %v: %s", tt.w, tt.scale, l)
		}
		assert.LessOrEqual(t, ts.topBounds("Rec").Max.X, ts.topBounds("Syntax: Intel").Min.X)
	}
}

func TestToolbarTipNamesTheButton(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.now = time.Unix(100, 0)
	ts.w, ts.h = 1920, 1020
	startStoppedWithRichSnap(t, ts, debug.Snapshot{Line: 1, RIP: 0x401000})
	ts.settle()
	const tip = "Step (F11)"
	require.NotContains(t, labels(&ts.router), tip)
	at := ts.topBounds("Step")
	point := func(p image.Point, kind pointer.Kind) {
		ts.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y))})
		ts.frame()
		ts.frame()
	}
	point(at.Min.Add(image.Pt(5, 5)), pointer.Move)
	assert.NotContains(t, labels(&ts.router), tip, "before the delay")
	ts.now = ts.now.Add(toolTipDelay)
	ts.frame()
	assert.Contains(t, labels(&ts.router), tip)
	point(image.Pt(900, 700), pointer.Move)
	assert.NotContains(t, labels(&ts.router), tip, "after the pointer left")
}

func TestAssemblerMenu(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	assert.Equal(t, []components.Option{{Value: "gas", Label: "GAS"}, {Value: "clang", Label: "Clang"}},
		assemblerOptions([]toolchain.Kind{toolchain.KindClang, toolchain.KindGAS}), "only those found, in a fixed order")
	assert.Len(t, assemblerOptions(nil), 3)

	trigger := ts.topBounds("GAS")
	ts.clickLabel("GAS", 0)
	ts.settle()
	require.True(t, s.asmMenu.IsOpen())
	assert.Greater(t, ts.lastBounds("GAS").Min.Y, trigger.Min.Y, "the list opens below the control")
	ts.press(key.NameEscape, 0)
	assert.False(t, s.asmMenu.IsOpen(), "Escape closes it")

	s.asmMenu.Open()
	ts.settle()
	require.True(t, s.asmMenu.IsOpen())
	openPalette(ts)
	ts.settle()
	assert.False(t, s.asmMenu.IsOpen(), "a dialog closes it")
}
