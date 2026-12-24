package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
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
	if !slices.Equal(got.breakpoints, want) {
		t.Errorf("breakpoints = %+v, want %+v", got.breakpoints, want)
	}
	if len(got.asserts) != 1 || got.asserts[bp4] != "$rax == 1" {
		t.Errorf("asserts = %v", got.asserts)
	}
	wantWatch := []debug.WatchpointSpec{{Expr: "counter", Width: 4, Kind: debug.WatchAccess}}
	if !slices.Equal(got.watches, wantWatch) || !slices.Equal(got.watchLines, []int{2}) {
		t.Errorf("watches = %+v lines %v", got.watches, got.watchLines)
	}
	if len(got.problems) != 2 ||
		!strings.HasPrefix(got.problems[0], "[annotation] main.asm:8: ") ||
		!strings.HasPrefix(got.problems[1], "[annotation] main.asm:9: ") {
		t.Errorf("problems = %q", got.problems)
	}
}

// startAnnotated debugs src and waits for the first stop and the breakpoint
// sync that follows the launch. userLines are toggled before the start.
func startAnnotated(t *testing.T, cfg config.Config, dbg *fakeDebugEngine, src string, userLines ...int) *Controller {
	t.Helper()
	dbg.available = true
	if dbg.startEvents == nil {
		dbg.startEvents = stoppedAt(debug.Snapshot{Line: 1})
	}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(cfg, "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(ctrl.Close)
	for _, line := range userLines {
		ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, line-1)
	}
	ctrl.StartDebug(src)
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

	if got := bpLines(dbg.getLastSpec().Breakpoints); !slices.Equal(got, []int{2}) {
		t.Errorf("launch spec lines = %v, want [2]", got)
	}
	first, _ := dbg.lastBreakpoints()
	if got := bpLines(first); !slices.Equal(got, []int{2, 4}) {
		t.Errorf("first sync lines = %v, want [2 4]", got)
	}
	id := ctrl.Snapshot().ActiveTabID
	ctrl.ToggleBreakpoint(id, 2)
	waitUntil(t, 2*time.Second, "sync after toggle", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(bpLines(got), []int{2, 3, 4})
	})
	if ctrl.HasBreakpoint(id, 3) || len(ctrl.Snapshot().Breakpoints) != 2 {
		t.Errorf("gutter shows the ASSERT line: %v", ctrl.Snapshot().Breakpoints)
	}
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
				errs = append(errs, fmt.Errorf("%s:%d: No symbol \"that\" in current context.\nsecond line", bp.File, bp.Line))
			}
			if bp.Line == 2 {
				errs = append(errs, fmt.Errorf("%s:%d: No line 2", bp.File, bp.Line))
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
	if got := logsWith(ctrl, "[annotation] "); !slices.Equal(got, []string{want}) {
		t.Errorf("annotation lines = %q, want %q", got, want)
	}
	for _, l := range logsWith(ctrl, "[debug] breakpoint ") {
		if !strings.HasSuffix(l, ":2: No line 2") {
			t.Errorf("unexpected breakpoint line %q", l)
		}
	}
	if len(logsWith(ctrl, "[debug] breakpoint ")) == 0 {
		t.Error("the user breakpoint's error was not logged")
	}
}

// A refusal that may belong to the user's breakpoint keeps the annotation.
func TestAnnotationOnUserBreakpointLineIsKept(t *testing.T) {
	dbg := &fakeDebugEngine{}
	dbg.setBPFn = func(bps []debug.Breakpoint) error {
		for _, bp := range bps {
			if bp.Condition != "" {
				return fmt.Errorf("%s:%d: refused", bp.File, bp.Line)
			}
		}
		return nil
	}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop\nnop # ASSERT $rax == 1\n", 2)
	waitUntil(t, 2*time.Second, "refusal logged", func() bool { return len(logsWith(ctrl, "[debug] breakpoint ")) > 0 })
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 0)
	waitUntil(t, 2*time.Second, "annotation still sent", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(bpLines(got), []int{1, 2, 2})
	})
	if got := logsWith(ctrl, "[annotation] "); len(got) != 0 {
		t.Errorf("annotation lines = %q", got)
	}
}

