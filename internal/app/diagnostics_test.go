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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func runBuildAndWait(t *testing.T, ctrl *Controller) StateSnapshot {
	t.Helper()
	ctrl.RunBuildAndExec("", activeTab(ctrl))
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

	require.Equal(t, before+1, snap.DiagVersion)
	require.Len(t, snap.Diagnostics, 1, "Diagnostics len")
	d := snap.Diagnostics[0]
	require.Equal(t, "main.s", d.DocID, "unexpected diagnostic")
	require.Equal(t, 3, d.Line, "unexpected diagnostic")
	require.Equal(t, toolchain.SeverityError, d.Severity, "unexpected diagnostic")
	wantRow := "main.s:3: error: no such instruction: `foo'"
	require.Equal(t, wantRow, d.Row)
	require.Contains(t, snap.Logs, wantRow, "Logs missing")
	require.Contains(t, snap.Logs, "main.s: Assembler messages:", "Logs missing rewritten header")
	for _, line := range snap.Logs {
		require.NotContains(t, line, staged, "log leaked staged path")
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

	require.Len(t, snap.Diagnostics, 1, "Diagnostics len")
	d := snap.Diagnostics[0]
	require.Equal(t, scratch.ID, d.DocID)
	require.True(t, strings.HasPrefix(d.Row, scratch.Title+":"), "Row = %q, want prefix %q", d.Row, scratch.Title+":")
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

	require.Equal(t, "lib.inc", after.ActiveTabID)
	require.Equal(t, "lib.inc", after.Reveal.DocID)
	require.Equal(t, 2, after.Reveal.Line)
	require.Greater(t, after.Reveal.Seq, before.Reveal.Seq)
}

func TestReportBuildListsBeginnerMistakes(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	src := ".intel_syntax noprefix\n.section .text\n.global _start\n_start:\n    mov rax, 5\n"
	ctrl.UpdateTabContent("main.s", src)
	binPath := filepath.Join(t.TempDir(), "prog")
	require.NoError(t, os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755), "WriteFile")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: filepath.Join(root, "main.s"),
			BinaryPath: binPath,
		}, nil
	}

	snap := runBuildAndWait(t, ctrl)
	require.Equal(t, statusOk, snap.StatusKind, "StatusKind = %q (%q), want ok", snap.StatusKind, snap.StatusText)
	var found bool
	for _, d := range snap.Diagnostics {
		if d.DocID == "main.s" && d.Line == 5 && d.Severity == toolchain.SeverityWarning &&
			strings.Contains(d.Message, "Execution continues past the last instruction") {
			found = true
			break
		}
	}
	require.True(t, found, "diagnostics missing beginner warning on line 5: %+v", snap.Diagnostics)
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
			require.NoError(t, os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755))
			backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
				return &toolchain.BuildResult{Assembler: kind, SourcePath: filepath.Join(root, "main.s"), BinaryPath: binPath}, nil
			}
			snap := runBuildAndWait(t, ctrl)
			got := slices.ContainsFunc(snap.Diagnostics, func(d Diagnostic) bool {
				return d.DocID == "main.s" && d.Line == 8 && d.Col == 14 &&
					d.Severity == toolchain.SeverityWarning && strings.Contains(d.Message, "OFFSET len")
			})
			require.Equal(t, want, got, "warning shown = %v, want %v: %+v", got, want, snap.Diagnostics)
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
	require.Equal(t, toolchain.KindNASM, snap.Assembler, "assembler = %s, want nasm", snap.Assembler)
	for _, d := range snap.Diagnostics {
		assert.NotContains(t, d.Message, "never referenced", "unexpected %q", d.Row)
	}
}

