package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

// The fake rr scripts all take `record -o DIR BIN ARGS…`.
const (
	fakeRRHead   = `[ "$1" = record ] || exit 64; mkdir -p "$3" && : > "$3/version"; printf %s "$3" > "$FAKE_RR_TRACE"; `
	fakeRRRun    = fakeRRHead + `bin=$4; shift 4; exec "$bin" "$@"`
	fakeRRBlocks = fakeRRHead + `exec sleep 30`
)

// installFakeRR puts a shell script named rr first on PATH and returns the
// file the standard scripts write their trace directory into.
func installFakeRR(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rr"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	traceFile := filepath.Join(dir, "trace-path")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_RR_TRACE", traceFile)
	return traceFile
}

func newReplayController(t *testing.T, dbg *fakeDebugEngine) *Controller {
	t.Helper()
	return newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, dbg)
}

func waitLog(t *testing.T, ctrl *Controller, sub string) {
	t.Helper()
	waitUntil(t, 15*time.Second, "log "+sub, func() bool { return hasLogContaining(ctrl.Snapshot().Logs, sub) })
}

func waitIdle(t *testing.T, ctrl *Controller) {
	t.Helper()
	waitUntil(t, 5*time.Second, "controller idle", func() bool {
		ctrl.mu.Lock()
		defer ctrl.mu.Unlock()
		return !ctrl.busy && ctrl.debugState == DebugIdle && ctrl.console == nil && ctrl.runCancel == nil
	})
}

// waitRecording waits until the fake rr has created its trace and returns the
// trace directory; ProgramRunning alone turns true before rr is executed.
func waitRecording(t *testing.T, ctrl *Controller, traceFile string) string {
	t.Helper()
	var trace []byte
	waitUntil(t, 15*time.Second, "recording", func() bool {
		trace, _ = os.ReadFile(traceFile)
		return len(trace) > 0 && ctrl.Snapshot().ProgramRunning
	})
	return string(trace)
}

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("trace directory %s still exists (err %v)", path, err)
	}
}

func TestRecordAndReplayLaunchesReplay(t *testing.T) {
	installFakeRR(t, fakeRRRun)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitLog(t, ctrl, "[rr] recorded exit code = 15; replaying")
	waitUntil(t, 5*time.Second, "debugger start", func() bool { return dbg.startCalls.Load() == 1 })

	spec := dbg.getLastSpec()
	if filepath.Base(spec.ReplayTrace) != "rr-trace" || spec.TTY == "" {
		t.Fatalf("spec ReplayTrace = %q, TTY = %q", spec.ReplayTrace, spec.TTY)
	}
	if _, err := os.Stat(filepath.Join(spec.ReplayTrace, "version")); err != nil {
		t.Fatalf("trace version file: %v", err)
	}
}

func TestRecordAndReplayStartTimeoutExcludesRecording(t *testing.T) {
	installFakeRR(t, fakeRRHead+`sleep 2; exec "$4"`)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitUntil(t, 15*time.Second, "debugger start", func() bool {
		dbg.mu.Lock()
		defer dbg.mu.Unlock()
		return !dbg.startDeadline.IsZero()
	})
	dbg.mu.Lock()
	defer dbg.mu.Unlock()
	if left := time.Until(dbg.startDeadline); left < defaultDebugStartDelay-time.Second {
		t.Fatalf("start deadline is %v away, want at least %v", left, defaultDebugStartDelay-time.Second)
	}
}

func TestRecordAndReplayLogsSignalExit(t *testing.T) {
	installFakeRR(t, fakeRRHead+`kill -SEGV $$`)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitLog(t, ctrl, "[rr] recorded a run ended by a signal; replaying")
	waitUntil(t, 5*time.Second, "debugger start", func() bool { return dbg.startCalls.Load() == 1 })
}