func TestAnnotationProblemsDoNotBlockLaunch(t *testing.T) {
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop # ASSERT ($rax == 1\n")
	ctrl.Close()
	if dbg.startCalls.Load() != 1 {
		t.Fatalf("Start calls = %d", dbg.startCalls.Load())
	}
	if got := logsWith(ctrl, "[annotation] "); len(got) != 1 {
		t.Errorf("annotation lines = %q, want one", got)
	}
	for _, set := range dbg.bpSets {
		if len(set) != 0 {
			t.Errorf("SetBreakpoints list = %+v, want empty", set)
		}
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
	if len(added) != 4 {
		t.Fatalf("added = %q", added)
	}
	for i, l := range added {
		if want := fmt.Sprintf("(WATCH, line %d)", i+1); !strings.HasSuffix(l, want) {
			t.Errorf("added[%d] = %q, want suffix %q", i, l, want)
		}
	}
	if got := logsWith(ctrl, "[annotation] "); len(got) != 1 || !strings.Contains(got[0], ":5: ") {
		t.Errorf("annotation lines = %q", got)
	}
	if dbg.watchCalls != 5 {
		t.Errorf("AddWatchpoint calls = %d, want 5", dbg.watchCalls)
	}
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
	if got := ctrl.Snapshot().Watchpoints; len(got) != 0 {
		t.Errorf("watchpoints = %+v", got)
	}
	if got := logsWith(ctrl, "[watch] "); len(got) != 0 {
		t.Errorf("watch lines = %q", got)
	}
}

func TestAssertFailureIsReported(t *testing.T) {
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, config.DefaultConfig(), dbg, "nop\nnop\nnop\nnop # ASSERT $rax == 1\nnop\n", 4)
	set, _ := dbg.lastBreakpoints()
	user, assert := set[0], set[1]
	if user.Condition != "" {
		user, assert = assert, user
	}

	// A comment-only ASSERT stops on a later line than it names.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 5, RIP: 0x401000, Breakpoint: &assert}})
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
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "refresh", Line: 4, RIP: 0x401010, Breakpoint: &assert}})
	waitUntil(t, 2*time.Second, "refresh", func() bool { return ctrl.Snapshot().StatusText == "Paused @ line 4 (RIP 0x401010)" })
	ctrl.Close()
	if got := logsWith(ctrl, "[assert] "); len(got) != 1 {
		t.Errorf("assert lines = %q", got)
	}
}

