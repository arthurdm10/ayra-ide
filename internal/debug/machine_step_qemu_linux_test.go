//go:build linux && qemu

package debug

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callsProgram has everything Next steps over. SEG is the segment it runs in and
// OFF what its labels are relative to.
const callsProgram = `.code16
start:
	xor %ax, %ax
	mov %ax, %ss
	mov %ax, %es
	mov $TOP, %sp
	ljmp $SEG, $go - OFF
go:
	mov $3, %cx
	call rec # first
	nop # returned
	lcall $SEG, $far - OFF # far
	mov $0x0e41, %ax # afterfar
	int $0x10 # bios
	mov $0x600, %di # afterbios
	mov $100, %cx
	rep stosb # rep
	nop # afterrep
	hlt
rec:
	dec %cx
	jz 1f
	call rec # inner
	nop # innerreturned
1:	ret $0
far:
	lret
` + bootEnd

// inSegment places a program with a real-mode segment base of 0 or 0x7c00.
func inSegment(src string, based bool) string {
	seg, off := "0", "0"
	if based {
		seg, off = "0x07c0", "start"
	}
	return strings.NewReplacer("SEG", seg, "OFF", off).Replace(src)
}

// noBreakpoints fails if GDB still has a breakpoint, which would hold a later
// Continue.
func (q *qemuSession) noBreakpoints() {
	q.t.Helper()
	rec, err := q.eng.currentSession().conn.command(q.t.Context(), "-break-list")
	require.NoError(q.t, err)
	require.NotContains(q.t, rec.Line, "bkpt={", "a breakpoint was left behind")
}

// output runs cmd and returns its stop with the text the session printed until
// then.
func (q *qemuSession) output(cmd func() error) (Snapshot, string) {
	q.t.Helper()
	require.NoError(q.t, cmd())
	deadline := time.After(qemuTimeout)
	var text strings.Builder
	for {
		select {
		case ev, ok := <-q.ch:
			require.True(q.t, ok, "the session ended: %s", text.String())
			switch ev.Kind {
			case EventOutput:
				text.WriteString(ev.Text)
			case EventStopped:
				return ev.Snapshot, text.String()
			}
		case <-deadline:
			require.FailNow(q.t, "no stop", text.String())
		}
	}
}

func TestQEMUNext(t *testing.T) {
	for _, based := range []bool{false, true} {
		for _, top := range []string{"0x7000", "0"} { // a stack at the top of its segment starts at 0
			t.Run(fmt.Sprintf("based=%v top=%s", based, top), func(t *testing.T) {
				q, _ := newQEMUSession(t, strings.Replace(inSegment(callsProgram, based), "TOP", top, 1))
				before := q.runTo("first")
				for _, to := range [][2]string{{"", "returned"}, {"far", "afterfar"}, {"bios", "afterbios"}, {"rep", "afterrep"}} {
					if to[0] != "" && q.line(to[0]) != before.Line {
						before = q.runTo(to[0])
					}
					snap := q.do(q.eng.NextInstruction)
					assert.Equal(t, q.line(to[1]), snap.Line)
					assert.Equal(t, before.RSP, snap.RSP)
					assert.Empty(t, snap.Signal)
					q.noBreakpoints()
					before = snap
				}
			})
		}
		t.Run(fmt.Sprintf("recursion based=%v", based), func(t *testing.T) {
			q, _ := newQEMUSession(t, strings.Replace(inSegment(callsProgram, based), "TOP", "0", 1))
			before := q.runTo("inner")
			snap := q.do(q.eng.NextInstruction)
			assert.Equal(t, q.line("innerreturned"), snap.Line)
			assert.Equal(t, before.RSP, snap.RSP, "not in a deeper call")
			q.noBreakpoints()
		})
		t.Run(fmt.Sprintf("breakpoint inside based=%v", based), func(t *testing.T) {
			q, _ := newQEMUSession(t, strings.Replace(inSegment(callsProgram, based), "TOP", "0x7000", 1))
			q.runTo("first")
			require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("inner")}}))
			snap := q.do(q.eng.NextInstruction)
			assert.Equal(t, q.line("inner"), snap.Line)
			assert.Equal(t, "breakpoint-hit", snap.StopReason)
			require.NoError(t, q.eng.SetBreakpoints(nil))
			q.noBreakpoints()
		})
	}
}

func TestQEMUNextInProtectedAndLongMode(t *testing.T) {
	q, _ := newQEMUSession(t, modesProgram)
	for _, to := range [][2]string{{"fill", ""}, {"pushed32", "after32"}, {"call64", "pushf64"}, {"", "popflags"}} {
		if to[0] != "" {
			q.runTo(to[0])
		}
		snap := q.do(q.eng.NextInstruction)
		if to[1] == "" {
			assert.Equal(t, q.line(to[0])+1, snap.Line)
		} else {
			assert.Equal(t, q.line(to[1]), snap.Line)
		}
		q.noBreakpoints()
		if to[1] == "popflags" {
			assert.Zero(t, snap.Stack[0].Value&0x100, "pushf saved the trap flag")
		}
	}
}

