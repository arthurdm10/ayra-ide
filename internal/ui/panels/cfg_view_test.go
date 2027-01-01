package panels

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildCFGBinary links a program with a loop and two calls to f.
func buildCFGBinary(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	src, obj, exe := filepath.Join(dir, "g.s"), filepath.Join(dir, "g.o"), filepath.Join(dir, "g")
	const code = `.intel_syntax noprefix
.globl _start
.text
_start:
	xor ecx, ecx
again:
	inc ecx
	cmp ecx, 3
	jl again
	call f
	call f
	mov eax, 60
	syscall
.globl f
f:
	nop
	ret
`
	require.NoError(t, os.WriteFile(src, []byte(code), 0o600))
	for _, args := range [][]string{{"as", "--64", src, "-o", obj}, {"ld", obj, "-o", exe}} {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}
	return exe
}

func waitGraph(t testing.TB, ctrl *app.Controller) app.Analysis {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		a := ctrl.Snapshot().Analysis
		if a.Graph != nil && !a.GraphBusy {
			return a
		}
		require.False(t, time.Now().After(deadline), "no graph: %q", a.GraphErr)
		time.Sleep(5 * time.Millisecond)
	}
}

// openGraph opens exe and shows its graph through the palette command.
func openGraph(t *testing.T, ts *testShell, exe string) app.Analysis {
	t.Helper()
	ts.ctrl.OpenBinary(exe)
	waitAnalysis(t, ts.ctrl)
	ts.frame()
	ts.shell.paletteChosen = app.CmdBinaryGraph
	ts.frame()
	ts.frame()
	a := waitGraph(t, ts.ctrl)
	ts.frame()
	return a
}

// labels returns the text of every label of the last frame.
func labels(router *input.Router) []string {
	var out []string
	for _, n := range router.AppendSemantics(nil) {
		if n.Desc.Label != "" {
			out = append(out, n.Desc.Label)
		}
	}
	return out
}

func insnWith(t *testing.T, d *toolchain.Disassembly, prefix string) int {
	t.Helper()
	i := slices.IndexFunc(d.Insns, func(in toolchain.Insn) bool { return strings.HasPrefix(in.Text, prefix) })
	require.GreaterOrEqual(t, i, 0, "no %q instruction", prefix)
	return i
}

// cfgFrame lays the canvas out alone, so that its origin is the window's.
func cfgFrame(s *Shell, router *input.Router, a app.Analysis) func() {
	var ops op.Ops
	return func() {
		ops.Reset()
		s.layoutCFGCanvas(newTestLayoutContext(&ops, router, 500, 600), a)
		router.Frame(&ops)
	}
}

func click(router *input.Router, at f32.Point) {
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
	)
}

func TestCFGViewHitTest(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(buildCFGBinary(t))
	waitAnalysis(t, ctrl)
	ctrl.SetGraphOpen(true)
	a := waitGraph(t, ctrl)
	g := a.Graph
	var router input.Router
	frame := cfgFrame(shell, &router, a)

	// Scrolled cases use a canvas smaller than the graph at every zoom, so that
	// the wheel has somewhere to go. Shift+wheel reaches the view as a horizontal
	// scroll: the window backend swaps the axes.
	var ops op.Ops
	var size image.Point
	draw := func() {
		ops.Reset()
		shell.layoutCFGCanvas(newTestLayoutContext(&ops, &router, size.X, size.Y), a)
		router.Frame(&ops)
	}
	scrolls := []f32.Point{{}, f32.Pt(0, 80), f32.Pt(60, 0)} // times the zoom
	for _, zoom := range []float32{0.5, 1, 1.5} {
		for _, scroll := range scrolls {
			scroll = scroll.Mul(zoom)
			size = image.Pt(150, 150)
			if scroll == (f32.Point{}) {
				size = image.Pt(500, 600)
			}
			shell.cfg.zoom = zoom
			draw()
			shell.cfg.off = f32.Point{}
			draw()
			if scroll != (f32.Point{}) {
				var mods key.Modifiers
				if scroll.X != 0 {
					mods = key.ModShift
				}
				router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(5, 5), Scroll: scroll, Modifiers: mods})
				draw()
				draw()
				require.Equal(t, scroll, shell.cfg.off, "zoom %v: offset %v after scrolling %v", zoom, shell.cfg.off, scroll)
			}
			clicks := 0
			for b, block := range g.Blocks {
				for row := range g.LineCount(b) {
					_, insn := g.Line(b, row)
					left := shell.cfg.screen(float32(block.X), float32(block.Y+row)+0.5)
					// Just inside the block, or the canvas edge when it starts before it.
					at := f32.Pt(max(left.X, 0)+1, left.Y)
					right := shell.cfg.screen(float32(block.X+block.W), 0).X
					if insn < 0 || at.X >= min(right, float32(size.X)) || at.Y < 0 || at.Y >= float32(size.Y) {
						continue
					}
					ctrl.SelectInsn((insn + 1) % len(a.Listing.Insns))
					click(&router, at)
					draw()
					draw() // the release follows the focus command of the press
					require.Equal(t, insn, ctrl.Snapshot().Analysis.Selected, "zoom %v scroll %v block %d row %d: selected", zoom, scroll, b, row)
					clicks++
				}
			}
			require.NotEqual(t, 0, clicks, "zoom %v scroll %v: no line was clicked", zoom, scroll)
		}
	}

	// A drag pans and selects nothing.
	shell.cfg.zoom = 1.5
	frame()
	shell.cfg.off = f32.Point{} // the last scroll may have left no room to drag
	frame()
	ctrl.SelectInsn(0)
	before := shell.cfg.off
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(300, 300)},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(200, 100)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(200, 100)},
	)
	frame()
	frame()
	require.NotEqual(t, before, shell.cfg.off, "dragging did not pan")
	require.Equal(t, 0, ctrl.Snapshot().Analysis.Selected, "a drag selected")
}

