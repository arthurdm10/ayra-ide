package lang

import (
	"strings"
	"testing"
)

func beginnerMistakesFor(docID, src string) []Mistake {
	idx := BuildWorkspaceIndex(map[string]string{docID: src}, []string{docID})
	return idx.BeginnerMistakes(docID)
}

func TestBeginnerMistakes(t *testing.T) {
	const (
		pastEndMsg = "Execution continues past the last instruction; is an exit syscall or `ret` missing?"
		clobberMsg = "`syscall` overwrites rcx and r11; this reads the overwritten value."
	)
	tests := []struct {
		name  string
		docID string
		src   string
		want  []Mistake
	}{
		{
			name:  "no exit",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    mov rax, 5\n",
			want:  []Mistake{{Line: 4, Message: pastEndMsg}},
		},
		{
			name:  "conditional jump last",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    jnz _start\n",
			want:  []Mistake{{Line: 4, Message: pastEndMsg}},
		},
		{
			name:  "ends in jmp",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    jmp _start\n",
		},
		{
			name:  "ends in ret",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    ret\n",
		},
		{
			name:  "ends in retq",
			docID: "main.s",
			src:   ".section .text\n_start:\n    retq\n",
		},
		{
			name:  "ends in syscall",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n",
		},
		{
			name:  "ends in call exit",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    call exit\n",
		},
		{
			name:  "ends in hlt",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    hlt\n",
		},
		{
			name:  "ends in ud2",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    ud2\n",
		},
		{
			name:  "ends in int 0x80",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    int 0x80\n",
		},
		{
			name:  "data after an exit",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n.section .data\nx: .quad 1\n",
		},
		{
			name:  "last line unknown word (macro call)",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    mov rax, 5\n    exit_program\n",
		},
		{
			name:  "only instructions inside gas macro",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n.macro foo\n    mov rax, 5\n.endm\n",
		},
		{
			name:  "only instructions inside nasm macro",
			docID: "main.asm",
			src:   "section .text\n%macro foo 0\n    mov rax, 5\n%endmacro\n",
		},
		{
			name:  "include after last instruction",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    mov rax, 5\n.include \"exit.s\"\n",
		},
		{
			name:  "nasm include after last instruction",
			docID: "main.asm",
			src:   "section .text\n_start:\n    mov rax, 5\n%include \"exit.inc\"\n",
		},
		{
			name:  "intel read rcx after syscall",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    mov rax, rcx\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "att read r11 after syscall",
			docID: "main.s",
			src:   ".section .text\n_start:\n    syscall\n    movq %r11, %rax\n    jmp _start\n",
			want:  []Mistake{{Line: 4, Message: clobberMsg}},
		},
		{
			name:  "att write rcx after syscall",
			docID: "main.s",
			src:   ".section .text\n_start:\n    syscall\n    movq $1, %rcx\n    jmp _start\n",
		},
		{
			name:  "narrow read cl after syscall",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    add al, cl\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "memory operand read",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    mov rax, [rcx+8]\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "memory operand dest",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    mov [rcx], rax\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "read-modify-write dec rcx",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    dec rcx\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "written first xor ecx, ecx",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    xor ecx, ecx\n    mov rax, rcx\n    jmp _start\n",
		},
		{
			name:  "written first pop rcx",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    pop rcx\n    mov rax, rcx\n    jmp _start\n",
		},
		{
			name:  "label between syscall and read",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\nnext:\n    mov rax, rcx\n    jmp _start\n",
		},
		{
			name:  "implicit use rep movsb",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    rep movsb\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "implicit use loop",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    loop again\n    jmp _start\n",
			want:  []Mistake{{Line: 5, Message: clobberMsg}},
		},
		{
			name:  "rcx in comment",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    syscall\n    nop # rcx\n    jmp _start\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := beginnerMistakesFor(tc.docID, tc.src)
			if len(got) != len(tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			for i := range tc.want {
				if got[i].Line != tc.want[i].Line || got[i].Message != tc.want[i].Message {
					t.Errorf("mistake[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestBeginnerMistakesSorted(t *testing.T) {
	src := strings.Join([]string{
		".intel_syntax noprefix",
		".section .text",
		"_start:",
		"    syscall",
		"    mov rax, rcx",
		"    mov rdi, 0",
	}, "\n")
	got := beginnerMistakesFor("main.s", src)
	if len(got) != 2 || got[0].Line != 5 || got[1].Line != 6 {
		t.Fatalf("got %+v, want mistakes on lines 5 and 6", got)
	}
}
