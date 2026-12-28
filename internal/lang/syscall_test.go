package lang_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestAnalyzeSyscallsIntel(t *testing.T) {
	t.Parallel()

	src := `mov eax, 60
mov rdi, 0
syscall
`
	hints := lang.AnalyzeSyscalls(src, lang.SyntaxIntel, "")
	require.Len(t, hints, 1, "got %d hints, want 1 (%+v)", len(hints), hints)
	h := hints[0]
	assert.Equal(t, 3, h.SyscallLine, "got hint")
	assert.Equal(t, 1, h.LoadLine, "got hint")
	assert.Equal(t, "exit", h.Spec.Name, "got hint")
	assert.Equal(t, "exit(rdi)", h.Spec.ShortLabel, "got hint")

	writeSrc := "mov rax, 1\nsyscall\n"
	hints = lang.AnalyzeSyscalls(writeSrc, lang.SyntaxIntel, "")
	if assert.Len(t, hints, 1, "write hint") {
		assert.Equal(t, "write(rdi, rsi, rdx)", hints[0].Spec.ShortLabel, "write hint")
	}

	readSrc := "xor eax, eax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(readSrc, lang.SyntaxIntel, "")
	if assert.Len(t, hints, 1, "read hint") {
		assert.Equal(t, "read", hints[0].Spec.Name, "read hint")
		assert.Equal(t, 0, hints[0].Spec.Number, "read hint")
	}

	equSrc := "SYS_EXIT equ 60\nmov eax, SYS_EXIT\nsyscall\n"
	hints = lang.AnalyzeSyscalls(equSrc, lang.SyntaxIntel, "")
	if assert.Len(t, hints, 1, "equ hint") {
		assert.Equal(t, "exit", hints[0].Spec.Name, "equ hint")
	}

	clobberSrc := "mov eax, 60\ncall helper\nsyscall\n"
	assert.Empty(t, lang.AnalyzeSyscalls(clobberSrc, lang.SyntaxIntel, ""), "expected no hint after call clobber")

	for _, instr := range []string{"cpuid", "rdtsc", "rdtscp"} {
		src := "mov eax, 60\n" + instr + "\nsyscall\n"
		assert.Empty(t, lang.AnalyzeSyscalls(src, lang.SyntaxIntel, ""), "expected no hint after %s clobber", instr)
	}

	labelSrc := "mov eax, 60\nlabel:\nsyscall\n"
	assert.Empty(t, lang.AnalyzeSyscalls(labelSrc, lang.SyntaxIntel, ""), "expected no hint across label boundary")
}

func TestAnalyzeSyscallsATT(t *testing.T) {
	t.Parallel()

	src := `movl $60, %eax
xorl %edi, %edi
syscall
`
	hints := lang.AnalyzeSyscalls(src, lang.SyntaxATT, "")
	require.Len(t, hints, 1, "ATT exit hint")
	require.Equal(t, "exit", hints[0].Spec.Name, "ATT exit hint")
	require.Equal(t, "exit(rdi)", hints[0].Spec.ShortLabel, "ATT exit hint")

	writeSrc := "movq $1, %rax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(writeSrc, lang.SyntaxATT, "")
	if assert.Len(t, hints, 1, "ATT write hint") {
		assert.Equal(t, "write(rdi, rsi, rdx)", hints[0].Spec.ShortLabel, "ATT write hint")
	}

	equSrc := ".equ SYS_WRITE, 1\nmovq $SYS_WRITE, %rax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(equSrc, lang.SyntaxATT, "")
	if assert.Len(t, hints, 1, "ATT equ hint") {
		assert.Equal(t, "write", hints[0].Spec.Name, "ATT equ hint")
	}

	readSrc := "xorl %eax, %eax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(readSrc, lang.SyntaxATT, "")
	if assert.Len(t, hints, 1, "ATT read hint") {
		assert.Equal(t, "read", hints[0].Spec.Name, "ATT read hint")
		assert.Equal(t, 0, hints[0].Spec.Number, "ATT read hint")
	}
}

func TestAnalyzeSyscallsFindsConstantsDefinedLater(t *testing.T) {
	src := "bogus rax\n mov rax, SYS_exit\n syscall\n mov ebx, 1\n syscall\n" +
		" xor eax, eax\n push rbx\n syscall\n SYS_exit equ 60\n"
	hints := lang.AnalyzeSyscalls(src, lang.SyntaxIntel, "nasm")
	require.Len(t, hints, 2)
	assert.Equal(t, 60, hints[0].Spec.Number)
	assert.Equal(t, 0, hints[1].Spec.Number)
}

func TestAnalyzeSyscallsForgetsRAXAtEveryConditionalJumpSpelling(t *testing.T) {
	t.Parallel()

	for _, jump := range []string{"jc", "jnbe", "jnle", "jna"} {
		src := "mov eax, 60\n" + jump + " done\nsyscall\ndone:\n"
		for _, hint := range lang.AnalyzeSyscalls(src, lang.SyntaxIntel, "nasm") {
			assert.NotEqual(t, 60, hint.Spec.Number, jump)
		}
	}
	hints := lang.AnalyzeSyscalls("mov eax, 60\nsyscall\n", lang.SyntaxIntel, "nasm")
	require.Len(t, hints, 1)
	assert.Equal(t, 60, hints[0].Spec.Number)
}
