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
	"gioui.org/io/pointer"
	"gioui.org/op"
)

// buildViewsBinary links a program with a string that an instruction refers to,
// one that none does, and a symbol in data.
func buildViewsBinary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src, obj, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	const code = `.intel_syntax noprefix
.globl _start
.text
_start:
	nop
	lea rsi, [rip+used]
	ret
	jmp _start
.section .rodata
used: .asciz "referenced"
unused: .asciz "orphan text"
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

func TestBinaryViewsRender(t *testing.T) {
	t.Parallel()
	exe := buildViewsBinary(t)
	for _, themeID := range config.ListThemes("") {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()
			cfg := config.DefaultConfig()
			cfg.Theme = themeID
			ctrl, shell := newStaticTestShell(t, cfg)
			ctrl.OpenBinary(exe)
			waitAnalysis(t, ctrl)
			shell.activeInspectorTab = inspectorTabDisasm

			var router input.Router
			var ops op.Ops
			for _, view := range []binaryView{viewListing, viewOverview, viewSymbols, viewStrings, viewRefs, viewSearch} {
				shell.binaryView = view
				ops.Reset()
				shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
				router.Frame(&ops)
				if view == viewSymbols || view == viewStrings {
					if len(shell.binaryShownRows) == 0 {
						t.Errorf("view %d: no rows", view)
					}
				}
			}
		})
	}
}

func TestSymbolFilterRunsOnce(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(buildViewsBinary(t))
	waitAnalysis(t, ctrl)
	shell.binaryView = viewSymbols
	shell.binaryFilter.SetText("START")
	frame := staticFrame(shell, ctrl.Snapshot())
	for range 100 {
		frame()
	}
	if shell.filterPasses != 1 {
		t.Fatalf("%d filter passes for 100 frames", shell.filterPasses)
	}
	if n := len(shell.binaryItems); n == 0 || !strings.Contains(ctrl.Snapshot().Analysis.Info.Symbols[shell.binaryItems[0]].Name, "start") {
		t.Fatalf("filtered = %v", shell.binaryItems)
	}
	shell.binaryFilter.SetText("no such symbol")
	frame()
	if shell.filterPasses != 2 || len(shell.binaryItems) != 0 {
		t.Fatalf("passes=%d items=%v", shell.filterPasses, shell.binaryItems)
	}
}

func TestStringJumpsToUser(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(buildViewsBinary(t))
	waitAnalysis(t, ctrl)
	shell.binaryView = viewStrings

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 500, 600), ctrl.Snapshot())
		router.Frame(&ops)
	}
	click := func(text string) {
		shell.binaryView = viewStrings
		frame()
		for i, s := range ctrl.Snapshot().Analysis.Info.Strings {
			if s.Text == text {
				shell.binaryRowFor(i).click.Click()
				frame()
				frame()
				return
			}
		}
		t.Fatalf("no string %q", text)
	}

	click("orphan text")
	if shell.binaryMsg != "no direct reference found" || shell.binaryView != viewStrings {
		t.Fatalf("msg=%q view=%d", shell.binaryMsg, shell.binaryView)
	}
	click("referenced")
	a := ctrl.Snapshot().Analysis
	if a.Selected < 0 || !strings.HasPrefix(a.Listing.Insns[a.Selected].Text, "lea") || !a.CanBack {
		t.Fatalf("selected=%d canBack=%v", a.Selected, a.CanBack)
	}
	if shell.binaryView != viewListing {
		t.Fatalf("view = %d, want the listing", shell.binaryView)
	}
}

func TestImportJumpsToCaller(t *testing.T) {
	ctrl, _ := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary("/usr/bin/true")
	waitAnalysis(t, ctrl)
	if err := ctrl.GotoImport("__cxa_finalize"); err != nil {
		t.Fatal(err)
	}
	a := ctrl.Snapshot().Analysis
	in := a.Listing.Insns[a.Selected]
	if name, _ := a.Info.ImportAt(in.Ref); name != "__cxa_finalize" || !strings.HasPrefix(in.Text, "call") {
		t.Fatalf("selected %q <%s>", in.Text, in.Symbol)
	}
}

// TestReferencesAndSearchViews goes from a search hit to what refers to it.
func TestReferencesAndSearchViews(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(buildViewsBinary(t))
	waitAnalysis(t, ctrl)

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 500, 600), ctrl.Snapshot())
		router.Frame(&ops)
	}
	shell.dispatch(newTestLayoutContext(&ops, &router, 500, 600), app.CmdBinarySearch, ctrl.Snapshot())
	if shell.binaryView != viewSearch || shell.activeInspectorTab != inspectorTabDisasm {
		t.Fatalf("view %d tab %v", shell.binaryView, shell.activeInspectorTab)
	}
	shell.binaryFilter.SetText("RET")
	frame()
	deadline := time.Now().Add(10 * time.Second)
	for ctrl.Snapshot().Analysis.Searching && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	frame()
	hits := ctrl.Snapshot().Analysis.Hits
	if len(hits) != 1 || !slices.Equal(shownItems(shell), hits) {
		t.Fatalf("hits=%v rows=%v", hits, shell.binaryShownRows)
	}
	shell.binaryRowFor(0).click.Click()
	frame()
	frame()
	if a := ctrl.Snapshot().Analysis; a.Selected != hits[0] || !a.CanBack || shell.binaryView != viewListing {
		t.Fatalf("selected=%d canBack=%v view=%d", a.Selected, a.CanBack, shell.binaryView)
	}

	// Only the jmp refers to _start; its row goes there.
	ctrl.SelectInsn(0)
	shell.binaryView = viewRefs
	frame()
	a := ctrl.Snapshot().Analysis
	jmp := slices.IndexFunc(a.Listing.Insns, func(in toolchain.Insn) bool { return strings.HasPrefix(in.Text, "jmp") })
	if !slices.Equal(shownItems(shell), []int{jmp}) {
		t.Fatalf("rows = %v, want the jmp at %d", shownItems(shell), jmp)
	}
	shell.binaryRowFor(0).click.Click()
	frame()
	frame()
	if a := ctrl.Snapshot().Analysis; a.Selected != jmp || shell.binaryView != viewListing {
		t.Fatalf("selected=%d view=%d", a.Selected, shell.binaryView)
	}
}

// TestRowsFarApartAreClickable clicks, with pointer events, two visible rows
// whose items are 512 apart, the size of the row pool.
func TestRowsFarApartAreClickable(t *testing.T) {
	// _start, zz_a, 511 fillers, zz_b: the two jumps are instructions 1 and 513.
	var code, data strings.Builder
	code.WriteString(".intel_syntax noprefix\n.globl _start\n_start:\n\tnop\nzz_a:\n\tjmp _start\n")
	for i := range 511 {
		fmt.Fprintf(&code, "l%d:\n\tnop\n", i)
		data.WriteString(".asciz \"filler\"\n")
	}
	code.WriteString("zz_b:\n\tjmp _start\n\tlea rsi, [rip+s1]\n\tlea rsi, [rip+s2]\n")
	code.WriteString(".section .rodata\ns1: .asciz \"zzfirst\"\n" + data.String() + "s2: .asciz \"zzsecond\"\n")
	dir := t.TempDir()
	src, obj, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	if err := os.WriteFile(src, []byte(code.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"as", "--64", src, "-o", obj}, {"ld", obj, "-o", exe}} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
	}

	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(exe)
	waitAnalysis(t, ctrl)
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 500, 600), ctrl.Snapshot())
		router.Frame(&ops)
	}
	// rows returns where the result rows are, top to bottom.
	rows := func() []image.Rectangle {
		var found []image.Rectangle
		for _, n := range router.AppendSemantics(nil) {
			if strings.HasPrefix(n.Desc.Description, "Go to ") {
				found = append(found, n.Desc.Bounds)
			}
		}
		slices.SortFunc(found, func(a, b image.Rectangle) int { return a.Min.Y - b.Min.Y })
		return found
	}

	for _, tc := range []struct {
		name   string
		view   binaryView
		filter string
		want   []int // instruction each row leads to
	}{
		{"hits", viewSearch, "jmp", []int{1, 513}},
		{"references", viewRefs, "", []int{1, 513}},
		{"symbols", viewSymbols, "zz_", []int{1, 513}},
		{"strings", viewStrings, "zz", []int{514, 515}},
	} {
		for row, want := range tc.want {
			ctrl.SelectInsn(0) // what the references are to
			shell.binaryView = tc.view
			shell.binaryFilter.SetText(tc.filter)
			frame()
			deadline := time.Now().Add(10 * time.Second)
			for ctrl.Snapshot().Analysis.Searching && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			frame()
			found := rows()
			if len(found) != 2 {
				t.Fatalf("%s: %d rows, want 2", tc.name, len(found))
			}
			at := f32.Pt(float32(found[row].Min.X+20), float32(found[row].Min.Y+found[row].Max.Y)/2)
			router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
			frame()
			router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
			frame()
			frame()
			if got := ctrl.Snapshot().Analysis.Selected; got != want {
				t.Errorf("%s row %d: selected %d, want %d", tc.name, row, got, want)
			}
		}
	}
}

func TestPartialCoverageNoted(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(buildViewsBinary(t))
	waitAnalysis(t, ctrl)
	ctrl.SelectInsn(0)
	var router input.Router
	var ops op.Ops
	for _, view := range []binaryView{viewRefs, viewSearch} {
		for _, partial := range []bool{false, true} {
			snap := ctrl.Snapshot()
			snap.Analysis.Partial = partial // a capped file is too big to build here
			shell.binaryView = view
			ops.Reset()
			shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 900, 600), snap)
			router.Frame(&ops)
			noted := slices.ContainsFunc(router.AppendSemantics(nil), func(n input.SemanticNode) bool {
				return strings.Contains(n.Desc.Label, "only the loaded part is covered")
			})
			if noted != partial {
				t.Errorf("view %d, partial %v: noted %v", view, partial, noted)
			}
		}
	}
}

// shownItems returns what the result rows of the last frame show.
func shownItems(s *Shell) []int {
	var items []int
	for _, j := range s.binaryShownRows {
		items = append(items, s.binaryRowFor(j).item)
	}
	return items
}