func TestCFGViewKeys(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	d := a.Listing
	selected := func() int { return ts.ctrl.Snapshot().Analysis.Selected }
	require.Equal(t, viewGraph, ts.shell.binaryView)
	require.True(t, ts.focused(&ts.shell.cfg.tag), "canvas focused")

	ts.press(key.NameDownArrow, 0)
	require.Equal(t, a.Graph.Blocks[0].First, selected(), "first arrow selected")
	call := insnWith(t, d, "call")
	for range call {
		ts.press(key.NameDownArrow, 0) // across the blocks, in address order
	}
	require.Equal(t, call, selected(), "Down: selected")
	ts.press(key.NameUpArrow, 0)
	ts.press(key.NameDownArrow, 0)
	require.Equal(t, call, selected(), "Up, Down: selected")

	ts.press(key.NameReturn, 0)
	followed := waitGraph(t, ts.ctrl)
	ts.frame()
	f := insnWith(t, d, "nop")
	require.Equal(t, f, followed.Selected, "Enter")
	require.Equal(t, "f", followed.Graph.Name, "Enter")
	require.Equal(t, viewGraph, ts.shell.binaryView, "Enter")
	ts.press(key.NameLeftArrow, key.ModAlt)
	back := waitGraph(t, ts.ctrl)
	ts.frame()
	require.Equal(t, call, back.Selected, "Alt+Left")
	require.Equal(t, "_start", back.Graph.Name, "Alt+Left")
	require.Equal(t, viewGraph, ts.shell.binaryView, "Alt+Left")

	ts.press(key.NameEscape, 0)
	ts.frame()
	require.Equal(t, viewListing, ts.shell.binaryView, "Escape")
	require.Equal(t, call, selected(), "Escape")
	require.True(t, ts.focused(&ts.shell.subFocus), "Escape")
	require.Nil(t, ts.ctrl.Snapshot().Analysis.Graph, "a graph is still kept with the view closed")

	ts.shell.paletteChosen = app.CmdBinaryGraph
	ts.frame()
	ts.frame()
	// The window moves focus on a Tab that no handler claims.
	ts.router.MoveFocus(key.FocusForward)
	ts.frame()
	require.False(t, ts.focused(&ts.shell.cfg.tag), "Tab did not leave the canvas")
}

func TestCFGViewStopsBuilding(t *testing.T) {
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	graph := func() bool { return ts.ctrl.Snapshot().Analysis.Graph != nil }

	ts.shell.activeInspectorTab = inspectorTabStack
	ts.frame()
	require.False(t, graph(), "graph kept behind another tab")
	ts.shell.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	waitGraph(t, ts.ctrl)

	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.startDebugSession()
	ts.frame()
	require.False(t, graph(), "debug session: graph")
	require.True(t, ts.shell.disasmFront, "debug session: front")
}

