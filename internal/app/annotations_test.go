package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestCompileAnnotations(t *testing.T) {
	const file = "/tmp/x/main.asm"
	src := "section .text\n" +
		"; WATCH counter,4,rw\n" +
		"_start:\n" +
		"  mov rax, 1 ; ASSERT $rax == 1\n" +
		"  nop\n" +
		"  nop ; LOG rax={$rax}\n" +
		"  nop\n" +
		"; ASSERT\n" +
		"; LOG {\n"
	got := compileAnnotations(src, file, "")

	bp4 := debug.Breakpoint{File: file, Line: 4, Condition: "!($rax == 1)"}
	want := []debug.Breakpoint{bp4, {File: file, Line: 6, LogMessage: "rax={$rax}"}}
	assert.True(t, slices.Equal(got.breakpoints, want), "breakpoints = %+v, want %+v", got.breakpoints, want)
	assert.Len(t, got.asserts, 1)
	assert.Equal(t, "$rax == 1", got.asserts[bp4])
	wantWatch := []debug.WatchpointSpec{{Expr: "counter", Width: 4, Kind: debug.WatchAccess}}
	assert.True(t, slices.Equal(got.watches, wantWatch), "watches = %+v lines %v", got.watches, got.watchLines)
	assert.Equal(t, []int{2}, got.watchLines, "watches = %+v lines %v", got.watches, got.watchLines)
	if assert.Len(t, got.problems, 2, "problems = %q", got.problems) {
		assert.True(t, strings.HasPrefix(got.problems[0], "[annotation] main.asm:8: "), "problems = %q", got.problems)
		assert.True(t, strings.HasPrefix(got.problems[1], "[annotation] main.asm:9: "), "problems = %q", got.problems)
	}
}

// startAnnotated debugs src and waits for the first stop and the breakpoint
// sync that follows the launch. userLines are toggled before the start.
func startAnnotated(t *testing.T, cfg config.Config, dbg *fakeDebugEngine, src string, userLines ...int) *Controller {
	t.Helper()
	return startAnnotatedOn(t, cfg, dbg, dbg, src, userLines...)
}

// startAnnotatedOn is startAnnotated for an engine that wraps dbg.
func startAnnotatedOn(t *testing.T, cfg config.Config, engine debug.Engine, dbg *fakeDebugEngine, src string, userLines ...int) *Controller {
	t.Helper()
	dbg.available = true
	if dbg.startEvents == nil {
		dbg.startEvents = stoppedAt(debug.Snapshot{Line: 1})
	}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(cfg, "", "", []toolchain.Backend{backend}, engine, nil)
	t.Cleanup(ctrl.Close)
	for _, line := range userLines {
		ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, line-1)
	}
	ctrl.StartDebug(src, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug stopped and synced", func() bool {
		s := ctrl.Snapshot()
		_, n := dbg.lastBreakpoints()
		return !s.Busy && s.DebugState == DebugStopped && n > 0
	})
	return ctrl
}

func bpLines(bps []debug.Breakpoint) []int {
	var out []int
	for _, bp := range bps {
		out = append(out, bp.Line)
	}
	return out
}

func logsWith(ctrl *Controller, prefix string) []string {
	var out []string
	for _, l := range ctrl.Snapshot().Logs {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func TestAnnotationBreakpointsReachEngine(t *testing.T) {
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop\nnop\nnop\nnop # ASSERT $rax == 1\nnop\n", 2)

	got := bpLines(dbg.getLastSpec().Breakpoints)
	assert.Equal(t, []int{2}, got, "launch spec lines = %v, want [2]", got)
	first, _ := dbg.lastBreakpoints()
	got = bpLines(first)
	assert.Equal(t, []int{2, 4}, got, "first sync lines = %v, want [2 4]", got)
	id := ctrl.Snapshot().ActiveTabID
	ctrl.ToggleBreakpoint(id, 2)
	waitUntil(t, 2*time.Second, "sync after toggle", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(bpLines(got), []int{2, 3, 4})
	})
	assert.False(t, ctrl.HasBreakpoint(id, 3), "gutter shows the ASSERT line")
	assert.Len(t, ctrl.Snapshot().Breakpoints, 2, "gutter shows the ASSERT line")
}

func TestAnnotationRejectedByDebuggerIsDroppedOnce(t *testing.T) {
	// Lines 4 and 40 differ only by a digit; only line 40 is refused at first.
	src := "nop\nnop\nnop\nnop # ASSERT $rax == 1\n" + strings.Repeat("nop\n", 35) +
		"nop # ASSERT that rax is positive\n"
	refuse := 40
	dbg := &fakeDebugEngine{}
	dbg.setBPFn = func(bps []debug.Breakpoint) error {
		var errs []error
		for _, bp := range bps {
			if bp.Line == refuse && bp.Condition != "" {
				errs = append(errs, &debug.BreakpointError{Breakpoint: bp, Err: errors.New("No symbol \"that\" in current context.\nsecond line")})
			}
			if bp.Line == 2 {
				errs = append(errs, &debug.BreakpointError{Breakpoint: bp, Err: errors.New("No line 2")})
			}
		}
		return errors.Join(errs...)
	}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, src, 2)
	base := filepath.Base(dbg.getLastSpec().Breakpoints[0].File)
	waitUntil(t, 2*time.Second, "refusal logged", func() bool { return len(logsWith(ctrl, "[annotation] ")) > 0 })

	want := "[annotation] " + base + `:40: No symbol "that" in current context. second line`
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 2)
	waitUntil(t, 2*time.Second, "sync without line 40", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(bpLines(got), []int{2, 3, 4})
	})
	ctrl.Close() // waits for the sync to finish logging
	got := logsWith(ctrl, "[annotation] ")
	assert.Equal(t, []string{want}, got, "annotation lines = %q, want %q", got, want)
	for _, l := range logsWith(ctrl, "[debug] breakpoint ") {
		assert.True(t, strings.HasSuffix(l, ":2: No line 2"), "unexpected breakpoint line %q", l)
	}
	assert.NotEmpty(t, logsWith(ctrl, "[debug] breakpoint "), "the user breakpoint's error was not logged")
}

