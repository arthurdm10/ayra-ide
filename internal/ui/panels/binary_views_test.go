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
	"gioui.org/io/pointer"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, os.WriteFile(src, []byte(code), 0o600))
	for _, args := range [][]string{{"as", "--64", src, "-o", obj}, {"ld", obj, "-o", exe}} {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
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
					assert.NotEmpty(t, shell.binaryShownRows, "view %d: no rows", view)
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
	require.Equal(t, 1, shell.filterPasses, "%d filter passes for 100 frames", shell.filterPasses)
	require.NotEmpty(t, shell.rowFilter.shown.items, "filtered")
	require.Contains(t, ctrl.Snapshot().Analysis.Info.Symbols[shell.rowFilter.shown.items[0]].Name, "start", "filtered = %v", shell.rowFilter.shown.items)
	shell.binaryFilter.SetText("no such symbol")
	frame()
	require.Equal(t, 2, shell.filterPasses)
	require.Empty(t, shell.rowFilter.shown.items)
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
		require.FailNow(t, fmt.Sprintf("no string %q", text))
	}

	click("orphan text")
	require.Equal(t, "no direct reference found", shell.binaryMsg)
	require.Equal(t, viewStrings, shell.binaryView)
	click("referenced")
	a := ctrl.Snapshot().Analysis
	require.GreaterOrEqual(t, a.Selected, 0, "selected=%d canBack=%v", a.Selected, a.CanBack)
	require.True(t, strings.HasPrefix(a.Listing.Insns[a.Selected].Text, "lea"), "selected=%d canBack=%v", a.Selected, a.CanBack)
	require.True(t, a.CanBack, "selected=%d canBack=%v", a.Selected, a.CanBack)
	require.Equal(t, viewListing, shell.binaryView, "view = %d, want the listing", shell.binaryView)
}

