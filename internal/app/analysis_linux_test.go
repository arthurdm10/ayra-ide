package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const exitProgram = `.intel_syntax noprefix
.globl _start
_start:
	mov eax, 60
	xor edi, edi
	syscall
`

func requireBinutils(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"as", "ld", "objdump"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
}

// buildProgram assembles and links exitProgram with one extra label.
func buildProgram(t *testing.T, label string) string {
	t.Helper()
	dir := t.TempDir()
	src, obj, bin := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, label)
	require.NoError(t, os.WriteFile(src, []byte(exitProgram+label+":\n\tret\n"), 0o600))
	for _, args := range [][]string{{"as", "-o", obj, src}, {"ld", "-o", bin, obj}} {
		out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}
	return bin
}

func analysisController(t *testing.T, dbg *fakeDebugEngine) *Controller {
	t.Helper()
	requireBinutils(t)
	var ctrl *Controller
	if dbg != nil {
		ctrl = NewController(config.DefaultConfig(), "", "", toolchain.NewLinuxBackends(), dbg, nil)
	} else {
		ctrl = NewController(config.DefaultConfig(), "", "", toolchain.NewLinuxBackends(), nil, nil)
	}
	t.Cleanup(ctrl.Close)
	return ctrl
}

// waitAnalysis waits for a finished load that satisfies cond.
func waitAnalysis(t *testing.T, ctrl *Controller, desc string, cond func(Analysis) bool) Analysis {
	t.Helper()
	var a Analysis
	waitUntil(t, 10*time.Second, desc, func() bool {
		a = ctrl.Snapshot().Analysis
		return !a.Busy && cond(a)
	})
	return a
}

func listed(a Analysis) bool { return a.Listing != nil }

func hasLabel(d *toolchain.Disassembly, label string) bool {
	return d != nil && slices.ContainsFunc(d.Insns, func(in toolchain.Insn) bool { return in.Label == label })
}

func buildAndWait(t *testing.T, ctrl *Controller, src string) {
	t.Helper()
	ctrl.RunBuildAndExec(src, activeTab(ctrl))
	waitUntil(t, 10*time.Second, "run finished", func() bool { return !ctrl.Snapshot().Busy })
}

func openAndWait(t *testing.T, ctrl *Controller, path string) Analysis {
	t.Helper()
	ctrl.OpenBinary(path)
	return waitAnalysis(t, ctrl, "open "+path, func(a Analysis) bool { return a.Path == path && listed(a) })
}

func toggleAndWait(t *testing.T, ctrl *Controller, syntax string) Analysis {
	t.Helper()
	ctrl.ToggleDisassemblyFlavor()
	return waitAnalysis(t, ctrl, syntax+" listing", func(a Analysis) bool { return listed(a) && a.Listing.Syntax == syntax })
}

func TestNoAnalysisByDefault(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	buildAndWait(t, ctrl, exitProgram)
	require.Equal(t, Analysis{Selected: -1}, ctrl.Snapshot().Analysis, "Analysis")
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	require.Empty(t, ctrl.an.dir, "temporary copy made")
}

func TestAnalysisFailureIsQuiet(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	bin := filepath.Join(t.TempDir(), "out")
	require.NoError(t, os.WriteFile(bin, []byte("not a program"), 0o600))
	before := ctrl.Snapshot()
	ctrl.reportBuild(buildPlan{}, &toolchain.BuildResult{BinaryPath: bin}, nil, "")
	a := waitAnalysis(t, ctrl, "failure", func(a Analysis) bool { return a.Err != "" })
	after := ctrl.Snapshot()
	require.Contains(t, a.Err, "not an ELF file")
	require.Nil(t, a.Listing)
	require.Equal(t, before.StatusKind, after.StatusKind, "status or logs changed: %q %v", after.StatusText, after.Logs)
	require.Equal(t, before.StatusText, after.StatusText, "status or logs changed: %q %v", after.StatusText, after.Logs)
	require.True(t, slices.Equal(after.Logs, before.Logs), "status or logs changed: %q %v", after.StatusText, after.Logs)
}

func TestAnalysisAfterBuild(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	buildAndWait(t, ctrl, exitProgram)
	a := waitAnalysis(t, ctrl, "build listing", listed)
	require.True(t, hasLabel(a.Listing, "_start"), "Analysis = %+v", a)
	require.False(t, a.Opened, "Analysis = %+v", a)
	require.NotNil(t, a.Info, "Analysis = %+v", a)
	require.Equal(t, uint64(1), a.Seq, "Analysis = %+v", a)
	require.Equal(t, "intel", a.Listing.Syntax, "Analysis = %+v", a)
	require.Equal(t, ctrl.Snapshot().Tabs[0].Title, a.Name)
	// The run is over, so its build directory is gone.
	_, err := os.Stat(a.Path)
	require.NoError(t, err)
	buildAndWait(t, ctrl, exitProgram+"again:\n\tret\n")
	b := waitAnalysis(t, ctrl, "rebuilt listing", func(a Analysis) bool { return hasLabel(a.Listing, "again") })
	_, err = os.Stat(a.Path)
	require.True(t, os.IsNotExist(err), "previous copy still there: %v", err)
	ctrl.Close()
	_, err = os.Stat(filepath.Dir(b.Path))
	require.True(t, os.IsNotExist(err), "copy directory still there: %v", err)
}

func TestAnalysisSyntaxToggleCached(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	first := openAndWait(t, ctrl, buildProgram(t, "one"))
	require.Equal(t, "intel", first.Listing.Syntax, "Syntax = %q, want intel", first.Listing.Syntax)
	att := toggleAndWait(t, ctrl, "att")
	again := toggleAndWait(t, ctrl, "intel")
	require.Same(t, first.Listing, again.Listing, "listing not reused: %p %p, seq %d %d %d", first.Listing, again.Listing, first.Seq, att.Seq, again.Seq)
	require.Equal(t, first.Seq+1, att.Seq, "listing not reused: %p %p, seq %d %d %d", first.Listing, again.Listing, first.Seq, att.Seq, again.Seq)
	require.Equal(t, att.Seq+1, again.Seq, "listing not reused: %p %p, seq %d %d %d", first.Listing, again.Listing, first.Seq, att.Seq, again.Seq)
}

func TestAnalysisSyntaxSurvivesDebug(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, &fakeDebugEngine{available: true})
	ctrl.EnableBuildAnalysis()
	buildAndWait(t, ctrl, exitProgram)
	waitAnalysis(t, ctrl, "build listing", listed)
	toggleAndWait(t, ctrl, "att")

	ctrl.StartDebug(exitProgram, activeTab(ctrl))
	waitUntil(t, 10*time.Second, "debug started", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState != DebugIdle
	})
	ctrl.StopDebug()
	waitIdle(t, ctrl)
	a := waitAnalysis(t, ctrl, "listing after debug", listed)
	require.Equal(t, "att", a.Listing.Syntax, "Syntax = %q, want att", a.Listing.Syntax)
	toggleAndWait(t, ctrl, "intel")
}