// The refusal says which breakpoint it is about, so a user breakpoint on the
// same line does not hide whose it is.
func TestAnnotationRefusedOnAUserBreakpointLine(t *testing.T) {
	for name, tc := range map[string]struct {
		refuseAnnotation bool
		logged           string
		sent             []int
	}{
		"the annotation": {true, "[annotation] ", []int{1, 2}},
		"the user's":     {false, "[debug] breakpoint ", []int{1, 2, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			dbg := &fakeDebugEngine{}
			dbg.setBPFn = func(bps []debug.Breakpoint) error {
				for _, bp := range bps {
					if (bp.Condition != "") == tc.refuseAnnotation && bp.Line == 2 {
						return errors.Join(&debug.BreakpointError{Breakpoint: bp, Err: errors.New("refused")})
					}
				}
				return nil
			}
			ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop\nnop # ASSERT $rax == 1\n", 2)
			waitUntil(t, 2*time.Second, "refusal logged", func() bool { return len(logsWith(ctrl, tc.logged)) > 0 })
			ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 0)
			waitUntil(t, 2*time.Second, "next set", func() bool {
				got, _ := dbg.lastBreakpoints()
				return slices.Equal(bpLines(got), tc.sent)
			})
			ctrl.Close() // waits for the sync to finish logging
			if tc.refuseAnnotation {
				assert.Len(t, logsWith(ctrl, "[annotation] "), 1)
				assert.Empty(t, logsWith(ctrl, "[debug] breakpoint "))
			} else {
				assert.Empty(t, logsWith(ctrl, "[annotation] "))
			}
		})
	}
}

// The annotations are not sent yet when the debugger publishes the first stop,
// so the controller sends them and then asks what is bound there.
func TestAssertAtTheFirstStop(t *testing.T) {
	for _, reason := range []string{"entry", "breakpoint-hit"} {
		t.Run(reason, func(t *testing.T) {
			dbg := &fakeDebugEngine{available: true}
			dbg.evalFn = func(string) (uint64, error) { return 1, nil } // it failed
			dbg.atFn = func(addr uint64) []debug.Breakpoint {
				sent, _ := dbg.lastBreakpoints()
				return slices.DeleteFunc(slices.Clone(sent), func(b debug.Breakpoint) bool { return addr != 0x401000 || b.Line != 2 })
			}
			snap := debug.Snapshot{Line: 2, RIP: 0x401000, StopReason: reason}
			dbg.startEvents = stoppedAt(snap)
			ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "_start:\n  nop # ASSERT $rax == 1\n")
			// The log follows the stop.
			waitUntil(t, 2*time.Second, "the report", func() bool { return len(logsWith(ctrl, "[assert] ")) > 0 })
			assert.Equal(t, []string{"[assert] FAILED line 2: $rax == 1"}, logsWith(ctrl, "[assert] "))
			assert.Contains(t, ctrl.Snapshot().StatusText, "Assertion failed @ line 2")

			// A later stop of that kind is not the first one.
			dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 2, RIP: 0x401001, StopReason: "entry"}})
			waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401001 })
			assert.Len(t, logsWith(ctrl, "[assert] "), 1)
		})
	}
}

// A failed ASSERT holds the program at the first stop, which a trace would
// otherwise run past.
func TestAssertAtTheFirstStopHoldsATrace(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	dbg.evalFn = func(string) (uint64, error) { return 1, nil }
	ctrl := newThroughController(t, dbg)
	id := activeTab(ctrl)
	const src = "_start:\n  nop # ASSERT $rax == 1\n  nop\n"
	ctrl.UpdateTabContent(id, src)
	dbg.atFn = func(uint64) []debug.Breakpoint {
		sent, _ := dbg.lastBreakpoints()
		return slices.DeleteFunc(slices.Clone(sent), func(b debug.Breakpoint) bool { return b.Condition == "" })
	}
	require.NoError(t, ctrl.TraceLine(src, id, TraceSpec{DocID: id, Line: 3, Columns: "rcx"}))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	sendEntry(dbg, 2)
	waitStopped(t, ctrl)
	ctrl.Close()
	assert.Len(t, logsWith(ctrl, "[assert] "), 1)
	assert.Equal(t, 0, dbg.countCalls("continue"))
}

func TestAnnotationProblemsDoNotBlockLaunch(t *testing.T) {
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop # ASSERT ($rax == 1\n")
	ctrl.Close()
	require.Equal(t, int32(1), dbg.startCalls.Load(), "Start calls")
	got := logsWith(ctrl, "[annotation] ")
	assert.Len(t, got, 1, "annotation lines = %q, want one", got)
	for _, set := range dbg.bpSets {
		assert.Empty(t, set, "SetBreakpoints list")
	}
}

func TestAnnotationWatchLimit(t *testing.T) {
	dbg := &fakeDebugEngine{}
	src := "# WATCH a\n# WATCH b\n# WATCH c\n# WATCH d\n# WATCH e\nnop\n"
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, src)
	waitUntil(t, 2*time.Second, "watches installed", func() bool {
		return len(ctrl.Snapshot().Watchpoints) == 4 && len(logsWith(ctrl, "[annotation] ")) == 1
	})
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 6, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "second stop", func() bool { return ctrl.Snapshot().ActiveLine == 6 })
	ctrl.Close()

	added := logsWith(ctrl, "[watch] added ")
	require.Len(t, added, 4)
	for i, l := range added {
		want := fmt.Sprintf("(WATCH, line %d)", i+1)
		assert.True(t, strings.HasSuffix(l, want), "added[%d] = %q, want suffix %q", i, l, want)
	}
	got := logsWith(ctrl, "[annotation] ")
	if assert.Len(t, got, 1, "annotation lines") {
		assert.Contains(t, got[0], ":5: ", "annotation lines")
	}
	assert.Equal(t, 5, dbg.watchCalls, "AddWatchpoint calls")
}

