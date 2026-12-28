package lang

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var foldKindNames = map[FoldKind]string{
	FoldFunction: "func", FoldLabel: "label", FoldMacro: "macro",
	FoldSection: "section", FoldComment: "comment", FoldConditional: "if",
}

// foldStrings returns regions as "kind first-last".
func foldStrings(regions []FoldRegion) []string {
	var out []string
	for _, r := range regions {
		out = append(out, fmt.Sprintf("%s %d-%d", foldKindNames[r.Kind], r.Line, r.End))
	}
	return out
}

func TestFoldRegions(t *testing.T) {
	tests := []struct {
		name, asm, src string
		want           []string
	}{
		{"functions end before the comment of the next", "nasm", `section .text
global _start
_start:
    call print
    mov eax, 60
    syscall

; print writes the text.
print:
    mov eax, 1
    syscall
    ret
`, []string{"section 1-12", "func 3-6", "func 9-12"}},
		{"continued lines are code, not a comment", "nasm", `; one
; two
; three
%define sum(a, b) \
    a + \
    b + \
    1
_start:
    mov eax, \
        1
    ; one \
      two \
      three
    ret
`, []string{"comment 1-3", "func 8-14", "comment 11-13"}},
		{"a plain loop label stays in its function", "gas", `.text
.globl main
main:
    mov $3, %ecx
loop:
    dec %ecx
    jnz loop
    ret
`, []string{"section 1-8", "func 3-8", "label 5-8"}},
		{"code after a ret that nothing jumps to is a function", "gas", `main:
    ret
helper:
    nop
    ret
`, []string{"func 1-2", "func 3-5"}},
		{"code after a jmp that something jumps to is not", "nasm", `main:
    jz other
    jmp done
other:
    nop
done:
    ret
`, []string{"func 1-7", "label 4-5", "label 6-7"}},
		{"local labels", "nasm", `f:
    nop
.loop:
    dec ecx
    jnz short .loop
.done:
    ret
`, []string{"func 1-7", "label 3-5", "label 6-7"}},
		{"numeric labels", "gas", `f:
1:  dec %ecx
    jnz 1b
    ret
`, []string{"func 1-4", "label 2-4"}},
		{"compiler output", "gas", `	.text
	.globl	add
	.type	add, @function
add:
	lea	(%rdi,%rsi), %eax
	ret
	.size	add, .-add
	.p2align 4
	.globl	sub
	.type	sub, @function
sub:
	mov	%edi, %eax
	ret
`, []string{"section 1-13", "func 4-7", "func 11-13"}},
		{"called through the PLT", "gas", `main:
    call helper@PLT
    nop
helper:
    ret
`, []string{"func 1-3", "func 4-5"}},
		{"data labels are not functions", "nasm", `section .data
msg: db "a: b", 10
len: equ $ - msg
section .bss
buf: resb 8
`, []string{"section 1-3", "section 4-5"}},
		{"macros and conditionals", "nasm", `%macro twice 1
  %ifdef X
    call %1
  %endif
.in:
    call %1
%endmacro
%if 1
  %define A
%else
  %define B
%endif
`, []string{"macro 1-7", "if 2-4", "if 8-12"}},
		{"GAS macros", "gas", `.macro push2 a, b
    push \\a
    push \\b
.endm
.ifdef X
    nop
.endif
`, []string{"macro 1-4", "if 5-7"}},
		{"a block without an end is left out", "nasm", "%if 1\nnop\n", nil},
		{"a function ends before a block that outlives it", "nasm", `f:
    nop
    ret
%if 1
g:
    ret
%endif
h:
    ret
`, []string{"func 1-3", "if 4-7", "func 5-6", "func 8-9"}},
		{"comment blocks", "nasm", "; a\n; b\n; c\n\n; d\n; e\n", []string{"comment 1-3"}},
		{"block comments", "gas", "/*\n a\n\n b */\nnop\n", []string{"comment 1-4"}},
		{"one-line functions hide nothing", "gas", "f: ret\ng: ret\n", nil},
		{"empty", "gas", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, foldStrings(FoldRegions("t.s", tc.src, tc.asm)))
		})
	}
}

// TestFoldRegionsNest checks the shape of the regions in every source that ships
// with the IDE.
func TestFoldRegionsNest(t *testing.T) {
	sources := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		asm := map[string]string{".s": "gas", ".S": "gas", ".asm": "nasm", ".inc": "nasm"}[filepath.Ext(path)]
		if asm == "" {
			return nil
		}
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		sources++
		src := string(raw)
		regions := FoldRegions(path, src, asm)
		for i, r := range regions {
			assert.Less(t, r.Line, r.End, "%s: %+v hides nothing", path, r)
			assert.LessOrEqual(t, r.End, strings.Count(src, "\n")+1, "%s: %+v is outside the text", path, r)
			for _, o := range regions[i+1:] {
				assert.Less(t, r.Line, o.Line, "%s: %+v and %+v are out of order", path, r, o)
				assert.True(t, o.Line > r.End || o.End <= r.End, "%s: %+v and %+v cross", path, r, o)
			}
		}
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, sources, 50, "sources found")
}

func BenchmarkFoldRegions(b *testing.B) {
	src := strings.Repeat("label:\n    mov rax, 1\n    jnz label\n    ret\n", 12_500)
	for b.Loop() {
		FoldRegions("t.s", src, "gas")
	}
}
