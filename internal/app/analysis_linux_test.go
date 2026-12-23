package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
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
	if err := os.WriteFile(src, []byte(exitProgram+label+":\n\tret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"as", "-o", obj, src}, {"ld", "-o", bin, obj}} {
		if out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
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
	ctrl.RunBuildAndExec(src)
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
	if a := ctrl.Snapshot().Analysis; !reflect.DeepEqual(a, Analysis{Selected: -1}) {
		t.Fatalf("Analysis = %+v, want empty", a)
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if ctrl.an.dir != "" {
		t.Fatalf("temporary copy made in %s", ctrl.an.dir)
	}
}

func TestAnalysisFailureIsQuiet(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	bin := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(bin, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := ctrl.Snapshot()
	ctrl.reportBuild(buildPlan{}, &toolchain.BuildResult{BinaryPath: bin}, nil, "")
	a := waitAnalysis(t, ctrl, "failure", func(a Analysis) bool { return a.Err != "" })
	after := ctrl.Snapshot()
	if !strings.Contains(a.Err, "not an ELF file") || a.Listing != nil {
		t.Fatalf("Analysis = %+v", a)
	}
	if after.StatusKind != before.StatusKind || after.StatusText != before.StatusText || !slices.Equal(after.Logs, before.Logs) {
		t.Fatalf("status or logs changed: %q %v", after.StatusText, after.Logs)
	}
}

func TestAnalysisAfterBuild(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	buildAndWait(t, ctrl, exitProgram)
	a := waitAnalysis(t, ctrl, "build listing", listed)
	if !hasLabel(a.Listing, "_start") || a.Opened || a.Info == nil || a.Seq != 1 || a.Listing.Syntax != "intel" {
		t.Fatalf("Analysis = %+v", a)
	}
	if a.Name != ctrl.Snapshot().Tabs[0].Title {
		t.Fatalf("Name = %q", a.Name)
	}
	// The run is over, so its build directory is gone.
	if _, err := os.Stat(a.Path); err != nil {
		t.Fatal(err)
	}
	buildAndWait(t, ctrl, exitProgram+"again:\n\tret\n")
	b := waitAnalysis(t, ctrl, "rebuilt listing", func(a Analysis) bool { return hasLabel(a.Listing, "again") })
	if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
		t.Fatalf("previous copy still there: %v", err)
	}
	ctrl.Close()
	if _, err := os.Stat(filepath.Dir(b.Path)); !os.IsNotExist(err) {
		t.Fatalf("copy directory still there: %v", err)
	}
}

func TestAnalysisSyntaxToggleCached(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	first := openAndWait(t, ctrl, buildProgram(t, "one"))
	if first.Listing.Syntax != "intel" {
		t.Fatalf("Syntax = %q, want intel", first.Listing.Syntax)
	}
	att := toggleAndWait(t, ctrl, "att")
	again := toggleAndWait(t, ctrl, "intel")
	if again.Listing != first.Listing || att.Seq != first.Seq+1 || again.Seq != att.Seq+1 {
		t.Fatalf("listing not reused: %p %p, seq %d %d %d", first.Listing, again.Listing, first.Seq, att.Seq, again.Seq)
	}
}

func TestAnalysisSyntaxSurvivesDebug(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, &fakeDebugEngine{available: true})
	ctrl.EnableBuildAnalysis()
	buildAndWait(t, ctrl, exitProgram)
	waitAnalysis(t, ctrl, "build listing", listed)
	toggleAndWait(t, ctrl, "att")

	ctrl.StartDebug(exitProgram)
	waitUntil(t, 10*time.Second, "debug started", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState != DebugIdle
	})
	ctrl.StopDebug()
	waitIdle(t, ctrl)
	a := waitAnalysis(t, ctrl, "listing after debug", listed)
	if a.Listing.Syntax != "att" {
		t.Fatalf("Syntax = %q, want att", a.Listing.Syntax)
	}
	toggleAndWait(t, ctrl, "intel")
}

