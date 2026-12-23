package panels

import (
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

	"gioui.org/io/input"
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
	if len(hits) != 1 || !slices.Equal(shell.binaryShownRows, hits) {
		t.Fatalf("hits=%v rows=%v", hits, shell.binaryShownRows)
	}
	shell.binaryRowFor(hits[0]).click.Click()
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
	if !slices.Equal(shell.binaryShownRows, []int{jmp}) {
		t.Fatalf("rows = %v, want the jmp at %d", shell.binaryShownRows, jmp)
	}
	shell.binaryRowFor(jmp).click.Click()
	frame()
	frame()
	if a := ctrl.Snapshot().Analysis; a.Selected != jmp || shell.binaryView != viewListing {
		t.Fatalf("selected=%d view=%d", a.Selected, shell.binaryView)
	}
}
