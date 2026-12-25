package debug

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDisasmMode2(t *testing.T) {
	t.Parallel()

	line := `^done,asm_insns=[{address="0x000000000040100b",func-name="_start",offset="0",opcodes="48 31 c0",inst="xor    rax,rax"},{address="0x000000000040100e",opcodes="74 00",inst="je     0x401010 <next>"}]`
	got := parseDisasm(line)
	require.Len(t, got, 2, "len(parseDisasm)")

	assert.Equal(t, uint64(0x40100b), got[0].Address)
	assert.True(t, bytes.Equal(got[0].Bytes, []byte{0x48, 0x31, 0xc0}), "got[0].Bytes = %x, want 4831c0", got[0].Bytes)
	assert.Equal(t, "48 31 c0", got[0].Opcodes)
	assert.Equal(t, "_start", got[0].Func)
	assert.Zero(t, got[0].Offset)
	assert.Equal(t, "xor    rax,rax", got[0].Text)
	assert.Empty(t, got[0].File)
	assert.Equal(t, 0, got[0].Line)

	assert.Equal(t, uint64(0x40100e), got[1].Address)
	assert.True(t, bytes.Equal(got[1].Bytes, []byte{0x74, 0x00}), "got[1].Bytes = %x, want 7400", got[1].Bytes)
	assert.Equal(t, "je     0x401010 <next>", got[1].Text)
}

func TestParseDisasmMode5(t *testing.T) {
	t.Parallel()

	line := `^done,asm_insns=[src_and_asm_line={line="11",file="/tmp/t.s",fullname="/tmp/t.s",line_asm_insn=[{address="0x40100b",func-name="_start",offset="0",opcodes="48 31 c0",inst="xor    rax,rax"}]},src_and_asm_line={line="12",file="/tmp/\"q\".s",fullname="/tmp/\"q\".s",line_asm_insn=[{address="0x40100e",func-name="_start",offset="3",opcodes="48 c7 c0 01 00 00 00",inst="mov    rax,0x1"},{address="0x401015",func-name="_start",offset="10",opcodes="0f 05",inst="syscall"}]}]`
	got := parseDisasm(line)
	require.Len(t, got, 3, "len(parseDisasm)")

	assert.Equal(t, "/tmp/t.s", got[0].File)
	assert.Equal(t, 11, got[0].Line)
	assert.Equal(t, uint64(0x40100b), got[0].Address)
	assert.Equal(t, "_start", got[0].Func, "got[0] fields mismatch")
	assert.Zero(t, got[0].Offset, "got[0] fields mismatch")
	assert.Equal(t, "48 31 c0", got[0].Opcodes, "got[0] fields mismatch")
	assert.Equal(t, `/tmp/"q".s`, got[1].File)
	assert.Equal(t, 12, got[1].Line)
	assert.Equal(t, uint64(0x40100e), got[1].Address)
	assert.Equal(t, uint64(3), got[1].Offset)
	assert.Len(t, got[1].Bytes, 7)
	assert.Equal(t, `/tmp/"q".s`, got[2].File)
	assert.Equal(t, 12, got[2].Line)
	assert.Equal(t, uint64(0x401015), got[2].Address)
	assert.Equal(t, uint64(10), got[2].Offset)
}

func TestMergeDisasmWindows(t *testing.T) {
	t.Parallel()

	pre := []DisasmLine{
		{Address: 0x401000, Text: "nop"},
		{Address: 0x401005, Text: "xor rax, rax"},
		{Address: 0x40100b, Text: "mov rdi, 1"},
	}
	from := []DisasmLine{
		{Address: 0x40100b, Text: "mov rdi, 1", File: "/tmp/a.s", Line: 5},
		{Address: 0x40100e, Text: "syscall"},
		{Address: 0x401012, Text: "ret"},
	}
	merged := mergeDisasmWindows(pre, from, 0x40100b)
	require.Len(t, merged, 5)
	wantAddrs := []uint64{0x401000, 0x401005, 0x40100b, 0x40100e, 0x401012}
	for i, want := range wantAddrs {
		assert.Equal(t, want, merged[i].Address, "merged[%d].Address", i)
	}
	assert.Equal(t, "/tmp/a.s", merged[2].File, "expected from-PC entry to enrich duplicate line")
	assert.Equal(t, 5, merged[2].Line, "expected from-PC entry to enrich duplicate line")
}

func TestValidateInstructionStart(t *testing.T) {
	t.Parallel()

	lines := []DisasmLine{
		{Address: 0x401000, Bytes: make([]byte, 7)},
		{Address: 0x401007, Bytes: make([]byte, 1)},
	}
	cases := []struct {
		addr uint64
		want bool
	}{
		{0x401000, true},
		{0x401007, true},
		{0x401003, false},
		{0x401006, false},
		{0x400fff, false},
		{0x401008, false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, isAddrInDisasmStart(lines, tc.addr), "isAddrInDisasmStart(0x%x)", tc.addr)
	}
}
