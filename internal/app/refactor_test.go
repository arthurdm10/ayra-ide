package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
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
	require.GreaterOrEqual(t, i, 0, "%q not in active content %q", sub, content)
	return len([]rune(content[:i]))
}

func TestRenameSymbolOpensAffectedFilesAsDirtyTabs(t *testing.T) {
	ctrl, _, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	before := ctrl.Snapshot()
	_, open := tabByID(ctrl.Snapshot(), "lib.inc")
	require.False(t, open, "lib.inc should start closed")

	require.NoError(t, ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one"), "RenameSymbol")
	snap := ctrl.Snapshot()
	for _, id := range []string{"main.s", "lib.inc"} {
		tab, open := tabByID(snap, id)
		require.True(t, open, "tab %s open=%v dirty=%v, want an open dirty tab", id, open, tab.Dirty)
		require.True(t, tab.Dirty, "tab %s open=%v dirty=%v, want an open dirty tab", id, open, tab.Dirty)
	}
	require.Equal(t, "main.s", snap.ActiveTabID, "active tab = %q, want main.s", snap.ActiveTabID)
	require.Contains(t, snap.ActiveContent, "call inc_one", "main.s content")
	require.Greater(t, snap.TextVersion, before.TextVersion, "TextVersion %d -> %d, DocVersion %d -> %d; want only TextVersion to change so the editor can undo it", before.TextVersion, snap.TextVersion, before.DocVersion, snap.DocVersion)
	require.Equal(t, before.DocVersion, snap.DocVersion, "TextVersion %d -> %d, DocVersion %d -> %d; want only TextVersion to change so the editor can undo it", before.TextVersion, snap.TextVersion, before.DocVersion, snap.DocVersion)
	for _, name := range []string{"main.s", "lib.inc"} {
		b, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err, "%s on disk = %q", name, b)
		require.Contains(t, string(b), "add_one", "%s on disk = %q", name, b)
	}
	want := "[rename] add_one → inc_one: 2 occurrences in 2 files (1 opened); save the modified tabs to write them to disk"
	require.Contains(t, snap.Logs, want, "Logs missing")
}

func TestRenameSymbolAbortsOnStaleDiskFile(t *testing.T) {
	ctrl, _, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.WorkspaceIndex() // caches the disk files, as the editor's navigation does
	rewriteFuture(t, filepath.Join(root, "lib.inc"), "add_one:\n    nop\n    ret\n")
	mainBefore := ctrl.Snapshot().ActiveContent

	err := ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one")
	require.Error(t, err)
	require.Contains(t, err.Error(), "changed on disk")
	snap := ctrl.Snapshot()
	main, _ := tabByID(snap, "main.s")
	require.False(t, main.Dirty, "main.s changed: dirty=%v content=%q", main.Dirty, snap.ActiveContent)
	require.Equal(t, mainBefore, snap.ActiveContent, "main.s changed: dirty=%v content=%q", main.Dirty, snap.ActiveContent)
	_, open := tabByID(snap, "lib.inc")
	require.False(t, open, "lib.inc was left open after the abort")
	require.Equal(t, "main.s", snap.ActiveTabID, "active tab = %q, want main.s", snap.ActiveTabID)
	b, _ := os.ReadFile(filepath.Join(root, "lib.inc"))
	require.Equal(t, "add_one:\n    nop\n    ret\n", string(b), "lib.inc on disk was written: %q", b)

	// The message says to retry, so a plain retry must work.
	require.NoError(t, ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one"), "retry after the abort")
	lib, open := tabByID(ctrl.Snapshot(), "lib.inc")
	require.True(t, open, "retry did not open lib.inc as an unsaved tab: open=%v dirty=%v", open, lib.Dirty)
	require.True(t, lib.Dirty, "retry did not open lib.inc as an unsaved tab: open=%v dirty=%v", open, lib.Dirty)
}

func TestRenameSymbolCollisionChangesNothing(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	before := ctrl.Snapshot()
	err := ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "_start")
	require.Error(t, err)
	require.Contains(t, err.Error(), "already defined")
	snap := ctrl.Snapshot()
	tab, _ := tabByID(snap, "main.s")
	require.False(t, tab.Dirty, "a refused rename changed state: tabs %d -> %d dirty=%v", len(before.Tabs), len(snap.Tabs), tab.Dirty)
	require.Equal(t, before.ActiveContent, snap.ActiveContent, "a refused rename changed state: tabs %d -> %d dirty=%v", len(before.Tabs), len(snap.Tabs), tab.Dirty)
	require.Len(t, snap.Tabs, len(before.Tabs), "a refused rename changed state: tabs %d -> %d dirty=%v", len(before.Tabs), len(snap.Tabs), tab.Dirty)
}

