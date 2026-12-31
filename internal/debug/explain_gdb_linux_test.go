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
