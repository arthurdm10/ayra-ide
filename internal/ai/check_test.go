package ai

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnverifiedMnemonics(t *testing.T) {
	const source = "msg: db 'hi'\nmov rax, 1"
	for _, tc := range []struct {
		name, answer string
		want         []string
	}{
		{"real", "`mov rax, 1` copies 1 into `rax`, then `syscall`.", nil},
		{"att", "`movq $1, %rax` and `addl $2, %eax`", nil},
		{"invented with operands", "use `movzxx rax, bl` here", []string{"movzxx"}},
		{"invented alone", "`jmpz` jumps if zero", []string{"jmpz"}},
		{"fenced", "```asm\nloop_start:\n    fakeop rax\n    add rax, 1\n```", []string{"fakeop"}},
		{"labelled", "`again: fakeop rax`", []string{"fakeop"}},
		{"not instructions", "`ZF`, `rflags`, `.text`, `%rax`, `0x10`, `SYS_write`, `x = y + 1`, `[rsp+8]`, `db`", nil},
		{"from the source", "`msg` holds the text", nil},
		{"dedupe and case", "`FOO` then `foo` then `Bar`", []string{"foo", "bar"}},
		{"unterminated", "`fakeop", nil},
		{"unterminated fence", "```asm\nfakeop rax", []string{"fakeop"}},
		{"triple backticks inline", "```fakeop```\nthen words here", []string{"fakeop"}},
		{"document order", "`one`\n```\ntwo\n```\n`three`", []string{"one", "two", "three"}},
		{"empty", "", nil},
	} {
		for _, assembler := range []string{"gas", "nasm"} {
			assert.Equal(t, tc.want, UnverifiedMnemonics(tc.answer, source, assembler), "%s, %s", tc.name, assembler)
		}
	}
}

func TestUnverifiedMnemonicsCap(t *testing.T) {
	var b strings.Builder
	for _, w := range strings.Fields("qa qb qc qd qe qf qg qh qi qj qk ql") {
		b.WriteString("`" + w + "` ")
	}
	assert.Equal(t, strings.Fields("qa qb qc qd qe qf qg qh"), UnverifiedMnemonics(b.String(), "", "gas"))
}
