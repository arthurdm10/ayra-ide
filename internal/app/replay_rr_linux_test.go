//go:build linux && rr

package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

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

// TestRRRecordAndReplayEndToEnd types one line into the recorded run, then
// debugs the recording forwards and backwards without typing it again.
func TestRRRecordAndReplayEndToEnd(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, debug.NewGDBEngine())
	fail := func(what string) {
		snap := ctrl.Snapshot()
		require.FailNow(t, fmt.Sprintf("timed out waiting for %s: status %q, logs:\n%s", what, snap.StatusText, strings.Join(snap.Logs, "\n")))
	}
	wait := func(what string, cond func(StateSnapshot) bool) StateSnapshot {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if snap := ctrl.Snapshot(); cond(snap) {
				return snap
			}
		}
		fail(what)
		return StateSnapshot{}
	}

	require.NoError(t, ctrl.SetValue(workspace.SavedValue{}, workspace.SavedValue{Expr: "$r12", Type: ValueUnsigned}))
	require.NoError(t, ctrl.SetValue(workspace.SavedValue{}, workspace.SavedValue{Expr: "counter", Type: ValueArray, Count: 1, Size: 8}))
	ctrl.UpdateTabContent(activeTab(ctrl), rrProgram)
	ctrl.RecordAndReplay(rrProgram, activeTab(ctrl))
	wait("the recording", func(s StateSnapshot) bool { return s.ProgramRunning })
	require.NoError(t, ctrl.SendConsoleInput("abc\n"))
	wait("the replay", func(s StateSnapshot) bool {
		return s.DebugState == DebugStopped && s.RecordStatus.Mode == debug.RecordReplay && !s.Busy
	})

	ctrl.AddWatchpoint("counter", 8, debug.WatchWrite)
	wait("the watchpoint", func(s StateSnapshot) bool { return len(s.Watchpoints) == 1 })

	// stop issues one resume and returns the stop it ends in.
	stop := func(resume func(string), action string) StateSnapshot {
		t.Helper()
		seq := ctrl.Snapshot().StopSeq
		resume(action)
		return wait(action, func(s StateSnapshot) bool { return s.DebugState == DebugStopped && s.StopSeq > seq })
	}
	var snap StateSnapshot
	for range 3 {
		snap = stop(ctrl.StepDebug, "continue")
	}
	require.True(t, strings.HasPrefix(snap.StatusText, "End of recording"), "status after the third continue = %q", snap.StatusText)

	snap = stop(ctrl.ReverseStepDebug, "rcontinue")
	require.Equal(t, "watchpoint-trigger", snap.Debug.StopReason, "stop reason going backward")
	i := slices.IndexFunc(snap.Debug.Registers, func(r debug.RegisterEntry) bool { return strings.EqualFold(r.Name, "r12") })
	require.GreaterOrEqual(t, i, 0, "r12 is not the length of the line typed while recording: %+v", snap.Debug.Registers)
	require.Equal(t, uint64(4), snap.Debug.Registers[i].Value, "r12 is not the length of the line typed while recording: %+v", snap.Debug.Registers)

	values := wait("the watched values", func(s StateSnapshot) bool { return !s.ValuesPending }).Values
	assert.Equal(t, "4", values[0].Text, "%+v", values)
	assert.Regexp(t, `^\[\d+\]$`, values[1].Text, "%+v", values)

	for range 2 {
		snap = stop(ctrl.StepDebug, "continue")
	}
	require.True(t, strings.HasPrefix(snap.StatusText, "End of recording"), "state %v, status %q", snap.DebugState, snap.StatusText)
	require.Equal(t, DebugStopped, snap.DebugState, "state %v, status %q", snap.DebugState, snap.StatusText)

	// A restart has the input of the same recording.
	ctrl.RestartDebug("", activeTab(ctrl))
	wait("the restarted replay", func(s StateSnapshot) bool {
		return s.DebugState == DebugStopped && s.RecordStatus.Mode == debug.RecordReplay && s.Debug.StopReason == "entry" && !s.Busy
	})
	require.Len(t, logsWith(ctrl, "[rr] recorded exit code"), 1)
	snap = stop(ctrl.StepDebug, "continue")
	i = slices.IndexFunc(snap.Debug.Registers, func(r debug.RegisterEntry) bool { return strings.EqualFold(r.Name, "r12") })
	require.GreaterOrEqual(t, i, 0)
	require.Equal(t, uint64(4), snap.Debug.Registers[i].Value, "r12 is not the length of the recorded input")
}

