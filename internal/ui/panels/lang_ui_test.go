package panels

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func layoutShellFrame(s *Shell) {
	var ops op.Ops
	var r input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 800)),
	}
	s.Layout(gtx)
}

func TestCompletionTriggersAndInsertsIntelAndATT(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	// Intel completion: "mov r" -> "rax" (no '%')
	s.editor.SetText("mov r")
	s.syntaxFlavor = lang.SyntaxIntel
	s.editor.SetCaret(5, 5)
	comp := &asmCompletor{shell: s, policy: &asmTriggerPolicy{shell: s}}
	cands := comp.Suggest(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Runes: 5},
	})
	found := false
	for _, c := range cands {
		if c.Label == "rax" && c.TextEdit.NewText == "rax" && c.TextEdit.EditRange.Start.Runes == 4 {
			found = true
			break
		}
	}
	assert.True(t, found, "Intel completion missing clean rax edit; got %d candidates", len(cands))

	// AT&T completion: "movq %r" -> "%rax" replacing "%r" (no doubled "%%rax")
	s.editor.SetText("movq %r")
	s.syntaxFlavor = lang.SyntaxATT
	s.editor.SetCaret(7, 7)
	cands = comp.Suggest(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Runes: 7},
	})
	foundATT := false
	for _, c := range cands {
		if c.Label == "%rax" && c.TextEdit.NewText == "%rax" && c.TextEdit.EditRange.Start.Runes == 5 {
			foundATT = true
			break
		}
	}
	assert.True(t, foundATT, "AT&T completion missing clean %%rax edit; got %d candidates", len(cands))

	// Render popup without panicking.
	popup := newAsmCompletionPopup(s, s.completion)
	var ops op.Ops
	var r input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(800, 600)},
	}
	popup.Layout(gtx, cands[:min(len(cands), 5)])
	popup.reset()
}

func TestClickedRegisterHighlightsFamily(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov rax, 1\nadd eax, 2\nmov rbx, 3\n"
	s.editor.SetText(src)
	layoutShellFrame(s)
	eaxOff := strings.Index(src, "eax") + 1
	s.editor.SetCaret(eaxOff, eaxOff)
	s.updateCaretIntelligence()
	require.Equal(t, "rax", s.regHighlightFamily, "got family")
	require.Equal(t, 2, s.regHighlightCount, "got family")

	s.editor.SetCaret(1, 1) // on "mov"
	s.updateCaretIntelligence()
	require.Equal(t, 0, s.regHighlightCount, "expected 0 highlights on mnemonic")
}

func TestHoverCardWithLivePausedRegister(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov eax, 60\nmov rdi, 0\nsyscall\n"
	s.editor.SetText(src)
	s.syntaxFlavor = lang.SyntaxIntel

	snap := ctrl.Snapshot()
	snap.DebugState = app.DebugStopped
	snap.Debug.Registers = []debug.RegisterEntry{
		{Name: "rax", Value: 0x2a, PrevValue: 0, Changed: true},
	}

	s.handleHoverEvent(gvcode.HoverEvent{
		Pos:      gvcode.Position{Runes: 5},
		PixelOff: image.Pt(40, 10),
	}, snap)
	require.True(t, s.hoverActive, "unexpected hover state: active=%v doc=%+v", s.hoverActive, s.hoverDoc)
	require.Contains(t, s.hoverDoc.Title, "EAX", "unexpected hover state: active=%v doc=%+v", s.hoverActive, s.hoverDoc)
	require.Contains(t, s.hoverDoc.LiveValue, "0x0000002a", "unexpected hover state: active=%v doc=%+v", s.hoverActive, s.hoverDoc)
	require.Contains(t, s.hoverDoc.SyscallHint, "exit(rdi)", "expected syscall hint exit(rdi) in hover")
	layoutShellFrame(s)
}

func TestSignatureHelpOverlayUpdatesActiveParam(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov rax, "
	s.editor.SetText(src)
	s.syntaxFlavor = lang.SyntaxIntel
	layoutShellFrame(s)
	s.editor.SetCaret(len(src), len(src))
	s.updateCaretIntelligence()
	require.True(t, s.sigHelpActive, "sigHelp active=%v %+v, want MOV param 1", s.sigHelpActive, s.sigHelp)
	require.Equal(t, "MOV", s.sigHelp.Mnemonic, "sigHelp active=%v %+v, want MOV param 1", s.sigHelpActive, s.sigHelp)
	require.Equal(t, 1, s.sigHelp.ActiveParam, "sigHelp active=%v %+v, want MOV param 1", s.sigHelpActive, s.sigHelp)
	layoutShellFrame(s)
}

