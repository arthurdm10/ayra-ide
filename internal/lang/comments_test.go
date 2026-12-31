package lang

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// blockSource has a block comment that spans lines and names foo, a label, a
// register, an instruction and an annotation.
const blockSource = ".globl _start\n_start:\n\tnop\n/* see foo\nbar: mov %rcx, foo\n# WATCH foo\n*/ foo: ret\n\tcall foo\n"

func TestTokenizeFollowsAssembler(t *testing.T) {
	t.Parallel()
	names := map[TokenKind]string{
		TokenMnemonic: "insn", TokenUnusualMnemonic: "insn", TokenRegister: "reg", TokenDirective: "dir",
		TokenLabel: "label", TokenNumber: "num", TokenString: "str", TokenComment: "comment",
	}
	for _, tt := range []struct {
		assembler, src string
		want           []string
	}{
		{"gas", "nop; ret", []string{"insn nop", "insn ret"}},
		{"clang", "nop; ret", []string{"insn nop", "insn ret"}},
		{"nasm", "nop; ret", []string{"insn nop", "comment ; ret"}},
		{"", "nop; ret", []string{"insn nop", "comment ; ret"}},
		{"gas", "/* mov rax, 1 */ nop", []string{"comment /* mov rax, 1 */", "insn nop"}},
		{"nasm", "/* mov rax, 1 */ nop", []string{"insn mov", "reg rax", "num 1"}},
		{"", "/* mov rax, 1 */ nop", []string{"insn mov", "reg rax", "num 1"}},
		{"gas", "nop /* é\nret # */; hlt", []string{"insn nop", "comment /* é\nret # */", "insn hlt"}},
		{"nasm", "mov eax, 10 // 3", []string{"insn mov", "reg eax", "num 10", "num 3"}},
		{"gas", "mov eax, 10 // 3", []string{"insn mov", "reg eax", "num 10", "comment // 3"}},
		{"", "mov eax, 10 // 3", []string{"insn mov", "reg eax", "num 10", "comment // 3"}},
		{"nasm", "nop # ret", []string{"insn nop"}},
		{"gas", "nop # ret", []string{"insn nop", "comment # ret"}},
		{"", "nop # ret", []string{"insn nop", "comment # ret"}},
		{"gas", " / ret\nnop", []string{"comment / ret", "insn nop"}},
		{"gas", "nop; / ret", []string{"insn nop", "comment / ret"}},
		{"nasm", " / ret\nnop", []string{"insn ret", "insn nop"}},
		{"gas", "mov 8/4(%rax), %al", []string{"insn mov", "num 8", "num 4", "reg %rax", "reg %al"}},
		{"gas", "movb $'a, %al", []string{"insn movb", "str 'a", "reg %al"}},
		{"gas", "movb $';, %al; nop", []string{"insn movb", "str ';", "reg %al", "insn nop"}},
		{"", "movb $'a, %al", []string{"insn movb", "str 'a, %al"}},
		{"gas", `.ascii "a;#//b/*" "c"; nop`, []string{"dir .ascii", `str "a;#//b/*"`, `str "c"`, "insn nop"}},
		{"nasm", `db "C:\"; nop`, []string{"dir db", `str "C:\"`, "comment ; nop"}},
		{"nasm", "nop ; a \\\nret\nhlt", []string{"insn nop", "comment ; a \\\nret", "insn hlt"}},
		{"nasm", "nop ; a \\\r\nret\r\nhlt", []string{"insn nop", "comment ; a \\\r\nret\r", "insn hlt"}},
		{"nasm", "nop ; a \\ \nret", []string{"insn nop", "comment ; a \\ ", "insn ret"}},
		{"nasm", "db 'a\\\nret; b'\nhlt", []string{"dir db", "str 'a\\\nret; b'", "insn hlt"}},
		{"nasm", "db `a\\\n`\nhlt", []string{"dir db", "str `a\\\n`", "insn hlt"}},
		{"gas", "nop # a \\\nret", []string{"insn nop", "comment # a \\", "insn ret"}},
		{"gas", "a: / don't\nb : / ret\nnop", []string{"label a:", "comment / don't", "comment / ret", "insn nop"}},
		{"gas", "a: nop / 2", []string{"label a:", "insn nop", "num 2"}},
	} {
		runes := []rune(tt.src)
		var got []string
		for _, tok := range TokenizeX86(tt.src, tt.assembler) {
			got = append(got, names[tok.Kind]+" "+string(runes[tok.Start:tok.End]))
		}
		assert.True(t, slices.Equal(got, tt.want), "%s: TokenizeX86(%q) = %q, want %q", tt.assembler, tt.src, got, tt.want)
	}
}