// processArgs returns the argument list of every live process, by pid.
func processArgs(t *testing.T) map[int][]string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	require.NoError(t, err)
	out := map[int][]string{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		// A process that exited meanwhile, and a zombie, have no arguments.
		if b, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil && len(b) > 0 {
			out[pid] = strings.Split(string(bytes.TrimSuffix(b, []byte{0})), "\x00")
		}
	}
	return out
}

func TestRRStopDuringRecordingLeavesNoProcess(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Toolchain.RunTimeoutSec = 0 // only Stop may end the recording
	ctrl := newTestController(t, cfg, []toolchain.Backend{toolchain.GASBackend{}}, debug.NewGDBEngine())
	ctrl.RecordAndReplay(rrProgram, activeTab(ctrl)) // blocks in read: nothing is typed
	waitUntil(t, 30*time.Second, "the recording", func() bool { return ctrl.Snapshot().ProgramRunning })

	// rr's own arguments name the trace and the binary; the traced program is
	// the process that has the binary as argv[0].
	var trace, binary string
	waitUntil(t, 30*time.Second, "the traced program", func() bool {
		procs := processArgs(t)
		for _, args := range procs {
			// Only this test's controller has a child recording right now.
			if i := slices.Index(args, "record"); i >= 0 && len(args) > i+3 && filepath.Base(args[i+2]) == "rr-trace" {
				trace, binary = args[i+2], args[i+3]
			}
		}
		for _, args := range procs {
			if binary != "" && args[0] == binary {
				return true
			}
		}
		return false
	})

	ctrl.StopDebug()
	var left []string
	defer func() {
		if t.Failed() {
			t.Logf("left over: %q", left)
		}
	}()
	waitUntil(t, 10*time.Second, "idle with no process and no trace", func() bool {
		left = nil
		for _, args := range processArgs(t) {
			if line := strings.Join(args, " "); strings.Contains(line, trace) || strings.Contains(line, binary) {
				left = append(left, line)
			}
		}
		snap := ctrl.Snapshot()
		_, err := os.Stat(trace)
		return len(left) == 0 && os.IsNotExist(err) && snap.DebugState == DebugIdle && !snap.Busy && !snap.ProgramRunning
	})
}

// rrLibcProgram runs from main: a LOG, a watched write, a false ASSERT and a
// loop long enough to toggle a breakpoint while the replay runs through it.
const rrLibcProgram = `.intel_syntax noprefix
.section .data
.global counter
counter: .quad 0
.section .text
.global main
main:
    push rbp
    mov rbp, rsp
    mov rax, 5
    # LOG rax is {$rax}
    nop
    # WATCH counter
    add qword ptr [rip+counter], 1
    nop
    # ASSERT $rax == 99
    nop                             # asserted
    mov ecx, 2000000000
spin:
    dec ecx
    jnz spin
    nop                             # afterspin
    mov eax, 0
    pop rbp
    ret
`

// installSpy records the breakpoint lines GDB last accepted.
type installSpy struct {
	*debug.GDBEngine
	mu        sync.Mutex
	installed []int
}

func (s *installSpy) SetBreakpoints(bps []debug.Breakpoint) error {
	err := s.GDBEngine.SetBreakpoints(bps)
	if err == nil {
		s.mu.Lock()
		s.installed = bpLines(bps)
		s.mu.Unlock()
	}
	return err
}

