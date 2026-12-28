package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wantStop runs resume and returns the snapshot of the stop that ends it.
func wantStop(t *testing.T, ch <-chan Event, resume func() error) Snapshot {
	t.Helper()
	require.NoError(t, resume())
	ev := oneStop(t, ch)
	require.Equal(t, EventStopped, ev.Kind, "the program ran on")
	return ev.Snapshot
}

// Programs whose instructions GDB's nexti can take for a call: the one that
// leaves a code address on top of the stack. Each line is one instruction.
var pushedAddressPrograms = map[string]string{
	"push":     "lea rax, [rip + after]\npush rax\nnop\nnop\nafter:",
	"push ret": "lea rax, [rip + after]\npush rax\nret\nafter: nop",
	"sub rsp":  "lea rax, [rip + after]\nmov [rsp - 8], rax\nsub rsp, 8\nnop\nafter:",
}

func TestGDBNextStopsAfterAPushedCodeAddress(t *testing.T) {
	for name, body := range pushedAddressPrograms {
		for _, cmd := range []string{"", "nexti"} {
			t.Run(name+"/"+cmd, func(t *testing.T) {
				t.Parallel()
				eng, ch, snap := startAsm(t, body)
				for i := 1; i <= 3; i++ {
					resume := eng.NextInstruction
					if cmd != "" {
						resume = func() error { return eng.EvalConsole(cmd) }
					}
					got := wantStop(t, ch, resume)
					assert.Equal(t, "end-stepping-range", got.StopReason)
					assert.Equal(t, snap.Line+i, got.Line)
				}
			})
		}
	}
}

// Lines 5 to 11, then the called function.
const overProgram = `lea rdi, [rsp - 64]
mov ecx, 4
rep stosb
lea rax, [rip + f]
call rax
call f
jmp done
f: nop
ret
done: nop`

func TestGDBNextStepsOverCallsAndRepeats(t *testing.T) {
	eng, ch, snap := startAsm(t, overProgram)
	for i := 1; i <= 6; i++ {
		got := wantStop(t, ch, eng.NextInstruction)
		assert.Equal(t, "end-stepping-range", got.StopReason)
		assert.Equal(t, snap.Line+i, got.Line)
		if i == 3 {
			assert.Zero(t, rcx(t, got), "rep stosb did not finish")
		}
	}
}

func TestGDBStepRunsOneRepetition(t *testing.T) {
	eng, ch, snap := startAsm(t, overProgram)
	for range 2 {
		wantStop(t, ch, eng.StepInstruction)
	}
	got := wantStop(t, ch, eng.StepInstruction)
	assert.Equal(t, snap.Line+2, got.Line)
	assert.Equal(t, uint64(3), rcx(t, got))
}

func TestGDBNextFinishesARepeatOnABreakpoint(t *testing.T) {
	eng, ch, snap := startAsm(t, overProgram)
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: snap.File, Line: snap.Line + 2}}))
	for range 2 {
		wantStop(t, ch, eng.NextInstruction)
	}
	got := wantStop(t, ch, eng.NextInstruction)
	assert.Equal(t, snap.Line+3, got.Line)
	assert.Zero(t, rcx(t, got))
}

func TestGDBCountedNextStopsAfterAPushedCodeAddress(t *testing.T) {
	// A pushed address, a repeat and a call, each behind other instructions.
	const body = `lea rax, [rip + done]
push rax
nop
pop rax
lea rdi, [rsp - 64]
mov ecx, 4
rep stosb
call f
nop
push rax
nop
jmp done
f: nop
ret
done: nop`
	for cmd, line := range map[string]int{"nexti 1": 1, "nexti 2": 2, "ni 4": 4, "nexti 7": 7, "nexti 11": 11} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			eng, ch, snap := startAsm(t, body)
			got := consoleDo(t, eng, ch, cmd)
			require.Equal(t, EventStopped, got.Kind, "the program ran on")
			assert.Equal(t, "end-stepping-range", got.Snapshot.StopReason)
			assert.Equal(t, snap.Line+line, got.Snapshot.Line)
		})
	}
}

func TestGDBRecordNextStopsAfterAPushedCodeAddress(t *testing.T) {
	eng, ch, snap := startAsm(t, pushedAddressPrograms["push"])
	startRecording(t, eng, ch)
	for i := 1; i <= 3; i++ {
		assert.Equal(t, snap.Line+i, wantStop(t, ch, eng.NextInstruction).Line)
	}
}

// Going back, GDB's nexti takes an instruction that popped a code address for a
// return and runs to the start of the recording.
func TestGDBReverseNextStopsBeforeAPoppedCodeAddress(t *testing.T) {
	const body = `lea rax, [rip + after]
push rax
push rax
nop
pop rbx
label: nop
add rsp, 8
nop
after: nop`
	eng, ch, snap := startAsm(t, body)
	startRecording(t, eng, ch)
	for range 6 {
		wantStop(t, ch, eng.StepInstruction)
	}
	for i := 5; i >= 0; i-- {
		assert.Equal(t, snap.Line+i, wantStop(t, ch, eng.ReverseNextInstruction).Line)
	}
}

func TestGDBReverseNextStepsBackOverACall(t *testing.T) {
	const body = `call f
nop
jmp done
f: nop
ret
done: nop`
	eng, ch, snap := startAsm(t, body)
	startRecording(t, eng, ch)
	wantStop(t, ch, eng.NextInstruction)
	wantStop(t, ch, eng.NextInstruction)
	assert.Equal(t, snap.Line+1, wantStop(t, ch, eng.ReverseNextInstruction).Line)
	assert.Equal(t, snap.Line, wantStop(t, ch, eng.ReverseNextInstruction).Line)
}

func rcx(t *testing.T, snap Snapshot) uint64 {
	t.Helper()
	r, ok := regValue(snap, "RCX")
	require.True(t, ok)
	return r.Value
}