func TestAnnotationsDisabledByConfig(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Debug.Annotations = false
	dbg := &fakeDebugEngine{}
	ctrl := startAnnotated(t, cfg, dbg, "# WATCH a\nnop # ASSERT $rax == 1\n# ASSERT\n")
	ctrl.Close()
	if len(dbg.getLastSpec().Breakpoints) != 0 || dbg.watchCalls != 0 || len(logsWith(ctrl, "[annotation] ")) != 0 {
		t.Errorf("annotations applied: spec %v, watch calls %d, logs %q",
			dbg.getLastSpec().Breakpoints, dbg.watchCalls, logsWith(ctrl, "[annotation] "))
	}
	for _, set := range dbg.bpSets {
		if len(set) != 0 {
			t.Errorf("SetBreakpoints list = %+v, want empty", set)
		}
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
	ctrl.StartDebug(src)
	waitUntil(t, 2*time.Second, "launch", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	return ctrl
}

// await receives from ch or fails the test.
func await(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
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
		if strings.Contains(l, "is running") || strings.HasPrefix(l, "[annotation] ") {
			t.Errorf("logged %q", l)
		}
	}
}

// A replay refuses an insert while the program runs; every later stop retries
// until it is accepted.
func TestAnnotationRefusedWhileRunningIsKept(t *testing.T) {
	dbg, refuse, accepted := refusingEngine()
	refuse.Store(true)
	ctrl := launch(t, dbg, "nop\nnop # ASSERT $rax == 1\n")
	waitUntil(t, 2*time.Second, "refused", func() bool { return setCount(dbg) == 1 })
	stopAt(t, ctrl, dbg, 1)
	waitUntil(t, 2*time.Second, "refused again", func() bool { return setCount(dbg) == 2 })

	refuse.Store(false)
	stopAt(t, ctrl, dbg, 1)
	waitUntil(t, 2*time.Second, "accepted", func() bool { return accepted.Load() == 1 })
	if got, _ := dbg.lastBreakpoints(); !slices.Equal(bpLines(got), []int{2}) {
		t.Errorf("breakpoints = %+v", got)
	}
	stopAt(t, ctrl, dbg, 1)
	ctrl.Close()
	if n := setCount(dbg); n != 3 {
		t.Errorf("SetBreakpoints calls = %d, want no retry once accepted", n)
	}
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
	if got, _ := dbg.lastBreakpoints(); !slices.Equal(bpLines(got), []int{2}) {
		t.Errorf("breakpoints = %+v", got)
	}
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
	ctrl := launch(t, dbg, "nop # ASSERT $rax == 1\n")
	await(t, entered, "the sync")
	stopAt(t, ctrl, dbg, 1)
	close(release)
	waitUntil(t, 2*time.Second, "retry", func() bool { return calls.Load() == 2 })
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
	ctrl := launch(t, dbg, "nop # ASSERT $rax == 1\n")
	waitUntil(t, 2*time.Second, "refused", func() bool { return calls.Load() == 1 })
	stopAt(t, ctrl, dbg, 1)
	await(t, entered, "the sync")
	ctrl.StepDebug("continue")
	time.Sleep(50 * time.Millisecond)
	if n := dbg.countCalls("continue"); n != 0 {
		t.Errorf("continued before the retry finished")
	}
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
		if at := slices.Index(calls, want); at < 0 || at > slices.Index(calls, "continue") {
			t.Fatalf("round %d: calls = %q, want %s before continue", i, calls, want)
		}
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
		if at := slices.Index(calls, want); at < 0 || at > slices.Index(calls, "continue") {
			t.Fatalf("round %d: calls = %q, want %s before continue", i, calls, want)
		}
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
		if at := slices.Index(calls, want); at < 0 || at > slices.Index(calls, "continue") {
			t.Fatalf("round %d: calls = %q, want %s before continue", i, calls, want)
		}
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
	if n := dbg.countCalls("continue"); n != 0 {
		t.Errorf("continue calls = %d after Stop", n)
	}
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
	if got := logsWith(ctrl, "[watch] added "); len(got) != 2 {
		t.Errorf("added = %q", got)
	}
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
	if got := dbg.addrSets[len(dbg.addrSets)-1]; !slices.Equal(got, []uint64{0x401000}) {
		t.Errorf("address breakpoints = %#x", got)
	}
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
		if !slices.Equal(got.problems, want) || len(got.breakpoints)+len(got.watches)+len(got.asserts) != 0 {
			t.Errorf("%s: problems %q, breakpoints %v, watches %v", src, got.problems, got.breakpoints, got.watches)
		}
	}
	for _, src := range []string{
		"ASSERT $rax == 1", "ASSERT $rax != 1", "ASSERT $rax <= 1", "ASSERT $rax >= 1",
		"ASSERT $rax << 2 == 8", "ASSERT $al == '='", `ASSERT $al != '\''`, "ASSERT -1 == $rax",
		"ASSERT $rax - -1 == 2", "ASSERT *(int*)&counter == 3", `ASSERT $_streq((char*)$rsi, "a=b++")`,
		"ASSERT $_shellx == 1", "LOG a = {$rax}", "LOG i++ $_shell {$al}", "WATCH counter", "WATCH *(long*)$rsp",
	} {
		got := compileAnnotations("; "+src+"\n", "/x/main.asm", "nasm")
		if len(got.problems) != 0 || len(got.breakpoints)+len(got.watches) != 1 {
			t.Errorf("%s: problems %q", src, got.problems)
		}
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
	if dbg.startCalls.Load() != 1 || len(logsWith(ctrl, "[annotation] ")) != 1 {
		t.Errorf("start calls %d, annotation lines %q", dbg.startCalls.Load(), logsWith(ctrl, "[annotation] "))
	}
}
