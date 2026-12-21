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
	"asm-ide/internal/debug"
	"asm-ide/internal/lang"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/oligo/gvcode"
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
	if !found {
		t.Errorf("Intel completion missing clean rax edit; got %d candidates", len(cands))
	}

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
	if !foundATT {
		t.Errorf("AT&T completion missing clean %%rax edit; got %d candidates", len(cands))
	}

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
	if s.regHighlightFamily != "rax" || s.regHighlightCount != 2 {
		t.Fatalf("got family=%q count=%d, want (rax, 2)", s.regHighlightFamily, s.regHighlightCount)
	}

	s.editor.SetCaret(1, 1) // on "mov"
	s.updateCaretIntelligence()
	if s.regHighlightCount != 0 {
		t.Fatalf("expected 0 highlights on mnemonic, got %d", s.regHighlightCount)
	}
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
	if !s.hoverActive || !strings.Contains(s.hoverDoc.Title, "EAX") || !strings.Contains(s.hoverDoc.LiveValue, "0x0000002a") {
		t.Fatalf("unexpected hover state: active=%v doc=%+v", s.hoverActive, s.hoverDoc)
	}
	if !strings.Contains(s.hoverDoc.SyscallHint, "exit(rdi)") {
		t.Fatalf("expected syscall hint exit(rdi) in hover, got %q", s.hoverDoc.SyscallHint)
	}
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
	if !s.sigHelpActive || s.sigHelp.Mnemonic != "MOV" || s.sigHelp.ActiveParam != 1 {
		t.Fatalf("sigHelp active=%v %+v, want MOV param 1", s.sigHelpActive, s.sigHelp)
	}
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
	if s.activeSyscallLabel != "syscall 60 → exit(rdi)" {
		t.Fatalf("load line pill = %q, want %q", s.activeSyscallLabel, "syscall 60 → exit(rdi)")
	}

	scOff := strings.Index(src, "syscall") + 1
	s.editor.SetCaret(scOff, scOff)
	s.updateCaretIntelligence()
	if s.activeSyscallLabel != "syscall 60 → exit(rdi)" {
		t.Fatalf("syscall line pill = %q, want %q", s.activeSyscallLabel, "syscall 60 → exit(rdi)")
	}
}

func TestF12GotoDefinitionAcrossInclude(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mainSrc := ".include \"lib.s\"\ncall helper\n"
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
	if got := ctrl.Snapshot().ActiveTabID; got != "lib.s" {
		t.Fatalf("after F12 active tab = %q, want lib.s", got)
	}
}