func TestRecordAndReplayWithoutRR(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitLog(t, ctrl, "https://rr-project.org")
	waitIdle(t, ctrl)

	snap := ctrl.Snapshot()
	if dbg.startCalls.Load() != 0 || snap.StatusText != "rr not installed" {
		t.Fatalf("start calls = %d, status = %q", dbg.startCalls.Load(), snap.StatusText)
	}
	if hasLogContaining(snap.Logs, "[build]") || hasLogContaining(snap.Logs, "Built ") {
		t.Fatalf("built without rr: %q", snap.Logs)
	}
}

func TestRecordAndReplayRecordingFails(t *testing.T) {
	for name, script := range map[string]string{
		"no trace":   `echo "rr: cannot record"; exit 1`,
		"incomplete": `mkdir -p "$3" && : > "$3/incomplete"; printf %s "$3" > "$FAKE_RR_TRACE"; exit 1`,
	} {
		t.Run(name, func(t *testing.T) {
			traceFile := installFakeRR(t, script)
			dbg := &fakeDebugEngine{available: true}
			ctrl := newReplayController(t, dbg)

			ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
			waitLog(t, ctrl, "[rr] rr did not produce a recording")
			waitIdle(t, ctrl)

			snap := ctrl.Snapshot()
			if dbg.startCalls.Load() != 0 || snap.StatusText != "Recording failed" {
				t.Fatalf("start calls = %d, status = %q", dbg.startCalls.Load(), snap.StatusText)
			}
			if trace, err := os.ReadFile(traceFile); err == nil {
				assertGone(t, string(trace))
			} else if !hasLogContaining(snap.Logs, "rr: cannot record") {
				t.Fatalf("rr's message is missing: %q", snap.Logs)
			}
		})
	}
}

// Every way of abandoning a recording must end rr, leave no trace and start no
// session. The workspace switch stands for the other callers of
// stopDebugLocked, and Restart is dropped because the start still holds busy.
func TestRecordAndReplayStopDuringRecording(t *testing.T) {
	for name, stop := range map[string]func(*testing.T, *Controller){
		"stop":    func(_ *testing.T, c *Controller) { c.StopDebug() },
		"restart": func(_ *testing.T, c *Controller) { c.RestartDebug(toolchain.DefaultSource(toolchain.KindGAS)) },
		"close":   func(_ *testing.T, c *Controller) { c.Close() },
		"workspace": func(t *testing.T, c *Controller) {
			c.OpenFolder(t.TempDir())
		},
	} {
		t.Run(name, func(t *testing.T) {
			traceFile := installFakeRR(t, fakeRRBlocks)
			dbg := &fakeDebugEngine{available: true}
			ctrl := newReplayController(t, dbg)

			ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
			trace := waitRecording(t, ctrl, traceFile)
			stop(t, ctrl)

			waitIdle(t, ctrl)
			assertGone(t, trace)
			if n := dbg.startCalls.Load(); n != 0 {
				t.Fatalf("start calls = %d, want 0", n)
			}
			if name != "close" {
				waitLog(t, ctrl, "[rr] recording stopped")
			}
		})
	}
}

func TestRecordAndReplayStopDuringBuild(t *testing.T) {
	traceFile := installFakeRR(t, fakeRRBlocks)
	building, release := make(chan struct{}), make(chan struct{})
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	backend.buildFn = func(ctx context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
		close(building)
		<-release
		return toolchain.GASBackend{}.Build(ctx, req)
	}
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{backend}, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	<-building
	ctrl.InterruptDebug() // nothing runs yet
	ctrl.StopDebug()
	close(release)
	waitIdle(t, ctrl)
	if _, err := os.Stat(traceFile); err == nil || dbg.startCalls.Load() != 0 {
		t.Fatalf("recorded or started after Stop (start calls %d)", dbg.startCalls.Load())
	}
}

func TestRecordAndReplayStopWhileReplayStarts(t *testing.T) {
	traceFile := installFakeRR(t, fakeRRRun)
	dbg := &fakeDebugEngine{available: true, startGate: make(chan struct{})}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitUntil(t, 15*time.Second, "debugger start", func() bool { return dbg.startCalls.Load() == 1 })
	ctrl.InterruptDebug() // the recording is over; nothing to interrupt
	ctrl.StopDebug()
	close(dbg.startGate)
	waitIdle(t, ctrl)

	// Stop once from StopDebug and again for the session it could not see.
	if n := dbg.stopCalls.Load(); n < 2 {
		t.Fatalf("stop calls = %d, want the late session stopped", n)
	}
	trace, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	assertGone(t, string(trace))
}

