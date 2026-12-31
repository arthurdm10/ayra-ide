//go:build linux && rr

package debug

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/pty"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const rrTimeout = 20 * time.Second

// rrProgram is read, two calls to helper, write "hi", exit(3).
const rrProgram = `.intel_syntax noprefix
.section .bss
buf: .skip 16
.section .data
.global counter
counter: .quad 0
msg: .ascii "hi\n"
.section .text
.global _start
_start:
    mov rax, 0              # entry
    mov rdi, 0
    lea rsi, [rip+buf]
    mov rdx, 16
    syscall
    mov r12, rax            # saved
    nop                     # aftersaved
    call helper             # call1
    call helper             # call2
    mov rax, 1              # aftercalls
    mov rdi, 1
    lea rsi, [rip+msg]
    mov rdx, 3
    syscall                 # write
    mov rax, 60
    mov rdi, 3
    syscall
helper:
    push rbx
    mov rbx, 7              # inhelper
    add qword ptr [rip+counter], 1
    pop rbx                 # popped
    ret
`

const rrCrashProgram = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rbx, 5
    call helper             # call1
    mov rax, 60
    syscall
helper:
    mov rbx, 7              # inhelper
    mov qword ptr [0x10], 1 # fault
    ret
`

// lineOf returns the 1-based line of src that ends with the marker comment.
func lineOf(t *testing.T, src, marker string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.HasSuffix(l, "# "+marker) {
			return i + 1
		}
	}
	require.FailNow(t, fmt.Sprintf("no line marked %q", marker))
	return 0
}

// rrFixture builds src, records one run of it with rr and returns an engine and
// the spec that replays the recording. It never skips.
func rrFixture(t *testing.T, src, stdin string, libc bool) (*GDBEngine, LaunchSpec) {
	t.Helper()
	br, err := toolchain.GASBackend{}.Build(t.Context(), toolchain.BuildRequest{Source: src, LinkLibc: libc})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	require.NoError(t, err, "rr tests need as, ld and gcc")
	trace := filepath.Join(t.TempDir(), "trace")
	rec := exec.Command("rr", "record", "-o", trace, br.BinaryPath)
	rec.Stdin = strings.NewReader(stdin)
	// The program's own status (non-zero exit, fatal signal) is not a failure.
	out, recErr := rec.CombinedOutput()
	_, err = os.Stat(filepath.Join(trace, "version"))
	require.NoError(t, err, "rr tests need rr on PATH (run make rr-test): rr record: %v\n%s", recErr, out)
	eng := NewGDBEngine()
	t.Cleanup(eng.Stop)
	return eng, LaunchSpec{BinaryPath: br.BinaryPath, ReplayTrace: trace, Syntax: "intel"}
}

func rrStart(t *testing.T, eng *GDBEngine, spec LaunchSpec) (<-chan Event, Snapshot) {
	t.Helper()
	ch, err := eng.Start(t.Context(), spec)
	require.NoError(t, err, "Start")
	return ch, waitEvent(t, ch, EventStopped, rrTimeout).Snapshot
}

// rrDo runs an execution command and returns the stop it produces.
func rrDo(t *testing.T, ch <-chan Event, cmd func() error) Snapshot {
	t.Helper()
	require.NoError(t, cmd(), "command")
	return waitEvent(t, ch, EventStopped, rrTimeout).Snapshot
}

// stepTo runs cmd until the stop is on line.
func stepTo(t *testing.T, ch <-chan Event, cmd func() error, line int) Snapshot {
	t.Helper()
	for range 40 {
		if snap := rrDo(t, ch, cmd); snap.Line == line {
			return snap
		}
	}
	require.FailNow(t, fmt.Sprintf("line %d not reached", line))
	return Snapshot{}
}

func reg(t *testing.T, snap Snapshot, name string) uint64 {
	t.Helper()
	r, ok := regValue(snap, name)
	require.True(t, ok, "no register %s", name)
	return r.Value
}

// counterAddr is the address of the program's counter symbol.
func counterAddr(t *testing.T, eng *GDBEngine) uint64 {
	t.Helper()
	addr, err := eng.EvalAddress("&counter")
	require.NoError(t, err, "address of counter")
	return addr
}

func wantAt(t *testing.T, snap Snapshot, reason string, line int) {
	t.Helper()
	require.Equal(t, reason, snap.StopReason)
	require.Equal(t, line, snap.Line)
}

func TestRRReplayEntryAndReverseAcrossCall(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, snap := rrStart(t, eng, spec)
	wantAt(t, snap, "entry", lineOf(t, rrProgram, "entry"))
	require.Equal(t, RecordReplay, snap.Record.Mode, "entry record status = %+v", snap.Record)
	require.True(t, snap.Record.AtHistoryStart, "entry record status = %+v", snap.Record)
	require.Equal(t, 0, snap.Record.Max, "entry record status = %+v", snap.Record)
	require.Equal(t, 0, snap.Record.Logged, "entry record status = %+v", snap.Record)
	err := eng.ReverseStepInstruction()
	require.ErrorIs(t, err, ErrNoHistory, "reverse at entry = %v, want ErrNoHistory", err)
	// A republish is not a new stop, and the start stays parked.
	require.NoError(t, eng.SetDisassemblyFlavor("att"), "flavor")
	re := waitEvent(t, ch, EventStopped, rrTimeout).Snapshot
	require.Equal(t, "refresh", re.StopReason, "republish at entry = %q %+v", re.StopReason, re.Record)
	require.True(t, re.Record.AtHistoryStart, "republish at entry = %q %+v", re.StopReason, re.Record)
	require.Empty(t, re.Record.Message, "republish at entry = %q %+v", re.StopReason, re.Record)

	after := stepTo(t, ch, eng.NextInstruction, lineOf(t, rrProgram, "aftersaved"))
	require.Equal(t, uint64(4), reg(t, after, "R12"), "r12")
	before := stepTo(t, ch, eng.NextInstruction, lineOf(t, rrProgram, "call1"))
	require.Equal(t, uint64(4), reg(t, before, "R12"), "r12")
	rrDo(t, ch, eng.NextInstruction) // over call1
	back := rrDo(t, ch, eng.ReverseNextInstruction)
	require.Equal(t, before.Line, back.Line, "reverse next")
	require.Equal(t, before.RSP, back.RSP, "reverse next")
	require.Equal(t, reg(t, before, "RBX"), reg(t, back, "RBX"), "reverse next")
	back = rrDo(t, ch, eng.ReverseStepInstruction) // back to aftersaved
	require.Equal(t, uint64(4), reg(t, back, "R12"), "backward")
	require.Equal(t, after.Line, back.Line, "backward")
}

func TestRRReplayStartOfHistoryIsParked(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, entry := rrStart(t, eng, spec)
	rrDo(t, ch, eng.StepInstruction)
	snap := rrDo(t, ch, eng.ReverseStepInstruction)
	require.Equal(t, "no-history", snap.StopReason, "stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	require.True(t, snap.Record.AtHistoryStart, "stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	require.Equal(t, entry.RIP, snap.RIP, "stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	err := eng.ReverseStepInstruction()
	require.ErrorIs(t, err, ErrNoHistory, "reverse while parked = %v, want ErrNoHistory", err)
	for quiet := time.After(200 * time.Millisecond); ; {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event after refused command: %+v (channel open: %v)", ev.Kind, ok)
			require.NotEqual(t, EventStopped, ev.Kind, "event after refused command: %+v (channel open: %v)", ev.Kind, ok)
			require.NotEqual(t, EventExited, ev.Kind, "event after refused command: %+v (channel open: %v)", ev.Kind, ok)
			continue
		case <-quiet:
		}
		break
	}
	require.NoError(t, eng.StepInstruction(), "step after parking")
	for deadline := time.After(rrTimeout); ; {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "session exited")
			require.NotEqual(t, EventExited, ev.Kind, "session exited")
			if ev.Kind != EventStopped {
				continue
			}
			require.False(t, ev.Snapshot.Record.AtHistoryStart, "still parked after a forward step: %+v", ev.Snapshot.Record)
			require.Empty(t, ev.Snapshot.Record.Message, "still parked after a forward step: %+v", ev.Snapshot.Record)
		case <-deadline:
			require.FailNow(t, "no stop after the step")
		}
		break
	}

	write := lineOf(t, rrProgram, "write")
	bp := Breakpoint{File: entry.File, Line: write}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{bp}), "SetBreakpoints")
	wantAt(t, rrDo(t, ch, eng.Continue), "breakpoint-hit", write)
	require.NoError(t, eng.SetBreakpoints(nil), "SetBreakpoints")
	snap = rrDo(t, ch, eng.ReverseContinue)
	require.Equal(t, "no-history", snap.StopReason, "reverse continue = %q %+v rip=%#x", snap.StopReason, snap.Record, snap.RIP)
	require.True(t, snap.Record.AtHistoryStart, "reverse continue = %q %+v rip=%#x", snap.StopReason, snap.Record, snap.RIP)
	require.Equal(t, entry.RIP, snap.RIP, "reverse continue = %q %+v rip=%#x", snap.StopReason, snap.Record, snap.RIP)
}

func TestRRReplayEndOfRecording(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	atEnd := func(snap Snapshot) {
		t.Helper()
		require.Equal(t, "replay-end", snap.StopReason, "stop = %q signal %q crash %v record %+v, want the end of the recording", snap.StopReason, snap.Signal, snap.Crash, snap.Record)
		require.Empty(t, snap.Signal, "stop = %q signal %q crash %v record %+v, want the end of the recording", snap.StopReason, snap.Signal, snap.Crash, snap.Record)
		require.Nil(t, snap.Crash, "stop = %q signal %q crash %v record %+v, want the end of the recording", snap.StopReason, snap.Signal, snap.Crash, snap.Record)
		require.True(t, snap.Record.AtHistoryEnd, "stop = %q signal %q crash %v record %+v, want the end of the recording", snap.StopReason, snap.Signal, snap.Crash, snap.Record)
		require.Equal(t, ErrReplayEnd.Error(), snap.Record.Message, "stop = %q signal %q crash %v record %+v, want the end of the recording", snap.StopReason, snap.Signal, snap.Crash, snap.Record)
	}
	refused := func() {
		t.Helper()
		for name, cmd := range map[string]func() error{
			"Continue":          eng.Continue,
			"StepInstruction":   eng.StepInstruction,
			"NextInstruction":   eng.NextInstruction,
			"StepOut":           eng.StepOut,
			"ContinueUntilCall": eng.ContinueUntilCall,
			"RunToAddress":      func() error { return eng.RunToAddress(0x401000) },
			"RunToLocation":     func() error { return eng.RunToLocation(Breakpoint{File: "x.s", Line: 1}) },
		} {
			err := cmd()
			require.ErrorIs(t, err, ErrReplayEnd, "%s at the end = %v, want ErrReplayEnd", name, err)
		}
	}
	atEnd(rrDo(t, ch, eng.Continue))
	refused()
	// A republish of the same stop must keep the session parked.
	require.NoError(t, eng.SetDisassemblyFlavor("att"), "flavor")
	republished := waitEvent(t, ch, EventStopped, rrTimeout).Snapshot
	require.True(t, republished.Record.AtHistoryEnd, "republish unparked the end: %q %+v", republished.StopReason, republished.Record)
	require.Equal(t, "refresh", republished.StopReason, "republish unparked the end: %+v", republished.Record)
	refused()

	snap := rrDo(t, ch, eng.ReverseStepInstruction)
	require.False(t, snap.Record.AtHistoryEnd, "still parked after a reverse step: %+v", snap.Record)
	require.Empty(t, snap.Record.Message, "still parked after a reverse step: %+v", snap.Record)
	atEnd(rrDo(t, ch, eng.Continue))
}

// rrLoopProgram replays far longer than a test waits: rr stops at each syscall.
const rrLoopProgram = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rbx, 100000
again:
    mov rax, 39
    syscall
    dec rbx
    jnz again
    mov rax, 60
    syscall
`