func TestOpenBinaryKeepsPriority(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.EnableBuildAnalysis()
	bin := buildProgram(t, "opened")
	openAndWait(t, ctrl, bin)
	buildAndWait(t, ctrl, exitProgram+"built:\n\tret\n")
	if a := ctrl.Snapshot().Analysis; !a.Opened || a.Path != bin || !hasLabel(a.Listing, "opened") {
		t.Fatalf("Analysis = %+v", a)
	}
	ctrl.CloseBinary()
	a := waitAnalysis(t, ctrl, "build listing", listed)
	if a.Opened || !hasLabel(a.Listing, "built") {
		t.Fatalf("Analysis = %+v", a)
	}
}

func TestOpenBinaryLatestWins(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	first, second := buildProgram(t, "first"), buildProgram(t, "second")
	ctrl.OpenBinary(first)
	a := openAndWait(t, ctrl, second)
	if !hasLabel(a.Listing, "second") {
		t.Fatalf("Analysis = %+v", a)
	}
	ctrl.wg.Wait() // the first load has finished too
	if got := ctrl.Snapshot().Analysis; !reflect.DeepEqual(got, a) {
		t.Fatalf("late result kept: %+v", got)
	}
	if !hasLogContaining(ctrl.Snapshot().Logs, "[binary] second: 4 instructions") {
		t.Fatalf("logs = %v", ctrl.Snapshot().Logs)
	}
}

func TestAnalysisFileReplaced(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	bin := buildProgram(t, "old")
	openAndWait(t, ctrl, bin)
	if err := os.Rename(buildProgram(t, "new"), bin); err != nil {
		t.Fatal(err)
	}
	a := toggleAndWait(t, ctrl, "att")
	if !hasLabel(a.Listing, "new") {
		t.Fatalf("stale listing: %+v", a.Listing.Insns)
	}
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	ctrl.ToggleDisassemblyFlavor()
	b := waitAnalysis(t, ctrl, "error", func(a Analysis) bool { return a.Err != "" })
	if b.Listing != a.Listing || b.Seq != a.Seq {
		t.Fatalf("previous listing lost: %+v", b)
	}
}

func TestOpenBinaryNotELF(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	tabs := len(ctrl.Snapshot().Tabs)
	ctrl.OpenBinary(path)
	waitAnalysis(t, ctrl, "error", func(a Analysis) bool { return strings.Contains(a.Err, "not an ELF file") })
	if got := len(ctrl.Snapshot().Tabs); got != tabs {
		t.Fatalf("tabs = %d, want %d", got, tabs)
	}
}

func TestOpenPathELF(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.OpenPath(buildProgram(t, "prog"))
	a := waitAnalysis(t, ctrl, "listing", listed)
	s := ctrl.Snapshot()
	if !a.Opened || a.Name != "prog" || s.WorkspaceRoot != "" || len(s.Tabs) != 1 {
		t.Fatalf("Analysis = %+v, root %q, tabs %v", a, s.WorkspaceRoot, s.Tabs)
	}
}

func TestOpenFileELF(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	bin := buildProgram(t, "prog")
	dir, err := filepath.EvalSymlinks(filepath.Dir(bin))
	if err != nil {
		t.Fatal(err)
	}
	waitForWorkspaceOpen(t, ctrl, dir)
	active := ctrl.Snapshot().ActiveTabID
	if err := ctrl.OpenFile("prog"); err != nil {
		t.Fatal(err)
	}
	a := waitAnalysis(t, ctrl, "listing", listed)
	if !a.Opened || ctrl.Snapshot().ActiveTabID != active {
		t.Fatalf("Analysis = %+v, tab %q", a, ctrl.Snapshot().ActiveTabID)
	}
}

func TestCloseDuringLoad(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctrl.OpenBinary(self)
	start := time.Now()
	ctrl.Close()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Close took %v", d)
	}
}

func TestSnapshotAnalysisAllocs(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), nil, nil)
	allocs := func() float64 { return testing.AllocsPerRun(20, func() { ctrl.Snapshot() }) }
	empty := allocs()
	ctrl.mu.Lock()
	ctrl.an.view.Listing = &toolchain.Disassembly{Insns: make([]toolchain.Insn, 500_000)}
	ctrl.mu.Unlock()
	if full := allocs(); full != empty {
		t.Fatalf("Snapshot allocs = %v with a listing, %v without", full, empty)
	}
}