// faultIn64 and powerOffIn64 end the machine in a function of 64-bit code.
var (
	faultIn64    = strings.Replace(modesProgram, "	ret # infunc", "	lidt gdt\n	int3 # infunc", 1)
	powerOffIn64 = strings.Replace(modesProgram, "	ret # infunc", "	mov $0x604, %dx\n	mov $0x2000, %ax\n	out %ax, %dx\n	hlt # infunc", 1)
)

func TestQEMUMachineEndsDuringAStep(t *testing.T) {
	const call = ".code16\nmov $0x7000, %sp\ncall f # call\nhlt\n"
	for name, tt := range map[string]struct {
		src, at string
		cmd     func(*GDBEngine) error
		off     bool
	}{
		"fault, Next":         {call + "f: " + tripleFault + bootEnd, "call", (*GDBEngine).NextInstruction, false},
		"power off, Next":     {call + "f: mov $0x604, %dx\nmov $0x2000, %ax\nout %ax, %dx\nhlt" + bootEnd, "call", (*GDBEngine).NextInstruction, true},
		"fault, 64-bit Next":  {faultIn64, "call64", (*GDBEngine).NextInstruction, false},
		"fault, counted":      {faultIn64, "call64", func(e *GDBEngine) error { return e.EvalConsole("stepi 20") }, false},
		"power off, counted":  {powerOffIn64, "call64", func(e *GDBEngine) error { return e.EvalConsole("stepi 20") }, true},
		"fault, counted Next": {faultIn64, "call64", func(e *GDBEngine) error { return e.EvalConsole("nexti 2") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			q, _ := newQEMUSession(t, tt.src)
			q.runTo(tt.at)
			s := q.eng.currentSession()
			if tt.off {
				require.NoError(t, tt.cmd(q.eng))
				assert.Zero(t, waitEvent(t, q.ch, EventExited, qemuTimeout).ExitCode)
				waitClosed(t, q.ch, qemuTimeout)
				qemuGone(t, s)
				return
			}
			snap := q.do(func() error { return tt.cmd(q.eng) })
			assert.Equal(t, "cpu-reset", snap.StopReason)
			for name, resume := range map[string]func() error{
				"Continue": q.eng.Continue, "Step": q.eng.StepInstruction, "Next": q.eng.NextInstruction,
			} {
				require.ErrorIs(t, resume(), ErrMachineReset, name)
			}
			for _, cmd := range []string{"c", "continue", "stepi", "nexti 3", "finish", "advance 1", "jump *0x7c00"} {
				require.ErrorIs(t, q.eng.EvalConsole(cmd), ErrMachineReset, cmd)
			}
			_, err := q.eng.ReadMemory(0x7c00, 4)
			assert.NoError(t, err, "the machine can still be inspected")
		})
	}
}

const loopProgram = `.code16
start:
	xor %ax, %ax
	mov %ax, %ss
	mov $0x7000, %sp
	ljmp $SEG, $go - OFF
go:
	xor %cx, %cx # go
1:	inc %cx # loop
	mov %cx, %ss:0x600 # body
	jmp 1b
` + bootEnd

