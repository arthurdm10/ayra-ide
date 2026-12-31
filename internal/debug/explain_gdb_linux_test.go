package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const explainData = `.intel_syntax noprefix
.data
msg: .ascii "Hello, GDB\n"
.byte 0
ptr: .quad msg
.text
.global _start
_start:
`

// stepLines makes n steps and returns the last stop.
func stepLines(t *testing.T, eng *GDBEngine, ch <-chan Event, n int) (snap Snapshot) {
	t.Helper()
	for range n {
		snap = stepWait(t, ch, eng.StepInstruction)
	}
	return snap
}

func TestGDBRegistersSayWhatTheyPointAt(t *testing.T) {
	t.Parallel()
	eng, br := gdbFixture(t, explainData+`lea rsi, msg[rip]
lea rdi, ptr[rip]
lea rbx, _start[rip]
push rsi
mov ecx, 5
mov rsp, 16
nop
`)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	check := func(snap Snapshot) {
		t.Helper()
		for name, want := range map[string]string{
			"RSI": `<msg> [data] → "Hello, GDB"…`,
			"RBX": "<_start> [code]",
			"RCX": "",
		} {
			r, ok := regValue(snap, name)
			require.True(t, ok, name)
			assert.Equal(t, want, r.PointerText(), name)
		}
		rdi, _ := regValue(snap, "RDI")
		assert.Regexp(t, `^<ptr> \[data\] → 0x[0-9a-f]+ <msg> "Hello, GDB"…$`, rdi.PointerText())
		rip, _ := regValue(snap, "RIP")
		assert.Empty(t, rip.PointerText(), "RIP always points at the current instruction")
	}

	snap := stepLines(t, eng, ch, 5)
	require.Len(t, snap.Stack, StackPreviewSlots)
	assert.Equal(t, "Hello, GDB", snap.Stack[0].Chain[0].ASCII)
	check(snap)
	rsp, _ := regValue(snap, "RSP")
	assert.Equal(t, "stack", rsp.Class)
	require.NotEmpty(t, rsp.Chain, "rsp points at the pushed pointer")

	snap = stepLines(t, eng, ch, 1)
	assert.Empty(t, snap.Stack, "rsp points at nothing")
	check(snap)
}

func TestGDBSyscallArgumentsAreRead(t *testing.T) {
	t.Parallel()
	eng, br := gdbFixture(t, explainData+`mov eax, 1
mov edi, 1
lea rsi, msg[rip]
mov edx, 11
mov r10, 16
syscall
mov ebx, 0
mov eax, 1
int 0x80
`)
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	assert.Nil(t, entry.SyscallCall)

	check := func(snap Snapshot) {
		t.Helper()
		call := snap.SyscallCall
		require.NotNil(t, call)
		assert.Equal(t, 1, call.Number)
		assert.Equal(t, uint64(11), call.Args[2])
		require.Len(t, call.Mem[1], syscallArgBytes)
		assert.Equal(t, "Hello, GDB\n\x00", string(call.Mem[1][:12]))
		assert.Nil(t, call.Mem[0])
		assert.Nil(t, call.Mem[3])
	}
	at := stepLines(t, eng, ch, 5)
	assert.Nil(t, at.Syscall, "no catchpoint")
	check(at)

	require.NoError(t, eng.SetSyscallCatch(true))
	made := stepWait(t, ch, eng.Continue)
	require.NotNil(t, made.Syscall)
	require.Equal(t, "entry", made.Syscall.Phase)
	check(made)
	back := stepWait(t, ch, eng.Continue)
	require.Equal(t, "return", back.Syscall.Phase)
	assert.Nil(t, back.SyscallCall)

	old := stepWait(t, ch, eng.Continue)
	require.NotNil(t, old.Syscall, "int 0x80")
	assert.Nil(t, old.SyscallCall, "its arguments are in other registers")
}
