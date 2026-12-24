package lang

import (
	"slices"
	"testing"
)

func names(syms []Symbol) []string {
	out := make([]string, len(syms))
	for i, s := range syms {
		out[i] = s.Name
	}
	return out
}

func TestUnreferencedLabels(t *testing.T) {
	t.Parallel()
	src := `global _start
global exported
section .data
msg: db "hi", 10
msg_len equ $ - msg
section .text
_start:
    call used
    ret
used:
    ret
dead:
    ret
exported:
    ret
`
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	got := names(idx.UnreferencedLabels("a.asm"))
	if !slices.Equal(got, []string{"dead"}) {
		t.Fatalf("UnreferencedLabels = %v, want [dead]", got)
	}
}

func TestUnreferencedLabelsFollowsIncludes(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"main.asm":  "%include \"lib.inc\"\n_start:\n    ret\n",
		"lib.inc":   "orphan:\n    ret\n",
		"other.asm": "stray:\n    ret\n",
	}
	idx := BuildWorkspaceIndex(files, nil, "")
	got := idx.UnreferencedLabels("main.asm")
	if !slices.Equal(names(got), []string{"orphan"}) || got[0].DocID != "lib.inc" {
		t.Fatalf("UnreferencedLabels = %+v, want only lib.inc's orphan", got)
	}
}

func TestUnreferencedLabelsLocalScope(t *testing.T) {
	t.Parallel()
	src := "a:\n.done:\n    jmp .done\n    ret\nb:\n.done:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	got := idx.UnreferencedLabels("a.asm")
	var local []Symbol
	for _, s := range got {
		if s.Kind == SymbolLocalLabel {
			local = append(local, s)
		}
	}
	if len(local) != 1 || local[0].Parent != "b" {
		t.Fatalf("unreferenced locals = %+v, want only .done under b", local)
	}
}

func TestUnreferencedLabelsQualifiedReference(t *testing.T) {
	t.Parallel()
	src := "_start:\n    jmp helper.tail\nhelper:\n.tail:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	for _, s := range idx.UnreferencedLabels("a.asm") {
		if s.Name == "helper" || s.Name == ".tail" {
			t.Fatalf("%s reported though helper.tail refers to it", s.Name)
		}
	}
}

func TestUnreferencedLabelsIgnoresNamesInsideStrings(t *testing.T) {
	t.Parallel()
	src := "_start:\n    mov rsi, msg\n    ret\ndead:\n    ret\nmsg: db `dead`, `\\` dead`, 0\n"
	gas := "s: .ascii \"\\\" dead\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src, "b.s": gas}, nil, "")
	if got := names(idx.UnreferencedLabels("a.asm")); !slices.Equal(got, []string{"dead"}) {
		t.Fatalf("UnreferencedLabels = %v, want [dead]: a name inside a string is not a reference", got)
	}
}

func TestUnreferencedLabelsATTImmediateAndMemoryOperands(t *testing.T) {
	t.Parallel()
	src := ".text\n_start:\n    mov $msg, %rsi\n    lea buf(%rip), %rdi\n    movq $table+8, %rax\n    ret\n.data\nmsg: .ascii \"x\"\nbuf: .zero 8\ntable: .quad 0\nunused: .quad 0\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	if got := names(idx.UnreferencedLabels("a.s")); !slices.Equal(got, []string{"unused"}) {
		t.Fatalf("UnreferencedLabels = %v, want [unused]: $msg, buf(%%rip) and $table+8 are references", got)
	}
}

func TestRenameEditsATTImmediate(t *testing.T) {
	t.Parallel()
	src := ".text\n_start:\n    mov $msg, %rsi\n    movq $msg+1, %rax\n.data\nmsg: .ascii \"x\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.s", offsetOf(t, src, "msg:", 0), "text")
	if err != nil {
		t.Fatalf("RenameEdits: %v", err)
	}
	want := ".text\n_start:\n    mov $text, %rsi\n    movq $text+1, %rax\n.data\ntext: .ascii \"x\"\n"
	if edits["a.s"] != want || count != 3 {
		t.Fatalf("got %q (count %d), want %q (count 3)", edits["a.s"], count, want)
	}
}

func TestUnreferencedLabelsGASFileScopedLocalLabels(t *testing.T) {
	t.Parallel()
	src := "a:\n    jmp .Lshared\nb:\n.Lshared:\n    ret\n.Lunused:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	for _, s := range idx.UnreferencedLabels("a.s") {
		if s.Name == ".Lshared" {
			t.Fatalf(".Lshared reported, but a GAS .L label is file-scoped and a jumps to it")
		}
	}
}

func TestUnreferencedLabelsNASMBackslashEndsNoString(t *testing.T) {
	t.Parallel()
	src := "_start:\n    mov rsi, ptrs\n    ret\nmsg: db 0\nptrs: dq \"C:\\\", msg\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	if got := names(idx.UnreferencedLabels("a.asm")); len(got) != 0 {
		t.Fatalf("UnreferencedLabels = %v, want none: msg is used after the \"C:\\\" string", got)
	}
}

func TestUnreferencedLabelsDottedNames(t *testing.T) {
	t.Parallel()
	src := ".text\n_start:\n    lea .L.str(%rip), %rsi\n    call helper.cold\n    ret\nhelper.cold:\n    ret\n.data\n.L.str:\n    .ascii \"hi\"\n.L.dead:\n    .ascii \"bye\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	if got := names(idx.UnreferencedLabels("a.s")); !slices.Equal(got, []string{".L.dead"}) {
		t.Fatalf("UnreferencedLabels = %v, want [.L.dead]", got)
	}
}
