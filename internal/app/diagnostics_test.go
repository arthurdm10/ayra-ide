package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
)

func runBuildAndWait(t *testing.T, ctrl *Controller) StateSnapshot {
	t.Helper()
	ctrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "build finished", func() bool {
		return !ctrl.Snapshot().Busy
	})
	return ctrl.Snapshot()
}

func TestBuildDiagnosticsMapStagedSourceToTab(t *testing.T) {
	ctrl, backend, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", ".globl _start\n_start:\n  foo %rax\n")

	staged := filepath.Join(t.TempDir(), "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: staged,
			BuildLog:   staged + ": Assembler messages:\n" + staged + ":3: Error: no such instruction: `foo'\n",
		}, errors.New("assemble failed")
	}

	before := ctrl.Snapshot().DiagVersion
	snap := runBuildAndWait(t, ctrl)

	if snap.DiagVersion != before+1 {
		t.Fatalf("DiagVersion = %d, want %d", snap.DiagVersion, before+1)
	}
	if len(snap.Diagnostics) != 1 {
		t.Fatalf("Diagnostics len = %d, want 1 (%+v)", len(snap.Diagnostics), snap.Diagnostics)
	}
	d := snap.Diagnostics[0]
	if d.DocID != "main.s" || d.Line != 3 || d.Severity != toolchain.SeverityError {
		t.Fatalf("unexpected diagnostic: %+v", d)
	}
	wantRow := "main.s:3: error: no such instruction: `foo'"
	if d.Row != wantRow {
		t.Fatalf("Row = %q, want %q", d.Row, wantRow)
	}
	if !slices.Contains(snap.Logs, wantRow) {
		t.Fatalf("Logs missing %q: %v", wantRow, snap.Logs)
	}
	if !slices.Contains(snap.Logs, "main.s: Assembler messages:") {
		t.Fatalf("Logs missing rewritten header: %v", snap.Logs)
	}
	for _, line := range snap.Logs {
		if strings.Contains(line, staged) {
			t.Fatalf("log leaked staged path %q: %q", staged, line)
		}
	}
}

func TestBuildDiagnosticsScratchTab(t *testing.T) {
	staged := filepath.Join(t.TempDir(), "main.s")
	backend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		buildFn: func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
			return &toolchain.BuildResult{
				Assembler:  toolchain.KindGAS,
				SourcePath: staged,
				BuildLog:   staged + ":2: Error: bad op\n",
			}, errors.New("assemble failed")
		},
	}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, nil, nil)
	defer ctrl.Close()

	scratch := ctrl.NewScratchTab("")
	snap := runBuildAndWait(t, ctrl)

	if len(snap.Diagnostics) != 1 {
		t.Fatalf("Diagnostics len = %d, want 1", len(snap.Diagnostics))
	}
	d := snap.Diagnostics[0]
	if d.DocID != scratch.ID {
		t.Fatalf("DocID = %q, want %q", d.DocID, scratch.ID)
	}
	if !strings.HasPrefix(d.Row, scratch.Title+":") {
		t.Fatalf("Row = %q, want prefix %q", d.Row, scratch.Title+":")
	}
}

func TestGotoDiagnosticOpensIncludeFile(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	incPath := filepath.Join(root, "lib.inc")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: filepath.Join(root, "main.s"),
			BuildLog:   incPath + ":2: Error: bad\n",
		}, errors.New("assemble failed")
	}

	before := runBuildAndWait(t, ctrl)
	ctrl.GotoDiagnostic(0)
	after := ctrl.Snapshot()

	if after.ActiveTabID != "lib.inc" {
		t.Fatalf("ActiveTabID = %q, want %q", after.ActiveTabID, "lib.inc")
	}
	if after.Reveal.DocID != "lib.inc" || after.Reveal.Line != 2 || after.Reveal.Seq <= before.Reveal.Seq {
		t.Fatalf("Reveal = %+v (prev seq %d), want lib.inc:2 with higher seq", after.Reveal, before.Reveal.Seq)
	}
}

func TestReportBuildListsBeginnerMistakes(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	src := ".intel_syntax noprefix\n.section .text\n.global _start\n_start:\n    mov rax, 5\n"
	ctrl.UpdateTabContent("main.s", src)
	binPath := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: filepath.Join(root, "main.s"),
			BinaryPath: binPath,
		}, nil
	}

	snap := runBuildAndWait(t, ctrl)
	if snap.StatusKind != statusOk {
		t.Fatalf("StatusKind = %q (%q), want ok", snap.StatusKind, snap.StatusText)
	}
	var found bool
	for _, d := range snap.Diagnostics {
		if d.DocID == "main.s" && d.Line == 5 && d.Severity == toolchain.SeverityWarning &&
			strings.Contains(d.Message, "Execution continues past the last instruction") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("diagnostics missing beginner warning on line 5: %+v", snap.Diagnostics)
	}
}