func TestQEMUBreakpoints(t *testing.T) {
	for _, based := range []bool{false, true} {
		cx := func(t *testing.T, snap Snapshot) uint64 {
			r, ok := regValue(snap, "RCX")
			require.True(t, ok)
			return r.Value & 0xffff
		}
		boot := func(t *testing.T, bps ...Breakpoint) *qemuSession {
			q, _ := newQEMUSession(t, inSegment(loopProgram, based))
			for i := range bps {
				bps[i].File, bps[i].Line = q.file, q.line("body")
			}
			require.NoError(t, q.eng.SetBreakpoints(bps))
			return q
		}
		name := fmt.Sprintf(" based=%v", based)
		t.Run("every pass"+name, func(t *testing.T) {
			q := boot(t, Breakpoint{})
			for pass := range uint64(3) {
				snap := q.do(q.eng.Continue)
				assert.Equal(t, "breakpoint-hit", snap.StopReason)
				assert.Empty(t, snap.Signal)
				assert.Equal(t, q.line("body"), snap.Line)
				assert.Equal(t, pass+1, cx(t, snap))
			}
			snap := q.do(q.eng.StepInstruction)
			assert.Equal(t, q.line("body")+1, snap.Line, "a step leaves the breakpoint")
			snap = q.do(func() error { return q.eng.EvalConsole("c") })
			assert.Equal(t, uint64(4), cx(t, snap), "a typed continue is the button")
		})
		t.Run("condition"+name, func(t *testing.T) {
			q := boot(t, Breakpoint{Condition: "$cx == 5"})
			assert.Equal(t, uint64(5), cx(t, q.do(q.eng.Continue)))
		})
		t.Run("bad condition"+name, func(t *testing.T) {
			q := boot(t, Breakpoint{Condition: "*(int*)0xffffffffffff0000 == 1"})
			snap, text := q.output(q.eng.Continue)
			assert.Equal(t, uint64(1), cx(t, snap))
			assert.Contains(t, text, "Cannot access memory")
		})
		t.Run("ignore count"+name, func(t *testing.T) {
			q := boot(t, Breakpoint{IgnoreCount: 3})
			assert.Equal(t, uint64(4), cx(t, q.do(q.eng.Continue)))
			assert.Equal(t, uint64(5), cx(t, q.do(q.eng.Continue)))
		})
		t.Run("run to a line"+name, func(t *testing.T) {
			q := boot(t)
			assert.Equal(t, uint64(1), cx(t, q.runTo("body")))
			q.noBreakpoints()
		})
		t.Run("pause between passes"+name, func(t *testing.T) {
			q := boot(t, Breakpoint{Condition: "$cx == 0x12345"})
			require.NoError(t, q.eng.Continue())
			waitEvent(t, q.ch, EventRunning, qemuTimeout)
			time.Sleep(50 * time.Millisecond)
			assert.Equal(t, "SIGINT", q.do(q.eng.Interrupt).Signal)
			assert.Equal(t, q.line("body")+1, q.runToNextLine().Line, "no interrupt is left over")
		})
		t.Run("watchpoint"+name, func(t *testing.T) {
			q := boot(t)
			q.runTo("go")
			_, err := q.eng.AddWatchpoint(WatchpointSpec{Expr: "0x600", Width: 2})
			require.NoError(t, err)
			snap := q.do(q.eng.Continue)
			assert.Equal(t, uint64(1), cx(t, snap))
		})
	}
}

// runToNextLine runs to the line after "body".
func (q *qemuSession) runToNextLine() Snapshot {
	q.t.Helper()
	require.NoError(q.t, q.eng.SetBreakpoints(nil))
	return q.do(func() error { return q.eng.RunToLocation(Breakpoint{File: q.file, Line: q.line("body") + 1}) })
}

// A logpoint cannot print where GDB does not see it, but it does not stop.
func TestQEMULogpointUnderASegmentBase(t *testing.T) {
	q, _ := newQEMUSession(t, inSegment(loopProgram, true))
	require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{
		{File: q.file, Line: q.line("loop"), LogMessage: "here"},
		{File: q.file, Line: q.line("body"), Condition: "$cx == 4"},
	}))
	snap, text := q.output(q.eng.Continue)
	assert.Equal(t, q.line("body"), snap.Line)
	assert.Equal(t, 1, strings.Count(text, basedLogpointNote), text)
}

func TestQEMUHlt(t *testing.T) {
	q, _ := newQEMUSession(t, ".code16\nsti\nhlt # on\nnop\nnop\ncli\nhlt # halt\nnop"+bootEnd)
	q.runTo("on")
	assert.Empty(t, q.do(q.eng.StepInstruction).Signal)
	q.runTo("halt")
	require.NoError(t, q.eng.StepInstruction())
	assert.Contains(t, waitEvent(t, q.ch, EventOutput, qemuTimeout).Text, "Pause")
	waitEvent(t, q.ch, EventRunning, qemuTimeout)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, "SIGINT", q.do(q.eng.Interrupt).Signal)

	q, _ = newQEMUSession(t, ".code16\nsti\n1: hlt\njmp 1b"+bootEnd)
	require.NoError(t, q.eng.Continue())
	waitEvent(t, q.ch, EventRunning, qemuTimeout)
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, "SIGINT", q.do(q.eng.Interrupt).Signal)
}