func TestOpenBinaryKeepsPriority(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	bin := buildProgram(t, "opened")
	openAndWait(t, ctrl, bin)
	buildAndWait(t, ctrl, exitProgram+"built:\n\tret\n")
	opened := ctrl.Snapshot().Analysis
	require.True(t, opened.Opened, "Analysis = %+v", opened)
	require.Equal(t, bin, opened.Path, "Analysis = %+v", opened)
	require.True(t, hasLabel(opened.Listing, "opened"), "Analysis = %+v", opened)
	ctrl.CloseBinary()
	a := waitAnalysis(t, ctrl, "build listing", listed)
	require.False(t, a.Opened, "Analysis = %+v", a)
	require.True(t, hasLabel(a.Listing, "built"), "Analysis = %+v", a)
}

func TestOpenBinaryLatestWins(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	first, second := buildProgram(t, "first"), buildProgram(t, "second")
	ctrl.OpenBinary(first)
	a := openAndWait(t, ctrl, second)
	require.True(t, hasLabel(a.Listing, "second"), "Analysis = %+v", a)
	ctrl.wg.Wait() // the first load has finished too
	require.Equal(t, a, ctrl.Snapshot().Analysis, "late result kept")
	require.True(t, hasLogContaining(ctrl.Snapshot().Logs, "[binary] second: 4 instructions"), "logs = %v", ctrl.Snapshot().Logs)
}

func TestAnalysisFileReplaced(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	bin := buildProgram(t, "old")
	openAndWait(t, ctrl, bin)
	require.NoError(t, os.Rename(buildProgram(t, "new"), bin))
	a := toggleAndWait(t, ctrl, "att")
	require.True(t, hasLabel(a.Listing, "new"), "stale listing")
	require.NoError(t, os.Remove(bin))
	ctrl.ToggleDisassemblyFlavor()
	b := waitAnalysis(t, ctrl, "error", func(a Analysis) bool { return a.Err != "" })
	require.Same(t, a.Listing, b.Listing, "previous listing lost")
	require.Equal(t, a.Seq, b.Seq, "previous listing lost")
}

func TestOpenBinaryNotELF(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	path := filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0o600))
	tabs := len(ctrl.Snapshot().Tabs)
	ctrl.OpenBinary(path)
	waitAnalysis(t, ctrl, "error", func(a Analysis) bool { return strings.Contains(a.Err, "not an ELF file") })
	require.Len(t, ctrl.Snapshot().Tabs, tabs)
}

func TestOpenPathELF(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.OpenPath(buildProgram(t, "prog"))
	a := waitAnalysis(t, ctrl, "listing", listed)
	s := ctrl.Snapshot()
	require.True(t, a.Opened, "Analysis = %+v, root %q, tabs %v", a, s.WorkspaceRoot, s.Tabs)
	require.Equal(t, "prog", a.Name, "Analysis = %+v, root %q, tabs %v", a, s.WorkspaceRoot, s.Tabs)
	require.Empty(t, s.WorkspaceRoot, "Analysis = %+v, root %q, tabs %v", a, s.WorkspaceRoot, s.Tabs)
	require.Len(t, s.Tabs, 1, "Analysis = %+v, root %q, tabs %v", a, s.WorkspaceRoot, s.Tabs)
}

func TestOpenFileELF(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	bin := buildProgram(t, "prog")
	dir, err := filepath.EvalSymlinks(filepath.Dir(bin))
	require.NoError(t, err)
	waitForWorkspaceOpen(t, ctrl, dir)
	active := ctrl.Snapshot().ActiveTabID
	require.NoError(t, ctrl.OpenFile("prog"))
	a := waitAnalysis(t, ctrl, "listing", listed)
	require.True(t, a.Opened, "Analysis = %+v", a)
	require.Equal(t, active, ctrl.Snapshot().ActiveTabID, "Analysis = %+v", a)
}

func TestCloseDuringLoad(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	self, err := os.Executable()
	require.NoError(t, err)
	ctrl.OpenBinary(self)
	start := time.Now()
	ctrl.Close()
	require.LessOrEqual(t, time.Since(start), 2*time.Second, "Close took")
}

func TestSnapshotAnalysisAllocs(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), nil, nil)
	allocs := func() float64 { return testing.AllocsPerRun(20, func() { ctrl.Snapshot() }) }
	empty := allocs()
	ctrl.mu.Lock()
	ctrl.an.view.Listing = &toolchain.Disassembly{Insns: make([]toolchain.Insn, 500_000)}
	ctrl.mu.Unlock()
	full := allocs()
	require.Equal(t, empty, full, "Snapshot allocs = %v with a listing, %v without", full, empty)
}

// assemble builds src into an object file, or with ldArgs into an executable.
func assemble(t *testing.T, src string, link bool, ldArgs ...string) string {
	t.Helper()
	dir := t.TempDir()
	in, obj, bin := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	require.NoError(t, os.WriteFile(in, []byte(".intel_syntax noprefix\n.globl _start\n"+src), 0o600))
	steps := [][]string{{"as", "-o", obj, in}}
	if link {
		steps = append(steps, append([]string{"ld", "-o", bin, obj}, ldArgs...))
	}
	for _, args := range steps {
		out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}
	if !link {
		return obj
	}
	return bin
}

// navProgram has its code at 0x401000 (call f) and f at 0x40100e; msg is data.
const navProgram = `_start:
	call f
	mov eax, 60
	xor edi, edi
	syscall
f:
	lea rax, [rip+msg]
	ret
.data
msg:
	.ascii "hi"
`

// longProgram is far more than a capped window holds; _start begins at
// 0x401000, each mov takes 5 bytes and last is at 0x4013e8.
var longProgram = "_start:\n" + strings.Repeat("\tmov eax, 1\n", 200) + "last:\n\tret\n"

func selectedAddr(a Analysis) uint64 {
	if a.Listing == nil || a.Selected < 0 || a.Selected >= len(a.Listing.Insns) {
		return 0
	}
	return a.Listing.Insns[a.Selected].Addr
}

// waitSelected waits for the instruction at addr to be selected.
func waitSelected(t *testing.T, ctrl *Controller, addr uint64) Analysis {
	t.Helper()
	return waitAnalysis(t, ctrl, fmt.Sprintf("selection at 0x%x", addr), func(a Analysis) bool { return selectedAddr(a) == addr })
}

