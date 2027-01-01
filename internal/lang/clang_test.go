package lang_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// TestClangMemoryConstants: the cases where Clang 23 and GAS 2.47 were seen to
// assemble the same operand differently, and those where they agree.
func TestClangMemoryConstants(t *testing.T) {
	t.Parallel()
	const defs = `.intel_syntax noprefix
.data
msg: .ascii "abcd"
end:
len = . - msg
.equ L2, end - msg
.set L3, (. - msg)/2
L4 = 2*len
addr = msg
addr4 = msg - 4
.set N, 8
N4 = N*4
len1 = . - msg - 1
1: .byte 1
L9 = . - 1b
.text
f:
`
	tests := []struct {
		insn string
		want string // the constant warned about, "" for none
	}{
		{"mov rdx, len", "len"},
		{"mov rdx, L2", "L2"},
		{"mov rdx, L3", "L3"},
		{"mov rdx, L4", "L4"},
		{"mov rdx, len1", "len1"},
		{"mov rdx, L9", "L9"},
		{"mov rdx, len+N", "len"},
		{"mov rdx, (len)", "len"},
		{"g: MOV RDX, len # c", "len"},
		{"cmp rdx, len", "len"},
		{"push len", "len"},
		{"test rcx, len", "len"},
		{"imul rdx, rcx, len", "len"},
		{"mov rdx, addr", ""},
		{"mov rdx, addr4", ""},
		{"mov rdx, N4", ""},
		{"mov rdx, LEN", ""},
		{"mov rdx, late", ""},
		{"mov rdx, OFFSET len", ""},
		{"mov rdx, offset len-1", ""},
		{"mov rdx, len[rsi]", ""},
		{"mov rdx, [rsi+len]", ""},
		{"mov rdx, ds:len", ""},
		{"mov rdx, qword ptr len", ""},
		{"lea rdx, len", ""},
		{"jmp len", ""},
		{"call len", ""},
		{"PRINT_STRING len", ""},
		{"other_macro len", ""},
		{"mov al, [len]", ""},
		{"mov al, [rbp+len-8]", ""},
		{"mov al, [rbp-8+len]", ""},
		{"mov al, [rbp-(8-len)]", ""},
		{"mov al, [rcx*8+len]", ""},
		{"mov al, [rcx*(4+4)+(len+1)]", ""},
		{"mov al, [rbp-N]", ""},
		{"mov al, [rbp-8][len]", ""},
		{".quad len", ""},
		{"# mov rdx, len", ""},
		{"/* mov rdx, len */", ""},
		{"mov al, 'len'", ""},
		{".att_syntax; mov len, %rdx", ""},
		{"mov rdx, len+'a'", "len"},
		{"mov rdx, 'a'+len", "len"},
		{"mov rdx, len+'\\''", "len"},
		{"mov rdx, len+'\"'", "len"},
		{"mov rdx, len+':'", "len"},
		{"mov rdx, len+'['", "len"},
		{"mov rdx, len+','", "len"},
		{"imul rdx, rcx, len+'a'", "len"},
		{"mov rdx, 'l'+len", "len"},
		{"mov al, [rbx + 'a' - len]", "len"},
		{"mov al, [rbx + '['-len]", "len"},
		{"mov al, [rbx + len*'a']", "len"},
		{"mov byte ptr [rbx-len], 'a'", "len"},
		{"mov al, [rbx + len + 'a']", ""},
		{"mov al, [rbx + '-' + len]", ""},
		{"mov al, [rbx - 'a' + len]", ""},
		{"mov rdx, OFFSET len+'a'", ""},
		{"mov rdx, 'a'", ""},
		{"l = len; mov rdx, 'l'", ""},
		{"l = len; mov al, [rbx - 'l']", ""},
		{"q1 = len + 'a'; mov rdx, q1 # c", "q1"},
		{"q1 = 'a' + 4; mov rdx, q1", ""},
		{"q1 = msg + 'a'; mov rdx, q1", ""},
		{"len = 4; mov rdx, len", ""},
		{`mov rdx, "len"`, "len"},
		{`cmp eax, "len"`, "len"},
		{`mov rdx, len+"N"`, "len"},
		{`mov rdx, "N"+"len"`, "len"},
		{`mov rax, [rbx - "len"]`, "len"},
		{`mov rax, [rbx + "len"*2]`, "len"},
		{`mov rax, [rbx + "N" - len]`, "len"},
		{`mov rax, [rbx + "len"]`, ""},
		{`mov rax, "len"[rbx]`, ""},
		{`mov rdx, "N"`, ""},
		{`mov rdx, "msg"`, ""},
		{`mov rdx, OFFSET "len"`, ""},
		{`mov rdx, "my len"`, ""},
		{`.ascii "len"`, ""},
		{`PRINT_STRING "len"`, ""},
		{`q1 = "len" + 1; mov rdx, q1`, "q1"},
		{`"q1"="len"; mov rdx, q1`, "q1"},
		{`.set "q1", end - "msg"; mov rdx, "q1"`, "q1"},
		{`q1 = "N" + 1; mov rdx, q1`, ""},
		{`q1 = "msg" + 4; mov rdx, q1`, ""},
		{"mov rax, [rbp + ~len]", "len"},
		{"mov rax, [rbp + ~(len + 1)]", "len"},
		{"lock add qword ptr [rbp-len], 1", "len"},
		{"q1 = len; q1 = q1 + 1; mov rax, [rbp-q1]", "q1"},
		{"q1 = end - +msg; mov rax, [rbp-q1]", "q1"},
		{". = 16; q1 = . - f; mov rax, [rbp-q1]", "q1"},
	}
	for _, tt := range tests {
		t.Run(tt.insn, func(t *testing.T) {
			t.Parallel()
			idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": defs + tt.insn + "\nlate = . - f\n"}, nil, "clang")
			got := idx.ClangMemoryConstants("main.s")
			if tt.want == "" {
				require.Empty(t, got, "got %+v, want no warning", got)
				return
			}
			col := strings.LastIndex(tt.insn, tt.want) + 1
			require.Len(t, got, 1, "got %+v, want one warning at 18:%d about `%s`", got, col, tt.want)
			require.Equal(t, 18, got[0].Line, "got %+v, want one warning at 18:%d about `%s`", got, col, tt.want)
			require.Equal(t, col, got[0].Col, "got %+v, want one warning at 18:%d about `%s`", got, col, tt.want)
			require.Equal(t, "main.s", got[0].DocID, "got %+v, want one warning at 18:%d about `%s`", got, col, tt.want)
			require.Contains(t, got[0].Message, "`"+tt.want+"`", "got %+v, want one warning at 18:%d about `%s`", got, col, tt.want)
		})
	}
}