// QEMU forgets a power-off that happens during a single step.
func TestQEMUPowerOffAtAStop(t *testing.T) {
	for name, cmd := range map[string]func(*GDBEngine) error{
		"Step": (*GDBEngine).StepInstruction, "Next": (*GDBEngine).NextInstruction, "Continue": (*GDBEngine).Continue,
	} {
		for _, based := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s based=%v", name, based), func(t *testing.T) {
				q, _ := newQEMUSession(t, inSegment(".code16\nstart: ljmp $SEG, $go - OFF\ngo: mov $0x604, %dx\nmov $0x2000, %ax\nout %ax, %dx # out\nnop\n1: jmp 1b"+bootEnd, based))
				require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("out")}}))
				assert.Equal(t, q.line("out"), q.do(q.eng.Continue).Line)
				require.NoError(t, cmd(q.eng))
				assert.Zero(t, waitEvent(t, q.ch, EventExited, qemuTimeout).ExitCode)
			})
		}
	}
	t.Run("keyboard controller", func(t *testing.T) {
		q, _ := newQEMUSession(t, ".code16\nmov $0xfe, %al\nout %al, $0x64 # out\nhlt"+bootEnd)
		q.runTo("out")
		require.NoError(t, q.eng.StepInstruction())
		waitEvent(t, q.ch, EventExited, qemuTimeout)
	})
	t.Run("debug exit", func(t *testing.T) {
		q, _ := newQEMUSession(t, ".code16\nmov $16, %al\nout %al, $0xf4 # out\nhlt"+bootEnd)
		q.runTo("out")
		require.NoError(t, q.eng.StepInstruction())
		assert.Equal(t, 33, waitEvent(t, q.ch, EventExited, qemuTimeout).ExitCode)
	})
	t.Run("after a long run", func(t *testing.T) { // longer than one command may take
		t.Parallel()
		q, _ := newQEMUSession(t, `.code16
	sti
	mov $110, %cx # 6 s of timer ticks
1:	hlt
	loop 1b
	mov $0x604, %dx
	mov $0x2000, %ax
	out %ax, %dx
	nop # after
2:	jmp 2b
`+bootEnd)
		require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("after")}}))
		require.NoError(t, q.eng.Continue())
		assert.Zero(t, waitEvent(t, q.ch, EventExited, 3*qemuTimeout).ExitCode)
	})
	for _, based := range []bool{false, true} {
		t.Run(fmt.Sprintf("the next breakpoint is not passed based=%v", based), func(t *testing.T) {
			q, _ := newQEMUSession(t, inSegment(".code16\nstart: ljmp $SEG, $go - OFF\ngo: mov $0x80, %dx\nout %al, %dx # out\nnop # after\nnop # last\n1: jmp 1b"+bootEnd, based))
			require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("out")}, {File: q.file, Line: q.line("after")}, {File: q.file, Line: q.line("last")}}))
			q.do(q.eng.Continue)
			snap := q.do(q.eng.Continue)
			assert.Equal(t, q.line("after"), snap.Line)
			assert.Equal(t, "breakpoint-hit", snap.StopReason)
		})
	}
}

// Code finds its own address by calling the next instruction.
func TestQEMUNextOnACallOfTheNextInstruction(t *testing.T) {
	for _, based := range []bool{false, true} {
		q, _ := newQEMUSession(t, inSegment(".code16\nstart: mov $0x7000, %sp\nljmp $SEG, $go - OFF\ngo: call 1f # call\n1: pop %ax # pop\nhlt"+bootEnd, based))
		q.runTo("call")
		assert.Equal(t, q.line("pop"), q.do(q.eng.NextInstruction).Line)
		q.noBreakpoints()
	}
}

func TestQEMUSetNextInstruction(t *testing.T) {
	q, _ := newQEMUSession(t, inSegment(loopProgram, true))
	first := q.runTo("go")
	q.runTo("body")
	snap := q.do(func() error { return q.eng.SetNextInstruction(first.RIP) })
	assert.Equal(t, first.RIP, snap.RIP)
	assert.Equal(t, q.line("go"), snap.Line)
	require.Error(t, q.eng.SetNextInstruction(0x7c00-1)) // no instruction starts there
	assert.Equal(t, q.line("loop"), q.do(q.eng.StepInstruction).Line)
}

func TestQEMURefusals(t *testing.T) {
	q, _ := newQEMUSession(t, modesProgram)
	typed := func(cmd string) func() error { return func() error { return q.eng.EvalConsole(cmd) } }
	always := map[string]func() error{
		"catch": func() error { return q.eng.SetSyscallCatch(true) }, "until syscall": q.eng.ContinueUntilSyscall,
		"until exit": q.eng.ContinueUntilExit, "rec": func() error { return q.eng.SetRecording(true) },
		"run": typed("run"), "start": typed("start"),
	}
	only64 := map[string]func() error{
		"until call": q.eng.ContinueUntilCall, "step out": q.eng.StepOut, "stepi": typed("stepi 5"),
		"nexti": typed("nexti 5"), "finish": typed("finish"), "next": typed("next"), "advance": typed("advance pm"),
	}
	for name, cmd := range always {
		require.Error(t, cmd(), name)
	}
	for name, cmd := range only64 {
		require.ErrorContains(t, cmd(), "64-bit", name)
	}
	assert.False(t, q.eng.currentSession().running.Load())
	require.NoError(t, q.eng.SetSyscallCatch(false))

	q.runTo("lm")
	for name, cmd := range always {
		require.Error(t, cmd(), name)
	}
	assert.Equal(t, q.line("call64"), q.do(q.eng.ContinueUntilCall).Line)
}