func TestStaticSyscallPillInEditorInfoBar(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov eax, 60\nmov rdi, 0\nsyscall\n"
	s.editor.SetText(src)
	s.syntaxFlavor = lang.SyntaxIntel

	s.editor.SetCaret(1, 1)
	s.updateCaretIntelligence()
	require.Equal(t, "syscall 60 → exit(rdi)", s.activeSyscallLabel, "load line pill")

	scOff := strings.Index(src, "syscall") + 1
	s.editor.SetCaret(scOff, scOff)
	s.updateCaretIntelligence()
	require.Equal(t, "syscall 60 → exit(rdi)", s.activeSyscallLabel, "syscall line pill")
}

func TestF12GotoDefinitionAcrossInclude(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := ".include \"lib.s\"\ncall helper\n"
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
	helperOff := strings.Index(mainSrc, "helper") + 1
	s.editor.SetCaret(helperOff, helperOff)

	var ops op.Ops
	var r input.Router
	r.Queue(key.Event{Name: key.NameF12, State: key.Press})
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 800)),
	}
	s.dispatch(gtx, app.CmdGotoDefinition, ctrl.Snapshot())
	got := ctrl.Snapshot().ActiveTabID
	require.Equal(t, "lib.s", got, "after F12 active tab = %q, want lib.s", got)
}

func TestCompletionOnConfirmMultiLineIntelAndATT(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	// Intel: replace on line 2, never at buffer offset 0.
	intelSrc := "section .text\nmov r"
	s.editor.SetText(intelSrc)
	s.syntaxFlavor = lang.SyntaxIntel
	s.editor.SetCaret(len(intelSrc), len(intelSrc))
	layoutShellFrame(s)
	s.completion.OnText(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Line: 1, Column: 5, Runes: len(intelSrc)},
	})
	comp := &asmCompletor{shell: s, policy: &asmTriggerPolicy{shell: s}}
	cands := comp.Suggest(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Line: 1, Column: 5, Runes: len(intelSrc)},
	})
	raxIdx := -1
	for i, c := range cands {
		if c.Label == "rax" {
			raxIdx = i
			break
		}
	}
	require.GreaterOrEqual(t, raxIdx, 0, "Intel candidates missing rax (%d total)", len(cands))
	s.completion.OnConfirm(raxIdx)
	got, want := s.editor.Text(), "section .text\nmov rax"
	require.Equal(t, want, got, "Intel OnConfirm text")
	s.completion.Cancel()

	// AT&T: replace "%r" on line 2 without doubling '%' or jumping to offset 0.
	attSrc := ".text\nmovq %r"
	s.editor.SetText(attSrc)
	s.syntaxFlavor = lang.SyntaxATT
	s.editor.SetCaret(len(attSrc), len(attSrc))
	layoutShellFrame(s)
	s.completion.OnText(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Line: 1, Column: 7, Runes: len(attSrc)},
	})
	cands = comp.Suggest(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Line: 1, Column: 7, Runes: len(attSrc)},
	})
	attIdx := -1
	for i, c := range cands {
		if c.Label == "%rax" {
			attIdx = i
			break
		}
	}
	require.GreaterOrEqual(t, attIdx, 0, "AT&T candidates missing %%rax (%d total)", len(cands))
	s.completion.OnConfirm(attIdx)
	got, want = s.editor.Text(), ".text\nmovq %rax"
	require.Equal(t, want, got, "AT&T OnConfirm text")
	s.completion.Cancel()
}

