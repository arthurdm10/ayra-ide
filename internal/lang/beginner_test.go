package lang

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func beginnerMistakesFor(docID, src string) []Mistake {
	idx := BuildWorkspaceIndex(map[string]string{docID: src}, []string{docID}, "")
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
			name:  "label between a syscall of unknown number and read",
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
			require.Len(t, got, len(tc.want), "got %+v, want %+v", got, tc.want)
			for i := range tc.want {
				assert.Equal(t, tc.want[i].Line, got[i].Line, "mistake[%d]", i)
				assert.Equal(t, tc.want[i].Message, got[i].Message, "mistake[%d]", i)
			}
		})
	}
}

// The clobber warning goes on past conditional jumps and labels only where the
// code after them is certain to run with the overwritten registers.
func TestBeginnerMistakesPastJumpsAndLabels(t *testing.T) {
	t.Parallel()
	const write = "_start:\n mov eax, 1\n syscall\n"
	for _, tt := range []struct {
		name, src string
		want      []int // lines
	}{
		{"not taken jump", write + " test rax, rax\n js fail\n mov rdi, rcx\n", []int{6}},
		{"not taken jump, unknown call", " syscall\n js fail\n mov rdi, rcx\n", []int{3}},
		{"jump taken", write + " jmp next\n mov rdi, rcx\n", nil},
		{"label after a call that returns", write + "next:\n mov rdi, rcx\n", []int{5}},
		{"label after a jump", write + " js fail\nnext:\n mov rdi, rcx\n", []int{6}},
		{"counter of an outer loop", "_start:\n mov ecx, 3\nagain:\n mov eax, 1\n syscall\nnext:\n loop again\n", []int{7}},
		{"written before the label", write + " mov ecx, 1\nnext:\n mov rdi, rcx\n", nil},
		{"jump after a label", write + "next:\n test rbx, rbx\n jz done\n mov rdi, rcx\n", nil},
		{"exit", "_start:\n mov eax, 60\n syscall\nf:\n mov rax, rcx\n", nil},
		{"exit_group", "_start:\n mov eax, 231\n syscall\nf:\n mov rax, rcx\n", nil},
		{"execve", "_start:\n mov eax, 59\n syscall\nf:\n mov rax, rcx\n", nil},
		{"unknown number", "_start:\n mov eax, ebx\n syscall\nf:\n mov rax, rcx\n", nil},
		{"macro may set the number", "_start:\n mov eax, 1\n leave_program\n syscall\nf:\n mov rax, rcx\n", nil},
		{"include may set the number", "_start:\n mov eax, 1\n%include \"a.inc\"\n syscall\nf:\n mov rax, rcx\n", nil},
		{"condition may choose the number", "_start:\n mov eax, 60\n%ifdef A\n mov eax, 1\n%endif\n syscall\nf:\n mov rax, rcx\n", nil},
		{"other branch of a condition", "%ifdef A\n syscall\n%else\n mov rax, rcx\n%endif\n", nil},
		{"shift count", write + " mov cl, 4\n shl rax, cl\n", nil},
		{"flag", write + " setz cl\n movzx ecx, cl\n", nil},
		{"cpuid", write + " cpuid\n mov edi, ecx\n", nil},
		{"three-operand imul", write + " imul rcx, rax, 8\n mov rdi, rcx\n", nil},
		{"imul that reads it", write + " imul rdi, rcx, 8\n", []int{4}},
		{"popcnt", write + " popcnt rcx, rax\n", nil},
	} {
		var got []int
		for _, m := range beginnerMistakesFor("a.asm", tt.src+" ret\n") {
			assert.Equal(t, clobberMistakeMsg, m.Message, tt.name)
			got = append(got, m.Line)
		}
		assert.Equal(t, tt.want, got, tt.name)
	}
}

