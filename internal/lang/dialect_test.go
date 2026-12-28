package lang

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDetectSyntaxFlavor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		src       string
		assembler string
		want      SyntaxFlavor
	}{
		{name: "nasm plain intel", src: "mov rax, 1\n", assembler: "nasm", want: SyntaxIntel},
		{name: "nasm ignores att markers", src: "movq $1, %rax\n", assembler: "nasm", want: SyntaxIntel},
		{name: "nasm ignores att directive", src: ".att_syntax prefix\nmovq $1, %rax\n", assembler: "nasm", want: SyntaxIntel},
		{name: "clang defaults to att", src: "mov rax, 1\n", assembler: "clang", want: SyntaxATT},
		{name: "clang intel directive", src: ".intel_syntax noprefix\nmov rax, 1\n", assembler: " Clang ", want: SyntaxIntel},
		{name: "nasm normalized case and space", src: "movq $1, %rax\n", assembler: "  NASM ", want: SyntaxIntel},
		{name: "gas intel_syntax noprefix", src: ".intel_syntax noprefix\nmov rax, 1\n", assembler: "gas", want: SyntaxIntel},
		{name: "gas intel_syntax uppercase", src: ".INTEL_SYNTAX noprefix\nmov rax, 1\n", assembler: "gas", want: SyntaxIntel},
		{name: "gas last directive wins att", src: ".intel_syntax noprefix\nmov rax, 1\n.att_syntax prefix\nmovq $1, %rax\n", assembler: "gas", want: SyntaxATT},
		{name: "gas last directive wins intel", src: ".att_syntax\nmovq $1, %rax\n.intel_syntax noprefix\nmov rax, 1\n", assembler: "gas", want: SyntaxIntel},
		{name: "gas directive in hash comment ignored", src: "# .intel_syntax noprefix\nmov rax, 1\n", assembler: "gas", want: SyntaxATT},
		{name: "gas directive in string ignored", src: "msg: .ascii \".intel_syntax noprefix\"\n", assembler: "gas", want: SyntaxATT},
		{name: "gas att instruction", src: "movq $1, %rax\n", assembler: "gas", want: SyntaxATT},
		{name: "gas normalized case and space", src: "mov rax, 1\n", assembler: "  GAS ", want: SyntaxATT},
		{name: "gas att_syntax uppercase after intel", src: ".intel_syntax noprefix\nmov rax, 1\n.ATT_SYNTAX prefix\n", assembler: "gas", want: SyntaxATT},
		{name: "gas directive in slash comment ignored", src: "// .intel_syntax noprefix\nmov rax, 1\n", assembler: "gas", want: SyntaxATT},
		{name: "gas empty source", src: "", assembler: "gas", want: SyntaxATT},
		{name: "gas default without markers", src: "mov rax, 1\n", assembler: "gas", want: SyntaxATT},
		{name: "unknown assembler intel", src: "mov rax, 1\n", assembler: "", want: SyntaxIntel},
		{name: "unknown assembler att markers", src: "movq $1, %rax\n", assembler: "", want: SyntaxATT},
		{name: "unknown assembler register marker only", src: "pushq %rbp\n", assembler: "fasm", want: SyntaxATT},
		{name: "unknown assembler immediate marker only", src: "push $8\n", assembler: "fasm", want: SyntaxATT},
		{name: "unknown assembler marker in comment ignored", src: "mov rax, 1 ; was movq $1, %rax\n", assembler: "", want: SyntaxIntel},
		{name: "unknown assembler intel directive", src: ".intel_syntax noprefix\nmov rax, 1\n", assembler: "", want: SyntaxIntel},
		{name: "unknown assembler empty", src: "", assembler: "", want: SyntaxIntel},
		{name: "multibyte runes before directive", src: "# héllo wörld ✓\n.intel_syntax noprefix\nmov rax, 1\n", assembler: "gas", want: SyntaxIntel},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, DetectSyntaxFlavor(tt.src, tt.assembler), "DetectSyntaxFlavor(%q, %q)", tt.src, tt.assembler)
		})
	}
}

