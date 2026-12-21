package debug

import (
	"bytes"
	"testing"
)

func TestParseDisasmMode2(t *testing.T) {
	t.Parallel()

	line := `^done,asm_insns=[{address="0x000000000040100b",func-name="_start",offset="0",opcodes="48 31 c0",inst="xor    rax,rax"},{address="0x000000000040100e",opcodes="74 00",inst="je     0x401010 <next>"}]`
	got := parseDisasm(line)
	if len(got) != 2 {
		t.Fatalf("len(parseDisasm) = %d, want 2: %+v", len(got), got)
	}

	if got[0].Address != 0x40100b {
		t.Errorf("got[0].Address = 0x%x, want 0x40100b", got[0].Address)
	}
	if !bytes.Equal(got[0].Bytes, []byte{0x48, 0x31, 0xc0}) {
		t.Errorf("got[0].Bytes = %x, want 4831c0", got[0].Bytes)
	}
	if got[0].Opcodes != "48 31 c0" {
		t.Errorf("got[0].Opcodes = %q, want %q", got[0].Opcodes, "48 31 c0")
	}
	if got[0].Func != "_start" || got[0].Offset != 0 {
		t.Errorf("got[0].Func/Offset = %q/%d, want _start/0", got[0].Func, got[0].Offset)
	}
	if got[0].Text != "xor    rax,rax" {
		t.Errorf("got[0].Text = %q, want %q", got[0].Text, "xor    rax,rax")
	}
	if got[0].File != "" || got[0].Line != 0 {
		t.Errorf("got[0].File/Line = %q/%d, want empty/0", got[0].File, got[0].Line)
	}

	if got[1].Address != 0x40100e {
		t.Errorf("got[1].Address = 0x%x, want 0x40100e", got[1].Address)
	}
	if !bytes.Equal(got[1].Bytes, []byte{0x74, 0x00}) {
		t.Errorf("got[1].Bytes = %x, want 7400", got[1].Bytes)
	}
	if got[1].Text != "je     0x401010 <next>" {
		t.Errorf("got[1].Text = %q", got[1].Text)
	}
}

func TestParseDisasmMode5(t *testing.T) {
	t.Parallel()

	line := `^done,asm_insns=[src_and_asm_line={line="11",file="/tmp/t.s",fullname="/tmp/t.s",line_asm_insn=[{address="0x40100b",func-name="_start",offset="0",opcodes="48 31 c0",inst="xor    rax,rax"}]},src_and_asm_line={line="12",file="/tmp/\"q\".s",fullname="/tmp/\"q\".s",line_asm_insn=[{address="0x40100e",func-name="_start",offset="3",opcodes="48 c7 c0 01 00 00 00",inst="mov    rax,0x1"},{address="0x401015",func-name="_start",offset="10",opcodes="0f 05",inst="syscall"}]}]`
	got := parseDisasm(line)
	if len(got) != 3 {
		t.Fatalf("len(parseDisasm) = %d, want 3: %+v", len(got), got)
	}

	if got[0].File != "/tmp/t.s" || got[0].Line != 11 || got[0].Address != 0x40100b {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[0].Func != "_start" || got[0].Offset != 0 || got[0].Opcodes != "48 31 c0" {
		t.Errorf("got[0] fields mismatch: %+v", got[0])
	}
	if got[1].File != `/tmp/"q".s` || got[1].Line != 12 || got[1].Address != 0x40100e || got[1].Offset != 3 {
		t.Errorf("got[1] = %+v", got[1])
	}
	if len(got[1].Bytes) != 7 {
		t.Errorf("len(got[1].Bytes) = %d, want 7", len(got[1].Bytes))
	}
	if got[2].File != `/tmp/"q".s` || got[2].Line != 12 || got[2].Address != 0x401015 || got[2].Offset != 10 {
		t.Errorf("got[2] = %+v", got[2])
	}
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
	if len(merged) != 5 {
		t.Fatalf("len(merged) = %d, want 5: %+v", len(merged), merged)
	}
	wantAddrs := []uint64{0x401000, 0x401005, 0x40100b, 0x40100e, 0x401012}
	for i, want := range wantAddrs {
		if merged[i].Address != want {
			t.Errorf("merged[%d].Address = 0x%x, want 0x%x", i, merged[i].Address, want)
		}
	}
	if merged[2].File != "/tmp/a.s" || merged[2].Line != 5 {
		t.Errorf("expected from-PC entry to enrich duplicate line: %+v", merged[2])
	}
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
		if got := isAddrInDisasmStart(lines, tc.addr); got != tc.want {
			t.Errorf("isAddrInDisasmStart(0x%x) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}
