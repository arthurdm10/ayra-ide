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

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
)

// buildCFGBinary links a program with a loop and two calls to f.
func buildCFGBinary(t *testing.T) string {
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
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"as", "--64", src, "-o", obj}, {"ld", obj, "-o", exe}} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
	}
	return exe
}

func waitGraph(t *testing.T, ctrl *app.Controller) app.Analysis {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		a := ctrl.Snapshot().Analysis
		if a.Graph != nil && !a.GraphBusy {
			return a
		}
		if time.Now().After(deadline) {
			t.Fatalf("no graph: %q", a.GraphErr)
		}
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
	if i < 0 {
		t.Fatalf("no %q instruction", prefix)
	}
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
				if shell.cfg.off != scroll {
					t.Fatalf("zoom %v: offset %v after scrolling %v", zoom, shell.cfg.off, scroll)
				}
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
					if got := ctrl.Snapshot().Analysis.Selected; got != insn {
						t.Fatalf("zoom %v scroll %v block %d row %d: selected %d, want %d", zoom, scroll, b, row, got, insn)
					}
					clicks++
				}
			}
			if clicks == 0 {
				t.Fatalf("zoom %v scroll %v: no line was clicked", zoom, scroll)
			}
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
	if shell.cfg.off == before {
		t.Fatal("dragging did not pan")
	}
	if got := ctrl.Snapshot().Analysis.Selected; got != 0 {
		t.Fatalf("a drag selected %d", got)
	}
}

func TestCFGViewKeys(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	d := a.Listing
	selected := func() int { return ts.ctrl.Snapshot().Analysis.Selected }
	if ts.shell.binaryView != viewGraph || !ts.focused(&ts.shell.cfg.tag) {
		t.Fatalf("view %v, canvas focused %v", ts.shell.binaryView, ts.focused(&ts.shell.cfg.tag))
	}

	ts.press(key.NameDownArrow, 0)
	if selected() != a.Graph.Blocks[0].First {
		t.Fatalf("first arrow selected %d", selected())
	}
	call := insnWith(t, d, "call")
	for range call {
		ts.press(key.NameDownArrow, 0) // across the blocks, in address order
	}
	if selected() != call {
		t.Fatalf("Down: selected %d, want %d", selected(), call)
	}
	ts.press(key.NameUpArrow, 0)
	ts.press(key.NameDownArrow, 0)
	if selected() != call {
		t.Fatalf("Up, Down: selected %d, want %d", selected(), call)
	}

	ts.press(key.NameReturn, 0)
	followed := waitGraph(t, ts.ctrl)
	ts.frame()
	f := insnWith(t, d, "nop")
	if followed.Selected != f || followed.Graph.Name != "f" || ts.shell.binaryView != viewGraph {
		t.Fatalf("Enter: selected %d, graph %q, view %v", followed.Selected, followed.Graph.Name, ts.shell.binaryView)
	}
	ts.press(key.NameLeftArrow, key.ModAlt)
	back := waitGraph(t, ts.ctrl)
	ts.frame()
	if back.Selected != call || back.Graph.Name != "_start" || ts.shell.binaryView != viewGraph {
		t.Fatalf("Alt+Left: selected %d, graph %q, view %v", back.Selected, back.Graph.Name, ts.shell.binaryView)
	}

	ts.press(key.NameEscape, 0)
	ts.frame()
	if ts.shell.binaryView != viewListing || selected() != call || !ts.focused(&ts.shell.subFocus) {
		t.Fatalf("Escape: view %v, selected %d", ts.shell.binaryView, selected())
	}
	if a := ts.ctrl.Snapshot().Analysis; a.Graph != nil {
		t.Fatal("a graph is still kept with the view closed")
	}

	ts.shell.paletteChosen = app.CmdBinaryGraph
	ts.frame()
	ts.frame()
	// The window moves focus on a Tab that no handler claims.
	ts.router.MoveFocus(key.FocusForward)
	ts.frame()
	if ts.focused(&ts.shell.cfg.tag) {
		t.Fatal("Tab did not leave the canvas")
	}
}

