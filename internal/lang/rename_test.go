package lang

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// offsetOf returns the rune offset of the nth (0-based) occurrence of sub in src.
func offsetOf(t *testing.T, src, sub string, nth int) int {
	t.Helper()
	idx := -1
	from := 0
	for i := 0; i <= nth; i++ {
		j := strings.Index(src[from:], sub)
		require.GreaterOrEqual(t, j, 0, "occurrence %d of %q not found in %q", nth, sub, src)
		idx = from + j
		from = idx + len(sub)
	}
	return len([]rune(src[:idx]))
}

func TestValidateSymbolName(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"total", "_x1", ".loop"} {
		assert.NoError(t, ValidateSymbolName(ok, "nasm"), "ValidateSymbolName(%q)", ok)
	}
	for _, bad := range []string{"", ".", "$", "$foo", "1abc", "a-b", "rax", "RAX", "mov"} {
		assert.Error(t, ValidateSymbolName(bad, "nasm"), "ValidateSymbolName(%q) = nil, want an error", bad)
	}
}

func TestRenameEditsAcrossFiles(t *testing.T) {
	t.Parallel()
	main := "%include \"lib.inc\"\n_start:\n    call helper\n    ret\nhelper:\n    ret\n"
	lib := "; helper is here\nfoo:\n    call helper\nmsg: db \"helper\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"main.asm": main, "lib.inc": lib}, nil, "")

	old, edits, count, err := idx.RenameEdits("main.asm", offsetOf(t, main, "helper", 0), "worker")
	require.NoError(t, err, "RenameEdits")
	require.Equal(t, "helper", old)
	require.Equal(t, 3, count)
	require.Len(t, edits, 2)
	want := "%include \"lib.inc\"\n_start:\n    call worker\n    ret\nworker:\n    ret\n"
	assert.Equal(t, want, edits["main.asm"])
	want = "; helper is here\nfoo:\n    call worker\nmsg: db \"helper\"\n"
	assert.Equal(t, want, edits["lib.inc"], "lib.inc = %q, want %q (comment and string untouched)", edits["lib.inc"], want)
}

func TestRenameEditsRewritesQualifiedLocals(t *testing.T) {
	t.Parallel()
	src := "_start:\n.loop:\n    dec rcx\n    jnz .loop\n    jmp _start.loop\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	_, edits, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, "_start", 0), "entry")
	require.NoError(t, err, "RenameEdits")
	want := "entry:\n.loop:\n    dec rcx\n    jnz .loop\n    jmp entry.loop\n"
	require.Equal(t, want, edits["a.asm"])
}

func TestRenameEditsLocalScope(t *testing.T) {
	t.Parallel()
	src := "a:\n.loop:\n    jmp .loop\nb:\n.loop:\n    jmp .loop\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, ".loop", 0), ".again")
	require.NoError(t, err, "RenameEdits")
	want := "a:\n.again:\n    jmp .again\nb:\n.loop:\n    jmp .loop\n"
	require.Equal(t, want, edits["a.asm"])
	require.Equal(t, 2, count)
}

func TestRenameEditsRejectsCollision(t *testing.T) {
	t.Parallel()
	src := "_start:\n    call helper\n    ret\nhelper:\n    ret\n\n\n\nother:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"main.asm": src}, nil, "")
	_, edits, _, err := idx.RenameEdits("main.asm", offsetOf(t, src, "helper", 0), "other")
	require.Error(t, err)
	require.Equal(t, `"other" is already defined at main.asm:9`, err.Error())
	require.Nil(t, edits, "edits = %v, want none", edits)
}

func TestRenameEditsRejectsKindChange(t *testing.T) {
	t.Parallel()
	src := "a:\n.loop:\n    jmp .loop\n    call helper\nhelper:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	_, _, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, ".loop", 0), "done")
	assert.Error(t, err, ".loop -> done succeeded, want an error")
	_, _, _, err = idx.RenameEdits("a.asm", offsetOf(t, src, "helper", 0), ".helper")
	assert.Error(t, err, "helper -> .helper succeeded, want an error")
}

func TestRenameEditsNoSymbol(t *testing.T) {
	t.Parallel()
	src := "_start: ; the entry\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	_, _, _, err := idx.RenameEdits("a.asm", offsetOf(t, src, "entry", 0), "x")
	require.Error(t, err)
	require.Equal(t, "no symbol at cursor", err.Error())
}