// GDB ends a count at any stop it did not make, the end of the recording
// included, so a counted command typed in the console leaves the replay usable.
func TestRRReplayCountedCommandsStopAtTheEnd(t *testing.T) {
	// console runs cmd and returns its one stop.
	console := func(t *testing.T, eng *GDBEngine, ch <-chan Event, cmd string) Snapshot {
		t.Helper()
		snap := rrDo(t, ch, func() error { return eng.EvalConsole(cmd) })
		for quiet := time.After(200 * time.Millisecond); ; {
			select {
			case ev := <-ch:
				require.NotEqual(t, EventStopped, ev.Kind, "%q stopped twice", cmd)
				require.NotEqual(t, EventExited, ev.Kind, "%q ended the session", cmd)
			case <-quiet:
				return snap
			}
		}
	}
	parked := func(t *testing.T, eng *GDBEngine, ch <-chan Event, snap Snapshot) {
		t.Helper()
		require.Equal(t, "replay-end", snap.StopReason, "signal %q record %+v", snap.Signal, snap.Record)
		for _, cmd := range []string{"stepi 5", "continue 2"} {
			require.ErrorIs(t, eng.EvalConsole(cmd), ErrReplayEnd, cmd)
		}
		require.False(t, rrDo(t, ch, eng.ReverseStepInstruction).Record.AtHistoryEnd)
	}

	for _, cmd := range []string{"stepi 1000", "nexti 1000", "step 1000", "next 1000", "continue 5"} {
		t.Run(cmd, func(t *testing.T) {
			eng, spec := rrFixture(t, rrProgram, "abc\n", false)
			ch, _ := rrStart(t, eng, spec)
			parked(t, eng, ch, console(t, eng, ch, cmd))
		})
	}

	t.Run("a breakpoint cuts a count short", func(t *testing.T) {
		eng, spec := rrFixture(t, rrProgram, "abc\n", false)
		ch, entry := rrStart(t, eng, spec)
		line := lineOf(t, rrProgram, "inhelper")
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: line}}))
		wantAt(t, console(t, eng, ch, "stepi 1000"), "breakpoint-hit", line)
		// The count is the breakpoint's ignore count, and runs out of recording.
		parked(t, eng, ch, console(t, eng, ch, "continue 5"))
	})

	t.Run("a signal cuts a count short", func(t *testing.T) {
		eng, spec := rrFixture(t, rrCrashProgram, "", false)
		ch, _ := rrStart(t, eng, spec)
		require.Equal(t, "SIGSEGV", console(t, eng, ch, "stepi 1000").Signal)
		parked(t, eng, ch, console(t, eng, ch, "stepi 1000"))
	})

	// A typed count is not tried: with rr 5.9.0 and GDB 16.3 an interrupt is
	// ignored while stepping.
	t.Run("Interrupt", func(t *testing.T) {
		eng, spec := rrFixture(t, rrLoopProgram, "", false)
		ch, _ := rrStart(t, eng, spec)
		require.NoError(t, eng.EvalConsole("continue"))
		waitEvent(t, ch, EventRunning, rrTimeout)
		time.Sleep(100 * time.Millisecond) // let the replay get going
		snap := rrDo(t, ch, eng.Interrupt)
		require.Equal(t, "signal-received", snap.StopReason, "record %+v", snap.Record)
		rrDo(t, ch, eng.ReverseStepInstruction)
	})
}