func TestCompletionCanStartIgnoresStringsAndClosedIncludes(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	policy := &asmTriggerPolicy{shell: s}
	cases := []struct {
		name  string
		src   string
		input string
		want  bool
	}{
		{"inside db string", `db "hello`, "o", false},
		{"opening db quote", `db "`, `"`, false},
		{"after closed include", `%include "lib.inc" `, "x", false},
		{"opening include quote", `%include "`, `"`, true},
		{"inside include quote", `%include "lib`, "b", true},
		{"normal operand", `mov r`, "r", true},
		{"after GAS character", `movb $'a, b`, "b", true},
		{"after GAS separator", "nop; m", "m", true},
		{"inside a block comment", "/* it's\nm", "m", false},
		{"after a block comment", "/* say \"hi */ m", "m", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s.editor.SetText(tc.src)
			got := policy.CanStart(gvcode.Trigger{}, gvcode.CompletionContext{
				Input:    tc.input,
				Position: gvcode.Position{Runes: len([]rune(tc.src))},
			})
			assert.Equal(t, tc.want, got, "CanStart(%q, %q)", tc.src, tc.input)
		})
	}
}

func TestEscapeDismissesSignatureHelpAcrossFrames(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov rax, "
	s.editor.SetText(src)
	s.syntaxFlavor = lang.SyntaxIntel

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
	s.Layout(newGtx())
	r.Frame(&ops)
	s.editor.SetCaret(len(src), len(src))
	ops.Reset()
	s.Layout(newGtx())
	r.Frame(&ops)
	if !s.sigHelpActive {
		sel0, sel1 := s.editor.Selection()
		require.FailNow(t, fmt.Sprintf("expected signature help active before Escape (flavor=%v sel=%d..%d text=%q)", s.syntaxFlavor, sel0, sel1, s.editor.Text()))
	}

	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	ops.Reset()
	s.Layout(newGtx())
	r.Frame(&ops)
	require.False(t, s.sigHelpActive, "after Escape: active=%v dismissed=%v, want (false, true)", s.sigHelpActive, s.sigHelpDismissed)
	require.True(t, s.sigHelpDismissed, "after Escape: active=%v dismissed=%v, want (false, true)", s.sigHelpActive, s.sigHelpDismissed)

	// Must remain dismissed across subsequent frames while caret/text are unchanged.
	ops.Reset()
	s.Layout(newGtx())
	require.False(t, s.sigHelpActive, "signature help reappeared after Escape without caret/text change")

	// Editing text clears dismissal and allows signature help again.
	nextSrc := "add rax, "
	s.editor.SetText(nextSrc)
	s.editor.SetCaret(len(nextSrc), len(nextSrc))
	s.updateCaretIntelligence()
	require.True(t, s.sigHelpActive, "after edit: active=%v dismissed=%v, want (true, false)", s.sigHelpActive, s.sigHelpDismissed)
	require.False(t, s.sigHelpDismissed, "after edit: active=%v dismissed=%v, want (true, false)", s.sigHelpActive, s.sigHelpDismissed)
}

func TestCompletionRanksGPRsBeforeR8AndFlushesOnConfirm(t *testing.T) {
	t.Parallel()

	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)

	src := "mov r"
	s.editor.SetText(src)
	s.syntaxFlavor = lang.SyntaxIntel
	s.editor.SetCaret(len(src), len(src))
	layoutShellFrame(s)

	comp := &asmCompletor{shell: s, policy: &asmTriggerPolicy{shell: s}}
	cands := comp.Suggest(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Line: 0, Column: 5, Runes: len(src)},
	})
	raxIdx, r8Idx := -1, -1
	for i, c := range cands {
		if c.Label == "rax" && raxIdx < 0 {
			raxIdx = i
		}
		if c.Label == "r8" && r8Idx < 0 {
			r8Idx = i
		}
	}
	require.GreaterOrEqual(t, raxIdx, 0, "expected rax before r8; got raxIdx")
	require.GreaterOrEqual(t, r8Idx, 0, "expected rax before r8; got raxIdx")
	require.Less(t, raxIdx, r8Idx, "expected rax before r8; got raxIdx")

	// Confirm via asmCompletionPopup.onConfirm and verify tab content is flushed.
	s.completion.OnText(gvcode.CompletionContext{
		Input:    "r",
		Position: gvcode.Position{Line: 0, Column: 5, Runes: len(src)},
	})
	popup := newAsmCompletionPopup(s, s.completion)
	popup.active = true
	popup.onConfirm(raxIdx)
	require.Equal(t, "mov rax", ctrl.Snapshot().ActiveContent, "after onConfirm ActiveContent")
}

