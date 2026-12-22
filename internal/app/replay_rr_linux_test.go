//go:build linux && rr

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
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
		t.Fatalf("timed out waiting for %s: status %q, logs:\n%s", what, snap.StatusText, strings.Join(snap.Logs, "\n"))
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

	ctrl.RecordAndReplay(rrProgram)
	wait("the recording", func(s StateSnapshot) bool { return s.ProgramRunning })
	if err := ctrl.SendConsoleInput("abc\n"); err != nil {
		t.Fatal(err)
	}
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
	if !strings.HasPrefix(snap.StatusText, "End of recording") {
		t.Fatalf("status after the third continue = %q", snap.StatusText)
	}

	snap = stop(ctrl.ReverseStepDebug, "rcontinue")
	if snap.Debug.StopReason != "watchpoint-trigger" {
		t.Fatalf("stop reason going backward = %q", snap.Debug.StopReason)
	}
	i := slices.IndexFunc(snap.Debug.Registers, func(r debug.RegisterEntry) bool { return strings.EqualFold(r.Name, "r12") })
	if i < 0 || snap.Debug.Registers[i].Value != 4 {
		t.Fatalf("r12 is not the length of the line typed while recording: %+v", snap.Debug.Registers)
	}

	for range 2 {
		snap = stop(ctrl.StepDebug, "continue")
	}
	if !strings.HasPrefix(snap.StatusText, "End of recording") || snap.DebugState != DebugStopped {
		t.Fatalf("state %v, status %q", snap.DebugState, snap.StatusText)
	}
}

// processArgs returns the argument list of every live process, by pid.
func processArgs(t *testing.T) map[int][]string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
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
	ctrl.RecordAndReplay(rrProgram) // blocks in read: nothing is typed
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