func TestRRReplayIsReadOnly(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, entry := rrStart(t, eng, spec)
	counter := counterAddr(t, eng)
	for name, err := range map[string]error{
		"WriteRegister":      eng.WriteRegister("rbx", 5),
		"ToggleFlag":         eng.ToggleFlag("ZF"),
		"WriteMemory":        eng.WriteMemory(counter, []byte{1}),
		"SetNextInstruction": eng.SetNextInstruction(entry.RIP),
		"WriteSIMDLane":      eng.WriteSIMDLane("xmm0", "int32", 0, "1"),
	} {
		assert.ErrorIs(t, err, ErrReplayReadOnly, "%s = %v, want ErrReplayReadOnly", name, err)
	}
	for name, err := range map[string]error{
		"SetSyscallCatch":      eng.SetSyscallCatch(true),
		"ContinueUntilSyscall": eng.ContinueUntilSyscall(),
		"ContinueUntilExit":    eng.ContinueUntilExit(),
	} {
		if assert.ErrorIs(t, err, errors.ErrUnsupported, "%s", name) {
			assert.Contains(t, err.Error(), "syscall catchpoints are not available in an rr replay", "%s", name)
		}
	}
	for _, on := range []bool{true, false} {
		assert.Error(t, eng.SetRecording(on), "SetRecording(%v) succeeded", on)
	}
	snap := rrDo(t, ch, eng.StepInstruction) // mov rax, 0: does not write rbx
	got := reg(t, snap, "RBX")
	require.Zero(t, got, "rbx = %d, want 0: the refused write went through", got)
}

