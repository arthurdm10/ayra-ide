//go:build linux && rr

package debug

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rrLongSpin makes no system call until its end, so rr has no event to stop at.
const rrLongSpin = `.intel_syntax noprefix
.text
.global _start
_start:
    mov ecx, 1500000000
spin:
    dec ecx                 # dec
    jnz spin
    mov eax, 60
    syscall
`

func TestRRInterruptCountedStep(t *testing.T) {
	for _, cmd := range []string{"stepi 100000000", "nexti 100000000"} {
		t.Run(cmd, func(t *testing.T) {
			eng, spec := rrFixture(t, rrLongSpin, "", false)
			ch, _ := rrStart(t, eng, spec)
			for range 2 {
				require.NoError(t, eng.EvalConsole(cmd))
				waitEvent(t, ch, EventRunning, rrTimeout)
				time.Sleep(200 * time.Millisecond)
				require.NoError(t, eng.Interrupt())
				snap := waitEvent(t, ch, EventStopped, 2*time.Second).Snapshot
				require.Equal(t, "signal-received", snap.StopReason)
				assert.False(t, snap.Record.AtHistoryEnd)
				assert.False(t, snap.Record.AtHistoryStart)
				next := rrDo(t, ch, eng.StepInstruction)
				assert.Equal(t, "end-stepping-range", next.StopReason)
			}
		})
	}
}

func TestRRCountedStepEndsAtTheEndOfTheRecording(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	snap := consoleDo(t, eng, ch, "stepi 5").Snapshot
	assert.Equal(t, "end-stepping-range", snap.StopReason)
	assert.Equal(t, uint64(1), reg(t, snap, "RCX"))
	snap = consoleDo(t, eng, ch, "stepi 1000").Snapshot
	require.Equal(t, "replay-end", snap.StopReason)
	require.True(t, snap.Record.AtHistoryEnd)
	require.ErrorIs(t, eng.EvalConsole("stepi 2"), ErrReplayEnd)
	wantRRStart(t, rrDo(t, ch, eng.ReverseContinue), entry)
}

func TestRRNextStepsOverOnlyCallsAndRepeats(t *testing.T) {
	const program = `.intel_syntax noprefix
.text
.global _start
_start:
    lea rax, [rip + done]
    push rax
    lea rdi, [rsp - 64]
    mov ecx, 4
    rep stosb
    call f
    pop rbx
    nop
    jmp done
f:  ret
done:
    mov eax, 60
    syscall
`
	for _, counted := range []bool{false, true} {
		t.Run(fmt.Sprint("counted=", counted), func(t *testing.T) {
			eng, spec := rrFixture(t, program, "", false)
			ch, entry := rrStart(t, eng, spec)
			var snap Snapshot
			if counted {
				snap = consoleDo(t, eng, ch, "nexti 8").Snapshot
			} else {
				for range 8 {
					snap = rrDo(t, ch, eng.NextInstruction)
				}
			}
			require.Equal(t, entry.Line+8, snap.Line)
			assert.Zero(t, reg(t, snap, "RCX"))
			// Back over the nop, the pop, the call and one repetition of the string.
			for _, want := range []int{7, 6, 5, 4} {
				snap = rrDo(t, ch, eng.ReverseNextInstruction)
				assert.Equal(t, entry.Line+want, snap.Line)
			}
			assert.Equal(t, uint64(1), reg(t, snap, "RCX"))
			// The last repetitions, then the instructions up to the start.
			for range 7 {
				snap = rrDo(t, ch, eng.ReverseNextInstruction)
			}
			wantRRStart(t, snap, entry)
			require.ErrorIs(t, eng.ReverseNextInstruction(), ErrNoHistory)
		})
	}
}
