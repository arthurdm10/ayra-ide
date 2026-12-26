package panels

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplaceAllIsSingleUndoStep(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	orig := "mov rax, foo\nadd rbx, foo\nfoo:\n"
	s.editor.SetText(orig)
	ctrl.UpdateTabContent(s.loadedTabID, orig)
	layoutShellFrame(s)

	s.findBar.OpenReplace("foo")
	s.findBar.replaceInput.SetText("bar")
	s.findBar.Refresh(s.editor.Text())
	s.findBar.ReplaceAllMatches(s.editor, func() {
		s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
	})

	want := "mov rax, bar\nadd rbx, bar\nbar:\n"
	require.Equal(t, want, s.editor.Text(), "after ReplaceAll editor")
	require.Equal(t, want, ctrl.Snapshot().ActiveContent, "after ReplaceAll snapshot")

	// Single Ctrl+Z reverts all 3 replacements in one undo step.
	var ops op.Ops
	var r input.Router
	newGtx := func() layout.Context {
		return layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
	}
	ops.Reset()
	gtx := newGtx()
	gtx.Execute(key.FocusCmd{Tag: s.editor})
	s.editor.Layout(gtx, s.th.Shaper)
	r.Frame(&ops)

	r.Queue(key.Event{Name: "Z", Modifiers: key.ModShortcut, State: key.Press})
	ops.Reset()
	gtx = newGtx()
	s.editor.Layout(gtx, s.th.Shaper)
	for {
		if _, ok := s.editor.Update(gtx); !ok {
			break
		}
	}
	require.Equal(t, orig, s.editor.Text(), "after single Ctrl+Z")
}

func TestFindBarNextPrevRegexErrorAndEscape(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov rax, foo\nadd rbx, foo\n"
	s.editor.SetText(src)
	layoutShellFrame(s)

	s.findBar.OpenFind("foo")
	s.findBar.Refresh(src)
	require.Len(t, s.findBar.matches, 2, "matches len")
	s.findBar.NextMatch(s.editor)
	require.Equal(t, 1, s.findBar.activeIdx, "after Next activeIdx")
	s.findBar.PrevMatch(s.editor)
	require.Equal(t, 0, s.findBar.activeIdx, "after Prev activeIdx")

	// Invalid regex sets error without panicking.
	s.findBar.regex = true
	s.findBar.findInput.SetText("[bad")
	s.findBar.Refresh(src)
	require.NotEmpty(t, s.findBar.errMsg, "expected error message for invalid regex")
	layoutShellFrame(s)

	// Close via Escape behavior.
	s.findBar.Close()
	require.False(t, s.findBar.Open(), "expected find bar closed")
}

func TestExplorerOutlineAndWorkspaceSearchUI(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := "section .text\n_start:\n    call helper\n"
	libSrc := "helper:\n    ret\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644))

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ctrl.Snapshot().FileTree != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.NoError(t, ctrl.OpenFile("main.s"))

	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	// Outline renders sections and labels without panicking.
	s.explorer.activeTab = explorerTabOutline
	layoutShellFrame(s)
	require.GreaterOrEqual(t, len(s.explorer.outlineSyms), 2, "expected outline symbols, got %+v", s.explorer.outlineSyms)

	// Workspace search tab renders results across files.
	s.explorer.OpenSearch("helper")
	ctrl.SearchWorkspace("helper", s.findBar.opts())
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !ctrl.Snapshot().SearchBusy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	layoutShellFrame(s)
	require.Len(t, ctrl.Snapshot().SearchResults, 2, "search results")
}

func TestReferencesTabOpensOnShiftF12(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := "call helper\n"
	libSrc := "helper:\n    ret\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644))

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ctrl.Snapshot().FileTree != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.NoError(t, ctrl.OpenFile("main.s"))

	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)
	layoutShellFrame(s)
	off := strings.Index(mainSrc, "helper") + 1
	s.editor.SetCaret(off, off)

	var ops op.Ops
	var r input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 800)),
	}
	s.dispatch(gtx, app.CmdFindReferences, ctrl.Snapshot())
	require.Equal(t, consoleTabRefs, s.activeConsoleTab, "expected consoleTabRefs active")
	layoutShellFrame(s)
	require.Len(t, ctrl.Snapshot().References, 2, "expected 2 references")
}