func TestClangMemoryConstantsAcrossIncludes(t *testing.T) {
	t.Parallel()
	idx := lang.BuildWorkspaceIndex(map[string]string{
		"main.s": ".intel_syntax noprefix\n.include \"lib.s\"\n.include \"lib.s\"\n mov rdx, len\n",
		"lib.s":  ".include \"main.s\"\nmsg: .ascii \"a\"\nlen = . - msg\n mov rsi, len\n",
	}, nil, "clang")
	var got []string
	for _, m := range idx.ClangMemoryConstants("main.s") {
		got = append(got, m.DocID)
		assert.Equal(t, 4, m.Line, "warning at line")
	}
	want := []string{"lib.s", "main.s"}
	require.True(t, slices.Equal(got, want), "warnings in %v, want %v", got, want)
	require.Nil(t, idx.ClangMemoryConstants("none.s"), "unknown document")
}

// TestClangMemoryConstantsAdvice: each suggestion was checked to assemble to
// the same instruction with both assemblers.
func TestClangMemoryConstantsAdvice(t *testing.T) {
	t.Parallel()
	const (
		name   = "give the whole value its own name"
		signed = "ignores the minus sign or scale of `len`"
	)
	tests := []struct{ insn, want string }{
		{"mov rdx, len+8", "write `OFFSET len+8`"},
		{"mov rdx, len - 1", "write `OFFSET len - 1`"},
		{"mov rdx, len+'a'", "write `OFFSET len+'a'`"},
		{"mov rdx, 'a'+len", name + " first, such as `n = 'a'+len`"},
		{`mov rdx, "len"`, "write `OFFSET \"len\"`"},
		{`mov rdx, "len" - 1`, "write `OFFSET \"len\" - 1`"},
		{`mov rdx, "len"*2`, name + " first, such as `n = \"len\"*2`"},
		{`mov al, [rbp - "len"]`, signed},
		{"mov rdx, len*2", name},
		{"mov rdx, -len", name},
		{"mov rdx, 1+len", name},
		{"mov rdx, (len)", name},
		{"PRINT_DEC len", "load it into a register first"},
		{"PRINT_HEX len", "load it into a register first"},
		{"mov byte ptr [rbp-len], 1", signed},
		{"lea rsi, [rbp - len]", signed},
		{"call [rbp-len]", signed},
		{"mov al, [-len+rbp]", signed},
		{"mov al, [rbp-(len)]", signed},
		{"mov al, [rbp][-len]", signed},
		{"mov al, -len[rbp]", signed},
		{"mov al, [rsi+len*8]", signed},
		{"mov al, [rsi+(len+1)*8]", signed},
		{"mov al, [rsi+len/2]", signed},
		{"mov al, [rsi+2*(len+1)]", signed},
		{"mov al, [rsi+2*((len+1)+1)]", signed},
	}
	for _, tt := range tests {
		t.Run(tt.insn, func(t *testing.T) {
			t.Parallel()
			src := ".intel_syntax noprefix\nmsg: .ascii \"abcd\"\nlen = . - msg\n" + tt.insn + "\n"
			got := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil, "clang").ClangMemoryConstants("main.s")
			require.Len(t, got, 1)
			require.Equal(t, 4, got[0].Line)
			require.Contains(t, got[0].Message, tt.want)
		})
	}
}