func TestRenameEditsLeavesBacktickAndEscapedStrings(t *testing.T) {
	t.Parallel()
	// NASM escapes only inside backticks; GAS escapes inside "...".
	src := "_start:\n    call helper\nmsg: db `helper, ok`, `\\` helper`, 0\nhelper:\n    ret\n"
	gas := "s: .ascii \"\\\" helper\"\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src, "b.s": gas}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, "helper", 0), "worker")
	require.NoError(t, err, "RenameEdits")
	want := "_start:\n    call worker\nmsg: db `helper, ok`, `\\` helper`, 0\nworker:\n    ret\n"
	require.Equal(t, want, edits["a.asm"])
	require.Equal(t, 2, count)
	require.NotContains(t, edits, "b.s", "the name is inside a GAS string")
}

func TestRenameEditsGASLocalsAreFileScoped(t *testing.T) {
	t.Parallel()
	src := "a:\n    jmp .Lshared\nb:\n.Lshared:\n    ret\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.s", offsetOf(t, src, ".Lshared:", 0), ".Ldone")
	require.NoError(t, err, "RenameEdits")
	want := "a:\n    jmp .Ldone\nb:\n.Ldone:\n    ret\n"
	require.Equal(t, want, edits["a.s"], "got %q (count %d), want %q (count 2): the jump from a must be renamed with the label under b", edits["a.s"], count, want)
	require.Equal(t, 2, count, "got %q (count %d), want %q (count 2): the jump from a must be renamed with the label under b", edits["a.s"], count, want)
}

func TestRenameEditsNASMBackslashEndsNoString(t *testing.T) {
	t.Parallel()
	src := "msg: db 0\nptrs: dq \"C:\\\", msg\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, "msg:", 0), "text")
	require.NoError(t, err, "RenameEdits")
	want := "text: db 0\nptrs: dq \"C:\\\", text\n"
	require.Equal(t, want, edits["a.asm"], "got %q (count %d), want %q (count 2): in NASM a backslash before the closing quote is a literal", edits["a.asm"], count, want)
	require.Equal(t, 2, count, "got %q (count %d), want %q (count 2): in NASM a backslash before the closing quote is a literal", edits["a.asm"], count, want)
}

func TestCaretAfterNASMBackslashStringFindsTheSymbol(t *testing.T) {
	t.Parallel()
	src := "msg: db 0\nptrs: dq \"C:\\\", msg\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	caret := offsetOf(t, src, "msg", 1)
	def, ok := idx.ResolveDefinition("a.asm", caret)
	require.True(t, ok, "ResolveDefinition = %+v, %v; want line 1: the caret is on code after a NASM \"C:\\\" string", def, ok)
	require.Equal(t, 1, def.Line, "ResolveDefinition = %+v, %v; want line 1: the caret is on code after a NASM \"C:\\\" string", def, ok)
	_, useEdits, useCount, useErr := idx.RenameEdits("a.asm", caret, "text")
	require.NoError(t, useErr, "RenameEdits from the use")
	require.Equal(t, 2, useCount, "RenameEdits from the use = %q; want 2 edits", useEdits["a.asm"])
	for _, off := range []int{-5, len(src) + 10} {
		idx.FindReferences("a.asm", off) // must not panic
	}
}

func TestUnclosedStringEOLAndEOF(t *testing.T) {
	t.Parallel()
	src := "helper:\n    ret\nmsg: db \"helper"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "")
	def, ok := idx.ResolveDefinition("a.asm", len([]rune(src)))
	require.False(t, ok, "ResolveDefinition at EOF in unclosed string = %+v, want false", def)
	name, refs := idx.FindReferences("a.asm", len([]rune(src)))
	require.Empty(t, name, "FindReferences at EOF in unclosed string")
	require.Empty(t, refs, "FindReferences at EOF in unclosed string")
	_, _, _, err := idx.RenameEdits("a.asm", len([]rune(src)), "worker")
	require.Error(t, err, "RenameEdits at EOF in unclosed string succeeded, want error")

	withNL := src + "\nnext:\n    ret\n"
	eolOff := offsetOf(t, withNL, "\nnext:", 0)
	idxNL := BuildWorkspaceIndex(map[string]string{"a.asm": withNL}, nil, "")
	def, ok = idxNL.ResolveDefinition("a.asm", eolOff)
	require.False(t, ok, "ResolveDefinition at EOL in unclosed string = %+v, want false", def)
	name, refs = idxNL.FindReferences("a.asm", eolOff)
	require.Empty(t, name, "FindReferences at EOL in unclosed string")
	require.Empty(t, refs, "FindReferences at EOL in unclosed string")
	_, _, _, err = idxNL.RenameEdits("a.asm", eolOff, "worker")
	require.Error(t, err, "RenameEdits at EOL in unclosed string succeeded, want error")
}

