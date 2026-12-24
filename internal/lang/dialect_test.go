package lang

import "testing"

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
			if got := DetectSyntaxFlavor(tt.src, tt.assembler); got != tt.want {
				t.Errorf("DetectSyntaxFlavor(%q, %q) = %q, want %q", tt.src, tt.assembler, got, tt.want)
			}
		})
	}
}
