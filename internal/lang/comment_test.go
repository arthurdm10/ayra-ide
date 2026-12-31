package lang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToggleComment(t *testing.T) {
	const gas, nasm, clang = "gas", "nasm", "clang"
	tests := []struct {
		name        string
		asm         string
		first, last int
		src, want   string
	}{
		{"GAS line", gas, 2, 2, "a:\n    nop\n    ret\n", "a:\n    # nop\n    ret\n"},
		{"Clang line", clang, 2, 2, "a:\n\tnop\n", "a:\n\t# nop\n"},
		{"NASM line", nasm, 2, 2, "a:\n    nop\n", "a:\n    ; nop\n"},
		{"blank lines stay", gas, 1, 4, "nop\n\n  \t\nret", "# nop\n\n  \t\n# ret"},
		{"only blank lines", gas, 1, 2, "\n  \nnop\n", "\n  \nnop\n"},
		{"range past the end", gas, 0, 9, "nop\n", "# nop\n"},
		{"range outside", gas, 5, 9, "nop\n", "nop\n"},
		{"CRLF", nasm, 1, 3, "nop\r\n\r\nret\r\n", "; nop\r\n\r\n; ret\r\n"},
		{"some lines are comments", gas, 1, 2, "# x\nnop\n", "# # x\n# nop\n"},

		{"uncomment past blank lines", gas, 1, 3, "  # nop\n\n#ret\n", "  nop\n\nret\n"},
		{"uncomment takes one space", nasm, 1, 1, ";   nop", "  nop"},
		{"uncomment one level", nasm, 1, 1, ";; nop", "; nop"},
		{"every marker of GAS", gas, 1, 4, "# a\n// b\n/ c\n//d", "a\nb\nc\nd"},
		{"markers of Clang", clang, 1, 2, "# a\n// b", "a\nb"},
		{"no marker of Clang", clang, 1, 1, "/ a", "# / a"},
		{"no marker of NASM", nasm, 1, 1, "# a", "; # a"},
		{"no marker of GAS", gas, 1, 1, "; nop", "# ; nop"},

		{"preprocessor directive", gas, 1, 2, "#include <x.h>\n  #if(A)\n", "# #include <x.h>\n  # #if(A)\n"},
		{"directive that was commented", gas, 1, 1, "# #define A 1", "#define A 1"},
		{"line marker", clang, 1, 1, "# 7 \"a.S\" 2", "# # 7 \"a.S\" 2"},
		{"prose like a directive", gas, 1, 2, "# if zero, stop\n#iffy", "if zero, stop\niffy"},

		{"block comment in one line", gas, 1, 1, "/* a */ nop", "# /* a */ nop"},
		{"whole block comment", gas, 1, 3, "/*\n# a\n*/\nnop", "# /*\n# # a\n# */\nnop"},
		{"inside a block comment", gas, 2, 2, "/*\n# a\n*/", "/*\n# a\n*/"},
		{"end of a block comment", gas, 2, 4, "/*\n# a\nb */ nop\nret", "/*\n# a\nb */ nop\n# ret"},
		{"start of a block comment", gas, 1, 2, "nop\nret /* a\nb */", "# nop\nret /* a\nb */"},
		{"block marker in a string", gas, 1, 1, ".ascii \"/*\"\nnop", "# .ascii \"/*\"\nnop"},
		{"NASM has no block comments", nasm, 2, 2, "/*\nnop", "/*\n; nop"},
		{"NASM joined lines", nasm, 1, 2, "mov eax, \\\n  1\n", "; mov eax, \\\n  ; 1\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ToggleComment(tc.src, tc.first, tc.last, tc.asm))
		})
	}
}

// Commenting and then uncommenting gives back every byte.
func TestToggleCommentRoundTrip(t *testing.T) {
	files, err := filepath.Glob("testdata/format/*")
	require.NoError(t, err)
	sources := []string{
		"/*\n# a\n*/ nop /* b\nc */\n  # d\n//e\n/ f\n;g\n\n#define A \\\n  1\n# 1: nop\n1: jmp 1b",
		"; a \\\n  b\n;;c\n\tmov eax, \\\n\t1",
	}
	require.NotEmpty(t, files)
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		sources = append(sources, string(data))
	}
	for _, src := range sources {
		for _, text := range []string{src, strings.ReplaceAll(src, "\n", "\r\n"), strings.TrimRight(src, "\r\n")} {
			n := min(strings.Count(text, "\n")+1, 60)
			for _, asm := range []string{"gas", "clang", "nasm"} {
				for first := 1; first <= n; first++ {
					for _, last := range []int{first, first + 1, first + 4, n} {
						once := ToggleComment(text, first, last, asm)
						if len(once) <= len(text) {
							continue // it uncommented, or had nothing to do
						}
						require.Equal(t, text, ToggleComment(once, first, last, asm), "%s, lines %d to %d", asm, first, last)
					}
				}
			}
		}
	}
}
