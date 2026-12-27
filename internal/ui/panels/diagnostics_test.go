package panels

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			require.Equal(t, tc.want, lineColOffset(tc.text, tc.line, tc.col), "lineColOffset(%q, %d, %d)", tc.text, tc.line, tc.col)
		})
	}
}

func setupFailingWorkspace(t *testing.T, src string, logLine func(srcPath string) string) (*app.Controller, *Shell) {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.s")
	require.NoError(t, os.WriteFile(mainPath, []byte(src), 0o600), "WriteFile")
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
	ctrl.RunBuildAndExec("", ctrl.Snapshot().ActiveTabID)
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
	line, _ := shell.editor.CaretPos()
	require.Equal(t, 3, line, "after reveal CaretPos line")

	// Same Reveal.Seq on the next frame must not overwrite a moved caret.
	shell.editor.SetCaret(0, 0)
	frame()
	line, _ = shell.editor.CaretPos()
	require.Equal(t, 0, line, "second frame with same Seq reset caret line")
}

func TestRevealWithoutLineKeepsCaret(t *testing.T) {
	ctrl, shell := setupFailingWorkspace(t, "l1\nl2\nl3\n", func(p string) string {
		return p + ":1: Error: bad instruction\n"
	})

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}
	frame()
	shell.editor.SetCaret(4, 4)

	ctrl.LessonOpenFile("main.s")
	frame()
	frame()
	caret, _ := shell.editor.Selection()
	assert.Equal(t, 4, caret)
	assert.Equal(t, ctrl.Snapshot().Reveal.Seq, shell.revealSeq, "reveal not applied")
	assert.True(t, router.Source().Focused(shell.editor))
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
	got := ctrl.Snapshot().Reveal.Seq
	require.Greater(t, got, seqBefore, "F8 did not advance Reveal.Seq (%d -> %d)", seqBefore, got)
	line, _ := shell.editor.CaretPos()
	require.Equal(t, 3, line, "after F8 CaretPos line")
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
	require.GreaterOrEqual(t, len(shell.diagRows), 1, "diagRows len = %d, want >= 1", len(shell.diagRows))
	seqBefore := ctrl.Snapshot().Reveal.Seq
	shell.diagRows[0].Click()
	frame()
	got := ctrl.Snapshot().Reveal.Seq
	require.Greater(t, got, seqBefore, "clicking diagRows[0] did not reveal diagnostic (Seq %d -> %d)", seqBefore, got)
	line, _ := shell.editor.CaretPos()
	require.Equal(t, 3, line, "after row click CaretPos line")
}

func TestConsoleRepeatedBuildRowsClickableOnce(t *testing.T) {
	ctrl, _ := setupFailingWorkspace(t, "l1\nl2\n", func(p string) string {
		return p + ":2: Error: repeated\n"
	})
	ctrl.RunBuildAndExec("", ctrl.Snapshot().ActiveTabID)
	waitUntilTrue(t, "second build finished", func() bool {
		return !ctrl.Snapshot().Busy
	})
	snap := ctrl.Snapshot()
	require.Len(t, snap.Diagnostics, 1, "Diagnostics len")
	wantRow := snap.Diagnostics[0].Row

	var occurrences []int
	for i, line := range snap.Logs {
		if line == wantRow {
			occurrences = append(occurrences, i)
		}
	}
	require.Len(t, occurrences, 2, "expected 2 occurrences of %q in logs, got %d: %v", wantRow, len(occurrences), snap.Logs)

	idxMap := diagRowIndex(snap)
	require.Len(t, idxMap, 1, "diagRowIndex len")
	require.Contains(t, idxMap, occurrences[1], "diagRowIndex missing latest occurrence")
	require.Equal(t, 0, idxMap[occurrences[1]], "diagRowIndex latest occurrence %d: %v", occurrences[1], idxMap)
	require.NotContains(t, idxMap, occurrences[0], "diagRowIndex should not map earlier occurrence")
}