func TestFindBarEnterSelectsFirstMatchThenSecond(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov rax, foo\nadd rbx, foo\n"
	firstStart := strings.Index(src, "foo")
	secondStart := strings.LastIndex(src, "foo")
	s.editor.SetText(src)
	layoutShellFrame(s)

	s.findBar.OpenFind("foo")
	var ops op.Ops
	var r input.Router
	newGtx := func() layout.Context {
		return layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
	}
	ops.Reset()
	s.findBar.Layout(newGtx(), s.th, s.editor, nil)
	r.Frame(&ops)

	// First Enter selects match 0 instead of skipping it.
	r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	ops.Reset()
	s.findBar.Layout(newGtx(), s.th, s.editor, nil)
	r.Frame(&ops)
	require.Equal(t, 0, s.findBar.activeIdx, "after first Enter activeIdx")
	start, end := s.editor.Selection()
	require.Equal(t, firstStart, start, "after first Enter selection")
	require.Equal(t, firstStart+3, end, "after first Enter selection")

	// Second Enter advances to match 1.
	r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	ops.Reset()
	s.findBar.Layout(newGtx(), s.th, s.editor, nil)
	r.Frame(&ops)
	require.Equal(t, 1, s.findBar.activeIdx, "after second Enter activeIdx")
	start, end = s.editor.Selection()
	require.Equal(t, secondStart, start, "after second Enter selection")
	require.Equal(t, secondStart+3, end, "after second Enter selection")
}

func TestExplorerPromptsSwitchToFilesTab(t *testing.T) {
	t.Parallel()

	e := NewExplorerPanel()
	t.Cleanup(e.Close)

	e.activeTab = explorerTabOutline
	e.OpenFolderPrompt("/tmp")
	require.Equal(t, explorerTabFiles, e.activeTab, "OpenFolderPrompt activeTab = %d, want explorerTabFiles", e.activeTab)

	e.activeTab = explorerTabSearch
	e.OpenNewFilePrompt()
	require.Equal(t, explorerTabFiles, e.activeTab, "OpenNewFilePrompt activeTab = %d, want explorerTabFiles", e.activeTab)

	e.activeTab = explorerTabOutline
	e.OpenRenamePrompt("main.s")
	require.Equal(t, explorerTabFiles, e.activeTab, "OpenRenamePrompt activeTab = %d, want explorerTabFiles", e.activeTab)

	e.activeTab = explorerTabSearch
	e.OpenSaveAsPrompt("scratch-1", "main.s")
	require.Equal(t, explorerTabFiles, e.activeTab, "OpenSaveAsPrompt activeTab = %d, want explorerTabFiles", e.activeTab)
}

func TestExplorerPromptsReturnToTheirTab(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		run  func(e *ExplorerPanel)
		want explorerTab
	}{
		{"canceled", func(e *ExplorerPanel) {
			e.OpenRenamePrompt("main.s")
			e.ClosePrompt()
		}, explorerTabLearn},
		{"over another prompt", func(e *ExplorerPanel) {
			e.OpenNewFilePrompt()
			e.OpenSaveAsPrompt("scratch-1", "main.s")
			e.ClosePrompt()
		}, explorerTabLearn},
		{"closed twice", func(e *ExplorerPanel) {
			e.OpenBinaryPrompt()
			e.ClosePrompt()
			e.activeTab = explorerTabFiles
			e.ClosePrompt()
		}, explorerTabFiles},
		{"user went to another tab", func(e *ExplorerPanel) {
			e.OpenRenameSymbolPrompt("main.s", 0, "x")
			e.activeTab = explorerTabOutline
			e.ClosePrompt()
		}, explorerTabOutline},
		{"folder opened", func(e *ExplorerPanel) {
			e.OpenFolderPrompt("/tmp")
			e.submitPrompt(nil, "/tmp")
		}, explorerTabFiles},
		{"folder prompt canceled", func(e *ExplorerPanel) {
			e.OpenFolderPrompt("/tmp")
			e.ClosePrompt()
		}, explorerTabLearn},
		{"folder picked", func(e *ExplorerPanel) {
			e.OpenFolderPrompt("/tmp")
			e.asyncResult = &explorerPickerResult{path: "/tmp"}
			e.drainAsyncPicker()
		}, explorerTabFiles},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := NewExplorerPanel()
			t.Cleanup(e.Close)
			e.activeTab = explorerTabLearn
			tc.run(e)
			assert.Equal(t, tc.want, e.activeTab)
		})
	}
}

