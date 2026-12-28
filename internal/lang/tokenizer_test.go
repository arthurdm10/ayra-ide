package lang_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

type expectedToken struct {
	text string
	kind lang.TokenKind
}

func assertTokens(t *testing.T, src string, want []expectedToken) {
	t.Helper()

	got := lang.TokenizeX86(src, "")
	runes := []rune(src)

	// Verify structural invariants: in-bounds, non-empty, non-overlapping, ordered.
	prevEnd := 0
	for i, tok := range got {
		require.GreaterOrEqual(t, tok.Start, 0, "token[%d]", i)
		require.LessOrEqual(t, tok.End, len(runes), "token[%d]", i)
		require.Less(t, tok.Start, tok.End, "token[%d]", i)
		require.GreaterOrEqual(t, tok.Start, prevEnd, "token[%d] = %+v overlaps previous end", i, tok)
		prevEnd = tok.End
	}

	if len(got) != len(want) {
		var gotDesc []expectedToken
		for _, tok := range got {
			gotDesc = append(gotDesc, expectedToken{
				text: string(runes[tok.Start:tok.End]),
				kind: tok.Kind,
			})
		}
		require.FailNow(t, fmt.Sprintf("token count mismatch: got %d (%+v), want %d (%+v)", len(got), gotDesc, len(want), want))
	}

	for i, tok := range got {
		gotText := string(runes[tok.Start:tok.End])
		assert.Equal(t, want[i].text, gotText, "token[%d]: got (%q, kind=%d) at [%d:%d], want (%q, kind=%d)", i, gotText, tok.Kind, tok.Start, tok.End, want[i].text, want[i].kind)
		assert.Equal(t, want[i].kind, tok.Kind, "token[%d]: got (%q, kind=%d) at [%d:%d], want (%q, kind=%d)", i, gotText, tok.Kind, tok.Start, tok.End, want[i].text, want[i].kind)
	}
}

func TestTokenizeX86_Empty(t *testing.T) {
	got := lang.TokenizeX86("", "")
	require.Empty(t, got, "TokenizeX86(%q) returned %d tokens, want 0", "", len(got))
}

func TestTokenizeX86_IntelSyntax(t *testing.T) {
	src := `.intel_syntax noprefix
.section .data
msg:
    db "hello \"asm\"\n", 0
# hash comment
// slash comment
.section .text
.global _start
_start:
.sum_loop:
    mov rax, 0x10 ; set rax
    mov rbx, qword ptr [rbp - 8]
    addps xmm0, xmm1
    vmovaps ymm1, ymm2
    vaddps zmm0, zmm1, zmm31
    mov rcx, 0b1010
    mov rdx, 1_000
    mov sil, 'A'
    syscall
`

	want := []expectedToken{
		{".intel_syntax", lang.TokenDirective},
		{"noprefix", lang.TokenDirective},
		{".section", lang.TokenDirective},
		{".data", lang.TokenDirective},
		{"msg:", lang.TokenLabel},
		{"db", lang.TokenDirective},
		{`"hello \"asm\"\n"`, lang.TokenString},
		{"0", lang.TokenNumber},
		{"# hash comment", lang.TokenComment},
		{"// slash comment", lang.TokenComment},
		{".section", lang.TokenDirective},
		{".text", lang.TokenDirective},
		{".global", lang.TokenDirective},
		{"_start:", lang.TokenLabel},
		{".sum_loop:", lang.TokenLabel},
		{"mov", lang.TokenMnemonic},
		{"rax", lang.TokenRegister},
		{"0x10", lang.TokenNumber},
		{"; set rax", lang.TokenComment},
		{"mov", lang.TokenMnemonic},
		{"rbx", lang.TokenRegister},
		{"qword", lang.TokenDirective},
		{"ptr", lang.TokenDirective},
		{"rbp", lang.TokenRegister},
		{"8", lang.TokenNumber},
		{"addps", lang.TokenMnemonic},
		{"xmm0", lang.TokenRegister},
		{"xmm1", lang.TokenRegister},
		{"vmovaps", lang.TokenMnemonic},
		{"ymm1", lang.TokenRegister},
		{"ymm2", lang.TokenRegister},
		{"vaddps", lang.TokenMnemonic},
		{"zmm0", lang.TokenRegister},
		{"zmm1", lang.TokenRegister},
		{"zmm31", lang.TokenRegister},
		{"mov", lang.TokenMnemonic},
		{"rcx", lang.TokenRegister},
		{"0b1010", lang.TokenNumber},
		{"mov", lang.TokenMnemonic},
		{"rdx", lang.TokenRegister},
		{"1_000", lang.TokenNumber},
		{"mov", lang.TokenMnemonic},
		{"sil", lang.TokenRegister},
		{"'A'", lang.TokenString},
		{"syscall", lang.TokenUnusualMnemonic},
	}

	assertTokens(t, src, want)
}

