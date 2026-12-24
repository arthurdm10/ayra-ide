package lang_test

import (
	"testing"

	"asm-ide/internal/lang"
)

func TestAnalyzeSyscallsIntel(t *testing.T) {
	t.Parallel()

	src := `mov eax, 60
mov rdi, 0
syscall
`
	hints := lang.AnalyzeSyscalls(src, lang.SyntaxIntel, "")
	if len(hints) != 1 {
		t.Fatalf("got %d hints, want 1 (%+v)", len(hints), hints)
	}
	h := hints[0]
	if h.SyscallLine != 3 || h.LoadLine != 1 || h.Spec.Name != "exit" || h.Spec.ShortLabel != "exit(rdi)" {
		t.Errorf("got hint %+v, want syscall line 3, load line 1, exit(rdi)", h)
	}

	writeSrc := "mov rax, 1\nsyscall\n"
	hints = lang.AnalyzeSyscalls(writeSrc, lang.SyntaxIntel, "")
	if len(hints) != 1 || hints[0].Spec.ShortLabel != "write(rdi, rsi, rdx)" {
		t.Errorf("write hint = %+v, want write(rdi, rsi, rdx)", hints)
	}

	readSrc := "xor eax, eax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(readSrc, lang.SyntaxIntel, "")
	if len(hints) != 1 || hints[0].Spec.Name != "read" || hints[0].Spec.Number != 0 {
		t.Errorf("read hint = %+v, want read (0)", hints)
	}

	equSrc := "SYS_EXIT equ 60\nmov eax, SYS_EXIT\nsyscall\n"
	hints = lang.AnalyzeSyscalls(equSrc, lang.SyntaxIntel, "")
	if len(hints) != 1 || hints[0].Spec.Name != "exit" {
		t.Errorf("equ hint = %+v, want exit", hints)
	}

	clobberSrc := "mov eax, 60\ncall helper\nsyscall\n"
	if got := lang.AnalyzeSyscalls(clobberSrc, lang.SyntaxIntel, ""); len(got) != 0 {
		t.Errorf("expected no hint after call clobber, got %+v", got)
	}

	for _, instr := range []string{"cpuid", "rdtsc", "rdtscp"} {
		src := "mov eax, 60\n" + instr + "\nsyscall\n"
		if got := lang.AnalyzeSyscalls(src, lang.SyntaxIntel, ""); len(got) != 0 {
			t.Errorf("expected no hint after %s clobber, got %+v", instr, got)
		}
	}

	labelSrc := "mov eax, 60\nlabel:\nsyscall\n"
	if got := lang.AnalyzeSyscalls(labelSrc, lang.SyntaxIntel, ""); len(got) != 0 {
		t.Errorf("expected no hint across label boundary, got %+v", got)
	}
}

func TestAnalyzeSyscallsATT(t *testing.T) {
	t.Parallel()

	src := `movl $60, %eax
xorl %edi, %edi
syscall
`
	hints := lang.AnalyzeSyscalls(src, lang.SyntaxATT, "")
	if len(hints) != 1 || hints[0].Spec.Name != "exit" || hints[0].Spec.ShortLabel != "exit(rdi)" {
		t.Fatalf("ATT exit hint = %+v, want exit(rdi)", hints)
	}

	writeSrc := "movq $1, %rax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(writeSrc, lang.SyntaxATT, "")
	if len(hints) != 1 || hints[0].Spec.ShortLabel != "write(rdi, rsi, rdx)" {
		t.Errorf("ATT write hint = %+v, want write(rdi, rsi, rdx)", hints)
	}

	equSrc := ".equ SYS_WRITE, 1\nmovq $SYS_WRITE, %rax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(equSrc, lang.SyntaxATT, "")
	if len(hints) != 1 || hints[0].Spec.Name != "write" {
		t.Errorf("ATT equ hint = %+v, want write", hints)
	}

	readSrc := "xorl %eax, %eax\nsyscall\n"
	hints = lang.AnalyzeSyscalls(readSrc, lang.SyntaxATT, "")
	if len(hints) != 1 || hints[0].Spec.Name != "read" || hints[0].Spec.Number != 0 {
		t.Errorf("ATT read hint = %+v, want read (0)", hints)
	}
}