func TestReferencesFollowStatements(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, assembler, src, symbol string
		lines                        []int // of the references to symbol
		unused                       []string
	}{
		{"second statement", "gas", "foo:\n ret\n_start: nop; call foo\n", "foo", []int{1, 3}, nil},
		{"second statement", "clang", "foo:\n ret\n_start: nop; call foo\n", "foo", []int{1, 3}, nil},
		{"comment", "nasm", "foo:\n ret\n_start: nop; call foo\n", "foo", []int{1}, []string{"foo"}},
		{"comment", "", "foo:\n ret\n_start: nop; call foo\n", "foo", []int{1}, []string{"foo"}},
		{"block comment", "gas", "bar:\n/* see bar */\n", "bar", []int{1}, []string{"bar"}},
		{"neutral slash", "", "bar:\n/* see bar */\n", "bar", []int{1, 2}, nil},
		{"spanning comment", "gas", blockSource, "foo: ret", []int{7, 8}, nil},
		{"division", "nasm", "n equ 4\nx: dd 8 // n\n", "n equ", []int{1, 2}, []string{"x"}},
		{"hash", "nasm", "n equ 4\n%define H # n\nx: nop\n", "n equ", []int{1, 2}, []string{"x"}},
		{"continued comment", "nasm", "foo:\n nop ; \\\n call foo\n call foo\n", "foo", []int{1, 4}, nil},
		{"continued string", "nasm", "foo:\n db 'a\\\n foo', 1\n db 1, \\\n foo\n", "foo", []int{1, 5}, nil},
		{"slash after a label", "gas", "foo:\nx: / see foo\n jmp x\n", "foo", []int{1}, []string{"foo"}},
		{"second label", "gas", "foo: bar: nop\n call bar\n", "bar", []int{1, 2}, []string{"foo"}},
		{"equ with a colon", "nasm", "len: equ 5\n mov eax, len\n", "len", []int{1, 2}, nil},
		{"exported second", "gas", "nop; .globl foo\nfoo: ret\n", "foo: ret", []int{1, 2}, nil},
	} {
		idx := BuildWorkspaceIndex(map[string]string{"a.inc": tt.src}, nil, tt.assembler)
		_, refs := idx.FindReferences("a.inc", offsetOf(t, tt.src, tt.symbol, 0))
		var lines []int
		for _, r := range refs {
			lines = append(lines, r.Line)
			line := []rune(strings.Split(tt.src, "\n")[r.Line-1])
			assert.Equal(t, r.Name, string(line[r.Col-1:r.Col-1+r.End-r.Start]), "%s (%s): reference %+v", tt.name, tt.assembler, r)
		}
		assert.True(t, slices.Equal(lines, tt.lines), "%s (%s): references on lines %v, want %v", tt.name, tt.assembler, lines, tt.lines)
		var unused []string
		for _, s := range idx.UnreferencedLabels("a.inc") {
			unused = append(unused, s.Name)
		}
		assert.True(t, slices.Equal(unused, tt.unused), "%s (%s): unreferenced labels %q, want %q", tt.name, tt.assembler, unused, tt.unused)
	}
}

func TestSymbolsInsideCommentsAreNone(t *testing.T) {
	t.Parallel()
	idx := BuildWorkspaceIndex(map[string]string{"a.s": blockSource}, nil, "gas")
	for _, sub := range []string{"foo\nbar", "bar:", "foo\n# WATCH", "foo\n*/"} {
		off := offsetOf(t, blockSource, sub, 0)
		name, _ := idx.FindReferences("a.s", off)
		assert.Empty(t, name, "FindReferences at %q = %q, want none", sub, name)
		def, ok := idx.ResolveDefinition("a.s", off)
		assert.False(t, ok, "ResolveDefinition at %q = %+v, want none", sub, def)
	}
	def, ok := idx.ResolveDefinition("a.s", offsetOf(t, blockSource, "foo: ret", 0))
	assert.True(t, ok, "ResolveDefinition after the comment = %+v, %v, want line 7", def, ok)
	assert.Equal(t, 7, def.Line, "ResolveDefinition after the comment = %+v, %v, want line 7", def, ok)
}

