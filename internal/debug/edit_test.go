package debug

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		assert.Equal(t, tc.want, got, "validateWritableRegister(%q)", tc.in)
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
		got, err := validateWritableRegister(in)
		assert.Error(t, err, "validateWritableRegister(%q) = %q, want error", in, got)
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
		assert.NoError(t, err, "flagBitByName(%q)", name)
		assert.Equal(t, wantBit, bit, "flagBitByName(%q)", name)
		bit, err = flagBitByName(strings.ToLower(name))
		assert.NoError(t, err, "flagBitByName(%q)", strings.ToLower(name))
		assert.Equal(t, wantBit, bit, "flagBitByName(%q)", strings.ToLower(name))
	}
	for _, bad := range []string{"", "IF", "TF", "RF", "ZF\n"} {
		_, err := flagBitByName(bad)
		assert.Error(t, err, "flagBitByName(%q) succeeded, want error", bad)
	}
}

func TestFormatWriteMemoryBytes(t *testing.T) {
	got, err := formatWriteMemoryBytes(0x402000, []byte{0xde, 0xad, 0x01})
	require.NoError(t, err, "formatWriteMemoryBytes unexpected error")
	const want = `-data-write-memory-bytes 0x402000 "dead01"`
	assert.Equal(t, want, got, "formatWriteMemoryBytes")

	_, err = formatWriteMemoryBytes(0x402000, nil)
	assert.Error(t, err, "expected error for empty byte slice")
	_, err = formatWriteMemoryBytes(0x402000, slices.Repeat([]byte{0xaa}, 65))
	assert.Error(t, err, "expected error for 65-byte slice")
	_, err = formatWriteMemoryBytes(0x402000, slices.Repeat([]byte{0x55}, 64))
	assert.NoError(t, err, "unexpected error for 64-byte slice")
}
