package tutorial

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestResolveAnchors(t *testing.T) {
	gasSrc := strings.Join([]string{
		".intel_syntax noprefix",
		".section .text",
		".global _start",
		"_start:",
		"    # comment after label",
		"    mov rax, 1       # @round-10",
		"    mov rbx, 2       # @round-1",
		"    # \"@in-comment\" inside comment",
		"    .ascii \"@in-str\"",
		"loop_top:",
		"    dec rcx",
		"    jnz loop_top",
	}, "\n") + "\n"

	// Marker resolves in a comment and @round-1 does not match @round-10.
	line, ok := Resolve(Anchor{Marker: "@round-1"}, "main.s", gasSrc, "gas")
	assert.True(t, ok, "@round-1: got %d, %v; want 7, true", line, ok)
	assert.Equal(t, 7, line, "@round-1: got %d, %v; want 7, true", line, ok)
	line, ok = Resolve(Anchor{Marker: "@round-10"}, "main.s", gasSrc, "gas")
	assert.True(t, ok, "@round-10: got %d, %v; want 6, true", line, ok)
	assert.Equal(t, 6, line, "@round-10: got %d, %v; want 6, true", line, ok)
	// Marker text inside a string literal does not resolve.
	line, ok = Resolve(Anchor{Marker: "@in-str"}, "main.s", gasSrc, "gas")
	assert.False(t, ok, "@in-str: got %d, %v; want false", line, ok)
	// Marker text in code does not resolve.
	line, ok = Resolve(Anchor{Marker: "mov"}, "main.s", gasSrc, "gas")
	assert.False(t, ok, "code word mov: got %d, %v; want false", line, ok)
	// Label on its own line resolves to the next instruction line (GAS).
	line, ok = Resolve(Anchor{Label: "_start"}, "main.s", gasSrc, "gas")
	assert.True(t, ok, "label _start (GAS): got %d, %v; want 6, true", line, ok)
	assert.Equal(t, 6, line, "label _start (GAS): got %d, %v; want 6, true", line, ok)
	// Offset 1 moves one line down.
	line, ok = Resolve(Anchor{Marker: "@round-10", Offset: 1}, "main.s", gasSrc, "gas")
	assert.True(t, ok, "offset +1: got %d, %v; want 7, true", line, ok)
	assert.Equal(t, 7, line, "offset +1: got %d, %v; want 7, true", line, ok)
	// NASM label resolves to next instruction line.
	nasmSrc := "section .text\nglobal _start\n_start:\n    ; note\n    mov rax, 42\n"
	line, ok = Resolve(Anchor{Label: "_start"}, "main.asm", nasmSrc, "nasm")
	assert.True(t, ok, "label _start (NASM): got %d, %v; want 5, true", line, ok)
	assert.Equal(t, 5, line, "label _start (NASM): got %d, %v; want 5, true", line, ok)
	// Fallback Line used when marker and label are absent, clamped to last line.
	line, ok = Resolve(Anchor{Marker: "@missing", Line: 4}, "main.s", gasSrc, "gas")
	assert.True(t, ok, "fallback line 4: got %d, %v; want 4, true", line, ok)
	assert.Equal(t, 4, line, "fallback line 4: got %d, %v; want 4, true", line, ok)
	line, ok = Resolve(Anchor{Line: 999}, "main.s", gasSrc, "gas")
	assert.True(t, ok, "clamped line 999: got %d, %v; want 12, true", line, ok)
	assert.Equal(t, 12, line, "clamped line 999: got %d, %v; want 12, true", line, ok)
	// After three lines are inserted above, markers and labels follow their instructions.
	shifted := "\n\n\n" + gasSrc
	for _, tc := range []struct {
		a    Anchor
		want int
	}{
		{Anchor{Marker: "@round-1"}, 10},
		{Anchor{Marker: "@round-10"}, 9},
		{Anchor{Label: "_start"}, 9},
		{Anchor{Label: "loop_top"}, 14},
	} {
		line, ok := Resolve(tc.a, "main.s", shifted, "gas")
		assert.True(t, ok, "shifted %+v: got %d, %v; want %d, true", tc.a, line, ok, tc.want)
		assert.Equal(t, tc.want, line, "shifted %+v: got %d, %v; want %d, true", tc.a, line, ok, tc.want)
	}
	// Empty anchor returns ok == false.
	line, ok = Resolve(Anchor{}, "main.s", gasSrc, "gas")
	assert.False(t, ok, "empty anchor: got %d, %v; want false", line, ok)
}

func TestAnchorsFollowAssembler(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, assembler, src string
		a                    Anchor
		want                 int
	}{
		{"marker after a separator", "gas", "nop; @m\nnop # @m\n", Anchor{Marker: "@m"}, 2},
		{"marker in a comment", "nasm", "nop; @m\nnop # @m\n", Anchor{Marker: "@m"}, 1},
		{"marker in a spanning comment", "gas", "nop\n/* a\n @m\n*/ nop\n", Anchor{Marker: "@m"}, 3},
		{"label after a separator", "clang", "nop; go: nop\n", Anchor{Label: "go"}, 1},
		{"label in a comment", "nasm", "nop; go: nop\ngo: nop\n", Anchor{Label: "go"}, 2},
		{"label in a spanning comment", "gas", "/*\ngo: nop\n*/\ngo:\n nop\n", Anchor{Label: "go"}, 5},
	} {
		line, ok := Resolve(tc.a, "main.asm", tc.src, tc.assembler)
		assert.True(t, ok, "%s: Resolve = %d, %v, want %d", tc.name, line, ok, tc.want)
		assert.Equal(t, tc.want, line, "%s: Resolve = %d, %v, want %d", tc.name, line, ok, tc.want)
	}
}

func TestSourceUsesFollowsAssembler(t *testing.T) {
	t.Parallel()
	step := Step{Objectives: []Objective{{ID: "u", Check: Check{Kind: "source_uses", Mnemonic: "imul"}}}}
	for assembler, want := range map[string]int{"gas": 1, "clang": 1, "nasm": 0} {
		in := Inputs{Assembler: assembler, Built: true, BuiltSource: "nop; imul %rax, %rbx\n"}
		got := Evaluate(step, in, nil)
		assert.Len(t, got, want, "%s: Evaluate = %q, want %d passed", assembler, got, want)
	}
}