func TestRenameSkipsBlockComments(t *testing.T) {
	t.Parallel()
	idx := BuildWorkspaceIndex(map[string]string{"a.s": blockSource}, nil, "gas")
	_, edits, count, err := idx.RenameEdits("a.s", offsetOf(t, blockSource, "foo: ret", 0), "baz")
	want := strings.NewReplacer("foo: ret", "baz: ret", "call foo", "call baz").Replace(blockSource)
	assert.NoError(t, err)
	assert.Equal(t, 2, count)
	assert.Equal(t, want, edits["a.s"])
}

func TestOutlineFollowsAssembler(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		assembler, src string
		want           []string // name@line:col and the comment
	}{
		{"gas", "a: nop; b: nop # both", []string{"a@1:1 both", "b@1:9 both"}},
		{"nasm", "a: nop; b: nop # both", []string{"a@1:1 b: nop # both"}},
		{"", "a: nop; b: nop # both", []string{"a@1:1 b: nop # both"}},
		{"nasm", "x: mov eax, 1 # 2\ny: db 1 // z:", []string{"x@1:1 ", "y@2:1 "}},
		{"gas", "x: mov eax, 1 # 2\ny: .byte 1 // z:", []string{"x@1:1 2", "y@2:1 z:"}},
		{"", "x: mov eax, 1 # 2\ny: db 1 // z:", []string{"x@1:1 2", "y@2:1 z:"}},
		{"gas", ".data; n = 4; .macro m; .endm", []string{".data@1:1 ", "n@1:8 ", "m@1:22 "}},
		{"gas", "/* é */ a: nop /* note */", []string{"a@1:9 note"}},
		{"gas", "/*\n * Adds.\n */\nadd2: ret", []string{"add2@4:1 Adds."}},
		{"gas", "a: nop; # one\nb: nop", []string{"a@1:1 one", "b@2:1 "}},
		{"gas", "/ note\na: nop", []string{"a@2:1 note"}},
		{"gas", "a: / note", []string{"a@1:1 note"}},
		{"gas", "é: b: c: nop; d: x = 1", []string{"é@1:1 ", "b@1:4 ", "c@1:7 ", "d@1:15 ", "x@1:18 "}},
		{"nasm", "len: equ $-msg ; size", []string{"len@1:1 size"}},
		{"nasm", "nop ; \\\nfoo: nop\nbar: nop", []string{"bar@3:1 "}},
		{"gas", blockSource, []string{"_start@2:1 ", "foo@7:4 # WATCH foo"}},
	} {
		var got []string
		runes := []rune(tt.src)
		for _, s := range ExtractOutline("a.inc", tt.src, tt.assembler) {
			got = append(got, fmt.Sprintf("%s@%d:%d %s", s.Name, s.Line, s.Col, s.Comment))
			text := string(runes[s.Start:s.End])
			assert.Equal(t, s.Name, text, "%s: %q spans %q", tt.assembler, s.Name, text)
		}
		assert.True(t, slices.Equal(got, tt.want), "%s: outline of %q = %q, want %q", tt.assembler, tt.src, got, tt.want)
	}

	incs := ExtractIncludes("a.s", "/*\n.include \"no.s\"\n*/ nop; .include \"yes.s\"\n", "gas")
	if assert.Len(t, incs, 1) {
		assert.Equal(t, "yes.s", incs[0].Target)
		assert.Equal(t, 3, incs[0].Line)
		assert.Equal(t, 19, incs[0].Col)
	}
}