func TestRecordAndReplayInterruptReplaysWhatRan(t *testing.T) {
	traceFile := installFakeRR(t, fakeRRBlocks)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	trace := waitRecording(t, ctrl, traceFile)
	ctrl.InterruptDebug()

	waitUntil(t, 5*time.Second, "debugger start", func() bool { return dbg.startCalls.Load() == 1 })
	if got := dbg.getLastSpec().ReplayTrace; got != trace {
		t.Fatalf("ReplayTrace = %q, want %q", got, trace)
	}
}

func TestRestartKeepsReplayMode(t *testing.T) {
	installFakeRR(t, fakeRRRun)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitUntil(t, 15*time.Second, "replay launched", func() bool {
		return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy
	})
	ctrl.RestartDebug("")
	waitUntil(t, 15*time.Second, "second start", func() bool { return dbg.startCalls.Load() == 2 })
	if dbg.getLastSpec().ReplayTrace == "" {
		t.Fatal("restart of a replay did not replay")
	}

	// A plain session restarts as a plain one.
	waitUntil(t, 15*time.Second, "replay launched", func() bool { return !ctrl.Snapshot().Busy })
	ctrl.StopDebug()
	ctrl.StartDebug(toolchain.DefaultSource(toolchain.KindGAS))
	waitUntil(t, 15*time.Second, "plain start", func() bool { return dbg.startCalls.Load() == 3 && !ctrl.Snapshot().Busy })
	ctrl.RestartDebug("")
	waitUntil(t, 15*time.Second, "plain restart", func() bool { return dbg.startCalls.Load() == 4 })
	if got := dbg.getLastSpec().ReplayTrace; got != "" {
		t.Fatalf("plain restart replayed %q", got)
	}
}

// A session that ended by itself leaves no build to restart, only its mode.
func TestRestartAfterTheSessionEndedKeepsItsMode(t *testing.T) {
	installFakeRR(t, fakeRRRun)
	dbg := &fakeDebugEngine{available: true}
	ctrl := newReplayController(t, dbg)
	src := toolchain.DefaultSource(toolchain.KindGAS)
	starts := func(n int32) {
		t.Helper()
		waitUntil(t, 15*time.Second, "start", func() bool { return dbg.startCalls.Load() == n && !ctrl.Snapshot().Busy })
	}
	exit := func() {
		t.Helper()
		dbg.send(debug.Event{Kind: debug.EventExited})
		waitUntil(t, 5*time.Second, "exit", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })
	}
	restart := func(n int32, replay bool) {
		t.Helper()
		ctrl.RestartDebug(src)
		starts(n)
		if got := dbg.getLastSpec().ReplayTrace != ""; got != replay {
			t.Fatalf("restart %d replayed = %v, want %v", n, got, replay)
		}
	}

	ctrl.RecordAndReplay(src)
	starts(1)
	exit()
	restart(2, true)
	exit()

	ctrl.StartDebug(src)
	starts(3)
	exit()
	restart(4, false)

	ctrl.StopDebug()
	ctrl.RecordAndReplay(src)
	starts(5)
	ctrl.StopDebug()
	dbg.mu.Lock()
	dbg.startErr = errors.New("no start")
	dbg.mu.Unlock()
	ctrl.StartDebug(src)
	starts(6)
	dbg.mu.Lock()
	dbg.startErr = nil
	dbg.mu.Unlock()
	restart(7, false)
}

// startFakeReplay launches a replay on the fake engine and stops it in mode
// RecordReplay.
func startFakeReplay(t *testing.T) (*Controller, *fakeDebugEngine) {
	t.Helper()
	installFakeRR(t, fakeRRRun)
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{
		StopReason: "entry", Record: debug.RecordStatus{Mode: debug.RecordReplay},
	})}
	ctrl := newReplayController(t, dbg)
	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitUntil(t, 15*time.Second, "replay stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	return ctrl, dbg
}