// An install that finishes after the program exited must not bring the
// watchpoint back.
func TestAnnotationWatchAfterExitIsIgnored(t *testing.T) {
	gate, entered := make(chan struct{}), make(chan struct{}, 2)
	dbg := &fakeDebugEngine{watchGate: gate, watchEntered: entered}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "# WATCH a\n# WATCH b\nnop\n")
	await(t, entered, "the first install")
	dbg.send(debug.Event{Kind: debug.EventExited})
	waitUntil(t, 2*time.Second, "exit", func() bool { return ctrl.Snapshot().DebugState == DebugIdle })
	close(gate)
	ctrl.Close()
	assert.Empty(t, ctrl.Snapshot().Watchpoints, "watchpoints")
	assert.Empty(t, logsWith(ctrl, "[watch] "), "watch lines")
}

func TestAssertFailureIsReported(t *testing.T) {
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop\nnop\nnop\nnop # ASSERT $rax == 1\nnop\n", 4)
	set, _ := dbg.lastBreakpoints()
	user, asserted := set[0], set[1]
	if user.Condition != "" {
		user, asserted = asserted, user
	}

	// A comment-only ASSERT stops on a later line than it names.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 5, RIP: 0x401000, Breakpoint: &asserted}})
	waitUntil(t, 2*time.Second, "assert status", func() bool {
		return ctrl.Snapshot().StatusText == "Assertion failed @ line 4 (RIP 0x401000)"
	})
	waitUntil(t, 2*time.Second, "assert log", func() bool {
		return slices.Contains(ctrl.Snapshot().Logs, "[assert] FAILED line 4: $rax == 1")
	})

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 4, RIP: 0x401008, Breakpoint: &user}})
	waitUntil(t, 2*time.Second, "user breakpoint stop", func() bool {
		return ctrl.Snapshot().StatusText == "Paused @ line 4 (RIP 0x401008)"
	})
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "refresh", Line: 4, RIP: 0x401010, Breakpoint: &asserted}})
	waitUntil(t, 2*time.Second, "refresh", func() bool { return ctrl.Snapshot().StatusText == "Paused @ line 4 (RIP 0x401010)" })
	ctrl.Close()
	assert.Len(t, logsWith(ctrl, "[assert] "), 1, "assert lines")
}

func TestAnnotationsDisabledByConfig(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Debug.Annotations = false
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, cfg, dbg, "# WATCH a\nnop # ASSERT $rax == 1\n# ASSERT\n")
	ctrl.Close()
	assert.Empty(t, dbg.getLastSpec().Breakpoints, "annotations applied: spec")
	assert.Zero(t, dbg.watchCalls, "annotations applied: watch calls")
	assert.Empty(t, logsWith(ctrl, "[annotation] "), "annotations applied: logs")
	for _, set := range dbg.bpSets {
		assert.Empty(t, set, "SetBreakpoints list")
	}
}

var errRunningRefusal = errors.New("cannot execute this command while the target is running") // GDB's words

// refusingEngine refuses breakpoint changes, as a replay does, while refuse is
// set, and counts the sets it accepted.
func refusingEngine() (dbg *fakeDebugEngine, refuse *atomic.Bool, accepted *atomic.Int32) {
	refuse, accepted = new(atomic.Bool), new(atomic.Int32)
	dbg = &fakeDebugEngine{available: true}
	dbg.setBPFn = func(bps []debug.Breakpoint) error {
		if refuse.Load() {
			var errs []error
			for _, bp := range bps {
				errs = append(errs, fmt.Errorf("%s:%d: %w", bp.File, bp.Line, errRunningRefusal))
			}
			return errors.Join(errs...)
		}
		accepted.Add(1)
		return nil
	}
	return dbg, refuse, accepted
}

// launch starts src without a stop: the program of a replay is still on its way
// to main.
func launch(t *testing.T, dbg *fakeDebugEngine, src string) *Controller {
	t.Helper()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{backend}, dbg)
	ctrl.StartDebug(src, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "launch", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	return ctrl
}

// await receives from ch or fails the test.
func await(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		require.FailNow(t, fmt.Sprintf("timed out waiting for %s", what))
	}
}

// stopAt delivers a stop on line and waits until the controller shows it.
func stopAt(t *testing.T, ctrl *Controller, dbg *fakeDebugEngine, line int) {
	t.Helper()
	seq := ctrl.Snapshot().StopSeq
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: line, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "stop", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.StopSeq > seq
	})
}

func setCount(dbg *fakeDebugEngine) int {
	_, n := dbg.lastBreakpoints()
	return n
}

func assertNoRefusalLogged(t *testing.T, ctrl *Controller) {
	t.Helper()
	for _, l := range ctrl.Snapshot().Logs {
		assert.NotContains(t, l, "is running", "logged %q", l)
		assert.False(t, strings.HasPrefix(l, "[annotation] "), "logged %q", l)
	}
}