func TestSymbolAt(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", "_start: # entry point\n    call add_one\n    mov rax, 1\n")
	content := ctrl.Snapshot().ActiveContent
	off := func(s string) int {
		before, _, _ := strings.Cut(content, s)
		return len([]rune(before))
	}

	got, ok := ctrl.SymbolAt("main.s", off("add_one")+2)
	require.True(t, ok, "SymbolAt(label) = %q, %v", got, ok)
	require.Equal(t, "add_one", got, "SymbolAt(label) = %q, %v", got, ok)
	_, ok = ctrl.SymbolAt("main.s", off("entry"))
	require.False(t, ok, "SymbolAt inside a comment returned a symbol")
	_, ok = ctrl.SymbolAt("main.s", off("rax"))
	require.False(t, ok, "SymbolAt on a register returned a symbol")
	_, ok = ctrl.SymbolAt("main.s", off("mov"))
	require.False(t, ok, "SymbolAt on an instruction returned a symbol")
}

func TestFormatDocumentReplacesContent(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateTabContent("main.s", "_start:\nmov rax,1 # one\n")
	main, _ := tabByID(ctrl.Snapshot(), "main.s")
	require.True(t, main.Dirty, "setup: main.s should be dirty after the edit")
	before := ctrl.Snapshot()

	require.True(t, ctrl.FormatDocument("main.s"), "FormatDocument = false on unformatted text, want true")
	snap := ctrl.Snapshot()
	want := "_start:\nmov     rax, 1" + strings.Repeat(" ", 26) + "# one\n"
	require.Equal(t, want, snap.ActiveContent)
	require.Equal(t, before.TextVersion+1, snap.TextVersion, "TextVersion %d -> %d, DocVersion %d -> %d; want only TextVersion to change so the editor can undo it", before.TextVersion, snap.TextVersion, before.DocVersion, snap.DocVersion)
	require.Equal(t, before.DocVersion, snap.DocVersion, "TextVersion %d -> %d, DocVersion %d -> %d; want only TextVersion to change so the editor can undo it", before.TextVersion, snap.TextVersion, before.DocVersion, snap.DocVersion)

	require.False(t, ctrl.FormatDocument("main.s"), "FormatDocument = true on formatted text, want false")
	require.Equal(t, snap.TextVersion, ctrl.Snapshot().TextVersion, "TextVersion changed though nothing was formatted")
}

func TestFormatDocumentUsesEditorConfig(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	ctrl.UpdateConfig(func(cfg *config.Config) { cfg.Editor.SoftTabs = false })
	ctrl.UpdateTabContent("main.s", "_start:\n    ret\n")
	require.True(t, ctrl.FormatDocument("main.s"), "FormatDocument = false, want true when soft tabs are off and the indent is spaces")
	got, want := ctrl.Snapshot().ActiveContent, "_start:\n\tret\n"
	require.Equal(t, want, got, "content")
	require.False(t, ctrl.FormatDocument("missing.s"), "FormatDocument on an unknown tab returned true")
}

func TestFormatDocumentTreatsNASMBackslashLiterally(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{
		&fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: t.TempDir()},
	}, nil)
	id := ctrl.Snapshot().ActiveTabID
	ctrl.UpdateTabContent(id, "msg db \"C:\\\", 0 ; path\n")
	ctrl.FormatDocument(id)
	snap := ctrl.Snapshot()
	require.NotContains(t, snap.ActiveContent, "0 ; path", "content = %q: FormatDocument must use NASM's rules, so the comment after \"C:\\\" is aligned", snap.ActiveContent)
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
		require.True(t, ctrl.SetAssembler(tt.kind), "SetAssembler(%s) failed", tt.kind)
		syms := ctrl.WorkspaceIndex().Outline(id)
		if assert.Len(t, syms, 1, "%s", tt.kind) {
			assert.Equal(t, tt.comment, syms[0].Comment, "%s", tt.kind)
		}
		got := ctrl.FindReferences(id, 0)
		assert.Equal(t, tt.refs, got, "%s: %d references to msg, want %d", tt.kind, got, tt.refs)
	}
}