func mustGoto(t *testing.T, ctrl *Controller, expr string, want uint64) Analysis {
	t.Helper()
	require.NoError(t, ctrl.GotoBinary(expr), "GotoBinary(%q)", expr)
	return waitSelected(t, ctrl, want)
}

func TestGotoBinary(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	msg, ok := openAndWait(t, ctrl, assemble(t, navProgram, true)).Info.Lookup("msg")
	require.True(t, ok, "no msg symbol")
	data := func(addr uint64) string { return fmt.Sprintf("0x%x is data (.data)", addr) }
	for _, tc := range []struct {
		expr string
		want uint64
		err  string
	}{
		{expr: "0x40100e", want: 0x40100e},
		{expr: "401005h", want: 0x401005},
		{expr: " 40100a ", want: 0x40100a},
		{expr: "f", want: 0x40100e}, // the symbol, not 0xf
		{expr: "_start+0x5", want: 0x401005},
		{expr: "f+7", want: 0x401015},
		{expr: "0x401007", want: 0x401005}, // inside an instruction
		{expr: "", err: "enter an address or a symbol"},
		{expr: "nope", err: `unknown symbol "nope"`},
		{expr: "nope+0x1", err: `unknown symbol "nope+0x1"`},
		{expr: "msg", err: data(msg.Addr)},
		{expr: fmt.Sprintf("0x%x", msg.Addr+1), err: data(msg.Addr + 1)},
		{expr: "0x10", err: "0x10 is not in the file"},
	} {
		before := ctrl.Snapshot().Analysis
		err := ctrl.GotoBinary(tc.expr)
		s := ctrl.Snapshot()
		if tc.err != "" {
			assert.EqualError(t, err, tc.err, "GotoBinary(%q)", tc.expr)
			assert.Equal(t, tc.err, s.StatusText, "GotoBinary(%q)", tc.expr)
			assert.Equal(t, before, s.Analysis, "GotoBinary(%q): analysis changed", tc.expr)
			continue
		}
		if assert.NoError(t, err, "GotoBinary(%q)", tc.expr) {
			assert.Equal(t, tc.want, selectedAddr(s.Analysis), "GotoBinary(%q)", tc.expr)
			assert.Equal(t, before.NavSeq+1, s.Analysis.NavSeq, "GotoBinary(%q)", tc.expr)
		}
	}
	want := "0x401007 is inside the instruction at 0x401005"
	assert.True(t, hasLogContaining(ctrl.Snapshot().Logs, want), "logs lack %q", want)
}

func TestFollowAndBack(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, navProgram, true))

	ctrl.FollowInsn(0) // call f
	a := ctrl.Snapshot().Analysis
	require.Equal(t, uint64(0x40100e), selectedAddr(a), "follow")
	require.True(t, a.CanBack, "follow: back")
	require.False(t, a.CanForward, "follow: forward")
	ctrl.BinaryBack()
	a = ctrl.Snapshot().Analysis
	require.Equal(t, uint64(0x401000), selectedAddr(a), "back")
	require.False(t, a.CanBack, "back: back")
	require.True(t, a.CanForward, "back: forward")
	ctrl.BinaryBack() // nothing left
	ctrl.BinaryForward()
	a = ctrl.Snapshot().Analysis
	require.Equal(t, uint64(0x40100e), selectedAddr(a), "forward")
	require.True(t, a.CanBack, "forward: back")
	require.False(t, a.CanForward, "forward: forward")
	ctrl.FollowInsn(a.Selected) // lea of msg
	got := ctrl.Snapshot().StatusText
	require.True(t, strings.HasSuffix(got, " is data (.data)"), "status = %q", got)
	ctrl.FollowInsn(1) // mov eax, 60
	require.Equal(t, "nothing to follow on this instruction", ctrl.Snapshot().StatusText, "status")
	for range maxNavHistory + 5 {
		ctrl.FollowInsn(0)
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	require.Len(t, ctrl.an.back, maxNavHistory, "history holds %d entries", len(ctrl.an.back))
}

func TestSelectionSurvivesSyntaxToggle(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, navProgram, true))
	mustGoto(t, ctrl, "f", 0x40100e)
	a := toggleAndWait(t, ctrl, "att")
	require.Equal(t, uint64(0x40100e), selectedAddr(a))
	require.True(t, a.CanBack, "back")
	ctrl.BinaryBack()
	waitSelected(t, ctrl, 0x401000)
	openAndWait(t, ctrl, assemble(t, navProgram, true)) // another file
	a = ctrl.Snapshot().Analysis
	require.Equal(t, -1, a.Selected, "new target keeps a selection")
	require.False(t, a.CanBack, "new target: back")
	require.False(t, a.CanForward, "new target: forward")
}

// openCapped opens bin with an output cap small enough to truncate it.
func openCapped(t *testing.T, bin string) (*Controller, Analysis) {
	t.Helper()
	ctrl := analysisController(t, nil)
	ctrl.mu.Lock()
	ctrl.an.maxOutput = 1200
	ctrl.mu.Unlock()
	a := openAndWait(t, ctrl, bin)
	require.True(t, a.Listing.Truncated, "fixture not truncated: %d instructions", len(a.Listing.Insns))
	require.LessOrEqual(t, len(a.Listing.Insns), 100, "fixture not truncated: %d instructions", len(a.Listing.Insns))
	return ctrl, a
}

func TestGotoOutsideWindow(t *testing.T) {
	t.Parallel()
	ctrl, first := openCapped(t, assemble(t, longProgram, true))
	ctrl.SelectInsn(1)

	a := mustGoto(t, ctrl, "last", 0x4013e8)
	require.NotSame(t, first.Listing, a.Listing, "window: %+v", a)
	require.True(t, a.Listing.Anchored, "window: %+v", a)
	require.Equal(t, uint64(0x4013e8), a.Listing.Insns[0].Addr, "window: %+v", a)
	require.True(t, a.CanBack, "window: %+v", a)
	ctrl.BinaryBack()
	b := waitSelected(t, ctrl, 0x401005)
	require.Same(t, first.Listing, b.Listing, "earlier window not restored from the cache: %+v", b)
	require.True(t, b.CanForward, "earlier window not restored from the cache: %+v", b)
	// _start is near enough to start at, but its window ends before this.
	c := mustGoto(t, ctrl, "0x401320", 0x401320)
	require.False(t, c.Listing.Anchored, "window: anchored")
	require.Equal(t, uint64(0x401320), c.Listing.Insns[0].Addr, "window: first")
}

