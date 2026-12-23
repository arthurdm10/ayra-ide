package panels

import (
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/op"
)

// testListing builds a listing of n instructions at consecutive addresses, with
// a label every 16 and a symbol that the text does not already show.
func testListing(n int) *toolchain.Disassembly {
	d := &toolchain.Disassembly{Syntax: "intel", Sections: []string{".text"}, Insns: make([]toolchain.Insn, n)}
	for i := range d.Insns {
		in := &d.Insns[i]
		*in = toolchain.Insn{Addr: 0x401000 + uint64(i), Size: 1, Opcodes: "90", Text: "nop", Symbol: "data+0x4"}
		if i%16 == 0 {
			in.Label = "f"
		}
	}
	return d
}

func testStaticSnapshot(d *toolchain.Disassembly) app.StateSnapshot {
	return app.StateSnapshot{Analysis: app.Analysis{Name: "prog", Path: "/tmp/prog", Opened: true, Listing: d}}
}

func newStaticTestShell(t *testing.T, cfg config.Config) (*app.Controller, *Shell) {
	t.Helper()
	ctrl := app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, newStubDebugEngine(), nil)
	t.Cleanup(ctrl.Close)
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)
	return ctrl, shell
}

// openTestBinary opens a small system executable and waits for its listing.
func openTestBinary(t *testing.T, ctrl *app.Controller) {
	t.Helper()
	ctrl.OpenBinary("/bin/true")
	waitAnalysis(t, ctrl)
}

func waitAnalysis(t *testing.T, ctrl *app.Controller) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for ctrl.Snapshot().Analysis.Busy && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if a := ctrl.Snapshot().Analysis; a.Listing == nil {
		t.Fatalf("no listing: %q", a.Err)
	}
}

func staticFrame(s *Shell, snap app.StateSnapshot) func() {
	var router input.Router
	var ops op.Ops
	return func() {
		ops.Reset()
		s.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 500, 600), snap)
		router.Frame(&ops)
	}
}

func TestStaticDisasmShownWhenIdle(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	openTestBinary(t, ctrl)
	shell.activeInspectorTab = inspectorTabDisasm

	var router input.Router
	var ops op.Ops
	staticShown := func() bool {
		shell.staticShownRows = shell.staticShownRows[:0]
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
		return len(shell.staticShownRows) > 0
	}
	waitState := func(want app.DebugState) {
		deadline := time.Now().Add(2 * time.Second)
		for ctrl.Snapshot().DebugState != want && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if got := ctrl.Snapshot().DebugState; got != want {
			t.Fatalf("debug state = %v, want %v", got, want)
		}
	}

	if !staticShown() {
		t.Fatal("idle: static listing not shown")
	}
	ctrl.StartDebug("nop")
	waitState(app.DebugStopped)
	if staticShown() {
		t.Fatal("stopped session: static listing still shown")
	}
	ctrl.StopDebug()
	waitState(app.DebugIdle)
	if !staticShown() {
		t.Fatal("after stop: static listing not shown again")
	}
}

func TestStaticRowPoolBounded(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	const n = 500_000
	frame := staticFrame(shell, testStaticSnapshot(testListing(n)))
	frame()
	shell.staticList.ScrollTo(n - 1)
	frame()
	frame()

	if got := len(shell.staticRows); got != staticRowPool {
		t.Fatalf("pool holds %d slots, want %d", got, staticRowPool)
	}
	shown := shell.staticShownRows
	// The list may lay rows out backwards, so shown is not ordered.
	if !slices.Contains(shown, n-1) {
		t.Fatalf("last instruction not shown after scrolling to the end: %v", shown)
	}
	want := shown[len(shown)/2]
	shell.staticRowFor(want).click.Click()
	frame()
	if shell.staticSel != want {
		t.Fatalf("selected %d, want %d", shell.staticSel, want)
	}
}

func TestStaticRowSlotReset(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	var router input.Router
	var ops op.Ops
	gtx := newTestLayoutContext(&ops, &router, 500, 600)

	old := shell.staticRowFor(3)
	old.click.Click()
	old.follow.Click()
	r := shell.staticRowFor(3 + staticRowPool)
	if r != old || r.index != 3+staticRowPool {
		t.Fatalf("slot = %p index %d, want the slot of row 3 owned by row %d", r, r.index, 3+staticRowPool)
	}
	if r.click.Clicked(gtx) || r.follow.Clicked(gtx) {
		t.Fatal("stale click delivered to the new row")
	}
}