func TestBeginnerMistakesInIncludedIntelSource(t *testing.T) {
	t.Parallel()
	for _, docID := range []string{"io.s", "io.inc"} {
		assert.Empty(t, beginnerMistakesFor(docID, " syscall\n movzx ecx, byte ptr [rsp]\n ret\n"), docID)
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
	require.Len(t, got, 2)
	require.Equal(t, 5, got[0].Line)
	require.Equal(t, 6, got[1].Line)
}

// TestCodeAndCommentOfALine: what GAS 2.47 was seen to read from each AT&T line,
// and NASM strings, which can be longer than a character.
func TestCodeAndCommentOfALine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		rules         dialect
		code, comment string
	}{
		{dialectGAS, "movb $'a, %al ", "# it's"},
		{dialectGAS, "movb $'a', %al ", "# it's"},
		{dialectGAS, `movb $'\n, %al `, "# c"},
		{dialectGAS, `movb $'\\, %al `, "# c"},
		{dialectGAS, `movb $'\\', %al `, "# c"},
		{dialectGAS, `movb $'\', %al `, "# c"},
		{dialectGAS, `movb $'\'', %al `, "# c"},
		{dialectGAS, "movb $'', %al ", "# c"},
		{dialectGAS, "movb $''', %al ", "# c"},
		{dialectGAS, "movb $' , %al ", "# c"},
		{dialectGAS, "movb $'#, %al ", "# c"},
		{dialectGAS, "movb $'#', %al ", "# c"},
		{dialectGAS, "movb $';, %al ", "# c"},
		{dialectGAS, "movb $'\", %al ", `# "`},
		{dialectGAS, "movb $'a+'b, %al ", "# c"},
		{dialectGAS, `.ascii "it's # \" 'x" `, "# c"},
		{dialectNASM, "db 'hello; world', 'it' ", "; c"},
		{dialectNASM, "db 'a;b' ", "; c"},
		{dialectNASM, `db 'C:\', 0 `, "; c"},
		{dialectNASM, "db `a\\`;b` ", "; c"},
		{dialectNeutral, "db 'hello; world' ", "; c"},
		{dialectNeutral, `mov al, '\'' `, "; c"},
	}
	for _, tt := range tests {
		for ln := range codeLines(tt.rules, tt.code+tt.comment) {
			if assert.Len(t, ln.stmts, 1, "codeLines(%v, %q)", tt.rules, tt.code+tt.comment) {
				assert.Equal(t, tt.code, ln.stmts[0].code, "codeLines(%v, %q)", tt.rules, tt.code+tt.comment)
				assert.Equal(t, tt.comment, ln.comment, "codeLines(%v, %q)", tt.rules, tt.code+tt.comment)
			}
		}
	}
	// The assembler decides; the extension only counts without a known one.
	for _, tt := range []struct {
		assembler, name string
		want            dialect
	}{
		{"", "a.s", dialectGAS},
		{"", "a.S", dialectGAS},
		{"", "a.asm", dialectNASM},
		{"", "a.nasm", dialectNASM},
		{"", "a.inc", dialectNeutral},
		{"", "", dialectNeutral},
		{"masm", "a.asm", dialectNASM},
		{"nasm", "a.s", dialectNASM},
		{" NASM ", "a.inc", dialectNASM},
		{"gas", "a.asm", dialectGAS},
		{"gas", "a.inc", dialectGAS},
		{"clang", "a.asm", dialectGAS},
	} {
		assert.Equal(t, tt.want, dialectOf(tt.assembler, tt.name), "dialectOf(%q, %q)", tt.assembler, tt.name)
	}
}

func TestSplitOperands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in    string
		rules dialect
		want  []string
	}{
		{in: " "},
		{in: "rax, [rbx + (rcx, 2)], 1", want: []string{"rax", "[rbx + (rcx, 2)]", "1"}},
		{in: "$'(', %rcx", want: []string{"$'('", "%rcx"}},
		{in: "[rbx+']'], ','", want: []string{"[rbx+']']", "','"}},
		{in: `"a,\"[", rcx`, want: []string{`"a,\"["`, "rcx"}},
		{in: `'\'', '[', rcx`, want: []string{`'\''`, "'['", "rcx"}},
		{in: `'\', '[', rcx`, rules: dialectNASM, want: []string{`'\'`, "'['", "rcx"}},
		{in: "`\\`,`, rcx", rules: dialectNASM, want: []string{"`\\`,`", "rcx"}},
		// GAS needs no closing quote after a character.
		{in: "$'a, %rcx", rules: dialectGAS, want: []string{"$'a", "%rcx"}},
		{in: "$'é, (%rcx), %rax", rules: dialectGAS, want: []string{"$'é", "(%rcx)", "%rax"}},
	}
	for _, tt := range tests {
		got := splitOperands(tt.in, tt.rules)
		assert.True(t, slices.Equal(got, tt.want), "splitOperands(%q, %v) = %q, want %q", tt.in, tt.rules, got, tt.want)
	}
}