func TestWindowAnchoring(t *testing.T) {
	t.Parallel()
	src := strings.Repeat("\tmov eax, 1\n", 100) + "_start:\n" + strings.Repeat("\tmov eax, 1\n", 100) + "\tret\n"
	ctrl, a := openCapped(t, assemble(t, src, true, "-s"))
	require.True(t, a.Listing.Anchored, "first window: anchored")
	require.Empty(t, a.Info.Symbols, "first window: symbols")
	const entry = 0x401000 + 500

	// Two bytes into the 61st mov.
	a = mustGoto(t, ctrl, "0x40112e", 0x40112e)
	require.False(t, a.Listing.Anchored, "typed mid-instruction address is anchored")
	ctrl.ContinueListing()
	b := waitAnalysis(t, ctrl, "continued", func(b Analysis) bool { return b.Listing != a.Listing })
	require.False(t, b.Listing.Anchored, "continuation of an unanchored window is anchored")
	a = mustGoto(t, ctrl, "0x401000", 0x401000)
	require.True(t, a.Listing.Anchored, "section start is not anchored")
	a = mustGoto(t, ctrl, fmt.Sprintf("0x%x", entry), entry)
	require.True(t, a.Listing.Anchored, "entry point is not anchored")
	last := a.Listing.Insns[len(a.Listing.Insns)-1]
	ctrl.ContinueListing()
	b = waitSelected(t, ctrl, last.Addr+uint64(last.Size))
	require.True(t, b.Listing.Anchored, "Continue: anchored %v, selected %d", b.Listing.Anchored, b.Selected)
	require.Equal(t, 0, b.Selected, "Continue: anchored %v, selected %d", b.Listing.Anchored, b.Selected)
	ctrl.BinaryBack()
	waitSelected(t, ctrl, entry)
}

func TestObjectFileNavigation(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	// Both sections start at 0, and both have an instruction at 3.
	src := "_start:\n\tnop\n\tnop\n\tnop\n\tnop\n\tret\n.section .text2,\"ax\"\nb:\n\tjmp 1f\n\tnop\n1:\n\tret\n"
	openAndWait(t, ctrl, assemble(t, src, false))
	section := func(a Analysis) string { return a.Listing.Sections[a.Listing.Insns[a.Selected].Section] }

	a := mustGoto(t, ctrl, "b", 0)
	require.Equal(t, ".text2", section(a), "b")
	ctrl.FollowInsn(a.Selected)
	a = waitSelected(t, ctrl, 3)
	require.Equal(t, ".text2", section(a), "jump target")
	require.Equal(t, "ret", a.Listing.Insns[a.Selected].Text, "jump target")
	a = mustGoto(t, ctrl, "0x2", 2)
	require.Equal(t, ".text2", section(a), "address resolved")
	a = mustGoto(t, ctrl, "_start", 0)
	require.Equal(t, ".text", section(a), "_start")
}

// waitSearch waits for the search for query to finish.
func waitSearch(t *testing.T, ctrl *Controller, query string) Analysis {
	t.Helper()
	return waitAnalysis(t, ctrl, "search "+query, func(a Analysis) bool { return a.Query == query && !a.Searching })
}

func hitTexts(a Analysis) []string {
	var texts []string
	for _, i := range a.Hits {
		texts = append(texts, strings.Fields(a.Listing.Insns[i].Text)[0])
	}
	return texts
}

func TestSearchLatestQueryWins(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.SearchBinary("ret") // no listing: ignored
	idle := ctrl.Snapshot().Analysis
	require.Empty(t, idle.Query, "Analysis = %+v", idle)
	require.False(t, idle.Searching, "Analysis = %+v", idle)
	openAndWait(t, ctrl, assemble(t, navProgram, true))
	ctrl.SearchBinary("call")
	ctrl.SearchBinary("syscall")
	a := waitSearch(t, ctrl, "syscall")
	ctrl.wg.Wait() // the first search has finished too
	got := hitTexts(ctrl.Snapshot().Analysis)
	require.Equal(t, []string{"syscall"}, got, "hits = %v", got)
	require.False(t, a.HitsMore, "hits = %v", got)

	// The hits follow the listing they index.
	toggleAndWait(t, ctrl, "att")
	require.Equal(t, []string{"syscall"}, hitTexts(waitSearch(t, ctrl, "syscall")), "hits after a new listing")

	ctrl.SearchBinary("hex:0")
	a = waitSearch(t, ctrl, "hex:0")
	require.NotEmpty(t, a.SearchErr)
	require.Empty(t, a.Hits)
	ctrl.SearchBinary("")
	a = ctrl.Snapshot().Analysis
	require.Empty(t, a.SearchErr, "Analysis = %+v", a)
	require.Nil(t, a.Hits, "Analysis = %+v", a)
	require.False(t, a.Searching, "Analysis = %+v", a)

	ctrl.SearchBinary("ret")
	openAndWait(t, ctrl, buildProgram(t, "other"))
	ctrl.wg.Wait()
	a = ctrl.Snapshot().Analysis
	require.Empty(t, a.Query, "search survived another file")
	require.Nil(t, a.Hits, "search survived another file")
}

func TestSearchHitsCapped(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, "_start:\n"+strings.Repeat("\tnop\n", maxSearchHits+1), true))
	ctrl.SearchBinary("nop")
	a := waitSearch(t, ctrl, "nop")
	require.Len(t, a.Hits, maxSearchHits, "%d hits, more=%v", len(a.Hits), a.HitsMore)
	require.True(t, a.HitsMore, "%d hits, more=%v", len(a.Hits), a.HitsMore)
}

func TestGotoInsnKeepsHistory(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, navProgram, true))
	mustGoto(t, ctrl, "f", 0x40100e)
	require.NoError(t, ctrl.GotoInsn(0))
	a := waitSelected(t, ctrl, 0x401000)
	require.True(t, a.CanBack, "no history")
	ctrl.BinaryBack()
	waitSelected(t, ctrl, 0x40100e)
	require.Error(t, ctrl.GotoInsn(len(a.Listing.Insns)), "no error past the listing")
}

// TestPartialWindows: the last window of a capped file is not truncated, yet
// covers only its end.
func TestPartialWindows(t *testing.T) {
	t.Parallel()
	bin := assemble(t, longProgram, true)
	require.False(t, openAndWait(t, analysisController(t, nil), bin).Partial, "the whole file is partial")

	ctrl, a := openCapped(t, bin)
	require.True(t, a.Partial, "first window: partial=%v", a.Partial)
	require.True(t, a.Listing.Truncated, "first window: partial=%v", a.Partial)
	for a.Listing.Truncated {
		seq := a.Seq
		ctrl.ContinueListing()
		a = waitAnalysis(t, ctrl, "next window", func(a Analysis) bool { return a.Seq > seq })
	}
	require.True(t, a.Partial, "the last window is not marked partial")
}

