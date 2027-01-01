package debug

import (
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
)

// linkAsm assembles src as dir/name and links it with ldFlags, and returns the
// binary's path. gdbFixture's build chooses the path and the flags itself.
func linkAsm(t *testing.T, dir, name, src string, ldFlags ...string) string {
	t.Helper()
	for _, tool := range []string{"as", "ld", "gdb"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available on PATH", tool)
		}
	}
	path := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	bin := filepath.Join(dir, "prog")
	out, err := exec.Command("as", "-g", "-o", bin+".o", path).CombinedOutput()
	require.NoError(t, err, "%s", out)
	out, err = exec.Command("ld", append(ldFlags, "-o", bin, bin+".o")...).CombinedOutput()
	require.NoError(t, err, "%s", out)
	return bin
}

// stepToLine steps until the program is on line.
func stepToLine(t *testing.T, eng *GDBEngine, ch <-chan Event, line int) Snapshot {
	t.Helper()
	for range 50 {
		if snap := stepWait(t, ch, eng.StepInstruction); snap.Line == line {
			return snap
		}
	}
	require.FailNow(t, fmt.Sprintf("line %d not reached", line))
	return Snapshot{}
}

// consoleUntilStop returns the console text before the next stop, and the stop.
func consoleUntilStop(t *testing.T, ch <-chan Event) (string, Snapshot) {
	t.Helper()
	var text strings.Builder
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "session ended")
			switch ev.Kind {
			case EventOutput:
				text.WriteString(ev.Text)
			case EventStopped:
				return text.String(), ev.Snapshot
			}
		case <-deadline:
			require.FailNow(t, "no stop; console: "+text.String())
		}
	}
}

// One instruction per line, so that the disassembly of the whole function with
// its source lines is several MiB.
func TestGDBLargeFunction(t *testing.T) {
	t.Parallel()
	const nops = 8000
	eng, ch, entry := startAsm(t, strings.Repeat("nop\n", nops)+"mov rax, 0x1122334455667788\ncall f\njmp 1f\nf: ret\n1: nop")
	require.Equal(t, "nop", entry.CurrentInsn)
	require.Equal(t, entry.RIP+1, stepWait(t, ch, eng.StepInstruction).RIP)

	mov := entry.RIP + nops
	require.ErrorIs(t, eng.SetAddressBreakpoints([]uint64{mov + 3}), ErrMidInstruction)
	require.NoError(t, eng.SetAddressBreakpoints([]uint64{mov}))
	snap := stepWait(t, ch, eng.Continue)
	require.Equal(t, mov, snap.RIP)
	require.GreaterOrEqual(t, len(snap.Disasm), maxDisasmBefore+1)
	assert.Equal(t, mov-maxDisasmBefore, snap.Disasm[0].Address)
	assert.Equal(t, entry.File, snap.Disasm[0].File)

	snap = stepWait(t, ch, eng.ContinueUntilCall)
	assert.True(t, strings.HasPrefix(snap.CurrentInsn, "call"), snap.CurrentInsn)
}

func TestGDBContinueUntilCallPastTheCap(t *testing.T) {
	t.Parallel()
	eng, ch, entry := startAsm(t, strings.Repeat("call f\n", 40)+"jmp 1f\nf: ret\n1: nop")
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 4 + 34}}))
	require.Equal(t, 38, stepWait(t, ch, eng.Continue).Line)
	assert.Equal(t, 39, stepWait(t, ch, eng.ContinueUntilCall).Line)
}

func TestGDBPrefixedCall(t *testing.T) {
	t.Parallel()
	eng, ch, entry := startAsm(t, "nop\n.byte 0x67\ncall f\nnop\njmp 1f\nf: xor eax, eax\nret\n1: nop")
	snap := stepWait(t, ch, eng.ContinueUntilCall)
	require.Equal(t, entry.RIP+1, snap.RIP)
	require.Contains(t, snap.CurrentInsn, "call")
	snap = stepWait(t, ch, eng.NextInstruction)
	require.Equal(t, 8, snap.Line)
	assert.Empty(t, snap.PreviousInsn, "the flags changed inside the call")
}