// A replay refuses an insert while the program runs; every later stop retries
// until it is accepted.
func TestAnnotationRefusedWhileRunningIsKept(t *testing.T) {
	dbg, refuse, accepted := refusingEngine()
	refuse.Store(true)
	ctrl := launch(t, dbg, "nop\nnop # LOG seen\n")
	waitUntil(t, 2*time.Second, "refused", func() bool { return setCount(dbg) == 1 })
	stopAt(t, ctrl, dbg, 1)
	waitUntil(t, 2*time.Second, "refused again", func() bool { return setCount(dbg) == 2 })

	refuse.Store(false)
	stopAt(t, ctrl, dbg, 1)
	waitUntil(t, 2*time.Second, "accepted", func() bool { return accepted.Load() == 1 })
	got, _ := dbg.lastBreakpoints()
	assert.Equal(t, []int{2}, bpLines(got), "breakpoints = %+v", got)
	stopAt(t, ctrl, dbg, 1)
	ctrl.Close()
	n := setCount(dbg)
	assert.Equal(t, 3, n, "SetBreakpoints calls = %d, want no retry once accepted", n)
	assertNoRefusalLogged(t, ctrl)
}

// The same for a toggle made while the replay runs, at a later stop.
func TestBreakpointToggledWhileRunningIsInstalledAtALaterStop(t *testing.T) {
	dbg, refuse, accepted := refusingEngine()
	ctrl := launch(t, dbg, "nop\nnop\n")
	stopAt(t, ctrl, dbg, 1)
	dbg.send(debug.Event{Kind: debug.EventRunning})
	waitUntil(t, 2*time.Second, "running", func() bool { return ctrl.Snapshot().DebugState == DebugRunning })
	refuse.Store(true)
	before := setCount(dbg)
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1)
	waitUntil(t, 2*time.Second, "refused", func() bool { return setCount(dbg) == before+1 })
	n := accepted.Load()

	refuse.Store(false)
	stopAt(t, ctrl, dbg, 2)
	waitUntil(t, 2*time.Second, "installed", func() bool { return accepted.Load() == n+1 })
	got, _ := dbg.lastBreakpoints()
	assert.Equal(t, []int{2}, bpLines(got), "breakpoints = %+v", got)
	assertNoRefusalLogged(t, ctrl)
}

// The stop can be applied while the refused call is still in flight.
func TestStopDuringRefusedSyncStillRetries(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	dbg := &fakeDebugEngine{available: true}
	dbg.setBPFn = func([]debug.Breakpoint) error {
		if calls.Add(1) > 1 {
			return nil
		}
		close(entered)
		<-release
		return errRunningRefusal
	}
	ctrl := launch(t, dbg, "nop # LOG seen\n")
	await(t, entered, "the sync")
	stopAt(t, ctrl, dbg, 1)
	close(release)
	waitUntil(t, 2*time.Second, "retry", func() bool { return calls.Load() == 2 })
}

// A replay of a libc build reaches main while the launch's send is still in
// flight and about to be refused: the ASSERT there waits for the retry.
func TestAssertAtAFirstStopDuringARefusedSync(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	dbg := &fakeDebugEngine{available: true}
	dbg.setBPFn = func([]debug.Breakpoint) error {
		if calls.Add(1) > 1 {
			return nil
		}
		close(entered)
		<-release
		return errRunningRefusal
	}
	dbg.evalFn = func(string) (uint64, error) { return 1, nil }
	dbg.atFn = func(uint64) []debug.Breakpoint {
		if calls.Load() < 2 {
			return nil
		}
		sent, _ := dbg.lastBreakpoints()
		return sent
	}
	ctrl := launch(t, dbg, "nop # ASSERT $rax == 1\n")
	await(t, entered, "the sync")
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 1, RIP: 0x401000, StopReason: "breakpoint-hit"}})
	close(release)
	waitUntil(t, 2*time.Second, "the report", func() bool { return len(logsWith(ctrl, "[assert] FAILED line 1")) == 1 })
}

// A resume pressed while the retry is in flight must not overtake it.
func TestResumeWaitsForThePendingRetry(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	dbg := &fakeDebugEngine{available: true}
	dbg.setBPFn = func([]debug.Breakpoint) error {
		switch calls.Add(1) {
		case 1:
			return errRunningRefusal
		case 2:
			close(entered)
			<-release
		}
		return nil
	}
	ctrl := launch(t, dbg, "nop # LOG seen\n")
	waitUntil(t, 2*time.Second, "refused", func() bool { return calls.Load() == 1 })
	stopAt(t, ctrl, dbg, 1)
	await(t, entered, "the sync")
	ctrl.StepDebug("continue")
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 0, dbg.countCalls("continue"), "continued before the retry finished")
	close(release)
	waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == 1 })
}

// A toggle followed at once by a resume must reach the engine first. The two
// goroutines start in either order, hence the repeats.
func TestResumeWaitsForAToggleJustMade(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	dbg.setBPFn = func(bps []debug.Breakpoint) error {
		dbg.record(fmt.Sprintf("set-bp%v", bpLines(bps)))
		return nil
	}
	ctrl := launch(t, dbg, "nop\nnop\n")
	for i := range 50 {
		stopAt(t, ctrl, dbg, 1)
		waitUntil(t, 2*time.Second, "idle sync", func() bool {
			ctrl.mu.Lock()
			defer ctrl.mu.Unlock()
			return !ctrl.pendingLocked()
		})
		before := len(dbg.getCalls())
		ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1)
		ctrl.StepDebug("continue")
		waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == i+1 })
		want := "set-bp[]"
		if i%2 == 0 {
			want = "set-bp[2]"
		}
		calls := dbg.getCalls()[before:]
		at := slices.Index(calls, want)
		require.GreaterOrEqual(t, at, 0, "round %d: calls = %q, want %s before continue", i, calls, want)
		require.LessOrEqual(t, at, slices.Index(calls, "continue"), "round %d: calls = %q, want %s before continue", i, calls, want)
	}
}

