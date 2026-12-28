package lang_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// mnemonicsOf returns the words of src that are coloured as instructions.
func mnemonicsOf(src, assembler string) []string {
	runes := []rune(src)
	var out []string
	for _, tok := range lang.TokenizeX86(src, assembler) {
		if tok.Kind == lang.TokenMnemonic || tok.Kind == lang.TokenUnusualMnemonic {
			out = append(out, string(runes[tok.Start:tok.End]))
		}
	}
	return out
}

func TestMnemonicsAreOnlyInInstructionPosition(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		src, assembler string
		want           []string
	}{
		{"call wait", "gas", []string{"call"}},
		{"jmp pause", "gas", []string{"jmp"}},
		{"lea wait(%rip), %rdi", "gas", []string{"lea"}},
		{".globl wait, pause", "gas", nil},
		{"wait:", "gas", nil},
		{"wait", "gas", []string{"wait"}},
		{"wait: wait; pause", "gas", []string{"wait", "pause"}},
		{"1: lock add [wait], eax", "gas", []string{"lock", "add"}},
		{"rep movsb\nnotrack jmp rax", "gas", []string{"rep", "movsb", "jmp"}},
		{"{vex} vaddps xmm0, xmm1, xmm2", "gas", []string{"vaddps"}},
		{"my_macro wait", "gas", nil},
		{"mov rax, /* two\nlines */ wait", "gas", []string{"mov"}},
		{"wait", "nasm", []string{"wait"}},
		{"global wait\ncall wait", "nasm", []string{"call"}},
		{"start wait\n.again pause\n%%done: wait", "nasm", []string{"wait", "pause", "wait"}},
		{"times 4 nop\n%macro m 0\nret\n%endmacro", "nasm", []string{"nop", "ret"}},
		{"mov rax, \\\n wait", "nasm", []string{"mov"}},
		{"%define S syscall", "nasm", []string{"syscall"}},
		{"%define wait mov", "gas", []string{"mov"}},
		{"%xdefine S syscall", "clang", []string{"syscall"}},
		{"#define X mov", "nasm", []string{"mov"}},
		{"%1 mov eax, 1", "nasm", []string{"mov"}},
		{"%1 mov eax, 1", "gas", []string{"mov"}},
		{"cs nop\nds nop\naddr16 nop\nrex.wrxb nop", "gas", []string{"nop", "nop", "nop", "nop"}},
	} {
		assert.Equal(t, tc.want, mnemonicsOf(tc.src, tc.assembler), "%s %q", tc.assembler, tc.src)
	}
}

func TestOperandWordsKeepRegistersAndSizes(t *testing.T) {
	t.Parallel()

	tokens := lang.TokenizeX86("mov rax, qword ptr [rbx]", "gas")
	require.Len(t, tokens, 5)
	assert.Equal(t, lang.TokenRegister, tokens[1].Kind)
	assert.Equal(t, lang.TokenDirective, tokens[2].Kind)
	assert.Equal(t, lang.TokenDirective, tokens[3].Kind)
	assert.Equal(t, lang.TokenRegister, tokens[4].Kind)
}

func TestHoverGASFunctionNamedLikeAnInstruction(t *testing.T) {
	t.Parallel()

	lookup := func(name string) (string, string, string, string, bool) {
		if name == "wait" {
			return "label", "main.s:9", "", "wait:", true
		}
		return "", "", "", "", false
	}
	for _, src := range []string{"call wait", "jmp wait", "lea wait(%rip), %rdi", ".globl wait", "wait:"} {
		doc, ok := lang.HoverAt(src, strings.Index(src, "wait"), lang.SyntaxATT, "gas", nil, lookup)
		require.True(t, ok, src)
		assert.Equal(t, "label: wait", doc.Title, src)
	}
	doc, ok := lang.HoverAt("wait", 0, lang.SyntaxATT, "gas", nil, lookup)
	require.True(t, ok)
	assert.Equal(t, "WAIT", doc.Title)
}