func TestTokenizeX86_ATTSyntax(t *testing.T) {
	src := `.text
.globl main
main:
    pushq %rbp
    movq %rbx, %rcx
    addq $0x20, %rax
    subl $42, %esp
    movb $1, %al
    addw %bx, %cx
    cmpq %r8, %r15
    leaq (%rip), %rdi
    popq %rbp
    retq
`

	want := []expectedToken{
		{".text", lang.TokenDirective},
		{".globl", lang.TokenDirective},
		{"main:", lang.TokenLabel},
		{"pushq", lang.TokenMnemonic},
		{"%rbp", lang.TokenRegister},
		{"movq", lang.TokenMnemonic},
		{"%rbx", lang.TokenRegister},
		{"%rcx", lang.TokenRegister},
		{"addq", lang.TokenMnemonic},
		{"$0x20", lang.TokenNumber},
		{"%rax", lang.TokenRegister},
		{"subl", lang.TokenMnemonic},
		{"$42", lang.TokenNumber},
		{"%esp", lang.TokenRegister},
		{"movb", lang.TokenMnemonic},
		{"$1", lang.TokenNumber},
		{"%al", lang.TokenRegister},
		{"addw", lang.TokenMnemonic},
		{"%bx", lang.TokenRegister},
		{"%cx", lang.TokenRegister},
		{"cmpq", lang.TokenMnemonic},
		{"%r8", lang.TokenRegister},
		{"%r15", lang.TokenRegister},
		{"leaq", lang.TokenMnemonic},
		{"%rip", lang.TokenRegister},
		{"%rdi", lang.TokenRegister},
		{"popq", lang.TokenMnemonic},
		{"%rbp", lang.TokenRegister},
		{"retq", lang.TokenMnemonic},
	}

	assertTokens(t, src, want)
}

func TestTokenizeX86_UTF8RuneOffsets(t *testing.T) {
	// Multi-byte UTF-8 characters appear in both string literal and comment,
	// followed by normal assembly tokens whose rune offsets must not drift.
	src := "db \"héllo 世界 🚀\" ; café 日本語\nmov rax, 42\n"
	runes := []rune(src)

	want := []expectedToken{
		{"db", lang.TokenDirective},
		{"\"héllo 世界 🚀\"", lang.TokenString},
		{"; café 日本語", lang.TokenComment},
		{"mov", lang.TokenMnemonic},
		{"rax", lang.TokenRegister},
		{"42", lang.TokenNumber},
	}

	assertTokens(t, src, want)

	// Explicitly verify rune offsets for tokens after multi-byte sequences.
	got := lang.TokenizeX86(src, "")
	// Line 1: `db "héllo 世界 🚀" ; café 日本語\n`
	// Count runes before "mov":
	wantMovStart := len([]rune("db \"héllo 世界 🚀\" ; café 日本語\n"))
	movTok := got[3]
	require.Equal(t, wantMovStart, movTok.Start, "mov token rune range = [%d:%d], want [%d:%d] (total runes=%d, total bytes=%d)", movTok.Start, movTok.End, wantMovStart, wantMovStart+3, len(runes), len(src))
	require.Equal(t, wantMovStart+3, movTok.End, "mov token rune range = [%d:%d], want [%d:%d] (total runes=%d, total bytes=%d)", movTok.Start, movTok.End, wantMovStart, wantMovStart+3, len(runes), len(src))
	require.Equal(t, "mov", string(runes[movTok.Start:movTok.End]), "runes[%d:%d]", movTok.Start, movTok.End)
}