// A toggle made while an earlier SetBreakpoints is in flight must still run
// before a subsequent resume, even if applyPending acquires bpSyncMu first.
func TestResumeWaitsForToggleMadeDuringInFlightSync(t *testing.T) {
	var (
		blockFirst atomic.Bool
		entered    chan struct{}
		release    chan struct{}
	)
	dbg := &fakeDebugEngine{available: true}
	dbg.setBPFn = func(bps []debug.Breakpoint) error {
		if blockFirst.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		dbg.record(fmt.Sprintf("set-bp%v", bpLines(bps)))
		return nil
	}
	ctrl := launch(t, dbg, "nop\nnop\nnop\n")
	id := ctrl.Snapshot().ActiveTabID
	for i := range 50 {
		stopAt(t, ctrl, dbg, 1)
		waitUntil(t, 2*time.Second, "idle sync", func() bool {
			ctrl.mu.Lock()
			defer ctrl.mu.Unlock()
			return !ctrl.pendingLocked()
		})
		entered, release = make(chan struct{}), make(chan struct{})
		blockFirst.Store(true)
		before := len(dbg.getCalls())
		ctrl.ToggleBreakpoint(id, 1)
		await(t, entered, "first sync in flight")
		ctrl.ToggleBreakpoint(id, 2)
		ctrl.StepDebug("continue")
		close(release)
		waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == i+1 })
		want := "set-bp[]"
		if i%2 == 0 {
			want = "set-bp[2 3]"
		}
		calls := dbg.getCalls()[before:]
		at := slices.Index(calls, want)
		require.GreaterOrEqual(t, at, 0, "round %d: calls = %q, want %s before continue", i, calls, want)
		require.LessOrEqual(t, at, slices.Index(calls, "continue"), "round %d: calls = %q, want %s before continue", i, calls, want)
	}
}

// A resume must also wait for an address breakpoint toggled while an earlier
// SetAddressBreakpoints call is in flight.
func TestResumeWaitsForAddrToggleMadeDuringInFlightSync(t *testing.T) {
	var (
		blockFirst atomic.Bool
		entered    chan struct{}
		release    chan struct{}
	)
	dbg := &fakeDebugEngine{available: true}
	dbg.setAddrBPFn = func(addrs []uint64) error {
		if blockFirst.CompareAndSwap(true, false) {
			close(entered)
			<-release
		}
		dbg.record(fmt.Sprintf("set-addr%#x", addrs))
		return nil
	}
	ctrl := launch(t, dbg, "nop\n")
	for i := range 50 {
		stopAt(t, ctrl, dbg, 1)
		waitUntil(t, 2*time.Second, "idle sync", func() bool {
			ctrl.mu.Lock()
			defer ctrl.mu.Unlock()
			return !ctrl.pendingLocked()
		})
		entered, release = make(chan struct{}), make(chan struct{})
		blockFirst.Store(true)
		before := len(dbg.getCalls())
		ctrl.ToggleAddressBreakpoint(0x401000)
		await(t, entered, "first addr sync in flight")
		ctrl.ToggleAddressBreakpoint(0x401004)
		ctrl.StepDebug("continue")
		close(release)
		waitUntil(t, 2*time.Second, "continue", func() bool { return dbg.countCalls("continue") == i+1 })
		want := "set-addr[]"
		if i%2 == 0 {
			want = "set-addr[0x401000 0x401004]"
		}
		calls := dbg.getCalls()[before:]
		at := slices.Index(calls, want)
		require.GreaterOrEqual(t, at, 0, "round %d: calls = %q, want %s before continue", i, calls, want)
		require.LessOrEqual(t, at, slices.Index(calls, "continue"), "round %d: calls = %q, want %s before continue", i, calls, want)
	}
}

// A resume held back by a sync must not reach the engine once its session is
// gone: the engine would pass it to the next one.
func TestResumeAfterStopDuringSyncIsDropped(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	dbg := &fakeDebugEngine{available: true}
	dbg.setBPFn = func([]debug.Breakpoint) error {
		if calls.Add(1) == 2 {
			close(entered)
			<-release
		}
		return nil
	}
	ctrl := launch(t, dbg, "nop\nnop\n")
	stopAt(t, ctrl, dbg, 1)
	waitUntil(t, 2*time.Second, "launch sync", func() bool { return calls.Load() == 1 })
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1)
	await(t, entered, "the sync")
	ctrl.StepDebug("continue")
	ctrl.StopDebug()
	close(release)
	ctrl.Close()
	n := dbg.countCalls("continue")
	assert.Equal(t, 0, n, "continue calls = %d after Stop", n)
}

// A refused WATCH is retried alone, and installed once.
func TestAnnotationWatchRefusedWhileRunningIsRetried(t *testing.T) {
	var refuse atomic.Bool
	refuse.Store(true)
	dbg := &fakeDebugEngine{available: true}
	dbg.watchFn = func(spec debug.WatchpointSpec) error {
		if spec.Expr == "*(long*)$rsp" && refuse.Load() {
			return errors.New(`add watchpoint "*(long*)$rsp": Selected thread is running.`)
		}
		return nil
	}
	ctrl := launch(t, dbg, "# WATCH a\n# WATCH *(long*)$rsp\nnop\n")
	stopAt(t, ctrl, dbg, 3)
	waitUntil(t, 2*time.Second, "first watch", func() bool { return len(ctrl.Snapshot().Watchpoints) == 1 })
	refuse.Store(false)
	stopAt(t, ctrl, dbg, 3)
	waitUntil(t, 2*time.Second, "second watch", func() bool { return len(ctrl.Snapshot().Watchpoints) == 2 })
	stopAt(t, ctrl, dbg, 3)
	ctrl.Close()
	assert.Len(t, logsWith(ctrl, "[watch] added "), 2, "added")
	assertNoRefusalLogged(t, ctrl)
}