func TestRenameAMacroNamedLikeAnInstructionRenamesItsCalls(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		assembler, old, src, want string
	}{
		{
			"gas", "pause",
			".macro pause\n    nop\n.endm\n_start:\n    pause\n    pause\n",
			".macro rest\n    nop\n.endm\n_start:\n    rest\n    rest\n",
		},
		{
			"nasm", "pause",
			"%macro pause 0\n    nop\n%endmacro\n_start:\n    pause\n",
			"%macro rest 0\n    nop\n%endmacro\n_start:\n    rest\n",
		},
		{
			// NASM does not expand a macro inside itself, so "push" in the body
			// is the instruction.
			"nasm", "push",
			"%macro push 1-*\n%rep %0\n    push %1\n%rotate 1\n%endrep\n%endmacro\n_start:\n    push rax, rbx\n",
			"%macro rest 1-*\n%rep %0\n    push %1\n%rotate 1\n%endrep\n%endmacro\n_start:\n    rest rax, rbx\n",
		},
	} {
		idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": tc.src}, nil, tc.assembler)
		_, edits, _, err := idx.RenameEdits("main.s", strings.Index(tc.src, tc.old), "rest")
		require.NoError(t, err, "%s %s", tc.assembler, tc.old)
		assert.Equal(t, tc.want, edits["main.s"], "%s %s", tc.assembler, tc.old)
	}
}

func TestRenameALabelNamedLikeAnInstructionKeepsTheInstruction(t *testing.T) {
	t.Parallel()

	for _, assembler := range []string{"gas", "nasm"} {
		// NASM reserves instruction names, but "ins" alone is one it allows.
		src := "ins:\n    ins\n    jmp ins\n"
		idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil, assembler)
		_, edits, _, err := idx.RenameEdits("main.s", 0, "top")
		require.NoError(t, err, assembler)
		assert.Equal(t, "top:\n    ins\n    jmp top\n", edits["main.s"], assembler)
	}
}

func TestRenameNamesGASRefuses(t *testing.T) {
	t.Parallel()

	label := "start:\n    jmp start\n"
	macro := ".macro save\n    nop\n.endm\n_start:\n    save\n"
	for _, tc := range []struct {
		src, old, name string
		ok             bool
	}{
		{label, "start", "wait", true},
		{label, "start", "pause", true},
		{label, "start", "mov", true},
		{label, "start", "ptr_end", true},
		{label, "start", "and", false},
		{label, "start", "OR", false},
		{label, "start", "xor", false},
		{label, "start", "not", false},
		{label, "start", "shl", false},
		{label, "start", "shr", false},
		{label, "start", "mod", false},
		{label, "start", "eq", false},
		{label, "start", "ne", false},
		{label, "start", "lt", false},
		{label, "start", "le", false},
		{label, "start", "gt", false},
		{label, "start", "ge", false},
		{label, "start", "offset", false},
		{label, "start", "ptr", false},
		{label, "start", "byte", false},
		{label, "start", "near", false},
		{macro, "save", "mov", false},
		{macro, "save", "wait", false},
		{macro, "save", "repz", false},
		{macro, "save", "keep", true},
	} {
		idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": tc.src}, nil, "gas")
		_, _, _, err := idx.RenameEdits("main.s", strings.Index(tc.src, tc.old), tc.name)
		assert.Equal(t, tc.ok, err == nil, "%s -> %s: %v", tc.old, tc.name, err)
	}
}

func TestRenameToAnInstructionNameDependsOnTheAssembler(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"wait", "pause"} {
		assert.NoError(t, lang.ValidateSymbolName(name, "gas"), name)
		assert.Error(t, lang.ValidateSymbolName(name, "nasm"), name)
	}

	src := ".globl delay\ndelay:\n    wait\n    call delay\n"
	idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": src}, nil, "gas")
	_, edits, _, err := idx.RenameEdits("main.s", strings.Index(src, "delay:"), "wait")
	require.NoError(t, err)
	renamed := edits["main.s"]
	assert.Equal(t, ".globl wait\nwait:\n    wait\n    call wait\n", renamed)

	// Renaming the function back leaves the instruction alone.
	idx = lang.BuildWorkspaceIndex(map[string]string{"main.s": renamed}, nil, "gas")
	_, edits, _, err = idx.RenameEdits("main.s", strings.Index(renamed, "wait:"), "delay")
	require.NoError(t, err)
	assert.Equal(t, src, edits["main.s"])
}

func TestRenameReachesDefineValuesAndNewNamesFollowTheAssembler(t *testing.T) {
	t.Parallel()

	src := "outs:\n    ret\n%define P outs\n    call P\n"
	idx := lang.BuildWorkspaceIndex(map[string]string{"main.asm": src}, nil, "nasm")
	_, edits, _, err := idx.RenameEdits("main.asm", 0, "done")
	require.NoError(t, err)
	assert.Equal(t, "done:\n    ret\n%define P done\n    call P\n", edits["main.asm"])

	for _, name := range []string{"le", "offset", "mod", "word"} {
		assert.NoError(t, lang.ValidateSymbolName(name, "nasm"), name)
		assert.Error(t, lang.ValidateSymbolName(name, "gas"), name)
	}
}