// TestRenameFollowsAssembler renames the symbol at the start of src. The file
// extension suggests another dialect than the assembler, or none.
func TestRenameFollowsAssembler(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, assembler, docID, src, want string
	}{
		{
			"NASM string in .s", "nasm", "main.s",
			"msg: db 'say msg; bye', 0 ; greeting\nptr: dq 'a; b', msg\n",
			"new: db 'say msg; bye', 0 ; greeting\nptr: dq 'a; b', new\n",
		},
		{
			"GAS character in .inc", "gas", "lib.inc",
			"buf: .byte 0\nmovb $'a, buf(%rip)  # see buf\n",
			"new: .byte 0\nmovb $'a, new(%rip)  # see buf\n",
		},
		{
			"Clang character in .inc", "clang", "lib.inc",
			"buf: .byte 0\nmovb $'a, buf(%rip)  # see buf\n",
			"new: .byte 0\nmovb $'a, new(%rip)  # see buf\n",
		},
		{
			"GAS character in .asm", "gas", "main.asm",
			"buf: .byte 0\nmovb $'a, buf(%rip)  # see buf\n",
			"new: .byte 0\nmovb $'a, new(%rip)  # see buf\n",
		},
		{
			"GAS local label in .asm", "gas", "main.asm",
			".L1: jmp .L1\nnext: jmp .L1\n",
			".new: jmp .new\nnext: jmp .new\n",
		},
		{
			"NASM local label in .s", "nasm", "main.s",
			".l1: jmp .l1\nnext:\n.l1: jmp .l1\n",
			".new: jmp .new\nnext:\n.l1: jmp .l1\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			newName := "new"
			if tt.src[0] == '.' {
				newName = ".new"
			}
			idx := BuildWorkspaceIndex(map[string]string{tt.docID: tt.src}, nil, tt.assembler)
			_, edits, _, err := idx.RenameEdits(tt.docID, 0, newName)
			assert.NoError(t, err)
			assert.Equal(t, tt.want, edits[tt.docID])
		})
	}
}

func TestSourceFeaturesFollowAssembler(t *testing.T) {
	t.Parallel()

	const nasmSrc = "msg: db 'hello; world', 0 ; greeting\nptr: dq msg\n"
	syms := ExtractOutline("main.s", nasmSrc, "nasm")
	if assert.Len(t, syms, 2, "NASM outline of a .s file, want msg with the comment greeting, and ptr") {
		assert.Equal(t, "greeting", syms[0].Comment, "NASM outline of a .s file = %+v", syms)
		assert.Equal(t, "ptr", syms[1].Name, "NASM outline of a .s file = %+v", syms)
	}

	// "other" appears only in a comment, so it is unused.
	idx := BuildWorkspaceIndex(map[string]string{
		"lib.inc": "buf: .byte 0\nother: movb $'a, buf(%rip)  # see other\n",
	}, nil, "gas")
	got := idx.UnreferencedLabels("lib.inc")
	if assert.Len(t, got, 1, "GAS UnreferencedLabels of a .inc file") {
		assert.Equal(t, "other", got[0].Name, "GAS UnreferencedLabels of a .inc file")
	}
	_, refs := idx.FindReferences("lib.inc", 0)
	assert.Len(t, refs, 2, "GAS references to buf in a .inc file")

	assert.Len(t, ParseAnnotations("main.asm", "movb $'a, %al # ASSERT $al == 97\n", "gas"), 1, "GAS annotations of a .asm file")

	opts := FormatOptions{TabWidth: 4, SoftTabs: true, Assembler: "gas", DocID: "main.asm"}
	assert.Equal(t, "    movb    $'a, %al\n", FormatSource("    movb $'a,%al\n", opts), "GAS FormatSource of a .asm file")

	const exit = "movl $60, %eax\nmovb $'a, %bl # not, %al\nsyscall\n"
	assert.Len(t, AnalyzeSyscalls(exit, SyntaxATT, "gas"), 1, "AnalyzeSyscalls, want exit")
}

func TestLineHelpersFollowAssembler(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		assembler, code, comment string
		unclosed                 bool // whether code ends inside a literal
	}{
		{"gas", "movb $'a, ", "# c", false},
		{"clang", "movb $'a, ", "# c", false},
		{"nasm", "db 'abc; d", "", true},
		{"nasm", `db 'C:\', 0 `, "; c", false},
		{"", "movb $'a, # c", "", true},
	} {
		if assert.False(t, InComment(tt.code, tt.assembler), "%s: InComment does not see %q start after %q", tt.assembler, tt.comment, tt.code) {
			assert.Equal(t, tt.comment != "", InComment(tt.code+tt.comment, tt.assembler), "%s: InComment does not see %q start after %q", tt.assembler, tt.comment, tt.code)
		}
		assert.Equal(t, tt.unclosed, HasUnclosedQuote(tt.code, tt.assembler), "HasUnclosedQuote(%q, %q)", tt.code, tt.assembler)
	}
}

func TestSyntaxFlavorOfTokensFindsThemPastMultibyteText(t *testing.T) {
	for src, want := range map[string]SyntaxFlavor{
		"# ação 😀\n.intel_syntax noprefix\n":    SyntaxIntel,
		"# ação 😀\n.ATT_SYNTAX\n":               SyntaxATT,
		"# ação 😀\nmov %eax, %ebx\n":            SyntaxATT,
		"# é $1\nx: .ascii \"%\"\n mov $1, x\n": SyntaxATT,
		"# é $1\n mov eax, 1\n":                 SyntaxIntel,
	} {
		assert.Equal(t, want, SyntaxFlavorOfTokens(TokenizeX86(src, ""), src, ""), "%q", src)
	}
}
