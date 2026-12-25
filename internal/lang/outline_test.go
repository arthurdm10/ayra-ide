package lang_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"asm-ide/internal/lang"
)

func TestExtractOutlineIntelAndATT(t *testing.T) {
	t.Parallel()

	gasSrc := `.data
msg: # greeting text
    .ascii "fake:" # other:
.equ BUF_LEN, 64
.macro SAVE_REGS
    pushq %rax
.endm
.text
.globl _start
_start:
.loop:
    jmp .loop
`
	syms := lang.ExtractOutline("main.s", gasSrc, "")
	find := func(name string) (lang.Symbol, bool) {
		for _, s := range syms {
			if s.Name == name {
				return s, true
			}
		}
		return lang.Symbol{}, false
	}

	s, ok := find(".data")
	assert.True(t, ok, ".data symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolSection, s.Kind, ".data symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, 1, s.Line, ".data symbol = %+v (ok=%v)", s, ok)
	s, ok = find("msg")
	assert.True(t, ok, "msg symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolLabel, s.Kind, "msg symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, ".data", s.Section, "msg symbol = %+v (ok=%v)", s, ok)
	assert.Contains(t, s.Comment, "greeting", "msg symbol = %+v (ok=%v)", s, ok)
	s, ok = find("BUF_LEN")
	assert.True(t, ok, "BUF_LEN symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolEqu, s.Kind, "BUF_LEN symbol = %+v (ok=%v)", s, ok)
	s, ok = find("SAVE_REGS")
	assert.True(t, ok, "SAVE_REGS symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolMacro, s.Kind, "SAVE_REGS symbol = %+v (ok=%v)", s, ok)
	s, ok = find("_start")
	assert.True(t, ok, "_start symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolLabel, s.Kind, "_start symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, ".text", s.Section, "_start symbol = %+v (ok=%v)", s, ok)
	s, ok = find(".loop")
	assert.True(t, ok, ".loop symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolLocalLabel, s.Kind, ".loop symbol = %+v (ok=%v)", s, ok)
	assert.Equal(t, "_start", s.Parent, ".loop symbol = %+v (ok=%v)", s, ok)
	_, ok = find("fake")
	assert.False(t, ok, "should ignore label inside string literal")
	_, ok = find("other")
	assert.False(t, ok, "should ignore label inside comment")

	nasmSrc := `section .bss
buf: resb 64
%define SYS_EXIT 60
%macro PUSH_ALL 0
    push rax
%endmacro
section .text
global _start
_start:
.done:
    ret
`
	nsyms := lang.ExtractOutline("main.asm", nasmSrc, "")
	nfind := func(name string) (lang.Symbol, bool) {
		for _, s := range nsyms {
			if s.Name == name {
				return s, true
			}
		}
		return lang.Symbol{}, false
	}
	s, ok = nfind(".bss")
	assert.True(t, ok, "NASM .bss = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolSection, s.Kind, "NASM .bss = %+v (ok=%v)", s, ok)
	s, ok = nfind("buf")
	assert.True(t, ok, "NASM buf = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolLabel, s.Kind, "NASM buf = %+v (ok=%v)", s, ok)
	assert.Equal(t, ".bss", s.Section, "NASM buf = %+v (ok=%v)", s, ok)
	s, ok = nfind("SYS_EXIT")
	assert.True(t, ok, "NASM SYS_EXIT = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolMacro, s.Kind, "NASM SYS_EXIT = %+v (ok=%v)", s, ok)
	s, ok = nfind("PUSH_ALL")
	assert.True(t, ok, "NASM PUSH_ALL = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolMacro, s.Kind, "NASM PUSH_ALL = %+v (ok=%v)", s, ok)
	s, ok = nfind(".done")
	assert.True(t, ok, "NASM .done = %+v (ok=%v)", s, ok)
	assert.Equal(t, lang.SymbolLocalLabel, s.Kind, "NASM .done = %+v (ok=%v)", s, ok)
	assert.Equal(t, "_start", s.Parent, "NASM .done = %+v (ok=%v)", s, ok)
}

func TestExtractIncludes(t *testing.T) {
	t.Parallel()

	src := `.include "lib/io.s"
%include 'macros.inc'
%include "defs.inc"
`
	incs := lang.ExtractIncludes("main.asm", src, "")
	require.Len(t, incs, 3, "got %d includes, want 3 (%+v)", len(incs), incs)
	wants := []string{"lib/io.s", "macros.inc", "defs.inc"}
	runes := []rune(src)
	for i, w := range wants {
		assert.Equal(t, w, incs[i].Target, "inc[%d].Target", i)
		assert.Equal(t, w, string(runes[incs[i].Start:incs[i].End]), "inc[%d] slice", i)
	}
}

func TestWorkspaceIndexCrossIncludeAndLocalScope(t *testing.T) {
	t.Parallel()

	mainSrc := `%include "inc/math.inc"
%include "../../etc/passwd"
section .text
_start:
    call sum_vec
    jmp .done
.done:
    ret
helper:
    jmp .done
.done:
    db "sum_vec" ; sum_vec
    ret
`
	mathSrc := `%define MAX_N 16
sum_vec:
    ret
`
	files := map[string]string{
		"main.asm":     mainSrc,
		"inc/math.inc": mathSrc,
	}
	idx := lang.BuildWorkspaceIndex(files, []string{"main.asm", "inc/math.inc"}, "")

	// Include target navigation.
	incOff := len([]rune(`%include "`)) + 2
	target, ok := idx.ResolveDefinition("main.asm", incOff)
	require.True(t, ok, "include goto-def = %+v (ok=%v)", target, ok)
	require.Equal(t, lang.TargetInclude, target.Kind, "include goto-def = %+v (ok=%v)", target, ok)
	require.Equal(t, "inc/math.inc", target.DocID, "include goto-def = %+v (ok=%v)", target, ok)
	require.Equal(t, 1, target.Line, "include goto-def = %+v (ok=%v)", target, ok)

	// Path traversal rejected.
	travOff := strings.Index(mainSrc, "../../etc/passwd") + 2
	if _, ok := idx.ResolveDefinition("main.asm", travOff); ok {
		t.Error("expected traversal include path to be rejected")
	}

	// Cross-file symbol goto-def.
	callOff := strings.Index(mainSrc, "sum_vec") + 2
	target, ok = idx.ResolveDefinition("main.asm", callOff)
	require.True(t, ok, "sum_vec goto-def = %+v (ok=%v)", target, ok)
	require.Equal(t, lang.TargetSymbol, target.Kind, "sum_vec goto-def = %+v (ok=%v)", target, ok)
	require.Equal(t, "inc/math.inc", target.DocID, "sum_vec goto-def = %+v (ok=%v)", target, ok)
	require.Equal(t, 2, target.Line, "sum_vec goto-def = %+v (ok=%v)", target, ok)

	// Local label scoping: .done inside _start vs .done inside helper.
	firstJmpDone := strings.Index(mainSrc, "jmp .done") + 5
	t1, ok := idx.ResolveDefinition("main.asm", firstJmpDone)
	assert.True(t, ok, "_start .done goto-def = %+v (ok=%v), want line 7", t1, ok)
	assert.Equal(t, 7, t1.Line, "_start .done goto-def = %+v (ok=%v), want line 7", t1, ok)
	secondJmpDone := strings.LastIndex(mainSrc, "jmp .done") + 5
	t2, ok := idx.ResolveDefinition("main.asm", secondJmpDone)
	assert.True(t, ok, "helper .done goto-def = %+v (ok=%v), want line 11", t2, ok)
	assert.Equal(t, 11, t2.Line, "helper .done goto-def = %+v (ok=%v), want line 11", t2, ok)

	// Find references for sum_vec.
	sym, refs := idx.FindReferences("main.asm", callOff)
	require.Equal(t, "sum_vec", sym, "FindReferences sym = %q, want sum_vec", sym)
	require.Len(t, refs, 2, "FindReferences len")
	hasDef, hasUse := false, false
	for _, r := range refs {
		if r.DocID == "inc/math.inc" && r.IsDef {
			hasDef = true
		}
		if r.DocID == "main.asm" && !r.IsDef {
			hasUse = true
		}
	}
	assert.True(t, hasDef, "expected def in inc/math.inc and use in main.asm, got %+v", refs)
	assert.True(t, hasUse, "expected def in inc/math.inc and use in main.asm, got %+v", refs)
}

func TestWorkspaceIndexComplete(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"main.asm":     "%include \"inc/\"\n    mo\n    mov r\n    movq %r\nsec\n.sec\n",
		"inc/math.inc": "sum_vec:\n    ret\n",
	}
	idx := lang.BuildWorkspaceIndex(files, []string{"main.asm", "inc/math.inc"}, "nasm")

	// Instruction context.
	items := idx.Complete("main.asm", "    mo", "mo", lang.SyntaxIntel)
	if len(items) == 0 || items[0].Label != "mov" {
		t.Errorf("instruction completion top = %+v, want mov", items[:min(len(items), 3)])
	}

	// Intel operand context: registers without '%'.
	items = idx.Complete("main.asm", "    mov r", "r", lang.SyntaxIntel)
	labels := make([]string, 0, len(items))
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	if !slices.Contains(labels, "rax") || slices.Contains(labels, "%rax") {
		t.Errorf("Intel operand completion = %v, want rax without %%", labels[:min(len(labels), 8)])
	}

	// AT&T operand context: registers with '%'.
	items = idx.Complete("main.asm", "    movq %r", "%r", lang.SyntaxATT)
	labels = labels[:0]
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	if !slices.Contains(labels, "%rax") {
		t.Errorf("AT&T operand completion = %v, want %%rax", labels[:min(len(labels), 8)])
	}

	// Include path completion.
	items = idx.Complete("main.asm", `%include "inc/`, "inc/", lang.SyntaxIntel)
	foundFile := false
	for _, it := range items {
		if it.Kind == "file" && it.Label == "inc/math.inc" {
			foundFile = true
			break
		}
	}
	assert.True(t, foundFile, "include completion missing inc/math.inc, got %+v", items)
}

func TestCommentAndQuoteScannersKnowEveryLiteral(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ code, comment string }{
		{"db `a;b` ", "; c"},
		{".ascii \"a\\\";b\" ", "# c"},
		{"mov rax, 60 ", "; exit"},
	} {
		if assert.False(t, lang.InComment(tc.code, ""), "InComment does not see %q start after %q", tc.comment, tc.code) {
			assert.True(t, lang.InComment(tc.code+tc.comment, ""), "InComment does not see %q start after %q", tc.comment, tc.code)
		}
	}
	unclosed := []struct {
		s    string
		want bool
	}{
		{"%include `lib", true},
		{".include \"a\\\"b", true},
		{"%include \"lib.inc\" ", false},
		{"%include 'lib", true},
	}
	for _, tc := range unclosed {
		assert.Equal(t, tc.want, lang.HasUnclosedQuote(tc.s, ""), "HasUnclosedQuote(%q)", tc.s)
	}
}

func TestSplitClangStatements(t *testing.T) {
	t.Parallel()
	const comment, str = lang.ClangComment, lang.ClangString
	tests := []struct {
		line string
		in   lang.ClangOpen
		want []string
		open lang.ClangOpen
	}{
		{line: "  nop ; ret\r", want: []string{"nop", "ret"}},
		{line: `.ascii ";#/*//\"" ; nop # ; ret /*`, want: []string{`.ascii ";#/*//\""`, "nop"}},
		{line: "mov $'\"', %al // it's", want: []string{"mov $'\"', %al"}},
		{line: "nop/* ; ' */ret;;", want: []string{"nop ret"}},
		{line: "nop /* a", want: []string{"nop"}, open: comment},
		{line: "# a */ ; nop", in: comment, want: []string{"nop"}},
		{line: "still", in: comment, open: comment},
		{line: "nop /*/ x", want: []string{"nop"}, open: comment},
		// Clang lets a string span lines, so nothing in it is a comment or code.
		{line: ".ascii \"a\n", want: []string{`.ascii "a`}, open: str},
		{line: "/* x ; nop\n", in: str, open: str},
		{line: "b\" ; nop\n", in: str, want: []string{"nop"}},
		{line: ".ascii \"a\n/* x ; .macro m\nb\" ; nop\n", want: []string{".ascii \"a\n/* x ; .macro m\nb\"", "nop"}},
		{line: "mov $'\"', %al\n", want: []string{"mov $'\"', %al"}},
		{line: "mov %rax, 8/4(%rbx)", want: []string{"mov %rax, 8/4(%rbx)"}},
		{line: ""},
	}
	for _, tt := range tests {
		got, open := lang.SplitClangStatements(tt.line, tt.in)
		assert.True(t, slices.Equal(got, tt.want), "SplitClangStatements(%q, %v) = %q, %v, want %q, %v", tt.line, tt.in, got, open, tt.want, tt.open)
		assert.Equal(t, tt.open, open, "SplitClangStatements(%q, %v) = %q, %v, want %q, %v", tt.line, tt.in, got, open, tt.want, tt.open)
	}
}

func TestCompleteOffersGASDirectivesForClang(t *testing.T) {
	t.Parallel()
	src := ".intel_syntax noprefix\n"
	idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil, "clang")
	labels := func(prefix string) (out []string) {
		for _, it := range idx.Complete("main.s", src, prefix, lang.SyntaxIntel) {
			out = append(out, it.Label)
		}
		return out
	}
	got := labels(".glo")
	assert.Contains(t, got, ".globl", "completions for .glo = %q, want .globl", got)
	got = labels("%ma")
	assert.NotContains(t, got, "%macro", "completions for %%ma = %q, want no NASM directive", got)
}