// TestReportBuildWarnsAboutClangMemoryConstants: only Clang reads the constant
// as an address, so the same source gets no warning from a GAS build.
func TestReportBuildWarnsAboutClangMemoryConstants(t *testing.T) {
	const src = ".intel_syntax noprefix\n.data\nmsg: .ascii \"abcd\"\nlen = . - msg\n.text\n.global _start\n_start:\n    mov rdx, len\n    jmp _start\n"
	for kind, want := range map[toolchain.Kind]bool{toolchain.KindClang: true, toolchain.KindGAS: false} {
		t.Run(string(kind), func(t *testing.T) {
			ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
			ctrl.UpdateTabContent("main.s", src)
			binPath := filepath.Join(t.TempDir(), "prog")
			if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
				return &toolchain.BuildResult{Assembler: kind, SourcePath: filepath.Join(root, "main.s"), BinaryPath: binPath}, nil
			}
			snap := runBuildAndWait(t, ctrl)
			got := slices.ContainsFunc(snap.Diagnostics, func(d Diagnostic) bool {
				return d.DocID == "main.s" && d.Line == 8 && d.Col == 14 &&
					d.Severity == toolchain.SeverityWarning && strings.Contains(d.Message, "OFFSET len")
			})
			if got != want {
				t.Fatalf("warning shown = %v, want %v: %+v", got, want, snap.Diagnostics)
			}
		})
	}
}

// TestReportBuildReadsSourceAsBuilt: selecting another assembler while a build
// runs must not change how that build's source is read. By NASM's rules "used"
// would be inside a string, and so never referenced.
func TestReportBuildReadsSourceAsBuilt(t *testing.T) {
	dir := t.TempDir()
	gas := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: dir}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		gas, &fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: dir},
	}, nil)
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "used: .byte 0\n.global _start\n_start: movb $'a, used\n    jmp _start\n")
	gas.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		ctrl.SetAssembler(toolchain.KindNASM)
		return nil, errors.New("build failed")
	}
	snap := runBuildAndWait(t, ctrl)
	if snap.Assembler != toolchain.KindNASM {
		t.Fatalf("assembler = %s, want nasm", snap.Assembler)
	}
	for _, d := range snap.Diagnostics {
		if strings.Contains(d.Message, "never referenced") {
			t.Errorf("unexpected %q", d.Row)
		}
	}
}

func TestNextDiagnosticWrapsAndSkipsUnmapped(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})

	// No diagnostics: Reveal.Seq unchanged.
	seq0 := ctrl.Snapshot().Reveal.Seq
	ctrl.NextDiagnostic(1)
	if got := ctrl.Snapshot().Reveal.Seq; got != seq0 {
		t.Fatalf("NextDiagnostic with empty list bumped Seq %d -> %d", seq0, got)
	}

	mainPath := filepath.Join(root, "main.s")
	incPath := filepath.Join(root, "lib.inc")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
			BuildLog: mainPath + ":1: Error: e0\n" +
				"/elsewhere/x.s:1: Error: e\n" +
				incPath + ":2: Error: e2\n",
		}, errors.New("assemble failed")
	}
	runBuildAndWait(t, ctrl)

	ctrl.NextDiagnostic(1)
	if r := ctrl.Snapshot().Reveal; r.DocID != "main.s" || r.Line != 1 {
		t.Fatalf("first NextDiagnostic(+1) = %+v, want main.s:1", r)
	}
	ctrl.NextDiagnostic(1)
	if r := ctrl.Snapshot().Reveal; r.DocID != "lib.inc" || r.Line != 2 {
		t.Fatalf("second NextDiagnostic(+1) = %+v, want lib.inc:2", r)
	}
	ctrl.NextDiagnostic(1)
	if r := ctrl.Snapshot().Reveal; r.DocID != "main.s" || r.Line != 1 {
		t.Fatalf("wrapped NextDiagnostic(+1) = %+v, want main.s:1", r)
	}
	ctrl.NextDiagnostic(-1)
	if r := ctrl.Snapshot().Reveal; r.DocID != "lib.inc" || r.Line != 2 {
		t.Fatalf("wrapped NextDiagnostic(-1) = %+v, want lib.inc:2", r)
	}
}