func TestGDBRunToCursorCutShort(t *testing.T) {
	runs := map[string]func(*GDBEngine, Snapshot) error{
		"line": func(eng *GDBEngine, entry Snapshot) error {
			return eng.RunToLocation(Breakpoint{File: entry.File, Line: 9})
		},
		"address": func(eng *GDBEngine, entry Snapshot) error { return eng.RunToAddress(entry.RIP + 4) },
	}
	for name, run := range runs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eng, ch, entry := startAsm(t, strings.Repeat("nop\n", 6))
			require.NoError(t, run(eng, entry))
			text, snap := consoleUntilStop(t, ch)
			require.Equal(t, 9, snap.Line)
			require.NotContains(t, text, "No breakpoint number")
			require.NoError(t, eng.EvalConsole("starti"))
			_, entry = consoleUntilStop(t, ch)
			require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 6}}))
			require.NoError(t, run(eng, entry))
			_, snap = consoleUntilStop(t, ch)
			require.Equal(t, 6, snap.Line)
			require.NoError(t, eng.Continue())
			assert.Zero(t, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
		})
	}
}

func TestGDBStepOutOfRecursion(t *testing.T) {
	t.Parallel()
	eng, ch, _ := startAsm(t, "mov ebx, 4\ncall rec\njmp 2f\nrec: nop\nnop\nsub rsp, 24\ndec ebx\njz 1f\ncall rec\n1: add rsp, 24\nret\n2: nop")
	stepToLine(t, eng, ch, 13)
	snap := stepToLine(t, eng, ch, 13) // the second level, which returns to line 14 as the third does
	require.Equal(t, StepOutShadow, snap.StepOut.Method)
	out := stepWait(t, ch, eng.StepOut)
	assert.Equal(t, 14, out.Line)
	assert.Equal(t, snap.RSP+24+8, out.RSP)
}

func TestGDBStepOutPastAPushedCodeAddress(t *testing.T) {
	t.Parallel()
	eng, ch, _ := startAsm(t, "call helper\nnop\njmp 1f\nhelper: lea rax, [rip+other+1]\npush rax\nnop\npop rax\nret\nother: nop\nnop\nnop\nret\n1: nop")
	stepToLine(t, eng, ch, 10)
	assert.Equal(t, 6, stepWait(t, ch, eng.StepOut).Line)
}

// Step Out does not see the calls the function makes on the way, so a stop in
// one of them must go back to the function and not to its caller.
func TestGDBStepOutStoppedInANestedCall(t *testing.T) {
	t.Parallel()
	eng, ch, entry := startAsm(t, "call f\nnop\njmp 1f\nf: nop\ncall g\nnop\nret\ng: nop\nret\n1: nop")
	stepToLine(t, eng, ch, 8)
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 12}}))
	require.Equal(t, 12, stepWait(t, ch, eng.StepOut).Line)
	assert.Equal(t, 10, stepWait(t, ch, eng.StepOut).Line)
}

// GDB records the repeat for longer than commandTimeout.
func TestGDBRecordedNextOverALongRepeat(t *testing.T) {
	t.Parallel()
	eng, ch, _ := startAsm(t, "lea rdi, buf[rip]\nmov ecx, 400000\nrep stosb\nnop\nnop\n.bss\nbuf: .skip 400000\n.text")
	startRecording(t, eng, ch)
	stepToLine(t, eng, ch, 7)
	require.NoError(t, eng.NextInstruction())
	assert.Equal(t, 8, waitEvent(t, ch, EventStopped, 60*time.Second).Snapshot.Line)
}

func TestGDBInterruptRecordedRepeat(t *testing.T) {
	t.Parallel()
	eng, ch, _ := startAsm(t, "lea rdi, buf[rip]\nmov ecx, 67108864\nrep stosb\nnop\n.bss\nbuf: .skip 67108864\n.text")
	startRecording(t, eng, ch)
	stepToLine(t, eng, ch, 7)
	stepped := make(chan error, 1)
	go func() { stepped <- eng.NextInstruction() }()
	waitEvent(t, ch, EventRunning, 5*time.Second)
	time.Sleep(200 * time.Millisecond)
	require.NoError(t, eng.Interrupt())
	assert.Equal(t, 7, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.Line)
	require.NoError(t, <-stepped)
}

