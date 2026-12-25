package lang_test

import (
	"testing"

	"asm-ide/internal/lang"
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
		if !ok {
			t.Errorf("ExtractSubRegister(%q) returned !ok", tc.name)
			continue
		}
		if val != tc.wantVal || bits != tc.wantBits || parent != tc.wantParent {
			t.Errorf("ExtractSubRegister(%q) = (0x%x, %d, %q), want (0x%x, %d, %q)",
				tc.name, val, bits, parent, tc.wantVal, tc.wantBits, tc.wantParent)
		}
	}

	// Verify AVX-512 mask registers and APX GPRs are registered.
	for _, reg := range []string{"k0", "k7", "r16", "r31", "r31d", "r20w", "r19b", "xmm0", "ymm0", "zmm0"} {
		if _, ok := lang.LookupRegister(reg); !ok {
			t.Errorf("LookupRegister(%q) returned !ok", reg)
		}
	}
	if fam := lang.RegisterFamily("xmm3"); fam != "zmm3" {
		t.Errorf("RegisterFamily(xmm3) = %q, want zmm3", fam)
	}
	if fam := lang.RegisterFamily("ymm3"); fam != "zmm3" {
		t.Errorf("RegisterFamily(ymm3) = %q, want zmm3", fam)
	}
}

func TestRegisterOccurrencesIntelAndATT(t *testing.T) {
	t.Parallel()

	intelSrc := "mov rax, 1 ; rax in comment\nadd eax, 2\nmov al, 3\nmy_rax_label:\n"
	intelRunes := []rune(intelSrc)
	// Offset of "eax" on line 2.
	eaxOff := len([]rune("mov rax, 1 ; rax in comment\nadd "))
	fam, spans := lang.RegisterOccurrences(intelSrc, eaxOff, "")
	if fam != "rax" {
		t.Fatalf("Intel family = %q, want rax", fam)
	}
	if len(spans) != 3 {
		t.Fatalf("Intel spans len = %d, want 3 (%+v)", len(spans), spans)
	}
	for i, want := range []string{"rax", "eax", "al"} {
		got := string(intelRunes[spans[i].Start:spans[i].End])
		if got != want {
			t.Errorf("Intel span[%d] = %q, want %q", i, got, want)
		}
	}

	attSrc := "movq %rdi, %rax\ncmpb $0, %dil\n"
	attRunes := []rune(attSrc)
	rdiOff := len([]rune("movq ")) + 1
	fam, spans = lang.RegisterOccurrences(attSrc, rdiOff, "")
	if fam != "rdi" {
		t.Fatalf("AT&T family = %q, want rdi", fam)
	}
	if len(spans) != 2 {
		t.Fatalf("AT&T spans len = %d, want 2 (%+v)", len(spans), spans)
	}
	for i, want := range []string{"%rdi", "%dil"} {
		got := string(attRunes[spans[i].Start:spans[i].End])
		if got != want {
			t.Errorf("AT&T span[%d] = %q, want %q", i, got, want)
		}
	}

	// Caret on mnemonic returns empty.
	if fam, spans := lang.RegisterOccurrences(intelSrc, 1, ""); fam != "" || len(spans) != 0 {
		t.Errorf("caret on mnemonic returned (%q, %+v), want empty", fam, spans)
	}
}
