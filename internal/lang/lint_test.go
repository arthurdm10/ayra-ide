package lang

import (
	"testing"

	"github.com/stretchr/testify/require"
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
	require.Equal(t, []string{"dead"}, got, "UnreferencedLabels = %v, want [dead]", got)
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
	require.Equal(t, []string{"orphan"}, names(got), "UnreferencedLabels = %+v, want only lib.inc's orphan", got)
	require.Equal(t, "lib.inc", got[0].DocID, "UnreferencedLabels = %+v, want only lib.inc's orphan", got)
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
	require.Len(t, local, 1, "unreferenced locals")
	require.Equal(t, "b", local[0].Parent, "unreferenced locals")
}

func TestUnreferencedLabelsQualifiedReference(t *testing.T) {
	t.Parallel()
	src := "_start:\n    jmp helper.tail\nhelper:\n.tail:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	for _, s := range idx.UnreferencedLabels("a.asm") {
		require.NotEqual(t, "helper", s.Name)
		require.NotEqual(t, ".tail", s.Name)
	}
}

func TestUnreferencedLabelsIgnoresNamesInsideStrings(t *testing.T) {
	t.Parallel()
	src := "_start:\n    mov rsi, msg\n    ret\ndead:\n    ret\nmsg: db `dead`, `\\` dead`, 0\n"
	gas := "s: .ascii \"\\\" dead\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src, "b.s": gas}, nil, "")
	got := names(idx.UnreferencedLabels("a.asm"))
	require.Equal(t, []string{"dead"}, got, "UnreferencedLabels = %v, want [dead]: a name inside a string is not a reference", got)
}

func TestUnreferencedLabelsATTImmediateAndMemoryOperands(t *testing.T) {
	t.Parallel()
	src := ".text\n_start:\n    mov $msg, %rsi\n    lea buf(%rip), %rdi\n    movq $table+8, %rax\n    ret\n.data\nmsg: .ascii \"x\"\nbuf: .zero 8\ntable: .quad 0\nunused: .quad 0\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	got := names(idx.UnreferencedLabels("a.s"))
	require.Equal(t, []string{"unused"}, got, "UnreferencedLabels = %v, want [unused]: $msg, buf(%%rip) and $table+8 are references", got)
}

func TestRenameEditsATTImmediate(t *testing.T) {
	t.Parallel()
	src := ".text\n_start:\n    mov $msg, %rsi\n    movq $msg+1, %rax\n.data\nmsg: .ascii \"x\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.s", offsetOf(t, src, "msg:", 0), "text")
	require.NoError(t, err, "RenameEdits")
	want := ".text\n_start:\n    mov $text, %rsi\n    movq $text+1, %rax\n.data\ntext: .ascii \"x\"\n"
	require.Equal(t, want, edits["a.s"])
	require.Equal(t, 3, count)
}

func TestUnreferencedLabelsGASFileScopedLocalLabels(t *testing.T) {
	t.Parallel()
	src := "a:\n    jmp .Lshared\nb:\n.Lshared:\n    ret\n.Lunused:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	for _, s := range idx.UnreferencedLabels("a.s") {
		require.NotEqual(t, ".Lshared", s.Name, ".Lshared reported, but a GAS .L label is file-scoped and a jumps to it")
	}
}

func TestUnreferencedLabelsNASMBackslashEndsNoString(t *testing.T) {
	t.Parallel()
	src := "_start:\n    mov rsi, ptrs\n    ret\nmsg: db 0\nptrs: dq \"C:\\\", msg\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	got := names(idx.UnreferencedLabels("a.asm"))
	require.Empty(t, got, "UnreferencedLabels = %v, want none: msg is used after the \"C:\\\" string", got)
}

func TestUnreferencedLabelsDottedNames(t *testing.T) {
	t.Parallel()
	src := ".text\n_start:\n    lea .L.str(%rip), %rsi\n    call helper.cold\n    ret\nhelper.cold:\n    ret\n.data\n.L.str:\n    .ascii \"hi\"\n.L.dead:\n    .ascii \"bye\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	got := names(idx.UnreferencedLabels("a.s"))
	require.Equal(t, []string{".L.dead"}, got, "UnreferencedLabels = %v, want [.L.dead]", got)
}
