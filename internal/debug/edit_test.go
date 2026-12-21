package debug

import (
	"slices"
	"strings"
	"testing"
)

func TestValidateWritableRegister(t *testing.T) {
	accepted := []struct {
		in   string
		want string
	}{
		{"rax", "rax"},
		{"$rax", "rax"},
		{"RAX", "rax"},
		{"$R15", "r15"},
		{"eflags", "eflags"},
		{"$EFLAGS", "eflags"},
		{" rdi ", "rdi"},
		{"rsp", "rsp"},
		{"rbp", "rbp"},
		{"r8", "r8"},
	}
	for _, tc := range accepted {
		got, err := validateWritableRegister(tc.in)
		if err != nil {
			t.Errorf("validateWritableRegister(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("validateWritableRegister(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	rejected := []string{
		"",
		"   ",
		"rip",
		"$rip",
		"pc",
		"$pc",
		"cs",
		"xmm0",
		"rax;quit",
		"rax\nquit",
		"rax\x00",
	}
	for _, in := range rejected {
		if got, err := validateWritableRegister(in); err == nil {
			t.Errorf("validateWritableRegister(%q) = %q, want error", in, got)
		}
	}
}

func TestFlagBitByName(t *testing.T) {
	want := map[string]uint{
		"CF": 0,
		"PF": 2,
		"AF": 4,
		"ZF": 6,
		"SF": 7,
		"DF": 10,
		"OF": 11,
	}
	for name, wantBit := range want {
		bit, err := flagBitByName(name)
		if err != nil || bit != wantBit {
			t.Errorf("flagBitByName(%q) = (%d, %v), want (%d, nil)", name, bit, err, wantBit)
		}
		bit, err = flagBitByName(strings.ToLower(name))
		if err != nil || bit != wantBit {
			t.Errorf("flagBitByName(%q) = (%d, %v), want (%d, nil)", strings.ToLower(name), bit, err, wantBit)
		}
	}
	for _, bad := range []string{"", "IF", "TF", "RF", "ZF\n"} {
		if _, err := flagBitByName(bad); err == nil {
			t.Errorf("flagBitByName(%q) succeeded, want error", bad)
		}
	}
}

func TestFormatWriteMemoryBytes(t *testing.T) {
	got, err := formatWriteMemoryBytes(0x402000, []byte{0xde, 0xad, 0x01})
	if err != nil {
		t.Fatalf("formatWriteMemoryBytes unexpected error: %v", err)
	}
	const want = `-data-write-memory-bytes 0x402000 "dead01"`
	if got != want {
		t.Errorf("formatWriteMemoryBytes = %q, want %q", got, want)
	}

	if _, err := formatWriteMemoryBytes(0x402000, nil); err == nil {
		t.Error("expected error for empty byte slice")
	}
	if _, err := formatWriteMemoryBytes(0x402000, slices.Repeat([]byte{0xaa}, 65)); err == nil {
		t.Error("expected error for 65-byte slice")
	}
	if _, err := formatWriteMemoryBytes(0x402000, slices.Repeat([]byte{0x55}, 64)); err != nil {
		t.Errorf("unexpected error for 64-byte slice: %v", err)
	}
}
