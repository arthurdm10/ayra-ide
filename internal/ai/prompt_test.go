package ai

import (
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildPrompt(t *testing.T) {
	src := "mov rax, 1\nmov rdi, 1\nsyscall\nnotreal rax"
	p := BuildPrompt(Grounding{Assembler: "nasm", Syntax: lang.SyntaxIntel, File: "hello.asm", FirstLine: 12, Source: src})
	for _, want := range []string{
		"Assembler: NASM, Intel syntax (destination operand first)",
		"File: hello.asm, lines 12-15",
		"```asm\n" + src + "\n```",
		"- MOV: ",
		"- SYSCALL: ",
		"Debugger state: the program is not paused, so no register or flag values are known.",
	} {
		assert.Contains(t, p, want)
	}
	assert.Equal(t, 1, strings.Count(p, "- MOV: "), "MOV must be listed once")
	assert.NotContains(t, p, "NOTREAL")
	assert.NotContains(t, p, "felixcloutier")
}

func TestBuildPromptPausedATT(t *testing.T) {
	state := []byte(`{"registers":[{"name":"rax","value":"0x000000000000002a"}]}`)
	p := BuildPrompt(Grounding{Assembler: "gas", Syntax: lang.SyntaxATT, File: "a.s", FirstLine: 3, Source: "movq $1, %rax", State: state})
	for _, want := range []string{
		"Assembler: GAS, AT&T syntax (source operand first; % registers, $ immediates)",
		"File: a.s, line 3",
		"Debugger state (the program is paused; JSON, values in hex):\n" + string(state),
	} {
		assert.Contains(t, p, want)
	}
	assert.NotContains(t, p, "not paused")
}

func TestBuildPromptReferenceLine(t *testing.T) {
	p := BuildPrompt(Grounding{Assembler: "gas", Syntax: lang.SyntaxATT, File: "a.s", FirstLine: 1, Source: "addq $1, %rax\nhlt\nrdmsr"})
	assert.Contains(t, p, "\n- ADD: Adds source to destination and stores the sum in destination. Forms: addq imm32, r/m64 | addq imm8, r/m64 | addq r/m64, r64 | addq r64, r/m64. Flags: OF, SF, ZF, AF, PF, CF modified.\n")
	assert.Contains(t, p, "\n- HLT: Halts instruction execution until an external interrupt or reset (Ring 0). Forms: hlt. Flags: none.\n",
		"an editor highlight is not a requirement")
	assert.Contains(t, p, " Requires: RING 0")
	assert.NotContains(t, p, "UNUSUAL")
}

func TestBuildPromptOutfencesSource(t *testing.T) {
	for src, fence := range map[string]string{"nop ; ``": "```", "nop ; ```": "````", "nop ; `````": "``````"} {
		p := BuildPrompt(Grounding{Assembler: "nasm", File: "a.asm", FirstLine: 1, Source: src})
		assert.Contains(t, p, "\n\n"+fence+"asm\n"+src+"\n"+fence+"\n\n")
	}
}

func TestBuildPromptNoReference(t *testing.T) {
	p := BuildPrompt(Grounding{Assembler: "nasm", File: "d.asm", FirstLine: 1, Source: "msg: db 'hi'"})
	assert.NotContains(t, p, "Instruction reference")
}

func TestBuildPromptCapsReference(t *testing.T) {
	words := strings.Fields("mov movzx movsx lea xchg bswap push pop add adc sub sbb inc dec neg mul imul div idiv and or xor not shl shr sar rol ror cmp test")
	require.Len(t, words, 30)
	p := BuildPrompt(Grounding{Assembler: "nasm", File: "m.asm", FirstLine: 1, Source: strings.Join(words, " rax\n")})

	var refs []string
	for line := range strings.SplitSeq(p, "\n") {
		if strings.HasPrefix(line, "- ") {
			refs = append(refs, line)
		}
	}
	require.Len(t, refs, 24)
	for _, line := range refs {
		assert.LessOrEqual(t, strings.Count(line, " | "), 3, line)
	}
}

func TestPromptInsnText(t *testing.T) {
	for src, want := range map[string]string{
		"movq %xmm0, %rax\nret":                  "movq %xmm0, %rax",
		"mov rax, 1; ret":                        "mov rax, 1; ret",
		"nop":                                    "nop",
		"nop # " + strings.Repeat("x", 300):      "nop # " + strings.Repeat("x", 250),
		"nop # a" + strings.Repeat("é", 300):     "nop # a" + strings.Repeat("é", 124),
		"nop #" + strings.Repeat("日", 90) + "\n": "nop #" + strings.Repeat("日", 83),
	} {
		got := promptInsnText([]rune(src))
		assert.Equal(t, want, got)
		assert.LessOrEqual(t, len(got), promptMaxInsn)
	}
}

// TestBuildPromptGroundsSynonymsAndMovq: the reference lines describe the
// instruction the operands select, and an old instruction as an old one.
func TestBuildPromptGroundsSynonymsAndMovq(t *testing.T) {
	att := func(src string) string {
		return BuildPrompt(Grounding{Assembler: "gas", Syntax: lang.SyntaxATT, File: "a.s", FirstLine: 1, Source: src})
	}
	general := att("movq $1, %rax")
	assert.Contains(t, general, "- MOV: ")
	assert.NotContains(t, general, "- MOVQ: ")
	assert.Contains(t, att("movq %xmm0, %rax"), "- MOVQ: ")

	old := att("setz %al\ncmovz %rbx, %rax")
	assert.Contains(t, old, "- SETZ: ")
	assert.Contains(t, old, "- CMOVZ: ")
	assert.NotContains(t, old, "APX")
}

func TestUnverifiedMnemonicsKnowsPrefixesAndTraps(t *testing.T) {
	assert.Empty(t, UnverifiedMnemonics("`lock`, `pause`, `int3`, `endbr64`, `jnbe` and `cmovnae`", "", "gas"))
}