func TestTokenizeX86_EdgeCases(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []expectedToken
	}{
		{
			name: "uppercase intel mnemonics and registers",
			src:  "MOV RAX, EAX\nADD R15D, R8W",
			want: []expectedToken{
				{"MOV", lang.TokenMnemonic},
				{"RAX", lang.TokenRegister},
				{"EAX", lang.TokenRegister},
				{"ADD", lang.TokenMnemonic},
				{"R15D", lang.TokenRegister},
				{"R8W", lang.TokenRegister},
			},
		},
		{
			name: "unterminated string stops at newline",
			src:  "db \"unterminated\nmov rax, 1",
			want: []expectedToken{
				{"db", lang.TokenDirective},
				{"\"unterminated", lang.TokenString},
				{"mov", lang.TokenMnemonic},
				{"rax", lang.TokenRegister},
				{"1", lang.TokenNumber},
			},
		},
		{
			name: "unterminated string ending in backslash before newline",
			src:  "db \"trailing\\\nmov rax, 1",
			want: []expectedToken{
				{"db", lang.TokenDirective},
				{"\"trailing\\", lang.TokenString},
				{"mov", lang.TokenMnemonic},
				{"rax", lang.TokenRegister},
				{"1", lang.TokenNumber},
			},
		},
		{
			name: "escaped single quote in char literal",
			src:  "mov al, '\\''",
			want: []expectedToken{
				{"mov", lang.TokenMnemonic},
				{"al", lang.TokenRegister},
				{"'\\''", lang.TokenString},
			},
		},
		{
			name: "unknown percent register and dollar symbol ignored",
			src:  "movq $sym, %notareg\nlen equ $ - msg",
			want: []expectedToken{
				{"movq", lang.TokenMnemonic},
				{"equ", lang.TokenDirective},
			},
		},
		{
			name: "standalone dot is not directive",
			src:  ".equ len, . - msg",
			want: []expectedToken{
				{".equ", lang.TokenDirective},
			},
		},
		{
			name: "nasm directives and memory size keywords",
			src:  "section .bss\ndefault rel\nbits 64\nbuf: resb 64\ntimes 4 dq 0\nmov byte ptr [rdi], 0xff",
			want: []expectedToken{
				{"section", lang.TokenDirective},
				{".bss", lang.TokenDirective},
				{"default", lang.TokenDirective},
				{"rel", lang.TokenDirective},
				{"bits", lang.TokenDirective},
				{"64", lang.TokenNumber},
				{"buf:", lang.TokenLabel},
				{"resb", lang.TokenDirective},
				{"64", lang.TokenNumber},
				{"times", lang.TokenDirective},
				{"4", lang.TokenNumber},
				{"dq", lang.TokenDirective},
				{"0", lang.TokenNumber},
				{"mov", lang.TokenMnemonic},
				{"byte", lang.TokenDirective},
				{"ptr", lang.TokenDirective},
				{"rdi", lang.TokenRegister},
				{"0xff", lang.TokenNumber},
			},
		},
		{
			name: "8-bit and 16-bit GPRs plus eip",
			src:  "mov ah, bl\nmov spl, bpl\nmov dil, r12b\nmov ax, sp\nlea eax, [eip]",
			want: []expectedToken{
				{"mov", lang.TokenMnemonic},
				{"ah", lang.TokenRegister},
				{"bl", lang.TokenRegister},
				{"mov", lang.TokenMnemonic},
				{"spl", lang.TokenRegister},
				{"bpl", lang.TokenRegister},
				{"mov", lang.TokenMnemonic},
				{"dil", lang.TokenRegister},
				{"r12b", lang.TokenRegister},
				{"mov", lang.TokenMnemonic},
				{"ax", lang.TokenRegister},
				{"sp", lang.TokenRegister},
				{"lea", lang.TokenMnemonic},
				{"eax", lang.TokenRegister},
				{"eip", lang.TokenRegister},
			},
		},
		{
			name: "floating-point directive and non-directive dot tokens",
			src:  ".double 3.14\n.14\n..",
			want: []expectedToken{
				{".double", lang.TokenDirective},
				{"3.14", lang.TokenNumber},
			},
		},
		{
			name: "label guards for percent register and bare dot",
			src:  "%rax: .:\n%fs:0x28",
			want: []expectedToken{
				{"%rax", lang.TokenRegister},
				{"%fs", lang.TokenRegister},
				{"0x28", lang.TokenNumber},
			},
		},
		{
			name: "negative and restricted AT&T size suffixes",
			src:  "nopq\nretl\nsyscallq\nbtb\nbswapw\nleab\npushb\npopb\ncmoveb\nbswapb\nbswapl\nbswapq\nbtw\nbtl\nbtq\ncmoveq",
			want: []expectedToken{
				{"bswapl", lang.TokenMnemonic},
				{"bswapq", lang.TokenMnemonic},
				{"btw", lang.TokenMnemonic},
				{"btl", lang.TokenMnemonic},
				{"btq", lang.TokenMnemonic},
				{"cmoveq", lang.TokenMnemonic},
			},
		},
		{
			name: "dollar sign at EOF",
			src:  "mov rax, $",
			want: []expectedToken{
				{"mov", lang.TokenMnemonic},
				{"rax", lang.TokenRegister},
			},
		},
		{
			name: "invalid UTF-8 bytes standalone",
			src:  "\xff",
			want: nil,
		},
		{
			name: "invalid UTF-8 bytes in comment preserves following rune offsets",
			src:  "; \x80\nmov rax, 1",
			want: []expectedToken{
				{"; \uFFFD", lang.TokenComment},
				{"mov", lang.TokenMnemonic},
				{"rax", lang.TokenRegister},
				{"1", lang.TokenNumber},
			},
		},
		{
			name: "invalid UTF-8 bytes inside string literal",
			src:  "\"\xff\"",
			want: []expectedToken{
				{"\"\uFFFD\"", lang.TokenString},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertTokens(t, tc.src, tc.want)
		})
	}
}