func TestAnnotationsFollowAssembler(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		assembler, src string
		lines          []int
	}{
		{"gas", blockSource, nil},
		{"nasm", "; WATCH a\nnop # LOG b\nnop // LOG c\n", []int{1}},
		{"gas", "nop; LOG a\nnop # LOG b\nnop // LOG c\n/ LOG d\n/* LOG e */\nnop /* x */ # LOG f\r\n", []int{2, 3, 4, 6}},
		{"", "; LOG a\nnop # LOG b\nnop // LOG c\n", []int{1, 2, 3}},
		{"nasm", "nop ; \\\n LOG a\n;LOG b\n", []int{3}},
	} {
		var lines []int
		for _, a := range ParseAnnotations("a.inc", tt.src, tt.assembler) {
			lines = append(lines, a.Line)
			assert.Empty(t, a.Err, "%s: annotation %+v", tt.assembler, a)
			assert.False(t, a.Kind == AnnotationLog && len(a.Text) != 1, "%s: annotation %+v", tt.assembler, a)
		}
		assert.True(t, slices.Equal(lines, tt.lines), "%s: annotations of %q on lines %v, want %v", tt.assembler, tt.src, lines, tt.lines)
	}
}

func TestBeginnerMistakesReadEveryStatement(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, assembler, src string
		want                 []Mistake
	}{
		{"exit in a second statement", "gas", "_start:\n mov $60, %eax; syscall\n", nil},
		{"exit in a comment", "nasm", "_start:\n mov eax, 60; syscall\n", []Mistake{{Line: 2, Col: 2, Message: pastEndMistakeMsg}}},
		{"clobber in a later statement", "gas", " syscall; mov %rcx, %rax; ret\n", []Mistake{{Line: 1, Col: 11, Message: clobberMistakeMsg}}},
		{"clobber in a block comment", "gas", " syscall\n/*\n mov %rcx, %rax\n*/ ret\n", nil},
		{"code in a block comment", "gas", " ret\n/*\n nop\n*/\n", nil},
		{"after a block comment", "gas", " ret /* é\n é */; nop\n", []Mistake{{Line: 2, Col: 8, Message: pastEndMistakeMsg}}},
	} {
		idx := BuildWorkspaceIndex(map[string]string{"a.s": tt.src}, nil, tt.assembler)
		got := idx.BeginnerMistakes("a.s")
		assert.True(t, slices.Equal(got, tt.want), "%s: BeginnerMistakes = %+v, want %+v", tt.name, got, tt.want)
	}
}

func TestSyscallsReadEveryStatement(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		assembler, src string
		want           []int // load line and syscall line
	}{
		{"gas", "mov $60, %eax\nnop; syscall\n", []int{1, 2}},
		{"nasm", "mov $60, %eax\nnop; syscall\n", nil},
		{"", "mov $60, %eax\nnop; syscall\n", nil},
		{"gas", "mov $60, %eax; syscall\n", []int{0, 1}},
		{"gas", "n = 1; .equ exit, 60\nmov $exit, %eax\nsyscall\n", []int{2, 3}},
		{"gas", "mov $60, %eax\n/*\nmov $1, %eax\n*/ syscall\n", []int{1, 4}},
	} {
		var got []int
		for _, h := range AnalyzeSyscalls(tt.src, SyntaxATT, tt.assembler) {
			got = append(got, h.LoadLine, h.SyscallLine)
		}
		assert.True(t, slices.Equal(got, tt.want), "%s: AnalyzeSyscalls(%q) = %v, want %v", tt.assembler, tt.src, got, tt.want)
	}
}

func TestSignatureHelpReadsStatementAndLiterals(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		assembler, before, mnemonic string
		param                       int
	}{
		{"gas", "movb $',, ", "MOV", 1},
		{"gas", "movb ',', ", "MOV", 1},
		{"nasm", "mov al, ','", "MOV", 1},
		{"", "mov al, ','", "MOV", 1},
		{"gas", "mov $1, %eax; add ", "ADD", 0},
		{"nasm", "mov eax, 1; add ", "", 0}, // a comment
		{"gas", "/* mov a, b,\n c, */ add $1, ", "ADD", 1},
		{"gas", "/* mov ", "", 0},
		{"nasm", "mov eax, 7 // 2, ", "MOV", 2},
	} {
		got, ok := SignatureHelp(tt.before, len([]rune(tt.before)), SyntaxIntel, tt.assembler)
		assert.Equal(t, tt.mnemonic != "", ok, "%s: SignatureHelp(%q)", tt.assembler, tt.before)
		assert.Equal(t, tt.mnemonic, got.Mnemonic, "%s: SignatureHelp(%q)", tt.assembler, tt.before)
		assert.Equal(t, tt.param, got.ActiveParam, "%s: SignatureHelp(%q)", tt.assembler, tt.before)
	}
}