func (s *installSpy) has(line int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.installed, line)
}

// A link_libc replay is still running to main when it is launched, so
// everything sent then, or while it runs, is refused and must be applied later.
func TestRRReplayLibcAnnotationsAndToggleWhileRunning(t *testing.T) {
	line := func(marker string) int {
		for i, l := range strings.Split(rrLibcProgram, "\n") {
			if strings.HasSuffix(l, "# "+marker) {
				return i + 1
			}
		}
		require.FailNow(t, fmt.Sprintf("no line marked %q", marker))
		return 0
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(rrLibcProgram), 0o644))
	require.NoError(t, workspace.SaveProjectConfig(dir, workspace.ProjectConfig{Assembler: "gas", EntryFile: "main.s", LinkLibc: true}))
	spy := &installSpy{GDBEngine: debug.NewGDBEngine()}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, spy)
	wait := func(what string, cond func(StateSnapshot) bool) StateSnapshot {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if snap := ctrl.Snapshot(); cond(snap) {
				return snap
			}
		}
		snap := ctrl.Snapshot()
		require.FailNow(t, fmt.Sprintf("timed out waiting for %s: status %q, logs:\n%s", what, snap.StatusText, strings.Join(snap.Logs, "\n")))
		return snap
	}
	stopAfter := func(seq uint64, what string) StateSnapshot {
		t.Helper()
		return wait(what, func(s StateSnapshot) bool { return s.DebugState == DebugStopped && s.StopSeq > seq })
	}
	logCount := func(want string) (n int) {
		for _, l := range ctrl.Snapshot().Logs {
			if strings.Contains(l, want) {
				n++
			}
		}
		return n
	}

	ctrl.OpenFolder(dir)
	wait("the folder", func(s StateSnapshot) bool { return s.ActiveTabID == "main.s" })
	ctrl.RecordAndReplay(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	snap := wait("the replay at main", func(s StateSnapshot) bool { return s.DebugState == DebugStopped && !s.Busy })
	wait("the watchpoint", func(s StateSnapshot) bool { return len(s.Watchpoints) == 1 })

	ctrl.StepDebug("continue")
	snap = stopAfter(snap.StopSeq, "the watched write")
	require.Equal(t, "watchpoint-trigger", snap.Debug.StopReason, "stop reason = %q, status %q", snap.Debug.StopReason, snap.StatusText)
	ctrl.StepDebug("continue")
	snap = stopAfter(snap.StopSeq, "the assertion")
	require.True(t, strings.HasPrefix(snap.StatusText, "Assertion failed"), "status = %q", snap.StatusText)
	wait("the log line", func(StateSnapshot) bool { return logCount("rax is 0x5") == 1 })

	ctrl.StepDebug("continue")
	wait("running", func(s StateSnapshot) bool { return s.StatusText == "Running…" }) // GDB reported it
	ctrl.ToggleBreakpoint("main.s", line("afterspin")-1)
	snap = stopAfter(snap.StopSeq, "the end of the recording")
	require.True(t, strings.HasPrefix(snap.StatusText, "End of recording"), "status = %q", snap.StatusText)
	wait("the toggled breakpoint", func(StateSnapshot) bool { return spy.has(line("afterspin")) })
	ctrl.ReverseStepDebug("rcontinue")
	snap = stopAfter(snap.StopSeq, "reverse continue")
	require.Equal(t, line("afterspin"), snap.Debug.Line, "reverse continue stopped on line %d (%s)", snap.Debug.Line, snap.StatusText)
	assert.Zero(t, logCount("is running"), "raw refusals logged:\n%s", strings.Join(ctrl.Snapshot().Logs, "\n"))
	n := logCount("rax is 0x5")
	assert.Equal(t, 1, n, "LOG printed %d times", n)
}