func TestStaticListingKeepsSelectionByAddress(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	d := testListing(100)
	staticFrame(shell, testStaticSnapshot(d))()
	shell.staticSel = 40

	// The same file again with one instruction fewer before the selection.
	next := &toolchain.Disassembly{Syntax: "att", Sections: d.Sections, Insns: d.Insns[1:]}
	staticFrame(shell, testStaticSnapshot(next))()
	if shell.staticSel != 39 {
		t.Fatalf("selection = %d, want 39", shell.staticSel)
	}

	other := testStaticSnapshot(testListing(100))
	other.Analysis.Path = "/tmp/other"
	staticFrame(shell, other)()
	if shell.staticSel != -1 {
		t.Fatalf("selection = %d after another file, want -1", shell.staticSel)
	}
}

func TestOpenBinaryPrompt(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	var router input.Router
	var ops op.Ops
	shell.dispatch(newTestLayoutContext(&ops, &router, 1280, 800), app.CmdOpenBinary, ctrl.Snapshot())
	if shell.explorer.mode != explorerModeOpenBinary || shell.activeInspectorTab != inspectorTabDisasm {
		t.Fatalf("mode %v tab %v after Open Binary", shell.explorer.mode, shell.activeInspectorTab)
	}

	shell.explorer.submitPrompt(ctrl, "")
	if shell.explorer.inlineErr != "Enter a file path." {
		t.Fatalf("inline error = %q", shell.explorer.inlineErr)
	}
	shell.explorer.submitPrompt(ctrl, "/bin/true")
	if shell.explorer.mode != explorerModeNone {
		t.Fatalf("prompt still open: %v", shell.explorer.mode)
	}
	waitAnalysis(t, ctrl)
	if a := ctrl.Snapshot().Analysis; !a.Opened || a.Name != "true" {
		t.Fatalf("analysis = %+v", a)
	}

	shell.dispatch(newTestLayoutContext(&ops, &router, 1280, 800), app.CmdCloseBinary, ctrl.Snapshot())
	if a := ctrl.Snapshot().Analysis; a.Opened || a.Listing != nil {
		t.Fatalf("binary still open: %+v", a)
	}
}

func TestStaticDisasmRendersAcrossThemes(t *testing.T) {
	t.Parallel()
	for _, themeID := range config.ListThemes("") {
		t.Run(themeID, func(t *testing.T) {
			t.Parallel()
			cfg := config.DefaultConfig()
			cfg.Theme = themeID
			ctrl, shell := newStaticTestShell(t, cfg)
			openTestBinary(t, ctrl)
			shell.activeInspectorTab = inspectorTabDisasm
			shell.staticSel = 1

			var router input.Router
			var ops op.Ops
			frame := func(w, h int) {
				ops.Reset()
				shell.Layout(newTestLayoutContext(&ops, &router, w, h))
				router.Frame(&ops)
			}
			frame(1280, 800)
			frame(900, 650)

			// The states a real controller reaches only briefly.
			snap := testStaticSnapshot(testListing(100))
			snap.Analysis.Busy, snap.Analysis.Err = true, "objdump failed"
			snap.Analysis.Listing.Truncated = true
			staticFrame(shell, snap)()
			snap.Analysis.Listing = nil
			staticFrame(shell, snap)()
		})
	}
}

func raceEnabled() bool {
	info, ok := debug.ReadBuildInfo()
	if ok {
		for _, s := range info.Settings {
			if s.Key == "-race" {
				return s.Value == "true"
			}
		}
	}
	return false
}

func TestStaticDisasmFrameAllocs(t *testing.T) {
	if raceEnabled() {
		// Not t.Skip: `make ci` runs with -race and fails on any skipped test.
		t.Log("not measured: the race detector changes allocation counts")
		return
	}
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	measure := func(n int) float64 {
		frame := staticFrame(shell, testStaticSnapshot(testListing(n)))
		frame()
		frame()
		return testing.AllocsPerRun(50, frame)
	}
	small := measure(1000)
	large := measure(500_000)
	if large > small+5 {
		t.Fatalf("allocations grew with the listing: %v -> %v", small, large)
	}
	t.Logf("allocations per frame: %v, %v", small, large)
}

func TestStaticCopyPanel(t *testing.T) {
	text, label := app.FormatListingText(testListing(25_000), 20_000)
	if got := strings.Count(text, "nop"); got != 10_000 {
		t.Fatalf("copied %d instructions, want 10000", got)
	}
	// 20000 sits in the middle of the copied range.
	if !strings.Contains(text, fmt.Sprintf("0x%016X", 0x401000+15_000)) || strings.Contains(text, fmt.Sprintf("0x%016X", 0x401000+14_999)) {
		t.Fatal("copied range does not surround the selection")
	}
	if label != "disassembly (10000 of 25000 instructions around the selection)" {
		t.Fatalf("label = %q", label)
	}
	if text, label := app.FormatListingText(testListing(3), -1); strings.Count(text, "nop") != 3 || label != "disassembly" {
		t.Fatalf("short listing: %q, %q", label, text)
	}
}