// A refused address breakpoint keeps its toggle and is sent again.
func TestAddressBreakpointRefusedWhileRunningIsRetried(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl := launch(t, dbg, "nop\n")
	stopAt(t, ctrl, dbg, 1)
	dbg.mu.Lock()
	dbg.setAddrBPErr = fmt.Errorf("0x401000: %w", errRunningRefusal) // one refusal
	dbg.mu.Unlock()
	ctrl.ToggleAddressBreakpoint(0x401000)
	waitUntil(t, 2*time.Second, "refused", func() bool { return dbg.countCalls("set-addr-bp") == 1 })
	stopAt(t, ctrl, dbg, 1)
	waitUntil(t, 2*time.Second, "resent", func() bool { return dbg.countCalls("set-addr-bp") == 2 })
	ctrl.Close()
	assert.Equal(t, []uint64{0x401000}, dbg.addrSets[len(dbg.addrSets)-1], "address breakpoints")
	assertNoRefusalLogged(t, ctrl)
}

// GDB evaluates an annotation at every hit, so one that would change the
// program, or end reverse execution, is refused before it gets there.
func TestCompileAnnotationsRefusesSideEffects(t *testing.T) {
	const assign = "must not assign: use == to compare"
	bad := map[string]string{
		"ASSERT $rax = 1":             "ASSERT " + assign,
		"ASSERT flag=1":               "ASSERT " + assign,
		"ASSERT $rax == 1 || ($r=2)":  "ASSERT " + assign,
		"ASSERT $rax += 1":            "ASSERT " + assign,
		"ASSERT $rax -= 1":            "ASSERT " + assign,
		"ASSERT $rax *= 1":            "ASSERT " + assign,
		"ASSERT $rax /= 1":            "ASSERT " + assign,
		"ASSERT $rax %= 1":            "ASSERT " + assign,
		"ASSERT $rax &= 1":            "ASSERT " + assign,
		"ASSERT $rax |= 1":            "ASSERT " + assign,
		"ASSERT $rax ^= 1":            "ASSERT " + assign,
		"ASSERT $rax <<= 1":           "ASSERT " + assign,
		"ASSERT $rax >>= 1":           "ASSERT " + assign,
		"ASSERT $al == 'a' && ($r=1)": "ASSERT " + assign,
		"ASSERT $rax++":               "ASSERT must not use ++ or --",
		"ASSERT --$rax":               "ASSERT must not use ++ or --",
		"ASSERT $rax-- -1":            "ASSERT must not use ++ or --",
		"ASSERT $rax--1":              "ASSERT must not use ++ or --",
		"ASSERT $_siginfo.si_code":    "ASSERT must not use $_siginfo",
		"ASSERT '$_siginfo'.si_code":  "ASSERT must not use $_siginfo",
		`ASSERT $_shell("x") == 0`:    "ASSERT must not use $_shell",
		`ASSERT '$_shell'("x") == 0`:  "ASSERT must not use $_shell",
		"WATCH flag = 1":              "WATCH " + assign,
		"WATCH *$rsp++":               "WATCH must not use ++ or --",
		"LOG a = {$rax = 1}":          "LOG " + assign,
		"LOG {$rax} {$rcx++:d}":       "LOG must not use ++ or --",
		"LOG {$_siginfo}":             "LOG must not use $_siginfo",
	}
	for src, reason := range bad {
		got := compileAnnotations("; "+src+"\n", "/x/main.asm", "nasm")
		want := []string{"[annotation] main.asm:1: " + reason}
		assert.True(t, slices.Equal(got.problems, want), "%s: problems %q, breakpoints %v, watches %v", src, got.problems, got.breakpoints, got.watches)
		assert.Equal(t, 0, len(got.breakpoints)+len(got.watches)+len(got.asserts), "%s: problems %q, breakpoints %v, watches %v", src, got.problems, got.breakpoints, got.watches)
	}
	for _, src := range []string{
		"ASSERT $rax == 1", "ASSERT $rax != 1", "ASSERT $rax <= 1", "ASSERT $rax >= 1",
		"ASSERT $rax << 2 == 8", "ASSERT $al == '='", `ASSERT $al != '\''`, "ASSERT -1 == $rax",
		"ASSERT $rax - -1 == 2", "ASSERT *(int*)&counter == 3", `ASSERT $_streq((char*)$rsi, "a=b++")`,
		"ASSERT $_shellx == 1", "LOG a = {$rax}", "LOG i++ $_shell {$al}", "WATCH counter", "WATCH *(long*)$rsp",
	} {
		got := compileAnnotations("; "+src+"\n", "/x/main.asm", "nasm")
		assert.Empty(t, got.problems, "%s", src)
		assert.Equal(t, 1, len(got.breakpoints)+len(got.watches), "%s", src)
	}
}

func TestAnnotationAssignmentIsReportedOnce(t *testing.T) {
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop # ASSERT $rax = 1\n")
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 0)
	waitUntil(t, 2*time.Second, "sync after toggle", func() bool {
		got, _ := dbg.lastBreakpoints()
		return len(got) == 1 && got[0].Condition == ""
	})
	ctrl.Close()
	if assert.Equal(t, int32(1), dbg.startCalls.Load(), "start calls") {
		assert.Len(t, logsWith(ctrl, "[annotation] "), 1, "start calls")
	}
}

