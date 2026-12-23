package panels

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"asm-ide/internal/config"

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
			for _, view := range []binaryView{viewListing, viewOverview, viewSymbols, viewStrings} {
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