func TestBuildDiagnosticsWarningsOnSuccess(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	mainPath := filepath.Join(root, "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
			BuildLog:   mainPath + ":2: Warning: w\n",
			BinarySize: 42,
		}, nil
	}

	snap := runBuildAndWait(t, ctrl)
	if len(snap.Diagnostics) != 1 {
		t.Fatalf("Diagnostics len = %d, want 1", len(snap.Diagnostics))
	}
	d := snap.Diagnostics[0]
	if d.Severity != toolchain.SeverityWarning || d.DocID != "main.s" || d.Line != 2 {
		t.Fatalf("unexpected warning diagnostic: %+v", d)
	}
	builtIdx := slices.IndexFunc(snap.Logs, func(s string) bool { return strings.HasPrefix(s, "── Built ") })
	rowIdx := slices.Index(snap.Logs, d.Row)
	if builtIdx < 0 || rowIdx <= builtIdx {
		t.Fatalf("expected warning row %q after Built line (built=%d row=%d): %v", d.Row, builtIdx, rowIdx, snap.Logs)
	}
}

func TestSuccessfulBuildClearsDiagnostics(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	mainPath := filepath.Join(root, "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
			BuildLog:   mainPath + ":1: Error: boom\n",
		}, errors.New("assemble failed")
	}

	v0 := ctrl.Snapshot().DiagVersion
	if snap := runBuildAndWait(t, ctrl); len(snap.Diagnostics) != 1 {
		t.Fatalf("expected 1 diagnostic after failing build, got %+v", snap.Diagnostics)
	}

	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
		}, nil
	}
	snap := runBuildAndWait(t, ctrl)
	if len(snap.Diagnostics) != 0 {
		t.Fatalf("Diagnostics = %+v, want empty", snap.Diagnostics)
	}
	if snap.DiagVersion != v0+2 {
		t.Fatalf("DiagVersion = %d, want %d", snap.DiagVersion, v0+2)
	}
}

func TestOpenFolderClearsDiagnostics(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	mainPath := filepath.Join(root, "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
			BuildLog:   mainPath + ":1: Error: boom\n",
		}, errors.New("assemble failed")
	}
	s1 := runBuildAndWait(t, ctrl)
	if len(s1.Diagnostics) != 1 {
		t.Fatalf("expected 1 diagnostic, got %+v", s1.Diagnostics)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "other.s"), []byte("_start:\n  ret\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ctrl.OpenFolder(other)
	waitUntil(t, 2*time.Second, "other folder opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "other.s"
	})
	s2 := ctrl.Snapshot()
	if len(s2.Diagnostics) != 0 {
		t.Fatalf("Diagnostics after OpenFolder = %+v, want empty", s2.Diagnostics)
	}
	if s2.DiagVersion <= s1.DiagVersion {
		t.Fatalf("DiagVersion did not advance (%d -> %d)", s1.DiagVersion, s2.DiagVersion)
	}
}

func TestGotoDiagnosticMissingTabDoesNotArmReveal(t *testing.T) {
	staged := filepath.Join(t.TempDir(), "main.s")
	backend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		buildFn: func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
			return &toolchain.BuildResult{
				Assembler:  toolchain.KindGAS,
				SourcePath: staged,
				BuildLog:   staged + ":2: Error: bad op\n",
			}, errors.New("assemble failed")
		},
	}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, nil, nil)
	defer ctrl.Close()

	scratch := ctrl.NewScratchTab("")
	before := runBuildAndWait(t, ctrl)
	if len(before.Diagnostics) != 1 || before.Diagnostics[0].DocID != scratch.ID {
		t.Fatalf("expected scratch diagnostic, got %+v", before.Diagnostics)
	}
	if !ctrl.CloseTab(scratch.ID) {
		t.Fatalf("CloseTab(%s) returned false", scratch.ID)
	}

	ctrl.GotoDiagnostic(0)
	after := ctrl.Snapshot()
	if after.Reveal.Seq != before.Reveal.Seq {
		t.Fatalf("Reveal.Seq advanced %d -> %d for closed scratch tab", before.Reveal.Seq, after.Reveal.Seq)
	}
}

func TestBuildReportsUnreferencedLabel(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", ".globl _start\n_start:\n  ret\ndead:\n  ret\n")
	mainPath := filepath.Join(root, "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{Assembler: toolchain.KindGAS, SourcePath: mainPath, BinarySize: 42}, nil
	}

	snap := runBuildAndWait(t, ctrl)
	if len(snap.Diagnostics) == 0 {
		t.Fatal("no diagnostics after building a file with an uncalled label")
	}
	d := snap.Diagnostics[len(snap.Diagnostics)-1]
	if d.Severity != toolchain.SeverityWarning || d.Message != "label 'dead' is never referenced" || d.Line != 4 || d.DocID != "main.s" {
		t.Fatalf("last diagnostic = %+v, want the dead-label warning on line 4", d)
	}
	if want := "main.s:4: warning: label 'dead' is never referenced"; d.Row != want || !slices.Contains(snap.Logs, want) {
		t.Fatalf("Row = %q (logged: %v), want %q", d.Row, slices.Contains(snap.Logs, want), want)
	}
}