func TestSignatureHelpHiddenInComments(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, assembler, before string
		shown                   bool
	}{
		{"before a comment", "gas", "add $1, %eax ", true},
		{"gas hash", "gas", "add $1, %eax # sum", false},
		{"gas slashes", "gas", "add $1, %eax // sum", false},
		{"gas slash at statement start", "gas", "add $1, %eax; / sum, ", false},
		{"gas division", "gas", "add $4/2, ", true},
		{"gas open block", "gas", "add $1, /* sum", false},
		{"gas block opened on an earlier line", "gas", "/* sum\nadd $1, ", false},
		{"gas closed block", "gas", "add $1, /* sum */ ", true},
		{"gas hash in a string", "gas", `add $'#, `, true},
		{"gas block opener in a string", "gas", `push "/*", `, true},
		{"clang hash", "clang", "add $1, %eax # sum", false},
		{"clang open block", "clang", "add $1, /* sum", false},
		{"clang slashes in a string", "clang", `push "//", `, true},
		{"nasm semicolon", "nasm", "add eax, 1 ; sum", false},
		{"nasm semicolon in a string", "nasm", "add eax, ';', ", true},
		{"nasm hash is code", "nasm", "add eax, 1 # ", true},
		{"nasm block opener is code", "nasm", "add eax, 1 /* ", true},
		{"nasm continued comment", "nasm", "add eax, 1 ; sum \\\nadd eax, ", false},
		{"neutral semicolon", "", "add eax, 1 ; sum", false},
		{"neutral hash", "", "add eax, 1 # sum", false},
	} {
		_, ok := SignatureHelp(tt.before, len([]rune(tt.before)), SyntaxIntel, tt.assembler)
		assert.Equal(t, tt.shown, ok, "%s: SignatureHelp(%q)", tt.name, tt.before)
	}
}

func TestCompleteReadsStatement(t *testing.T) {
	t.Parallel()
	first := func(assembler, src string) CompletionKind {
		items := BuildWorkspaceIndex(map[string]string{"a.inc": src}, nil, assembler).Complete("a.inc", src, "", SyntaxATT)
		return items[0].Kind
	}
	got := first("gas", "nop; ")
	assert.Equal(t, CompletionKind("mnemonic"), got, "first completion after a separator is a %s, want a mnemonic", got)
	got = first("gas", "mov /* x */ ")
	assert.Equal(t, CompletionKind("register"), got, "first completion for an operand is a %s, want a register", got)
}

func TestInCommentSeesOpenBlock(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		before, assembler   string
		inComment, unclosed bool
	}{
		{"/* a\nb \"c", "gas", true, false},
		{"/* a\nb \"c", "nasm", false, true},
		{"/* a\nb */ c", "gas", false, false},
		{"/* say \"hi */ .include \"", "gas", false, true},
		{"nop; mov", "gas", false, false},
		{"nop; mov", "nasm", true, false},
		{"nop; mov", "", true, false},
		{"nop ; a \\\n", "nasm", true, false},
		{"nop ; a \\\nb\n", "nasm", false, false},
		{"db 'a\\\n b", "nasm", false, true},
	} {
		assert.Equal(t, tt.inComment, InComment(tt.before, tt.assembler), "%s: InComment(%q)", tt.assembler, tt.before)
		assert.Equal(t, tt.unclosed, HasUnclosedQuote(tt.before, tt.assembler), "%s: HasUnclosedQuote(%q)", tt.assembler, tt.before)
	}
}