func TestImportJumpsToCaller(t *testing.T) {
	ctrl, _ := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary("/usr/bin/true")
	waitAnalysis(t, ctrl)
	require.NoError(t, ctrl.GotoImport("__cxa_finalize"))
	a := ctrl.Snapshot().Analysis
	in := a.Listing.Insns[a.Selected]
	// Distributions differ: the call goes through the GOT slot or the PLT stub.
	name, ok := a.Info.ImportAt(in.Ref)
	if !ok {
		name = strings.TrimSuffix(in.Symbol, "@plt")
	}
	require.Equal(t, "__cxa_finalize", name, "selected %q <%s>", in.Text, in.Symbol)
	require.True(t, strings.HasPrefix(in.Text, "call"), "selected %q <%s>", in.Text, in.Symbol)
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
	require.Equal(t, viewSearch, shell.binaryView)
	require.Equal(t, inspectorTabDisasm, shell.activeInspectorTab)
	shell.binaryFilter.SetText("RET")
	frame()
	deadline := time.Now().Add(10 * time.Second)
	for ctrl.Snapshot().Analysis.Searching && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	frame()
	hits := ctrl.Snapshot().Analysis.Hits
	require.Len(t, hits, 1, "rows=%v", shell.binaryShownRows)
	require.Equal(t, hits, shownItems(shell), "rows=%v", shell.binaryShownRows)
	shell.binaryRowFor(0).click.Click()
	frame()
	frame()
	followed := ctrl.Snapshot().Analysis
	require.Equal(t, hits[0], followed.Selected, "selected")
	require.True(t, followed.CanBack, "canBack")
	require.Equal(t, viewListing, shell.binaryView)

	// Only the jmp refers to _start; its row goes there.
	ctrl.SelectInsn(0)
	shell.binaryView = viewRefs
	frame()
	a := ctrl.Snapshot().Analysis
	jmp := slices.IndexFunc(a.Listing.Insns, func(in toolchain.Insn) bool { return strings.HasPrefix(in.Text, "jmp") })
	require.Equal(t, []int{jmp}, shownItems(shell), "rows, want the jmp")
	shell.binaryRowFor(0).click.Click()
	frame()
	frame()
	require.Equal(t, jmp, ctrl.Snapshot().Analysis.Selected)
	require.Equal(t, viewListing, shell.binaryView)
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
	require.NoError(t, os.WriteFile(src, []byte(code.String()), 0o600))
	for _, args := range [][]string{{"as", "--64", src, "-o", obj}, {"ld", obj, "-o", exe}} {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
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
			require.Len(t, found, 2, "%s: %d rows, want 2", tc.name, len(found))
			at := f32.Pt(float32(found[row].Min.X+20), float32(found[row].Min.Y+found[row].Max.Y)/2)
			router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
			frame()
			router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
			frame()
			frame()
			assert.Equal(t, want, ctrl.Snapshot().Analysis.Selected, "%s row %d: selected", tc.name, row)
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
			assert.Equal(t, partial, noted, "view %d, partial %v: noted %v", view, partial, noted)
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

// bigInfo has enough symbols to be filtered off the UI thread. Each name ends
// in its index.
func bigInfo(prefix string, n int) *toolchain.ELFInfo {
	info := &toolchain.ELFInfo{Symbols: make([]toolchain.ELFSymbol, n)}
	for i := range info.Symbols {
		info.Symbols[i].Name = fmt.Sprintf("%s_%d", prefix, i)
	}
	return info
}

func TestSymbolFilterInBackground(t *testing.T) {
	ctrl, shell := newStaticTestShell(t, config.DefaultConfig())
	ctrl.OpenBinary(buildViewsBinary(t))
	waitAnalysis(t, ctrl)
	shell.binaryView = viewSymbols
	snap := ctrl.Snapshot()
	old := bigInfo("old", asyncFilterMin)
	snap.Analysis.Info = old

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.layoutStaticDisasm(newTestLayoutContext(&ops, &router, 500, 600), snap)
		router.Frame(&ops)
	}
	settle := func() *filterResult {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			frame()
			r := shell.rowFilter.shown
			if r.key.query == shell.binaryFilter.Text() && r.key.info == snap.Analysis.Info {
				return r
			}
			require.True(t, time.Now().Before(deadline), "no result for %q", shell.binaryFilter.Text())
			time.Sleep(time.Millisecond)
		}
	}
	all := settle() // no query: in the frame
	require.Len(t, all.items, asyncFilterMin)

	// The rows stay while the pass runs, and a newer query wins.
	shell.binaryFilter.SetText("_1")
	frame()
	require.Same(t, all, shell.rowFilter.shown)
	require.NotEmpty(t, shell.binaryShownRows)
	shell.binaryFilter.SetText("_123")
	frame()
	found := settle()
	require.Equal(t, 123, found.items[0])
	shell.rowFilter.wg.Wait()
	frame()
	require.Same(t, found, shell.rowFilter.shown, "a superseded pass took over")

	// Back to the shown query while the other pass has a result waiting: that
	// result is superseded.
	shell.binaryFilter.SetText("_1234")
	frame()
	shell.rowFilter.wg.Wait()
	shell.binaryFilter.SetText("_123")
	frame()
	require.Nil(t, shell.rowFilter.next)
	require.Same(t, found, shell.rowFilter.shown)

	// Rows of the file shown before stay while the new one is filtered, drawn
	// from their own file, and take no click.
	snap.Analysis.Info = bigInfo("old", 2*asyncFilterMin)
	shell.binaryFilter.SetText("_39999") // an index past the next file's end
	before := settle()
	require.GreaterOrEqual(t, before.items[0], asyncFilterMin)
	snap.Analysis.Info = bigInfo("new", asyncFilterMin)
	shell.binaryRowFor(0).click.Click()
	frame()
	require.Same(t, before, shell.rowFilter.shown)
	require.NotEmpty(t, shell.binaryShownRows)
	require.Empty(t, shell.binaryMsg)
	require.Equal(t, viewSymbols, shell.binaryView, "a row of the old file was followed")
	settle()

	// A new file supersedes the rows, even with fewer symbols than they index.
	// Until its own arrive, the old ones are drawn and take no click.
	shell.binaryFilter.SetText("_1999") // only high indexes
	old19 := settle()
	require.Equal(t, 1999, old19.items[0])
	snap.Analysis.Info = bigInfo("new", 10)
	snap.Analysis.Info.Symbols[0].Name = "new_1999"
	shell.binaryRowFor(0).click.Click()
	frame()
	require.Empty(t, shell.binaryMsg)
	require.Equal(t, viewSymbols, shell.binaryView, "a row of the old file was followed")
	require.Equal(t, []int{0}, shell.rowFilter.shown.items, "a short list is filtered at once")

	// Close waits for a pass under way.
	snap.Analysis.Info = old
	shell.binaryFilter.SetText("_5")
	frame()
	require.NotNil(t, shell.rowFilter.next)
	shell.Close()
	require.Nil(t, shell.rowFilter.next)
}