// threadProgram starts a thread that runs worker and exits, waits until it is
// gone and ends with last. The matrix containers have no libc to link with.
func threadProgram(worker, last string) string {
	return `.intel_syntax noprefix
.data
tid: .long 1
.bss
.balign 16
.skip 4096
top:
.text
.global _start
_start:
mov edi, 0x250f00
lea rsi, top[rip]
xor edx, edx
lea r10, tid[rip]
xor r8d, r8d
mov eax, 56
syscall
test eax, eax
jz worker
1: pause
cmp dword ptr tid[rip], 0
jne 1b
` + last + `
worker:
` + worker + `
`
}

func TestGDBFailedLogpointInAThread(t *testing.T) {
	t.Parallel()
	src := threadProgram("nop\nxor edi, edi\nmov eax, 60\nsyscall", "mov edi, 7\nmov eax, 231\nsyscall")
	line := slices.Index(strings.Split(src, "\n"), "worker:") + 2
	eng, br := gdbFixture(t, src)
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: line, LogMessage: "{*(long*)0}"}}))
	snap := stepWait(t, ch, eng.Continue)
	assert.Equal(t, "logpoint-error", snap.StopReason)
	assert.Equal(t, line, snap.Line)
	assert.Equal(t, "nop", snap.CurrentInsn)
	require.NoError(t, eng.SetBreakpoints(nil))
	require.Equal(t, line+1, stepWait(t, ch, eng.StepInstruction).Line)
	require.NoError(t, eng.Continue())
	assert.Equal(t, 7, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
}

func TestGDBContinueUntilExitOfTheLastThread(t *testing.T) {
	// Only the thread that has to be stopped ends with status 7.
	exit := func(status, number int) string {
		return fmt.Sprintf("mov edi, %d\nmov eax, %d\nsyscall", status, number)
	}
	exit32 := func(status int) string { return fmt.Sprintf("mov ebx, %d\nmov eax, 1\nint 0x80", status) }
	mainFirst := threadProgram("mov ecx, 100000000\n2: dec ecx\njnz 2b\n"+exit(7, 60), "")
	for name, tc := range map[string]struct{ src, status string }{
		"exit_group":      {threadProgram(exit(0, 60), exit(7, 231)), "RDI"},
		"exit":            {threadProgram(exit(0, 60), exit(7, 60)), "RDI"},
		"int 0x80":        {threadProgram(exit32(0), exit32(7)), "RBX"},
		"main ends first": {strings.Replace(mainFirst, "1: pause\n", exit(0, 60)+"\n1: pause\n", 1), "RDI"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, tc.src)
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			require.NoError(t, eng.ContinueUntilExit())
			snap := waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
			require.NotNil(t, snap.Syscall)
			assert.Equal(t, uint64(7), regOf(t, snap, tc.status))
			require.NoError(t, eng.Continue())
			waitEvent(t, ch, EventExited, 5*time.Second)
		})
	}
}

func TestGDBInterruptAfterConsoleRun(t *testing.T) {
	for _, cmd := range []string{"run", "r", "start"} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			src := ".text\n.globl _start\n_start: jmp _start\n.globl main\nmain: jmp main\n"
			eng, br := gdbFixture(t, src)
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
			require.NoError(t, eng.EvalConsole(cmd))
			waitEvent(t, ch, EventRunning, 5*time.Second)
			time.Sleep(300 * time.Millisecond) // until GDB has started the program
			require.NoError(t, eng.Interrupt())
			assert.Equal(t, "SIGINT", waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.Signal)
		})
	}
}

