package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
)

func tabByID(snap StateSnapshot, id string) (TabSummary, bool) {
	for _, tab := range snap.Tabs {
		if tab.ID == id {
			return tab, true
		}
	}
	return TabSummary{}, false
}

func mainOffset(t *testing.T, ctrl *Controller, sub string) int {
	t.Helper()
	content := ctrl.Snapshot().ActiveContent
	i := strings.Index(content, sub)
	if i < 0 {
		t.Fatalf("%q not in active content %q", sub, content)
	}
	return len([]rune(content[:i]))
}

func TestRenameSymbolOpensAffectedFilesAsDirtyTabs(t *testing.T) {
	ctrl, _, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	before := ctrl.Snapshot()
	if _, open := tabByID(ctrl.Snapshot(), "lib.inc"); open {
		t.Fatal("lib.inc should start closed")
	}

	if err := ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one"); err != nil {
		t.Fatalf("RenameSymbol: %v", err)
	}
	snap := ctrl.Snapshot()
	for _, id := range []string{"main.s", "lib.inc"} {
		tab, open := tabByID(snap, id)
		if !open || !tab.Dirty {
			t.Fatalf("tab %s open=%v dirty=%v, want an open dirty tab", id, open, tab.Dirty)
		}
	}
	if snap.ActiveTabID != "main.s" {
		t.Fatalf("active tab = %q, want main.s", snap.ActiveTabID)
	}
	if !strings.Contains(snap.ActiveContent, "call inc_one") {
		t.Fatalf("main.s content = %q", snap.ActiveContent)
	}
	if snap.TextVersion <= before.TextVersion || snap.DocVersion != before.DocVersion {
		t.Fatalf("TextVersion %d -> %d, DocVersion %d -> %d; want only TextVersion to change so the editor can undo it",
			before.TextVersion, snap.TextVersion, before.DocVersion, snap.DocVersion)
	}
	for _, name := range []string{"main.s", "lib.inc"} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !strings.Contains(string(b), "add_one") {
			t.Fatalf("%s on disk = %q, %v; want the old name untouched", name, b, err)
		}
	}
	want := "[rename] add_one → inc_one: 2 occurrences in 2 files (1 opened); save the modified tabs to write them to disk"
	if !slices.Contains(snap.Logs, want) {
		t.Fatalf("Logs missing %q: %v", want, snap.Logs)
	}
}

func TestRenameSymbolAbortsOnStaleDiskFile(t *testing.T) {
	ctrl, _, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.WorkspaceIndex() // caches the disk files, as the editor's navigation does
	rewriteFuture(t, filepath.Join(root, "lib.inc"), "add_one:\n    nop\n    ret\n")
	mainBefore := ctrl.Snapshot().ActiveContent

	err := ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one")
	if err == nil || !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("err = %v, want one saying the file changed on disk", err)
	}
	snap := ctrl.Snapshot()
	if main, _ := tabByID(snap, "main.s"); main.Dirty || snap.ActiveContent != mainBefore {
		t.Fatalf("main.s changed: dirty=%v content=%q", main.Dirty, snap.ActiveContent)
	}
	if _, open := tabByID(snap, "lib.inc"); open {
		t.Fatal("lib.inc was left open after the abort")
	}
	if snap.ActiveTabID != "main.s" {
		t.Fatalf("active tab = %q, want main.s", snap.ActiveTabID)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "lib.inc")); string(b) != "add_one:\n    nop\n    ret\n" {
		t.Fatalf("lib.inc on disk was written: %q", b)
	}

	// The message says to retry, so a plain retry must work.
	if err := ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one"); err != nil {
		t.Fatalf("retry after the abort: %v", err)
	}
	if lib, open := tabByID(ctrl.Snapshot(), "lib.inc"); !open || !lib.Dirty {
		t.Fatalf("retry did not open lib.inc as an unsaved tab: open=%v dirty=%v", open, lib.Dirty)
	}
}

func TestRenameSymbolCollisionChangesNothing(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	before := ctrl.Snapshot()
	err := ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "_start")
	if err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Fatalf("err = %v, want a collision error", err)
	}
	snap := ctrl.Snapshot()
	if tab, _ := tabByID(snap, "main.s"); tab.Dirty || snap.ActiveContent != before.ActiveContent || len(snap.Tabs) != len(before.Tabs) {
		t.Fatalf("a refused rename changed state: tabs %d -> %d dirty=%v", len(before.Tabs), len(snap.Tabs), tab.Dirty)
	}
}

