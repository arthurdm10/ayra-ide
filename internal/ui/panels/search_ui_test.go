package panels

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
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
	if got := s.editor.Text(); got != want {
		t.Fatalf("after ReplaceAll editor = %q, want %q", got, want)
	}
	if got := ctrl.Snapshot().ActiveContent; got != want {
		t.Fatalf("after ReplaceAll snapshot = %q, want %q", got, want)
	}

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
	if got := s.editor.Text(); got != orig {
		t.Fatalf("after single Ctrl+Z got %q, want %q", got, orig)
	}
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
	if len(s.findBar.matches) != 2 {
		t.Fatalf("matches len = %d, want 2", len(s.findBar.matches))
	}
	s.findBar.NextMatch(s.editor)
	if s.findBar.activeIdx != 1 {
		t.Fatalf("after Next activeIdx = %d, want 1", s.findBar.activeIdx)
	}
	s.findBar.PrevMatch(s.editor)
	if s.findBar.activeIdx != 0 {
		t.Fatalf("after Prev activeIdx = %d, want 0", s.findBar.activeIdx)
	}

	// Invalid regex sets error without panicking.
	s.findBar.regex = true
	s.findBar.findInput.SetText("[bad")
	s.findBar.Refresh(src)
	if s.findBar.errMsg == "" {
		t.Fatal("expected error message for invalid regex")
	}
	layoutShellFrame(s)

	// Close via Escape behavior.
	s.findBar.Close()
	if s.findBar.Open() {
		t.Fatal("expected find bar closed")
	}
}

func TestExplorerOutlineAndWorkspaceSearchUI(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := "section .text\n_start:\n    call helper\n"
	libSrc := "helper:\n    ret\n"
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644); err != nil {
		t.Fatal(err)
	}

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
	if err := ctrl.OpenFile("main.s"); err != nil {
		t.Fatal(err)
	}

	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	// Outline renders sections and labels without panicking.
	s.explorer.activeTab = explorerTabOutline
	layoutShellFrame(s)
	if len(s.explorer.outlineSyms) < 2 {
		t.Fatalf("expected outline symbols, got %+v", s.explorer.outlineSyms)
	}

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
	if got := len(ctrl.Snapshot().SearchResults); got != 2 {
		t.Fatalf("search results = %d, want 2", got)
	}
}

func TestReferencesTabOpensOnShiftF12(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := "call helper\n"
	libSrc := "helper:\n    ret\n"
	if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib.s"), []byte(libSrc), 0o644); err != nil {
		t.Fatal(err)
	}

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
	if err := ctrl.OpenFile("main.s"); err != nil {
		t.Fatal(err)
	}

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
	if s.activeConsoleTab != consoleTabRefs {
		t.Fatalf("expected consoleTabRefs active, got %d", s.activeConsoleTab)
	}
	layoutShellFrame(s)
	if len(ctrl.Snapshot().References) != 2 {
		t.Fatalf("expected 2 references, got %+v", ctrl.Snapshot().References)
	}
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
	if s.findBar.activeIdx != 0 {
		t.Fatalf("after first Enter activeIdx = %d, want 0", s.findBar.activeIdx)
	}
	if start, end := s.editor.Selection(); start != firstStart || end != firstStart+3 {
		t.Fatalf("after first Enter selection = (%d, %d), want (%d, %d)", start, end, firstStart, firstStart+3)
	}

	// Second Enter advances to match 1.
	r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	ops.Reset()
	s.findBar.Layout(newGtx(), s.th, s.editor, nil)
	r.Frame(&ops)
	if s.findBar.activeIdx != 1 {
		t.Fatalf("after second Enter activeIdx = %d, want 1", s.findBar.activeIdx)
	}
	if start, end := s.editor.Selection(); start != secondStart || end != secondStart+3 {
		t.Fatalf("after second Enter selection = (%d, %d), want (%d, %d)", start, end, secondStart, secondStart+3)
	}
}

func TestExplorerPromptsSwitchToFilesTab(t *testing.T) {
	t.Parallel()

	e := NewExplorerPanel()
	t.Cleanup(e.Close)

	e.activeTab = explorerTabOutline
	e.OpenFolderPrompt("/tmp")
	if e.activeTab != explorerTabFiles {
		t.Fatalf("OpenFolderPrompt activeTab = %d, want explorerTabFiles", e.activeTab)
	}

	e.activeTab = explorerTabSearch
	e.OpenNewFilePrompt()
	if e.activeTab != explorerTabFiles {
		t.Fatalf("OpenNewFilePrompt activeTab = %d, want explorerTabFiles", e.activeTab)
	}

	e.activeTab = explorerTabOutline
	e.OpenRenamePrompt("main.s")
	if e.activeTab != explorerTabFiles {
		t.Fatalf("OpenRenamePrompt activeTab = %d, want explorerTabFiles", e.activeTab)
	}

	e.activeTab = explorerTabSearch
	e.OpenSaveAsPrompt("scratch-1", "main.s")
	if e.activeTab != explorerTabFiles {
		t.Fatalf("OpenSaveAsPrompt activeTab = %d, want explorerTabFiles", e.activeTab)
	}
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
			if e.activeTab != tc.want {
				t.Errorf("activeTab = %d, want %d", e.activeTab, tc.want)
			}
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
	if e.activeTab != explorerTabFiles {
		t.Fatalf("activeTab = %d, want explorerTabFiles", e.activeTab)
	}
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
		if got := s.explorer.outlineSyms; len(got) != 1 || got[0].Comment != tt.comment {
			t.Errorf("%s: outline = %+v, want msg with comment %q", tt.kind, got, tt.comment)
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
		if s.syntaxFlavor != lang.SyntaxIntel {
			t.Fatalf("%s: flavor = %s, want Intel", tt.kind, s.syntaxFlavor)
		}
		if got := len(s.syntaxTokens); got != tt.tokens {
			t.Errorf("%s: %d highlighted tokens %+v, want %d", tt.kind, got, s.syntaxTokens, tt.tokens)
		}
		if got := len(s.syscallHints); got != tt.hints {
			t.Errorf("%s: %d syscall hints, want %d", tt.kind, got, tt.hints)
		}
		if s.regHighlightCount != tt.registers {
			t.Errorf("%s: %d highlighted registers, want %d", tt.kind, s.regHighlightCount, tt.registers)
		}
	}
}
