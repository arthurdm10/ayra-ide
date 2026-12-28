package debug

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// consoleDo types cmd and returns the events up to the stop or exit it leads to.
// It fails unless there was one resume and one stop.
func consoleDo(t *testing.T, eng *GDBEngine, ch <-chan Event, cmd string) Event {
	t.Helper()
	require.NoError(t, eng.EvalConsole(cmd), cmd)
	return oneStop(t, ch)
}

func oneStop(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	resumes := 0
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "session ended")
			switch ev.Kind {
			case EventRunning:
				resumes++
			case EventStopped, EventExited:
				assert.Equal(t, 1, resumes, "resumes before the stop")
				return ev
			}
		case <-deadline:
			require.FailNow(t, "no stop")
		}
	}
}

// startAsm debugs body, whose first line is line 5.
func startAsm(t *testing.T, body string) (*GDBEngine, <-chan Event, Snapshot) {
	t.Helper()
	eng, br := gdbFixture(t, recordExitProgram(body))
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	return eng, ch, snap
}

func TestGDBCountedStepsDoNotLeaveTheTrapFlag(t *testing.T) {
	for name, body := range flagPrograms {
		for _, cmd := range []string{"stepi", "si", "nexti", "ni"} {
			// GDB's nexti takes a pushed code address for a call, with a count of
			// one too.
			if name == "iretq" && strings.HasPrefix(cmd, "n") {
				continue
			}
			t.Run(name+"/"+cmd, func(t *testing.T) {
				t.Parallel()
				n := strings.Count(body, "\n")
				eng, ch, snap := startAsm(t, body)
				ev := consoleDo(t, eng, ch, fmt.Sprintf("%s %d", cmd, n))
				require.Equal(t, EventStopped, ev.Kind)
				assert.Equal(t, "end-stepping-range", ev.Snapshot.StopReason)
				assert.Equal(t, snap.Line+n, ev.Snapshot.Line)
				assert.Empty(t, ev.Snapshot.Signal)
				assert.False(t, trapFlag(t, eng), "the trap flag is set")
				require.NoError(t, eng.Continue())
				assert.Equal(t, EventExited, oneStop(t, ch).Kind, "a SIGTRAP stopped the program")
			})
		}
	}
}

// loopBody runs a flag round trip and a call rcx times. Its lines are 5 to 14.
const loopBody = `mov rcx, 3
again:
call sub
dec rcx
jnz again
jmp done
sub: pushfq
popfq
ret
done: nop`

func TestGDBCountedStepMatchesSingleSteps(t *testing.T) {
	for cmd, single := range map[string]func(*GDBEngine) func() error{
		"stepi": func(e *GDBEngine) func() error { return e.StepInstruction },
		"nexti": func(e *GDBEngine) func() error { return e.NextInstruction },
	} {
		for _, n := range []int{2, 5, 9, 14} {
			t.Run(fmt.Sprintf("%s %d", cmd, n), func(t *testing.T) {
				t.Parallel()
				eng, ch, _ := startAsm(t, loopBody)
				var want Snapshot
				for range n {
					want = stepWait(t, ch, single(eng))
				}
				eng, ch, _ = startAsm(t, loopBody)
				got := consoleDo(t, eng, ch, fmt.Sprintf("%s %d", cmd, n)).Snapshot
				assert.Equal(t, want.Line, got.Line)
				assert.Equal(t, want.RIP, got.RIP)
				assert.Equal(t, raxOf(t, want), raxOf(t, got))
				assert.False(t, trapFlag(t, eng), "the trap flag is set")
			})
		}
	}
}