func TestTokenizeX86_UnusualAndModernISA(t *testing.T) {
	t.Parallel()

	src := "syscall\ncpuid\nrdtsc\nud2\nhlt\nin al, dx\nout dx, al\nvmcall\naesenc\nsha1msg1\nvpternlogd\npush2\nkmovw\nk0 k7 r16 r31d %r20"
	want := []expectedToken{
		{"syscall", lang.TokenUnusualMnemonic},
		{"cpuid", lang.TokenUnusualMnemonic},
		{"rdtsc", lang.TokenUnusualMnemonic},
		{"ud2", lang.TokenUnusualMnemonic},
		{"hlt", lang.TokenUnusualMnemonic},
		{"in", lang.TokenUnusualMnemonic},
		{"al", lang.TokenRegister},
		{"dx", lang.TokenRegister},
		{"out", lang.TokenUnusualMnemonic},
		{"dx", lang.TokenRegister},
		{"al", lang.TokenRegister},
		{"vmcall", lang.TokenUnusualMnemonic},
		{"aesenc", lang.TokenMnemonic},
		{"sha1msg1", lang.TokenMnemonic},
		{"vpternlogd", lang.TokenMnemonic},
		{"push2", lang.TokenMnemonic},
		{"kmovw", lang.TokenMnemonic},
		{"k0", lang.TokenRegister},
		{"k7", lang.TokenRegister},
		{"r16", lang.TokenRegister},
		{"r31d", lang.TokenRegister},
		{"%r20", lang.TokenRegister},
	}
	assertTokens(t, src, want)
}
