package panels

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	"github.com/stretchr/testify/require"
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
	return app.StateSnapshot{Analysis: app.Analysis{Name: "prog", Path: "/tmp/prog", Opened: true, Listing: d, Selected: -1}}
}

func newStaticTestShell(t *testing.T, cfg config.Config) (*app.Controller, *Shell) {
	t.Helper()
	ctrl := app.NewController(cfg, "", "", []toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, newStubDebugEngine(), nil)
	t.Cleanup(ctrl.Close)
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	shell.inspectorHidden = false // it starts closed
	t.Cleanup(shell.Close)
	return ctrl, shell
}

// openTestBinary opens a small system executable and waits for its listing.
func openTestBinary(t *testing.T, ctrl *app.Controller) {
	t.Helper()
	ctrl.OpenBinary("/bin/true")
	waitAnalysis(t, ctrl)
}

// waitAnalysis waits longer than a disassembly may take, which is two minutes
// under the race detector, so a slow machine does not fail the test.
func waitAnalysis(t testing.TB, ctrl *app.Controller) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for ctrl.Snapshot().Analysis.Busy && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	a := ctrl.Snapshot().Analysis
	require.False(t, a.Busy, "the analysis did not end in time")
	require.NotNil(t, a.Listing, "no listing: %q", a.Err)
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
		waitUntilTrue(t, fmt.Sprintf("debug state %v", want), func() bool { return ctrl.Snapshot().DebugState == want })
	}

	require.True(t, staticShown(), "idle: static listing not shown")
	ctrl.StartDebug("nop", ctrl.Snapshot().ActiveTabID)
	waitState(app.DebugStopped)
	require.False(t, staticShown(), "stopped session: static listing still shown")
	ctrl.StopDebug()
	waitState(app.DebugIdle)
	require.True(t, staticShown(), "after stop: static listing not shown again")
}

func TestStaticRowPoolBounded(t *testing.T) {
	_, shell := newStaticTestShell(t, config.DefaultConfig())
	const n = 500_000
	frame := staticFrame(shell, testStaticSnapshot(testListing(n)))
	frame()
	shell.staticList.ScrollTo(n - 1)
	frame()
	frame()

	got := len(shell.staticRows)
	require.Equal(t, staticRowPool, got, "pool holds %d slots, want %d", got, staticRowPool)
	shown := shell.staticShownRows
	// The list may lay rows out backwards, so shown is not ordered.
	require.Contains(t, shown, n-1, "last instruction not shown after scrolling to the end")
}

func TestStaticRowClickSelects(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	openTestBinary(t, ctrl)
	frame := staticFrame(shell, ctrl.Snapshot())
	frame()
	shell.staticRowFor(2).click.Click()
	frame()
	require.Equal(t, 2, ctrl.Snapshot().Analysis.Selected, "selected")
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
	require.Same(t, old, r)
	require.Equal(t, 3+staticRowPool, r.index)
	require.False(t, r.click.Clicked(gtx), "stale click delivered to the new row")
	require.False(t, r.follow.Clicked(gtx), "stale click delivered to the new row")
}

func TestBinaryKeys(t *testing.T) {
	ts := newTestShell(t, nil)
	openTestBinary(t, ts.ctrl)
	d := ts.ctrl.Snapshot().Analysis.Listing
	// A direct call or jump whose destination is in the listing.
	from, to := -1, -1
	for i, in := range d.Insns {
		if j, ok := d.Find(in.Target, in.Section); in.HasTarget && ok && d.Insns[j].Addr == in.Target && j != i {
			from, to = i, j
			break
		}
	}
	if from < 0 {
		t.Skip("/bin/true has no direct branch")
	}
	selected := func() int { return ts.ctrl.Snapshot().Analysis.Selected }
	ts.focus(ts.shell.editor)

	ts.press("G", key.ModCtrl)
	ts.frame()
	require.Equal(t, inspectorTabDisasm, ts.shell.activeInspectorTab, "Ctrl+G")
	require.True(t, ts.focused(&ts.shell.gotoInput), "Ctrl+G: field focused")
	ts.shell.gotoInput.SetText("nope")
	ts.press(key.NameReturn, 0)
	require.Equal(t, `unknown symbol "nope"`, ts.shell.gotoErr, "error = %q", ts.shell.gotoErr)
	require.True(t, ts.focused(&ts.shell.gotoInput), "error = %q", ts.shell.gotoErr)
	ts.shell.gotoInput.SetText(fmt.Sprintf("0x%x", d.Insns[from].Addr))
	ts.press(key.NameReturn, 0)
	ts.frame()
	require.Equal(t, from, selected(), "goto: selected")
	require.Empty(t, ts.shell.gotoErr, "goto")
	require.True(t, ts.focused(&ts.shell.subFocus), "goto: subFocus")
	ts.press(key.NameReturn, 0) // follow
	ts.frame()
	require.Equal(t, to, selected(), "Enter: selected")
	pos := ts.shell.staticList.Position
	require.GreaterOrEqual(t, to, pos.First, "destination %d not in view: %d+%d", to, pos.First, pos.Count)
	require.Less(t, to, pos.First+pos.Count, "destination %d not in view: %d+%d", to, pos.First, pos.Count)
	ts.press(key.NameLeftArrow, key.ModAlt)
	ts.frame()
	require.Equal(t, from, selected(), "Alt+Left: selected")
	ts.press(key.NameRightArrow, key.ModAlt)
	ts.frame()
	require.Equal(t, to, selected(), "Alt+Right: selected")
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameDownArrow, 0)
	ts.press(key.NameUpArrow, 0)
	require.Equal(t, to+1, selected(), "arrows: selected")
	ts.press("G", key.ModCtrl)
	ts.press(key.NameEscape, 0)
	ts.frame()
	require.True(t, ts.focused(ts.shell.editor), "Escape did not return to the editor")

	ts.ctrl.CloseBinary()
	ts.frame()
	require.Empty(t, ts.shell.staticFile, "closed binary still remembered")
}