// graphProgram: _start calls f twice; f has a loop.
const graphProgram = `_start:
	call f
	call f
	mov eax, 60
	syscall
.globl f
f:
	mov ecx, 3
again:
	dec ecx
	jnz again
	ret
`

// waitGraph waits for a finished load and graph build that satisfy cond.
func waitGraph(t *testing.T, ctrl *Controller, desc string, cond func(Analysis) bool) Analysis {
	t.Helper()
	return waitAnalysis(t, ctrl, desc, func(a Analysis) bool { return !a.GraphBusy && cond(a) })
}

// graphHolds reports whether the graph contains the selected instruction.
func graphHolds(a Analysis) bool {
	if a.Graph == nil {
		return false
	}
	_, ok := a.Graph.BlockAt(a.Selected)
	return ok
}

func insnAt(t *testing.T, a Analysis, addr uint64) int {
	t.Helper()
	i, ok := a.Listing.Find(addr, -1)
	require.True(t, ok, "no instruction at 0x%x", addr)
	return i
}

func graphBuilds(ctrl *Controller) uint64 {
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	return ctrl.an.graphGen
}

func TestGraphOnlyWhileOpen(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	buildAndWait(t, ctrl, exitProgram)
	a := waitAnalysis(t, ctrl, "build listing", listed)
	ctrl.SelectInsn(1)
	require.NoError(t, ctrl.GotoBinary("_start"))
	closed := ctrl.Snapshot().Analysis
	require.Nil(t, closed.Graph, "closed: graph")
	require.False(t, closed.GraphBusy, "closed: busy")
	require.Zero(t, graphBuilds(ctrl), "closed: builds")

	ctrl.SetGraphOpen(true)
	waitGraph(t, ctrl, "graph", graphHolds)
	ctrl.SetGraphOpen(false)
	s := ctrl.Snapshot().Analysis
	assert.Nil(t, s.Graph, "after closing: graph %v, busy %v", s.Graph, s.GraphBusy)
	assert.False(t, s.GraphBusy, "after closing: graph %v, busy %v", s.Graph, s.GraphBusy)
	ctrl.SelectInsn(len(a.Listing.Insns) - 1)
	s = ctrl.Snapshot().Analysis
	assert.Nil(t, s.Graph, "selection while closed: graph %v, busy %v", s.Graph, s.GraphBusy)
	assert.False(t, s.GraphBusy, "selection while closed: graph %v, busy %v", s.Graph, s.GraphBusy)
}

func TestGraphFollowsSelection(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.SetGraphOpen(true) // before anything is loaded
	ctrl.OpenBinary(assemble(t, graphProgram, true))
	a := waitGraph(t, ctrl, "graph of the entry point", func(a Analysis) bool { return a.Graph != nil })
	start := a.Graph
	require.Equal(t, -1, a.Selected)
	require.Equal(t, "_start", start.Name)

	ctrl.SelectInsn(1)
	got := ctrl.Snapshot().Analysis
	require.Same(t, start, got.Graph, "selection inside the function: graph %p (was %p), busy %v", got.Graph, start, got.GraphBusy)
	require.False(t, got.GraphBusy, "selection inside the function: graph %p (was %p), busy %v", got.Graph, start, got.GraphBusy)

	ctrl.FollowInsn(0) // call f
	require.NotNil(t, ctrl.Snapshot().Analysis.Graph, "the old graph is gone before the new one is ready")
	a = waitGraph(t, ctrl, "graph of f", func(a Analysis) bool { return a.Graph != start && graphHolds(a) })
	assert.Equal(t, "f", a.Graph.Name, "name %q, want f", a.Graph.Name)

	ctrl.BinaryBack()
	a = waitGraph(t, ctrl, "back in _start", func(a Analysis) bool { return graphHolds(a) && a.Graph.Name == "_start" })
	assert.Equal(t, 0, a.Selected, "selected %d after going back", a.Selected)
}

func TestGraphClearedByNewListing(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, graphProgram, true))
	ctrl.SetGraphOpen(true)
	old := waitGraph(t, ctrl, "graph", func(a Analysis) bool { return a.Graph != nil })

	ctrl.ToggleDisassemblyFlavor()
	var a Analysis
	waitUntil(t, 10*time.Second, "graph of the new listing", func() bool {
		a = ctrl.Snapshot().Analysis
		require.False(t, a.Listing != old.Listing && a.Graph == old.Graph, "a graph of the old listing is shown with the new one")
		return a.Listing != old.Listing && a.Graph != nil && !a.GraphBusy
	})

	ctrl.CloseBinary()
	a = ctrl.Snapshot().Analysis
	assert.Nil(t, a.Graph, "after closing the binary: %+v", a)
	assert.False(t, a.GraphBusy, "after closing the binary: %+v", a)
	assert.Equal(t, 0, a.GraphCallers, "after closing the binary: %+v", a)
}

func TestGraphLatestWins(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	a := openAndWait(t, ctrl, assemble(t, graphProgram, true))
	ctrl.SetGraphOpen(true)
	inF := insnAt(t, a, lookupSymbol(t, a, "f"))
	for range 50 {
		ctrl.SelectInsn(inF)
		ctrl.SelectInsn(0)
	}
	ctrl.SelectInsn(inF)
	a = waitGraph(t, ctrl, "graph of the last selection", graphHolds)
	assert.Equal(t, "f", a.Graph.Name)
	assert.Empty(t, a.GraphErr)
	ctrl.Close() // waits for the superseded builds
	assert.Same(t, a.Graph, ctrl.Snapshot().Analysis.Graph, "a superseded build replaced the graph")
}

func lookupSymbol(t *testing.T, a Analysis, name string) uint64 {
	t.Helper()
	s, ok := a.Info.Lookup(name)
	require.True(t, ok, "no %s symbol", name)
	return s.Addr
}

func TestGraphError(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	a := openAndWait(t, ctrl, assemble(t, graphProgram, true))

	// objdump here lists only x86, so pretend the file is for another machine.
	info := *a.Info
	info.Machine = "EM_AARCH64"
	ctrl.mu.Lock()
	ctrl.an.view.Info = &info
	ctrl.mu.Unlock()

	ctrl.SetGraphOpen(true)
	a = waitGraph(t, ctrl, "graph error", func(a Analysis) bool { return a.GraphErr != "" })
	assert.Equal(t, toolchain.ErrCFGUnsupported.Error(), a.GraphErr, "error %q, graph %v, listing %v, Err %q", a.GraphErr, a.Graph, a.Listing != nil, a.Err)
	assert.Nil(t, a.Graph, "error %q, graph %v, listing %v, Err %q", a.GraphErr, a.Graph, a.Listing != nil, a.Err)
	assert.NotNil(t, a.Listing, "error %q, graph %v, listing %v, Err %q", a.GraphErr, a.Graph, a.Listing != nil, a.Err)
	assert.Empty(t, a.Err, "error %q, graph %v, listing %v, Err %q", a.GraphErr, a.Graph, a.Listing != nil, a.Err)
	assert.NoError(t, ctrl.GotoBinary("f"), "listing unusable")
}