func TestDiagnosticDecorations(t *testing.T) {
	t.Parallel()
	p, _ := config.BuiltinPalette("tokyo-night")
	text := "a\n  mov x\n"

	diags := []app.Diagnostic{
		{DocID: "main.s", Line: 2, Col: 0, Severity: toolchain.SeverityError, Message: "e"},
		{DocID: "main.s", Line: 2, Col: 5, Severity: toolchain.SeverityWarning, Message: "w"},
		{DocID: "other.s", Line: 1, Col: 0, Severity: toolchain.SeverityError, Message: "ignored"},
	}

	got := diagnosticDecorations(text, diags, "main.s", p)
	require.Len(t, got, 2, "diagnosticDecorations len")
	require.Equal(t, diagDecorationSource, got[0].Source, "error decoration = %+v, want Source=%q Start=4 End=9", got[0], diagDecorationSource)
	require.Equal(t, 4, got[0].Start, "error decoration = %+v, want Source=%q Start=4 End=9", got[0], diagDecorationSource)
	require.Equal(t, 9, got[0].End, "error decoration = %+v, want Source=%q Start=4 End=9", got[0], diagDecorationSource)
	require.NotNil(t, got[0].Squiggle, "error squiggle = %+v, want %v", got[0].Squiggle, p.Danger)
	require.Equal(t, gvcolor.MakeColor(p.Danger), got[0].Squiggle.Color, "error squiggle = %+v, want %v", got[0].Squiggle, p.Danger)
	require.Equal(t, 6, got[1].Start, "warning decoration range")
	require.Equal(t, 9, got[1].End, "warning decoration range")
	require.NotNil(t, got[1].Squiggle, "warning squiggle = %+v, want %v", got[1].Squiggle, p.Warning)
	require.Equal(t, gvcolor.MakeColor(p.Warning), got[1].Squiggle.Color, "warning squiggle = %+v, want %v", got[1].Squiggle, p.Warning)
}

func TestDiagnosticDecorationsSkipLinesPastEnd(t *testing.T) {
	t.Parallel()
	p, _ := config.BuiltinPalette("tokyo-night")
	text := "first\n"
	diags := []app.Diagnostic{
		{DocID: "main.s", Line: 9, Col: 0, Severity: toolchain.SeverityError, Message: "past end"},
		{DocID: "main.s", Line: 2, Col: 0, Severity: toolchain.SeverityError, Message: "empty line"},
	}
	require.Empty(t, diagnosticDecorations(text, diags, "main.s", p), "diagnosticDecorations")
}

func TestDiagnosticGutterMarks(t *testing.T) {
	t.Parallel()
	th := uitheme.Resolve(config.DefaultConfig(), "", uitheme.NewFontRegistry())
	g := NewDiagnosticGutter(th)
	g.SetDiagnostics([]app.Diagnostic{
		{DocID: "main.s", Line: 3, Severity: toolchain.SeverityWarning, Message: "warn on 3"},
		{DocID: "main.s", Line: 3, Severity: toolchain.SeverityError, Message: "err on 3"},
		{DocID: "main.s", Line: 5, Severity: toolchain.SeverityWarning, Message: "warn on 5"},
		{DocID: "other.s", Line: 1, Severity: toolchain.SeverityError, Message: "other"},
	}, "main.s")

	require.Nil(t, g.HandleHover(0), "HandleHover(0)")
	h := g.HandleHover(2)
	require.NotNil(t, h)
	require.Equal(t, "warn on 3\nerr on 3", h.Text)
	require.Equal(t, toolchain.SeverityError, g.marks[2].severity, "line 3 mark severity")
	h = g.HandleHover(4)
	require.NotNil(t, h)
	require.Equal(t, "warn on 5", h.Text)
}

func TestConflictPromptLabels(t *testing.T) {
	t.Parallel()
	var u unsavedPrompt
	p := app.UnsavedPrompt{
		Tabs:     []string{"main.s"},
		CanSave:  true,
		Conflict: true,
	}
	require.Equal(t, "File changed on disk", u.title(p), "title")
	wantMsg := "main.s changed on disk and has unsaved edits here. Overwrite the file with your edits, or reload it and lose them?"
	require.Equal(t, wantMsg, u.message(p), "message")
	got := u.defaultFocus(p)
	require.Same(t, &u.btnCancel, got, "defaultFocus on conflict = %p, want btnCancel %p", got, &u.btnCancel)
}

func TestUnsavedSaveAsAsksWhere(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("_start:\n  ret\n"), 0o600), "WriteFile")
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "main.s opened", func() bool {
		return ctrl.Snapshot().ActiveTabID == "main.s"
	})
	scratch := ctrl.NewScratchTab("")
	ctrl.UpdateTabContent(scratch.ID, "keep me\n")
	require.False(t, ctrl.CloseTab(scratch.ID), "CloseTab on dirty scratch tab returned true, want held prompt")

	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		shell.Layout(newTestLayoutContext(&ops, &router, 1280, 800))
		router.Frame(&ops)
	}

	// Render prompt once, click Save As…, then let the next enabled frame claim focus.
	frame()
	target := filepath.Join(ctrl.Snapshot().WorkspaceRoot, "kept.s")
	asked := answerDialog(shell.explorer, target, nil)
	shell.unsaved.btnSaveAs.Click()
	frame()
	waitDialog(t, shell.explorer)
	frame()
	frame()

	require.Len(t, asked, 1, "dialogs shown")
	require.Nil(t, ctrl.Snapshot().Unsaved)
	require.Equal(t, "kept.s", ctrl.Snapshot().ActiveTabID)
	require.FileExists(t, target)
	require.True(t, router.Source().Focused(shell.editor), "editor focused once the tab is saved")
}
