package panels

import (
	"fmt"
	"image/color"
	"testing"

	"gioui.org/font"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// A colored line must fit where the plain label was, and read the same to a
// screen reader.
func TestLayoutTokensMeasuresAsLabel(t *testing.T) {
	ts := newTestShell(t, nil)
	for _, txt := range []string{
		"ret",
		"mov    rax,QWORD PTR [rip+0x24e81]",
		"call   3020 <größe_日本>",
		"vpternlogd zmm0{k1}{z},zmm1,ZMMWORD PTR [rsp+rax*8+0x1000],0xff <a_long_symbol_name>", // more than one buffer of glyphs
	} {
		for _, width := range []int{0, 5, 90, 2000} {
			t.Run(fmt.Sprintf("%s in %d", txt, width), func(t *testing.T) {
				draw := func(tokens []lang.Token) (layout.Dimensions, []string) {
					var ops op.Ops
					var router input.Router
					gtx := newTestLayoutContext(&ops, &router, width, 100)
					gtx.Constraints.Min.X = 0
					l := ts.shell.th.Label(config.SectionEditor, font.Normal, txt)
					l.MaxLines = 1
					dims := layoutTokens(gtx, &ts.shell.th.Palette, l, tokens)
					layoutTokens(gtx, &ts.shell.th.Palette, l, tokens) // each line has a label of its own
					router.Frame(&ops)
					return dims, labels(&router)
				}
				tokens := lang.TokenizeDisasm(txt)
				require.NotEmpty(t, tokens)
				want, wantLabels := draw(nil)
				got, gotLabels := draw(tokens)
				assert.Equal(t, want, got)
				assert.Equal(t, wantLabels, gotLabels)
			})
		}
	}
}

func TestTokenAt(t *testing.T) {
	const txt = "mov  rax,1"
	tokens := lang.TokenizeDisasm(txt)
	var got []lang.TokenKind
	for i := range len(txt) + 1 {
		var kind lang.TokenKind
		kind, tokens = tokenAt(tokens, i)
		got = append(got, kind)
	}
	const m, r, n = lang.TokenMnemonic, lang.TokenRegister, lang.TokenNumber
	assert.Equal(t, []lang.TokenKind{m, m, m, 0, 0, r, r, r, 0, n, 0}, got)
}

func TestTokenColorCoversEveryKind(t *testing.T) {
	p, ok := config.BuiltinPalette("tokyo-night")
	require.True(t, ok)
	plain := color.NRGBA{R: 1, G: 2, B: 3, A: 255}
	assert.Equal(t, plain, tokenColor(&p, 0, plain))
	for kind := lang.TokenMnemonic; kind <= lang.TokenUnusualMnemonic; kind++ {
		assert.NotEqual(t, plain, tokenColor(&p, kind, plain), "kind %d", kind)
	}
}

func TestInsnColored(t *testing.T) {
	for _, tc := range []struct {
		machine string
		current bool
		want    bool
	}{
		{"EM_X86_64", false, true},
		{"EM_386", false, true},
		{"EM_AARCH64", false, false},
		{"EM_X86_64", true, false},
	} {
		assert.Equal(t, tc.want, insnColored(&toolchain.ELFInfo{Machine: tc.machine}, tc.current), "%+v", tc)
	}
	assert.True(t, insnColored(nil, false), "no ELF info")
}

func TestInsnTokensCacheIsBounded(t *testing.T) {
	var s Shell
	for i := range 2*maxInsnTokens + 1 {
		require.NotEmpty(t, s.insnTokens(fmt.Sprintf("push   0x%x", i)))
	}
	assert.LessOrEqual(t, len(s.insnTokenCache), maxInsnTokens)
}