// TestClangMemoryConstantsInMacros: a macro is read where it is used, with its
// arguments. Clang 23 and GAS 2.47 were seen to agree or differ as the wanted
// warnings say.
func TestClangMemoryConstantsInMacros(t *testing.T) {
	t.Parallel()
	const load = ".macro m a, b=7\n mov rdx, \\a\n mov rcx, \\b\n.endm\n"
	const twice = ".macro m a, b\n lea rax, [rbx + \\a]\n mov rdx, \\b\n.endm\n"
	tests := []struct {
		name, src string
		want      []string // line:col of each warning, counted after the definitions
	}{
		{"never used", ".macro m\n mov rdx, len\n.endm", nil},
		{"used twice", ".macro m\n mov rdx, len\n.endm\nm\nm", []string{"2:11"}},
		{"two statements on one line", "mov rdx, len; mov rax, [rbp-len]", []string{"1:10", "1:29"}},
		{"statements around comments", "nop /* len */; mov rcx, len; mov rdx, /* x */ len; mov rsi, len", []string{"1:25", "1:47", "1:61"}},
		{"name in a comment inside the statement", "mov rdx, /* len */ len", []string{"1:20"}},
		{"name in a comment before the statement", "/* mov rdx, len */ mov rdx, len", []string{"1:29"}},
		{"name in a comment that ends on the line", "/*\nlen */ mov /* é len */ rdx, len # len", []string{"2:29"}},
		{"name in a comment inside a macro body", ".macro m\n mov /* len */ rdx, len\n.endm\nm", []string{"2:21"}},
		{"name in a comment beside an argument", ".macro m a\n mov /* len */ rdx, \\a\n.endm\nm /* len */ len", []string{"4:13"}},
		{"name in a literal", "l = len; mov rdx, 'l'+l", []string{"1:23"}},
		{"name in a literal beside a parameter", "l = len\n.macro m a\n mov rdx, 'l'+\\a\n.endm\nm l", []string{"5:3"}},
		{"name in a string beside an argument", ".macro m a, b\n.ascii \\a\n mov rdx, \\b\n.endm\nm \"len\", len", []string{"5:10"}},
		{"argument misread in two ways", ".macro m a\n mov rdx, \\a\n mov al, [rbp-\\a]\n.endm\nm len", []string{"5:3", "5:3"}},
		{"escaped quote in a default", ".macro m a=\"x\\\"y\", b\n mov rdx, \\b\n.endm\nm \"q\", len", []string{"4:8"}},
		{"parameters separated by spaces", ".macro m a b = 3 c\n mov rdx, \\c\n.endm\nm 1, 2, len", []string{"4:9"}},
		{"on one line", ".macro m; mov rdx, len; .endm; m", []string{"1:20"}},
		{"used before the constant", ".macro m\n mov rdx, late\n.endm\nm\nlate = . - msg", nil},
		{"defined before the constant", ".macro m\n mov rdx, late\n.endm\nlate = . - msg\nm", []string{"2:11"}},
		{"argument", load + "m len", []string{"5:3"}},
		{"second argument", load + "m 1, len", []string{"5:6"}},
		{"arguments separated by a space", load + "m 1 len", []string{"5:5"}},
		{"expression with spaces", load + "m 1 + len, 3", []string{"5:7"}},
		{"named argument", load + "m b=len, a=1", []string{"5:5"}},
		{"quoted argument", load + "m \"len\"", []string{"5:4"}},
		{"quoted name in an argument", load + "m 1+\"len\"", []string{"5:6"}},
		{"argument in quotes in the body", ".macro m a\n mov rdx, \"\\a\"\n.endm\nm len", []string{"4:3"}},
		{"constant passed twice", twice + "m len, len", []string{"5:8"}},
		{"constant passed twice, quoted", twice + "m \"len\", \"len\"", []string{"5:11"}},
		{"constant passed twice after a label and a comment", twice + "g: m /* len */ len, 1+len", []string{"5:23"}},
		{"constant passed twice by name", twice + "m b=len, a=len", []string{"5:5"}},
		{"constant passed twice through a macro", twice + ".macro o x, y\n m \\y, \\x\n.endm\no len, len", []string{"8:3"}},
		{"constant passed to a macro and written beside it", twice + ".macro o x\n m len, \\x\n.endm\no len", []string{"8:3"}},
		{"argument that becomes two", twice + ".macro o x\n m \\x\n.endm\no \"1, len\"", []string{"8:7"}},
		{"argument that becomes two, before the constant", ".macro m a, b, c, d\n mov rdx, \\c\n.endm\n.macro o x\n m \\x, len, 5\n.endm\no \"1, 2\"", []string{"5:8"}},
		{"constant twice in a variable argument", ".macro m a, b:vararg\n lea rax, [rbx+\\a]\n cmp \\b\n.endm\nm len, rdx, len", []string{"5:13"}},
		{"argument read as a number", load + "m \"OFFSET len\"", nil},
		{"register argument", load + "m rax, 5", nil},
		{"argument beside a comment", ".macro m a\n mov rdx, \\a # len\n.endm\nm len", []string{"4:3"}},
		{"parameter named like the constant", ".macro m len\n mov rdx, \\len\n.endm\nm 5\nm len", []string{"5:3"}},
		{"argument used as data", ".macro m a\n.quad \\a\n lea rdx, \\a\n.endm\nm len", nil},
		{"argument subtracted from an address", ".macro m a\n mov al, [rbp-\\a]\n.endm\nm len", []string{"4:3"}},
		{"argument joined to text", ".macro m a\n mov rdx, l\\a\\()n\n.endm\nm e", []string{"4:1"}},
		{"default", ".macro m a=len\n mov rdx, \\a\n.endm\nm\nm 5", []string{"4:1"}},
		{"required and variable arguments", ".macro m a:req, b:vararg\n cmp \\b\n.endm\nm 1, rdx, len", []string{"4:11"}},
		{"nested", load + ".macro o x\n m \\x\n.endm\no len", []string{"8:3"}},
		{"nested, written in the outer macro", load + ".macro o\n m len\n.endm\no", []string{"6:4"}},
		{"defined by a macro", ".macro d\n.macro m\n mov rdx, len\n.endm\n.endm\nd\nm", []string{"3:11"}},
		{"constant defined by a macro", ".macro d n\n\\n = . - msg\n.endm\nd k\nmov rdx, k", []string{"5:10"}},
		{"purged", ".macro nop2\n mov rdx, len\n.endm\n.purgem nop2\nnop2", nil},
		{"replaces PRINT_DEC", ".macro PRINT_DEC x\n.quad \\x\n.endm\nPRINT_DEC len", nil},
		{"calls itself", ".macro m a\n.if \\a\n mov rdx, len\n m \\a-1\n.endif\n.endm\nm 3", []string{"3:11"}},
		{"never closed", ".macro m\n mov rdx, len", nil},
		{"without a name", ".macro\n mov rdx, len\n.endm\nfoo:\nbar:", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src := ".intel_syntax noprefix; msg: .ascii \"abcd\"; len = . - msg\n" + tt.src + "\n"
			idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil, "clang")
			var got []string
			for _, m := range idx.ClangMemoryConstants("main.s") {
				got = append(got, fmt.Sprintf("%d:%d", m.Line-1, m.Col))
			}
			require.True(t, slices.Equal(got, tt.want), "warnings at %v, want %v", got, tt.want)
		})
	}
}

