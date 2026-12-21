package panels

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
)

type failingBuildBackend struct {
	kind toolchain.Kind
	log  func(req toolchain.BuildRequest) string
}

func (b failingBuildBackend) Kind() toolchain.Kind { return b.kind }
func (b failingBuildBackend) Available() bool      { return true }
func (b failingBuildBackend) Build(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	return &toolchain.BuildResult{
		Assembler:  b.kind,
		SourcePath: req.SourcePath,
		BuildLog:   b.log(req),
	}, errors.New("assemble failed")
}

func TestLineColOffsetClamps(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		text string
		line int
		col  int
		want int
	}{
		{"first line col 0", "a\n  mov\nlast", 1, 0, 0},
		{"indented line col 0 skips blanks", "a\n  mov\nlast", 2, 0, 4},
		{"indented line explicit col", "a\n  mov\nlast", 2, 3, 4},
		{"col clamped to end of last line", "a\n  mov\nlast", 3, 99, 12},
		{"line clamped to last line", "a\n  mov\nlast", 99, 0, 8},
		{"line clamped to first line", "a\n  mov\nlast", 0, 0, 0},
		{"multibyte utf8 line 2 col 1", "é\nx", 2, 1, 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := lineColOffset(tc.text, tc.line, tc.col); got != tc.want {
				t.Fatalf("lineColOffset(%q, %d, %d) = %d, want %d", tc.text, tc.line, tc.col, got, tc.want)
			}
		})
	}
}

func setupFailingWorkspace(t *testing.T, src string, logLine func(srcPath string) string) (*app.Controller, *Shell) {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.s")
	if err := os.WriteFile(mainPath, []byte(src), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	backend := failingBuildBackend{
		kind: toolchain.KindGAS,
		log:  func(req toolchain.BuildRequest) string { return logLine(req.SourcePath) },
	}
	ctrl := app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "main.s"
	})
	ctrl.RunBuildAndExec("")
	waitUntilTrue(t, "build finished", func() bool {
		return !ctrl.Snapshot().Busy && len(ctrl.Snapshot().Diagnostics) > 0
	})
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)
	return ctrl, shell
}

func TestShellRevealMovesCaret(t *testing.T) {
	src := "l1\nl2\nl3\n  foo %rax\nl5\n"
	ctrl, shell := setupFailingWorkspace(t, src, func(p string) string {
		return p + ":4: Error: bad instruction\n"
	})

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	ctrl.GotoDiagnostic(0)
	frame()
	if line, _ := shell.editor.CaretPos(); line != 3 {
		t.Fatalf("after reveal CaretPos line = %d, want 3", line)
	}

	// Same Reveal.Seq on the next frame must not overwrite a moved caret.
	shell.editor.SetCaret(0, 0)
	frame()
	if line, _ := shell.editor.CaretPos(); line != 0 {
		t.Fatalf("second frame with same Seq reset caret line to %d, want 0", line)
	}
}

func TestF8DispatchesNextDiagnostic(t *testing.T) {
	src := "l1\nl2\nl3\n  foo %rax\nl5\n"
	ctrl, shell := setupFailingWorkspace(t, src, func(p string) string {
		return p + ":4: Error: bad instruction\n"
	})

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	frame()
	router.Source().Execute(key.FocusCmd{Tag: shell.editor})
	frame()

	seqBefore := ctrl.Snapshot().Reveal.Seq
	router.Queue(key.Event{Name: "F8", State: key.Press})
	frame()
	if got := ctrl.Snapshot().Reveal.Seq; got <= seqBefore {
		t.Fatalf("F8 did not advance Reveal.Seq (%d -> %d)", seqBefore, got)
	}
	if line, _ := shell.editor.CaretPos(); line != 3 {
		t.Fatalf("after F8 CaretPos line = %d, want 3", line)
	}
}

func TestConsoleDiagnosticRowClick(t *testing.T) {
	src := "l1\nl2\nl3\n  foo %rax\nl5\n"
	ctrl, shell := setupFailingWorkspace(t, src, func(p string) string {
		return p + ":4: Error: bad instruction\n"
	})

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	frame()
	if len(shell.diagRows) < 1 {
		t.Fatalf("diagRows len = %d, want >= 1", len(shell.diagRows))
	}
	seqBefore := ctrl.Snapshot().Reveal.Seq
	shell.diagRows[0].Click()
	frame()
	if got := ctrl.Snapshot().Reveal.Seq; got <= seqBefore {
		t.Fatalf("clicking diagRows[0] did not reveal diagnostic (Seq %d -> %d)", seqBefore, got)
	}
	if line, _ := shell.editor.CaretPos(); line != 3 {
		t.Fatalf("after row click CaretPos line = %d, want 3", line)
	}
}

func TestConsoleRepeatedBuildRowsClickableOnce(t *testing.T) {
	ctrl, _ := setupFailingWorkspace(t, "l1\nl2\n", func(p string) string {
		return p + ":2: Error: repeated\n"
	})
	ctrl.RunBuildAndExec("")
	waitUntilTrue(t, "second build finished", func() bool {
		return !ctrl.Snapshot().Busy
	})
	snap := ctrl.Snapshot()
	if len(snap.Diagnostics) != 1 {
		t.Fatalf("Diagnostics len = %d, want 1", len(snap.Diagnostics))
	}
	wantRow := snap.Diagnostics[0].Row

	var occurrences []int
	for i, line := range snap.Logs {
		if line == wantRow {
			occurrences = append(occurrences, i)
		}
	}
	if len(occurrences) != 2 {
		t.Fatalf("expected 2 occurrences of %q in logs, got %d: %v", wantRow, len(occurrences), snap.Logs)
	}

	idxMap := diagRowIndex(snap)
	if len(idxMap) != 1 {
		t.Fatalf("diagRowIndex len = %d, want 1 (%v)", len(idxMap), idxMap)
	}
	if got, ok := idxMap[occurrences[1]]; !ok || got != 0 {
		t.Fatalf("diagRowIndex missing latest occurrence %d -> 0: %v", occurrences[1], idxMap)
	}
	if _, ok := idxMap[occurrences[0]]; ok {
		t.Fatalf("diagRowIndex should not map earlier occurrence %d: %v", occurrences[0], idxMap)
	}
}