func TestCFGViewDetachedMark(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	mark := func(edges []toolchain.CFGEdge) bool {
		g := &toolchain.CFG{Name: "f", W: 20, H: 12, Edges: edges, Blocks: []toolchain.CFGBlock{
			{X: 0, Y: 2, W: 20, H: 2},
			{First: 1, Last: 1, Detached: true, X: 0, Y: 7, W: 20, H: 2},
		}}
		a := testStaticSnapshot(testListing(2)).Analysis
		a.Graph = g
		var router input.Router
		frame := cfgFrame(shell, &router, a)
		frame()
		return slices.Contains(labels(&router), "via indirect jump")
	}
	require.True(t, mark(nil), "a detached block without a predecessor is not marked")
	edge := toolchain.CFGEdge{From: 0, To: 1, Kind: toolchain.EdgeNext, Points: []toolchain.CFGPoint{{X: 10, Y: 4}, {X: 10, Y: 7}}}
	require.False(t, mark([]toolchain.CFGEdge{edge}), "a block with an incoming edge is marked")
}

func TestCFGViewCallers(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	f := insnWith(t, a.Listing, "nop")
	ts.ctrl.SelectInsn(f)
	a = waitGraph(t, ts.ctrl)
	ts.frame()
	require.Contains(t, labels(&ts.router), "called from 2 places", "labels")
	ts.shell.cfg.btnCallers.Click()
	ts.frame()
	ts.frame()
	require.Equal(t, viewRefs, ts.shell.binaryView)
	require.Equal(t, f, ts.ctrl.Snapshot().Analysis.Selected)
	require.Contains(t, labels(&ts.router), fmt.Sprintf("2 references to 0x%x", a.Listing.Insns[f].Addr), "labels")
}

func TestCFGViewInMainKeepsEditor(t *testing.T) {
	ts := newTestShell(t, nil)
	ed := ts.shell.editor
	ts.focus(ed)
	before := ed.Text()
	ed.SetCaret(0, 0)
	ed.Insert("; typed\n")
	ts.frame()
	text := ed.Text()
	start, end := ed.Selection()

	openGraph(t, ts, buildCFGBinary(t))
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	require.True(t, ts.shell.disasmFront, "not in the main panel")
	require.True(t, ts.focused(&ts.shell.cfg.tag), "not in the main panel")
	ts.press(key.NameDownArrow, 0)
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	require.False(t, ts.shell.disasmMain, "docked: main %v, view %v", ts.shell.disasmMain, ts.shell.binaryView)
	require.Equal(t, viewGraph, ts.shell.binaryView, "docked: main %v, view %v", ts.shell.disasmMain, ts.shell.binaryView)
	require.True(t, ts.focused(&ts.shell.cfg.tag), "docked: main %v, view %v", ts.shell.disasmMain, ts.shell.binaryView)
	ts.focus(ed)
	s, e := ed.Selection()
	require.Equal(t, text, ed.Text(), "editor changed")
	require.Equal(t, start, s, "editor changed")
	require.Equal(t, end, e, "editor changed")
	ts.press("Z", key.ModCtrl)
	ts.frame()
	require.Equal(t, before, ed.Text(), "undo lost")
}

// chainCFG is a real graph of the given number of blocks, each but the last
// two lines of code and a conditional jump over the next one.
func chainCFG(t *testing.T, blocks, lines int) (app.Analysis, *toolchain.CFG) {
	t.Helper()
	d := &toolchain.Disassembly{Syntax: "intel", Sections: []string{".text"}}
	add := func(opcodes, text string) *toolchain.Insn {
		d.Insns = append(d.Insns, toolchain.Insn{Addr: 0x401000 + uint64(len(d.Insns)), Size: 1, Opcodes: opcodes, Text: text})
		return &d.Insns[len(d.Insns)-1]
	}
	for b := range blocks {
		for range lines {
			add("90", "nop")
		}
		if b < blocks-1 {
			in := add("74 00", "je next")
			in.HasTarget, in.Target = true, 0x401000+uint64((b+1)*(lines+1))
		}
	}
	add("c3", "ret")
	g, err := toolchain.ControlFlow(t.Context(), d, &toolchain.ELFInfo{Machine: "EM_X86_64"}, 0)
	require.NoError(t, err)
	require.Len(t, g.Blocks, blocks, "%d blocks, want %d", len(g.Blocks), blocks)
	a := testStaticSnapshot(d).Analysis
	a.Graph = g
	return a, g
}