func TestNextDiagnosticWrapsAndSkipsUnmapped(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})

	// No diagnostics: Reveal.Seq unchanged.
	seq0 := ctrl.Snapshot().Reveal.Seq
	ctrl.NextDiagnostic(1)
	got := ctrl.Snapshot().Reveal.Seq
	require.Equal(t, seq0, got, "NextDiagnostic with empty list bumped Seq %d -> %d", seq0, got)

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
	r := ctrl.Snapshot().Reveal
	require.Equal(t, "main.s", r.DocID, "first NextDiagnostic(+1)")
	require.Equal(t, 1, r.Line, "first NextDiagnostic(+1)")
	ctrl.NextDiagnostic(1)
	r = ctrl.Snapshot().Reveal
	require.Equal(t, "lib.inc", r.DocID, "second NextDiagnostic(+1)")
	require.Equal(t, 2, r.Line, "second NextDiagnostic(+1)")
	ctrl.NextDiagnostic(1)
	r = ctrl.Snapshot().Reveal
	require.Equal(t, "main.s", r.DocID, "wrapped NextDiagnostic(+1)")
	require.Equal(t, 1, r.Line, "wrapped NextDiagnostic(+1)")
	ctrl.NextDiagnostic(-1)
	r = ctrl.Snapshot().Reveal
	require.Equal(t, "lib.inc", r.DocID, "wrapped NextDiagnostic(-1)")
	require.Equal(t, 2, r.Line, "wrapped NextDiagnostic(-1)")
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
	require.Len(t, snap.Diagnostics, 1, "Diagnostics len")
	d := snap.Diagnostics[0]
	require.Equal(t, toolchain.SeverityWarning, d.Severity, "unexpected warning diagnostic")
	require.Equal(t, "main.s", d.DocID, "unexpected warning diagnostic")
	require.Equal(t, 2, d.Line, "unexpected warning diagnostic")
	builtIdx := slices.IndexFunc(snap.Logs, func(s string) bool { return strings.HasPrefix(s, "── Built ") })
	rowIdx := slices.Index(snap.Logs, d.Row)
	require.GreaterOrEqual(t, builtIdx, 0, "expected warning row %q after Built line (built=%d row=%d): %v", d.Row, builtIdx, rowIdx, snap.Logs)
	require.Greater(t, rowIdx, builtIdx, "expected warning row %q after Built line (built=%d row=%d): %v", d.Row, builtIdx, rowIdx, snap.Logs)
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
	require.Len(t, runBuildAndWait(t, ctrl).Diagnostics, 1, "expected 1 diagnostic after failing build")

	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{
			Assembler:  toolchain.KindGAS,
			SourcePath: mainPath,
		}, nil
	}
	snap := runBuildAndWait(t, ctrl)
	require.Empty(t, snap.Diagnostics)
	require.Equal(t, v0+2, snap.DiagVersion)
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
	require.Len(t, s1.Diagnostics, 1, "expected 1 diagnostic")

	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "other.s"), []byte("_start:\n  ret\n"), 0o644), "WriteFile")
	ctrl.OpenFolder(other)
	waitUntil(t, 2*time.Second, "other folder opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "other.s"
	})
	s2 := ctrl.Snapshot()
	require.Empty(t, s2.Diagnostics, "Diagnostics after OpenFolder")
	require.Greater(t, s2.DiagVersion, s1.DiagVersion, "DiagVersion did not advance (%d -> %d)", s1.DiagVersion, s2.DiagVersion)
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
	require.Len(t, before.Diagnostics, 1, "expected scratch diagnostic")
	require.Equal(t, scratch.ID, before.Diagnostics[0].DocID, "expected scratch diagnostic")
	require.True(t, ctrl.CloseTab(scratch.ID), "CloseTab(%s) returned false", scratch.ID)

	ctrl.GotoDiagnostic(0)
	after := ctrl.Snapshot()
	require.Equal(t, before.Reveal.Seq, after.Reveal.Seq, "Reveal.Seq advanced %d -> %d for closed scratch tab", before.Reveal.Seq, after.Reveal.Seq)
}

func TestBuildReportsUnreferencedLabel(t *testing.T) {
	ctrl, backend, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", ".globl _start\n_start:\n  ret\ndead:\n  ret\n")
	mainPath := filepath.Join(root, "main.s")
	backend.buildFn = func(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		return &toolchain.BuildResult{Assembler: toolchain.KindGAS, SourcePath: mainPath, BinarySize: 42}, nil
	}

	snap := runBuildAndWait(t, ctrl)
	require.NotEmpty(t, snap.Diagnostics, "no diagnostics after building a file with an uncalled label")
	d := snap.Diagnostics[len(snap.Diagnostics)-1]
	require.Equal(t, toolchain.SeverityWarning, d.Severity, "last diagnostic")
	require.Equal(t, "label 'dead' is never referenced", d.Message, "last diagnostic")
	require.Equal(t, 4, d.Line, "last diagnostic")
	require.Equal(t, "main.s", d.DocID, "last diagnostic")
	want := "main.s:4: warning: label 'dead' is never referenced"
	require.Equal(t, want, d.Row, "Row")
	require.Contains(t, snap.Logs, want, "Row not logged")
}