func TestGraphSelectionBeyondLimit(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("_start:\n")
	for i := range 12_000 {
		fmt.Fprintf(&src, "\tjz .L%d\n.L%d:\n", i, i)
	}
	src.WriteString("\tret\n")

	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, src.String(), true))
	const sel = 6000
	ctrl.SelectInsn(sel)
	ctrl.SetGraphOpen(true)
	a := waitGraph(t, ctrl, "graph", graphHolds)
	assert.True(t, a.Graph.Partial, "partial %v, error %q", a.Graph.Partial, a.GraphErr)
	assert.Empty(t, a.GraphErr, "partial %v, error %q", a.Graph.Partial, a.GraphErr)
	ctrl.SelectInsn(sel)
	ctrl.SetGraphOpen(true)
	ctrl.SelectInsn(sel + 1)
	ctrl.SelectInsn(sel)
	if assert.Equal(t, uint64(1), graphBuilds(ctrl)) {
		assert.Same(t, a.Graph, ctrl.Snapshot().Analysis.Graph)
	}
}

func TestGraphCallers(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, graphProgram, true))
	require.NoError(t, ctrl.GotoBinary("f"))
	ctrl.SetGraphOpen(true)
	a := waitGraph(t, ctrl, "graph of f", graphHolds)
	assert.Equal(t, 2, a.GraphCallers)
}

func TestGotoInferredMain(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not installed")
	}
	dir := t.TempDir()
	src, exe := filepath.Join(dir, "p.c"), filepath.Join(dir, "p")
	const code = "#include <stdio.h>\nint main(int argc, char **argv) {\n\tfor (int i = 0; i < argc; i++)\n\t\tputs(argv[i]);\n\treturn 0;\n}\n"
	require.NoError(t, os.WriteFile(src, []byte(code), 0o600))
	for _, args := range [][]string{{"gcc", "-O2", "-o", exe, src}, {"strip", "-o", exe + ".stripped", exe}} {
		out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}
	unstripped, err := toolchain.ReadELFInfo(exe)
	require.NoError(t, err)
	want, ok := unstripped.Lookup("main")
	require.True(t, ok, "no main symbol")

	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, exe+".stripped")
	mustGoto(t, ctrl, "main", want.Addr)
	logs := ctrl.Snapshot().Logs
	assert.True(t, hasLogContaining(logs, "main inferred from the call to __libc_start_main"), "logs %q", logs)
}

// A window anchored on the old file says nothing about where the new one's
// instructions start.
func TestContinuedWindowDoesNotOutliveFile(t *testing.T) {
	t.Parallel()
	ctrl, first := openCapped(t, assemble(t, longProgram, true, "-s"))
	ctrl.ContinueListing()
	a := waitAnalysis(t, ctrl, "continued", func(a Analysis) bool { return a.Listing != first.Listing })
	mid := a.Listing.Insns[0].Addr
	require.True(t, a.Listing.Anchored, "window: anchored %v, back %v", a.Listing.Anchored, a.CanBack)
	require.True(t, a.CanBack, "window: anchored %v, back %v", a.Listing.Anchored, a.CanBack)

	// One byte more at the start puts mid inside an instruction.
	shifted := assemble(t, "_start:\n\tnop\n"+strings.TrimPrefix(longProgram, "_start:\n"), true, "-s")
	require.NoError(t, os.Rename(shifted, first.Path))
	b := toggleAndWait(t, ctrl, "att")
	require.Equal(t, b.Info.Entry, b.Listing.Insns[0].Addr, "old window kept: first 0x%x, back %v, forward %v", b.Listing.Insns[0].Addr, b.CanBack, b.CanForward)
	require.False(t, b.CanBack, "old window kept: first 0x%x, back %v, forward %v", b.Listing.Insns[0].Addr, b.CanBack, b.CanForward)
	require.False(t, b.CanForward, "old window kept: first 0x%x, back %v, forward %v", b.Listing.Insns[0].Addr, b.CanBack, b.CanForward)
	require.Equal(t, b.Listing.Truncated, b.Partial, "old window kept: first 0x%x, back %v, forward %v", b.Listing.Insns[0].Addr, b.CanBack, b.CanForward)
	ctrl.ToggleBinaryBreakpoint(mid)
	require.Empty(t, ctrl.Snapshot().BinaryBreakpoints, "mid-instruction breakpoint accepted")
}

// A branch to the address is not a use of the data there.
func TestGotoRefSkipsBranches(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	a := openAndWait(t, ctrl, assemble(t, "_start:\n\tcall f\n\tlea rax, [rip+f]\nf:\n\tret\n", true))
	f, ok := a.Info.Lookup("f")
	require.True(t, ok)
	require.NoError(t, ctrl.GotoRef(f.Addr))
	a = ctrl.Snapshot().Analysis
	require.True(t, strings.HasPrefix(a.Listing.Insns[a.Selected].Text, "lea"), "selected %q", a.Listing.Insns[a.Selected].Text)
	require.EqualError(t, ctrl.GotoRef(f.Addr+1), "no direct reference found")
}

// An absolute symbol of an object file is a number, not a place in it.
func TestGotoEquInObject(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	a := openAndWait(t, ctrl, assemble(t, ".equ answer, 1\n_start:\n\tmov eax, answer\n\tret\n", false))
	const want = "answer has no address in this object file"
	answer, ok := a.Info.Lookup("answer")
	require.True(t, ok)
	require.EqualError(t, ctrl.GotoSymbol(answer), want)
	require.EqualError(t, ctrl.GotoBinary("answer"), want)
	require.EqualError(t, ctrl.GotoBinary("answer+1"), want)
	require.NoError(t, ctrl.GotoBinary("5"), "a typed address still goes to the current section")
	require.NoError(t, ctrl.GotoBinary("_start"))
}