func TestCFGViewFrameAllocs(t *testing.T) {
	if raceEnabled() {
		t.Log("not measured: the race detector changes allocation counts")
		return
	}
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	measure := func(blocks, lines int) float64 {
		a, _ := chainCFG(t, blocks, lines)
		var router input.Router
		frame := cfgFrame(shell, &router, a)
		frame()
		frame()
		require.Contains(t, labels(&router), "nop", "nothing was drawn")
		return testing.AllocsPerRun(50, frame)
	}
	for _, tc := range []struct {
		name                     string
		blocks, lines, more, big int
	}{
		{"blocks", 20, 2, 500, 2},
		{"lines", 1, 100, 1, 5000},
	} {
		small, large := measure(tc.blocks, tc.lines), measure(tc.more, tc.big)
		assert.LessOrEqual(t, large, small+10, "%s: allocations grew with the graph: %v ->", tc.name, small)
		t.Logf("%s: %v, %v", tc.name, small, large)
	}
}

func TestCFGViewRender(t *testing.T) {
	exe := buildCFGBinary(t)
	for _, themeID := range config.ListThemes("") {
		t.Run(themeID, func(t *testing.T) {
			ts := newTestShell(t, func(c *config.Config) { c.Theme = themeID })
			openGraph(t, ts, exe)
			for _, size := range [][2]int{{1280, 800}, {900, 650}} {
				ts.w, ts.h = size[0], size[1]
				for _, inMain := range []bool{false, true} {
					ts.shell.disasmMain, ts.shell.disasmFront = inMain, inMain
					ts.shell.activeInspectorTab = inspectorTabDisasm
					if inMain {
						ts.shell.activeInspectorTab = inspectorTabStack
					}
					for _, zoom := range []float32{0.25, 1, 1.5} {
						ts.shell.cfg.zoom = zoom
						ts.frame()
						ts.frame()
					}
					require.Contains(t, labels(&ts.router), "Fit", "%v main %v: no graph header", size, inMain)
				}
				// In the inspector the graph is larger than the canvas at full zoom.
				ts.shell.disasmMain, ts.shell.disasmFront = false, false
				ts.shell.activeInspectorTab = inspectorTabDisasm
				ts.shell.cfg.zoom = 1.5
				ts.frame()
				ts.shell.cfg.btnFit.Click()
				ts.frame()
				z := ts.shell.cfg.zoom
				require.GreaterOrEqual(t, z, float32(0.25), "%v", size)
				require.Less(t, z, float32(1.5), "%v", size)
			}
		})
	}
}

// A block wider than the canvas starts at its left edge, where its lines begin,
// also when no instruction is selected to reveal.
func TestCFGViewShowsLeftOfWideEntry(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	d := &toolchain.Disassembly{Syntax: "intel", Sections: []string{".text"}, Insns: []toolchain.Insn{
		{Addr: 0x401000, Size: 1, Opcodes: "90", Text: "mov    QWORD PTR [rbp-0x18],0x1122334455667788"},
		{Addr: 0x401001, Size: 1, Opcodes: "c3", Text: "ret"},
	}}
	g, err := toolchain.ControlFlow(t.Context(), d, &toolchain.ELFInfo{Machine: "EM_X86_64"}, 0)
	require.NoError(t, err)
	a := testStaticSnapshot(d).Analysis
	a.Graph = g
	const width = 150
	var router input.Router
	var ops op.Ops
	shell.layoutCFGCanvas(newTestLayoutContext(&ops, &router, width, 300), a)
	entry := g.Blocks[0]
	w := float32(entry.W) * shell.cfg.cw
	require.Greater(t, w, float32(width), "the block is %v px wide: not wider than the canvas", w)
	left := shell.cfg.screen(float32(entry.X), 0).X
	require.GreaterOrEqual(t, left, float32(0), "the block starts at x")
	require.LessOrEqual(t, left, float32(width/2), "the block starts at x")
}