func TestReverseStepAllowedInReplay(t *testing.T) {
	ctrl, dbg := startFakeReplay(t)
	ctrl.ReverseStepDebug("rsi")
	waitUntil(t, 5*time.Second, "reverse step", func() bool { return dbg.countCalls("rsi") == 1 })
	if hasLogContaining(ctrl.Snapshot().Logs, "enable recording") {
		t.Fatalf("logs: %q", ctrl.Snapshot().Logs)
	}
}

func TestToggleRecordingInReplayIsRefused(t *testing.T) {
	ctrl, dbg := startFakeReplay(t)
	ctrl.ToggleRecording()
	waitLog(t, ctrl, "[record] an rr replay is always recorded")
	if calls := strings.Join(dbg.getCalls(), " "); strings.Contains(calls, "record:") {
		t.Fatalf("SetRecording was called: %s", calls)
	}
}

func TestReplayEndStatus(t *testing.T) {
	ctrl, dbg := startFakeReplay(t)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "replay-end",
		RIP:        0x401074,
		Record:     debug.RecordStatus{Mode: debug.RecordReplay, AtHistoryEnd: true},
	}})
	waitUntil(t, 5*time.Second, "end status", func() bool {
		return strings.HasPrefix(ctrl.Snapshot().StatusText, "End of recording @ 0x401074")
	})
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		StopReason: "refresh",
		RIP:        0x401074,
		Record:     debug.RecordStatus{Mode: debug.RecordReplay, AtHistoryEnd: true},
	}})
	waitUntil(t, 5*time.Second, "refresh snapshot", func() bool {
		return ctrl.Snapshot().Debug.StopReason == "refresh"
	})
	if got := ctrl.Snapshot().StatusText; !strings.HasPrefix(got, "End of recording @ 0x401074") {
		t.Fatalf("status after refresh = %q, want prefix %q", got, "End of recording @ 0x401074")
	}
}

func TestReplayExitIsNotAnExitCode(t *testing.T) {
	ctrl, dbg := startFakeReplay(t)
	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 0})
	waitLog(t, ctrl, "[debug] replay ended")
	snap := ctrl.Snapshot()
	if snap.StatusText != "Replay ended" || hasLogContaining(snap.Logs, "exited with code") {
		t.Fatalf("status = %q, logs = %q", snap.StatusText, snap.Logs)
	}
}

func TestRecordAndReplayTimesOut(t *testing.T) {
	traceFile := installFakeRR(t, fakeRRBlocks)
	cfg := config.DefaultConfig()
	cfg.Toolchain.RunTimeoutSec = 1
	dbg := &fakeDebugEngine{available: true}
	ctrl := newTestController(t, cfg, []toolchain.Backend{toolchain.GASBackend{}}, dbg)

	ctrl.RecordAndReplay(toolchain.DefaultSource(toolchain.KindGAS))
	waitLog(t, ctrl, "[rr] recording killed after 1s (toolchain.run_timeout_sec; 0 = no limit)")
	waitIdle(t, ctrl)
	if got := ctrl.Snapshot().StatusText; got != "Recording timed out" || dbg.startCalls.Load() != 0 {
		t.Fatalf("status = %q, start calls = %d", got, dbg.startCalls.Load())
	}
	trace, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	assertGone(t, string(trace))
}

// A Stop can land between the end of the recording and its status write.
func TestSupersededStartKeepsTheStopStatus(t *testing.T) {
	ctrl := newReplayController(t, &fakeDebugEngine{available: true})
	ctrl.mu.Lock()
	gen := ctrl.debugGen
	ctrl.mu.Unlock()
	ctrl.StopDebug()
	ctrl.setDebugStatus(gen, statusWarn, "Starting debugger...")
	if got := ctrl.Snapshot().StatusText; got != "Debug stopped" {
		t.Fatalf("status = %q, want the Stop's", got)
	}
}
