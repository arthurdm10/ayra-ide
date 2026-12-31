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
			name:  "ends in int3",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    int3\n",
			want:  []Mistake{{Line: 4, Message: pastEndMsg}},
		},
		{
			name:  "ends in int 3",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    int 3\n",
			want:  []Mistake{{Line: 4, Message: pastEndMsg}},
		},
		{
			name:  "ends in int $3",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    int $3\n",
			want:  []Mistake{{Line: 4, Message: pastEndMsg}},
		},
		{
			name:  "ends in int 0x3",
			docID: "main.s",
			src:   ".intel_syntax noprefix\n.section .text\n_start:\n    int 0x3\n",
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
			want:  []Mistake{{Line: 4, Message: int80MistakeMsg}},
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
		{"jump after a label", write + "next:\n test rbx, rbx\n jz done\n mov rdi, rcx\n", []int{7}},
		{"jump after a label that paths join at", write + "next:\n test rbx, rbx\n jz done\n mov rdi, rcx\n jmp next\n", nil},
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

// The clobber warning follows jumps to the labels of the source, and only those.
func TestBeginnerMistakesAlongJumps(t *testing.T) {
	t.Parallel()
	const write = "_start:\n mov eax, 1\n syscall\n" // lines 1 to 3
	for _, tt := range []struct {
		name, docID, src string
		want             []int // lines
	}{
		{"jump forward", "a.asm", write + " jmp on\n ret\non:\n mov rdi, rcx\n", []int{7}},
		{"short jump", "a.asm", write + " jmp short on\n ret\non:\n mov rdi, rcx\n", []int{7}},
		{"conditional jump taken", "a.asm", write + " js fail\n ret\nfail:\n mov rdi, r11\n", []int{7}},
		{"both ways, a mistake each", "a.asm", write + " js fail\n mov rdi, rcx\n ret\nfail:\n mov rdi, r11\n", []int{5, 8}},
		{"two ways to one read", "a.asm", write + " js on\non:\n mov rdi, rcx\n", []int{6}},
		{"back edge", "a.asm", "_start:\n mov ecx, 3\nagain:\n push rcx\n mov eax, 1\n syscall\n jmp again\n", []int{4}},
		{"conditional back edge", "a.asm", "_start:\nagain:\n cmp rcx, 3\n mov eax, 1\n syscall\n jnz again\n", []int{3}},
		{"overwritten on the way", "a.asm", write + " jmp on\non:\n mov ecx, 1\n mov rdi, rcx\n", nil},
		{"a read is told once", "a.asm", write + "again:\n dec rcx\n jnz again\n", []int{5}},
		{"loopne", "a.asm", write + " loopne _start\n", []int{4}},
		{"after a jump", "a.asm", write + " jmp out\n mov rdi, rcx\nout:\n", nil},
		{"after ret", "a.asm", write + " ret\n mov rdi, rcx\n", nil},
		{"call", "a.asm", write + " call f\n mov rdi, rcx\n", nil},
		{"read by a call", "a.asm", write + " call rcx\n", []int{4}},
		{"int", "a.asm", write + " int 0x80\n mov rdi, rcx\n", nil},
		{"indirect jump", "a.asm", write + " jmp rax\non:\n mov rdi, rcx\n", nil},
		{"indirect jump in AT&T", "a.s", "_start:\n movl $1, %eax\n syscall\n jmp *%rax\non:\n movq %rcx, %rdi\n", nil},
		{"unknown number", "a.asm", "_start:\n syscall\n jmp on\n ret\non:\n mov rdi, rcx\n", nil},
		{"exit, then a jump", "a.asm", "_start:\n mov eax, 60\n syscall\n jmp on\non:\n mov rdi, rcx\n", nil},
		{"straight after exit", "a.asm", "_start:\n mov eax, 60\n syscall\n mov rdi, rcx\n", nil},
		{"label defined twice", "a.asm", write + " jmp on\non:\n ret\non:\n mov rdi, rcx\n", nil},
		{"data label", "a.asm", write + " jmp on\nsection .data\non:\n mov rdi, rcx\n", nil},
		{"into a condition", "a.asm", write + " jmp on\n ret\n%ifdef A\non:\n mov rdi, rcx\n%endif\n", nil},
		{"out of a condition", "a.asm", "_start:\n%ifdef A\n mov eax, 1\n syscall\n jmp on\n%endif\n ret\non:\n mov rdi, rcx\n", nil},
		{"repeated block", "a.s", "_start:\n.rept 0\n mov $1, %eax\n syscall\n jmp on\n.endr\n ret\non:\n mov %rcx, %rdi\n", nil},
		{"macro between", "a.asm", write + " restore\n mov rdi, rcx\n", nil},
		{"macro at the target", "a.asm", write + " jmp on\non:\n restore\n mov rdi, rcx\n", nil},
		{"macro named like an instruction", "a.asm", "%imacro cdq 0\n mov ecx, 1\n%endmacro\n" + write + " cdq\n mov rdi, rcx\n", nil},
		{"include at the target", "a.asm", write + " jmp on\non:\n%include \"a.inc\"\n mov rdi, rcx\n", nil},
		{"two local labels of one name", "a.asm", "f:\n mov eax, 1\n syscall\n jmp .on\n.on:\n mov rdi, rcx\n ret\ng:\n mov eax, 1\n syscall\n jmp .on\n ret\n.on:\n mov rdi, r11\n", []int{6, 14}},
		{"local label of another function", "a.asm", "f:\n ret\n.on:\n mov rdi, rcx\n ret\ng:\n mov eax, 1\n syscall\n jmp .on\n", nil},
		{"qualified local label", "a.asm", "f:\n ret\n.on:\n mov rdi, rcx\n ret\ng:\n mov eax, 1\n syscall\n jmp f.on\n", []int{4}},
		{"numeric label ahead", "a.s", "_start:\n mov $1, %eax\n syscall\n jmp 1f\n ret\n1:\n mov %rcx, %rdi\n ret\n1:\n mov %r11, %rdi\n", []int{7}},
		{"numeric label behind", "a.s", "_start:\n1:\n push %rcx\n mov $1, %eax\n syscall\n jmp 1b\n", []int{3}},
		{"numeric label a macro may define", "a.s", "_start:\n mov $1, %eax\n syscall\n jmp 1f\n ret\n restore\n1:\n mov %rcx, %rdi\n", nil},
		{"numeric label an include may define", "a.s", "_start:\n1:\n push %rcx\n.include \"a.s\"\n mov $1, %eax\n syscall\n jmp 1b\n", nil},
		// The program is not known to come from the system call here: the other way
		// in does not make it, and the jump may tell the two apart.
		{"jump after a join", "a.asm", "_start:\n test rbx, rbx\n jz on\n mov eax, 1\n syscall\non:\n test rbx, rbx\n jz out\n mov rdi, rcx\nout:\n", nil},
		{"jump after a call target", "a.asm", write + "f:\n test rbx, rbx\n jz out\n mov rdi, rcx\nout:\n call f\n", nil},
		{"read before the jump after a join", "a.asm", "_start:\n jz on\n mov eax, 1\n syscall\non:\n mov rdi, rcx\n", []int{6}},
	} {
		var got []int
		for _, m := range beginnerMistakesFor(tt.docID, tt.src) {
			if m.Message == clobberMistakeMsg {
				got = append(got, m.Line)
			}
		}
		assert.Equal(t, tt.want, got, tt.name)
	}
}

// These only write their general register, so what syscall left there is not read.
func TestBeginnerMistakesWriteOnlyInstructions(t *testing.T) {
	t.Parallel()
	for _, insn := range []string{
		"pmovmskb", "vpmovmskb", "vmovmskps", "vmovd", "vcvtsd2si", "vcvttss2si", "rdrand", "rdseed",
		"pextrb", "pextrw", "pextrd", "pextrq", "vpextrq", "extractps", "vextractps",
	} {
		src, att := "_start:\n mov eax, 1\n syscall\n jmp on\non:\n ", "_start:\n movl $1, %eax\n syscall\n jmp on\non:\n "
		operands, attOperands := " ecx, xmm0\n", " %xmm0, %ecx\n"
		switch {
		case strings.Contains(insn, "extr"):
			operands, attOperands = " ecx, xmm0, 1\n", " $1, %xmm0, %ecx\n"
		case strings.HasPrefix(insn, "rd"):
			operands, attOperands = " ecx\n", " %ecx\n"
		}
		assert.Empty(t, beginnerMistakesFor("a.asm", src+insn+operands+" ret\n"), "Intel %s", insn)
		assert.Empty(t, beginnerMistakesFor("a.s", att+insn+attOperands+" ret\n"), "AT&T %s", insn)
	}
}

func TestBeginnerMistakesCorners(t *testing.T) {
	t.Parallel()
	lines := func(docID, src, message string) (out []int) {
		for _, m := range beginnerMistakesFor(docID, src) {
			if m.Message == message {
				out = append(out, m.Line)
			}
		}
		return out
	}
	assert.Empty(t, lines("a.asm", "%macro cdq 0\n ret\n%endmacro\n_start:\n mov eax, 1\n cdq\n", pastEndMistakeMsg),
		"a macro named like an instruction may exit")
	assert.Empty(t, lines("a.asm", "f:\n mov eax, 1\n syscall\n.sub:\n test rbx, rbx\n jz .out\n mov rdi, rcx\n.out:\n ret\ng:\n call f.sub\n", clobberMistakeMsg),
		"a qualified call target is a join")
	assert.Empty(t, lines("a.asm", "f:\n mov eax, 1\n syscall\n.sub:\n test rbx, rbx\n jz .out\n mov rdi, rcx\n.out:\n call .sub\n ret\n", clobberMistakeMsg),
		"a local call target is a join")
	assert.Empty(t, lines("a.s", "_start:\n mov $1, %eax; syscall; mov %ebx, %eax; syscall\nf:\n mov %rcx, %rdi\n ret\n", clobberMistakeMsg),
		"two system calls on a line")
}

// The spellings were checked with NASM 3, GAS and Clang.
func TestBeginnerMistakesInt80(t *testing.T) {
	t.Parallel()
	lines := func(assembler, src string) (out []int) {
		idx := BuildWorkspaceIndex(map[string]string{"a": src}, []string{"a"}, assembler)
		for _, m := range idx.BeginnerMistakes("a") {
			if m.Message == int80MistakeMsg {
				out = append(out, m.Line)
			}
		}
		return out
	}
	const intel = ".intel_syntax noprefix;"
	for _, tt := range []struct {
		assembler, before string
		is, isNot         []string
	}{
		{
			"nasm", "",
			[]string{
				"0x80", "0X80", "80h", "80H", "080h", "0h80", "$80", "$080", "128", "128d", "0d128", "128t", "0t128",
				"200o", "200q", "0o200", "0q200", "10000000b", "10000000y", "0b1000_0000", "0x8_0", "80x", "+128",
				"byte 0x80", "(0x80)", "0x80 ; exit",
			},
			[]string{"3", "80", "0200", "0x3", "0x800", "80b", "0b80h", "rax", "n", ""},
		},
		{"gas", intel, []string{"0x80", "128", "0200", "0b10000000", "byte ptr 0x80", "(0x80)"}, []string{"3", "80", "200", "n"}},
		{"gas", "", []string{"$0x80", "$0X80", "$128", "$0200", "$0b10000000", "$(0x80)", "$ 0x80"}, []string{"$3", "$80", "$n"}},
		{"clang", "", []string{"$0x80", "$128"}, []string{"$3"}},
	} {
		for _, n := range tt.is {
			assert.Equal(t, []int{1}, lines(tt.assembler, tt.before+" int "+n+"\n"), "%s: %sint %s", tt.assembler, tt.before, n)
		}
		for _, n := range tt.isNot {
			assert.Empty(t, lines(tt.assembler, tt.before+" int "+n+"\n"), "%s: %sint %s", tt.assembler, tt.before, n)
		}
	}

	for _, tt := range []struct {
		name, assembler, src string
		want                 []int
	}{
		{"every one", "nasm", " int 0x80\n mov eax, 1\nf: INT 80h\n", []int{1, 3}},
		{"constant", "nasm", "LINUX equ 80h\n int LINUX\n", []int{2}},
		{"constant in AT&T", "gas", ".equ LINUX_SYSCALL, 0x80\n int $LINUX_SYSCALL\n", []int{2}},
		{"other constant", "gas", ".equ TRAP, 3\n int $TRAP\n", nil},
		{"comment", "nasm", " ret ; int 0x80\n", nil},
		{"macro", "nasm", "%macro exit 0\n int 0x80\n%endmacro\n exit\n", nil},
		{"macro in GAS", "gas", ".macro exit\n int $0x80\n.endm\n", nil},
		{"macro named int", "nasm", "%macro int 1\n syscall\n%endmacro\n int 0x80\n", nil},
		{"repeat", "gas", ".rept 2\n int $0x80\n.endr\n int $0x80\n", []int{4}},
		{"repeat in NASM", "nasm", "%rep 2\n int 0x80\n%endrep\n", nil},
		{"condition", "nasm", "%ifdef M32\n int 0x80\n%else\n syscall\n%endif\n", nil},
		{"bits 32", "nasm", "bits 32\n int 0x80\n", nil},
		{"BITS 32 in brackets", "nasm", "[BITS 32]\n int 0x80\n", nil},
		{"spaces in brackets", "nasm", "[ bits 32 ]\n int 0x80\n", nil},
		{"use32", "nasm", "use32\n int 0x80\n", nil},
		{"bits 16", "nasm", "bits 16\n int 0x80\n", nil},
		{"bits 64", "nasm", "bits 64\n int 0x80\n", []int{2}},
		{"back to bits 64", "nasm", "bits 32\n int 0x80\nbits 64\n int 0x80\n", []int{4}},
		{".code32", "gas", ".code32\n int $0x80\n", nil},
		{".code32 after a label", "gas", "f: .code32\n int $0x80\n", nil},
		{"back to .code64", "gas", ".code32\n int $0x80\n.code64\n int $0x80\n", []int{4}},
		{"perhaps bits 32", "nasm", "%ifdef M32\nbits 32\n%endif\n int 0x80\n", nil},
		{"perhaps back to bits 64", "nasm", "bits 32\n%ifdef M64\nbits 64\n%endif\n int 0x80\n", nil},
	} {
		assert.Equal(t, tt.want, lines(tt.assembler, tt.src), tt.name)
	}
}