func TestGDBReadMemoryBeforeAMapping(t *testing.T) {
	t.Parallel()
	eng, _, entry := startAsm(t, "nop")
	start := entry.RIP &^ 0xfff
	for start > 0 {
		if _, err := eng.ReadMemory(start-0x1000, 1); err != nil {
			break
		}
		start -= 0x1000
	}
	_, err := eng.ReadMemory(start-16, 32)
	require.Error(t, err)
	reg, err := eng.ReadMemoryRange(start-16, 32)
	require.NoError(t, err)
	assert.False(t, reg.Valid[15])
	assert.True(t, reg.Valid[16])
}

func TestGDBNonASCIISourcePath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "Éxo-日本")
	bin := linkAsm(t, dir, "Àé.s", recordExitProgram("nop\nnop"))
	eng := NewGDBEngine()
	t.Cleanup(eng.Stop)
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: bin, Syntax: "intel"})
	assert.Equal(t, filepath.Join(dir, "Àé.s"), entry.File)
	require.NotEmpty(t, entry.Disasm)
	assert.Equal(t, entry.File, entry.Disasm[0].File)
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 6}}))
	assert.Equal(t, 6, stepWait(t, ch, eng.Continue).Line)
}

func TestGDBLogpointText(t *testing.T) {
	t.Parallel()
	eng, ch, entry := startAsm(t, "nop\nnop\n.data\nm: .asciz \"\\033[1mhé\"\n.text")
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{
		{File: entry.File, Line: 5, LogMessage: `a\b "q" 100% done`},
		{File: entry.File, Line: 6, LogMessage: "msg={&m:s}"},
		{File: entry.File, Line: 10},
	}))
	require.NoError(t, eng.Continue())
	text, _ := consoleUntilStop(t, ch)
	assert.Contains(t, text, "msg=\x1b[1mhé\n")
	require.NoError(t, eng.EvalConsole("run"))
	text, _ = consoleUntilStop(t, ch)
	assert.Contains(t, text, `a\b "q" 100% done`+"\n")
}

func TestGDBCheckExprCallsNoFunction(t *testing.T) {
	t.Parallel()
	eng, _, _ := startAsm(t, "nop\nnop\njmp 1f\nf: mov dword ptr [rip+hits], 99\nmov eax, 1\nret\n1: nop\n.data\nhits: .long 0\n.text")
	hits := func() uint64 {
		v, err := eng.EvalAddress("*(int*)&hits")
		require.NoError(t, err)
		return v
	}
	const call = "((long(*)())&f)() == 1"
	require.ErrorIs(t, eng.CheckExpr(call), ErrMayCall)
	require.Zero(t, hits(), "the check called f")

	for _, ok := range []string{"$rip != 0", "hits", "$rax - -1"} {
		assert.NoError(t, eng.CheckExpr(ok), ok)
	}
	// Refused at most by a GDB that cannot be told not to call functions.
	if err := eng.CheckExpr("*(int*)&hits == 0"); err != nil {
		assert.ErrorIs(t, err, ErrMayCall)
	}
	for _, bad := range []string{"$rax == nosuch", "", "a\nb"} {
		err := eng.CheckExpr(bad)
		require.Error(t, err, bad)
		assert.NotErrorIs(t, err, ErrMayCall, bad)
	}

	v, err := eng.EvalAddress(call) // the setting is back, for the GDB console too
	if xstateUnwritable(t, eng, err) {
		return
	}
	require.NoError(t, err)
	assert.Equal(t, uint64(1), v)
	assert.Equal(t, uint64(99), hits())
}

func TestGDBAbsoluteSymbolsInPIE(t *testing.T) {
	t.Parallel()
	bin := linkAsm(t, t.TempDir(), "a.s", ".set LEN, 13\n.set PAGE, 0x1004\n"+
		recordExitProgram("lea rax, _start[rip+5]\npush rax\nnop"), "-pie", "--no-dynamic-linker")
	eng := NewGDBEngine()
	t.Cleanup(eng.Stop)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: bin, Syntax: "intel"})
	v, err := eng.EvalAddress("LEN")
	require.NoError(t, err)
	assert.Equal(t, uint64(13), v)
	stepWait(t, ch, eng.StepInstruction)
	snap := stepWait(t, ch, eng.StepInstruction)
	require.NotEmpty(t, snap.Stack)
	assert.Equal(t, "_start+0x5", snap.Stack[0].Symbol)
}

