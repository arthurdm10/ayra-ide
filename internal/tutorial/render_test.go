package tutorial

import (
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
	} {
		t.Run(name, func(t *testing.T) {
			for _, syntax := range []string{"gas", "nasm"} {
				_, err := renderMarkers(in, syntax)
				assert.ErrorContains(t, err, "marker", syntax)
			}
		})
	}
}