func TestGDBCountedStepCounts(t *testing.T) {
	eng, ch, snap := startAsm(t, "mov rcx, 4\n"+strings.Repeat("nop\n", 30)+"nop")
	line := snap.Line
	stepBy := func(cmd string, n int) {
		t.Helper()
		ev := consoleDo(t, eng, ch, cmd)
		require.Equal(t, EventStopped, ev.Kind, cmd)
		line += n
		assert.Equal(t, line, ev.Snapshot.Line, cmd)
	}
	stepBy("stepi 1", 1)
	stepBy("si $rcx", 4)
	stepBy("stepi 0x3", 3)
	stepBy("ni 2*3", 6)
	require.NoError(t, eng.EvalConsole("set $i = 2"))
	waitEvent(t, ch, EventStopped, 5*time.Second)
	stepBy("stepi $i++", 2)
	v, err := eng.EvalAddress("$i")
	require.NoError(t, err)
	assert.Equal(t, uint64(3), v, "the count was evaluated more than once")
	for _, cmd := range []string{"stepi 0", "stepi -1"} { // GDB's own
		require.NoError(t, eng.EvalConsole(cmd))
		assert.Equal(t, line, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.Line, cmd)
	}
	assert.Error(t, eng.EvalConsole("stepi nothing_here"))
}

func TestGDBCountedStepEndsEarly(t *testing.T) {
	const body = "mov rcx, 3\nnop\nmov qword ptr [rsp-8], rcx\nnop\nnop\nnop"
	t.Run("breakpoint", func(t *testing.T) {
		eng, ch, snap := startAsm(t, body)
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: snap.File, Line: 8}}))
		got := consoleDo(t, eng, ch, "stepi 100").Snapshot
		assert.Equal(t, "breakpoint-hit", got.StopReason)
		assert.Equal(t, 8, got.Line)
		assert.NotNil(t, got.Breakpoint)
	})
	t.Run("watchpoint", func(t *testing.T) {
		eng, ch, _ := startAsm(t, body)
		require.NoError(t, eng.EvalConsole("watch *(long*)($rsp-8)"))
		waitEvent(t, ch, EventStopped, 5*time.Second)
		got := consoleDo(t, eng, ch, "stepi 100").Snapshot
		assert.Contains(t, got.StopReason, "watchpoint")
		assert.Equal(t, 8, got.Line)
	})
	t.Run("exit", func(t *testing.T) {
		eng, ch, _ := startAsm(t, body)
		assert.Equal(t, EventExited, consoleDo(t, eng, ch, "stepi 100").Kind)
		waitClosed(t, ch, 5*time.Second)
	})
	t.Run("signal", func(t *testing.T) {
		eng, ch, _ := startAsm(t, "nop\nmov rax, [0]\nnop")
		got := consoleDo(t, eng, ch, "stepi 100").Snapshot
		assert.Equal(t, "SIGSEGV", got.Signal)
		assert.Equal(t, 6, got.Line)
	})
}

func TestGDBInterruptCountedStep(t *testing.T) {
	for name, tc := range map[string]struct{ body, cmd string }{
		"between batches":      {"again: pushfq\npopfq\njmp again", "stepi 100000000"},
		"in a long call":       {"call spin\nspin: jmp spin", "nexti 5"},
		"typed in the console": {"again: nop\njmp again", "si 100000000"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eng, ch, _ := startAsm(t, tc.body)
			for range 2 { // a SIGINT left behind would end the second round early
				require.NoError(t, eng.EvalConsole(tc.cmd))
				waitEvent(t, ch, EventRunning, 5*time.Second)
				time.Sleep(300 * time.Millisecond)
				require.ErrorIs(t, eng.EvalConsole("continue"), ErrRunning)
				if name == "typed in the console" {
					require.NoError(t, eng.EvalConsole("interrupt"))
				} else {
					require.NoError(t, eng.Interrupt())
				}
				got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
				assert.Equal(t, "SIGINT", got.Signal)
				assert.False(t, trapFlag(t, eng), "the trap flag is set")
				if name == "in a long call" {
					return // already inside the call
				}
				got = stepWait(t, ch, eng.StepInstruction)
				assert.Empty(t, got.Signal, "a SIGINT was left pending")
			}
		})
	}
}

func TestGDBStopDuringCountedStep(t *testing.T) {
	eng, ch, _ := startAsm(t, "again: pushfq\npopfq\njmp again")
	require.NoError(t, eng.EvalConsole("stepi 100000000"))
	waitEvent(t, ch, EventRunning, 5*time.Second)
	time.Sleep(100 * time.Millisecond)
	eng.Stop()
	waitClosed(t, ch, 5*time.Second)
}