// assemble builds src into an object file, or with ldArgs into an executable.
func assemble(t *testing.T, src string, link bool, ldArgs ...string) string {
	t.Helper()
	dir := t.TempDir()
	in, obj, bin := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
	if err := os.WriteFile(in, []byte(".intel_syntax noprefix\n.globl _start\n"+src), 0o600); err != nil {
		t.Fatal(err)
	}
	steps := [][]string{{"as", "-o", obj, in}}
	if link {
		steps = append(steps, append([]string{"ld", "-o", bin, obj}, ldArgs...))
	}
	for _, args := range steps {
		if out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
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
	if err := ctrl.GotoBinary(expr); err != nil {
		t.Fatalf("GotoBinary(%q): %v", expr, err)
	}
	return waitSelected(t, ctrl, want)
}

func TestGotoBinary(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	msg, ok := openAndWait(t, ctrl, assemble(t, navProgram, true)).Info.Lookup("msg")
	if !ok {
		t.Fatal("no msg symbol")
	}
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
			if err == nil || err.Error() != tc.err || s.StatusText != tc.err || !reflect.DeepEqual(s.Analysis, before) {
				t.Errorf("GotoBinary(%q) = %v, status %q, analysis changed %v", tc.expr, err, s.StatusText, !reflect.DeepEqual(s.Analysis, before))
			}
			continue
		}
		if err != nil || selectedAddr(s.Analysis) != tc.want || s.Analysis.NavSeq != before.NavSeq+1 {
			t.Errorf("GotoBinary(%q) = %v, selected 0x%x, want 0x%x", tc.expr, err, selectedAddr(s.Analysis), tc.want)
		}
	}
	if want := "0x401007 is inside the instruction at 0x401005"; !hasLogContaining(ctrl.Snapshot().Logs, want) {
		t.Errorf("logs lack %q", want)
	}
}

func TestFollowAndBack(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, navProgram, true))

	ctrl.FollowInsn(0) // call f
	a := ctrl.Snapshot().Analysis
	if selectedAddr(a) != 0x40100e || !a.CanBack || a.CanForward {
		t.Fatalf("follow: selected 0x%x, back %v, forward %v", selectedAddr(a), a.CanBack, a.CanForward)
	}
	ctrl.BinaryBack()
	a = ctrl.Snapshot().Analysis
	if selectedAddr(a) != 0x401000 || a.CanBack || !a.CanForward {
		t.Fatalf("back: selected 0x%x, back %v, forward %v", selectedAddr(a), a.CanBack, a.CanForward)
	}
	ctrl.BinaryBack() // nothing left
	ctrl.BinaryForward()
	a = ctrl.Snapshot().Analysis
	if selectedAddr(a) != 0x40100e || !a.CanBack || a.CanForward {
		t.Fatalf("forward: selected 0x%x, back %v, forward %v", selectedAddr(a), a.CanBack, a.CanForward)
	}
	ctrl.FollowInsn(a.Selected) // lea of msg
	if got := ctrl.Snapshot().StatusText; !strings.HasSuffix(got, " is data (.data)") {
		t.Fatalf("status = %q", got)
	}
	ctrl.FollowInsn(1) // mov eax, 60
	if got := ctrl.Snapshot().StatusText; got != "nothing to follow on this instruction" {
		t.Fatalf("status = %q", got)
	}
	for range maxNavHistory + 5 {
		ctrl.FollowInsn(0)
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if len(ctrl.an.back) != maxNavHistory {
		t.Fatalf("history holds %d entries", len(ctrl.an.back))
	}
}