func TestGDBConsoleDelete(t *testing.T) {
	t.Parallel()
	eng, ch, entry := startAsm(t, "nop\nnop\nnop\n.data\nv: .quad 0, 0, 0, 0\n.text")
	bps := []Breakpoint{{File: entry.File, Line: 6}}
	for i := range MaxHardwareWatchpoints {
		_, err := eng.AddWatchpoint(WatchpointSpec{Expr: fmt.Sprintf("0x%x", entry.RSP+uint64(8*i)), Width: 8, Kind: WatchWrite})
		require.NoError(t, err)
	}
	require.NoError(t, eng.SetBreakpoints(bps))
	require.NoError(t, eng.SetAddressBreakpoints([]uint64{entry.RIP + 2}))
	require.NoError(t, eng.SetSyscallCatch(true))

	snap := stepWait(t, ch, func() error { return eng.EvalConsole("delete") })
	assert.Empty(t, snap.BreakpointAddrs)
	assert.Empty(t, eng.Watchpoints())
	_, err := eng.AddWatchpoint(WatchpointSpec{Expr: fmt.Sprintf("0x%x", entry.RSP), Width: 8, Kind: WatchWrite})
	require.NoError(t, err)

	require.NoError(t, eng.SetBreakpoints(bps))
	require.NoError(t, eng.SetAddressBreakpoints([]uint64{entry.RIP + 2}))
	require.NoError(t, eng.SetSyscallCatch(true))
	assert.Equal(t, 6, stepWait(t, ch, eng.Continue).Line)
	assert.Equal(t, 7, stepWait(t, ch, eng.Continue).Line)
	assert.NotNil(t, stepWait(t, ch, eng.Continue).Syscall)
}

func TestGDBStackFaultExplanation(t *testing.T) {
	t.Parallel()
	eng, ch, _ := startAsm(t, "movabs rbp, 0x1234567812345678\nmov rax, [rbp]")
	snap := stepWait(t, ch, eng.Continue)
	require.Equal(t, "SIGBUS", snap.Signal)
	require.NotNil(t, snap.Crash)
	assert.Contains(t, snap.Crash.Hint, "rbp")
	assert.NotContains(t, snap.Crash.Summary, "0x0")
}

func TestGDBConsoleDeleteIsReported(t *testing.T) {
	t.Parallel()
	eng, ch, entry := startAsm(t, "nop\nnop\nnop\nnop")
	kept := Breakpoint{File: entry.File, Line: 6}
	deleted := Breakpoint{File: entry.File, Line: 7, Condition: "1"}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{kept, deleted, {File: entry.File, Line: 8}}))
	require.NoError(t, eng.SetAddressBreakpoints([]uint64{entry.RIP + 1}))
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{kept, deleted})) // not a deletion by GDB
	_, err := eng.AddWatchpoint(WatchpointSpec{Expr: fmt.Sprintf("0x%x", entry.RSP), Width: 8, Kind: WatchWrite})
	require.NoError(t, err)
	require.NoError(t, eng.EvalConsole("clear 7"))
	ev := waitEvent(t, ch, EventBreakpointsDeleted, 5*time.Second)
	assert.Equal(t, []Breakpoint{deleted}, ev.Breakpoints)
	assert.Empty(t, ev.BreakpointAddrs)
	assert.False(t, ev.WatchpointsDeleted)

	require.NoError(t, eng.EvalConsole("delete"))
	watches := false
	var bps []Breakpoint
	var addrs []uint64
	for len(bps)+len(addrs) < 2 || !watches {
		ev = waitEvent(t, ch, EventBreakpointsDeleted, 5*time.Second)
		bps, addrs = append(bps, ev.Breakpoints...), append(addrs, ev.BreakpointAddrs...)
		watches = watches || ev.WatchpointsDeleted
	}
	assert.Equal(t, []Breakpoint{kept}, bps)
	assert.Equal(t, []uint64{entry.RIP + 1}, addrs)
}
