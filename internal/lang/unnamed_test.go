package lang_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestExtractIncbinsLineOfAJoinedStatement(t *testing.T) {
	t.Parallel()
	refs := lang.ExtractIncbins("main.s", "/* a\n*/ .incbin \"b\"\n", "gas")
	require.Len(t, refs, 1)
	assert.Equal(t, 2, refs[0].Line)
}

func TestUnnamedDirectives(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, asm, src string
		want           []int // lines
	}{
		{"named", "gas", ".include \"a.inc\"\nx: .incbin \"b\", 1\n", nil},
		{"named NASM", "nasm", "%include 'a.inc'\nx incbin `b`\ny: incbin \"c\\d\"\n", nil},
		{"escape", "gas", ".incbin \"a\\\\b\"\n.include \"c\\\\d\"\n", []int{1, 2}},
		{"GAS macro", "gas", ".macro m f\n  .incbin \"\\f\"\n.endm\n", []int{2}},
		{"preprocessor", "gas", ".incbin FILE\n", []int{1}},
		{"NASM macro", "nasm", "incbin FILE\n%include %1\n  times 2 incbin \"a\"\nincbin `a\\tb`\n", []int{1, 2, 3, 4}},
		{"not a directive", "gas", "# .incbin x\n.ascii \" .incbin x\"\ncall incbin\n", nil},
		{"not a directive NASM", "nasm", "; incbin x\ndb \"use incbin \", 0\n.incbin: ret\n", nil},
		{"after a comment", "gas", "/* a\n*/ .incbin F\n", []int{2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var lines []int
			for _, d := range lang.UnnamedDirectives("main.s", tt.src, tt.asm) {
				lines = append(lines, d.Line)
			}
			assert.Equal(t, tt.want, lines)
		})
	}
}