func TestSelectionSurvivesSyntaxToggle(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, navProgram, true))
	mustGoto(t, ctrl, "f", 0x40100e)
	a := toggleAndWait(t, ctrl, "att")
	if selectedAddr(a) != 0x40100e || !a.CanBack {
		t.Fatalf("selected 0x%x, back %v", selectedAddr(a), a.CanBack)
	}
	ctrl.BinaryBack()
	waitSelected(t, ctrl, 0x401000)
	openAndWait(t, ctrl, assemble(t, navProgram, true)) // another file
	if a := ctrl.Snapshot().Analysis; a.Selected != -1 || a.CanBack || a.CanForward {
		t.Fatalf("new target keeps %d, back %v, forward %v", a.Selected, a.CanBack, a.CanForward)
	}
}

// openCapped opens bin with an output cap small enough to truncate it.
func openCapped(t *testing.T, bin string) (*Controller, Analysis) {
	t.Helper()
	ctrl := analysisController(t, nil)
	ctrl.mu.Lock()
	ctrl.an.maxOutput = 1200
	ctrl.mu.Unlock()
	a := openAndWait(t, ctrl, bin)
	if !a.Listing.Truncated || len(a.Listing.Insns) > 100 {
		t.Fatalf("fixture not truncated: %d instructions", len(a.Listing.Insns))
	}
	return ctrl, a
}

func TestGotoOutsideWindow(t *testing.T) {
	t.Parallel()
	ctrl, first := openCapped(t, assemble(t, longProgram, true))
	ctrl.SelectInsn(1)

	a := mustGoto(t, ctrl, "last", 0x4013e8)
	if a.Listing == first.Listing || !a.Listing.Anchored || a.Listing.Insns[0].Addr != 0x4013e8 || !a.CanBack {
		t.Fatalf("window: %+v", a)
	}
	ctrl.BinaryBack()
	b := waitSelected(t, ctrl, 0x401005)
	if b.Listing != first.Listing || !b.CanForward {
		t.Fatalf("earlier window not restored from the cache: %+v", b)
	}
	// _start is near enough to start at, but its window ends before this.
	c := mustGoto(t, ctrl, "0x401320", 0x401320)
	if c.Listing.Anchored || c.Listing.Insns[0].Addr != 0x401320 {
		t.Fatalf("window: anchored %v, first 0x%x", c.Listing.Anchored, c.Listing.Insns[0].Addr)
	}
}

