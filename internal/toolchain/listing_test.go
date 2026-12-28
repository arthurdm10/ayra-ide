package toolchain

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixtures under testdata/listing were produced by assembling the
// sibling source with the flags buildELF64 passes, next to a three-line
// inc.inc (NASM: a label, `nop`, `mov eax, 7`) and a two-line inc.s (GAS:
// `nop`, `mov eax, 7`):
//
//	nasm -Xgnu -f elf64 -g -F dwarf -l nasm.lst -o n.o nasm.asm
//	as --64 -g -aln=gas.lst --listing-lhs-width=4 --listing-cont-lines=8 \
//	  --listing-rhs-width=200 -o g.o gas.s
//
// nasm.lst is from nasm 3.02; nasm 2.16.01 writes the same file. nasm-2.15.lst
// is from nasm 2.15.05, which numbers an included file's rows on from the
// %include line instead of from 1. gas.lst is from as 2.47; as 2.38 and 2.40
// write the same file.
var nasmListings = []string{"nasm.lst", "nasm-2.15.lst"}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/listing/" + name)
	require.NoError(t, err)
	return string(b)
}

// parseMain is ParseListing for a source whose included files are not known.
func parseMain(kind Kind, listing, source string) map[int][]byte {
	return ParseListing(kind, listing, "main", source, nil)["main"]
}

func hexBytes(s string) []byte {
	var out []byte
	for f := range strings.FieldsSeq(s) {
		var b byte
		for _, c := range f {
			b = b<<4 | byte(strings.IndexRune("0123456789ABCDEF", c))
		}
		out = append(out, b)
	}
	return out
}

func wantBytes(t *testing.T, got map[int][]byte, line int, hex string) {
	t.Helper()
	want := hexBytes(hex)
	assert.True(t, slices.Equal(got[line], want), "line %d = % X, want % X", line, got[line], want)
}

func TestParseListingNASM(t *testing.T) {
	t.Parallel()
	for _, lst := range nasmListings {
		t.Run(lst, func(t *testing.T) {
			got := parseMain(KindNASM, fixture(t, lst), fixture(t, "nasm.asm"))
			wantBytes(t, got, 7, "68 69 0A")
			wantBytes(t, got, 11, "48 BF 88 77 66 55 44 33 22 11") // continuation joined
			wantBytes(t, got, 12, "48 8D 35 00 00 00 00")          // relocation brackets stripped
			wantBytes(t, got, 13, "00")                            // <rep 4h> keeps the bytes once
			assert.NotContains(t, got, 10, "label-only line 10 has bytes")
		})
	}
}

func TestParseListingGAS(t *testing.T) {
	t.Parallel()
	got := parseMain(KindGAS, fixture(t, "gas.lst"), fixture(t, "gas.s"))
	wantBytes(t, got, 7, "48 BF 88 77 66 55 44 33 22 11")
	wantBytes(t, got, 8, "B8 3C 00 00 00")
	want := []byte("012345678901234567890123456789")
	assert.True(t, slices.Equal(got[9], want), "line 9 = %q, want the 30 ascii bytes %q", got[9], want)
	assert.Len(t, got[3], 40, "line 3 has %d bytes, want 40 (continuation rows joined)", len(got[3]))
	wantBytes(t, got, 11, "0F 05")
}

func TestParseListingMacroBytesGoToInvocation(t *testing.T) {
	t.Parallel()
	for _, lst := range nasmListings {
		t.Run(lst, func(t *testing.T) {
			got := parseMain(KindNASM, fixture(t, lst), fixture(t, "nasm.asm"))
			wantBytes(t, got, 15, "B8 3C 00 00 00 BF 00 00 00 00 0F 05")
			for _, line := range []int{2, 3, 4} {
				b, ok := got[line]
				assert.False(t, ok, "macro definition line %d has bytes % X, want none", line, b)
			}
		})
	}
}

func TestParseListingSkipsIncludedAndMismatchedLines(t *testing.T) {
	t.Parallel()
	nasmSrc, gasSrc := fixture(t, "nasm.asm"), fixture(t, "gas.s")
	parsed := map[string]map[int][]byte{"gas.lst": parseMain(KindGAS, fixture(t, "gas.lst"), gasSrc)}
	for _, lst := range nasmListings {
		parsed[lst] = parseMain(KindNASM, fixture(t, lst), nasmSrc)
		_, ok := parsed[lst][14]
		assert.False(t, ok, "%s: %%include line 14 has bytes", lst)
	}
	for name, m := range parsed {
		for line, b := range m {
			if assert.False(t, slices.Equal(b, []byte{0x90}), "%s line %d = % X, which belongs to the included file", name, line, b) {
				assert.False(t, slices.Equal(b, hexBytes("B8 07 00 00 00")), "%s line %d = % X, which belongs to the included file", name, line, b)
			}
		}
	}

	edited := strings.Replace(gasSrc, "mov eax, 60", "mov eax, 61", 1)
	got := parseMain(KindGAS, fixture(t, "gas.lst"), edited)
	assert.NotContains(t, got, 8, "edited line 8 still has bytes")
	wantBytes(t, got, 7, "48 BF 88 77 66 55 44 33 22 11")
	wantBytes(t, got, 11, "0F 05")
}

func TestParseListingEmpty(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{KindNASM, KindGAS} {
		got := parseMain(kind, "", "ret\n")
		assert.Empty(t, got, "%s", kind)
		junk := "     1 0000\n   7 0000 48BF88\nabc\n\n     3 00000000 48B\n   9      zz\n"
		assert.Empty(t, parseMain(kind, junk, "ret\n"), "%s: truncated rows produced", kind)
	}
}

func TestParseListingRejectsRestartedNumbering(t *testing.T) {
	t.Parallel()
	// The included file's first line has the same text as line 1 of the main
	// source, so only the line-number order tells them apart.
	src := "nop\n.include \"x\"\nret\n"
	lst := "   1 0000 90       \tnop\n" +
		"   2                  \t.include \"x\"\n" +
		"   1 0001 90       \tnop\n" +
		"   3 0002 C3       \tret\n"
	got := parseMain(KindGAS, lst, src)
	wantBytes(t, got, 1, "90")
	wantBytes(t, got, 3, "C3")
}

// A file that a macro includes is not known. Its rows go on where the main
// source stopped, with the same text.
func TestParseListingHidesRowsOfUnknownInclude(t *testing.T) {
	t.Parallel()
	src := " nop\n inc \"x\"\n ret\n cld\n"
	lst := "   1 0000 90       \t nop\n" +
		"   2                  \t inc \"x\"\n" +
		"   1 0001 FC       \t cld\n" +
		"   2 0002 FC       \t cld\n" +
		"   3 0003 F3C3     \t ret\n"
	assert.Equal(t, map[int][]byte{1: {0x90}}, parseMain(KindGAS, lst, src))
}
