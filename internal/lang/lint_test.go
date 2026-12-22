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
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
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
	idx := BuildWorkspaceIndex(files, nil)
	got := idx.UnreferencedLabels("main.asm")
	if !slices.Equal(names(got), []string{"orphan"}) || got[0].DocID != "lib.inc" {
		t.Fatalf("UnreferencedLabels = %+v, want only lib.inc's orphan", got)
	}
}

func TestUnreferencedLabelsLocalScope(t *testing.T) {
	t.Parallel()
	src := "a:\n.done:\n    jmp .done\n    ret\nb:\n.done:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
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
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil)
	for _, s := range idx.UnreferencedLabels("a.asm") {
		if s.Name == "helper" || s.Name == ".tail" {
			t.Fatalf("%s reported though helper.tail refers to it", s.Name)
		}
	}
}