func TestClangMemoryConstantsMacroPlaces(t *testing.T) {
	t.Parallel()
	idx := lang.BuildWorkspaceIndex(map[string]string{
		"main.s": ".intel_syntax noprefix\nmsg: .ascii \"a\"\nlen = . - msg\n.include \"lib.s\"\nown\nload len\n",
		"lib.s":  ".macro own\n mov rdx, len\n.endm\n.macro load x\n mov rdx, \\x\n.endm\n",
	}, nil, "clang")
	got := idx.ClangMemoryConstants("main.s")
	require.Len(t, got, 2)
	require.Equal(t, "lib.s", got[0].DocID)
	require.Equal(t, 2, got[0].Line)
	require.Equal(t, "main.s", got[1].DocID)
	require.Equal(t, 6, got[1].Line)
	// Quotes around `OFFSET len` would be lost on the way to a nested macro.
	want := "`mov rax, OFFSET len`"
	assert.Contains(t, got[1].Message, want, "message %q, want it to suggest %s", got[1].Message, want)
}

// TestClangMemoryConstantsMacroBound: macros that double at each level must
// not hang the build.
func TestClangMemoryConstantsMacroBound(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString(".intel_syntax noprefix\n.macro m0\n nop\n.endm\n")
	for i := range 40 {
		fmt.Fprintf(&src, ".macro m%d\n m%d\n m%d\n.endm\n", i+1, i, i)
	}
	src.WriteString("m40\n")
	idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": src.String()}, nil, "clang")
	done := make(chan struct{})
	go func() {
		defer close(done)
		idx.ClangMemoryConstants("main.s")
	}()
	// Unbounded, it would run for days. It takes under a second, but seconds
	// on a machine where every core is busy with other tests.
	select {
	case <-done:
	case <-time.After(time.Minute):
		require.FailNow(t, "still running after a minute")
	}
}

