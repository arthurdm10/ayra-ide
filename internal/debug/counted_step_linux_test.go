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

// stepLog runs loopBody to its end, by single steps when cmd is "", and returns
// what the breakpoints on its pushfq (line 11) and popfq made GDB report.
func stepLog(t *testing.T, cmd string, bps func(file string) []Breakpoint) (logged []string, stop Snapshot) {
	t.Helper()
	const steps = 14
	eng, ch, snap := startAsm(t, loopBody)
	require.NoError(t, eng.SetBreakpoints(bps(snap.File)))
	collect := func() {
		t.Helper()
		for {
			select {
			case ev := <-ch:
				switch ev.Kind {
				case EventTrace:
					logged = append(logged, fmt.Sprintf("trace %d %v", ev.Trace.ID, ev.Trace.Values))
				case EventOutput:
					for line := range strings.Lines(ev.Text) {
						if strings.HasPrefix(line, "log ") {
							logged = append(logged, line)
						}
					}
				case EventStopped:
					stop = ev.Snapshot
					return
				}
			case <-time.After(10 * time.Second):
				require.FailNow(t, "no stop")
			}
		}
	}
	if cmd != "" {
		require.NoError(t, eng.EvalConsole(cmd))
		collect()
	} else {
		for range steps {
			require.NoError(t, eng.StepInstruction())
			collect()
			if stop.Breakpoint != nil && stop.Breakpoint.LogMessage == "" && stop.Breakpoint.TraceID == 0 {
				break
			}
		}
	}
	assert.False(t, trapFlag(t, eng), "the trap flag is set")
	return logged, stop
}

func TestGDBCountedStepPrintsAndStopsAsSingleSteps(t *testing.T) {
	const push, pop = 11, 12
	for name, bps := range map[string]func(string) []Breakpoint{
		"log": func(f string) []Breakpoint {
			return []Breakpoint{
				{File: f, Line: push, LogMessage: "log push {$rcx:d}"},
				{File: f, Line: pop, LogMessage: "log pop {$rcx:d}"},
			}
		},
		"trace": func(f string) []Breakpoint {
			return []Breakpoint{{File: f, Line: push, TraceID: 7, TraceExprs: "$rcx"}}
		},
		"skip count": func(f string) []Breakpoint {
			return []Breakpoint{{File: f, Line: push, IgnoreCount: 5}}
		},
		"false condition": func(f string) []Breakpoint {
			return []Breakpoint{{File: f, Line: push, Condition: "$rcx == 99"}}
		},
		"condition true later": func(f string) []Breakpoint {
			return []Breakpoint{{File: f, Line: push, Condition: "$rcx == 2"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, wantStop := stepLog(t, "", bps)
			got, gotStop := stepLog(t, "stepi 14", bps)
			assert.Equal(t, want, got)
			assert.Equal(t, wantStop.Line, gotStop.Line)
			// Each run builds its own copy of the source.
			require.Equal(t, wantStop.Breakpoint == nil, gotStop.Breakpoint == nil)
			if wantStop.Breakpoint != nil {
				assert.Equal(t, wantStop.Breakpoint.Condition, gotStop.Breakpoint.Condition)
			}
			if name == "log" || name == "trace" {
				assert.NotEmpty(t, got)
			}
			if name == "condition true later" {
				assert.NotNil(t, gotStop.Breakpoint)
			}
		})
	}
}