func TestRenameSymbolPromptAppliesRename(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := ".include \"lib.s\"\n_start:\n    call helper\n    ret\n"
	libSrc := "helper:\n    ret\n"
	for name, src := range map[string]string{"main.s": mainSrc, "lib.s": libSrc} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644))
	}
	ctrl := app.NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(dir)
	waitUntilTrue(t, "tree scanned", func() bool { return ctrl.Snapshot().FileTree != nil })
	require.NoError(t, ctrl.OpenFile("main.s"))

	s := NewShell(ctrl, nil)
	t.Cleanup(s.Close)
	layoutShellFrame(s)
	before, _, _ := strings.Cut(mainSrc, "helper")
	off := len([]rune(before)) + 2
	s.editor.SetCaret(off, off)

	var ops op.Ops
	var r input.Router
	gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 800))}
	s.dispatch(gtx, app.CmdRenameSymbol, ctrl.Snapshot())
	require.True(t, s.explorerPromptOpen(), "explorer mode = %v, want the rename-symbol prompt", s.explorer.mode)
	require.Equal(t, explorerModeRenameSymbol, s.explorer.mode, "want the rename-symbol prompt")
	got := s.explorer.input.Text()
	require.Equal(t, "helper", got, "prompt prefilled with %q, want helper", got)

	// An invalid name keeps the prompt open and changes nothing.
	s.explorer.input.SetText("rax")
	s.explorer.submitRenameSymbol(ctrl, "rax")
	require.NotEmpty(t, s.explorer.inlineErr, "invalid name")
	require.Equal(t, explorerModeRenameSymbol, s.explorer.mode, "invalid name")

	s.explorer.submitRenameSymbol(ctrl, "worker")
	require.Equal(t, explorerModeNone, s.explorer.mode, "after a valid rename")
	require.Empty(t, s.explorer.inlineErr, "after a valid rename")
	snap := ctrl.Snapshot()
	require.Contains(t, snap.ActiveContent, "call worker", "active content = %q, want call worker", snap.ActiveContent)
	dirty := 0
	for _, tab := range snap.Tabs {
		if tab.Dirty {
			dirty++
		}
	}
	require.Equal(t, 2, dirty, "%d dirty tabs, want 2 (main.s and lib.s)", dirty)
}

// editorMarks lists the decorations in the editor. gvcode adds some of its own
// and has no way to list them, hence the reflection.
func editorMarks(s *Shell) []decoration.Decoration {
	tree := reflect.ValueOf(s.editor.TextView()).Elem().FieldByName("decorations")
	return (*decoration.DecorationTree)(tree.UnsafePointer()).QueryRange(0, s.editor.Len())
}

// A document must not be painted with the marks of the one before it. That
// frame paints right after refreshState and may be the last for a while.
func TestLoadingDocumentDropsOldMarks(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	ts.moveCaretInto("rax, rax")
	require.NotEmpty(t, editorMarks(s), "no marks with the caret on rax")
	require.NotEqual(t, 0, s.regHighlightCount, "no marks with the caret on rax")

	ts.ctrl.NewScratchTab("")
	s.holdTab = false // as once a frame has applied the queued input
	snap, _ := s.refreshState()
	require.Equal(t, snap.ActiveTabID, s.loadedTabID, "loaded tab")
	require.Empty(t, editorMarks(s), "the new tab still has marks")
	require.Equal(t, 0, s.regHighlightCount, "the new tab still has highlights")
}

// moveCaretInto puts the caret after the first rune of the first at and lets a
// key press take it there, as gvcode marks words only when the user moves.
func (ts *testShell) moveCaretInto(at string) {
	ts.t.Helper()
	before, _, ok := strings.Cut(ts.shell.editor.Text(), at)
	require.True(ts.t, ok, "the program has no %q", at)
	caret := utf8.RuneCountInString(before)
	ts.shell.editor.SetCaret(caret, caret)
	ts.focus(ts.shell.editor)
	ts.press(key.NameRightArrow, 0)
}