func TestCloseBinaryCommand(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	var router input.Router
	var ops op.Ops
	ctrl.OpenBinary("/bin/true")
	waitAnalysis(t, ctrl)
	a := ctrl.Snapshot().Analysis
	require.True(t, a.Opened, "analysis = %+v", a)
	require.Equal(t, "true", a.Name, "analysis = %+v", a)

	shell.dispatch(newTestLayoutContext(&ops, &router, 1280, 800), app.CmdCloseBinary, ctrl.Snapshot())
	a = ctrl.Snapshot().Analysis
	require.False(t, a.Opened, "binary still open: %+v", a)
	require.Nil(t, a.Listing, "binary still open: %+v", a)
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
			ctrl.SelectInsn(1)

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
	require.LessOrEqual(t, large, small+5, "allocations grew with the listing: %v ->", small)
	t.Logf("allocations per frame: %v, %v", small, large)
}

func TestStaticCopyPanel(t *testing.T) {
	text, label := app.FormatListingText(testListing(25_000), 20_000)
	got := strings.Count(text, "nop")
	require.Equal(t, 10_000, got, "copied %d instructions, want 10000", got)
	// 20000 sits in the middle of the copied range.
	require.Contains(t, text, fmt.Sprintf("0x%016X", 0x401000+15_000), "copied range does not surround the selection")
	require.NotContains(t, text, fmt.Sprintf("0x%016X", 0x401000+14_999), "copied range does not surround the selection")
	require.Equal(t, "disassembly (10000 of 25000 instructions around the selection)", label)
	short, shortLabel := app.FormatListingText(testListing(3), -1)
	require.Equal(t, 3, strings.Count(short, "nop"), "short listing: %q", short)
	require.Equal(t, "disassembly", shortLabel, "short listing: %q", short)
}

// A window that starts further in offers the code before it.
func TestShowEarlierCode(t *testing.T) {
	const label = "Show earlier code…"
	dir := t.TempDir()
	src, obj, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	// More than 32 MiB of listing.
	require.NoError(t, os.WriteFile(src, []byte(".globl _start\n_start:\n.skip 1500000, 0x90\nlast:\n\tret\n"), 0o600))
	for _, args := range [][]string{{"as", "--64", src, "-o", obj}, {"ld", obj, "-o", exe}} {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}
	ts := newTestShell(t, nil)
	ts.ctrl.OpenBinary(exe)
	waitAnalysis(t, ts.ctrl)
	ts.shell.activeInspectorTab = inspectorTabDisasm
	ts.frame()
	require.True(t, ts.ctrl.Snapshot().Analysis.Listing.Truncated)
	require.NotContains(t, labels(&ts.router), label, "at the start of the file")

	require.NoError(t, ts.ctrl.GotoBinary("last"))
	waitAnalysis(t, ts.ctrl)
	ts.frame()
	require.Contains(t, labels(&ts.router), label)
	last := ts.ctrl.Snapshot().Analysis.Listing.Insns[0].Addr
	ts.shell.btnEarlierList.Click()
	ts.frame()
	waitAnalysis(t, ts.ctrl)
	ts.frame()
	a := ts.ctrl.Snapshot().Analysis
	require.Equal(t, last, a.Listing.Insns[a.Selected].Addr)
	pos := ts.shell.staticList.Position
	require.Less(t, pos.First, a.Selected, "rows above the one that was first")
	require.Less(t, a.Selected, pos.First+pos.Count, "the one that was first stays in view")
}