func TestSymbolAt(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", "_start: # entry point\n    call add_one\n    mov rax, 1\n")
	content := ctrl.Snapshot().ActiveContent
	off := func(s string) int {
		before, _, _ := strings.Cut(content, s)
		return len([]rune(before))
	}

	if got, ok := ctrl.SymbolAt("main.s", off("add_one")+2); !ok || got != "add_one" {
		t.Fatalf("SymbolAt(label) = %q, %v", got, ok)
	}
	if _, ok := ctrl.SymbolAt("main.s", off("entry")); ok {
		t.Fatal("SymbolAt inside a comment returned a symbol")
	}
	if _, ok := ctrl.SymbolAt("main.s", off("rax")); ok {
		t.Fatal("SymbolAt on a register returned a symbol")
	}
}

func TestFormatDocumentReplacesContent(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", "_start:\nmov rax,1 # one\n")
	if main, _ := tabByID(ctrl.Snapshot(), "main.s"); !main.Dirty {
		t.Fatal("setup: main.s should be dirty after the edit")
	}
	before := ctrl.Snapshot()

	if !ctrl.FormatDocument("main.s") {
		t.Fatal("FormatDocument = false on unformatted text, want true")
	}
	snap := ctrl.Snapshot()
	want := "_start:\nmov     rax, 1" + strings.Repeat(" ", 26) + "# one\n"
	if snap.ActiveContent != want {
		t.Fatalf("content = %q, want %q", snap.ActiveContent, want)
	}
	if snap.TextVersion != before.TextVersion+1 || snap.DocVersion != before.DocVersion {
		t.Fatalf("TextVersion %d -> %d, DocVersion %d -> %d; want only TextVersion to change so the editor can undo it",
			before.TextVersion, snap.TextVersion, before.DocVersion, snap.DocVersion)
	}

	if ctrl.FormatDocument("main.s") {
		t.Fatal("FormatDocument = true on formatted text, want false")
	}
	if ctrl.Snapshot().TextVersion != snap.TextVersion {
		t.Fatal("TextVersion changed though nothing was formatted")
	}
}

func TestFormatDocumentUsesEditorConfig(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateConfig(func(cfg *config.Config) { cfg.Editor.SoftTabs = false })
	ctrl.UpdateTabContent("main.s", "_start:\n    ret\n")
	if !ctrl.FormatDocument("main.s") {
		t.Fatal("FormatDocument = false, want true when soft tabs are off and the indent is spaces")
	}
	if got, want := ctrl.Snapshot().ActiveContent, "_start:\n\tret\n"; got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
	if ctrl.FormatDocument("missing.s") {
		t.Fatal("FormatDocument on an unknown tab returned true")
	}
}

func TestFormatDocumentTreatsNASMBackslashLiterally(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		&fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: t.TempDir()},
	}, nil)
	id := ctrl.Snapshot().ActiveTabID
	ctrl.UpdateTabContent(id, "msg db \"C:\\\", 0 ; path\n")
	ctrl.FormatDocument(id)
	snap := ctrl.Snapshot()
	if strings.Contains(snap.ActiveContent, "0 ; path") {
		t.Fatalf("content = %q: FormatDocument must use NASM's rules, so the comment after \"C:\\\" is aligned", snap.ActiveContent)
	}
}

// TestSwitchingAssemblerChangesSourceRules reads one text with two assemblers:
// GAS ends the character before the comment, NASM leaves the string open.
func TestSwitchingAssemblerChangesSourceRules(t *testing.T) {
	dir := t.TempDir()
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: dir},
		&fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: dir},
	}, nil)
	const src = "msg: .byte 'a, msg # note\n"
	id := ctrl.Snapshot().ActiveTabID
	ctrl.UpdateTabContent(id, src)
	for _, tt := range []struct {
		kind    toolchain.Kind
		comment string
		refs    int
	}{
		{toolchain.KindGAS, "note", 2},
		{toolchain.KindNASM, "", 1},
		{toolchain.KindGAS, "note", 2},
	} {
		if !ctrl.SetAssembler(tt.kind) {
			t.Fatalf("SetAssembler(%s) failed", tt.kind)
		}
		syms := ctrl.WorkspaceIndex().Outline(id)
		if len(syms) != 1 || syms[0].Comment != tt.comment {
			t.Errorf("%s: outline = %+v, want msg with comment %q", tt.kind, syms, tt.comment)
		}
		if got := ctrl.FindReferences(id, 0); got != tt.refs {
			t.Errorf("%s: %d references to msg, want %d", tt.kind, got, tt.refs)
		}
	}
}