func TestGotoImportSeesTailJump(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lib, main := filepath.Join(dir, "lib.so"), filepath.Join(dir, "main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.s"), []byte(".globl imp\n.type imp,@function\nimp:\n\tret\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(".globl _start\n_start:\n\tnop\n\tjmp imp@plt\n"), 0o600))
	for _, args := range [][]string{
		{"as", "-o", "lib.o", "lib.s"}, {"ld", "-shared", "-o", lib, "lib.o"},
		{"as", "-o", "main.o", "main.s"}, {"ld", "-o", main, "main.o", lib, "-dynamic-linker", "/lib64/ld-linux-x86-64.so.2"},
	} {
		cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s: %s", args[0], out)
	}
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, main)
	require.NoError(t, ctrl.GotoImport("imp"))
	a := ctrl.Snapshot().Analysis
	in := a.Listing.Insns[a.Selected]
	require.Equal(t, "imp@plt", in.Symbol, "selected %q", in.Text)
	require.True(t, in.HasTarget, "selected the stub %q", in.Text)
}

func TestOpenBinaryRelativeToWorkspace(t *testing.T) {
	t.Parallel()
	bin := assemble(t, "_start:\n\tret\n", true)
	ctrl := analysisController(t, nil)
	dir := filepath.Dir(bin)
	ctrl.OpenFolder(dir)
	waitUntil(t, 10*time.Second, "folder open", func() bool { return ctrl.Snapshot().WorkspaceRoot != "" })
	ctrl.OpenBinary("p")
	a := waitAnalysis(t, ctrl, "relative open", func(a Analysis) bool { return a.Listing != nil || a.Err != "" })
	require.Empty(t, a.Err)
	require.Equal(t, filepath.Join(ctrl.Snapshot().WorkspaceRoot, "p"), a.Path)
}

func TestFollowRelocationInObject(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, "_start:\n\tcall g\n\tcall ext\n.section .text2,\"ax\"\n\tnop\ng:\n\tret\n", false))
	ctrl.FollowInsn(0)
	a := ctrl.Snapshot().Analysis
	in := a.Listing.Insns[a.Selected]
	require.Equal(t, "g", in.Label, "%+v", in)
	require.Equal(t, uint64(1), in.Addr)
	ctrl.FollowInsn(1)
	require.Equal(t, "ext is not defined in this file", ctrl.Snapshot().StatusText)
}

func TestFollowEquRelocationInObject(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	// Set after its use, the constant stays in a relocation naming it.
	openAndWait(t, ctrl, assemble(t, "_start:\n\tcall answer\n\tret\n.globl answer\n.equ answer, 5\n", false))
	ctrl.FollowInsn(0)
	require.Equal(t, "answer has no address in this object file", ctrl.Snapshot().StatusText)
}

// whileLoading runs start under the lock, so that no load it begins can finish
// before it returns.
func whileLoading(ctrl *Controller, start func()) {
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	start()
}

// The first press must change the syntax even before there is a listing to read
// the current one from.
func TestFirstSyntaxToggleWhileLoading(t *testing.T) {
	t.Parallel()
	bin := buildProgram(t, "p")
	for name, tc := range map[string]struct{ first, next, want string }{
		"first listing": {next: "intel", want: "att"},
		"old listing":   {first: "intel", next: "att", want: "intel"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := analysisController(t, nil)
			ctrl.mu.Lock()
			ctrl.an.build = analysisTarget{name: "p", path: bin, syntax: tc.next}
			ctrl.an.view.Name, ctrl.an.view.Path, ctrl.an.view.Busy = "p", bin, true // as while it is read
			if tc.first != "" {
				ctrl.an.view.Listing = &toolchain.Disassembly{Syntax: tc.first}
			}
			ctrl.mu.Unlock()
			toggleAndWait(t, ctrl, tc.want)
		})
	}
}

// The failure of a build's copy stays on screen until another build replaces it,
// whatever happens to the listing of the build before it.
func TestFailedBuildCopyKeepsError(t *testing.T) {
	t.Parallel()
	bin, dir := buildProgram(t, "p"), t.TempDir()
	staged := func() *buildCopy {
		path, err := copyToDir(dir, bin)
		require.NoError(t, err)
		return &buildCopy{path: path, syntax: "intel"}
	}
	failed := &buildCopy{err: fmt.Errorf("disk full")}
	ctrl := analysisController(t, nil)
	whileLoading(ctrl, func() {
		ctrl.commitBuildAnalysisLocked(staged(), "p.s")
		ctrl.commitBuildAnalysisLocked(failed, "p.s")
	})
	a := waitAnalysis(t, ctrl, "earlier build", listed)
	require.Equal(t, "disk full", a.Err, "after the load under way")
	require.Equal(t, "disk full", toggleAndWait(t, ctrl, "att").Err, "after another load")

	whileLoading(ctrl, func() { ctrl.commitBuildAnalysisLocked(staged(), "p.s") })
	require.Empty(t, waitAnalysis(t, ctrl, "new build", listed).Err)

	openAndWait(t, ctrl, bin)
	whileLoading(ctrl, func() { ctrl.commitBuildAnalysisLocked(failed, "p.s") })
	require.Empty(t, ctrl.Snapshot().Analysis.Err, "shown over the opened binary")
	ctrl.CloseBinary()
	require.Equal(t, "disk full", waitAnalysis(t, ctrl, "build listing", listed).Err, "after closing the binary")
}

// What is navigated in the old listing while a new build loads leaves no trace.
func TestNavigationDuringRebuildLeavesNoHistory(t *testing.T) {
	t.Parallel()
	const far = 0x4013e8
	bin, dir := assemble(t, longProgram, true), t.TempDir()
	for name, addr := range map[string]uint64{"inside the window": 0x40100a, "outside it": far} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := analysisController(t, nil)
			commit := func() {
				path, err := copyToDir(dir, bin)
				require.NoError(t, err)
				ctrl.commitBuildAnalysisLocked(&buildCopy{path: path, syntax: "intel"}, "p.s")
			}
			whileLoading(ctrl, func() { ctrl.an.maxOutput = 1200; commit() })
			old := waitAnalysis(t, ctrl, "first build", listed)
			require.NoError(t, ctrl.GotoBinary("0x401005"))
			whileLoading(ctrl, func() {
				commit()
				assert.NoError(t, ctrl.gotoLocked(addr, 0, navJump))
			})
			a := waitAnalysis(t, ctrl, "second build", func(a Analysis) bool { return a.Listing != old.Listing })
			require.False(t, a.CanBack, "back")
			require.False(t, a.CanForward, "forward")
			require.Equal(t, uint64(0x401000), a.Listing.Insns[0].Addr, "window")
		})
	}
}