// TestClangMemoryConstantsMacroArgumentBound: an argument handed on twice grows
// with each macro, in length or in statements, while few statements are read
// from macro bodies. Reading macros must stop then too, as the use of w shows.
func TestClangMemoryConstantsMacroArgumentBound(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, arg string
		depth     int
	}{
		{"longer", `\x\x\x\x\x\x\x\x\x\x`, 8},
		{"more statements", `\x;\x`, 17},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var src strings.Builder
			src.WriteString(".intel_syntax noprefix\nmsg: .ascii \"a\"\nlen = . - msg\n.macro w\n mov rdx, len\n.endm\n")
			for i := range tt.depth - 1 {
				fmt.Fprintf(&src, ".macro m%d x\n m%d \"%s\"\n.endm\n", i, i+1, tt.arg)
			}
			fmt.Fprintf(&src, ".macro m%d x\n \\x\n.endm\nm0 nop\nw\n", tt.depth-1)
			idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": src.String()}, nil, "clang")
			got := idx.ClangMemoryConstants("main.s")
			require.Empty(t, got, "got %+v, want the scan to have stopped reading macros", got)
		})
	}
}

// TestClangMemoryConstantsIncludesOnOneLine: each include is read where it
// stands, with the syntax that is selected there.
func TestClangMemoryConstantsIncludesOnOneLine(t *testing.T) {
	t.Parallel()
	idx := lang.BuildWorkspaceIndex(map[string]string{
		"main.s":  ".att_syntax; .include \"att.s\"; .intel_syntax noprefix; .include \"intel.s\"\n",
		"att.s":   "msg: .ascii \"a\"\nlen = . - msg\n mov len, %rdx\n",
		"intel.s": " mov rdx, len\n",
	}, nil, "clang")
	got := idx.ClangMemoryConstants("main.s")
	require.Len(t, got, 1)
	require.Equal(t, "intel.s", got[0].DocID)
	require.Equal(t, 1, got[0].Line)
}

