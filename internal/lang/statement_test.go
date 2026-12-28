package lang

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatementsJoinLines(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		rules dialect
		src   string
		want  []string // each statement that is not blank, with single spaces
	}{
		{"block comment", dialectGAS, "mov $1, /* a\n b\n c */ %eax; ret\nnop", []string{"mov $1, %eax", "ret", "nop"}},
		{"two block comments", dialectGAS, "mov /*\n*/ $1, /*\n*/ %eax\nnop", []string{"mov $1, %eax", "nop"}},
		{"comment after the statement", dialectGAS, "nop /*\n*/\nret", []string{"nop", "ret"}},
		{"comment before the statement", dialectGAS, "/*\n*/ nop\nret", []string{"nop", "ret"}},
		{"separator before the comment", dialectGAS, "nop; /*\n*/ ret", []string{"nop", "ret"}},
		{"slash after the comment divides", dialectGAS, ".long 8 /*\n*/ / 2\nnop", []string{".long 8 / 2", "nop"}},
		{"line comment after it", dialectGAS, "mov $1, /*\n*/ %eax # x\nnop", []string{"mov $1, %eax", "nop"}},
		{"open comment", dialectGAS, "mov $1, /*\nnop\nret", []string{"mov $1,"}},
		{"open string", dialectGAS, ".ascii \"a\nnop\nret", []string{`.ascii "a`, "nop", "ret"}},
		{"nasm", dialectNASM, "mov eax, \\\n  5\nnop", []string{"mov eax, 5", "nop"}},
		{"nasm CRLF", dialectNASM, "mov \\\r\n eax, \\\r\n 5\r\nnop", []string{"mov eax, 5", "nop"}},
		{"nasm literal", dialectNASM, "db 'a\\\nb', 5\nnop", []string{"db 'a b', 5", "nop"}},
		{"nasm comment", dialectNASM, "nop ; a \\\n ret\nret", []string{"nop", "ret"}},
		{"nasm end of source", dialectNASM, "nop \\", []string{"nop"}},
	} {
		var got []string
		for _, st := range statements(tt.rules, tt.src) {
			if code := strings.Join(strings.Fields(st.code), " "); code != "" {
				got = append(got, code)
			}
		}
		assert.Equal(t, tt.want, got, tt.name)
	}
}

// Offsets into a joined statement are offsets into the source, and every feature
// names the line that a word is on.
func TestJoinedStatementPlaces(t *testing.T) {
	t.Parallel()
	src := "x: mov $1, /* é\n é\n*/ %eax; add /*\n é */ foo, %ebx\n .equ /*\n*/ bar, 5\n .include /*\n */ \"é.s\"\n"
	runes := []rune(src)
	lines := strings.Split(src, "\n")
	words := map[string]int{}
	scanIdents(dialectGAS, src, func(o identOcc) {
		words[o.word] = o.line
		assert.Equal(t, o.word, string(runes[o.start:o.end]))
		require.LessOrEqual(t, o.line, len(lines))
		assert.Equal(t, strings.TrimSpace(lines[o.line-1]), o.lineText)
		assert.True(t, strings.HasPrefix(string([]rune(lines[o.line-1])[o.col-1:]), o.word), "%+v", o)
	})
	assert.Equal(t, 1, words["mov"])
	assert.Equal(t, 3, words["add"])
	assert.Equal(t, 4, words["foo"])

	syms := ExtractOutline("a.s", src, "gas")
	require.Len(t, syms, 2)
	assert.Equal(t, "bar", syms[1].Name)
	assert.Equal(t, []int{6, 4}, []int{syms[1].Line, syms[1].Col})
	assert.Equal(t, "bar", string(runes[syms[1].Start:syms[1].End]))
	assert.Equal(t, "*/ bar, 5", syms[1].LineText)

	incs := ExtractIncludes("a.s", src, "gas")
	require.Len(t, incs, 1)
	assert.Equal(t, []int{8, 6}, []int{incs[0].Line, incs[0].Col})
	assert.Equal(t, "é.s", string(runes[incs[0].Start:incs[0].End]))
}

func TestFeaturesReadJoinedStatements(t *testing.T) {
	t.Parallel()
	hints := AnalyzeSyscalls("mov rax, \\\n 60\nsyscall\n", SyntaxIntel, "nasm")
	require.Len(t, hints, 1)
	assert.Equal(t, 1, hints[0].LoadLine)

	idx := BuildWorkspaceIndex(map[string]string{
		"a.s": ".intel_syntax noprefix\nmsg: .ascii \"x\"\nlen = . - msg\nmov rdx, /*\n*/ len\n .include /*\n*/ \"b.s\"\n",
		"b.s": "mov rdx, len\n",
	}, nil, "clang")
	found := idx.ClangMemoryConstants("a.s")
	require.Len(t, found, 2)
	assert.Equal(t, []int{5, 4}, []int{found[0].Line, found[0].Col})
	assert.Equal(t, "b.s", found[1].DocID)

	src := "mov rax, \\\n  rb"
	sig, ok := SignatureHelp(src, len(src), SyntaxIntel, "nasm")
	require.True(t, ok)
	assert.Equal(t, 1, sig.ActiveParam)

	// A line with only the rest of a statement binds no breakpoint of its own.
	assert.Equal(t, 3, NextCodeLine("a.asm", "mov eax, \\\n 5\nnop\n", "nasm", 2))
	// The lines of a joined macro are code, not a comment to fold.
	assert.Empty(t, FoldRegions("a.asm", "%define A 1 \\\n + 2 \\\n + 3 \\\n + 4 \\\n + 5\n", "nasm"))
}