func TestWindowAnchoring(t *testing.T) {
	t.Parallel()
	src := strings.Repeat("\tmov eax, 1\n", 100) + "_start:\n" + strings.Repeat("\tmov eax, 1\n", 100) + "\tret\n"
	ctrl, a := openCapped(t, assemble(t, src, true, "-s"))
	if !a.Listing.Anchored || len(a.Info.Symbols) != 0 {
		t.Fatalf("first window: anchored %v, %d symbols", a.Listing.Anchored, len(a.Info.Symbols))
	}
	const entry = 0x401000 + 500

	// Two bytes into the 61st mov.
	a = mustGoto(t, ctrl, "0x40112e", 0x40112e)
	if a.Listing.Anchored {
		t.Fatal("typed mid-instruction address is anchored")
	}
	ctrl.ContinueListing()
	b := waitAnalysis(t, ctrl, "continued", func(b Analysis) bool { return b.Listing != a.Listing })
	if b.Listing.Anchored {
		t.Fatal("continuation of an unanchored window is anchored")
	}
	if a = mustGoto(t, ctrl, "0x401000", 0x401000); !a.Listing.Anchored {
		t.Fatal("section start is not anchored")
	}
	if a = mustGoto(t, ctrl, fmt.Sprintf("0x%x", entry), entry); !a.Listing.Anchored {
		t.Fatal("entry point is not anchored")
	}
	last := a.Listing.Insns[len(a.Listing.Insns)-1]
	ctrl.ContinueListing()
	b = waitSelected(t, ctrl, last.Addr+uint64(last.Size))
	if !b.Listing.Anchored || b.Selected != 0 {
		t.Fatalf("Continue: anchored %v, selected %d", b.Listing.Anchored, b.Selected)
	}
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
	if section(a) != ".text2" {
		t.Fatalf("b is in %s", section(a))
	}
	ctrl.FollowInsn(a.Selected)
	a = waitSelected(t, ctrl, 3)
	if section(a) != ".text2" || a.Listing.Insns[a.Selected].Text != "ret" {
		t.Fatalf("jump went to %s %q", section(a), a.Listing.Insns[a.Selected].Text)
	}
	if a = mustGoto(t, ctrl, "0x2", 2); section(a) != ".text2" {
		t.Fatalf("address resolved in %s", section(a))
	}
	if a = mustGoto(t, ctrl, "_start", 0); section(a) != ".text" {
		t.Fatalf("_start is in %s", section(a))
	}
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
	if a := ctrl.Snapshot().Analysis; a.Query != "" || a.Searching {
		t.Fatalf("Analysis = %+v", a)
	}
	openAndWait(t, ctrl, assemble(t, navProgram, true))
	ctrl.SearchBinary("call")
	ctrl.SearchBinary("syscall")
	a := waitSearch(t, ctrl, "syscall")
	ctrl.wg.Wait() // the first search has finished too
	if got := hitTexts(ctrl.Snapshot().Analysis); !slices.Equal(got, []string{"syscall"}) || a.HitsMore {
		t.Fatalf("hits = %v", got)
	}

	// The hits follow the listing they index.
	toggleAndWait(t, ctrl, "att")
	if got := hitTexts(waitSearch(t, ctrl, "syscall")); !slices.Equal(got, []string{"syscall"}) {
		t.Fatalf("hits after a new listing = %v", got)
	}

	ctrl.SearchBinary("hex:0")
	if a = waitSearch(t, ctrl, "hex:0"); a.SearchErr == "" || len(a.Hits) != 0 {
		t.Fatalf("Analysis = %+v", a)
	}
	ctrl.SearchBinary("")
	if a = ctrl.Snapshot().Analysis; a.SearchErr != "" || a.Hits != nil || a.Searching {
		t.Fatalf("Analysis = %+v", a)
	}

	ctrl.SearchBinary("ret")
	openAndWait(t, ctrl, buildProgram(t, "other"))
	ctrl.wg.Wait()
	if a = ctrl.Snapshot().Analysis; a.Query != "" || a.Hits != nil {
		t.Fatalf("search survived another file: %+v", a)
	}
}

func TestSearchHitsCapped(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, "_start:\n"+strings.Repeat("\tnop\n", maxSearchHits+1), true))
	ctrl.SearchBinary("nop")
	if a := waitSearch(t, ctrl, "nop"); len(a.Hits) != maxSearchHits || !a.HitsMore {
		t.Fatalf("%d hits, more=%v", len(a.Hits), a.HitsMore)
	}
}

func TestGotoInsnKeepsHistory(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, navProgram, true))
	mustGoto(t, ctrl, "f", 0x40100e)
	if err := ctrl.GotoInsn(0); err != nil {
		t.Fatal(err)
	}
	a := waitSelected(t, ctrl, 0x401000)
	if !a.CanBack {
		t.Fatal("no history")
	}
	ctrl.BinaryBack()
	waitSelected(t, ctrl, 0x40100e)
	if err := ctrl.GotoInsn(len(a.Listing.Insns)); err == nil {
		t.Fatal("no error past the listing")
	}
}

