package lang

import (
	"strings"
	"testing"
)

// offsetOf returns the rune offset of the nth (0-based) occurrence of sub in src.
func offsetOf(t *testing.T, src, sub string, nth int) int {
	t.Helper()
	idx := -1
	from := 0
	for i := 0; i <= nth; i++ {
		j := strings.Index(src[from:], sub)
		if j < 0 {
			t.Fatalf("occurrence %d of %q not found in %q", nth, sub, src)
		}
		idx = from + j
		from = idx + len(sub)
	}
	return len([]rune(src[:idx]))
}

func TestValidateSymbolName(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"total", "_x1", ".loop"} {
		if err := ValidateSymbolName(ok); err != nil {
			t.Errorf("ValidateSymbolName(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "1abc", "a-b", "rax", "RAX", "mov"} {
		if err := ValidateSymbolName(bad); err == nil {
			t.Errorf("ValidateSymbolName(%q) = nil, want an error", bad)
		}
	}
}

func TestRenameEditsAcrossFiles(t *testing.T) {
	t.Parallel()
	main := "%include \"lib.inc\"\n_start:\n    call helper\n    ret\nhelper:\n    ret\n"
	lib := "; helper is here\nfoo:\n    call helper\nmsg: db \"helper\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"main.asm": main, "lib.inc": lib}, nil)

	old, edits, count, err := idx.RenameEdits("main.asm", offsetOf(t, main, "helper", 0), "worker")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	if old != "helper" || count != 3 || len(edits) != 2 {
		t.Fatalf("old=%q count=%d edits=%d, want helper, 3, 2", old, count, len(edits))
	}
	if want := "%include \"lib.inc\"\n_start:\n    call worker\n    ret\nworker:\n    ret\n"; edits["main.asm"] != want {
		t.Errorf("main.asm = %q, want %q", edits["main.asm"], want)
	}
	if want := "; helper is here\nfoo:\n    call worker\nmsg: db \"helper\"\n"; edits["lib.inc"] != want {
		t.Errorf("lib.inc = %q, want %q (comment and string untouched)", edits["lib.inc"], want)
	}
}

func TestRenameEditsRewritesQualifiedLocals(t *testing.T) {
	t.Parallel()
	src := "_start:\n.loop:\n    dec rcx\n    jnz .loop\n    jmp _start.loop\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	_, edits, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, "_start", 0), "entry")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	want := "entry:\n.loop:\n    dec rcx\n    jnz .loop\n    jmp entry.loop\n"
	if edits["a.asm"] != want {
		t.Fatalf("got %q, want %q", edits["a.asm"], want)
	}
}

func TestRenameEditsLocalScope(t *testing.T) {
	t.Parallel()
	src := "a:\n.loop:\n    jmp .loop\nb:\n.loop:\n    jmp .loop\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, ".loop", 0), ".again")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	want := "a:\n.again:\n    jmp .again\nb:\n.loop:\n    jmp .loop\n"
	if edits["a.asm"] != want || count != 2 {
		t.Fatalf("got %q (count %d), want %q (count 2)", edits["a.asm"], count, want)
	}
}

func TestRenameEditsRejectsCollision(t *testing.T) {
	t.Parallel()
	src := "_start:\n    call helper\n    ret\nhelper:\n    ret\n\n\n\nother:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"main.asm": src}, nil)
	_, edits, _, err := idx.RenameEdits("main.asm", offsetOf(t, src, "helper", 0), "other")
	if err == nil || err.Error() != `"other" is already defined at main.asm:9` {
		t.Fatalf("err = %v, want the collision at main.asm:9", err)
	}
	if edits != nil {
		t.Fatalf("edits = %v, want none", edits)
	}
}

func TestRenameEditsRejectsKindChange(t *testing.T) {
	t.Parallel()
	src := "a:\n.loop:\n    jmp .loop\n    call helper\nhelper:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	if _, _, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, ".loop", 0), "done"); err == nil {
		t.Error(".loop -> done succeeded, want an error")
	}
	if _, _, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, "helper", 0), ".helper"); err == nil {
		t.Error("helper -> .helper succeeded, want an error")
	}
}

func TestRenameEditsNoSymbol(t *testing.T) {
	t.Parallel()
	src := "_start: ; the entry\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	_, _, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, "entry", 0), "x")
	if err == nil || err.Error() != "no symbol at cursor" {
		t.Fatalf("err = %v, want %q", err, "no symbol at cursor")
	}
}

func TestRenameEditsLeavesBacktickAndEscapedStrings(t *testing.T) {
	t.Parallel()
	// NASM escapes only inside backticks; GAS escapes inside "...".
	src := "_start:\n    call helper\nmsg: db `helper, ok`, `\\` helper`, 0\nhelper:\n    ret\n"
	gas := "s: .ascii \"\\\" helper\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src, "b.s": gas}, nil)
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, "helper", 0), "worker")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	want := "_start:\n    call worker\nmsg: db `helper, ok`, `\\` helper`, 0\nworker:\n    ret\n"
	if edits["a.asm"] != want || count != 2 {
		t.Fatalf("got %q (count %d), want %q (count 2)", edits["a.asm"], count, want)
	}
	if _, touched := edits["b.s"]; touched {
		t.Fatalf("b.s edited to %q: the name is inside a GAS string", edits["b.s"])
	}
}

func TestRenameEditsGASLocalsAreFileScoped(t *testing.T) {
	t.Parallel()
	src := "a:\n    jmp .Lshared\nb:\n.Lshared:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil)
	_, edits, count, err := idx.RenameEdits("a.s", offsetOf(t, src, ".Lshared:", 0), ".Ldone")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	want := "a:\n    jmp .Ldone\nb:\n.Ldone:\n    ret\n"
	if edits["a.s"] != want || count != 2 {
		t.Fatalf("got %q (count %d), want %q (count 2): the jump from a must be renamed with the label under b", edits["a.s"], count, want)
	}
}

func TestRenameEditsNASMBackslashEndsNoString(t *testing.T) {
	t.Parallel()
	src := "msg: db 0\nptrs: dq \"C:\\\", msg\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, "msg:", 0), "text")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	want := "text: db 0\nptrs: dq \"C:\\\", text\n"
	if edits["a.asm"] != want || count != 2 {
		t.Fatalf("got %q (count %d), want %q (count 2): in NASM a backslash before the closing quote is a literal", edits["a.asm"], count, want)
	}
}

func TestCaretAfterNASMBackslashStringFindsTheSymbol(t *testing.T) {
	t.Parallel()
	src := "msg: db 0\nptrs: dq \"C:\\\", msg\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	caret := offsetOf(t, src, "msg", 1)
	if def, ok := idx.ResolveDefinition("a.asm", caret); !ok || def.Line != 1 {
		t.Fatalf("ResolveDefinition = %+v, %v; want line 1: the caret is on code after a NASM \"C:\\\" string", def, ok)
	}
	if _, edits, count, err := idx.RenameEdits("a.asm", caret, "text"); err != nil || count != 2 {
		t.Fatalf("RenameEdits from the use = %q, %d, %v; want 2 edits", edits["a.asm"], count, err)
	}
	for _, off := range []int{-5, len(src) + 10} {
		idx.FindReferences("a.asm", off) // must not panic
	}
}