func TestRRReplayWatchpointBothDirections(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	_, err := eng.AddWatchpoint(WatchpointSpec{Expr: "counter", Width: 8, Kind: WatchWrite})
	require.NoError(t, err, "AddWatchpoint")
	inHelper := func(snap Snapshot) {
		t.Helper()
		lo, hi := lineOf(t, rrProgram, "inhelper"), lineOf(t, rrProgram, "popped")
		require.Equal(t, "watchpoint-trigger", snap.StopReason)
		require.GreaterOrEqual(t, snap.Line, lo)
		require.LessOrEqual(t, snap.Line, hi)
	}
	inHelper(rrDo(t, ch, eng.Continue))
	inHelper(rrDo(t, ch, eng.Continue))
	require.Equal(t, "replay-end", rrDo(t, ch, eng.Continue).StopReason, "third continue")
	back := rrDo(t, ch, eng.ReverseContinue)
	inHelper(back)
	got, err := eng.ReadMemory(counterAddr(t, eng), 8)
	require.NoError(t, err, "counter = %v, %v, want 1", got, err)
	require.True(t, bytes.Equal(got, []byte{1, 0, 0, 0, 0, 0, 0, 0}), "counter = %v, %v, want 1", got, err)
}

func TestRRReplayGuardBackward(t *testing.T) {
	src := ".intel_syntax noprefix\n.text\n.global _start\n" + guarded
	eng, spec := rrFixture(t, src, "", false)
	ch, snap := rrStart(t, eng, spec)
	ampleBudget(eng)
	bp := Breakpoint{File: snap.File, Line: lineOf(t, src, "after")}
	snap = rrDo(t, ch, func() error { return eng.RunToLocation(Breakpoint{File: bp.File, Line: lineOf(t, src, "before")}) })
	require.Len(t, snap.Frames, 2, snap.FramesReason)
	ret := snap.Frames[0].ReturnAddr
	snap = rrDo(t, ch, func() error { return eng.RunToLocation(bp) })
	require.Len(t, snap.Frames, 2, snap.FramesReason)
	want := GuardHit{
		Guard: guardSlot(t, eng, snap.Frames[0], ""), File: bp.File, Line: lineOf(t, src, "return"),
		Old: ret, OldText: "_start+0x5", New: framesDamage,
	}
	for _, run := range []func() error{eng.ReverseContinue, eng.Continue} {
		snap = rrDo(t, ch, run)
		require.NotNil(t, snap.GuardHit, "%s at line %d: %s", snap.StopReason, snap.Line, snap.FramesReason)
		assert.Contains(t, snap.GuardHit.Insn, "mov")
		want.Insn = snap.GuardHit.Insn
		assert.Equal(t, want, *snap.GuardHit)
	}
}

func TestRRReplayVMMapComesFromGDB(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	_, snap := rrStart(t, eng, spec)
	has := func(f func(ProcMap) bool) bool { return slices.ContainsFunc(snap.VMMap, f) }
	assert.True(t, has(func(m ProcMap) bool {
		return m.Perms == "r-xp" && filepath.Base(m.Path) == filepath.Base(spec.BinaryPath)
	}), "no code mapping of the binary in %+v", snap.VMMap)
	assert.True(t, has(func(m ProcMap) bool { return m.Path == "[stack]" }), "no [stack] mapping in %+v", snap.VMMap)
	if assert.NotEmpty(t, snap.Stack, "first stack slot not classified as stack") {
		assert.Equal(t, "stack", ClassifyPointer(snap.Stack[0].Address, snap.VMMap), "first stack slot not classified as stack")
	}
}

func TestRRReplayStopAtMain(t *testing.T) {
	src := ".intel_syntax noprefix\n.text\n.global main\nmain:\n    mov eax, 7 # first\n    ret\n"
	eng, spec := rrFixture(t, src, "", true)
	spec.StopAtMain = true
	ch, snap := rrStart(t, eng, spec)
	wantAt(t, snap, "breakpoint-hit", lineOf(t, src, "first"))
	require.Equal(t, RecordReplay, snap.Record.Mode, "record = %+v", snap.Record)
	require.False(t, snap.Record.AtHistoryStart, "record = %+v", snap.Record)
	select {
	case ev := <-ch:
		require.NotEqual(t, EventStopped, ev.Kind, "second stop event: %q", ev.Snapshot.StopReason)
	case <-time.After(300 * time.Millisecond):
	}
	// The recording starts in the dynamic loader.
	snap = rrDo(t, ch, eng.ReverseContinue)
	require.Equal(t, "no-history", snap.StopReason, "reverse from main = %q %+v, want the start", snap.StopReason, snap.Record)
	require.True(t, snap.Record.AtHistoryStart, "reverse from main = %q %+v, want the start", snap.StopReason, snap.Record)
}

func TestRRReplayOutputGoesToTTY(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	master, slave, err := pty.Open()
	require.NoError(t, err, "pty")
	t.Cleanup(func() { _ = slave.Close(); _ = master.Close() })
	spec.TTY = slave.Name()
	ch, _ := rrStart(t, eng, spec)
	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(master).ReadString('\n')
		got <- line
	}()
	snap := rrDo(t, ch, eng.Continue)
	require.Equal(t, "replay-end", snap.StopReason, "continue = %q, want replay-end", snap.StopReason)
	select {
	case line := <-got:
		require.Equal(t, "hi", strings.TrimRight(line, "\r\n"), "tty output = %q", line)
	case <-time.After(rrTimeout):
		require.FailNow(t, "no output on the tty")
	}
}

func TestRRReplayStopKillsServer(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	running := func() bool {
		cmdlines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		for _, f := range cmdlines {
			if raw, err := os.ReadFile(f); err == nil && bytes.Contains(raw, []byte(spec.ReplayTrace)) {
				return true
			}
		}
		return false
	}
	require.True(t, running(), "rr replay not running during the session")
	eng.Stop()
	waitClosed(t, ch, rrTimeout)
	require.False(t, running(), "a process still holds the trace directory")
}