// TestPartialWindows: the last window of a capped file is not truncated, yet
// covers only its end.
func TestPartialWindows(t *testing.T) {
	t.Parallel()
	bin := assemble(t, longProgram, true)
	if a := openAndWait(t, analysisController(t, nil), bin); a.Partial {
		t.Fatal("the whole file is partial")
	}

	ctrl, a := openCapped(t, bin)
	if !a.Partial || !a.Listing.Truncated {
		t.Fatalf("first window: partial=%v", a.Partial)
	}
	for a.Listing.Truncated {
		seq := a.Seq
		ctrl.ContinueListing()
		a = waitAnalysis(t, ctrl, "next window", func(a Analysis) bool { return a.Seq > seq })
	}
	if !a.Partial {
		t.Fatal("the last window is not marked partial")
	}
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
	if !ok {
		t.Fatalf("no instruction at 0x%x", addr)
	}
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
	if err := ctrl.GotoBinary("_start"); err != nil {
		t.Fatal(err)
	}
	if s := ctrl.Snapshot().Analysis; s.Graph != nil || s.GraphBusy || graphBuilds(ctrl) != 0 {
		t.Fatalf("closed: graph %v, busy %v, builds %d", s.Graph, s.GraphBusy, graphBuilds(ctrl))
	}

	ctrl.SetGraphOpen(true)
	waitGraph(t, ctrl, "graph", graphHolds)
	ctrl.SetGraphOpen(false)
	if s := ctrl.Snapshot().Analysis; s.Graph != nil || s.GraphBusy {
		t.Errorf("after closing: graph %v, busy %v", s.Graph, s.GraphBusy)
	}
	ctrl.SelectInsn(len(a.Listing.Insns) - 1)
	if s := ctrl.Snapshot().Analysis; s.Graph != nil || s.GraphBusy {
		t.Errorf("selection while closed: graph %v, busy %v", s.Graph, s.GraphBusy)
	}
}

func TestGraphFollowsSelection(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	ctrl.SetGraphOpen(true) // before anything is loaded
	ctrl.OpenBinary(assemble(t, graphProgram, true))
	a := waitGraph(t, ctrl, "graph of the entry point", func(a Analysis) bool { return a.Graph != nil })
	start := a.Graph
	if a.Selected != -1 || start.Name != "_start" {
		t.Fatalf("selected %d, graph %q", a.Selected, start.Name)
	}

	ctrl.SelectInsn(1)
	if got := ctrl.Snapshot().Analysis; got.Graph != start || got.GraphBusy {
		t.Fatalf("selection inside the function: graph %p (was %p), busy %v", got.Graph, start, got.GraphBusy)
	}

	ctrl.FollowInsn(0) // call f
	if got := ctrl.Snapshot().Analysis; got.Graph == nil {
		t.Fatal("the old graph is gone before the new one is ready")
	}
	a = waitGraph(t, ctrl, "graph of f", func(a Analysis) bool { return a.Graph != start && graphHolds(a) })
	if a.Graph.Name != "f" {
		t.Errorf("name %q, want f", a.Graph.Name)
	}

	ctrl.BinaryBack()
	a = waitGraph(t, ctrl, "back in _start", func(a Analysis) bool { return graphHolds(a) && a.Graph.Name == "_start" })
	if a.Selected != 0 {
		t.Errorf("selected %d after going back", a.Selected)
	}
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
		if a.Listing != old.Listing && a.Graph == old.Graph {
			t.Fatal("a graph of the old listing is shown with the new one")
		}
		return a.Listing != old.Listing && a.Graph != nil && !a.GraphBusy
	})

	ctrl.CloseBinary()
	if a = ctrl.Snapshot().Analysis; a.Graph != nil || a.GraphBusy || a.GraphCallers != 0 {
		t.Errorf("after closing the binary: %+v", a)
	}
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
	if a.Graph.Name != "f" || a.GraphErr != "" {
		t.Errorf("graph %q, error %q", a.Graph.Name, a.GraphErr)
	}
	ctrl.Close() // waits for the superseded builds
	if got := ctrl.Snapshot().Analysis.Graph; got != a.Graph {
		t.Errorf("a superseded build replaced the graph with %q", got.Name)
	}
}

func lookupSymbol(t *testing.T, a Analysis, name string) uint64 {
	t.Helper()
	s, ok := a.Info.Lookup(name)
	if !ok {
		t.Fatalf("no %s symbol", name)
	}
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
	if a.GraphErr != toolchain.ErrCFGUnsupported.Error() || a.Graph != nil || a.Listing == nil || a.Err != "" {
		t.Errorf("error %q, graph %v, listing %v, Err %q", a.GraphErr, a.Graph, a.Listing != nil, a.Err)
	}
	if err := ctrl.GotoBinary("f"); err != nil {
		t.Errorf("listing unusable: %v", err)
	}
}

