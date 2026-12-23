package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	if a := ctrl.Snapshot().Analysis; a != (Analysis{}) {
		t.Fatalf("Analysis = %+v, want zero", a)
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
	if got := ctrl.Snapshot().Analysis; got != a {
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
