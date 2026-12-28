package lang_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestLookupRegisterAndSubRegisters(t *testing.T) {
	t.Parallel()

	const parentVal = uint64(0x1122334455667788)

	cases := []struct {
		name       string
		wantVal    uint64
		wantBits   int
		wantParent string
	}{
		{"rax", 0x1122334455667788, 64, "rax"},
		{"eax", 0x55667788, 32, "rax"},
		{"ax", 0x7788, 16, "rax"},
		{"al", 0x88, 8, "rax"},
		{"ah", 0x77, 8, "rax"},
		{"r15b", 0x88, 8, "r15"},
		{"%sil", 0x88, 8, "rsi"},
		{"rip", 0x1122334455667788, 64, "rip"},
		{"eip", 0x55667788, 32, "rip"},
	}
	for _, tc := range cases {
		val, bits, parent, ok := lang.ExtractSubRegister(tc.name, parentVal)
		if !assert.True(t, ok, "ExtractSubRegister(%q) returned !ok", tc.name) {
			continue
		}
		assert.Equal(t, tc.wantVal, val, "ExtractSubRegister(%q)", tc.name)
		assert.Equal(t, tc.wantBits, bits, "ExtractSubRegister(%q)", tc.name)
		assert.Equal(t, tc.wantParent, parent, "ExtractSubRegister(%q)", tc.name)
	}

	// Verify AVX-512 mask registers and APX GPRs are registered.
	for _, reg := range []string{"k0", "k7", "r16", "r31", "r31d", "r20w", "r19b", "xmm0", "ymm0", "zmm0"} {
		_, ok := lang.LookupRegister(reg)
		assert.True(t, ok, "LookupRegister(%q) returned !ok", reg)
	}
	fam := lang.RegisterFamily("xmm3")
	assert.Equal(t, "zmm3", fam, "RegisterFamily(xmm3) = %q, want zmm3", fam)
	fam = lang.RegisterFamily("ymm3")
	assert.Equal(t, "zmm3", fam, "RegisterFamily(ymm3) = %q, want zmm3", fam)
}

func TestRegisterOccurrencesIntelAndATT(t *testing.T) {
	t.Parallel()

	intelSrc := "mov rax, 1 ; rax in comment\nadd eax, 2\nmov al, 3\nmy_rax_label:\n"
	intelRunes := []rune(intelSrc)
	// Offset of "eax" on line 2.
	eaxOff := len([]rune("mov rax, 1 ; rax in comment\nadd "))
	fam, spans := lang.RegisterOccurrences(intelSrc, lang.TokenizeX86(intelSrc, ""), eaxOff)
	require.Equal(t, "rax", fam, "Intel family = %q, want rax", fam)
	require.Len(t, spans, 3, "Intel spans len")
	for i, want := range []string{"rax", "eax", "al"} {
		got := string(intelRunes[spans[i].Start:spans[i].End])
		assert.Equal(t, want, got, "Intel span[%d]", i)
	}

	attSrc := "movq %rdi, %rax\ncmpb $0, %dil\n"
	attRunes := []rune(attSrc)
	rdiOff := len([]rune("movq ")) + 1
	fam, spans = lang.RegisterOccurrences(attSrc, lang.TokenizeX86(attSrc, ""), rdiOff)
	require.Equal(t, "rdi", fam, "AT&T family = %q, want rdi", fam)
	require.Len(t, spans, 2, "AT&T spans len")
	for i, want := range []string{"%rdi", "%dil"} {
		got := string(attRunes[spans[i].Start:spans[i].End])
		assert.Equal(t, want, got, "AT&T span[%d]", i)
	}

	// Caret on mnemonic returns empty.
	mnemonicFam, mnemonicSpans := lang.RegisterOccurrences(intelSrc, lang.TokenizeX86(intelSrc, ""), 1)
	assert.Empty(t, mnemonicFam, "caret on mnemonic")
	assert.Empty(t, mnemonicSpans, "caret on mnemonic")
}

// Token offsets count runes, so text before a register that takes more than one
// byte a rune must not shift what is read as its name.
func TestRegisterOccurrencesAfterMultiByteText(t *testing.T) {
	const src = "; é ☃ 𝄞\nmov eax, 1 ; ü\nadd RAX, rbx\n"
	before, _, found := strings.Cut(src, "RAX")
	require.True(t, found)
	at := utf8.RuneCountInString(before)
	fam, spans := lang.RegisterOccurrences(src, lang.TokenizeX86(src, ""), at)
	require.Equal(t, "rax", fam)
	var got []string
	for _, sp := range spans {
		got = append(got, string([]rune(src)[sp.Start:sp.End]))
	}
	assert.Equal(t, []string{"eax", "RAX"}, got)
}