func TestRenameEditsLocalRewritesQualifiedRefs(t *testing.T) {
	t.Parallel()
	a := "foo:\n.loop:\n    dec rcx\n    jnz .loop\nbar:\n.loop:\n    jmp bar.loop\n"
	b := "entry:\n    jmp foo.loop\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": a, "b.asm": b}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, a, ".loop", 0), ".again")
	require.NoError(t, err, "RenameEdits")
	wantA := "foo:\n.again:\n    dec rcx\n    jnz .again\nbar:\n.loop:\n    jmp bar.loop\n"
	wantB := "entry:\n    jmp foo.again\n"
	require.Equal(t, wantA, edits["a.asm"])
	require.Equal(t, wantB, edits["b.asm"])
	require.Equal(t, 3, count)
}

// TestRenameEditsAfterUnclosedCharacter: GAS needs no closing quote after a
// character, so the operand and the comment behind one are not quoted text.
func TestRenameEditsAfterUnclosedCharacter(t *testing.T) {
	t.Parallel()
	src := ".data\nbuf: .byte 0\n.text\n    movb $'a, buf(%rip)   # see buf\n    cmpb $'\\', buf(%rip) # it's buf\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "")
	_, edits, count, err := idx.RenameEdits("a.s", offsetOf(t, src, "buf(", 0), "dst")
	require.NoError(t, err, "RenameEdits")
	want := ".data\ndst: .byte 0\n.text\n    movb $'a, dst(%rip)   # see buf\n    cmpb $'\\', dst(%rip) # it's buf\n"
	require.Equal(t, want, edits["a.s"])
	require.Equal(t, 3, count)
}

// TestRenameEditsLocalAcrossEquate: NASM keeps the scope of a local label past
// `len: equ 5`, which is a constant and no label.
func TestRenameEditsLocalAcrossEquate(t *testing.T) {
	t.Parallel()
	src := "foo:\n.loop:\n\tnop\nlen: equ 5\n\tjmp .loop\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.asm": src}, nil, "nasm")
	_, edits, count, err := idx.RenameEdits("a.asm", offsetOf(t, src, ".loop", 0)+1, ".next")
	require.NoError(t, err, "RenameEdits")
	require.Equal(t, strings.ReplaceAll(src, ".loop", ".next"), edits["a.asm"])
	require.Equal(t, 2, count)
	for _, sym := range idx.UnreferencedLabels("a.asm") {
		assert.NotEqual(t, ".loop", sym.Name, ".loop is reported as unreferenced: %+v", sym)
	}
}

// TestSymbolAtCaretAfterUnclosedCharacter: the caret after $'a is in code, but
// the a before it is a character and not the label a.
func TestSymbolAtCaretAfterUnclosedCharacter(t *testing.T) {
	t.Parallel()
	src := "a:\n\tmovb $'a, %al\n"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "gas")
	off := offsetOf(t, src, ",", 0)
	def, ok := idx.ResolveDefinition("a.s", off)
	assert.False(t, ok, "ResolveDefinition = %+v, want none", def)
	name, refs := idx.FindReferences("a.s", off)
	assert.Empty(t, name)
	assert.Nil(t, refs)
	name, refs = idx.FindReferences("a.s", 1)
	assert.Equal(t, "a", name, "FindReferences after the label")
	assert.Len(t, refs, 1, "FindReferences after the label")
}

// TestCompleteReadsQuotesByDocument: without a selected assembler, the file
// name decides what a comment is, also for the quote of an include.
func TestCompleteReadsQuotesByDocument(t *testing.T) {
	t.Parallel()
	src := "/* .include \"inc/"
	idx := BuildWorkspaceIndex(map[string]string{"a.s": src, "inc/math.s": ""}, []string{"a.s", "inc/math.s"}, "")
	for _, item := range idx.Complete("a.s", src, "", SyntaxATT) {
		require.NotEqual(t, CompletionKind("file"), item.Kind, "got the file %q inside a block comment", item.Label)
	}
}