// The paging keys move the view, not the selection, and only with the canvas
// focused.
func TestCFGViewPagingKeys(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	a, g := chainCFG(t, 40, 3)
	const width, height = 100, 200
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.layoutCFGCanvas(newTestLayoutContext(&ops, &router, width, height), a)
		router.Frame(&ops)
	}
	press := func(name key.Name) f32.Point {
		router.Queue(key.Event{Name: name, State: key.Press})
		frame()
		return shell.cfg.off
	}
	shell.cfg.zoom = 1.5
	frame()
	frame()
	start := shell.cfg.off
	require.Equal(t, start, press(key.NamePageDown), "moved without focus")

	click(&router, f32.Pt(1, 1))
	frame()
	frame()
	start = shell.cfg.off
	bottom := float32(g.H+2*cfgMarginRows)*shell.cfg.ch - height
	right := float32(g.W+2*cfgMarginCols)*shell.cfg.cw - width
	require.Greater(t, bottom, float32(2*height), "the graph is too short for the test")
	require.Positive(t, right, "the graph is too narrow for the test")
	page := height - shell.cfg.ch

	assert.InDelta(t, start.Y+page, press(key.NamePageDown).Y, 0.01, "PgDn")
	assert.InDelta(t, start.Y, press(key.NamePageUp).Y, 0.01, "PgUp")
	assert.InDelta(t, bottom, press(key.NameEnd).Y, 0.01, "End")
	assert.InDelta(t, 0, press(key.NameHome).Y, 0.01, "Home")
	shell.cfg.off.X = 0
	assert.InDelta(t, min(width-shell.cfg.cw, right), press(key.NameRightArrow).X, 0.01, "Right")
	assert.InDelta(t, 0, press(key.NameLeftArrow).X, 0.01, "Left")
}

func TestCFGEdgeStyleSemanticAndCVD(t *testing.T) {
	for _, themeID := range config.ListThemes("") {
		p, ok := config.BuiltinPalette(themeID)
		require.True(t, ok, themeID)

		takenCol, takenW, takenDash := cfgEdgeStyle(p, toolchain.CFGEdge{Kind: toolchain.EdgeTaken})
		nextCol, nextW, nextDash := cfgEdgeStyle(p, toolchain.CFGEdge{Kind: toolchain.EdgeNext})
		loopCol, loopW, loopDash := cfgEdgeStyle(p, toolchain.CFGEdge{Kind: toolchain.EdgeTaken, Back: true})
		jmpCol, jmpW, jmpDash := cfgEdgeStyle(p, toolchain.CFGEdge{Kind: toolchain.EdgeJump})

		assert.Equal(t, p.Success, takenCol, themeID)
		assert.Equal(t, 2, takenW, themeID)
		assert.False(t, takenDash, themeID)

		assert.Equal(t, p.TextMuted, nextCol, themeID)
		assert.Equal(t, 1, nextW, themeID)
		assert.True(t, nextDash, themeID)

		assert.Equal(t, p.Warning, loopCol, themeID)
		assert.Equal(t, 3, loopW, themeID)
		assert.False(t, loopDash, themeID)

		assert.Equal(t, p.TextMuted, jmpCol, themeID)
		assert.Equal(t, 1, jmpW, themeID)
		assert.False(t, jmpDash, themeID)
	}
}

func TestCFGZoomReadoutAndMinimap(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.w, ts.h = 1600, 900
	openGraph(t, ts, buildCFGBinary(t))
	ts.shell.btnDisasmPlace.Click()
	ts.settle()
	assert.Contains(t, labels(&ts.router), "100%")

	ts.shell.cfg.btnIn.Click()
	ts.settle()
	assert.Contains(t, labels(&ts.router), "125%")

	ts.shell.cfg.btnOut.Click()
	ts.frame()
	ts.shell.cfg.btnOut.Click()
	ts.settle()
	assert.Contains(t, labels(&ts.router), "75%")

	// Small graphs (<= 12 blocks) do not show a minimap.
	assert.True(t, ts.shell.cfg.minimapRect.Empty(), "small graph should not show minimap")

	// Large graphs (> 12 blocks) show an interactive minimap that pans without selecting.
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	a, _ := chainCFG(t, 24, 3)
	a.Selected = 0
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.layoutCFGCanvas(newTestLayoutContext(&ops, &router, 600, 400), a)
		router.Frame(&ops)
	}
	shell.cfg.zoom = 1.0
	frame()
	frame()
	mr := shell.cfg.minimapRect
	require.False(t, mr.Empty(), "large graph should show minimap")
	inner := shell.cfg.minimapInner
	before := shell.cfg.off
	at := f32.Pt(float32(inner.Min.X+inner.Dx()/2), float32(inner.Max.Y-2))
	click(&router, at)
	frame()
	frame()
	assert.NotEqual(t, before, shell.cfg.off, "clicking minimap should pan")
	assert.Equal(t, 0, a.Selected, "clicking minimap must not select an instruction")
}
