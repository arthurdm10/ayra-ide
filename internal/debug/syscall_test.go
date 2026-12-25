package debug

import (
	"slices"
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
	lines := []DisasmLine{
		{Address: 0x401000, Text: "call 0x401050"},
		{Address: 0x401005, Text: "mov eax, 1"},
		{Address: 0x40100a, Text: "callq *%rax"},
		{Address: 0x40100d, Text: "call 0x401050"}, // distinct address, valid target
		{Address: 0x40100d, Text: "call 0x401050"}, // duplicate address -> deduped
	}
	got := collectCallTargets(lines, 0x401000, 32)
	want := []uint64{0x40100a, 0x40100d}
	require.True(t, slices.Equal(got, want), "collectCallTargets = %x, want %x", got, want)

	many := make([]DisasmLine, 40)
	for i := range many {
		many[i] = DisasmLine{Address: uint64(0x402000 + i*5), Text: "call helper"}
	}
	capped := collectCallTargets(many, 0x401000, 32)
	require.Len(t, capped, 32)
}
