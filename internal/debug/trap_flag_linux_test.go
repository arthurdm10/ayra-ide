package debug

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each program saves and restores the flags in its own way. The nops matter:
// Linux shows the trap flag only from the second step after a popf on.
var flagPrograms = map[string]string{
	"pushfq": "nop\npushfq\npopfq\nnop\nnop\nnop",
	"pushfw": "pushfw\npopfw\nnop\nnop\nnop",
	"iretq": "mov rcx, rsp\nmov eax, ss\npush rax\npush rcx\npushfq\nmov eax, cs\npush rax\n" +
		"lea rax, [rip + 1f]\npush rax\niretq\n1: nop\nnop\nnop",
}

func trapFlag(t *testing.T, eng *GDBEngine) bool {
	t.Helper()
	v, err := eng.EvalAddress("$eflags & 0x100")
	require.NoError(t, err)
	return v != 0
}

func TestGDBTrapFlagDoesNotStayInTheProgram(t *testing.T) {
	const first = 5 // the line of the program's first instruction
	none := func(string) bool { return false }
	all := func(string) bool { return true }
	flagInsns := func(insn string) bool {
		return strings.HasPrefix(insn, "pushf") || strings.HasPrefix(insn, "popf") || insn == "iretq"
	}
	modes := []struct {
		name     string
		breakOn  func(insn string) bool
		stepping bool
	}{
		{"step", none, true},
		{"step onto breakpoints", all, true},
		{"continue between breakpoints", all, false},
		{"continue from the instructions", flagInsns, false},
	}
	for name, body := range flagPrograms {
		insns := strings.Split(body, "\n")
		last := first + len(insns) - 1
		for _, mode := range modes {
			t.Run(name+"/"+mode.name, func(t *testing.T) {
				t.Parallel()
				eng, br := gdbFixture(t, recordExitProgram(body))
				ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
				var bps []Breakpoint
				want := []int{} // the lines to stop on
				for i, insn := range insns {
					breaks := mode.breakOn(insn)
					if breaks {
						bps = append(bps, Breakpoint{File: snap.File, Line: first + i})
					}
					if i > 0 && (breaks || mode.stepping) {
						want = append(want, first+i)
					}
				}
				require.NoError(t, eng.SetBreakpoints(bps))

				got := []int{}
				for {
					resume := eng.Continue
					if mode.stepping && snap.Line < last {
						resume = eng.StepInstruction
					}
					require.NoError(t, resume())
					var ev Event
					for ev = range ch {
						if ev.Kind == EventStopped || ev.Kind == EventExited {
							break
						}
					}
					if ev.Kind == EventExited {
						break
					}
					require.Equal(t, EventStopped, ev.Kind)
					snap = ev.Snapshot
					got = append(got, snap.Line)
					require.Empty(t, snap.Signal, "stops so far: %v", got)
					assert.False(t, trapFlag(t, eng), "the trap flag is set on line %d", snap.Line)
					if len(bps) == 0 {
						assert.Equal(t, "end-stepping-range", snap.StopReason, "line %d", snap.Line)
					} else {
						assert.NotNil(t, snap.Breakpoint, "line %d", snap.Line)
					}
				}
				assert.Equal(t, want, got)
			})
		}
	}
}

func TestGDBStepOverPushfqAndPopfqShowsTheProgramsFlags(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("stc\npushfq\nclc\npopfq\nnop"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	stepWait(t, ch, eng.StepInstruction)
	pushed := stepWait(t, ch, eng.NextInstruction)
	require.NotEmpty(t, pushed.Stack)
	assert.Equal(t, uint64(0x203), pushed.Stack[0].Value, "want CF and IF only")

	stepWait(t, ch, eng.StepInstruction)
	popped := stepWait(t, ch, eng.NextInstruction)
	assert.Contains(t, popped.PreviousInsn, "popf")
	var changed []string
	for _, f := range popped.Flags {
		if f.Changed {
			changed = append(changed, f.Name)
		}
	}
	assert.Equal(t, []string{"CF"}, changed)
}

func TestGDBKeepsATrapFlagTheProgramSet(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("pushfq\nor qword ptr [rsp], 0x100\npopfq\nnop\npushfq\nnop"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	var snap Snapshot
	for i, want := range []bool{false, false, true, true, true} {
		snap = stepWait(t, ch, eng.StepInstruction)
		assert.Equal(t, want, trapFlag(t, eng), "after step %d", i+1)
	}
	require.NotEmpty(t, snap.Stack)
	assert.NotZero(t, snap.Stack[0].Value&0x100, "the second pushfq pushed %#x", snap.Stack[0].Value)
}

func TestGDBBreakpointOnPushfqStaysSet(t *testing.T) {
	const pushfq = 6
	for name, stepOff := range map[string]bool{"continue": false, "step": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram("mov ecx, 3\n1: pushfq\npopfq\nloop 1b"))
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: pushfq}}))
			for left := uint64(3); left > 0; left-- {
				snap := stepWait(t, ch, eng.Continue)
				require.Equal(t, pushfq, snap.Line)
				require.Equal(t, left, regOf(t, snap, "RCX"))
				if stepOff {
					stepWait(t, ch, eng.StepInstruction)
				}
			}
			require.NoError(t, eng.Continue())
			assert.Zero(t, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
		})
	}
}