func TestUndoRename(t *testing.T) {
	t.Parallel()
	text := func(ctrl *Controller, id string) string {
		s, open := ctrl.TabContent(id)
		require.True(t, open, "tab %s", id)
		return s
	}
	setup := func(t *testing.T) (ctrl *Controller, main, lib string) {
		ctrl, _, root := newBreakpointWorkspace(t, &fakeDebugEngine{})
		require.ErrorContains(t, ctrl.UndoRename(), "no rename to undo")
		main = text(ctrl, "main.s")
		b, err := os.ReadFile(filepath.Join(root, "lib.inc"))
		require.NoError(t, err)
		require.NoError(t, ctrl.RenameSymbol("main.s", mainOffset(t, ctrl, "add_one"), "inc_one"))
		require.Contains(t, text(ctrl, "lib.inc"), "inc_one")
		return ctrl, main, string(b)
	}
	t.Run("every file", func(t *testing.T) {
		ctrl, main, lib := setup(t)
		ctrl.UpdateTabContent("main.s", main) // undone there already
		require.NoError(t, ctrl.UndoRename())
		assert.Equal(t, main, text(ctrl, "main.s"))
		assert.Equal(t, lib, text(ctrl, "lib.inc"))
		for _, tab := range ctrl.Snapshot().Tabs {
			assert.False(t, tab.Dirty, "%s", tab.ID)
		}
		assert.ErrorContains(t, ctrl.UndoRename(), "no rename to undo")
	})
	t.Run("saved and closed", func(t *testing.T) {
		ctrl, main, lib := setup(t)
		require.NoError(t, ctrl.SaveTab("lib.inc"))
		require.True(t, ctrl.CloseTab("lib.inc"))
		require.NoError(t, ctrl.UndoRename())
		assert.Equal(t, main, text(ctrl, "main.s"))
		assert.Equal(t, lib, text(ctrl, "lib.inc"))
		assert.Equal(t, "main.s", ctrl.Snapshot().ActiveTabID)
	})
	t.Run("edited since", func(t *testing.T) {
		ctrl, _, _ := setup(t)
		main, lib := text(ctrl, "main.s"), text(ctrl, "lib.inc")
		ctrl.UpdateTabContent("main.s", main+"# more\n")
		require.ErrorContains(t, ctrl.UndoRename(), `"main.s" was edited since`)
		assert.Equal(t, main+"# more\n", text(ctrl, "main.s"))
		assert.Equal(t, lib, text(ctrl, "lib.inc"))
		ctrl.UpdateTabContent("main.s", main)
		assert.NoError(t, ctrl.UndoRename(), "once the edit is undone")
	})
}

// Navigation asks for an index on other goroutines while the editor types.
func TestWorkspaceIndexConcurrently(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{})
	const edits = 100
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range edits {
				idx := ctrl.WorkspaceIndex()
				if sym, ok := idx.LookupSymbol("main.s", "_start"); assert.True(t, ok) {
					// The line and the text of one index are of the same edit.
					_, refs := idx.FindReferences("main.s", sym.Start)
					assert.NotEmpty(t, refs)
				}
			}
		})
	}
	text := ctrl.Snapshot().ActiveContent
	for range edits {
		text = "nop\n" + text
		ctrl.UpdateTabContent("main.s", text)
	}
	wg.Wait()
	sym, ok := ctrl.WorkspaceIndex().LookupSymbol("main.s", "_start")
	require.True(t, ok)
	assert.Equal(t, edits+2, sym.Line)
}

// Names that only a new label may not take can still be renamed away from.
func TestRenameASymbolNamedLikeAnOperator(t *testing.T) {
	t.Parallel()

	for _, assembler := range []toolchain.Kind{toolchain.KindGAS, toolchain.KindNASM} {
		for _, old := range []string{"le", "offset", "mod", "word"} {
			backend := &fakeBackend{kind: assembler, available: true, baseDir: t.TempDir()}
			ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, &fakeDebugEngine{}, nil)
			t.Cleanup(ctrl.Close)
			dir := t.TempDir()
			path := filepath.Join(dir, "main.s")
			require.NoError(t, os.WriteFile(path, []byte("_start:\n    call "+old+"\n"+old+":\n    ret\n"), 0o644))
			ctrl.OpenFolder(dir)
			waitUntil(t, 2*time.Second, "OpenFolder ready", func() bool { return ctrl.Snapshot().ActiveTabID == "main.s" })
			off := mainOffset(t, ctrl, old)

			got, ok := ctrl.SymbolAt("main.s", off)
			require.True(t, ok, "%s %s", assembler, old)
			assert.Equal(t, old, got)
			require.NoError(t, ctrl.RenameSymbol("main.s", off, "done"), "%s %s", assembler, old)
			assert.Equal(t, "_start:\n    call done\ndone:\n    ret\n", ctrl.Snapshot().ActiveContent, "%s %s", assembler, old)
		}
	}
}