// GDB names one breakpoint per stop, so the other ASSERTs bound to the
// address are evaluated by the controller.
func TestAssertSharingAStopIsReportedOnce(t *testing.T) {
	// Both comment ASSERTs bind to line 6; the one on line 1 does not.
	src := "nop # ASSERT $rax == 0\n# ASSERT $rax == 1\n# ASSERT $rax == 2\n\nlbl:\n  nop\n  nop # ASSERT $rax == 3\n"
	dbg := &fakeDebugEngine{}
	var mu sync.Mutex
	var evaluated []string
	dbg.evalFn = func(expr string) (uint64, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(expr, "!") { // the memory panel evaluates rsp
			evaluated = append(evaluated, expr)
		}
		return 1, nil // the condition holds, so the ASSERT failed
	}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, src, 6)
	file := dbg.getLastSpec().Breakpoints[0].File
	here := []debug.Breakpoint{
		{File: file, Line: 6},
		{File: file, Line: 3, Condition: "!($rax == 2)"},
		{File: file, Line: 2, Condition: "!($rax == 1)"},
	}
	stop := func(reason string, named *debug.Breakpoint, rip uint64) {
		dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
			File: file, Line: 6, RIP: rip, StopReason: reason, Breakpoint: named, BreakpointsHere: here,
		}})
		waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().Debug.RIP == rip })
	}

	stop("breakpoint-hit", &debug.Breakpoint{File: file, Line: 6}, 0x401000)
	assert.Equal(t, []string{
		"[assert] FAILED line 2: $rax == 1",
		"[assert] FAILED line 3: $rax == 2",
	}, logsWith(ctrl, "[assert] "))
	assert.Contains(t, ctrl.Snapshot().StatusText, "Assertion failed @ line 2")
	mu.Lock()
	assert.Equal(t, []string{"!($rax == 1)", "!($rax == 2)"}, evaluated)
	mu.Unlock()

	// GDB names one of them: it is not reported a second time.
	stop("breakpoint-hit", &debug.Breakpoint{File: file, Line: 2, Condition: "!($rax == 1)"}, 0x401001)
	assert.Equal(t, []string{
		"[assert] FAILED line 2: $rax == 1",
		"[assert] FAILED line 3: $rax == 2",
		"[assert] FAILED line 2: $rax == 1",
		"[assert] FAILED line 3: $rax == 2",
	}, logsWith(ctrl, "[assert] "))

	// A signal or a repeated snapshot on the same instruction is no new pass.
	stop("signal-received", nil, 0x401002)
	stop("refresh", &debug.Breakpoint{File: file, Line: 6}, 0x401003)
	assert.Len(t, logsWith(ctrl, "[assert] "), 4)
}

func TestAssertThatHoldsIsNotReportedAtASharedStop(t *testing.T) {
	dbg := &fakeDebugEngine{}
	dbg.evalFn = func(expr string) (uint64, error) {
		if expr == "!(bad)" {
			return 0, errors.New("No symbol")
		}
		return 0, nil
	}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop\n# ASSERT $rax == 1\n# ASSERT bad\n  nop\n", 4)
	file := dbg.getLastSpec().Breakpoints[0].File
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		File: file, Line: 4, RIP: 0x401000, StopReason: "breakpoint-hit",
		BreakpointsHere: []debug.Breakpoint{{File: file, Line: 2, Condition: "!($rax == 1)"}, {File: file, Line: 3, Condition: "!(bad)"}},
	}})
	waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401000 })
	assert.Empty(t, logsWith(ctrl, "[assert] "))
	base := filepath.Base(file)
	assert.Equal(t, []string{"[annotation] " + base + ":3: ASSERT could not be checked: No symbol"}, logsWith(ctrl, "[annotation] "))
}

// Run Through This Line does not leave a failed ASSERT at the first stop
// behind, but still steps the line when that is the one asked for.
func TestAssertAtTheFirstStopAndRunThrough(t *testing.T) {
	const src = "_start:\n  nop # ASSERT $rax == 1\n  nop\n"
	for name, tc := range map[string]struct {
		line0 int
		steps int32
	}{
		"its line": {1, 1},
		"below":    {2, 0},
	} {
		t.Run(name, func(t *testing.T) {
			dbg := &fakeDebugEngine{available: true}
			dbg.evalFn = func(string) (uint64, error) { return 1, nil }
			dbg.atFn = func(uint64) []debug.Breakpoint {
				sent, _ := dbg.lastBreakpoints()
				return sent
			}
			ctrl := newThroughController(t, dbg)
			id := activeTab(ctrl)
			ctrl.UpdateTabContent(id, src)
			ctrl.RunThroughLine(src, id, tc.line0)
			waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
			sendEntry(dbg, 2)
			waitUntil(t, 2*time.Second, "the report", func() bool { return len(logsWith(ctrl, "[assert] ")) == 1 })
			ctrl.Close()
			assert.Equal(t, int(tc.steps), dbg.countCalls("ni"))
			assert.Equal(t, 0, dbg.countCalls("continue"))
		})
	}
}

// replayEngine refuses watchpoint removals while running, as a replay does.
type replayEngine struct {
	*fakeDebugEngine
	running atomic.Bool
	refused atomic.Int32
}

func (e *replayEngine) RemoveWatchpoint(id int) error {
	if e.running.Load() {
		e.refused.Add(1)
		return errors.New("Cannot execute this command while the target is running")
	}
	return e.fakeDebugEngine.RemoveWatchpoint(id)
}

func TestWatchRemovalRefusedWhileRunningIsRetriedAtTheStop(t *testing.T) {
	for name, remove := range map[string]func(*Controller, int){
		"one": (*Controller).RemoveWatchpoint,
		"all": func(c *Controller, _ int) { c.ClearWatchpoints() },
	} {
		t.Run(name, func(t *testing.T) {
			dbg := &replayEngine{fakeDebugEngine: &fakeDebugEngine{}}
			ctrl := startAnnotatedOn(t, config.DefaultConfig(), dbg, dbg.fakeDebugEngine, "# WATCH a\nnop\n")
			waitUntil(t, 2*time.Second, "watch installed", func() bool { return len(ctrl.Snapshot().Watchpoints) == 1 })
			dbg.running.Store(true)
			dbg.send(debug.Event{Kind: debug.EventRunning})
			waitUntil(t, 2*time.Second, "running", func() bool { return ctrl.Snapshot().DebugState == DebugRunning })

			remove(ctrl, ctrl.Snapshot().Watchpoints[0].ID)
			waitUntil(t, 2*time.Second, "refusal logged", func() bool { return dbg.refused.Load() == 1 })
			dbg.running.Store(false)
			dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 2, RIP: 0x401000}})
			waitUntil(t, 2*time.Second, "watch removed", func() bool { return len(ctrl.Snapshot().Watchpoints) == 0 })
			assert.Empty(t, dbg.Watchpoints())
		})
	}
}