func TestRRTraceInReplay(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.globl _start
_start:
    mov rcx, 3
again:
    dec rcx
    jnz again
    mov eax, 60
    xor edi, edi
    syscall
`
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, debug.NewGDBEngine())
	wait := func(what string, cond func(StateSnapshot) bool) StateSnapshot {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if snap := ctrl.Snapshot(); cond(snap) {
				return snap
			}
		}
		snap := ctrl.Snapshot()
		require.FailNow(t, fmt.Sprintf("timed out waiting for %s: status %q, trace %+v, logs:\n%s", what, snap.StatusText, snap.Trace, strings.Join(snap.Logs, "\n")))
		return snap
	}
	ctrl.RecordAndReplay(src, activeTab(ctrl))
	wait("the replay", func(s StateSnapshot) bool {
		return s.DebugState == DebugStopped && s.RecordStatus.Mode == debug.RecordReplay && !s.Busy
	})
	require.NoError(t, ctrl.TraceLine(src, activeTab(ctrl), TraceSpec{DocID: ctrl.Snapshot().ActiveTabID, Line: 7, Columns: "rcx"}))
	for _, step := range []struct {
		resume func(string)
		action string
		want   []uint64
	}{
		{ctrl.StepDebug, "continue", []uint64{3, 2, 1}},
		{ctrl.ReverseStepDebug, "rcontinue", []uint64{3, 2, 1}},
		{ctrl.StepDebug, "continue", []uint64{3, 2, 1, 3, 2, 1}},
	} {
		seq := ctrl.Snapshot().StopSeq
		step.resume(step.action)
		snap := wait(step.action, func(s StateSnapshot) bool { return s.DebugState == DebugStopped && s.StopSeq > seq })
		var got []uint64
		for _, r := range snap.Trace.Rows {
			got = append(got, r.Values...)
		}
		require.True(t, slices.Equal(got, step.want), "rcx after %s = %v, want %v; status %q", step.action, got, step.want, snap.StatusText)
	}
}

// A replay of a libc build is still running to main when the annotations are
// first sent: the ASSERT there is checked once they are accepted.
func TestRRReplayAssertAtMain(t *testing.T) {
	c := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, debug.NewGDBEngine())
	openLibc(t, c)
	c.RecordAndReplay(c.Snapshot().ActiveContent, activeTab(c))
	waitUntil(t, 60*time.Second, "the replay at main", func() bool {
		s := c.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	// The log follows the stop.
	waitUntil(t, 5*time.Second, "the report", func() bool { return len(logsWith(c, "[assert] ")) > 0 })
	assert.Equal(t, []string{"[assert] FAILED line 3: $rsp == 0"}, logsWith(c, "[assert] "), "logs %v", c.Snapshot().Logs)
}

// The replay's first stop is the attach, or main in a libc build: a LOG there
// is printed once either way.
func TestRRReplayLogAtTheFirstStopPrintsOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		libc bool
		src  string
	}{
		"ld":   {false, ".global _start\n_start:\n    nop   # LOG first\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n"},
		"libc": {true, ".global main\nmain:\n    nop   # LOG first\n    xor %eax, %eax\n    ret\n"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, debug.NewGDBEngine())
			openProject(t, c, "main.s", tc.src, workspace.ProjectConfig{Assembler: "gas", EntryFile: "main.s", LinkLibc: tc.libc})
			c.RecordAndReplay(tc.src, activeTab(c))
			waitUntil(t, 60*time.Second, "the first stop", func() bool {
				s := c.Snapshot()
				return !s.Busy && s.DebugState == DebugStopped
			})
			c.StepDebug("si")
			waitUntil(t, 20*time.Second, "the next instruction", func() bool {
				s := c.Snapshot()
				return s.DebugState == DebugStopped && s.Debug.Line > 3
			})

			assert.Equal(t, []string{"[gdb] first"}, logsWith(c, "[gdb] first"), "logs %v", c.Snapshot().Logs)
		})
	}
}