// gvcode paints a decoration's background over the text, so a fill would hide
// the very words it points at.
func TestOccurrencesAreOutlined(t *testing.T) {
	ts := newTestShell(t, nil)
	s := ts.shell
	check := func(what string, want int) {
		t.Helper()
		marks := editorMarks(s)
		for _, d := range marks {
			assert.Nil(t, d.Background, "%s: %v fills %d-%d over the text", what, d.Source, d.Start, d.End)
			assert.NotNil(t, d.Border, "%s: %v does not outline %d-%d", what, d.Source, d.Start, d.End)
		}
		assert.Len(t, marks, want, "%s: %d marks, want %d", what, len(marks), want)
	}
	text := s.editor.Text()

	ts.moveCaretInto("rax, rax")
	check("register", s.regHighlightCount)
	ts.moveCaretInto("sum_loop")
	check("label", strings.Count(text, "sum_loop"))

	// Selecting text outlines the other places it occurs.
	ts.moveCaretInto("syscall")
	ts.press(key.NameRightArrow, key.ModShift)
	ts.press(key.NameRightArrow, key.ModShift)
	check("selection", strings.Count(text, s.editor.SelectedText())-1)

	for _, d := range (&FindBar{open: true, matches: make([]lang.TextMatch, 2)}).Decorations(s.th.Palette) {
		assert.Nil(t, d.Background, "find match")
		assert.NotNil(t, d.Border, "find match")
	}
}

// TestFormatAndRenameAreOneUndoStep drives the shortcuts: undo takes back only
// the format or rename, keeps the caret where it was, selects nothing, and
// leaves the edits made before it to undo.
func TestFormatAndRenameAreOneUndoStep(t *testing.T) {
	t.Parallel()
	const src = "_start:\nmov $1,%eax\n  call  helper # é 'a,b'\nhelper:\n\n\n"
	for _, tt := range []struct {
		name        string
		apply       func(*testShell)
		at, atAfter string // what follows the caret, before and after
		wants       string // in the text afterwards
	}{
		{"format", func(ts *testShell) { ts.press("F", key.ModShift|key.ModAlt) }, "lper #", "lper  ", "mov     $1, %eax"},
		{"rename", func(ts *testShell) {
			ts.press(key.NameF2, 0)
			ts.frame()
			ts.press(key.NameEscape, 0) // dismisses the operand hint of the call
			ts.press(key.NameEscape, 0)
			ts.frame()
			ts.frame()
			if assert.False(ts.t, ts.shell.explorerPromptOpen(), "Escape must close the prompt and give the focus back to the editor") {
				assert.True(ts.t, ts.focused(ts.shell.editor), "Escape must close the prompt and give the focus back to the editor")
			}
			ts.press(key.NameF2, 0)
			ts.shell.explorer.input.SetText("worker")
			ts.press(key.NameReturn, 0)
		}, "lper #", "rker #", "call  worker #"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestShell(t, nil)
			s := ts.shell
			content := func() string {
				got := ts.ctrl.Snapshot().ActiveContent
				text := s.editor.Text()
				require.Equal(t, got, text, "editor has %q, the tab %q", text, got)
				return got
			}
			caretAt := func(when, want string) {
				t.Helper()
				start, end := s.editor.Selection()
				rest := string([]rune(content())[start:])
				assert.Equal(t, end, start, "%s: selection %d-%d, before %.12q; want no selection, before %q", when, start, end, rest, want)
				assert.True(t, strings.HasPrefix(rest, want), "%s: selection %d-%d, before %.12q; want no selection, before %q", when, start, end, rest, want)
			}
			s.editor.SetText(src)
			s.editor.SetCaret(0, 0)
			s.editor.Insert("# typed\n") // an earlier edit
			s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
			before := content()
			head, _, _ := strings.Cut(before, tt.at)
			caret := len([]rune(head))
			ts.focus(s.editor)
			s.editor.SetCaret(caret, caret)

			tt.apply(ts)
			ts.frame()
			ts.frame()
			after := content()
			require.Contains(t, after, tt.wants, "content = %q, want %q in it", after, tt.wants)
			caretAt("after", tt.atAfter)
			assert.True(t, ts.focused(s.editor), "the editor lost the focus, so an undo would not reach it")

			ts.press("Z", key.ModShortcut)
			require.Equal(t, before, content(), "after one undo")
			caretAt("after undo", tt.at)
			ts.press("Z", key.ModShortcut|key.ModShift)
			require.Equal(t, after, content(), "after redo")
			n := s.editor.SelectionLen()
			assert.Equal(t, 0, n, "redo selects %d characters, want none", n)
			ts.press("Z", key.ModShortcut)
			ts.press("Z", key.ModShortcut)
			require.Equal(t, src, content(), "after undoing the earlier edit")
		})
	}
}

