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
