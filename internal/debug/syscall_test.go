package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSyscallEvent(t *testing.T) {
	regs := map[string]uint64{
		"rdi": 1,
		"rsi": 0x402000,
		"rdx": 14,
		"r10": 0,
		"r8":  0,
		"r9":  0,
		"rax": 14,
	}
	entryLine := `*stopped,reason="syscall-entry",disp="keep",bkptno="6",syscall-number="1",syscall-name="write",frame={addr="0x401010"}`
	ev := parseSyscallEvent(entryLine, regs)
	require.NotNil(t, ev, "expected syscall-entry event, got nil")
	require.Equal(t, "entry", ev.Phase, "entry event")
	require.Equal(t, 1, ev.Number, "entry event")
	require.Equal(t, "write", ev.Name, "entry event")
	wantArgs := [6]uint64{1, 0x402000, 14, 0, 0, 0}
	require.Equal(t, wantArgs, ev.Args, "entry Args")

	retLine := `*stopped,reason="syscall-return",disp="keep",bkptno="6",syscall-number="1",syscall-name="write",frame={addr="0x401010"}`
	retEv := parseSyscallEvent(retLine, regs)
	require.NotNil(t, retEv, "return event")
	require.Equal(t, "return", retEv.Phase, "return event")
	require.Equal(t, int64(14), retEv.RetVal, "return event")
	require.Empty(t, retEv.Errno, "return event")

	errRegs := map[string]uint64{"rax": ^uint64(1)} // -2 (ENOENT)
	errEv := parseSyscallEvent(retLine, errRegs)
	require.NotNil(t, errEv, "error return event")
	require.Equal(t, int64(-2), errEv.RetVal, "error return event")
	require.Equal(t, "ENOENT", errEv.Errno, "error return event")

	assert.Nil(t, parseSyscallEvent(`*stopped,reason="end-stepping-range"`, regs), "expected nil for non-syscall stop reason")
}

func TestCollectCallTargets(t *testing.T) {
	call, mov := []byte{0xe8, 0, 0, 0, 0}, []byte{0xb8, 1, 0, 0, 0}
	lines := []DisasmLine{
		{Address: 0x401000, Bytes: call},
		{Address: 0x401005, Bytes: mov},
		{Address: 0x40100a, Bytes: []byte{0xff, 0xd0}},
		{Address: 0x40100c, Bytes: []byte{0x67, 0xe8, 0, 0, 0, 0}}, // addr32 call
		{Address: 0x40100c, Bytes: []byte{0x67, 0xe8, 0, 0, 0, 0}},
	}
	assert.Equal(t, []uint64{0x40100a, 0x40100c}, collectCallTargets(lines, 0x401000, 32))

	many := make([]DisasmLine, 40)
	for i := range many {
		many[i] = DisasmLine{Address: uint64(0x402000 + i*5), Bytes: call}
	}
	got := collectCallTargets(many, many[33].Address, 32)
	require.Len(t, got, 32)
	assert.Equal(t, many[34].Address, got[0], "the calls ahead come first")
	assert.Contains(t, got, many[39].Address)
	assert.Contains(t, got, many[0].Address, "a loop can come back to the earlier ones")
}

func TestSyscallCall(t *testing.T) {
	regs := map[string]uint64{"rax": 0xffff_ffff_0000_0001, "rdi": 1, "rsi": 0x402000, "rdx": 14, "r10": 0x403ffe, "r8": 0x7fff_ffff_f001, "r9": 0x401000}
	insn := []byte{0x0f, 0x05}
	before := insn
	var sizes []int
	read := func(addr uint64, n int) ([]byte, bool) {
		switch addr {
		case 0x401010 - 2:
			return before, true
		case 0x402000:
			sizes = append(sizes, n)
			return []byte("Hello"), true
		case 0x403ffe:
			return []byte{1, 2}, true // the mapping ends
		}
		return nil, false
	}
	call := func(ev *SyscallEvent, insn []byte) *SyscallCall {
		return syscallCall(ev, insn, 0x401010, regs, testMaps, read)
	}

	got := call(nil, insn)
	require.NotNil(t, got)
	assert.Equal(t, 1, got.Number, "the kernel reads eax only")
	assert.Equal(t, [6]uint64{1, 0x402000, 14, 0x403ffe, 0x7fff_ffff_f001, 0x401000}, got.Args)
	assert.Equal(t, [6][]byte{1: []byte("Hello"), 3: {1, 2}}, got.Mem, "failed reads leave nil")
	assert.Equal(t, []int{syscallArgBytes}, sizes)

	assert.NotNil(t, call(nil, []byte{0x48, 0x0f, 0x05}), "with a prefix")
	assert.Nil(t, call(nil, []byte{0x83, 0x0f, 0x05}), "or dword ptr [rdi], 5")
	assert.Nil(t, call(nil, nil))

	got = call(&SyscallEvent{Phase: "entry", Number: 0}, []byte{0x90})
	require.NotNil(t, got)
	assert.Equal(t, 0, got.Number, "rax no longer has the number")
	assert.Nil(t, call(&SyscallEvent{Phase: "return", Number: 1}, insn), "the registers may be clobbered")
	before = []byte{0xcd, 0x80}
	assert.Nil(t, call(&SyscallEvent{Phase: "entry", Number: 1}, nil), "int 0x80 takes other registers")
}