// TestRewriteThatOnlyAddsOrRemoves: the editor treats a lone insertion or
// deletion unlike a replacement, so a format or rename that is one must still
// be an undo step of its own that leaves the caret alone and selects nothing.
func TestRewriteThatOnlyAddsOrRemoves(t *testing.T) {
	t.Parallel()
	const formatted = "_start:\nmov     $1, %eax\nret\nhelper:\n"
	setup := func(t *testing.T, src string) (*testShell, func() string) {
		ts := newTestShell(t, nil)
		s := ts.shell
		s.editor.SetText(src)
		s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
		ts.focus(s.editor)
		return ts, func() string { return ts.ctrl.Snapshot().ActiveContent }
	}
	format := func(ts *testShell) {
		ts.press("F", key.ModShift|key.ModAlt)
		ts.frame()
		ts.frame()
	}

	t.Run("format removes spaces", func(t *testing.T) {
		t.Parallel()
		before := strings.Replace(formatted, "%eax", "  %eax", 1)
		ts, content := setup(t, before)
		format(ts)
		require.Equal(t, formatted, content())
		ts.press("Z", key.ModShortcut)
		ts.press("Z", key.ModShortcut|key.ModShift)
		got, n := content(), ts.shell.editor.SelectionLen()
		require.Equal(t, formatted, got, "after undo and redo")
		require.Equal(t, 0, n, "after undo and redo")
	})

	t.Run("format adds a space", func(t *testing.T) {
		t.Parallel()
		before := strings.Replace(formatted, ", %eax", ",%eax", 1)
		ts, content := setup(t, before)
		caret := strings.Index(before, "ret") + 1
		ts.shell.editor.SetCaret(caret, caret)
		format(ts)
		require.Equal(t, formatted, content())
		ts.press("Z", key.ModShortcut)
		start, end := ts.shell.editor.Selection()
		require.Equal(t, before, content(), "after undo")
		require.Equal(t, caret, start, "after undo")
		require.Equal(t, caret, end, "after undo")
	})

	t.Run("rename adds to a name just typed", func(t *testing.T) {
		t.Parallel()
		ts, content := setup(t, ".macro \n.endm\n")
		s := ts.shell
		for i, r := range "foo" {
			at := len(".macro ") + i
			s.editor.SetCaret(at, at)
			s.editor.Insert(string(r))
			s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
			ts.frame()
		}
		typed := content()
		ts.press(key.NameF2, 0)
		ts.frame()
		s.explorer.input.SetText("foo2")
		ts.press(key.NameReturn, 0)
		ts.frame()
		ts.frame()
		got, want := content(), ".macro foo2\n.endm\n"
		require.Equal(t, want, got, "renamed")
		ts.focus(s.editor)
		ts.press("Z", key.ModShortcut)
		require.Equal(t, typed, content(), "after one undo")
	})
}

// TestRedoOfDeletionSelectsNothing: the editor used to select the text that
// took the place of what a redo deleted again, so the next key replaced it.
// The gvcode that go.mod names puts the caret there.
func TestRedoOfDeletionSelectsNothing(t *testing.T) {
	t.Parallel()
	ts := newTestShell(t, nil)
	s := ts.shell
	s.editor.SetText("abcdefgh\n")
	s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
	ts.focus(s.editor)
	s.editor.SetCaret(1, 3)
	ts.press(key.NameDeleteBackward, 0)
	ts.press("Z", key.ModShortcut)
	got := s.editor.SelectedText()
	require.Equal(t, "bc", got, "after undo %q is selected, want the deleted text", got)
	ts.press("Z", key.ModShortcut|key.ModShift)
	start, end := s.editor.Selection()
	got, want := ts.ctrl.Snapshot().ActiveContent, "adefgh\n"
	require.Equal(t, want, got, "after redo")
	require.Equal(t, 1, start, "after redo")
	require.Equal(t, 1, end, "after redo")
}