func TestRRReplayCrash(t *testing.T) {
	eng, spec := rrFixture(t, rrCrashProgram, "", false)
	ch, _ := rrStart(t, eng, spec)
	fault := rrDo(t, ch, eng.Continue)
	line := lineOf(t, rrCrashProgram, "fault")
	require.Equal(t, "SIGSEGV", fault.Signal, "fault stop = %q line %d crash %v record %+v", fault.Signal, fault.Line, fault.Crash, fault.Record)
	require.Equal(t, line, fault.Line, "fault stop = %q line %d crash %v record %+v", fault.Signal, fault.Line, fault.Crash, fault.Record)
	require.NotNil(t, fault.Crash, "fault stop = %q line %d crash %v record %+v", fault.Signal, fault.Line, fault.Crash, fault.Record)
	require.False(t, fault.Record.AtHistoryEnd, "fault stop = %q line %d crash %v record %+v", fault.Signal, fault.Line, fault.Crash, fault.Record)
	require.Equal(t, uint64(0x10), fault.Crash.FaultAddr)
	require.Equal(t, segvMapErr, fault.Crash.Code)
	require.Equal(t, "Null pointer dereference at 0x10", fault.Crash.Summary)
	// Ruling 14: the first reverse step answers with the same fault.
	snap := rrDo(t, ch, eng.ReverseStepInstruction)
	require.Equal(t, fault.RIP, snap.RIP, "first reverse step")
	require.Equal(t, "SIGSEGV", snap.Signal, "first reverse step")
	snap = rrDo(t, ch, eng.ReverseStepInstruction)
	require.Empty(t, snap.Signal, "second reverse step")
	require.Equal(t, lineOf(t, rrCrashProgram, "inhelper"), snap.Line, "second reverse step")
	snap = rrDo(t, ch, eng.ReverseStepInstruction)
	require.Equal(t, lineOf(t, rrCrashProgram, "call1"), snap.Line, "third reverse step = line")
	require.NotEqual(t, uint64(7), reg(t, snap, "RBX"), "third reverse step = line")
	stepTo(t, ch, eng.StepInstruction, line)
	snap = rrDo(t, ch, eng.StepInstruction) // the fault again
	require.Equal(t, "SIGSEGV", snap.Signal, "step onto the fault = %q", snap.StopReason)
	snap = rrDo(t, ch, eng.StepInstruction)
	require.Equal(t, "replay-end", snap.StopReason, "step past the fault = %q %+v", snap.StopReason, snap.Record)
	require.True(t, snap.Record.AtHistoryEnd, "step past the fault = %q %+v", snap.StopReason, snap.Record)
	eng.Stop()

	eng2 := NewGDBEngine()
	t.Cleanup(eng2.Stop)
	ch, _ = rrStart(t, eng2, spec)
	rrDo(t, ch, eng2.Continue)
	// Continuing past the fault parks at the end instead of ending the session.
	snap = rrDo(t, ch, eng2.Continue)
	require.Equal(t, "replay-end", snap.StopReason, "continue past the fault = %q %+v", snap.StopReason, snap.Record)
	require.True(t, snap.Record.AtHistoryEnd, "continue past the fault = %q %+v", snap.StopReason, snap.Record)
	select {
	case ev, open := <-ch:
		require.True(t, open, "session ended: open=%v %+v", open, ev)
		require.NotEqual(t, EventExited, ev.Kind, "session ended: open=%v %+v", open, ev)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRRReplayMissingTrace(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	for _, dir := range []string{t.TempDir(), "relative/trace"} {
		spec.ReplayTrace = dir
		_, err := eng.Start(t.Context(), spec)
		if assert.Error(t, err, "Start(%q)", dir) {
			assert.Contains(t, err.Error(), "no rr recording at "+dir, "Start(%q)", dir)
		}
	}
}

// A replay refuses breakpoint changes while the program runs, yet GDB drops a
// breakpoint it refused to delete. Wanting it again must insert it again.
func TestRRReplayBreakpointChangeWhileRunning(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    nop
    mov ebx, 1              # before
    mov ecx, 2000000000
spin:
    dec ecx
    jnz spin
    mov eax, 60
    syscall
`
	eng, spec := rrFixture(t, src, "", false)
	ch, entry := rrStart(t, eng, spec)
	line := lineOf(t, src, "before")
	bps := []Breakpoint{{File: entry.File, Line: line}}
	for range 3 { // past the breakpoint's line
		rrDo(t, ch, eng.StepInstruction)
	}
	require.NoError(t, eng.SetBreakpoints(bps))
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventRunning, rrTimeout)
	for _, want := range [][]Breakpoint{nil, bps} {
		err := eng.SetBreakpoints(want)
		require.Error(t, err, "SetBreakpoints(%v) while running", want)
		require.Contains(t, err.Error(), "target is running", "SetBreakpoints(%v) while running", want)
	}
	waitEvent(t, ch, EventStopped, rrTimeout)
	require.NoError(t, eng.SetBreakpoints(bps), "retry at the stop")
	rec, err := eng.currentSession().conn.command(t.Context(), "-break-list")
	require.NoError(t, err, "GDB holds %q", rec.Line)
	require.Equal(t, 1, strings.Count(rec.Line, "bkpt={"), "GDB holds %q", rec.Line)
	snap := rrDo(t, ch, eng.ReverseContinue)
	require.Equal(t, line, snap.Line, "reverse continue stopped on line %d (%s, breakpoint %v), want the breakpoint on %d", snap.Line, snap.StopReason, snap.Breakpoint, line)
	require.NotNil(t, snap.Breakpoint, "reverse continue stopped on line %d (%s, breakpoint %v), want the breakpoint on %d", snap.Line, snap.StopReason, snap.Breakpoint, line)
}

// rrRunLog runs an execution command and returns the stop it produces with the
// Console lines that start with prefix, in order. It adds the trace rows that
// arrive meanwhile to traces, unless that is nil.
func rrRunLog(t *testing.T, ch <-chan Event, prefix string, traces *int, cmd func() error) (Snapshot, []string) {
	t.Helper()
	require.NoError(t, cmd(), "command")
	var out strings.Builder
	for deadline := time.After(rrTimeout); ; {
		select {
		case ev, ok := <-ch:
			require.False(t, !ok || ev.Kind == EventExited, "session ended while running; output:\n%s", out.String())
			if ev.Kind == EventOutput {
				out.WriteString(ev.Text)
			}
			if ev.Kind == EventTrace && traces != nil {
				*traces++
			}
			if ev.Kind != EventStopped {
				continue
			}
			var lines []string
			for l := range strings.Lines(out.String()) {
				if strings.HasPrefix(l, prefix) {
					lines = append(lines, strings.TrimSpace(l))
				}
			}
			return ev.Snapshot, lines
		case <-deadline:
			require.FailNow(t, fmt.Sprintf("no stop; output:\n%s", out.String()))
		}
	}
}

func wantRRStart(t *testing.T, snap, entry Snapshot) {
	t.Helper()
	require.Equal(t, "no-history", snap.StopReason, "stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	require.True(t, snap.Record.AtHistoryStart, "stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
	require.Equal(t, entry.RIP, snap.RIP, "stop = %q start=%v rip=%#x, want no-history at %#x", snap.StopReason, snap.Record.AtHistoryStart, snap.RIP, entry.RIP)
}

// Going backward, GDB steps off a breakpoint it does not stop at and resumes.
// When that step ends on the first instruction of the recording, rr dies on the
// resume, so these programs put the breakpoint on the second one.

const rrCountdown = `.intel_syntax noprefix
.text
.global _start
_start:
    mov rcx, 3              # first
again:
    dec rcx                 # second
    jnz again
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRRLogPrintsBackwardToTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrCountdown, "second"), LogMessage: "rcx={$rcx:d}"}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{bp}), "SetBreakpoints")
	for round := range 2 {
		snap, got := rrRunLog(t, ch, "rcx=", nil, eng.Continue)
		want := []string{"rcx=3", "rcx=2", "rcx=1"}
		require.Equal(t, "replay-end", snap.StopReason, "round %d: forward = %q %v, want replay-end %v", round, snap.StopReason, got, want)
		require.True(t, slices.Equal(got, want), "round %d: forward = %q %v, want replay-end %v", round, snap.StopReason, got, want)
		snap, got = rrRunLog(t, ch, "rcx=", nil, eng.ReverseContinue)
		want = []string{"rcx=1", "rcx=2", "rcx=3"}
		require.True(t, slices.Equal(got, want), "round %d: backward = %v, want %v", round, got, want)
		wantRRStart(t, snap, entry)
	}
}

func TestRRSkippedBreakpointBackwardToTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrCountdown, "second"), IgnoreCount: 100}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{bp}), "SetBreakpoints")
	require.Equal(t, "replay-end", rrDo(t, ch, eng.Continue).StopReason, "continue")
	snap, got := rrRunLog(t, ch, "", nil, eng.ReverseContinue)
	wantRRStart(t, snap, entry)
	out := strings.Join(got, "\n")
	require.Contains(t, out, "Reached start of recorded history", "the Console names the engine's own breakpoint")
	require.NotContains(t, out, "Breakpoint ", "the Console names the engine's own breakpoint")
}

// rrLoopToEntry passes the address where the recording starts, with the same
// stack pointer, without being at the start.
const rrLoopToEntry = `.intel_syntax noprefix
.data
.global counter
counter: .quad 0
.text
.global _start
_start:
    inc qword ptr [counter] # first
    cmp qword ptr [counter], 3 # second
    jne _start
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRRLogBackwardThroughLoopToEntry(t *testing.T) {
	eng, spec := rrFixture(t, rrLoopToEntry, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrLoopToEntry, "second"), LogMessage: "n={*(long*)&counter:d}"}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{bp}), "SetBreakpoints")
	require.Equal(t, "replay-end", rrDo(t, ch, eng.Continue).StopReason, "continue")
	snap, got := rrRunLog(t, ch, "n=", nil, eng.ReverseContinue)
	want := []string{"n=3", "n=2", "n=1"}
	require.True(t, slices.Equal(got, want), "backward = %v, want %v", got, want)
	wantRRStart(t, snap, entry)
	n, err := eng.ReadMemory(counterAddr(t, eng), 8)
	require.NoError(t, err, "counter at the start = %v, %v, want 0", n, err)
	require.True(t, bytes.Equal(n, make([]byte, 8)), "counter at the start = %v, %v, want 0", n, err)
}

func TestRRLaterPassOverEntryIsNotTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrLoopToEntry, "", false)
	ch, entry := rrStart(t, eng, spec)
	first := lineOf(t, rrLoopToEntry, "first")

	for range 4 { // inc, cmp, jne, inc
		rrDo(t, ch, eng.StepInstruction)
	}
	wantAt(t, rrDo(t, ch, eng.ReverseStepInstruction), "end-stepping-range", first)

	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: first}}), "SetBreakpoints")
	for rrDo(t, ch, eng.Continue).StopReason != "replay-end" {
	}
	for _, want := range []byte{2, 1, 0} {
		snap := rrDo(t, ch, eng.ReverseContinue)
		n, err := eng.ReadMemory(counterAddr(t, eng), 1)
		require.NoError(t, err, "counter = %v", n)
		require.Equal(t, want, n[0], "counter = %v", n)
		require.Equal(t, want == 0, snap.Record.AtHistoryStart, "counter = %v", n)
	}
	err := eng.ReverseContinue()
	require.ErrorIs(t, err, ErrNoHistory, "reverse at the start = %v, want ErrNoHistory", err)
}

func TestRRLogBackwardOverFirstCall(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    call f                  # first
    mov eax, 60             # aftercall
    xor edi, edi
    syscall
f:
    mov ebx, 7              # second
    ret
`
	eng, spec := rrFixture(t, src, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, src, "second"), LogMessage: "f"}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{bp}), "SetBreakpoints")
	require.Equal(t, lineOf(t, src, "aftercall"), rrDo(t, ch, eng.NextInstruction).Line, "next stopped at line")
	snap, got := rrRunLog(t, ch, "f", nil, eng.ReverseNextInstruction)
	require.Equal(t, []string{"f"}, got, "backward = %v, want [f]", got)
	wantRRStart(t, snap, entry)
}

func TestRRUserBreakpointAtTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	bp := Breakpoint{File: entry.File, Line: lineOf(t, rrCountdown, "first")}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{bp}), "SetBreakpoints")
	require.Equal(t, "replay-end", rrDo(t, ch, eng.Continue).StopReason, "continue")
	snap := rrDo(t, ch, eng.ReverseContinue)
	wantRRStart(t, snap, entry)
	require.NotNil(t, snap.Breakpoint)
	require.Equal(t, bp, *snap.Breakpoint)
}

func TestRRConsoleReverseContinueIsGuarded(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	second := lineOf(t, rrCountdown, "second")
	err := eng.SetBreakpoints([]Breakpoint{
		{File: entry.File, Line: second, LogMessage: "rcx={$rcx:d}"},
		{File: entry.File, Line: second, TraceID: 1, TraceExprs: "$rcx"},
	})
	require.NoError(t, err, "SetBreakpoints")
	for _, cmd := range []string{"reverse-continue", "with print pretty on -- rc"} {
		traces := 0
		rrRunLog(t, ch, "", &traces, eng.Continue)
		require.Equal(t, 3, traces, "%d trace rows forward, want 3", traces)
		traces = 0
		typed := func() error { return eng.EvalConsole(cmd) }
		snap, got := rrRunLog(t, ch, "rcx=", &traces, typed)
		want := []string{"rcx=1", "rcx=2", "rcx=3"}
		require.True(t, slices.Equal(got, want), "%s = %v with %d trace rows, want %v and none", cmd, got, traces, want)
		require.Equal(t, 0, traces, "%s = %v with %d trace rows, want %v and none", cmd, got, traces, want)
		wantRRStart(t, snap, entry)
		err = typed()
		require.ErrorIs(t, err, ErrNoHistory, "%s at the start = %v, want ErrNoHistory", cmd, err)
	}
}

func TestRRReplayConsoleRefusesWhatWouldMislead(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	require.ErrorIs(t, eng.EvalConsole("set $rbx = 5"), ErrReplayReadOnly)
	require.ErrorIs(t, eng.EvalConsole("print $_siginfo"), errReplaySiginfo)
	require.ErrorIs(t, eng.EvalConsole("thread apply all stepi"), errApplyRuns)
	require.ErrorIs(t, eng.EvalConsole("set exec-direction reverse"), errReplayReverse)
	require.NoError(t, eng.EvalConsole("set $mine = $rip"))
	waitEvent(t, ch, EventStopped, rrTimeout)
	require.NoError(t, eng.EvalConsole("set print pretty on"))
	waitEvent(t, ch, EventStopped, rrTimeout)
	rrDo(t, ch, eng.StepInstruction)
	rrDo(t, ch, eng.ReverseStepInstruction) // still works
	require.Equal(t, "replay-end", rrDo(t, ch, eng.Continue).StopReason)
	for _, cmd := range []string{"stepi", "si 3", "continue"} {
		require.ErrorIs(t, eng.EvalConsole(cmd), ErrReplayEnd, "%q", cmd)
	}
	rrDo(t, ch, func() error { return eng.EvalConsole("reverse-stepi") })
}

// What the console is checked for is what a command runs, not how it is typed.
func TestRRReplayConsoleResolvesIndirectCommands(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{
		{File: entry.File, Line: lineOf(t, rrCountdown, "second"), LogMessage: "rcx={$rcx:d}"},
	}), "SetBreakpoints")
	script := filepath.Join(t.TempDir(), "defs.gdb")
	require.NoError(t, os.WriteFile(script, []byte(`define wr
  set $arg0 = 5
end
define mine
  set $seen = $rcx
end
`), 0o600))
	typed := func(cmd string) {
		t.Helper()
		require.NoError(t, eng.EvalConsole(cmd), "%q", cmd)
		waitEvent(t, ch, EventStopped, rrTimeout)
	}
	typed("source " + script)
	typed("alias rr1 = reverse-continue")
	typed("alias sv = set var")
	require.ErrorIs(t, eng.EvalConsole("sv $rcx = 5"), ErrReplayReadOnly)
	require.ErrorIs(t, eng.EvalConsole("wr $rcx"), ErrReplayReadOnly)
	require.ErrorIs(t, eng.EvalConsole(`eval "set $rcx = %d", 5`), ErrReplayReadOnly)
	typed("mine")

	rrRunLog(t, ch, "", nil, eng.Continue)
	backward := func() error { return eng.EvalConsole("rr1") }
	snap, got := rrRunLog(t, ch, "rcx=", nil, backward)
	require.Equal(t, []string{"rcx=1", "rcx=2", "rcx=3"}, got)
	wantRRStart(t, snap, entry)
	require.ErrorIs(t, backward(), ErrNoHistory)
}