func TestFormatFollowsAssembler(t *testing.T) {
	t.Parallel()
	pad := func(code, comment string) string { return code + strings.Repeat(" ", 40-len(code)) + comment }
	for _, tt := range []struct{ name, assembler, in, want string }{
		{"spanning comment", "gas", "/*\n * copy src,dst then  \n * mov a,b\n */\nnop\n", "/*\n * copy src,dst then  \n * mov a,b\n */\nnop\n"},
		{"code around a spanning comment", "gas", "  mov a,b /* x,y\n  z */ ,c\n", "    mov     a, b /* x,y\n  z */ , c\n"},
		{"comment before code", "gas", "  mov /* x,y */ a,b\n", "    mov /* x,y */ a, b\n"},
		{"two comments", "gas", "  nop /* x,y */ # b,c\n", pad("    nop", "/* x,y */ # b,c") + "\n"},
		{"trailing block comment", "gas", "    mov $1,%eax /* x,y */  \n", pad("    mov     $1, %eax", "/* x,y */") + "\n"},
		{"CRLF in a comment", "gas", "/* a \r\n b */\r\n mov a,b\r\n", "/* a \r\n b */\r\n    mov     a, b\r\n"},
		{"two statements", "gas", "    mov $1,%eax; mov  $2,%ebx;;nop ;  # x\n", "    mov     $1, %eax; mov $2, %ebx;; nop; # x\n"},
		{"label and statements", "gas", "a:;b: mov $1,%eax\n", "a:; b: mov $1, %eax\n"},
		{"leading separator", "gas", "    ;nop\n", "    ; nop\n"},
		{"separator in NASM", "nasm", "    mov eax,1; mov b,c\n", pad("    mov     eax, 1", "; mov b,c") + "\n"},
		{"separator unknown", "", "    mov eax,1; mov b,c\n", pad("    mov     eax, 1", "; mov b,c") + "\n"},
		{"division", "nasm", "    mov eax,10 // 3,4\n", "    mov     eax, 10 // 3, 4\n"},
		{"slashes", "clang", "    mov eax,10 // 3,4\n", pad("    mov     eax, 10", "// 3,4") + "\n"},
		{"space character", "gas", "    .byte ' \n", "    .byte   ' \n"},
		{"space character and more", "gas", "    .byte ' ; .byte 1,'   # c\n", pad("    .byte   ' ; .byte 1, ' ", "# c") + "\n"},
		{"space character with CRLF", "gas", "    .byte ' \r\n", "    .byte   ' \r\n"},
		{"space after a character", "gas", "    .byte 'a \n", "    .byte   'a\n"},
		{"space after a backslash", "nasm", "nop ; a \\ \n mov a,b\n", "nop ; a \\ \n    mov     a, b\n"},
		{"continued string", "nasm", " db 'a\\\n  b;  c,d'\r\n", "    db      'a\\\r\n  b;  c,d'\r\n"},
		{"continued comment", "nasm", " nop ; a\\\n b,c\n mov a,b\n", pad("    nop", "; a\\") + "\n b,c\n    mov     a, b\n"},
		{"string over lines", "gas", " .ascii \"a,b\n  c;  d,e\"\n mov a,b\n", " .ascii \"a,b\n  c;  d,e\"\n    mov     a, b\n"},
		{"literal after the first word", "nasm", " db'a,b  c',1\n", "    db'a,b  c',1\n"},
		{"slash after a label", "gas", "a: / b,c\n", pad("a:", "/ b,c") + "\n"},
		{"open string unknown", "", "    db ' \n", "    db      '\n"},
	} {
		opts := FormatOptions{TabWidth: 4, SoftTabs: true, Assembler: tt.assembler}
		got := FormatSource(tt.in, opts)
		assert.Equal(t, tt.want, got, "%s: FormatSource(%q)", tt.name, tt.in)
		assert.Equal(t, got, FormatSource(got, opts), "%s: formatting again gives", tt.name)
	}
}

func TestHoverIgnoresBlockComment(t *testing.T) {
	t.Parallel()
	doc, ok := HoverAt(blockSource, offsetOf(t, blockSource, "mov", 0), SyntaxATT, "gas", nil, nil)
	assert.False(t, ok, "HoverAt inside a block comment = %+v, want none", doc)
	fam, _ := RegisterOccurrences(blockSource, TokenizeX86(blockSource, "gas"), offsetOf(t, blockSource, "rcx", 0))
	assert.Empty(t, fam, "RegisterOccurrences inside a block comment = %q, want none", fam)
	line, ok := NextInstructionLine(blockSource, 4, "gas")
	assert.True(t, ok, "NextInstructionLine = %d, %v, want 7", line, ok)
	assert.Equal(t, 7, line, "NextInstructionLine = %d, %v, want 7", line, ok)
	got := DetectSyntaxFlavor("/*\n.intel_syntax\n*/\nnop\n", "gas")
	assert.Equal(t, SyntaxATT, got, "DetectSyntaxFlavor = %s, want the default", got)
}