// TestRenameButtonGivesFocusBackToEditor: a click that goes down and up within
// one frame must not leave the focus on the panel that held the prompt.
func TestRenameButtonGivesFocusBackToEditor(t *testing.T) {
	t.Parallel()
	for _, held := range []int{0, 1} {
		ts := newTestShell(t, nil)
		s := ts.shell
		const src = "_start:\n\tcall helper\nhelper:\n\tret\n"
		s.editor.SetText(src)
		s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
		ts.focus(s.editor)
		caret := strings.Index(src, "helper") + 2
		s.editor.SetCaret(caret, caret)
		ts.press(key.NameF2, 0)
		ts.frame()
		require.True(t, s.explorerPromptOpen(), "F2 opened no prompt")
		s.explorer.input.SetText("worker")
		ts.frame()
		ts.heldFrames = held
		ts.clickLabel("Rename", 0)
		ts.frame()
		ts.frame()
		got := ts.ctrl.Snapshot().ActiveContent
		require.Contains(t, got, "call worker", "held %d frames: content = %q, want the symbol renamed", held, got)
		assert.True(t, ts.focused(s.editor), "held %d frames: the editor has no focus after the click", held)
	}
}

func TestEditorIndent(t *testing.T) {
	t.Parallel()
	cfg := config.EditorConfig{TabWidth: 8, SoftTabs: true}
	for _, tt := range []struct {
		name, text string
		soft       bool
		width      int
	}{
		{"empty", "", true, 8},
		{"no indent follows the configuration", "a:\nb:\n", true, 8},
		{"tabs stay, as wide as configured", "a:\n\tnop\r\n\tret\n", false, 8},
		{"spaces keep their own width", "a:\n  nop\n  ret\n", true, 2},
		{"mostly tabs", "\ta\n\tb\n  c\n", false, 8},
	} {
		soft, width := editorIndent(tt.text, cfg)
		assert.Equal(t, tt.soft, soft, "%s", tt.name)
		assert.Equal(t, tt.width, width, "%s", tt.name)
	}
}

// TestEditorKeepsConfiguredTabWidth: opening a file, formatting it and changing
// the configuration each set the indent, and none may fall back to the editor's
// own guess of hard tabs 4 wide.
func TestEditorKeepsConfiguredTabWidth(t *testing.T) {
	t.Parallel()
	ts := newTestShell(t, func(cfg *config.Config) { cfg.Editor.TabWidth, cfg.Editor.SoftTabs = 8, true })
	indent := func(when string, soft bool, width int) {
		t.Helper()
		view := ts.shell.editor.TextView()
		assert.Equal(t, soft, view.SoftTab, "%s", when)
		assert.Equal(t, width, view.TabWidth, "%s", when)
	}
	file := filepath.Join(t.TempDir(), "main.s")
	require.NoError(t, os.WriteFile(file, []byte("_start:\n\tmov $1,%eax\n\tret\n"), 0o644))
	ts.ctrl.OpenPath(file)
	waitUntilTrue(t, "file open", func() bool { ts.frame(); return ts.ctrl.Snapshot().ActiveTabID == "main.s" })
	ts.frame()
	indent("file indented with tabs", false, 8)

	ts.focus(ts.shell.editor)
	ts.press("F", key.ModShift|key.ModAlt)
	ts.frame()
	ts.frame()
	got, want := ts.shell.editor.Text(), "        mov     $1, %eax"
	require.Contains(t, got, want, "formatted = %q, want %q in it", got, want)
	indent("formatted with spaces", true, 8)

	ts.ctrl.UpdateConfig(func(cfg *config.Config) { cfg.Editor.SoftTabs = false })
	ts.frame()
	indent("still indented with spaces", true, 8)
}

func TestCaretAfterRewrite(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ before, after string }{ // | is the caret
		{"mov  a,|b\n", "    mov     a, |b\n"},
		{"|mov a\n", "    |mov a\n"},
		{"a\n\n|\nb", "a\n\n|\nb"},
		{"a \n\n\n|", "a\n|"},
		{"é: nop|\n", "é:  nop|\n"},
		{"  |  \nb", "|\nb"},
	} {
		oldHead, oldTail, _ := strings.Cut(tt.before, "|")
		head, tail, _ := strings.Cut(tt.after, "|")
		caret, want := len([]rune(oldHead)), len([]rune(head))
		got := caretAfterRewrite([]rune(oldHead+oldTail), []rune(head+tail), caret)
		assert.Equal(t, want, got, "caretAfterRewrite(%q) = %d, want %d in %q", tt.before, got, want, tt.after)
	}
}