func TestGraphSelectionBeyondLimit(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("_start:\n")
	for i := range 2000 {
		fmt.Fprintf(&src, "\tjz .L%d\n.L%d:\n", i, i)
	}
	src.WriteString("\tret\n")

	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, src.String(), true))
	const sel = 1500
	ctrl.SelectInsn(sel)
	ctrl.SetGraphOpen(true)
	a := waitGraph(t, ctrl, "graph", graphHolds)
	if !a.Graph.Partial || a.GraphErr != "" {
		t.Errorf("partial %v, error %q", a.Graph.Partial, a.GraphErr)
	}
	ctrl.SelectInsn(sel)
	ctrl.SetGraphOpen(true)
	ctrl.SelectInsn(sel + 1)
	ctrl.SelectInsn(sel)
	if n := graphBuilds(ctrl); n != 1 || ctrl.Snapshot().Analysis.Graph != a.Graph {
		t.Errorf("%d builds, want 1", n)
	}
}

func TestGraphCallers(t *testing.T) {
	t.Parallel()
	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, assemble(t, graphProgram, true))
	if err := ctrl.GotoBinary("f"); err != nil {
		t.Fatal(err)
	}
	ctrl.SetGraphOpen(true)
	a := waitGraph(t, ctrl, "graph of f", graphHolds)
	if a.GraphCallers != 2 {
		t.Errorf("GraphCallers = %d, want 2", a.GraphCallers)
	}
}

func TestGotoInferredMain(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not installed")
	}
	dir := t.TempDir()
	src, exe := filepath.Join(dir, "p.c"), filepath.Join(dir, "p")
	const code = "#include <stdio.h>\nint main(int argc, char **argv) {\n\tfor (int i = 0; i < argc; i++)\n\t\tputs(argv[i]);\n\treturn 0;\n}\n"
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"gcc", "-O2", "-o", exe, src}, {"strip", "-o", exe + ".stripped", exe}} {
		if out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
	}
	unstripped, err := toolchain.ReadELFInfo(exe)
	if err != nil {
		t.Fatal(err)
	}
	want, ok := unstripped.Lookup("main")
	if !ok {
		t.Fatal("no main symbol")
	}

	ctrl := analysisController(t, nil)
	openAndWait(t, ctrl, exe+".stripped")
	mustGoto(t, ctrl, "main", want.Addr)
	if logs := ctrl.Snapshot().Logs; !hasLogContaining(logs, "main inferred from the call to __libc_start_main") {
		t.Errorf("logs %q", logs)
	}
}

// A window anchored on the old file says nothing about where the new one's
// instructions start.
func TestContinuedWindowDoesNotOutliveFile(t *testing.T) {
	t.Parallel()
	ctrl, first := openCapped(t, assemble(t, longProgram, true, "-s"))
	ctrl.ContinueListing()
	a := waitAnalysis(t, ctrl, "continued", func(a Analysis) bool { return a.Listing != first.Listing })
	mid := a.Listing.Insns[0].Addr
	if !a.Listing.Anchored || !a.CanBack {
		t.Fatalf("window: anchored %v, back %v", a.Listing.Anchored, a.CanBack)
	}

	// One byte more at the start puts mid inside an instruction.
	shifted := assemble(t, "_start:\n\tnop\n"+strings.TrimPrefix(longProgram, "_start:\n"), true, "-s")
	if err := os.Rename(shifted, first.Path); err != nil {
		t.Fatal(err)
	}
	b := toggleAndWait(t, ctrl, "att")
	if b.Listing.Insns[0].Addr != b.Info.Entry || b.CanBack || b.CanForward || b.Partial != b.Listing.Truncated {
		t.Fatalf("old window kept: first 0x%x, back %v, forward %v", b.Listing.Insns[0].Addr, b.CanBack, b.CanForward)
	}
	ctrl.ToggleBinaryBreakpoint(mid)
	if bps := ctrl.Snapshot().BinaryBreakpoints; len(bps) != 0 {
		t.Fatalf("mid-instruction breakpoint accepted: %x", bps)
	}
}