func TestBinaryContextDockAdaptiveLifecycle(t *testing.T) {
	ts := mainDisasm(t)
	s := ts.shell
	ts.settle()

	// Idle static binary in main panel activates Binary Context by default.
	require.True(t, s.binaryContextActive(ts.ctrl.Snapshot()))
	l := labels(&ts.router)
	assert.Contains(t, l, "BINARY CONTEXT")
	assert.Contains(t, l, "CPU Inspector")
	assert.Contains(t, l, "Overview")
	assert.Contains(t, l, "Symbols")
	assert.Contains(t, l, "XREFs")

	// Clicking Symbols and selecting "f" navigates the main listing.
	s.binaryDock.btnSymbols.Click()
	ts.settle()
	require.Equal(t, binaryDockSymbols, s.binaryDock.tab)
	info := ts.ctrl.Snapshot().Analysis.Info
	fIdx := slices.IndexFunc(info.Symbols, func(sym toolchain.ELFSymbol) bool { return sym.Name == "f" })
	require.GreaterOrEqual(t, fIdx, 0, "symbol f not found")
	pos := slices.Index(s.binaryDock.rowFilter.shown.items, fIdx)
	require.GreaterOrEqual(t, pos, 0, "symbol f not in filtered items")
	s.dockRowFor(pos).click.Click()
	ts.settle()
	a := ts.ctrl.Snapshot().Analysis
	require.GreaterOrEqual(t, a.Selected, 0)
	assert.Equal(t, info.Symbols[fIdx].Addr, a.Listing.Insns[a.Selected].Addr)

	// XREFs shows callers to f; clicking jumps to the call site.
	s.binaryDock.btnXrefs.Click()
	ts.settle()
	require.NotEmpty(t, s.binaryDock.shownRows, "no XREFs shown for f")
	target := s.dockRowFor(0).item
	s.dockRowFor(0).click.Click()
	ts.settle()
	assert.Equal(t, target, ts.ctrl.Snapshot().Analysis.Selected)

	// Toggle to CPU Inspector and back.
	s.binaryDock.btnToggleMode.Click()
	ts.settle()
	assert.False(t, s.binaryContextActive(ts.ctrl.Snapshot()))
	assert.Contains(t, labels(&ts.router), "Binary Context")
	s.binaryDock.btnToggleMode.Click()
	ts.settle()
	assert.True(t, s.binaryContextActive(ts.ctrl.Snapshot()))

	// Explicit CPU panel command restores CPU Inspector.
	ts.command(app.CmdFocusStack)
	assert.True(t, s.binaryDock.showCPU)
	assert.Equal(t, inspectorTabStack, s.activeInspectorTab)

	// Reset toggle, then starting a debug session automatically shows CPU Inspector.
	s.binaryDock.showCPU = false
	ts.settle()
	require.True(t, s.binaryContextActive(ts.ctrl.Snapshot()))
	startStoppedWithRichSnap(t, ts, liveSnap(0x401005))
	ts.settle()
	assert.False(t, s.binaryContextActive(ts.ctrl.Snapshot()))
	assert.Contains(t, labels(&ts.router), "REGISTERS")
}