// The run to the next instruction can end in a fault, at a log GDB cannot print,
// or not be possible.
func TestGDBStepOverPopfqThatStopsOtherwise(t *testing.T) {
	step := func(t *testing.T, body string, bps ...Breakpoint) (*GDBEngine, <-chan Event, Snapshot) {
		eng, br := gdbFixture(t, recordExitProgram(body))
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		for i := range bps {
			bps[i].File = entry.File
		}
		require.NoError(t, eng.SetBreakpoints(bps))
		stepWait(t, ch, eng.StepInstruction)
		start := time.Now()
		snap := stepWait(t, ch, eng.StepInstruction)
		assert.Less(t, time.Since(start), commandTimeout, "the step waited for a stop that had come")
		return eng, ch, snap
	}
	t.Run("fault", func(t *testing.T) {
		t.Parallel()
		_, _, snap := step(t, "mov esp, 8\npopfq\nnop", Breakpoint{Line: 6})
		assert.Equal(t, 6, snap.Line)
		assert.Equal(t, "SIGSEGV", snap.Signal)
	})
	t.Run("iretq to an invalid address", func(t *testing.T) {
		t.Parallel()
		_, _, snap := step(t, "push 8\niretq")
		assert.Equal(t, "SIGSEGV", snap.Signal)
	})
	t.Run("failed log", func(t *testing.T) {
		t.Parallel()
		eng, ch, snap := step(t, "pushfq\npopfq\nnop\nnop", Breakpoint{Line: 6}, Breakpoint{Line: 7, LogMessage: "{nosuch}"})
		assert.Equal(t, 7, snap.Line)
		assert.Equal(t, "logpoint-error", snap.StopReason)
		require.NoError(t, eng.SetBreakpoints(nil))
		require.NoError(t, eng.Continue())
		assert.Zero(t, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
	})
}

// GDB steps every instruction of a recording by itself, and a write at its end
// makes GDB 18 crash on the next step backward.
func TestGDBRecordOverPushfqKeepsHistory(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("pushfq\npopfq\nnop"))
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	startRecording(t, eng, ch)
	rips := []uint64{entry.RIP}
	for i := range 3 {
		snap := stepWait(t, ch, eng.StepInstruction)
		require.Equal(t, i+1, snap.Record.Logged, fmt.Sprintf("%+v", snap.Record))
		rips = append(rips, snap.RIP)
	}
	for i := 2; i >= 0; i-- {
		require.Equal(t, rips[i], stepWait(t, ch, eng.ReverseStepInstruction).RIP, "step back %d", 3-i)
	}
}

func TestGDBConsoleStepsDoNotLeaveTheTrapFlag(t *testing.T) {
	for _, cmd := range []string{"stepi", "si", "nexti", "ni"} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram(flagPrograms["pushfq"]))
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			for i := range 5 {
				snap := stepWait(t, ch, func() error { return eng.EvalConsole(cmd) })
				require.Empty(t, snap.Signal, "step %d", i+1)
				assert.False(t, trapFlag(t, eng), "the trap flag is set after step %d", i+1)
			}
		})
	}
}

func TestGDBStepOutFromBreakpointOnPushfq(t *testing.T) {
	t.Run("one call", func(t *testing.T) {
		t.Parallel()
		eng, br := gdbFixture(t, recordExitProgram("call f\nnop\njmp 1f\nf: pushfq\npopfq\nret\n1: nop"))
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 8}}))
		require.Equal(t, StepOutFinish, stepWait(t, ch, eng.Continue).StepOut.Method)
		out := stepWait(t, ch, eng.StepOut)
		assert.Equal(t, 6, out.Line)
		assert.Empty(t, out.Signal)
		assert.False(t, trapFlag(t, eng))
	})
	t.Run("recursive", func(t *testing.T) {
		t.Parallel()
		eng, br := gdbFixture(t, recordExitProgram("mov ebx, 3\ncall f\njmp 2f\nf: pushfq\ndec ebx\njz 1f\ncall f\n1: popfq\nret\n2: nop"))
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 8}}))
		stepWait(t, ch, eng.Continue)
		second := stepWait(t, ch, eng.Continue)
		third := stepWait(t, ch, eng.StepOut)
		require.Equal(t, uint64(1), regOf(t, third, "RBX"))
		// The third call returns to the same address as the second one, but first.
		require.NoError(t, eng.SetBreakpoints(nil))
		out := stepWait(t, ch, eng.Continue)
		assert.Equal(t, 12, out.Line)
		assert.Equal(t, second.RSP+8, out.RSP)
	})
}