// Clicking Files while a prompt is open is a choice to stay there.
func TestFilesClickOutlivesPrompt(t *testing.T) {
	ts := newTestShell(t, nil)
	e := ts.shell.explorer
	e.activeTab = explorerTabOutline
	e.OpenFolderPrompt("/tmp")
	ts.settle()
	ts.clickLabel("Files", 0)
	e.ClosePrompt()
	require.Equal(t, explorerTabFiles, e.activeTab, "activeTab = %d, want explorerTabFiles", e.activeTab)
}

func TestOutlineRefreshesWhenAssemblerChanges(t *testing.T) {
	t.Parallel()
	ctrl := app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{
		stubToolchainBackend{kind: toolchain.KindGAS},
		stubToolchainBackend{kind: toolchain.KindNASM},
	}, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "msg: .byte 'a # note\n")
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)
	s.explorer.activeTab = explorerTabOutline
	for _, tt := range []struct {
		kind    toolchain.Kind
		comment string
	}{{toolchain.KindGAS, "note"}, {toolchain.KindNASM, ""}, {toolchain.KindGAS, "note"}} {
		ctrl.SetAssembler(tt.kind)
		layoutShellFrame(s)
		got := s.explorer.outlineSyms
		if assert.Len(t, got, 1, "%s", tt.kind) {
			assert.Equal(t, tt.comment, got[0].Comment, "%s", tt.kind)
		}
	}
}

// TestSyntaxFollowsAssembler: what is computed from the editor text and kept
// must be computed again when another assembler is selected.
func TestSyntaxFollowsAssembler(t *testing.T) {
	t.Parallel()
	ctrl := app.NewController(config.DefaultConfig(), "", "", []toolchain.Backend{
		stubToolchainBackend{kind: toolchain.KindGAS},
		stubToolchainBackend{kind: toolchain.KindNASM},
	}, nil, nil)
	t.Cleanup(ctrl.Close)
	// The directive keeps the operand syntax the same for both.
	const src = ".intel_syntax noprefix\nmov eax, 60; mov edi, eax; syscall\n"
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, src)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)
	layoutShellFrame(s)
	caret := strings.Index(src, "eax") + 1
	s.editor.SetCaret(caret, caret)
	for _, tt := range []struct {
		kind                     toolchain.Kind
		tokens, hints, registers int
	}{{toolchain.KindGAS, 9, 1, 2}, {toolchain.KindNASM, 6, 0, 1}, {toolchain.KindGAS, 9, 1, 2}} {
		ctrl.SetAssembler(tt.kind)
		layoutShellFrame(s)
		require.Equal(t, lang.SyntaxIntel, s.syntaxFlavor, "%s: flavor = %s, want Intel", tt.kind, s.syntaxFlavor)
		assert.Len(t, s.syntaxTokens, tt.tokens, "%s: highlighted tokens", tt.kind)
		got := len(s.syscallHints)
		assert.Equal(t, tt.hints, got, "%s: %d syscall hints, want %d", tt.kind, got, tt.hints)
		assert.Equal(t, tt.registers, s.regHighlightCount, "%s: %d highlighted registers, want %d", tt.kind, s.regHighlightCount, tt.registers)
	}
}
