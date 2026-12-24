package lang_test

import (
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/lang"
)

// TestClangMemoryConstants: the cases where Clang 23 and GAS 2.47 were seen to
// assemble the same operand differently, and those where they agree.
func TestClangMemoryConstants(t *testing.T) {
	t.Parallel()
	const defs = `.intel_syntax noprefix
.data
msg: .ascii "abcd"
end:
len = . - msg
.equ L2, end - msg
.set L3, (. - msg)/2
L4 = 2*len
addr = msg
addr4 = msg - 4
.set N, 8
N4 = N*4
len1 = . - msg - 1
1: .byte 1
L9 = . - 1b
.text
f:
`
	tests := []struct {
		insn string
		want string // the constant warned about, "" for none
	}{
		{"mov rdx, len", "len"},
		{"mov rdx, L2", "L2"},
		{"mov rdx, L3", "L3"},
		{"mov rdx, L4", "L4"},
		{"mov rdx, len1", "len1"},
		{"mov rdx, L9", "L9"},
		{"mov rdx, len+N", "len"},
		{"mov rdx, (len)", "len"},
		{"g: MOV RDX, len # c", "len"},
		{"cmp rdx, len", "len"},
		{"push len", "len"},
		{"test rcx, len", "len"},
		{"imul rdx, rcx, len", "len"},
		{"mov rdx, addr", ""},
		{"mov rdx, addr4", ""},
		{"mov rdx, N4", ""},
		{"mov rdx, LEN", ""},
		{"mov rdx, late", ""},
		{"mov rdx, OFFSET len", ""},
		{"mov rdx, offset len-1", ""},
		{"mov rdx, len[rsi]", ""},
		{"mov rdx, [rsi+len]", ""},
		{"mov rdx, ds:len", ""},
		{"mov rdx, qword ptr len", ""},
		{"lea rdx, len", ""},
		{"jmp len", ""},
		{"call len", ""},
		{"PRINT_STRING len", ""},
		{"other_macro len", ""},
		{"mov al, [len]", ""},
		{"mov al, [rbp+len-8]", ""},
		{"mov al, [rbp-8+len]", ""},
		{"mov al, [rbp-(8-len)]", ""},
		{"mov al, [rcx*8+len]", ""},
		{"mov al, [rbp-N]", ""},
		{"mov al, [rbp-8][len]", ""},
		{".quad len", ""},
		{"# mov rdx, len", ""},
		{"/* mov rdx, len */", ""},
		{"mov al, 'len'", ""},
		{".att_syntax; mov len, %rdx", ""},
		{"len = 4; mov rdx, len", ""},
	}
	for _, tt := range tests {
		t.Run(tt.insn, func(t *testing.T) {
			t.Parallel()
			idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": defs + tt.insn + "\nlate = . - f\n"}, nil)
			got := idx.ClangMemoryConstants("main.s")
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("got %+v, want no warning", got)
				}
				return
			}
			col := strings.Index(tt.insn, tt.want) + 1
			if len(got) != 1 || got[0].Line != 18 || got[0].Col != col || got[0].DocID != "main.s" ||
				!strings.Contains(got[0].Message, "`"+tt.want+"`") {
				t.Fatalf("got %+v, want one warning at 18:%d about `%s`", got, col, tt.want)
			}
		})
	}
}

func TestClangMemoryConstantsAcrossIncludes(t *testing.T) {
	t.Parallel()
	idx := lang.BuildWorkspaceIndex(map[string]string{
		"main.s": ".intel_syntax noprefix\n.include \"lib.s\"\n.include \"lib.s\"\n mov rdx, len\n",
		"lib.s":  ".include \"main.s\"\nmsg: .ascii \"a\"\nlen = . - msg\n mov rsi, len\n",
	}, nil)
	var got []string
	for _, m := range idx.ClangMemoryConstants("main.s") {
		got = append(got, m.DocID)
		if m.Line != 4 {
			t.Errorf("warning at line %d, want 4", m.Line)
		}
	}
	if want := []string{"lib.s", "main.s"}; !slices.Equal(got, want) {
		t.Fatalf("warnings in %v, want %v", got, want)
	}
	if got := idx.ClangMemoryConstants("none.s"); got != nil {
		t.Fatalf("unknown document: got %+v", got)
	}
}

// TestClangMemoryConstantsAdvice: each suggestion was checked to assemble to
// the same instruction with both assemblers.
func TestClangMemoryConstantsAdvice(t *testing.T) {
	t.Parallel()
	const (
		name   = "give the whole value its own name"
		signed = "ignores the minus sign or scale of `len`"
	)
	tests := []struct{ insn, want string }{
		{"mov rdx, len+8", "write `OFFSET len+8`"},
		{"mov rdx, len - 1", "write `OFFSET len - 1`"},
		{"mov rdx, len*2", name},
		{"mov rdx, -len", name},
		{"mov rdx, 1+len", name},
		{"mov rdx, (len)", name},
		{"PRINT_DEC len", "load it into a register first"},
		{"PRINT_HEX len", "load it into a register first"},
		{"mov byte ptr [rbp-len], 1", signed},
		{"lea rsi, [rbp - len]", signed},
		{"call [rbp-len]", signed},
		{"mov al, [-len+rbp]", signed},
		{"mov al, [rbp-(len)]", signed},
		{"mov al, [rbp][-len]", signed},
		{"mov al, -len[rbp]", signed},
		{"mov al, [rsi+len*8]", signed},
		{"mov al, [rsi+(len+1)*8]", signed},
		{"mov al, [rsi+len/2]", signed},
	}
	for _, tt := range tests {
		t.Run(tt.insn, func(t *testing.T) {
			t.Parallel()
			src := ".intel_syntax noprefix\nmsg: .ascii \"abcd\"\nlen = . - msg\n" + tt.insn + "\n"
			got := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil).ClangMemoryConstants("main.s")
			if len(got) != 1 || got[0].Line != 4 || !strings.Contains(got[0].Message, tt.want) {
				t.Fatalf("got %+v, want one warning containing %q", got, tt.want)
			}
		})
	}
}