// An interrupt waits for rr's next event, here the exit, where rr reports it
// instead of the end.
func TestRRReplayInterruptAtTheEndIsParked(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov ecx, 1500000000
spin:
    dec ecx
    jnz spin
    mov eax, 60
    syscall
`
	eng, spec := rrFixture(t, src, "", false)
	ch, _ := rrStart(t, eng, spec)
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventRunning, rrTimeout)
	time.Sleep(100 * time.Millisecond) // sooner, it stops at the start
	parked := func(snap Snapshot) {
		t.Helper()
		require.Equal(t, "replay-end", snap.StopReason, "record %+v", snap.Record)
		require.True(t, snap.Record.AtHistoryEnd, "record %+v", snap.Record)
		require.ErrorIs(t, eng.Continue(), ErrReplayEnd)
	}
	parked(rrDo(t, ch, eng.Interrupt))
	parked(rrDo(t, ch, func() error { return eng.EvalConsole("rsi 0") }))
	for range 3 { // the first steps back may answer with the end again
		if !rrDo(t, ch, eng.ReverseStepInstruction).Record.AtHistoryEnd {
			return
		}
	}
	require.FailNow(t, "still parked after stepping back")
}

// The recording ends with the exit of a child that outlives the program.
func TestRRReplayInterruptAtTheEndBeforeAChildExits(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov eax, 57             # fork
    syscall
    mov ecx, 1500000000
    test eax, eax
    jnz spin
    mov eax, 34             # pause
    syscall
spin:
    dec ecx
    jnz spin
    mov ebx, 1              # only the exit is left
    mov eax, 60
    syscall
`
	eng, spec := rrFixture(t, src, "", false)
	ch, _ := rrStart(t, eng, spec)
	for range 3 { // past the fork, whose event an interrupt would stop at
		rrDo(t, ch, eng.StepInstruction)
	}
	for range 5 { // the first interrupts stop where rr switched to the child
		require.NoError(t, eng.Continue())
		waitEvent(t, ch, EventRunning, rrTimeout)
		time.Sleep(50 * time.Millisecond)
		if snap := rrDo(t, ch, eng.Interrupt); reg(t, snap, "RBX") == 1 {
			require.Equal(t, "replay-end", snap.StopReason, "record %+v", snap.Record)
			require.ErrorIs(t, eng.Continue(), ErrReplayEnd)
			return
		}
	}
	require.FailNow(t, "the exit was not reached")
}

func TestRRTypedRunParksAtTheStart(t *testing.T) {
	eng, spec := rrFixture(t, rrCountdown, "", false)
	ch, entry := rrStart(t, eng, spec)
	for range 3 {
		rrDo(t, ch, eng.StepInstruction)
	}
	wantRRStart(t, rrDo(t, ch, func() error { return eng.EvalConsole("run") }), entry)
	require.ErrorIs(t, eng.ReverseContinue(), ErrNoHistory)
}

// The registers and flags cannot tell the passes of this loop apart.
func TestRRSameRegistersLaterAreNotTheStart(t *testing.T) {
	const src = `.intel_syntax noprefix
.data
.global counter
counter: .quad 3
.text
.global _start
_start:
    dec qword ptr [counter]
    jz done
    cmp rax, rax            # the flags of the start
    jmp _start
done:
    mov eax, 60
    syscall
`
	eng, spec := rrFixture(t, src, "", false)
	ch, _ := rrStart(t, eng, spec)
	require.Equal(t, "replay-end", rrDo(t, ch, eng.Continue).StopReason)
	for _, want := range []byte{1, 2, 3} {
		snap := rrDo(t, ch, eng.ReverseContinue)
		n, err := eng.ReadMemory(counterAddr(t, eng), 1)
		require.NoError(t, err)
		require.Equal(t, want, n[0], "counter")
		require.Equal(t, want == 3, snap.Record.AtHistoryStart, "counter = %d", n[0])
	}
}

func TestRRReplayCrashThroughFS(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov eax, 158            # arch_prctl
    mov edi, 0x1002
    mov esi, 0x2000
    syscall
    mov rax, fs:[-8]
`
	eng, spec := rrFixture(t, src, "", false)
	ch, _ := rrStart(t, eng, spec)
	snap := rrDo(t, ch, eng.Continue)
	require.Equal(t, "SIGSEGV", snap.Signal)
	require.NotNil(t, snap.Crash)
	require.Equal(t, uint64(0x1ff8), snap.Crash.FaultAddr, "%s", snap.Crash.Summary)
}

func TestRRFrames(t *testing.T) {
	src := ".intel_syntax noprefix\n.text\n.global _start\n" + overflow
	eng, spec := rrFixture(t, src, "", false)
	ch, snap := rrStart(t, eng, spec)
	ampleBudget(eng)
	stop := func(marker string) Breakpoint { return Breakpoint{File: snap.File, Line: lineOf(t, src, marker)} }
	before := rrDo(t, ch, func() error { return eng.RunToLocation(stop("before")) })
	require.Equal(t, []string{"f", "_start"}, frameNames(before.Frames), before.FramesReason)
	assert.True(t, before.Frames[1].Outermost)
	noneOverwritten(t, before.Frames)
	after := rrDo(t, ch, func() error { return eng.RunToLocation(stop("after")) })
	require.Equal(t, []string{"f", "_start"}, frameNames(after.Frames), after.FramesReason)
	assert.True(t, after.Frames[0].Overwritten)
	assert.Equal(t, before.Frames[0].ReturnAddr, after.Frames[0].ReturnAddr)

	// Going back forgets the frames, and the ones found there count again.
	for range 2 {
		snap = rrDo(t, ch, eng.ReverseStepInstruction)
	}
	require.Equal(t, []string{"f", "_start"}, frameNames(snap.Frames), snap.FramesReason)
	noneOverwritten(t, snap.Frames)
	require.True(t, rrDo(t, ch, func() error { return eng.RunToLocation(stop("after")) }).Frames[0].Overwritten)
}

// What a stop explains is read from the replay, not from the process that has
// the recorded pid now.
func TestRRReplayExplainsValues(t *testing.T) {
	eng, spec := rrFixture(t, rrProgram, "abc\n", false)
	ch, _ := rrStart(t, eng, spec)
	snap := stepTo(t, ch, eng.NextInstruction, lineOf(t, rrProgram, "write"))
	rsi, _ := regValue(snap, "RSI")
	require.Equal(t, "msg", rsi.Symbol)
	require.Equal(t, "data", rsi.Class)
	require.NotNil(t, snap.SyscallCall)
	require.Equal(t, 1, snap.SyscallCall.Number)
	require.Equal(t, "hi\n", string(snap.SyscallCall.Mem[1][:3]))
}