// Two sections of an object file may share a name.
func TestGotoInsnInSectionsOfOneName(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	src := "_start:\n\tnop\n\tnop\n.section .text.f,\"axG\",@progbits,a,comdat\n\tnop\n\tret\n" +
		".section .text.f,\"axG\",@progbits,b,comdat\n\tnop\n\tleave\n"
	a := openAndWait(t, ctrl, assemble(t, src, false))
	require.Equal(t, []string{".text", ".text.f", ".text.f"}, a.Listing.Sections)
	i := slices.IndexFunc(a.Listing.Insns, func(in toolchain.Insn) bool { return in.Text == "leave" })
	require.Positive(t, i)
	require.NoError(t, ctrl.GotoInsn(i))
	a = ctrl.Snapshot().Analysis
	require.Equal(t, i, a.Selected, "%+v", a.Listing.Insns)
	require.True(t, a.CanBack)
}

func TestListEarlier(t *testing.T) {
	t.Parallel()
	// 1200 bytes of output reach 18 bytes back: b, not a or the middle of a mov.
	src := "_start:\n" + strings.Repeat("\tmov eax, 1\n", 100) + "a:\n\tmov eax, 1\nb:\n" + strings.Repeat("\tmov eax, 1\n", 3) + "last:\n\tret\n"
	const last = 0x401000 + 104*5
	for name, tc := range map[string]struct {
		link     bool
		ldArgs   []string
		base     uint64
		start    uint64
		anchored bool
	}{
		"symbols":  {link: true, base: 0x401000, start: last - 15, anchored: true},
		"stripped": {link: true, ldArgs: []string{"-s"}, base: 0x401000, start: last - 18},
		"object":   {start: last - 0x401000 - 15, anchored: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl, a := openCapped(t, assemble(t, src, tc.link, tc.ldArgs...))
			require.False(t, a.Earlier, "whole file")
			ctrl.ListEarlier() // nothing before it
			require.False(t, ctrl.Snapshot().Analysis.Busy)
			at := tc.base + last - 0x401000
			a = mustGoto(t, ctrl, fmt.Sprintf("0x%x", at), at)
			require.Equal(t, at, a.Listing.Insns[0].Addr)
			require.True(t, a.Earlier)

			ctrl.ListEarlier()
			b := waitAnalysis(t, ctrl, "earlier window", func(b Analysis) bool { return b.Seq > a.Seq })
			require.Equal(t, tc.start, b.Listing.Insns[0].Addr)
			require.Equal(t, tc.anchored, b.Listing.Anchored)
			require.Equal(t, at, selectedAddr(b), "the row it was above")
			require.Greater(t, b.NavSeq, a.NavSeq)
			for b.Earlier {
				seq := b.Seq
				ctrl.ListEarlier()
				b = waitAnalysis(t, ctrl, "earlier window", func(b Analysis) bool { return b.Seq > seq })
			}
			require.Equal(t, tc.base, b.Listing.Insns[0].Addr, "start of the code")
			require.True(t, b.Listing.Anchored)
		})
	}
}

// A window that turns out not to hold the destination is not kept.
func TestMissedWindowKeepsCache(t *testing.T) {
	t.Parallel()
	ctrl, first := openCapped(t, assemble(t, longProgram, true))
	mustGoto(t, ctrl, "0x401320", 0x401320) // the window from _start ends before it
	ctrl.BinaryBack()
	require.Same(t, first.Listing, waitSelected(t, ctrl, 0x401000).Listing)

	mustGoto(t, ctrl, "0x401320", 0x401320)
	missed := analysisWindow{start: 0x401000, hasStart: true}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	require.Len(t, ctrl.an.cache, 2)
	for _, e := range ctrl.an.cache {
		require.NotEqual(t, missed.start, e.key.opts.Start, "missed window cached")
	}
}

// Two sections of one name, both starting at 0, as -ffunction-sections and
// hand-written sections give.
func TestObjectFileSameNameSections(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	src := ".section .text.f,\"ax\",@progbits,unique,1\n.globl first\nfirst:\n\tnop\n\tnop\n\tnop\n\tret\n" +
		".section .text.f,\"ax\",@progbits,unique,2\n.globl second\nsecond:\n\tjmp 1f\n\tnop\n1:\n\tret\n"
	a := openAndWait(t, ctrl, assemble(t, src, false))
	// text is unique to each section's instruction at 0 and 3.
	at := func(a Analysis, addr uint64, text, desc string) {
		t.Helper()
		in := a.Listing.Insns[a.Selected]
		require.Equal(t, addr, in.Addr, desc)
		require.Equal(t, text, strings.Fields(in.Text)[0], desc)
	}
	symbol := func(name string) toolchain.ELFSymbol {
		s, ok := a.Info.Lookup(name)
		require.True(t, ok, name)
		return s
	}

	require.NoError(t, ctrl.GotoSymbol(symbol("second")))
	at(ctrl.Snapshot().Analysis, 0, "jmp", "symbol in the second section")
	ctrl.FollowInsn(ctrl.Snapshot().Analysis.Selected)
	at(ctrl.Snapshot().Analysis, 3, "ret", "branch target")
	require.Equal(t, a.Listing.Headers[1], a.Listing.Header(ctrl.Snapshot().Analysis.Listing.Insns[ctrl.Snapshot().Analysis.Selected].Section))
	ctrl.BinaryBack()
	at(ctrl.Snapshot().Analysis, 0, "jmp", "back")
	ctrl.BinaryForward()
	at(ctrl.Snapshot().Analysis, 3, "ret", "forward")

	b := toggleAndWait(t, ctrl, "att")
	at(b, 3, "ret", "syntax change")
	require.Equal(t, b.Listing.Headers[1], b.Listing.Header(b.Listing.Insns[b.Selected].Section), "syntax change")

	// Equal addresses of two sections are two places.
	require.NoError(t, ctrl.GotoSymbol(symbol("second")))
	require.NoError(t, ctrl.GotoSymbol(symbol("first")))
	at(ctrl.Snapshot().Analysis, 0, "nop", "first")
	ctrl.BinaryBack()
	at(ctrl.Snapshot().Analysis, 0, "jmp", "back to the equal address")
}

// A relocation against a section symbol prints only the section's name, which
// does not say which of two is meant.
func TestObjectFileFollowAmbiguousSection(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	src := ".section .data.f,\"aw\",@progbits,unique,1\nx: .byte 1\n.section .data.f,\"aw\",@progbits,unique,2\ny: .byte 2\n" +
		".text\n_start:\n\tmov al, [rip+y]\n"
	a := openAndWait(t, ctrl, assemble(t, src, false))
	ctrl.FollowInsn(0)
	require.Equal(t, a.NavSeq, ctrl.Snapshot().Analysis.NavSeq, "moved")
	require.Contains(t, ctrl.Snapshot().StatusText, "several sections are named .data.f")
}