func TestCFGViewStopsBuilding(t *testing.T) {
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	graph := func() bool { return ts.ctrl.Snapshot().Analysis.Graph != nil }

	ts.shell.activeInspectorTab = inspectorTabStack
	ts.frame()
	if graph() {
		t.Fatal("graph kept behind another tab")
	}
	ts.shell.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	waitGraph(t, ts.ctrl)

	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.startDebugSession()
	ts.frame()
	if graph() || !ts.shell.disasmFront {
		t.Fatalf("debug session: graph %v, front %v", graph(), ts.shell.disasmFront)
	}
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
	if !mark(nil) {
		t.Fatal("a detached block without a predecessor is not marked")
	}
	edge := toolchain.CFGEdge{From: 0, To: 1, Kind: toolchain.EdgeNext, Points: []toolchain.CFGPoint{{X: 10, Y: 4}, {X: 10, Y: 7}}}
	if mark([]toolchain.CFGEdge{edge}) {
		t.Fatal("a block with an incoming edge is marked")
	}
}

func TestCFGViewCallers(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	f := insnWith(t, a.Listing, "nop")
	ts.ctrl.SelectInsn(f)
	a = waitGraph(t, ts.ctrl)
	ts.frame()
	if !slices.Contains(labels(&ts.router), "called from 2 places") {
		t.Fatalf("labels = %q", labels(&ts.router))
	}
	ts.shell.cfg.btnCallers.Click()
	ts.frame()
	ts.frame()
	if ts.shell.binaryView != viewRefs || ts.ctrl.Snapshot().Analysis.Selected != f {
		t.Fatalf("view %v, selected %d", ts.shell.binaryView, ts.ctrl.Snapshot().Analysis.Selected)
	}
	if !slices.Contains(labels(&ts.router), fmt.Sprintf("2 references to 0x%x", a.Listing.Insns[f].Addr)) {
		t.Fatalf("labels = %q", labels(&ts.router))
	}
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
	if !ts.shell.disasmFront || !ts.focused(&ts.shell.cfg.tag) {
		t.Fatal("not in the main panel")
	}
	ts.press(key.NameDownArrow, 0)
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	if ts.shell.disasmMain || ts.shell.binaryView != viewGraph || !ts.focused(&ts.shell.cfg.tag) {
		t.Fatalf("docked: main %v, view %v", ts.shell.disasmMain, ts.shell.binaryView)
	}
	ts.focus(ed)
	if s, e := ed.Selection(); ed.Text() != text || s != start || e != end {
		t.Fatalf("editor changed: %q %d-%d", ed.Text(), s, e)
	}
	ts.press("Z", key.ModCtrl)
	ts.frame()
	if ed.Text() != before {
		t.Fatalf("undo lost: %q", ed.Text())
	}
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
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Blocks) != blocks {
		t.Fatalf("%d blocks, want %d", len(g.Blocks), blocks)
	}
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
		if !slices.Contains(labels(&router), "nop") {
			t.Fatal("nothing was drawn")
		}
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
		if large > small+10 {
			t.Errorf("%s: allocations grew with the graph: %v -> %v", tc.name, small, large)
		}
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
					if !slices.Contains(labels(&ts.router), "Fit") {
						t.Fatalf("%v main %v: no graph header", size, inMain)
					}
				}
				// In the inspector the graph is larger than the canvas at full zoom.
				ts.shell.disasmMain, ts.shell.disasmFront = false, false
				ts.shell.activeInspectorTab = inspectorTabDisasm
				ts.shell.cfg.zoom = 1.5
				ts.frame()
				ts.shell.cfg.btnFit.Click()
				ts.frame()
				if z := ts.shell.cfg.zoom; z < 0.25 || z >= 1.5 {
					t.Fatalf("%v: Fit gave zoom %v", size, z)
				}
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
	if err != nil {
		t.Fatal(err)
	}
	a := testStaticSnapshot(d).Analysis
	a.Graph = g
	const width = 150
	var router input.Router
	var ops op.Ops
	shell.layoutCFGCanvas(newTestLayoutContext(&ops, &router, width, 300), a)
	entry := g.Blocks[0]
	if w := float32(entry.W) * shell.cfg.cw; w <= width {
		t.Fatalf("the block is %v px wide: not wider than the canvas", w)
	}
	if left := shell.cfg.screen(float32(entry.X), 0).X; left < 0 || left > width/2 {
		t.Fatalf("the block starts at x=%v in a canvas %d px wide", left, width)
	}
}
