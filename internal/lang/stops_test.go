package lang

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The first character of each line says where GDB 17 puts a breakpoint on it:
// '=' there, 'v' below, 'x' nowhere. A macro call in NASM stops in the macro, but
// counts as code: any unknown word can be one.
func TestLineStops(t *testing.T) {
	t.Parallel()
	gas := `
v.global _start
v.data
vmsg: .ascii "mov: nop"
vlen = . - msg
v.equ N, 5
v.macro two
v	nop
v	nop
v.endm
v.text
v_start:
=	xorq %rax, %rax # comment
v
v# nop
v/* nop
v   nop */
=loop: incq %rax
=	two
=	restore_regs
v	.byte 0x90
v	.p2align 4
=	lock
=	incq (%rax)
=	jmp 1f; nop
=1:	syscall
x# nop
x.data
x.quad 1
x`
	nasm := `
vsection .data
vmsg: db "nop"
vlen equ $ - msg
vbuf db 1
v%define N 5
v%macro two 0
=	nop
v%endmacro
v[section .bss]
vres1: resb 4
vsection .text
vglobal _start
v_start:
=	xor rax, rax ; comment
v; nop
v.loop:
=	two
=	restore_regs
v	resb 4
=	db 0x90
=	align 16
=	rep movsb
=	syscall
x; end
x`
	for _, tc := range []struct{ assembler, lines string }{{"gas", gas}, {"clang", gas}, {"nasm", nasm}} {
		var src, want []string
		for _, line := range strings.Split(tc.lines, "\n")[1:] {
			want, src = append(want, line[:1]), append(src, line[1:])
		}
		got := LineStops(strings.Join(src, "\n"), tc.assembler)
		if !assert.Len(t, got, len(want), tc.assembler) {
			continue
		}
		for i, stop := range got {
			assert.Equal(t, want[i], string("=vx"[stop]), "%s line %d: %s", tc.assembler, i+1, src[i])
		}
	}
	assert.Equal(t, []LineStop{StopsNever}, LineStops("", "gas"))
}

func BenchmarkLineStops(b *testing.B) {
	src := strings.Repeat("loop:\n\tmovq $1, %rax # comment\n\taddq %rcx, %rax\n\t.byte 1\n", 2500)
	for b.Loop() {
		LineStops(src, "gas")
	}
}