// TestClangMemoryConstantsAfterMacroBound: reaching the bound inside a macro
// definition must not turn the rest of the source into its body.
func TestClangMemoryConstantsAfterMacroBound(t *testing.T) {
	t.Parallel()
	for _, macros := range []int{3, 17} {
		var src strings.Builder
		src.WriteString(".intel_syntax noprefix\nmsg: .ascii \"a\"\nlen = . - msg\n")
		for i := range macros - 1 {
			fmt.Fprintf(&src, ".macro m%d\n m%d\n m%d\n.endm\n", i, i+1, i+1)
		}
		fmt.Fprintf(&src, ".macro m%d\n.macro inner\n nop\n.endm\n.endm\nm0\nmov rdx, len\n", macros-1)
		got := lang.BuildWorkspaceIndex(map[string]string{"main.s": src.String()}, nil, "clang").ClangMemoryConstants("main.s")
		if assert.Len(t, got, 1, "%d macros", macros) {
			assert.Equal(t, strings.Count(src.String(), "\n"), got[0].Line, "%d macros", macros)
		}
	}
}

// TestClangMemoryConstantsMacroAddressAdvice: the line that uses the macro
// holds no address, so the advice has to be about the macro. `n = -\a` with
// `[rbp+n]` was checked to work in both assemblers, also when used twice.
func TestClangMemoryConstantsMacroAddressAdvice(t *testing.T) {
	t.Parallel()
	const src = ".intel_syntax noprefix\nmsg: .ascii \"a\"\nlen = . - msg\n.macro m a\n mov al, [rbp-\\a]\n.endm\nm len\n"
	got := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil, "clang").ClangMemoryConstants("main.s")
	require.Len(t, got, 1)
	require.Equal(t, 7, got[0].Line)
	require.Contains(t, got[0].Message, "`len` in an address inside this macro")
	require.Contains(t, got[0].Message, "in the macro, give the whole value its own name first, such as `n = -\\x` for a parameter `x`, and add that.")
}

// Commenting out a large part of a source with a "/*" beside code must not hold
// up a Clang build, which reads the whole comment as one piece.
func TestSplitClangStatementsLongCommentAfterCode(t *testing.T) {
	t.Parallel()
	src := "nop /* " + strings.Repeat("mov rax, 1 é\n", 80_000) + "*/ ret; nop"
	start := time.Now()
	stmts, open := lang.SplitClangStatements(src, lang.ClangNothing)
	assert.Less(t, time.Since(start), 2*time.Second, "reading the comment takes longer the more of it is left")
	assert.Equal(t, []string{"nop   ret", "nop"}, stmts)
	assert.Equal(t, lang.ClangNothing, open)
}