func TestAnnotationsInIncludedFiles(t *testing.T) {
	root := t.TempDir()
	const main = "# ASSERT $rax == 0\n.include \"lib.inc\"\n.include \"lib.inc\"\nnop\n"
	for name, text := range map[string]string{
		"main.s": main,
		// A cycle, and a second file behind the first.
		"lib.inc":    ".include \"sub.inc\"\n.include \"main.s\"\n# WATCH w\nnop # ASSERT $rax == 1\n# ASSERT\nnop # LOG hi\n",
		"sub.inc":    "nop # ASSERT $rax == 2\n",
		"unused.inc": "nop # ASSERT $rax == 9\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o600))
	}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{backend}, dbg)
	ctrl.OpenFolder(root)
	waitUntil(t, 2*time.Second, "folder open", func() bool { return ctrl.Snapshot().FileTree != nil })
	// The assembler does not see an unsaved tab of an included file.
	require.NoError(t, ctrl.OpenFile("sub.inc"))
	ctrl.UpdateTabContent(activeTab(ctrl), "\nnop # ASSERT $rax == 3\n")
	require.NoError(t, ctrl.OpenFile("main.s"))
	// Unsaved text is staged, which the fake backend reads back.
	ctrl.StartDebug(main+"nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "annotations sent and watch installed", func() bool {
		_, n := dbg.lastBreakpoints()
		return n > 0 && len(logsWith(ctrl, "[watch] added ")) == 1
	})

	real, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	lib, sub := filepath.Join(real, "lib.inc"), filepath.Join(real, "sub.inc")
	built, _ := dbg.lastBreakpoints()
	mainFile := filepath.Join(filepath.Dir(dbg.getLastSpec().BinaryPath), "main.s")
	assert.ElementsMatch(t, []debug.Breakpoint{
		{File: mainFile, Line: 1, Condition: "!($rax == 0)"},
		{File: lib, Line: 4, Condition: "!($rax == 1)"},
		{File: lib, Line: 6, LogMessage: "hi"},
		{File: sub, Line: 1, Condition: "!($rax == 2)"},
	}, built)
	assert.Equal(t, []string{"[annotation] lib.inc:5: ASSERT needs an expression"}, logsWith(ctrl, "[annotation] "))
	assert.True(t, strings.HasSuffix(logsWith(ctrl, "[watch] added ")[0], "(WATCH, lib.inc line 3)"), "%v", logsWith(ctrl, "[watch] "))

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		File: lib, Line: 4, RIP: 0x401000, StopReason: "breakpoint-hit",
		Breakpoint: &debug.Breakpoint{File: lib, Line: 4, Condition: "!($rax == 1)"},
	}})
	waitUntil(t, 2*time.Second, "stop in the included file", func() bool {
		s := ctrl.Snapshot()
		return s.ActiveTabID == "lib.inc" && s.ActiveLine == 4
	})
	assert.Equal(t, []string{"[assert] FAILED lib.inc line 4: $rax == 1"}, logsWith(ctrl, "[assert] "))
	assert.Contains(t, ctrl.Snapshot().StatusText, "lib.inc line 4")
}

func TestAnnotationsInFilesFoundAsTheBuildFindsThem(t *testing.T) {
	root := t.TempDir()
	const main = ".include \"lib/mid.inc\"\n.include \"only.inc\"\n.include \"gen.txt\"\n.include \"far.inc\"\nnop\n"
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "far.inc"), []byte("nop # ASSERT $rax == 5\n"), 0o600))
	for name, text := range map[string]string{
		".ayra.json":   `{"include_paths": ["inc"], "extra_asm_flags": ["-Itarget", "-I` + outside + `"]}`,
		"src/main.s":   main,
		"lib/mid.inc":  ".include \"who.inc\"\n",
		"lib/who.inc":  "nop # ASSERT $rax == 1\n",
		"src/who.inc":  "nop # ASSERT $rax == 2\n",
		"inc/only.inc": "nop # ASSERT $rax == 3\n",
		// The Files tab shows neither the folder nor the kind of file.
		"target/gen.txt": "nop # ASSERT $rax == 4\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{backend}, dbg)
	ctrl.OpenFolder(root)
	waitUntil(t, 2*time.Second, "folder open", func() bool { return ctrl.Snapshot().FileTree != nil })
	require.NoError(t, ctrl.OpenFile("src/main.s"))
	// Unsaved text is staged, which the fake backend reads back.
	ctrl.StartDebug(main+"nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "annotations sent", func() bool {
		_, n := dbg.lastBreakpoints()
		return n > 0
	})

	real, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	built, _ := dbg.lastBreakpoints()
	assert.ElementsMatch(t, []debug.Breakpoint{
		{File: filepath.Join(real, "src", "who.inc"), Line: 1, Condition: "!($rax == 2)"},
		{File: filepath.Join(real, "inc", "only.inc"), Line: 1, Condition: "!($rax == 3)"},
		{File: filepath.Join(real, "target", "gen.txt"), Line: 1, Condition: "!($rax == 4)"},
		{File: filepath.Join(outside, "far.inc"), Line: 1, Condition: "!($rax == 5)"},
	}, built)
}
