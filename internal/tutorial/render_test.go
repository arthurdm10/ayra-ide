package tutorial

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderMarkers(t *testing.T) {
	cases := []struct{ name, in, gas, nasm string }{
		{"no marker", "mov rax, 60", "mov rax, 60", "mov rax, 60"},
		{"one word", "Text after a {{gas:#}}{{nasm:;}} is a comment.", "Text after a # is a comment.", "Text after a ; is a comment."},
		{"two on a line", "{{gas:.quad}}{{nasm:dq}} and {{gas:.byte}}{{nasm:db}}", ".quad and .byte", "dq and db"},
		{"empty side", "A.{{gas:}}{{nasm: Only NASM.}}", "A.", "A. Only NASM."},
		{"spans lines", "{{gas:one\n\ntwo}}{{nasm:three}}", "one\n\ntwo", "three"},
		{"ends in a brace", "{{gas:a}}}{{nasm:b}}", "a}", "b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gas, err := renderMarkers(tc.in, "gas")
			require.NoError(t, err)
			nasm, err := renderMarkers(tc.in, "nasm")
			require.NoError(t, err)
			assert.Equal(t, tc.gas, gas)
			assert.Equal(t, tc.nasm, nasm)
		})
	}
}

// Only a line that starts with three backquotes is a fence.
func TestRenderMarkersCountsFenceLines(t *testing.T) {
	out, err := renderMarkers("A block opens with ``` here. The {{gas:a}}{{nasm:b}} line.", "gas")
	require.NoError(t, err)
	assert.Equal(t, "A block opens with ``` here. The a line.", out)

	_, err = renderMarkers("```sh\necho '```'\nmov {{gas:#}}{{nasm:;}} y\n```\n", "gas")
	require.ErrorContains(t, err, "inside a code block")
	_, err = renderMarkers("```asm\nx\n\nThe {{gas:a}}{{nasm:b}} line.", "gas")
	assert.ErrorContains(t, err, "close the fence")
}

func TestClipKeepsWholeCharacters(t *testing.T) {
	assert.Equal(t, strings.Repeat("a", 39), clip(strings.Repeat("a", 39)+"’s"))
}

func TestRenderMarkersRejects(t *testing.T) {
	for name, in := range map[string]string{
		"gas alone":         "a {{gas:x}} b",
		"nasm alone":        "a {{nasm:x}} b",
		"wrong order":       "{{nasm:x}}{{gas:y}}",
		"space between":     "{{gas:x}} {{nasm:y}}",
		"newline between":   "{{gas:x}}\n{{nasm:y}}",
		"unknown name":      "{{clang:x}}{{nasm:y}}",
		"stray braces":      "int a[1][1] = {{1}};",
		"spans a fence":     "{{gas:a\n```\nb}}{{nasm:c}}",
		"gas before a pair": "{{gas:x}} and {{gas:a}}{{nasm:b}}",
		"brace after":       "{{gas:a}}{{nasm:%{1}}}",
		"inside a fence":    "Text.\n\n```asm\nmov rax, 1 {{gas:#}}{{nasm:;}} one\n```\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, syntax := range []string{"gas", "nasm"} {
				_, err := renderMarkers(in, syntax)
				assert.ErrorContains(t, err, "marker", syntax)
			}
		})
	}
}

func TestFileRenamer(t *testing.T) {
	gas := Variant{Syntax: "gas", Files: map[string][]byte{"main.s": nil, "explore.s": nil, "notes.s": nil, "tests/a.out": nil}}
	nasm := Variant{Syntax: "nasm", Files: map[string][]byte{"main.asm": nil, "explore.asm": nil, "tests/a.out": nil}}
	rename := fileRenamer(gas, nasm)
	for in, want := range map[string]string{
		"Open main.s.":             "Open main.asm.",
		"main.s:8: Error":          "main.asm:8: Error",
		"explore.s and main.s":     "explore.asm and main.asm",
		"domain.s main.so main.sx": "domain.s main.so main.sx",
		"notes.s has no partner":   "notes.s has no partner",
		"main.asm":                 "main.asm",
		"my-main.s, main.s.bak":    "my-main.s, main.s.bak",
		"tests/main.s ./main.s":    "tests/main.s ./main.asm",
	} {
		assert.Equal(t, want, rename(in))
	}
	assert.Equal(t, "Open main.s.", fileRenamer(gas, gas)("Open main.s."))

	// A later variant inherits the first one's other files, and one of those
	// may share the stem: the C source next to the assembly.
	gas.Files["main.c"], nasm.Files["main.c"] = nil, nil
	assert.Equal(t, "main.asm and main.c", fileRenamer(gas, nasm)("main.s and main.c"))
}
