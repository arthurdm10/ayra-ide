package lang

import (
	"slices"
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
			name:  "att bracket in a literal before a write",
			docID: "main.s",
			src:   ".section .text\n_start:\n    syscall\n    movq $'(', %rcx\n    movq %rcx, %rax\n    jmp _start\n",
		},
		{
			name:  "att escaped quote and bracket in literals before a write",
			docID: "main.s",
			src:   ".section .text\n_start:\n    syscall\n    movq $'\\''+'[', %rcx\n    movq %rcx, %rax\n    jmp _start\n",
		},
		{
			name:  "att literal without a closing quote before a write",
			docID: "main.s",
			src:   ".section .text\n_start:\n    syscall\n    movq $'a, %rcx\n    movq %rcx, %rax\n    jmp _start\n",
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

// TestSplitCodeAndComment: what GAS 2.47 was seen to read from each AT&T line,
// and NASM strings, which can be longer than a character.
func TestSplitCodeAndComment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		rules         quoteRules
		code, comment string
	}{
		{quotesGAS, "movb $'a, %al ", "# it's"},
		{quotesGAS, "movb $'a', %al ", "# it's"},
		{quotesGAS, `movb $'\n, %al `, "# c"},
		{quotesGAS, `movb $'\\, %al `, "# c"},
		{quotesGAS, `movb $'\\', %al `, "# c"},
		{quotesGAS, `movb $'\', %al `, "# c"},
		{quotesGAS, `movb $'\'', %al `, "# c"},
		{quotesGAS, "movb $'', %al ", "# c"},
		{quotesGAS, "movb $''', %al ", "# c"},
		{quotesGAS, "movb $' , %al ", "# c"},
		{quotesGAS, "movb $'#, %al ", "# c"},
		{quotesGAS, "movb $'#', %al ", "# c"},
		{quotesGAS, "movb $';, %al ", "# c"},
		{quotesGAS, "movb $'\", %al ", `# "`},
		{quotesGAS, "movb $'a+'b, %al ", "# c"},
		{quotesGAS, `.ascii "it's # \" 'x" `, "# c"},
		{quotesNASM, "db 'hello; world', 'it' ", "; c"},
		{quotesNASM, "db 'a;b' ", "; c"},
		{quotesNASM, `db 'C:\', 0 `, "; c"},
		{quotesNASM, "db `a\\`;b` ", "; c"},
		{quotesNeutral, "db 'hello; world' ", "; c"},
		{quotesNeutral, `mov al, '\'' `, "; c"},
	}
	for _, tt := range tests {
		code, comment := splitCodeAndComment(tt.code+tt.comment, tt.rules)
		if code != tt.code || comment != cleanCommentText(tt.comment) {
			t.Errorf("splitCodeAndComment(%q, %v) = %q, %q, want %q", tt.code+tt.comment, tt.rules, code, comment, tt.code)
		}
	}
	for name, want := range map[string]quoteRules{"a.s": quotesGAS, "a.S": quotesGAS, "a.asm": quotesNASM, "a.inc": quotesNeutral, "": quotesNeutral} {
		if got := quoteRulesOf(name); got != want {
			t.Errorf("quoteRulesOf(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSplitOperands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in    string
		rules quoteRules
		want  []string
	}{
		{in: " "},
		{in: "rax, [rbx + (rcx, 2)], 1", want: []string{"rax", "[rbx + (rcx, 2)]", "1"}},
		{in: "$'(', %rcx", want: []string{"$'('", "%rcx"}},
		{in: "[rbx+']'], ','", want: []string{"[rbx+']']", "','"}},
		{in: `"a,\"[", rcx`, want: []string{`"a,\"["`, "rcx"}},
		{in: `'\'', '[', rcx`, want: []string{`'\''`, "'['", "rcx"}},
		{in: `'\', '[', rcx`, rules: quotesNASM, want: []string{`'\'`, "'['", "rcx"}},
		{in: "`\\`,`, rcx", rules: quotesNASM, want: []string{"`\\`,`", "rcx"}},
		// GAS needs no closing quote after a character.
		{in: "$'a, %rcx", rules: quotesGAS, want: []string{"$'a", "%rcx"}},
		{in: "$'é, (%rcx), %rax", rules: quotesGAS, want: []string{"$'é", "(%rcx)", "%rax"}},
	}
	for _, tt := range tests {
		if got := splitOperands(tt.in, tt.rules); !slices.Equal(got, tt.want) {
			t.Errorf("splitOperands(%q, %v) = %q, want %q", tt.in, tt.rules, got, tt.want)
		}
	}
}
