package lang_test

import (
	"slices"
	"strings"
	"testing"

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

	if s, ok := find(".data"); !ok || s.Kind != lang.SymbolSection || s.Line != 1 {
		t.Errorf(".data symbol = %+v (ok=%v)", s, ok)
	}
	if s, ok := find("msg"); !ok || s.Kind != lang.SymbolLabel || s.Section != ".data" || !strings.Contains(s.Comment, "greeting") {
		t.Errorf("msg symbol = %+v (ok=%v)", s, ok)
	}
	if s, ok := find("BUF_LEN"); !ok || s.Kind != lang.SymbolEqu {
		t.Errorf("BUF_LEN symbol = %+v (ok=%v)", s, ok)
	}
	if s, ok := find("SAVE_REGS"); !ok || s.Kind != lang.SymbolMacro {
		t.Errorf("SAVE_REGS symbol = %+v (ok=%v)", s, ok)
	}
	if s, ok := find("_start"); !ok || s.Kind != lang.SymbolLabel || s.Section != ".text" {
		t.Errorf("_start symbol = %+v (ok=%v)", s, ok)
	}
	if s, ok := find(".loop"); !ok || s.Kind != lang.SymbolLocalLabel || s.Parent != "_start" {
		t.Errorf(".loop symbol = %+v (ok=%v)", s, ok)
	}
	if _, ok := find("fake"); ok {
		t.Error("should ignore label inside string literal")
	}
	if _, ok := find("other"); ok {
		t.Error("should ignore label inside comment")
	}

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
	if s, ok := nfind(".bss"); !ok || s.Kind != lang.SymbolSection {
		t.Errorf("NASM .bss = %+v (ok=%v)", s, ok)
	}
	if s, ok := nfind("buf"); !ok || s.Kind != lang.SymbolLabel || s.Section != ".bss" {
		t.Errorf("NASM buf = %+v (ok=%v)", s, ok)
	}
	if s, ok := nfind("SYS_EXIT"); !ok || s.Kind != lang.SymbolMacro {
		t.Errorf("NASM SYS_EXIT = %+v (ok=%v)", s, ok)
	}
	if s, ok := nfind("PUSH_ALL"); !ok || s.Kind != lang.SymbolMacro {
		t.Errorf("NASM PUSH_ALL = %+v (ok=%v)", s, ok)
	}
	if s, ok := nfind(".done"); !ok || s.Kind != lang.SymbolLocalLabel || s.Parent != "_start" {
		t.Errorf("NASM .done = %+v (ok=%v)", s, ok)
	}
}

func TestExtractIncludes(t *testing.T) {
	t.Parallel()

	src := `.include "lib/io.s"
%include 'macros.inc'
%include "defs.inc"
`
	incs := lang.ExtractIncludes("main.asm", src, "")
	if len(incs) != 3 {
		t.Fatalf("got %d includes, want 3 (%+v)", len(incs), incs)
	}
	wants := []string{"lib/io.s", "macros.inc", "defs.inc"}
	runes := []rune(src)
	for i, w := range wants {
		if incs[i].Target != w {
			t.Errorf("inc[%d].Target = %q, want %q", i, incs[i].Target, w)
		}
		if got := string(runes[incs[i].Start:incs[i].End]); got != w {
			t.Errorf("inc[%d] slice = %q, want %q", i, got, w)
		}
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
	if !ok || target.Kind != lang.TargetInclude || target.DocID != "inc/math.inc" || target.Line != 1 {
		t.Fatalf("include goto-def = %+v (ok=%v)", target, ok)
	}

	// Path traversal rejected.
	travOff := strings.Index(mainSrc, "../../etc/passwd") + 2
	if _, ok := idx.ResolveDefinition("main.asm", travOff); ok {
		t.Error("expected traversal include path to be rejected")
	}

	// Cross-file symbol goto-def.
	callOff := strings.Index(mainSrc, "sum_vec") + 2
	target, ok = idx.ResolveDefinition("main.asm", callOff)
	if !ok || target.Kind != lang.TargetSymbol || target.DocID != "inc/math.inc" || target.Line != 2 {
		t.Fatalf("sum_vec goto-def = %+v (ok=%v)", target, ok)
	}

	// Local label scoping: .done inside _start vs .done inside helper.
	firstJmpDone := strings.Index(mainSrc, "jmp .done") + 5
	t1, ok := idx.ResolveDefinition("main.asm", firstJmpDone)
	if !ok || t1.Line != 7 {
		t.Errorf("_start .done goto-def = %+v (ok=%v), want line 7", t1, ok)
	}
	secondJmpDone := strings.LastIndex(mainSrc, "jmp .done") + 5
	t2, ok := idx.ResolveDefinition("main.asm", secondJmpDone)
	if !ok || t2.Line != 11 {
		t.Errorf("helper .done goto-def = %+v (ok=%v), want line 11", t2, ok)
	}

	// Find references for sum_vec.
	sym, refs := idx.FindReferences("main.asm", callOff)
	if sym != "sum_vec" {
		t.Fatalf("FindReferences sym = %q, want sum_vec", sym)
	}
	if len(refs) != 2 {
		t.Fatalf("FindReferences len = %d (%+v), want 2", len(refs), refs)
	}
	hasDef, hasUse := false, false
	for _, r := range refs {
		if r.DocID == "inc/math.inc" && r.IsDef {
			hasDef = true
		}
		if r.DocID == "main.asm" && !r.IsDef {
			hasUse = true
		}
	}
	if !hasDef || !hasUse {
		t.Errorf("expected def in inc/math.inc and use in main.asm, got %+v", refs)
	}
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
	if !foundFile {
		t.Errorf("include completion missing inc/math.inc, got %+v", items)
	}
}

func TestCommentAndQuoteScannersKnowEveryLiteral(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ code, comment string }{
		{"db `a;b` ", "; c"},
		{".ascii \"a\\\";b\" ", "# c"},
		{"mov rax, 60 ", "; exit"},
	} {
		if lang.InComment(tc.code, "") || !lang.InComment(tc.code+tc.comment, "") {
			t.Errorf("InComment does not see %q start after %q", tc.comment, tc.code)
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
		if got := lang.HasUnclosedQuote(tc.s, ""); got != tc.want {
			t.Errorf("HasUnclosedQuote(%q) = %v, want %v", tc.s, got, tc.want)
		}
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
		if !slices.Equal(got, tt.want) || open != tt.open {
			t.Errorf("SplitClangStatements(%q, %v) = %q, %v, want %q, %v", tt.line, tt.in, got, open, tt.want, tt.open)
		}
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
	if got := labels(".glo"); !slices.Contains(got, ".globl") {
		t.Errorf("completions for .glo = %q, want .globl", got)
	}
	if got := labels("%ma"); slices.Contains(got, "%macro") {
		t.Errorf("completions for %%ma = %q, want no NASM directive", got)
	}
}
