package app

import (
	"context"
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
	"github.com/arthurdm10/ayra-ide/internal/pty"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

type fakeBackend struct {
	kind      toolchain.Kind
	available bool
	baseDir   string

	mu           sync.Mutex
	buildFn      func(ctx context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error)
	createdDirs  []string
	buildCounter int
	lastReq      toolchain.BuildRequest
}

func (b *fakeBackend) Kind() toolchain.Kind { return b.kind }
func (b *fakeBackend) Available() bool      { return b.available }

func (b *fakeBackend) getLastReq() toolchain.BuildRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return toolchain.BuildRequest{
		Source:       b.lastReq.Source,
		SourcePath:   b.lastReq.SourcePath,
		WorkDir:      b.lastReq.WorkDir,
		IncludePaths: slices.Clone(b.lastReq.IncludePaths),
		ExtraAsm:     slices.Clone(b.lastReq.ExtraAsm),
		ExtraLink:    slices.Clone(b.lastReq.ExtraLink),
		LinkLibc:     b.lastReq.LinkLibc,
		Machine:      b.lastReq.Machine,
	}
}

func (b *fakeBackend) Build(ctx context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	b.mu.Lock()
	b.buildCounter++
	b.lastReq = toolchain.BuildRequest{
		Source:       req.Source,
		SourcePath:   req.SourcePath,
		WorkDir:      req.WorkDir,
		IncludePaths: slices.Clone(req.IncludePaths),
		ExtraAsm:     slices.Clone(req.ExtraAsm),
		ExtraLink:    slices.Clone(req.ExtraLink),
		LinkLibc:     req.LinkLibc,
		Machine:      req.Machine,
	}
	fn := b.buildFn
	baseDir := b.baseDir
	b.mu.Unlock()

	if fn != nil {
		return fn(ctx, req)
	}

	workDir, err := os.MkdirTemp(baseDir, "ayra-ide-fake-build-*")
	if err != nil {
		return nil, err
	}
	srcPath := filepath.Join(workDir, "main.s")
	binPath := filepath.Join(workDir, "prog")
	if err := os.WriteFile(srcPath, []byte(req.Source), 0o600); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, err
	}

	b.mu.Lock()
	b.createdDirs = append(b.createdDirs, workDir)
	b.mu.Unlock()

	return &toolchain.BuildResult{
		Assembler:  b.kind,
		WorkDir:    workDir,
		SourcePath: srcPath,
		BinaryPath: binPath,
		BinarySize: 4096,
		BuildTime:  12 * time.Millisecond,
	}, nil
}

func (b *fakeBackend) lastWorkDir() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.createdDirs) == 0 {
		return ""
	}
	return b.createdDirs[len(b.createdDirs)-1]
}

type fakeDebugEngine struct {
	available   bool
	startErr    error
	startEvents []debug.Event // queued on every new session channel
	startGate   chan struct{} // when non-nil, Start blocks until it is closed
	// holdOnStop makes Stop detach the session channel without closing it, so
	// a test can still deliver events from the old session (events GDB had
	// already queued) after the controller moved on.
	holdOnStop     bool
	held           []chan debug.Event
	execErr        error        // returned by StepInstruction/NextInstruction/Continue
	contFn         func() error // when non-nil, replaces Continue's behavior
	setBPErr       error        // returned by SetBreakpoints
	setBPFn        func([]debug.Breakpoint) error
	watchGate      chan struct{} // when non-nil, AddWatchpoint blocks until it is closed
	watchEntered   chan struct{} // when non-nil, receives as AddWatchpoint is entered
	watchFn        func(debug.WatchpointSpec) error
	addrSets       [][]uint64
	watchCalls     int
	setAddrBPErr   error // returned by SetAddressBreakpoints
	setAddrBPFn    func([]uint64) error
	readMemRangeFn func(addr uint64, length int) (debug.MemoryRegion, error)
	evalFn         func(expr string) (uint64, error) // when non-nil, replaces EvalAddress
	atFn           func(addr uint64) []debug.Breakpoint
	watchpoints    []debug.Watchpoint
	nextWatchID    int

	mu            sync.Mutex
	lastSpec      debug.LaunchSpec
	startDeadline time.Time // of the context Start received
	calls         []string  // ordered: "start-returned", "stop", "si", "ni", "continue", "interrupt"
	bpSets        [][]debug.Breakpoint
	srcFile       string // the default fakeBackend's source path for the current session
	ch            chan debug.Event
	startCalls    atomic.Int32
	stopCalls     atomic.Int32
}

func stoppedAt(snap debug.Snapshot) []debug.Event {
	return []debug.Event{{Kind: debug.EventStopped, Snapshot: snap}}
}

func (e *fakeDebugEngine) getLastSpec() debug.LaunchSpec {
	e.mu.Lock()
	defer e.mu.Unlock()
	return debug.LaunchSpec{
		BinaryPath:  e.lastSpec.BinaryPath,
		Breakpoints: slices.Clone(e.lastSpec.Breakpoints),
		Args:        slices.Clone(e.lastSpec.Args),
		WorkDir:     e.lastSpec.WorkDir,
		TTY:         e.lastSpec.TTY,
		Syntax:      e.lastSpec.Syntax,
		StopAtMain:  e.lastSpec.StopAtMain,
		ReplayTrace: e.lastSpec.ReplayTrace,
		Machine:     e.lastSpec.Machine,
	}
}

func (e *fakeDebugEngine) record(call string) {
	e.mu.Lock()
	e.calls = append(e.calls, call)
	e.mu.Unlock()
}

func (e *fakeDebugEngine) getCalls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.calls)
}

func (e *fakeDebugEngine) countCalls(call string) int {
	n := 0
	for _, c := range e.getCalls() {
		if c == call {
			n++
		}
	}
	return n
}

// lastBreakpoints returns the set passed to the latest SetBreakpoints call
// and how many calls were made.
func (e *fakeDebugEngine) lastBreakpoints() ([]debug.Breakpoint, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bpSets) == 0 {
		return nil, 0
	}
	return slices.Clone(e.bpSets[len(e.bpSets)-1]), len(e.bpSets)
}

// withSource gives a stop that has a line but no file the session's source
// file, as GDB would. Tests can then write stops as {Line: N} even though the
// build directory is only known once the session started.
func (e *fakeDebugEngine) withSource(ev debug.Event) debug.Event {
	if ev.Kind == debug.EventStopped && ev.Snapshot.File == "" && ev.Snapshot.Line > 0 {
		ev.Snapshot.File = e.srcFile
	}
	return ev
}

// send delivers ev on the current session channel; it is a no-op once the
// session ended, like a real engine whose worker has gone.
func (e *fakeDebugEngine) send(ev debug.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ch != nil {
		e.ch <- e.withSource(ev)
	}
}

// closeEvents ends the current session channel (at most once per session).
func (e *fakeDebugEngine) closeEvents() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ch != nil {
		close(e.ch)
		e.ch = nil
	}
}

func (e *fakeDebugEngine) Available() bool { return e.available }

func (e *fakeDebugEngine) Start(ctx context.Context, spec debug.LaunchSpec) (<-chan debug.Event, error) {
	e.mu.Lock()
	e.startDeadline, _ = ctx.Deadline()
	e.lastSpec = debug.LaunchSpec{
		BinaryPath:  spec.BinaryPath,
		Breakpoints: slices.Clone(spec.Breakpoints),
		Args:        slices.Clone(spec.Args),
		WorkDir:     spec.WorkDir,
		TTY:         spec.TTY,
		Syntax:      spec.Syntax,
		StopAtMain:  spec.StopAtMain,
		ReplayTrace: spec.ReplayTrace,
		Machine:     spec.Machine,
	}
	e.mu.Unlock()
	e.startCalls.Add(1) // after lastSpec, which tests read once they see the call
	if e.startGate != nil {
		<-e.startGate
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, "start-returned")
	if e.startErr != nil {
		return nil, e.startErr
	}
	if e.ch != nil {
		close(e.ch) // a real engine stops the previous session
	}
	e.srcFile = filepath.Join(filepath.Dir(spec.BinaryPath), "main.s")
	ch := make(chan debug.Event, 64)
	for _, ev := range e.startEvents {
		ch <- e.withSource(ev)
	}
	e.ch = ch
	return ch, nil
}

func (e *fakeDebugEngine) StepInstruction() error {
	e.record("si")
	return e.execErr
}

func (e *fakeDebugEngine) NextInstruction() error {
	e.record("ni")
	return e.execErr
}

func (e *fakeDebugEngine) Continue() error {
	e.record("continue")
	if e.contFn != nil {
		return e.contFn()
	}
	return e.execErr
}

func (e *fakeDebugEngine) Interrupt() error {
	e.record("interrupt")
	return nil
}

func (e *fakeDebugEngine) ReadMemory(_ uint64, _ int) ([]byte, error) {
	return nil, nil
}

func (e *fakeDebugEngine) ReadMemoryRange(addr uint64, length int) (debug.MemoryRegion, error) {
	e.mu.Lock()
	fn := e.readMemRangeFn
	e.mu.Unlock()
	if fn != nil {
		return fn(addr, length)
	}
	return debug.MemoryRegion{Address: addr, Data: make([]byte, length), Valid: make([]bool, length)}, nil
}

func (e *fakeDebugEngine) EvalAddress(expr string) (uint64, error) {
	e.mu.Lock()
	fn := e.evalFn
	e.mu.Unlock()
	if fn != nil {
		return fn(expr)
	}
	return 0, nil
}

func (e *fakeDebugEngine) CheckExpr(expr string) error {
	_, err := e.EvalAddress(expr)
	return err
}

func (e *fakeDebugEngine) SetBreakpoints(bps []debug.Breakpoint) error {
	e.mu.Lock()
	e.bpSets = append(e.bpSets, slices.Clone(bps))
	fn := e.setBPFn
	e.mu.Unlock()
	if fn != nil {
		return fn(bps)
	}
	return e.setBPErr
}

func (e *fakeDebugEngine) BreakpointsAt(addr uint64) []debug.Breakpoint {
	if e.atFn == nil {
		return nil
	}
	return e.atFn(addr)
}

func (e *fakeDebugEngine) SetAddressBreakpoints(addrs []uint64) error {
	e.mu.Lock()
	e.addrSets = append(e.addrSets, slices.Clone(addrs))
	err := e.setAddrBPErr
	e.setAddrBPErr = nil
	fn := e.setAddrBPFn
	e.calls = append(e.calls, "set-addr-bp")
	e.mu.Unlock()
	if fn != nil {
		return fn(addrs)
	}
	return err
}
func (e *fakeDebugEngine) SetDisassemblyFlavor(string) error { return nil }
func (e *fakeDebugEngine) WriteRegister(name string, value uint64) error {
	e.mu.Lock()
	e.calls = append(e.calls, fmt.Sprintf("write-reg:%s=0x%x", name, value))
	err := e.execErr
	e.mu.Unlock()
	return err
}
func (e *fakeDebugEngine) ToggleFlag(name string) error {
	e.mu.Lock()
	e.calls = append(e.calls, "toggle-flag:"+name)
	err := e.execErr
	e.mu.Unlock()
	return err
}
func (e *fakeDebugEngine) WriteMemory(addr uint64, data []byte) error {
	e.mu.Lock()
	e.calls = append(e.calls, fmt.Sprintf("write-mem:0x%x:%x", addr, data))
	err := e.execErr
	e.mu.Unlock()
	return err
}
func (e *fakeDebugEngine) SetNextInstruction(addr uint64) error {
	e.mu.Lock()
	e.calls = append(e.calls, fmt.Sprintf("set-pc:0x%x", addr))
	err := e.execErr
	e.mu.Unlock()
	return err
}
func (e *fakeDebugEngine) WriteSIMDLane(reg, format string, lane int, value string) error {
	e.mu.Lock()
	e.calls = append(e.calls, fmt.Sprintf("write-simd:%s.%s[%d]=%s", reg, format, lane, value))
	err := e.execErr
	e.mu.Unlock()
	return err
}
func (e *fakeDebugEngine) AddWatchpoint(spec debug.WatchpointSpec) (debug.Watchpoint, error) {
	if e.watchEntered != nil {
		e.watchEntered <- struct{}{}
	}
	if e.watchGate != nil {
		<-e.watchGate
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.watchCalls++
	if e.watchFn != nil {
		if err := e.watchFn(spec); err != nil {
			return debug.Watchpoint{}, err
		}
	}
	if len(e.watchpoints) >= debug.MaxHardwareWatchpoints {
		return debug.Watchpoint{}, fmt.Errorf("%w (%d/%d)", debug.ErrWatchpointLimit, len(e.watchpoints), debug.MaxHardwareWatchpoints)
	}
	e.nextWatchID++
	wp := debug.Watchpoint{ID: e.nextWatchID, Spec: spec, Wrapped: fmt.Sprintf("*(unsigned long*)&(%s)", spec.Expr)}
	e.watchpoints = append(e.watchpoints, wp)
	return wp, nil
}
func (e *fakeDebugEngine) RemoveWatchpoint(id int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	idx := slices.IndexFunc(e.watchpoints, func(w debug.Watchpoint) bool { return w.ID == id })
	if idx < 0 {
		return errors.New("not found")
	}
	e.watchpoints = slices.Delete(e.watchpoints, idx, idx+1)
	return nil
}
func (e *fakeDebugEngine) Watchpoints() []debug.Watchpoint {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.watchpoints)
}
func (e *fakeDebugEngine) SetSyscallCatch(enabled bool) error {
	e.record(fmt.Sprintf("syscall-catch:%v", enabled))
	return nil
}
func (e *fakeDebugEngine) ContinueUntilSyscall() error {
	e.record("continue-to-syscall")
	return nil
}
func (e *fakeDebugEngine) ContinueUntilExit() error {
	e.record("continue-to-exit")
	return nil
}
func (e *fakeDebugEngine) ContinueUntilCall() error {
	e.record("continue-to-call")
	return nil
}
func (e *fakeDebugEngine) SetRecording(enabled bool) error {
	e.record(fmt.Sprintf("record:%v", enabled))
	return e.execErr
}
func (e *fakeDebugEngine) ReverseStepInstruction() error {
	e.record("rsi")
	return e.execErr
}
func (e *fakeDebugEngine) ReverseNextInstruction() error {
	e.record("rni")
	return e.execErr
}
func (e *fakeDebugEngine) ReverseContinue() error {
	e.record("rcontinue")
	return e.execErr
}
func (e *fakeDebugEngine) StepOut() error {
	e.record("stepout")
	return e.execErr
}
func (e *fakeDebugEngine) RunToLocation(bp debug.Breakpoint) error {
	e.record(fmt.Sprintf("run-to:%d", bp.Line))
	return e.execErr
}
func (e *fakeDebugEngine) RunToAddress(uint64) error {
	e.record("run-to-addr")
	return e.execErr
}
func (e *fakeDebugEngine) EvalConsole(string) error {
	e.record("eval-console")
	return nil
}

func (e *fakeDebugEngine) Stop() {
	e.stopCalls.Add(1)
	e.record("stop")
	e.mu.Lock()
	hold := e.holdOnStop && e.ch != nil
	if hold {
		e.held = append(e.held, e.ch)
		e.ch = nil
	}
	e.mu.Unlock()
	if !hold {
		e.closeEvents()
	}
}

// heldSession returns the i-th session channel detached by Stop.
func (e *fakeDebugEngine) heldSession(t *testing.T, i int) chan debug.Event {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	require.Less(t, i, len(e.held), "held sessions = %d, want > %d", len(e.held), i)
	return e.held[i]
}

// deliverStale sends evs on an old session channel and returns once the
// controller has fully processed them: a trailing sentinel is sent last and
// the consumer handles events in order, so an empty buffer means everything
// before the sentinel is done.
func deliverStale(t *testing.T, ch chan debug.Event, evs ...debug.Event) {
	t.Helper()
	for _, ev := range append(evs, debug.Event{Kind: debug.EventOutput, Text: "stale sentinel\n"}) {
		ch <- ev
	}
	waitUntil(t, 2*time.Second, "stale events consumed", func() bool { return len(ch) == 0 })
}

// staleEvents ends with a stop so that, if one leaked through, the state
// visibly changes rather than being reset by the exit.
var staleEvents = []debug.Event{
	{Kind: debug.EventOutput, Text: "stale output\n"},
	{Kind: debug.EventRunning},
	{Kind: debug.EventExited, ExitCode: 7},
	{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 99, RIP: 0x409999}},
}

func hasLogContaining(logs []string, sub string) bool {
	return slices.ContainsFunc(logs, func(ln string) bool { return strings.Contains(ln, sub) })
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	require.FailNow(t, fmt.Sprintf("timed out waiting for %s", desc))
}

// waitRemoved waits until dir is gone: a build is removed only after the exit
// that ends its session was published.
func waitRemoved(t *testing.T, dir string) {
	t.Helper()
	waitUntil(t, 2*time.Second, "removal of "+dir, func() bool {
		_, err := os.Stat(dir)
		return errors.Is(err, os.ErrNotExist)
	})
}

func TestControllerConfigUpdateAndPersistence(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	themesDir := filepath.Join(tmp, "themes")

	var invalidations atomic.Int32
	ctrl := NewController(
		config.DefaultConfig(),
		cfgPath,
		themesDir,
		[]toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}},
		&fakeDebugEngine{available: true},
		func() { invalidations.Add(1) },
	)
	defer ctrl.Close()

	require.Equal(t, themesDir, ctrl.ThemesDir())

	ctrl.UpdateConfig(func(cfg *config.Config) {
		cfg.Theme = "gruvbox-dark"
		cfg.ThemeOverrides = map[string]string{"bg": "#111111"}
		cfg.SetFont(config.SectionConsole, config.FontConfig{
			Family:     "JetBrains Mono",
			Size:       16.0,
			LineHeight: 1.5,
		})
	})

	snap := ctrl.Snapshot()
	require.Equal(t, "gruvbox-dark", snap.Config.Theme, "Snapshot().Config.Theme")
	gotConsole := snap.Config.FontFor(config.SectionConsole)
	wantConsole := config.FontConfig{Family: "JetBrains Mono", Size: 16.0, LineHeight: 1.5}
	require.Equal(t, wantConsole, gotConsole, "Snapshot().Config.FontFor(SectionConsole)")
	require.Equal(t, uint64(1), snap.ConfigVersion, "Snapshot().ConfigVersion")
	require.NotZero(t, invalidations.Load(), "expected invalidate callback to be invoked on UpdateConfig")

	// Mutating the snapshot must not affect live controller state.
	snap.Config.ThemeOverrides["bg"] = "#ffffff"
	require.Equal(t, "#111111", ctrl.Snapshot().Config.ThemeOverrides["bg"], "Snapshot().Config.ThemeOverrides was not deep-copied")

	loaded, warnings, err := config.Load(cfgPath)
	require.NoError(t, err, "config.Load(%q) error", cfgPath)
	require.Empty(t, warnings, "config.Load(%q) warnings = %v, want none", cfgPath, warnings)
	require.Equal(t, "gruvbox-dark", loaded.Theme, "persisted Theme")
	require.Equal(t, wantConsole, loaded.FontFor(config.SectionConsole), "persisted Console font")
}

func TestControllerBreakpointsAndRegisterFormat(t *testing.T) {
	tmp := t.TempDir()
	gas := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	nasm := &fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: tmp}

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{gas, nasm},
		nil,
		nil,
	)
	defer ctrl.Close()

	// Negative lines must be ignored.
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, -1)
	require.False(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, -1), "HasBreakpoint(-1) = true, want false")
	require.Empty(t, ctrl.Snapshot().Breakpoints)

	// Toggle 0-based line 4 -> 1-based line 5.
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	require.True(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 4), "HasBreakpoint(4) = false, want true")
	got := ctrl.Snapshot().Breakpoints
	require.Equal(t, []int{5}, got, "Breakpoints = %v, want [5]", got)

	// Adding 0-based line 1 -> sorted [2, 5].
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1)
	got = ctrl.Snapshot().Breakpoints
	require.Equal(t, []int{2, 5}, got, "Breakpoints = %v, want [2 5]", got)

	// Toggling line 4 again removes 5.
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	require.False(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 4), "HasBreakpoint(4) = true after second toggle, want false")
	got = ctrl.Snapshot().Breakpoints
	require.Equal(t, []int{2}, got, "Breakpoints = %v, want [2]", got)

	// Register decimal toggle.
	require.Equal(t, RegFmtHex, ctrl.Snapshot().RegisterFormat, "initial RegisterFormat = %v, want RegFmtHex", ctrl.Snapshot().RegisterFormat)
	ctrl.CycleRegisterFormat()
	require.Equal(t, RegFmtDec, ctrl.Snapshot().RegisterFormat, "RegisterFormat = %v after cycle, want RegFmtDec", ctrl.Snapshot().RegisterFormat)
	ctrl.SetRegisterFormat(RegFmtHex)
	require.Equal(t, RegFmtHex, ctrl.Snapshot().RegisterFormat, "RegisterFormat = %v after reset, want RegFmtHex", ctrl.Snapshot().RegisterFormat)

	// Logs cap at 400 lines and ClearLogs empties them.
	many := make([]string, 450)
	for i := range many {
		many[i] = fmt.Sprintf("line-%d", i)
	}
	ctrl.AppendLog(many...)
	logs := ctrl.Snapshot().Logs
	require.Len(t, logs, 400)
	require.Equal(t, "line-50", logs[0], "Logs ring buffer boundaries")
	require.Equal(t, "line-449", logs[399], "Logs ring buffer boundaries")

	ctrl.ClearLogs()
	require.Empty(t, ctrl.Snapshot().Logs, "Logs after ClearLogs")

	// CycleAssembler switches between GAS and NASM.
	require.Equal(t, toolchain.KindGAS, ctrl.Snapshot().Assembler, "initial Assembler")
	next, ok := ctrl.CycleAssembler()
	require.True(t, ok, "CycleAssembler() = (%q, %v), want (%q, true)", next, ok, toolchain.KindNASM)
	require.Equal(t, toolchain.KindNASM, next, "CycleAssembler() = (%q, %v), want (%q, true)", next, ok, toolchain.KindNASM)
	require.Equal(t, toolchain.KindNASM, ctrl.Snapshot().Assembler, "Assembler after cycle")
}

func TestControllerStartDebugIntelSyntax(t *testing.T) {
	backend := &fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: t.TempDir()}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, func() {})
	defer ctrl.Close()

	ctrl.StartDebug("mov rax, 1\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	got := dbg.getLastSpec().Syntax
	require.Equal(t, "intel", got, "LaunchSpec.Syntax = %q, want intel", got)
}

// startStoppedSession starts a debug session on a fresh controller and waits
// for the initial stop.
func startStoppedSession(t *testing.T, dbg *fakeDebugEngine) (*Controller, *fakeBackend) {
	t.Helper()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(ctrl.Close)
	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "StartDebug ready", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	return ctrl, backend
}

func TestDebugStateMachine(t *testing.T) {
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	dbg := &fakeDebugEngine{available: true}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "session started", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStarting && dbg.startCalls.Load() == 1
	})
	waitUntil(t, 2*time.Second, "events channel ready", func() bool { return dbg.countCalls("start-returned") == 1 })

	// 1. Entry stop.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 4, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.ActiveLine == 4
	})

	// 2. Continue, then the engine reports running.
	ctrl.StepDebug("continue")
	got := ctrl.Snapshot().DebugState
	require.Equal(t, DebugRunning, got, "DebugState right after StepDebug(continue) = %v, want DebugRunning", got)
	dbg.send(debug.Event{Kind: debug.EventRunning})
	waitUntil(t, 2*time.Second, "continue reached engine", func() bool { return dbg.countCalls("continue") == 1 })
	waitUntil(t, 2*time.Second, "Running status", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugRunning && s.StatusText == "Running…"
	})
	require.Zero(t, ctrl.Snapshot().ActiveLine, "ActiveLine while running (the old stop line is stale)")

	// 3. Steps are dropped while running.
	ctrl.StepDebug("si")

	// 4. Interrupt reaches the engine.
	ctrl.InterruptDebug()
	waitUntil(t, 2*time.Second, "interrupt call", func() bool { return dbg.countCalls("interrupt") == 1 })
	n := dbg.countCalls("si")
	require.Equal(t, 0, n, "si reached the engine %d times while running, want 0", n)

	// 5. Interrupt stop.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 6, RIP: 0x40100a, Signal: "SIGINT"}})
	waitUntil(t, 2*time.Second, "interrupted stop", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.ActiveLine == 6
	})
	st := ctrl.Snapshot().StatusText
	require.True(t, strings.HasPrefix(st, "Interrupted @ line 6"), "StatusText = %q, want prefix %q", st, "Interrupted @ line 6")

	// 6. Exit.
	buildDir := backend.lastWorkDir()
	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 3})
	waitUntil(t, 2*time.Second, "exit logged", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugIdle && slices.Contains(s.Logs, "[debug] exited with code 3")
	})
	snap := ctrl.Snapshot()
	require.Equal(t, "Process exited (3)", snap.StatusText, "after exit")
	require.Equal(t, statusOk, snap.StatusKind, "after exit")
	require.Equal(t, 0, snap.ActiveLine, "after exit")
	waitRemoved(t, buildDir)
}

func TestDebugChannelClosedWithoutExit(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 2})}
	ctrl, backend := startStoppedSession(t, dbg)
	buildDir := backend.lastWorkDir()

	dbg.closeEvents()
	waitUntil(t, 2*time.Second, "termination logged", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugIdle && slices.Contains(s.Logs, "[debug] debugger terminated unexpectedly")
	})
	snap := ctrl.Snapshot()
	require.Equal(t, statusErr, snap.StatusKind)
	require.Equal(t, "Debugger terminated", snap.StatusText)
	_, err := os.Stat(buildDir)
	require.ErrorIs(t, err, os.ErrNotExist, "build WorkDir %q not removed", buildDir)
}

func TestStopDuringStarting(t *testing.T) {
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	gate := make(chan struct{})
	dbg := &fakeDebugEngine{available: true, startGate: gate, holdOnStop: true}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "Start entered", func() bool { return dbg.startCalls.Load() == 1 })
	got := ctrl.Snapshot().DebugState
	require.Equal(t, DebugStarting, got, "DebugState while starting = %v, want DebugStarting", got)

	ctrl.StopDebug()
	close(gate)
	waitUntil(t, 2*time.Second, "start goroutine finished", func() bool { return !ctrl.Snapshot().Busy })

	calls := dbg.getCalls()
	ret := slices.Index(calls, "start-returned")
	require.GreaterOrEqual(t, ret, 0, "calls = %v, want a stop after start-returned (no leaked session)", calls)
	require.Contains(t, calls[ret+1:], "stop", "calls = %v, want a stop after start-returned (no leaked session)", calls)

	// The superseded session's channel must have no consumer: an event sent
	// on it stays unread and changes nothing.
	stale := dbg.heldSession(t, 0)
	stale <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 9}}
	time.Sleep(100 * time.Millisecond)
	n := len(stale)
	require.Equal(t, 1, n, "stale session channel has %d queued events, want 1 (no consumer may read it)", n)
	snap := ctrl.Snapshot()
	require.Equal(t, DebugIdle, snap.DebugState, "after stop during start")
	require.Equal(t, 0, snap.ActiveLine, "after stop during start")
}

func TestStaleSessionEventsIgnored(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, holdOnStop: true, startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000})}
	ctrl, backend := startStoppedSession(t, dbg)

	// Phase 1: after StopDebug, events still queued by the old session are dropped.
	ctrl.StopDebug()
	old := dbg.heldSession(t, 0)
	deliverStale(t, old, staleEvents...)
	snap := ctrl.Snapshot()
	assert.Equal(t, DebugIdle, snap.DebugState, "after stale events")
	assert.Equal(t, 0, snap.ActiveLine, "after stale events")
	assert.Zero(t, snap.Debug.RIP, "after stale events")
	assert.Equal(t, statusIdle, snap.StatusKind)
	assert.Equal(t, "Debug stopped", snap.StatusText)
	if assert.False(t, hasLogContaining(snap.Logs, "stale"), "stale session events were logged: %v", snap.Logs) {
		assert.False(t, hasLogContaining(snap.Logs, "exited with code 7"), "stale session events were logged: %v", snap.Logs)
	}

	// Phase 2: a new session is running; the old session's events must not touch it.
	dbg.startEvents = stoppedAt(debug.Snapshot{Line: 5, RIP: 0x401010})
	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "new session stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && s.ActiveLine == 5
	})
	newDir := backend.lastWorkDir()
	deliverStale(t, old, staleEvents...)
	snap = ctrl.Snapshot()
	assert.Equal(t, DebugStopped, snap.DebugState, "new session after stale events")
	assert.Equal(t, 5, snap.ActiveLine, "new session after stale events")
	assert.Equal(t, uint64(0x401010), snap.Debug.RIP, "new session after stale events")
	assert.Equal(t, "Paused @ line 5 (RIP 0x401010)", snap.StatusText, "StatusText = %q, want the new session's pause", snap.StatusText)
	if assert.False(t, hasLogContaining(snap.Logs, "stale"), "stale session events were logged: %v", snap.Logs) {
		assert.False(t, hasLogContaining(snap.Logs, "exited with code 7"), "stale session events were logged: %v", snap.Logs)
	}
	_, err := os.Stat(newDir)
	assert.NoError(t, err, "new session build dir %q removed by a stale exit", newDir)
}

func TestRestartDebug(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _ := startStoppedSession(t, dbg)

	ctrl.RestartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "restarted session stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && dbg.startCalls.Load() == 2
	})
	calls := dbg.getCalls()
	first := slices.Index(calls, "start-returned")
	last := slices.Index(calls[first+1:], "start-returned") + first + 1
	require.Contains(t, calls[first:last], "stop", "calls = %v, want stop between the two starts", calls)
}

func TestRestartDebugWhileStartingLogsIgnored(t *testing.T) {
	gate := make(chan struct{})
	dbg := &fakeDebugEngine{available: true, startGate: gate, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(ctrl.Close)

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "Start entered", func() bool { return dbg.startCalls.Load() == 1 })
	ctrl.RestartDebug("nop\n", activeTab(ctrl))
	assert.True(t, hasLogContaining(ctrl.Snapshot().Logs, "[debug] restart ignored while busy"), "logs = %v, want the dropped restart reported", ctrl.Snapshot().Logs)
	got := ctrl.Snapshot().DebugState
	assert.Equal(t, DebugIdle, got, "DebugState = %v, want idle after the stop", got)
	close(gate)
	waitUntil(t, 2*time.Second, "aborted launch released busy", func() bool { return !ctrl.Snapshot().Busy })
}

func TestDebugOutputEventLogged(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _ := startStoppedSession(t, dbg)

	dbg.send(debug.Event{Kind: debug.EventOutput, Text: "warning: x\n"})
	// GDB splits console text across records; lines are joined before logging.
	dbg.send(debug.Event{Kind: debug.EventOutput, Text: "\nProgram"})
	dbg.send(debug.Event{Kind: debug.EventOutput, Text: " stopped.\n"})
	waitUntil(t, 2*time.Second, "gdb output logged", func() bool {
		logs := ctrl.Snapshot().Logs
		return slices.Contains(logs, "[gdb] warning: x") && slices.Contains(logs, "[gdb] Program stopped.")
	})
}

func TestStepKeyRepeatDropped(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _ := startStoppedSession(t, dbg)

	ctrl.StepDebug("si")
	ctrl.StepDebug("si")
	ctrl.StepDebug("si")
	waitUntil(t, 2*time.Second, "si reached engine", func() bool { return dbg.countCalls("si") >= 1 })
	time.Sleep(50 * time.Millisecond)
	n := dbg.countCalls("si")
	require.Equal(t, 1, n, "si calls = %d, want exactly 1", n)
}

func TestStepErrorRestoresStopped(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1}), execErr: errors.New("Cannot find bounds of current function")}
	ctrl, _ := startStoppedSession(t, dbg)

	ctrl.StepDebug("ni")
	waitUntil(t, 2*time.Second, "error logged and state restored", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && slices.Contains(s.Logs, "[debug] Cannot find bounds of current function")
	})
}

func TestControllerAsyncDebugFlowAndStop(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{
		available: true,
		startEvents: stoppedAt(debug.Snapshot{
			Line: 12,
			RIP:  0x401000,
			RSP:  0x7fffffffde00,
			Registers: []debug.RegisterEntry{
				{Name: "rax", Value: 0},
				{Name: "rip", Value: 0x401000},
			},
			Flags: []debug.FlagEntry{
				{Name: "ZF", Bit: 6, Set: false},
			},
			Stack: []debug.StackSlot{
				{Offset: 0, Address: 0x7fffffffde00, Value: 1},
			},
		}),
	}

	var invalidations atomic.Int32
	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{backend},
		dbg,
		func() { invalidations.Add(1) },
	)

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 11) // 1-based line 12
	ctrl.StartDebug("nop\n", activeTab(ctrl))

	waitUntil(t, 2*time.Second, "StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})

	snap := ctrl.Snapshot()
	require.Equal(t, 12, snap.ActiveLine)
	require.Equal(t, int64(4096), snap.BinarySize)
	require.Equal(t, uint64(0x401000), snap.Debug.RIP)
	wantBPs := []debug.Breakpoint{{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 12}}
	spec := dbg.getLastSpec()
	require.True(t, slices.Equal(spec.Breakpoints, wantBPs), "LaunchSpec.Breakpoints = %v, want %v", spec.Breakpoints, wantBPs)
	require.Empty(t, spec.Syntax, "LaunchSpec Syntax/StopAtMain = %q/%v, want \"\"/false", spec.Syntax, spec.StopAtMain)
	require.False(t, spec.StopAtMain, "LaunchSpec Syntax/StopAtMain = %q/%v, want \"\"/false", spec.Syntax, spec.StopAtMain)
	require.Equal(t, int32(1), dbg.startCalls.Load(), "startCalls")
	firstDir := backend.lastWorkDir()
	require.NotEmpty(t, firstDir, "expected fake backend to create a build WorkDir")
	_, err := os.Stat(firstDir)
	require.NoError(t, err, "expected WorkDir %q to stay alive while debugging", firstDir)

	// Verify deep copy of debug slices in Snapshot.
	snap.Debug.Registers[0].Value = 0xdeadbeef
	require.NotEqual(t, uint64(0xdeadbeef), ctrl.Snapshot().Debug.Registers[0].Value, "Snapshot().Debug.Registers was not deep-copied")

	// Step instruction ("si"): the stop arrives as an event.
	ctrl.StepDebug("si")
	waitUntil(t, 2*time.Second, "si reached engine", func() bool { return dbg.countCalls("si") == 1 })
	dbg.send(debug.Event{Kind: debug.EventRunning})
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 13, RIP: 0x401003}})
	waitUntil(t, 2*time.Second, "si stop", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.ActiveLine == 13
	})
	require.Equal(t, uint64(0x401003), ctrl.Snapshot().Debug.RIP, "Debug.RIP after si")

	// Next instruction ("ni").
	ctrl.StepDebug("ni")
	waitUntil(t, 2*time.Second, "ni reached engine", func() bool { return dbg.countCalls("ni") == 1 })
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 14, RIP: 0x401008}})
	waitUntil(t, 2*time.Second, "ni stop", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.ActiveLine == 14
	})

	// Continue to program exit.
	ctrl.StepDebug("continue")
	waitUntil(t, 2*time.Second, "continue reached engine", func() bool { return dbg.countCalls("continue") == 1 })
	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 15})
	waitUntil(t, 2*time.Second, "exit", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugIdle && slices.Contains(s.Logs, "[debug] exited with code 15")
	})
	snap = ctrl.Snapshot()
	require.Equal(t, 0, snap.ActiveLine, "after exit")
	require.Zero(t, snap.Debug.RIP, "after exit")
	waitRemoved(t, firstDir)

	// Start a second debug session and verify StopDebug cleans up WorkDir.
	stopsBefore := dbg.stopCalls.Load()
	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "second StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	secondDir := backend.lastWorkDir()
	require.NotEqual(t, firstDir, secondDir, "expected second StartDebug to create a new WorkDir")

	ctrl.StopDebug()
	require.Equal(t, DebugIdle, ctrl.Snapshot().DebugState, "expected DebugIdle after StopDebug")
	require.Greater(t, dbg.stopCalls.Load(), stopsBefore, "expected StopDebug() to call dbg.Stop()")
	_, err = os.Stat(secondDir)
	require.ErrorIs(t, err, os.ErrNotExist, "expected StopDebug() to remove tracked build WorkDir %q, err", secondDir)

	// Start a third debug session and verify Close() stops debugger and cleans up WorkDir.
	stopsBefore = dbg.stopCalls.Load()
	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "third StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	thirdDir := backend.lastWorkDir()

	ctrl.Close()
	ctrl.Close() // idempotent

	require.Greater(t, dbg.stopCalls.Load(), stopsBefore, "expected Close() to call dbg.Stop()")
	_, err = os.Stat(thirdDir)
	require.ErrorIs(t, err, os.ErrNotExist, "expected Close() to remove tracked build WorkDir %q, err", thirdDir)
	require.NotZero(t, invalidations.Load(), "expected invalidate callback to be called during debug lifecycle")
}

func TestControllerRunBuildAndExecCleansUpOnFailure(t *testing.T) {
	tmp := t.TempDir()
	var createdDir string
	backend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		baseDir:   tmp,
		buildFn: func(_ context.Context, _ toolchain.BuildRequest) (*toolchain.BuildResult, error) {
			dir, err := os.MkdirTemp(tmp, "run-fail-*")
			if err != nil {
				return nil, err
			}
			createdDir = dir
			return &toolchain.BuildResult{
				Assembler: toolchain.KindGAS,
				WorkDir:   dir,
				BuildLog:  "main.s:1: Error: invalid instruction\n",
			}, errors.New("assemble failed")
		},
	}

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{backend},
		nil,
		nil,
	)
	defer ctrl.Close()

	ctrl.RunBuildAndExec("bad_insn\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec build failure", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "err"
	})

	snap := ctrl.Snapshot()
	require.Equal(t, "err", snap.StatusKind)
	require.NotEmpty(t, createdDir, "expected fake build to create temp dir")
	_, err := os.Stat(createdDir)
	require.ErrorIs(t, err, os.ErrNotExist, "expected RunBuildAndExec to clean up WorkDir %q, err", createdDir)
}

func TestControllerRunBuildAndExecSuccess(t *testing.T) {
	tmp := t.TempDir()
	var createdDir string
	backend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		baseDir:   tmp,
		buildFn: func(_ context.Context, _ toolchain.BuildRequest) (*toolchain.BuildResult, error) {
			dir, err := os.MkdirTemp(tmp, "run-ok-*")
			if err != nil {
				return nil, err
			}
			createdDir = dir
			binPath := filepath.Join(dir, "prog")
			script := "#!/bin/sh\nprintf 'hello from bin\\n'\nexit 7\n"
			if err := os.WriteFile(binPath, []byte(script), 0o700); err != nil {
				_ = os.RemoveAll(dir)
				return nil, err
			}
			return &toolchain.BuildResult{
				Assembler:  toolchain.KindGAS,
				WorkDir:    dir,
				BinaryPath: binPath,
				BinarySize: 8192,
				BuildTime:  5 * time.Millisecond,
			}, nil
		},
	}

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{backend},
		nil,
		nil,
	)
	defer ctrl.Close()

	ctrl.RunBuildAndExec("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})

	snap := ctrl.Snapshot()
	require.Equal(t, int64(8192), snap.BinarySize)
	require.Equal(t, "ok", snap.StatusKind)
	require.Contains(t, snap.StatusText, "Exited 7", "StatusText = %q, want substring %q", snap.StatusText, "Exited 7")
	require.Contains(t, snap.Logs, "│ hello from bin", "expected stdout log line, logs")
	require.True(t, slices.ContainsFunc(snap.Logs, func(ln string) bool { return strings.Contains(ln, "exit code = 7") }), "expected exit code log line, logs = %v", snap.Logs)
	_, err := os.Stat(createdDir)
	require.ErrorIs(t, err, os.ErrNotExist, "expected RunBuildAndExec to clean up WorkDir %q, err", createdDir)
}

func TestControllerEmptyAndUnavailableBackendsAndDebugger(t *testing.T) {
	// Case 1: nil backends and nil debugger.
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	snap := ctrl.Snapshot()
	require.Equal(t, toolchain.KindGAS, snap.Assembler)
	require.Equal(t, []toolchain.Kind{toolchain.KindGAS}, snap.AssemblerList, "AssemblerList = %v, want [gas]", snap.AssemblerList)
	require.False(t, snap.DebugAvail, "DebugAvail = true with nil debugger, want false")
	kind, ok := ctrl.CycleAssembler()
	require.False(t, ok, "CycleAssembler() = (%q, %v), want (%q, false)", kind, ok, toolchain.KindGAS)
	require.Equal(t, toolchain.KindGAS, kind, "CycleAssembler() = (%q, %v), want (%q, false)", kind, ok, toolchain.KindGAS)

	ctrl.RunBuildAndExec("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec unavailable backend", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "err"
	})
	require.Contains(t, ctrl.Snapshot().StatusText, "unavailable", "StatusText = %q, want unavailable message", ctrl.Snapshot().StatusText)

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	nilSnap := ctrl.Snapshot()
	require.Equal(t, "err", nilSnap.StatusKind, "StartDebug with nil debugger")
	require.Equal(t, DebugIdle, nilSnap.DebugState, "StartDebug with nil debugger")

	// Case 2: unavailable backend and unavailable debugger.
	unavailBackend := &fakeBackend{kind: toolchain.KindNASM, available: false}
	unavailDbg := &fakeDebugEngine{available: false}
	ctrl2 := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{nil, unavailBackend},
		unavailDbg,
		nil,
	)
	defer ctrl2.Close()

	require.False(t, ctrl2.Snapshot().DebugAvail, "DebugAvail = true with unavailable debugger, want false")
	ctrl2.StartDebug("nop\n", activeTab(ctrl2))
	require.Zero(t, unavailDbg.startCalls.Load(), "Start calls on unavailable debugger")
	require.Equal(t, "err", ctrl2.Snapshot().StatusKind)
}

func TestControllerStaleStepInterruptedByStopDebug(t *testing.T) {
	inContinue := make(chan struct{})
	releaseContinue := make(chan struct{})
	dbg := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 10, RIP: 0x401000}),
		contFn: func() error {
			close(inContinue)
			<-releaseContinue
			return debug.ErrNotActive
		},
	}
	ctrl, _ := startStoppedSession(t, dbg)

	ctrl.StepDebug("continue")
	<-inContinue

	// Stop while StepDebug is still blocked in Continue; its late error must
	// not restore DebugStopped.
	ctrl.StopDebug()
	close(releaseContinue)
	waitUntil(t, 2*time.Second, "stale Continue error logged", func() bool {
		return slices.ContainsFunc(ctrl.Snapshot().Logs, func(ln string) bool { return strings.HasPrefix(ln, "[debug] "+debug.ErrNotActive.Error()) })
	})

	snap := ctrl.Snapshot()
	require.Equal(t, DebugIdle, snap.DebugState, "DebugState = %v, want DebugIdle after StopDebug", snap.DebugState)
	require.Equal(t, 0, snap.ActiveLine)
	require.Equal(t, "idle", snap.StatusKind)
	require.Equal(t, "Debug stopped", snap.StatusText)
	require.Zero(t, snap.Debug.RIP)
}

func TestControllerConcurrentUpdateConfigSnapshotAndClose(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")

	ctrl := NewController(
		config.DefaultConfig(),
		cfgPath,
		filepath.Join(tmp, "themes"),
		[]toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}},
		&fakeDebugEngine{available: true},
		nil,
	)

	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			themes := []string{"tokyo-night", "gruvbox-dark", "paper-light", "high-contrast-dark"}
			for j := range 15 {
				themeName := themes[(i+j)%len(themes)]
				ctrl.UpdateConfig(func(cfg *config.Config) {
					cfg.Theme = themeName
					cfg.Accessibility.UIScale = 1.0 + float32(j%5)*0.1
				})
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 30 {
				s := ctrl.Snapshot()
				_ = s.Config.Theme
				_ = s.ConfigVersion
			}
		})
	}

	time.Sleep(5 * time.Millisecond)
	ctrl.Close()
	wg.Wait()

	// UpdateConfig after Close must be ignored.
	versionAfterClose := ctrl.Snapshot().ConfigVersion
	ctrl.UpdateConfig(func(cfg *config.Config) {
		cfg.Theme = "should-not-apply"
	})
	require.Equal(t, versionAfterClose, ctrl.Snapshot().ConfigVersion, "ConfigVersion changed after Close")
	require.NotEqual(t, "should-not-apply", ctrl.Snapshot().Config.Theme, "UpdateConfig mutated state after Close")
}

func TestControllerUpdateConfigDeferredCoalescesBurst(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")

	ctrl := NewController(
		config.DefaultConfig(),
		cfgPath,
		filepath.Join(tmp, "themes"),
		nil,
		nil,
		nil,
	)

	for i := range 20 {
		scale := 1.0 + float32(i%5)*0.1
		ctrl.UpdateConfigDeferred(func(cfg *config.Config) {
			cfg.Accessibility.UIScale = scale
			cfg.Theme = "gruvbox-dark"
		})
	}
	ctrl.UpdateConfigDeferred(func(cfg *config.Config) {
		cfg.Accessibility.UIScale = 1.7
		cfg.Theme = "cvd-safe-dark"
	})

	ctrl.Close()

	saved, _, err := config.Load(cfgPath)
	require.NoError(t, err, "config.Load")
	assert.Equal(t, "cvd-safe-dark", saved.Theme, "persisted theme = %q, want cvd-safe-dark", saved.Theme)
	assert.GreaterOrEqual(t, saved.Accessibility.UIScale, float32(1.69), "persisted UIScale")
	assert.LessOrEqual(t, saved.Accessibility.UIScale, float32(1.71), "persisted UIScale")

	// UpdateConfigDeferred after Close must be ignored.
	versionAfterClose := ctrl.Snapshot().ConfigVersion
	ctrl.UpdateConfigDeferred(func(cfg *config.Config) {
		cfg.Theme = "should-not-apply"
	})
	require.Equal(t, versionAfterClose, ctrl.Snapshot().ConfigVersion, "ConfigVersion changed after Close")
}

func TestControllerWorkspaceFolderTabsAndSave(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "demo-proj")
	require.NoError(t, os.MkdirAll(filepath.Join(wsDir, "inc"), 0o755), "MkdirAll")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "main.asm"), []byte("; main entry\n"), 0o644), "WriteFile main.asm")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "inc", "defs.inc"), []byte("%define CODE 7\n"), 0o644), "WriteFile defs.inc")
	require.NoError(t, workspace.SaveProjectConfig(wsDir, workspace.ProjectConfig{
		Assembler:    "nasm",
		EntryFile:    "main.asm",
		IncludePaths: []string{"inc"},
		Args:         []string{"--flag", "1"},
	}), "SaveProjectConfig")
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	require.NoError(t, err, "EvalSymlinks")

	sessionPath := filepath.Join(tmp, "state", "session.json")
	var invalidations atomic.Int32
	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{
			&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp},
			&fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: tmp},
		},
		nil,
		func() { invalidations.Add(1) },
	)
	defer ctrl.Close()

	// Initial state: single unmodified GAS scratch tab with DocVersion 1.
	initSnap := ctrl.Snapshot()
	require.Equal(t, uint64(1), initSnap.DocVersion, "initial DocVersion")
	require.Len(t, initSnap.Tabs, 1, "initial Tabs = %+v, want single GAS scratch main.s", initSnap.Tabs)
	require.True(t, initSnap.Tabs[0].Scratch, "initial Tabs = %+v, want single GAS scratch main.s", initSnap.Tabs)
	require.Equal(t, "main.s", initSnap.Tabs[0].Title, "initial Tabs = %+v, want single GAS scratch main.s", initSnap.Tabs)
	require.Equal(t, toolchain.DefaultSource(toolchain.KindGAS), initSnap.ActiveContent, "initial ActiveContent does not match GAS default source")

	// CycleAssembler on unmodified scratch tab replaces template & bumps DocVersion.
	next, ok := ctrl.CycleAssembler()
	require.True(t, ok, "CycleAssembler() = (%q, %v), want (nasm, true)", next, ok)
	require.Equal(t, toolchain.KindNASM, next, "CycleAssembler() = (%q, %v), want (nasm, true)", next, ok)
	afterCycle := ctrl.Snapshot()
	require.Equal(t, uint64(2), afterCycle.DocVersion, "DocVersion after unmodified scratch cycle")
	require.Len(t, afterCycle.Tabs, 1, "Tabs after cycle = %+v, want clean main.asm", afterCycle.Tabs)
	require.Equal(t, "main.asm", afterCycle.Tabs[0].Title, "Tabs after cycle = %+v, want clean main.asm", afterCycle.Tabs)
	require.False(t, afterCycle.Tabs[0].Dirty, "Tabs after cycle = %+v, want clean main.asm", afterCycle.Tabs)

	// Dirty scratch tab must NOT be overwritten by CycleAssembler.
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; custom unsaved scratch\n")
	dirtySnap := ctrl.Snapshot()
	require.Equal(t, uint64(2), dirtySnap.DocVersion, "UpdateTabContent bumped DocVersion")
	require.True(t, dirtySnap.Tabs[0].Dirty, "expected scratch tab Dirty = true after UpdateTabContent")
	next, ok = ctrl.CycleAssembler()
	require.True(t, ok, "second CycleAssembler() = (%q, %v), want (gas, true)", next, ok)
	require.Equal(t, toolchain.KindGAS, next, "second CycleAssembler() = (%q, %v), want (gas, true)", next, ok)
	require.Equal(t, "; custom unsaved scratch\n", ctrl.Snapshot().ActiveContent, "CycleAssembler overwrote dirty scratch content")

	// Open workspace folder asynchronously and verify project/tree/entry state.
	ctrl.SetSessionPath(sessionPath)
	ctrl.OpenFolder(wsDir)
	// The dirty scratch tab holds the folder switch back until it is discarded.
	require.NotNil(t, ctrl.Snapshot().Unsaved, "OpenFolder with a dirty scratch tab was not held back")
	_, err = ctrl.ResolveUnsaved(UnsavedDiscard)
	require.NoError(t, err, "ResolveUnsaved(Discard)")
	waitUntil(t, 2*time.Second, "OpenFolder completion", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalWsDir
	})

	snap := ctrl.Snapshot()
	require.Equal(t, filepath.Base(evalWsDir), snap.WorkspaceName)
	require.NotNil(t, snap.FileTree, "expected non-empty FileTree")
	require.NotEmpty(t, snap.FileTree.Children, "expected non-empty FileTree")
	require.Equal(t, "main.asm", snap.Project.EntryFile, "unexpected Project")
	require.Equal(t, "nasm", snap.Project.Assembler, "unexpected Project")
	require.Equal(t, []string{"inc"}, snap.Project.IncludePaths, "unexpected Project")
	require.Equal(t, toolchain.KindNASM, snap.Assembler, "Assembler = %q, want nasm from .ayra.json", snap.Assembler)
	require.Equal(t, "main.asm", snap.ActiveTabID, "active tab")
	require.Equal(t, "main.asm", snap.ActiveRelPath, "active tab")
	require.Equal(t, "; main entry\n", snap.ActiveContent, "active tab")
	require.Len(t, snap.Tabs, 1, "Tabs after OpenFolder = %+v, want single clean IsEntry main.asm", snap.Tabs)
	require.True(t, snap.Tabs[0].IsEntry, "Tabs after OpenFolder = %+v, want single clean IsEntry main.asm", snap.Tabs)
	require.False(t, snap.Tabs[0].Dirty, "Tabs after OpenFolder = %+v, want single clean IsEntry main.asm", snap.Tabs)
	require.False(t, snap.Tabs[0].Scratch, "Tabs after OpenFolder = %+v, want single clean IsEntry main.asm", snap.Tabs)
	// Mutating deep-copied snapshot fields must not affect live controller state.
	snap.Project.IncludePaths[0] = "mutated"
	snap.FileTree.Name = "mutated"
	require.Equal(t, "inc", ctrl.Snapshot().Project.IncludePaths[0], "Snapshot().Project or FileTree was not deep-copied")
	require.NotEqual(t, "mutated", ctrl.Snapshot().FileTree.Name, "Snapshot().Project or FileTree was not deep-copied")

	// UpdateTabContent marks Dirty without changing DocVersion; invalidation fires only when Dirty flips.
	docVerBeforeEdit := snap.DocVersion
	invBeforeEdit := invalidations.Load()
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited entry\n")
	editedSnap := ctrl.Snapshot()
	require.Equal(t, docVerBeforeEdit, editedSnap.DocVersion, "UpdateTabContent changed DocVersion from %d to %d", docVerBeforeEdit, editedSnap.DocVersion)
	require.True(t, editedSnap.Tabs[0].Dirty, "edited state = (dirty=%v, content=%q)", editedSnap.Tabs[0].Dirty, editedSnap.ActiveContent)
	require.Equal(t, "; edited entry\n", editedSnap.ActiveContent, "edited state = (dirty=%v, content=%q)", editedSnap.Tabs[0].Dirty, editedSnap.ActiveContent)
	require.Greater(t, invalidations.Load(), invBeforeEdit, "expected notify when Dirty flipped false -> true")
	invWhileDirty := invalidations.Load()
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited entry 2\n")
	require.Equal(t, invWhileDirty, invalidations.Load(), "expected no redraw notification when Dirty stayed true")

	// SaveTab writes atomically to disk and clears Dirty.
	require.NoError(t, ctrl.SaveTab(activeTab(ctrl)), "SaveTab() error")
	diskBytes, err := os.ReadFile(filepath.Join(wsDir, "main.asm"))
	require.NoError(t, err, "ReadFile main.asm")
	require.Equal(t, "; edited entry 2\n", string(diskBytes), "saved main.asm")
	require.False(t, ctrl.Snapshot().Tabs[0].Dirty, "expected Dirty = false after SaveTab")

	// CreateFile with templateID creates file, opens tab, and bumps DocVersion.
	docVerBeforeCreate := ctrl.Snapshot().DocVersion
	require.NoError(t, ctrl.CreateFile("sub/util.s", "gas-start"), "CreateFile() error")
	afterCreate := ctrl.Snapshot()
	require.Equal(t, "sub/util.s", afterCreate.ActiveTabID, "after CreateFile")
	require.Greater(t, afterCreate.DocVersion, docVerBeforeCreate, "after CreateFile")
	gasTpl, _ := toolchain.TemplateByID("gas-start")
	require.Equal(t, gasTpl.Source, afterCreate.ActiveContent, "CreateFile did not populate gas-start template source")

	// RenameFile moves on disk, updates open tab in place, and bumps DocVersion.
	docVerBeforeRename := afterCreate.DocVersion
	require.NoError(t, ctrl.RenameFile("sub/util.s", "sub/math.s"), "RenameFile() error")
	afterRename := ctrl.Snapshot()
	require.Equal(t, "sub/math.s", afterRename.ActiveTabID, "after RenameFile")
	require.Greater(t, afterRename.DocVersion, docVerBeforeRename, "after RenameFile")
	_, err = os.Stat(filepath.Join(wsDir, "sub", "math.s"))
	require.NoError(t, err, "expected renamed file on disk")

	// OpenFile, SelectTab, CloseTab, and verify session.json persistence.
	require.NoError(t, ctrl.OpenFile("inc/defs.inc"), "OpenFile(inc/defs.inc) error")
	got := ctrl.Snapshot().ActiveTabID
	require.Equal(t, "inc/defs.inc", got, "ActiveTabID = %q, want inc/defs.inc", got)

	docVerBeforeSelect := ctrl.Snapshot().DocVersion
	require.True(t, ctrl.SelectTab("main.asm"), "SelectTab(main.asm) = false, want true")
	require.Equal(t, docVerBeforeSelect+1, ctrl.Snapshot().DocVersion, "DocVersion after SelectTab")
	// Selecting already-active tab must not bump DocVersion.
	require.True(t, ctrl.SelectTab("main.asm"), "SelectTab(main.asm) second call = false, want true")
	require.Equal(t, docVerBeforeSelect+1, ctrl.Snapshot().DocVersion, "DocVersion bumped on same-tab SelectTab")

	require.True(t, ctrl.CloseTab("sub/math.s"), "CloseTab(sub/math.s) = false, want true")

	sess, warns, err := workspace.LoadSession(sessionPath)
	require.NoError(t, err, "LoadSession error")
	require.Empty(t, warns, "LoadSession warnings = %v, want none", warns)
	require.Equal(t, evalWsDir, sess.LastFolder, "session.LastFolder")
	require.Equal(t, []string{"main.asm", "inc/defs.inc"}, sess.OpenTabs, "session.OpenTabs = %v, want [main.asm inc/defs.inc]", sess.OpenTabs)
	require.Equal(t, "main.asm", sess.ActiveTab, "session.ActiveTab = %q, want main.asm", sess.ActiveTab)

	// RefreshWorkspace picks up files added externally on disk.
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "extra.s"), []byte("nop\n"), 0o644), "WriteFile extra.s")
	ctrl.RefreshWorkspace()
	waitUntil(t, 2*time.Second, "RefreshWorkspace sees extra.s", func() bool {
		tree := ctrl.Snapshot().FileTree
		if tree == nil {
			return false
		}
		return slices.ContainsFunc(tree.Children, func(n *workspace.FileNode) bool {
			return n.RelPath == "extra.s"
		})
	})

	// Closing all remaining tabs leaves none open.
	ctrl.CloseTab("main.asm")
	ctrl.CloseTab("inc/defs.inc")
	closedSnap := ctrl.Snapshot()
	require.Empty(t, closedSnap.Tabs, "Tabs after closing all")
	require.Empty(t, closedSnap.ActiveTabID, "ActiveTabID after closing all")
}

func TestControllerBuildUsesProjectConfigIncludePathsAndArgs(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "proj-build")
	require.NoError(t, os.MkdirAll(filepath.Join(wsDir, "src"), 0o755), "MkdirAll src")
	require.NoError(t, os.MkdirAll(filepath.Join(wsDir, "inc"), 0o755), "MkdirAll inc")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "src", "main.s"), []byte("# entry source\n"), 0o644), "WriteFile main.s")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "inc", "defs.inc"), []byte("# header\n"), 0o644), "WriteFile defs.inc")
	require.NoError(t, workspace.SaveProjectConfig(wsDir, workspace.ProjectConfig{
		Assembler:      "gas",
		EntryFile:      "src/main.s",
		IncludePaths:   []string{"inc", "common"},
		Args:           []string{"alpha", "beta"},
		ExtraAsmFlags:  []string{"--warn"},
		ExtraLinkFlags: []string{"-z", "noexecstack"},
		LinkLibc:       true,
	}), "SaveProjectConfig")
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	require.NoError(t, err, "EvalSymlinks")

	backend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		baseDir:   tmp,
		buildFn: func(_ context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
			dir, err := os.MkdirTemp(tmp, "proj-run-*")
			if err != nil {
				return nil, err
			}
			binPath := filepath.Join(dir, "prog")
			script := "#!/bin/sh\nprintf 'args=%s|%s pwd=%s\\n' \"$1\" \"$2\" \"$PWD\"\n"
			if err := os.WriteFile(binPath, []byte(script), 0o700); err != nil {
				_ = os.RemoveAll(dir)
				return nil, err
			}
			return &toolchain.BuildResult{
				Assembler:  toolchain.KindGAS,
				WorkDir:    dir,
				SourcePath: req.SourcePath,
				BinaryPath: binPath,
				BinarySize: 2048,
				BuildTime:  3 * time.Millisecond,
			}, nil
		},
	}
	dbg := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000}),
	}

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{backend},
		dbg,
		nil,
	)
	defer ctrl.Close()

	ctrl.OpenFolder(wsDir)
	waitUntil(t, 2*time.Second, "OpenFolder ready", func() bool {
		return ctrl.Snapshot().ActiveTabID == "src/main.s"
	})

	// 1. Clean workspace file builds directly from SourcePath with project config flags and runs with Args/WorkDir.
	ctrl.RunBuildAndExec(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec workspace project", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})

	req := backend.getLastReq()
	wantEntryAbs := filepath.Join(evalWsDir, "src", "main.s")
	require.Empty(t, req.Source, "clean workspace file req.Source = %q, want empty (direct disk path)", req.Source)
	require.Equal(t, wantEntryAbs, req.SourcePath)
	require.Equal(t, evalWsDir, req.WorkDir)
	require.Equal(t, []string{"inc", "common"}, req.IncludePaths, "req.IncludePaths = %v, want [inc common]", req.IncludePaths)
	require.Equal(t, []string{"--warn"}, req.ExtraAsm, "req.ExtraAsm = %v, want [--warn]", req.ExtraAsm)
	require.Equal(t, []string{"-z", "noexecstack"}, req.ExtraLink, "req.ExtraLink = %v, want [-z noexecstack]", req.ExtraLink)
	require.True(t, req.LinkLibc, "req.LinkLibc = false, want true")

	wantOutLine := fmt.Sprintf("│ args=alpha|beta pwd=%s", evalWsDir)
	require.Contains(t, ctrl.Snapshot().Logs, wantOutLine, "expected stdout %q in logs, got %v", wantOutLine, ctrl.Snapshot().Logs)

	// 2. StartDebug forwards Args and WorkDir in LaunchSpec.
	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "StartDebug project", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	spec := dbg.getLastSpec()
	require.Equal(t, []string{"alpha", "beta"}, spec.Args, "LaunchSpec.Args = %v, want [alpha beta]", spec.Args)
	require.Equal(t, evalWsDir, spec.WorkDir, "LaunchSpec.WorkDir")
	ctrl.StopDebug()

	// 3. Active .inc header falls back to project EntryFile (clean on disk).
	require.NoError(t, ctrl.OpenFile("inc/defs.inc"), "OpenFile(inc/defs.inc) error")
	ctrl.RunBuildAndExec(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec from .inc tab", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	incReq := backend.getLastReq()
	require.Equal(t, wantEntryAbs, incReq.SourcePath, ".inc fallback BuildRequest = (SourcePath")
	require.Empty(t, incReq.Source, ".inc fallback BuildRequest = (SourcePath")

	// 4. Active .inc header uses open dirty EntryFile buffer if EntryFile has unsaved edits.
	ctrl.SelectTab("src/main.s")
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "# dirty entry buffer\n")
	ctrl.SelectTab("inc/defs.inc")
	ctrl.RunBuildAndExec(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec from .inc with dirty entry", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	dirtyIncReq := backend.getLastReq()
	require.Equal(t, wantEntryAbs, dirtyIncReq.SourcePath, "dirty entry .inc fallback = (SourcePath")
	require.Equal(t, "# dirty entry buffer\n", dirtyIncReq.Source, "dirty entry .inc fallback = (SourcePath")

	// 4b. Scratch tabs inside a link_libc:true workspace must isolate LinkLibc to the scratch template.
	startScratch := ctrl.NewScratchTab("gas-start")
	require.True(t, startScratch.Scratch, "expected scratch tab for gas-start, got %+v", startScratch)
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec gas-start scratch inside libc workspace", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	require.False(t, backend.getLastReq().LinkLibc, "gas-start scratch tab inside link_libc:true workspace built with LinkLibc = true, want false")

	mainScratch := ctrl.NewScratchTab("gas-main")
	require.True(t, mainScratch.Scratch, "expected scratch tab for gas-main, got %+v", mainScratch)
	ctrl.RunBuildAndExec("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec gas-main scratch inside libc workspace", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	require.True(t, backend.getLastReq().LinkLibc, "gas-main scratch tab inside link_libc:true workspace built with LinkLibc = false, want true")

	// 5. NewScratchTab("gas-main") sets LinkLibc: true even without a workspace/.ayra.json,
	//    and NewScratchTab("nasm-main") switches active assembler to NASM when available.
	scratchBackend := &fakeBackend{
		kind:      toolchain.KindGAS,
		available: true,
		baseDir:   tmp,
		buildFn:   backend.buildFn,
	}
	scratchNasm := &fakeBackend{
		kind:      toolchain.KindNASM,
		available: true,
		baseDir:   tmp,
		buildFn:   backend.buildFn,
	}
	scratchCtrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{scratchBackend, scratchNasm},
		nil,
		nil,
	)
	defer scratchCtrl.Close()

	doc := scratchCtrl.NewScratchTab("gas-main")
	require.True(t, doc.Scratch, "NewScratchTab(gas-main) = %+v", doc)
	require.Equal(t, "main.s", doc.Title, "NewScratchTab(gas-main) = %+v", doc)
	scratchCtrl.RunBuildAndExec("", activeTab(scratchCtrl))
	waitUntil(t, 2*time.Second, "RunBuildAndExec gas-main scratch", func() bool {
		s := scratchCtrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	scratchReq := scratchBackend.getLastReq()
	require.True(t, scratchReq.LinkLibc, "NewScratchTab(gas-main) did not set BuildRequest.LinkLibc = true")
	require.Equal(t, doc.Content, scratchReq.Source, "NewScratchTab(gas-main) did not build scratch tab source")

	nasmDoc := scratchCtrl.NewScratchTab("nasm-main")
	require.True(t, nasmDoc.Scratch, "NewScratchTab(nasm-main) = %+v", nasmDoc)
	require.Equal(t, "main.asm", nasmDoc.Title, "NewScratchTab(nasm-main) = %+v", nasmDoc)
	got := scratchCtrl.Snapshot().Assembler
	require.Equal(t, toolchain.KindNASM, got, "Assembler after NewScratchTab(nasm-main) = %q, want nasm", got)
}

func TestControllerStartupSessionRestore(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "restored-ws")
	require.NoError(t, os.MkdirAll(wsDir, 0o755), "MkdirAll")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "main.s"), []byte("# main\n"), 0o644), "WriteFile main.s")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "helper.s"), []byte("# helper\n"), 0o644), "WriteFile helper.s")
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	require.NoError(t, err, "EvalSymlinks")

	sessionPath := filepath.Join(tmp, "session.json")
	err = workspace.SaveSession(sessionPath, workspace.SessionState{
		LastFolder: wsDir,
		OpenTabs:   []string{"main.s", "helper.s"},
		ActiveTab:  "helper.s",
	})
	require.NoError(t, err, "SaveSession")

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}},
		nil,
		nil,
	)
	defer ctrl.Close()

	ctrl.SetSessionPath(sessionPath)
	ctrl.RestoreSession()

	waitUntil(t, 2*time.Second, "RestoreSession completion", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalWsDir
	})

	snap := ctrl.Snapshot()
	require.Equal(t, "helper.s", snap.ActiveTabID, "restored active tab")
	require.Equal(t, "# helper\n", snap.ActiveContent, "restored active tab")
	var tabIDs []string
	for _, tab := range snap.Tabs {
		tabIDs = append(tabIDs, tab.ID)
	}
	require.Equal(t, []string{"main.s", "helper.s"}, tabIDs, "restored Tabs = %v, want [main.s helper.s]", tabIDs)

	// Missing folder in session must leave default scratch tab untouched.
	missingSession := filepath.Join(tmp, "missing-session.json")
	err = workspace.SaveSession(missingSession, workspace.SessionState{
		LastFolder: filepath.Join(tmp, "does-not-exist"),
		OpenTabs:   []string{"main.s"},
		ActiveTab:  "main.s",
	})
	require.NoError(t, err, "SaveSession missing")
	ctrl2 := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}},
		nil,
		nil,
	)
	defer ctrl2.Close()

	ctrl2.SetSessionPath(missingSession)
	ctrl2.RestoreSession()
	waitUntil(t, 2*time.Second, "missing session warning logged", func() bool {
		return slices.ContainsFunc(ctrl2.Snapshot().Logs, func(ln string) bool {
			return strings.Contains(ln, "[workspace]")
		})
	})
	snap2 := ctrl2.Snapshot()
	require.Empty(t, snap2.WorkspaceRoot, "WorkspaceRoot = %q, want empty when restored folder missing", snap2.WorkspaceRoot)
	require.Len(t, snap2.Tabs, 1, "Tabs = %+v, want initial scratch tab untouched", snap2.Tabs)
	require.True(t, snap2.Tabs[0].Scratch, "Tabs = %+v, want initial scratch tab untouched", snap2.Tabs)
}

func TestControllerOpenPathFileAndDir(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "open-path")
	subDir := filepath.Join(wsDir, "sub")
	require.NoError(t, os.MkdirAll(subDir, 0o755), "MkdirAll")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "a.s"), []byte("# a\n"), 0o644), "WriteFile a.s")
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "b.s"), []byte("# b\n"), 0o644), "WriteFile b.s")
	require.NoError(t, os.WriteFile(filepath.Join(subDir, "other.s"), []byte("# other\n"), 0o644), "WriteFile other.s")
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	require.NoError(t, err, "EvalSymlinks")
	evalSubDir := filepath.Join(evalWsDir, "sub")

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}},
		nil,
		nil,
	)
	defer ctrl.Close()

	// OpenPath with a regular file opens its parent folder and focuses that file.
	ctrl.OpenPath(filepath.Join(wsDir, "b.s"))
	waitUntil(t, 2*time.Second, "OpenPath file completion", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalWsDir && s.ActiveTabID == "b.s"
	})
	require.Equal(t, "# b\n", ctrl.Snapshot().ActiveContent, "ActiveContent")

	// OpenPath with a directory opens that directory and its first assembly file.
	ctrl.OpenPath(subDir)
	waitUntil(t, 2*time.Second, "OpenPath dir completion", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalSubDir && s.ActiveTabID == "other.s"
	})
	require.Equal(t, "# other\n", ctrl.Snapshot().ActiveContent, "ActiveContent")

	// OpenPath with a symlink pointing to a regular file in another directory resolves and focuses the target.
	linkDir := filepath.Join(tmp, "links")
	require.NoError(t, os.MkdirAll(linkDir, 0o755), "MkdirAll links")
	linkPath := filepath.Join(linkDir, "alias.s")
	require.NoError(t, os.Symlink(filepath.Join(wsDir, "a.s"), linkPath), "Symlink")
	ctrl.OpenPath(linkPath)
	waitUntil(t, 2*time.Second, "OpenPath symlink completion", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalWsDir && s.ActiveTabID == "a.s"
	})
	require.Equal(t, "# a\n", ctrl.Snapshot().ActiveContent, "ActiveContent via symlink")
}

func TestControllerOpenFolderStopsActiveDebugSession(t *testing.T) {
	tmp := t.TempDir()
	ws1 := filepath.Join(tmp, "ws1")
	ws2 := filepath.Join(tmp, "ws2")
	for _, dir := range []string{ws1, ws2} {
		require.NoError(t, os.MkdirAll(dir, 0o755), "MkdirAll %q", dir)
	}
	require.NoError(t, os.WriteFile(filepath.Join(ws1, "first.s"), []byte("nop\n"), 0o644), "WriteFile first.s")
	require.NoError(t, os.WriteFile(filepath.Join(ws2, "second.s"), []byte("nop\n"), 0o644), "WriteFile second.s")
	evalWS1, err := filepath.EvalSymlinks(ws1)
	require.NoError(t, err, "EvalSymlinks ws1")
	evalWS2, err := filepath.EvalSymlinks(ws2)
	require.NoError(t, err, "EvalSymlinks ws2")

	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000}),
	}

	ctrl := NewController(
		config.DefaultConfig(),
		"",
		"",
		[]toolchain.Backend{backend},
		dbg,
		nil,
	)
	defer ctrl.Close()

	ctrl.OpenFolder(ws1)
	waitUntil(t, 2*time.Second, "ws1 opened", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalWS1
	})

	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug active in ws1", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	buildDir := backend.lastWorkDir()
	require.NotEmpty(t, buildDir, "expected build WorkDir while debugging")
	_, err = os.Stat(buildDir)
	require.NoError(t, err, "expected build WorkDir %q to exist while debugging", buildDir)

	stopsBefore := dbg.stopCalls.Load()
	// Opening ws2 (same GAS assembler) must stop the active debug session and clean up its build dir.
	ctrl.OpenFolder(ws2)
	waitUntil(t, 2*time.Second, "ws2 opened and debug stopped", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalWS2 && s.DebugState == DebugIdle
	})

	snap := ctrl.Snapshot()
	require.Equal(t, DebugIdle, snap.DebugState, "debug state not cleared after OpenFolder")
	require.Equal(t, 0, snap.ActiveLine, "debug state not cleared after OpenFolder")
	require.Zero(t, snap.Debug.RIP, "debug state not cleared after OpenFolder")
	require.Equal(t, statusIdle, snap.StatusKind, "status after stopping debug on OpenFolder")
	require.Equal(t, "Ready", snap.StatusText, "status after stopping debug on OpenFolder")
	waitUntil(t, 2*time.Second, "dbg.Stop and buildDir cleanup", func() bool {
		_, err := os.Stat(buildDir)
		return dbg.stopCalls.Load() > stopsBefore && errors.Is(err, os.ErrNotExist)
	})
}

// runGAS starts a Run of the GAS program src with the real backend and
// returns its controller; it skips when as/ld are missing.
func runGAS(t *testing.T, src string, timeoutSec int) *Controller {
	t.Helper()
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}
	cfg := config.DefaultConfig()
	cfg.Toolchain.RunTimeoutSec = timeoutSec
	ctrl := NewController(cfg, "", "", []toolchain.Backend{backend}, nil, nil)
	t.Cleanup(ctrl.Close)
	ctrl.RunBuildAndExec(src, activeTab(ctrl))
	return ctrl
}

func lastLog(c *Controller) string {
	logs := c.Snapshot().Logs
	if len(logs) == 0 {
		return ""
	}
	return logs[len(logs)-1]
}

func logIndex(logs []string, match func(string) bool) int {
	return slices.IndexFunc(logs, match)
}

const (
	gasPromptSrc = `.intel_syntax noprefix
.section .data
msg: .ascii "Enter: "
.section .bss
buf: .skip 64
.section .text
.global _start
_start:
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + msg]
    mov edx, 7
    syscall
    xor eax, eax
    xor edi, edi
    lea rsi, [rip + buf]
    mov edx, 64
    syscall
    mov eax, 60
    xor edi, edi
    syscall
`
	gasByeSrc = `.intel_syntax noprefix
.section .data
msg: .ascii "bye\n"
.section .text
.global _start
_start:
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + msg]
    mov edx, 4
    syscall
    mov eax, 60
    xor edi, edi
    syscall
`
	gasFloodSrc = `.intel_syntax noprefix
.section .data
msg: .ascii "x\n"
.section .text
.global _start
_start:
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + msg]
    mov edx, 2
    syscall
    jmp _start
`
	// gasReadExitSrc reads stdin once and exits with the byte count.
	gasReadExitSrc = `.intel_syntax noprefix
.section .bss
buf: .skip 64
.section .text
.global _start
_start:
    xor eax, eax
    xor edi, edi
    lea rsi, [rip + buf]
    mov edx, 64
    syscall
    mov rdi, rax
    mov eax, 60
    syscall
`
	gasSpinSrc = ".section .text\n.global _start\n_start:\n    jmp _start\n"
)

// The Run limit ends a program that computes or prints without end.
func TestRunLimitEndsEndlessLoop(t *testing.T) {
	for name, src := range map[string]string{"compute": gasSpinSrc, "print": gasFloodSrc} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := runGAS(t, src, 1)
			// The limit is processor time, which takes far longer to use up on a
			// busy machine.
			waitUntil(t, time.Minute, "the program to end", func() bool {
				return strings.HasPrefix(lastLog(ctrl), "[run] ")
			})
			assert.Contains(t, lastLog(ctrl), "[run] stopped the program after 1s of processor time")
			snap := ctrl.Snapshot()
			assert.Equal(t, "Timed out (1s)", snap.StatusText, "status = %q, running = %v; want timed out", snap.StatusText, snap.ProgramRunning)
			assert.False(t, snap.ProgramRunning, "status = %q, running = %v; want timed out", snap.StatusText, snap.ProgramRunning)
		})
	}
}

// Time spent waiting for input does not count towards the Run limit.
func TestRunLimitSkipsWaitingForInput(t *testing.T) {
	t.Parallel()
	ctrl := runGAS(t, gasReadExitSrc, 1)
	waitUntil(t, 5*time.Second, "program running", func() bool { return ctrl.Snapshot().ProgramRunning })
	time.Sleep(1500 * time.Millisecond)
	ctrl.RunTestcases("", activeTab(ctrl))
	last := lastLog(ctrl)
	assert.True(t, strings.HasPrefix(last, "[run] a program is still running"), "Run Testcases beside a waiting program logged %q, want how to end it", last)
	require.NoError(t, ctrl.SendConsoleInput("abc"), "SendConsoleInput after the limit")
	waitUntil(t, 5*time.Second, "exit with the byte count", func() bool {
		return strings.HasPrefix(lastLog(ctrl), "[run] exit code = 4 ")
	})
}

func TestRunPromptWithoutNewline(t *testing.T) {
	ctrl := runGAS(t, gasPromptSrc, 5)
	waitUntil(t, 5*time.Second, `prompt "│ Enter: " shown before input`, func() bool {
		return lastLog(ctrl) == "│ Enter: "
	})
	require.True(t, ctrl.Snapshot().ProgramRunning, "ProgramRunning = false while the program waits for input")
	require.NoError(t, ctrl.SendConsoleInput("x"), "SendConsoleInput")
	waitUntil(t, 5*time.Second, "run completes", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && !s.ProgramRunning && hasLogContaining(s.Logs, "[run] exit code = 0")
	})
	require.Contains(t, ctrl.Snapshot().Logs, "│ Enter: x", "expected the echoed input on the prompt line, logs")
}

func TestRunLastOutputBeforeExit(t *testing.T) {
	ctrl := runGAS(t, gasByeSrc, 5)
	waitUntil(t, 5*time.Second, "run completes", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && hasLogContaining(s.Logs, "[run] exit code")
	})
	logs := ctrl.Snapshot().Logs
	bye := logIndex(logs, func(l string) bool { return l == "│ bye" })
	exit := logIndex(logs, func(l string) bool { return strings.HasPrefix(l, "[run] exit code = 0") })
	require.GreaterOrEqual(t, bye, 0, `"│ bye" at %d, exit line at %d; want output before exit, logs = %q`, bye, exit, logs)
	require.GreaterOrEqual(t, exit, 0, `"│ bye" at %d, exit line at %d; want output before exit, logs = %q`, bye, exit, logs)
	require.LessOrEqual(t, bye, exit, `"│ bye" at %d, exit line at %d; want output before exit, logs = %q`, bye, exit, logs)
}

func TestRunOutputFloodBounded(t *testing.T) {
	ctrl := runGAS(t, gasFloodSrc, 0)
	waitUntil(t, 5*time.Second, "flood program running", func() bool { return ctrl.Snapshot().ProgramRunning })
	time.Sleep(time.Second)

	n := len(ctrl.Snapshot().Logs)
	require.LessOrEqual(t, n, maxLogLines, "len(Logs) = %d, want <= %d", n, maxLogLines)
	start := time.Now()
	for range 100 {
		_ = ctrl.Snapshot()
	}
	d := time.Since(start)
	require.LessOrEqual(t, d, time.Second, "100 Snapshot calls took %v under output flood, want <= 1s", d)

	ctrl.StopDebug()
	waitUntil(t, 2*time.Second, "StopDebug ends the run", func() bool {
		s := ctrl.Snapshot()
		return !s.ProgramRunning && !s.Busy
	})
	require.True(t, hasLogContaining(ctrl.Snapshot().Logs, "[run] stopped"), "expected [run] stopped, logs tail = %q", lastLog(ctrl))
}

func TestRunInterruptAndEOF(t *testing.T) {
	t.Run("interrupt", func(t *testing.T) {
		ctrl := runGAS(t, gasSpinSrc, 0)
		waitUntil(t, 5*time.Second, "spin program running", func() bool { return ctrl.Snapshot().ProgramRunning })
		// ^C reaches the program only once it owns the terminal; repeat it.
		waitUntil(t, 3*time.Second, "^C ends the run", func() bool {
			ctrl.InterruptDebug()
			return !ctrl.Snapshot().ProgramRunning
		})
		waitUntil(t, 2*time.Second, "exit logged", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[run] exit code = -1")
		})
	})
	t.Run("eof", func(t *testing.T) {
		ctrl := runGAS(t, gasReadExitSrc, 5)
		waitUntil(t, 5*time.Second, "reader running", func() bool { return ctrl.Snapshot().ProgramRunning })
		require.NoError(t, ctrl.SendConsoleEOF(), "SendConsoleEOF")
		waitUntil(t, 5*time.Second, "read(0) returns 0 at EOF", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[run] exit code = 0")
		})
	})
}

func TestConsoleInputWithoutProgram(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	err := ctrl.SendConsoleInput("x")
	require.ErrorIs(t, err, ErrNoProgram, "SendConsoleInput without a program = %v, want ErrNoProgram", err)
	err = ctrl.SendConsoleEOF()
	require.ErrorIs(t, err, ErrNoProgram, "SendConsoleEOF without a program = %v, want ErrNoProgram", err)

	ran := runGAS(t, gasByeSrc, 5)
	waitUntil(t, 5*time.Second, "run completes", func() bool {
		s := ran.Snapshot()
		return !s.Busy && hasLogContaining(s.Logs, "[run] exit code")
	})
	err = ran.SendConsoleInput("x")
	require.ErrorIs(t, err, ErrNoProgram, "SendConsoleInput after the run = %v, want ErrNoProgram", err)
}

func TestAppendProgramOutputPartialLines(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.ClearLogs()

	for _, chunk := range []string{"a", "b\nc", "\n"} {
		ctrl.appendProgramOutput(chunk)
	}
	require.Equal(t, []string{"│ ab", "│ c"}, ctrl.Snapshot().Logs)

	ctrl.ClearLogs()
	ctrl.appendProgramOutput("p")
	ctrl.AppendLog("[x]")
	ctrl.appendProgramOutput("q")
	require.Equal(t, []string{"│ p", "[x]", "│ q"}, ctrl.Snapshot().Logs, "AppendLog must close the open program line")

	ctrl.ClearLogs()
	ctrl.appendProgramOutput(strings.Repeat("é", 5000))
	want := []string{"│ " + strings.Repeat("é", maxProgramLineRunes), "│ " + strings.Repeat("é", 5000-maxProgramLineRunes)}
	got := ctrl.Snapshot().Logs
	require.True(t, slices.Equal(got, want), "5000-rune chunk split into %d lines, want 4096 + 904 runes", len(got))
	ctrl.appendProgramOutput("é")
	got = ctrl.Snapshot().Logs
	require.Len(t, got, 2, "the remainder line must stay open")
	require.Equal(t, want[1]+"é", got[1], "the remainder line must stay open")

	// A line of exactly 4,096 runes whose newline arrives in the next read
	// must not leave an empty program line behind.
	ctrl.ClearLogs()
	ctrl.appendProgramOutput(strings.Repeat("y", maxProgramLineRunes))
	ctrl.appendProgramOutput("\nz")
	require.Equal(t, []string{"│ " + strings.Repeat("y", maxProgramLineRunes), "│ z"}, ctrl.Snapshot().Logs, "4096-rune line + newline")
}

func TestCompleteRunePrefix(t *testing.T) {
	e := []byte("é") // 0xC3 0xA9
	cases := []struct {
		in   []byte
		want int
	}{
		{[]byte("ab"), 2},
		{append([]byte("a"), e[0]), 1},
		{append([]byte("a"), e...), 3},
		{[]byte{0xA9}, 1}, // a stray continuation byte is emitted, not carried
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, completeRunePrefix(tc.in), "completeRunePrefix(%x)", tc.in)
	}
}

// openFDs counts this process's open file descriptors.
func openFDs(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	require.NoError(t, err, "cannot list /proc/self/fd")
	return len(ents)
}

// TestDebugConsoleLifecycle checks that every way a debug session ends
// closes its console exactly once: no fd stays open and input is refused.
func TestDebugConsoleLifecycle(t *testing.T) {
	newCtrl := func(t *testing.T, dbg *fakeDebugEngine) (*Controller, int) {
		t.Helper()
		ctrl := NewController(config.DefaultConfig(), "", "",
			[]toolchain.Backend{&fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}}, dbg, nil)
		t.Cleanup(ctrl.Close)
		return ctrl, openFDs(t)
	}
	started := func(t *testing.T, ctrl *Controller) {
		t.Helper()
		waitUntil(t, 2*time.Second, "debug session stopped at entry", func() bool {
			return ctrl.Snapshot().DebugState == DebugStopped
		})
	}
	released := func(t *testing.T, ctrl *Controller, base int) {
		t.Helper()
		waitUntil(t, 3*time.Second, "console fds closed", func() bool { return openFDs(t) == base })
		err := ctrl.SendConsoleInput("x")
		require.ErrorIs(t, err, ErrNoProgram, "SendConsoleInput after the session = %v, want ErrNoProgram", err)
	}
	entry := stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000})

	// Warm up: the first pollable file creates the netpoller's own fds.
	if m, s, err := pty.Open(); err == nil {
		_ = s.Close()
		_ = m.Close()
	}

	t.Run("exit", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n", activeTab(ctrl))
		started(t, ctrl)
		tty := dbg.getLastSpec().TTY
		require.True(t, strings.HasPrefix(tty, "/dev/pts/"), "LaunchSpec.TTY = %q, want /dev/pts/N", tty)
		require.NoError(t, ctrl.SendConsoleInput("x"), "SendConsoleInput during the session")
		// Play the inferior: write a last line, then exit.
		inferior, err := os.OpenFile(tty, os.O_RDWR, 0)
		require.NoError(t, err, "open %s", tty)
		_, _ = inferior.WriteString("bye\n")
		_ = inferior.Close()
		dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 3})
		waitUntil(t, 3*time.Second, "exit logged", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[debug] exited with code 3")
		})
		logs := ctrl.Snapshot().Logs
		bye := logIndex(logs, func(l string) bool { return l == "│ bye" })
		exit := logIndex(logs, func(l string) bool { return strings.HasPrefix(l, "[debug] exited") })
		require.GreaterOrEqual(t, bye, 0, `"│ bye" at %d, exit line at %d; want output first, logs = %q`, bye, exit, logs)
		require.LessOrEqual(t, bye, exit, `"│ bye" at %d, exit line at %d; want output first, logs = %q`, bye, exit, logs)
		released(t, ctrl, base)
	})

	t.Run("channel closed", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n", activeTab(ctrl))
		started(t, ctrl)
		dbg.closeEvents()
		released(t, ctrl, base)
	})

	t.Run("stop", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n", activeTab(ctrl))
		started(t, ctrl)
		ctrl.StopDebug()
		released(t, ctrl, base)
	})

	t.Run("restart", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n", activeTab(ctrl))
		started(t, ctrl)
		ctrl.RestartDebug("nop\n", activeTab(ctrl))
		waitUntil(t, 2*time.Second, "restarted session", func() bool { return dbg.startCalls.Load() == 2 })
		started(t, ctrl)
		waitUntil(t, 3*time.Second, "only the new console stays open", func() bool { return openFDs(t) == base+2 })
		ctrl.StopDebug()
		released(t, ctrl, base)
	})

	t.Run("start failure", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startErr: errors.New("boom")}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n", activeTab(ctrl))
		waitUntil(t, 2*time.Second, "start failure reported", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[debug] boom")
		})
		released(t, ctrl, base)
	})

	t.Run("stale start", func(t *testing.T) {
		gate := make(chan struct{})
		dbg := &fakeDebugEngine{available: true, startGate: gate, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n", activeTab(ctrl))
		waitUntil(t, 2*time.Second, "Start entered", func() bool { return dbg.startCalls.Load() == 1 })
		ctrl.StopDebug()
		close(gate)
		waitUntil(t, 2*time.Second, "aborted launch released busy", func() bool { return !ctrl.Snapshot().Busy })
		released(t, ctrl, base)
	})
}

// newBreakpointWorkspace opens a folder holding main.s and lib.inc with the
// default fake backend and dbg, and returns the controller once main.s is the
// active tab, plus the workspace root as the controller reports it.
func newBreakpointWorkspace(t *testing.T, dbg *fakeDebugEngine) (*Controller, *fakeBackend, string) {
	t.Helper()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	require.NoError(t, os.MkdirAll(wsDir, 0o755), "MkdirAll")
	for name, body := range map[string]string{
		"main.s":  ".include \"lib.inc\"\n_start:\n    call add_one\n",
		"lib.inc": "add_one:\n    inc %rax\n    ret\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(wsDir, name), []byte(body), 0o644), "WriteFile %s", name)
	}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(ctrl.Close)
	ctrl.OpenFolder(wsDir)
	waitUntil(t, 2*time.Second, "OpenFolder ready", func() bool {
		return ctrl.Snapshot().ActiveTabID == "main.s"
	})
	return ctrl, backend, ctrl.Snapshot().WorkspaceRoot
}

func TestBreakpointsPerDocument(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, backend, root := newBreakpointWorkspace(t, dbg)

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 2) // main.s line 3
	require.NoError(t, ctrl.OpenFile("lib.inc"), "OpenFile(lib.inc)")
	require.False(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 2), "lib.inc shows main.s's breakpoint on line 3")
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1) // lib.inc line 2
	require.True(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 1), "lib.inc breakpoint on line 2")
	require.Equal(t, []int{2}, ctrl.Snapshot().Breakpoints, "lib.inc breakpoints")
	require.True(t, ctrl.SelectTab("main.s"), "SelectTab(main.s) failed")
	require.False(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 1), "main.s shows lib.inc's breakpoint")
	require.True(t, ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 2), "main.s breakpoint on line 3")
	require.Equal(t, []int{3}, ctrl.Snapshot().Breakpoints, "main.s breakpoints")

	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	want := []debug.Breakpoint{
		{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 3},
		{File: filepath.Join(root, "lib.inc"), Line: 2},
	}
	slices.SortFunc(want, compareBreakpoints)
	got := dbg.getLastSpec().Breakpoints
	require.True(t, slices.Equal(got, want), "LaunchSpec.Breakpoints = %v, want %v", got, want)
}

func TestBreakpointToggleWhileDebuggingUpdatesEngine(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	_, before := dbg.lastBreakpoints()

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	want := []debug.Breakpoint{{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 5}}
	waitUntil(t, 2*time.Second, "SetBreakpoints with the new set", func() bool {
		got, n := dbg.lastBreakpoints()
		return n > before && slices.Equal(got, want)
	})

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	waitUntil(t, 2*time.Second, "SetBreakpoints with the empty set", func() bool {
		got, n := dbg.lastBreakpoints()
		return n > before+1 && len(got) == 0
	})
}

func TestBreakpointSetErrorLogged(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1}),
		setBPErr:    errors.Join(errors.New("/a.s:1: No line 1"), errors.New("/b.s:2: No line 2")),
	}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 0)
	waitUntil(t, 2*time.Second, "breakpoint errors logged", func() bool {
		logs := ctrl.Snapshot().Logs
		return slices.Contains(logs, "[debug] breakpoint /a.s:1: No line 1") &&
			slices.Contains(logs, "[debug] breakpoint /b.s:2: No line 2")
	})
}

func TestStopInOtherFileSwitchesTab(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _, root := newBreakpointWorkspace(t, dbg)

	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "entry stop in main.s", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && s.ActiveTabID == "main.s" && s.ActiveLine == 1
	})

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: root + "/lib.inc", Line: 2, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "tab switched to lib.inc", func() bool {
		s := ctrl.Snapshot()
		return s.ActiveTabID == "lib.inc" && s.ActiveLine == 2
	})
	require.Equal(t, "Paused @ line 2 (RIP 0x401000)", ctrl.Snapshot().StatusText, "StatusText")

	// The stop line belongs to lib.inc only.
	ctrl.SelectTab("main.s")
	require.Equal(t, 0, ctrl.Snapshot().ActiveLine, "ActiveLine on main.s")

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: 0x7ffff7fe3290}})
	waitUntil(t, 2*time.Second, "unmapped stop status", func() bool {
		return ctrl.Snapshot().StatusText == "Paused @ 0x7ffff7fe3290 (no source)"
	})
	s := ctrl.Snapshot()
	require.Equal(t, "main.s", s.ActiveTabID, "after unmapped stop")
	require.Equal(t, 0, s.ActiveLine, "after unmapped stop")
}

// TestEditsBindToLoadedTab covers a stop switching tabs between the UI's
// snapshot and its edit/F9: both must land on the tab the editor holds.
func TestEditsBindToLoadedTab(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{available: true})
	loaded := ctrl.Snapshot() // the editor holds main.s
	require.NoError(t, ctrl.OpenFile("lib.inc"), "OpenFile(lib.inc)")

	typed := loaded.ActiveContent + "; typed\n"
	ctrl.UpdateTabContent(loaded.ActiveTabID, typed)
	ctrl.ToggleBreakpoint(loaded.ActiveTabID, 2)

	ctrl.mu.Lock()
	lib, _ := ctrl.ws.DocumentByID("lib.inc")
	main, _ := ctrl.ws.DocumentByID("main.s")
	libBPs, mainBPs := len(ctrl.breakpoints["lib.inc"]), len(ctrl.breakpoints["main.s"])
	ctrl.mu.Unlock()
	require.False(t, lib.Dirty, "lib.inc = %q (dirty %v), want untouched", lib.Content, lib.Dirty)
	require.Equal(t, "add_one:\n    inc %rax\n    ret\n", lib.Content, "lib.inc = %q (dirty %v), want untouched", lib.Content, lib.Dirty)
	require.True(t, main.Dirty, "main.s = %q (dirty %v), want the typed text", main.Content, main.Dirty)
	require.Equal(t, typed, main.Content, "main.s = %q (dirty %v), want the typed text", main.Content, main.Dirty)
	require.Equal(t, 0, libBPs, "breakpoints lib.inc")
	require.Equal(t, 1, mainBPs, "breakpoints lib.inc")
}

// TestActionsKeepToTheirTabAfterAStop: a stop in lib.inc makes it the active tab
// from the event goroutine, while the editor still shows main.s.
func TestActionsKeepToTheirTabAfterAStop(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, backend, root := newBreakpointWorkspace(t, dbg)
	ctrl.StartDebug("", "main.s")
	waitStopped(t, ctrl)

	const edited = "_start:\n    nop\n"
	ctrl.UpdateTabContent("main.s", edited)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: root + "/lib.inc", Line: 2, RIP: 0x401000}})
	for shown := false; !shown; { // the save races with the stop
		shown = ctrl.Snapshot().ActiveTabID == "lib.inc"
		require.NoError(t, ctrl.SaveTab("main.s"))
	}
	raw, err := os.ReadFile(filepath.Join(root, "main.s"))
	require.NoError(t, err)
	require.Equal(t, edited, string(raw))

	ctrl.RunBuildAndExec(edited+"    ret\n", "main.s")
	waitUntil(t, 2*time.Second, "run over", func() bool { return !ctrl.Snapshot().Busy })
	req := backend.getLastReq()
	require.Equal(t, filepath.Join(root, "main.s"), req.SourcePath)
	require.Equal(t, edited+"    ret\n", req.Source)
	require.Equal(t, "lib.inc", ctrl.Snapshot().ActiveTabID, "the run moved the debugger's tab")
}

// TestClosedTabIsNotBuilt: an action for a tab closed meanwhile builds nothing
// else in its place, says so, and leaves the debug session alone.
func TestClosedTabIsNotBuilt(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, backend, root := newBreakpointWorkspace(t, dbg)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tests"), 0o755))
	ctrl.StartDebug("", "main.s")
	waitStopped(t, ctrl)
	waitUntil(t, 2*time.Second, "start over", func() bool { return !ctrl.Snapshot().Busy })
	backend.mu.Lock()
	backend.lastReq = toolchain.BuildRequest{}
	backend.mu.Unlock()

	for name, act := range map[string]func(){
		"run":       func() { ctrl.RunBuildAndExec("nop\n", "gone.s") },
		"testcases": func() { ctrl.RunTestcases("nop\n", "gone.s") },
		"size":      func() { ctrl.ShowSizeReport("nop\n", "gone.s") },
		"debug":     func() { ctrl.StartDebug("nop\n", "gone.s") },
		"replay":    func() { ctrl.RecordAndReplay("nop\n", "gone.s") },
		"through":   func() { ctrl.RunThroughLine("nop\n", "gone.s", 0) },
	} {
		ctrl.ClearLogs()
		act()
		s := ctrl.Snapshot()
		assert.False(t, s.Busy, "%s is running", name)
		assert.Equal(t, DebugStopped, s.DebugState, "%s ended the session", name)
		assert.Contains(t, s.Logs, "[build] nothing was built: gone.s is not open any more", name)
	}
	assert.Equal(t, toolchain.BuildRequest{}, backend.getLastReq())
	require.ErrorIs(t, ctrl.SaveTab("gone.s"), workspace.ErrDocumentNotFound)

	ctrl.ClearLogs()
	ctrl.RunBuildAndExec("", "")
	assert.Contains(t, ctrl.Snapshot().Logs, "[build] nothing to build: no file is open")
}

// TestRestartOfAProgramWithoutATab: Restart builds a closed file from disk, but a
// closed scratch tab is gone, and no other tab is debugged instead.
func TestRestartOfAProgramWithoutATab(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, backend, root := newBreakpointWorkspace(t, dbg)
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	settled := func() {
		t.Helper()
		waitStopped(t, ctrl)
		waitUntil(t, 2*time.Second, "start over", func() bool { return !ctrl.Snapshot().Busy })
	}

	ctrl.StartDebug("", "main.s")
	settled()
	require.True(t, ctrl.CloseTab("main.s"))
	ctrl.RestartDebug("nop\n", "lib.inc")
	settled()
	require.Equal(t, toolchain.BuildRequest{WorkDir: root, SourcePath: filepath.Join(root, "main.s")}, backend.getLastReq())

	scratch := ctrl.NewScratchTab("")
	ctrl.StartDebug("nop\n", scratch.ID)
	settled()
	require.True(t, ctrl.CloseTab(scratch.ID))
	ctrl.RestartDebug("ret\n", "lib.inc")
	s := ctrl.Snapshot()
	require.False(t, s.Busy, "building another tab")
	require.Equal(t, DebugIdle, s.DebugState)
	require.Contains(t, s.Logs, "[build] nothing was built: "+scratch.ID+" is not open any more")
	require.Equal(t, "nop\n", backend.getLastReq().Source, "last build")
}

// TestRestartRebuildsDebuggedProgram: after a stop moves the active tab to an
// included file, Restart rebuilds the program being debugged. Once the
// session ended, Restart builds the active tab again.
func TestRestartRebuildsDebuggedProgram(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, backend, root := newBreakpointWorkspace(t, dbg)
	stopped := func(what string) {
		t.Helper()
		waitUntil(t, 2*time.Second, what, func() bool {
			s := ctrl.Snapshot()
			return !s.Busy && s.DebugState == DebugStopped
		})
	}

	ctrl.StartDebug("", activeTab(ctrl))
	stopped("entry stop in main.s")
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: root + "/lib.inc", Line: 2, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "tab switched to lib.inc", func() bool {
		return ctrl.Snapshot().ActiveTabID == "lib.inc"
	})

	const edited = ".include \"lib.inc\"\n_start:\n    call add_one\n    nop\n"
	ctrl.UpdateTabContent("main.s", edited) // unsaved edit in the program's tab
	ctrl.RestartDebug(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	stopped("restarted session")
	req := backend.getLastReq()
	require.Equal(t, "main.s", filepath.Base(req.SourcePath), "restart built")
	require.Equal(t, edited, req.Source, "restart built")

	dbg.send(debug.Event{Kind: debug.EventExited})
	waitUntil(t, 2*time.Second, "session ended", func() bool {
		return ctrl.Snapshot().DebugState == DebugIdle
	})
	ctrl.SelectTab("lib.inc")
	ctrl.RestartDebug("", activeTab(ctrl))
	stopped("idle restart")
	got := filepath.Base(backend.getLastReq().SourcePath)
	require.Equal(t, "lib.inc", got, "idle restart built %q, want lib.inc", got)
}

func TestBreakpointsFollowRenameAndResetOnFolderSwitch(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _, _ := newBreakpointWorkspace(t, dbg)

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 2)
	require.NoError(t, ctrl.RenameFile("main.s", "start.s"), "RenameFile")
	s := ctrl.Snapshot()
	require.Equal(t, "start.s", s.ActiveTabID, "after rename")
	require.Equal(t, []int{3}, s.Breakpoints, "after rename")

	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "start.s"), []byte("nop\n"), 0o644))
	ctrl.OpenFolder(other)
	waitUntil(t, 2*time.Second, "second folder open", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceName == filepath.Base(other) && s.ActiveTabID == "start.s"
	})
	bps := ctrl.Snapshot().Breakpoints
	require.Empty(t, bps, "breakpoints after folder switch = %v, want none", bps)
	ctrl.StartDebug("", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	require.Empty(t, dbg.getLastSpec().Breakpoints, "LaunchSpec.Breakpoints after folder switch")
}

func TestBreakpointToggleDuringStartingUpdatesEngine(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{available: true} // no entry stop: the session stays DebugStarting
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "launched, post-launch sync done", func() bool {
		_, n := dbg.lastBreakpoints()
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStarting && n == 1
	})

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	want := []debug.Breakpoint{{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 5}}
	waitUntil(t, 2*time.Second, "SetBreakpoints with the toggled set", func() bool {
		got, n := dbg.lastBreakpoints()
		return n == 2 && slices.Equal(got, want)
	})
}

func TestConsoleExpandsTabs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		col  int
		want string
	}{
		{"10\tmov", 0, "10      mov"},
		{"\tx", 0, "        x"},
		{"a\tb", 3, "a    b"},
		{"é\t|", 0, "é       |"},
		{"no tabs", 0, "no tabs"},
	} {
		assert.Equal(t, tc.want, expandTabs(tc.in, tc.col), "expandTabs(%q, %d)", tc.in, tc.col)
	}

	got, want := gdbLogLines("10\tmov $1, %rax\n"), []string{"[gdb] 10      mov $1, %rax"}
	assert.True(t, slices.Equal(got, want), "gdbLogLines = %q, want %q", got, want)

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.ClearLogs()
	ctrl.appendProgramOutput("ab")
	ctrl.appendProgramOutput("\tc\n\td\n")
	got, want = ctrl.Snapshot().Logs, []string{"│ ab      c", "│         d"}
	require.True(t, slices.Equal(got, want), "program tabs: logs = %q, want %q", got, want)
}

func TestRenameDuringDebugKeepsSessionTarget(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, backend, _ := newBreakpointWorkspace(t, dbg)
	stopped := func(what string) {
		t.Helper()
		waitUntil(t, 2*time.Second, what, func() bool {
			s := ctrl.Snapshot()
			return !s.Busy && s.DebugState == DebugStopped
		})
	}

	ctrl.StartDebug("", activeTab(ctrl))
	stopped("entry stop in main.s")
	require.Equal(t, 1, ctrl.Snapshot().ActiveLine, "ActiveLine before rename")
	require.NoError(t, ctrl.RenameFile("main.s", "start.s"), "RenameFile")
	got := ctrl.Snapshot().ActiveLine
	require.Equal(t, 1, got, "ActiveLine after rename = %d, want 1 (the stop marker follows the file)", got)

	ctrl.SelectTab("lib.inc")
	ctrl.RestartDebug("", activeTab(ctrl))
	stopped("restarted session")
	require.Equal(t, "start.s", filepath.Base(backend.getLastReq().SourcePath), "restart after rename built")
}

func TestParseUintValueAndHexBytes(t *testing.T) {
	uintCases := []struct {
		in   string
		want uint64
		err  bool
	}{
		{"0x2a", 42, false},
		{"0XFF", 255, false},
		{"1234", 1234, false},
		{"-1", ^uint64(0), false},
		{"-42", ^uint64(41), false},
		{"", 0, true},
		{"0xzz", 0, true},
		{"abc", 0, true},
	}
	for _, tc := range uintCases {
		got, err := ParseUintValue(tc.in)
		assert.Equal(t, tc.err, err != nil, "ParseUintValue(%q) = (0x%x, %v), want (0x%x, err=%v)", tc.in, got, err, tc.want, tc.err)
		assert.False(t, !tc.err && got != tc.want, "ParseUintValue(%q) = (0x%x, %v), want (0x%x, err=%v)", tc.in, got, err, tc.want, tc.err)
	}

	got, err := ParseHexBytes("de ad be ef")
	require.NoError(t, err, "ParseHexBytes spaced = (%x", got)
	require.Equal(t, "\xde\xad\xbe\xef", string(got), "ParseHexBytes spaced = (%x", got)
	got, err = ParseHexBytes("dead01")
	require.NoError(t, err, "ParseHexBytes compact = (%x", got)
	require.Equal(t, "\xde\xad\x01", string(got), "ParseHexBytes compact = (%x", got)
	for _, bad := range []string{"", "   ", "abc", "zz", strings.Repeat("aa", 65)} {
		_, err := ParseHexBytes(bad)
		assert.Error(t, err, "ParseHexBytes(%q) succeeded, want error", bad)
	}
}

func TestControllerLiveEditsDispatch(t *testing.T) {
	eng := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000, RSP: 0x7fff0000}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	// Rejected outside DebugStopped.
	ctrl.WriteRegister("rdi", 7)
	ctrl.ToggleFlag("ZF")
	ctrl.WriteMemoryBytes(0x402000, []byte{0x33})
	ctrl.SetNextInstruction(0x401004)
	require.Empty(t, eng.getCalls(), "expected no engine calls while idle")

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	ctrl.WriteRegister("rdi", 7)
	ctrl.ToggleFlag("ZF")
	ctrl.WriteMemoryBytes(0x402000, []byte{0x33})
	ctrl.SetNextInstruction(0x401004)
	waitUntil(t, 2*time.Second, "live edit calls", func() bool {
		calls := eng.getCalls()
		return slices.Contains(calls, "write-reg:rdi=0x7") &&
			slices.Contains(calls, "toggle-flag:ZF") &&
			slices.Contains(calls, "write-mem:0x402000:33") &&
			slices.Contains(calls, "set-pc:0x401004")
	})

	// Error logged cleanly when engine rejects.
	eng.mu.Lock()
	eng.execErr = errors.New("rejected")
	eng.mu.Unlock()
	ctrl.WriteRegister("rax", 1)
	waitUntil(t, 2*time.Second, "error logged", func() bool {
		return slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool {
			return strings.Contains(s, "rejected")
		})
	})
}

func TestControllerSIMDFormatAndEdit(t *testing.T) {
	eng := &fakeDebugEngine{
		available: true,
		startEvents: stoppedAt(debug.Snapshot{
			Line: 1,
			RIP:  0x401000,
			SIMD: []debug.SIMDRegister{
				{Name: "XMM0", Width: 16, Bytes: []byte{0x00, 0x00, 0x80, 0x3f, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, Changed: true},
			},
		}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	require.Equal(t, debug.SIMDFmtF32, ctrl.Snapshot().SIMDFormat, "default SIMDFormat = %q, want f32", ctrl.Snapshot().SIMDFormat)
	ctrl.CycleSIMDFormat()
	require.Equal(t, debug.SIMDFmtF64, ctrl.Snapshot().SIMDFormat, "cycled SIMDFormat = %q, want f64", ctrl.Snapshot().SIMDFormat)
	ctrl.SetSIMDFormat(debug.SIMDFmtF32)

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	txt := FormatSIMDText(ctrl.Snapshot().Debug.SIMD, nil, debug.SIMDFmtF32)
	require.Contains(t, txt, "* XMM0")
	require.Contains(t, txt, "[f32] 1")

	ctrl.WriteSIMDLane("XMM0", 0, "2.5")
	waitUntil(t, 2*time.Second, "write-simd call", func() bool {
		return slices.Contains(eng.getCalls(), "write-simd:XMM0.f32[0]=2.5")
	})
}

func TestControllerWatchpointsAndLimit(t *testing.T) {
	eng := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	for _, name := range []string{"v0", "v1", "v2", "v3"} {
		ctrl.AddWatchpoint(name, 8, debug.WatchWrite)
	}
	waitUntil(t, 2*time.Second, "4 watchpoints", func() bool { return len(ctrl.Snapshot().Watchpoints) == 4 })
	require.Equal(t, debug.MaxHardwareWatchpoints, ctrl.Snapshot().WatchLimit)

	ctrl.AddWatchpoint("v4", 8, debug.WatchWrite)
	waitUntil(t, 2*time.Second, "limit logged", func() bool {
		return slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool {
			return strings.Contains(s, "[watch]") && strings.Contains(s, "limit")
		})
	})

	id := ctrl.Snapshot().Watchpoints[0].ID
	ctrl.RemoveWatchpoint(id)
	waitUntil(t, 2*time.Second, "3 watchpoints", func() bool { return len(ctrl.Snapshot().Watchpoints) == 3 })

	ctrl.AddWatchpoint("v4", 8, debug.WatchWrite)
	waitUntil(t, 2*time.Second, "4 watchpoints again", func() bool { return len(ctrl.Snapshot().Watchpoints) == 4 })
}

func TestControllerSyscallEnrichmentAndActions(t *testing.T) {
	eng := &fakeDebugEngine{
		available: true,
		startEvents: stoppedAt(debug.Snapshot{
			Line: 1,
			RIP:  0x401000,
			Syscall: &debug.SyscallEvent{
				Phase:  "entry",
				Number: 1,
				Args:   [6]uint64{1, 0x402000, 12},
			},
		}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "syscall enriched", func() bool {
		return ctrl.Snapshot().LastSyscall != nil
	})
	info := ctrl.Snapshot().LastSyscall
	require.Equal(t, "write", info.Name)
	require.Len(t, info.ArgNames, 3)
	require.True(t, slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool { return strings.Contains(s, "[syscall] entry write") }), "expected [syscall] log line, got %v", ctrl.Snapshot().Logs)

	ctrl.ToggleSyscallCatch()
	waitUntil(t, 2*time.Second, "syscall catch enabled", func() bool { return ctrl.Snapshot().SyscallCatch })
	ctrl.ContinueUntilSyscall()
	waitUntil(t, 2*time.Second, "continue-to-syscall", func() bool { return slices.Contains(eng.getCalls(), "continue-to-syscall") })

	eng.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 2, RIP: 0x401002}})
	waitUntil(t, 2*time.Second, "DebugStopped again", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	ctrl.ContinueUntilCall()
	waitUntil(t, 2*time.Second, "continue-to-call", func() bool { return slices.Contains(eng.getCalls(), "continue-to-call") })
}

func TestControllerCrashCloneAndLog(t *testing.T) {
	eng := &fakeDebugEngine{
		available: true,
		startEvents: stoppedAt(debug.Snapshot{
			Line:   1,
			RIP:    0x401000,
			Signal: "SIGSEGV",
			Crash: &debug.CrashInfo{
				Signal:    "SIGSEGV",
				Code:      1,
				CodeName:  "SEGV_MAPERR",
				FaultAddr: 0,
				Summary:   "Null pointer dereference at 0x0",
				Hint:      "Check base register.",
			},
		}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "crash snapshot", func() bool {
		return ctrl.Snapshot().Debug.Crash != nil
	})
	snap := ctrl.Snapshot()
	snap.Debug.Crash.Summary = "mutated"
	require.NotEqual(t, "mutated", ctrl.Snapshot().Debug.Crash.Summary, "cloneDebugSnapshot did not deep-copy Crash")
	// The line is logged a moment after the snapshot is stored.
	waitUntil(t, 2*time.Second, "[crash] log line", func() bool {
		return slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool { return strings.Contains(s, "[crash] Null pointer") })
	})
}

func TestControllerSetNextInstructionAtLineFiltersFile(t *testing.T) {
	eng := &fakeDebugEngine{
		available: true,
		startEvents: stoppedAt(debug.Snapshot{
			Line: 1,
			RIP:  0x401000,
			Disasm: []debug.DisasmLine{
				{Address: 0x402000, File: "/other/inc.s", Line: 5},
			},
		}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	activeID := ctrl.Snapshot().ActiveTabID
	ctrl.SetNextInstructionAtLine(activeID, 4) // 1-based line 5
	waitUntil(t, 2*time.Second, "no match logged", func() bool {
		return slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool {
			return strings.Contains(s, "no disassembled instruction for cursor line in this file")
		})
	})
	calls := eng.getCalls()
	require.False(t, slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "set-pc:") }), "SetNextInstructionAtLine jumped to another file's line: calls=%v", calls)

	txt := FormatWatchpointsText([]debug.Watchpoint{{ID: 1, Spec: debug.WatchpointSpec{Width: 4, Kind: debug.WatchAccess}, Wrapped: "*(unsigned int*)&(x)"}})
	require.Contains(t, txt, "#1 [RW 4B] *(unsigned int*)&(x)", "FormatWatchpointsText")
}

func abiViolation(msg string) debug.ABIViolation {
	return debug.ABIViolation{Kind: debug.ABIClobber, Register: "rbx", Message: msg}
}

func logCount(logs []string, sub string) int {
	n := 0
	for _, l := range logs {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func TestABIViolationsLoggedOnStop(t *testing.T) {
	eng := &fakeDebugEngine{
		available: true,
		startEvents: stoppedAt(debug.Snapshot{
			Line: 1, RIP: 0x401000,
			ABI: debug.ABIReport{Checked: true, Violations: []debug.ABIViolation{abiViolation("callee-saved rbx changed")}},
		}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()

	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "abi logged", func() bool {
		return slices.Contains(ctrl.Snapshot().Logs, "[abi] callee-saved rbx changed")
	})
	require.Len(t, ctrl.Snapshot().Debug.ABI.Violations, 1, "Debug.ABI.Violations")

	eng.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 2, RIP: 0x401002, StopReason: "refresh",
		ABI: debug.ABIReport{Checked: true, Violations: []debug.ABIViolation{abiViolation("refresh must not log")}},
	}})
	waitUntil(t, 2*time.Second, "refresh stop", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401002 })
	n := logCount(ctrl.Snapshot().Logs, "refresh must not log")
	require.Equal(t, 0, n, "refresh stop logged %d [abi] lines", n)
}

func TestABICheckPausedAndResumedLoggedOnce(t *testing.T) {
	eng := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000, ABI: debug.ABIReport{Checked: true}}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()
	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "entry stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	paused := debug.ABIReport{Reason: "shadow stack cleared by Continue"}
	for i, rep := range []debug.ABIReport{paused, paused, {Checked: true}} {
		rip := uint64(0x401010 + i)
		eng.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 2, RIP: rip, ABI: rep}})
		waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().Debug.RIP == rip })
	}
	waitUntil(t, 2*time.Second, "resumed logged", func() bool {
		return logCount(ctrl.Snapshot().Logs, "[abi] checks resumed") == 1
	})
	logs := ctrl.Snapshot().Logs
	n := logCount(logs, "[abi] checks paused: shadow stack cleared by Continue")
	require.Equal(t, 1, n, "paused logged %d times, want 1: %v", n, logs)
}

func TestToggleABICheckSilences(t *testing.T) {
	eng := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000, ABI: debug.ABIReport{Checked: true}}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()
	require.True(t, ctrl.Snapshot().ABICheck, "ABICheck should default to true")
	ctrl.ToggleABICheck()
	require.False(t, ctrl.Snapshot().ABICheck, "ToggleABICheck did not turn the checker off")
	ctrl.StartDebug("mov $0, %eax\n", activeTab(ctrl))
	waitUntil(t, 2*time.Second, "entry stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	eng.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 2, RIP: 0x401002,
		ABI: debug.ABIReport{Checked: true, Violations: []debug.ABIViolation{abiViolation("silenced")}},
	}})
	waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401002 })
	n := logCount(ctrl.Snapshot().Logs, "[abi]")
	require.Equal(t, 0, n, "%d [abi] lines logged while the checker is off", n)
}

func TestCycleAssemblerReachesClang(t *testing.T) {
	tmp := t.TempDir()
	var backends []toolchain.Backend
	for _, kind := range []toolchain.Kind{toolchain.KindGAS, toolchain.KindNASM, toolchain.KindClang} {
		backends = append(backends, &fakeBackend{kind: kind, available: true, baseDir: tmp})
	}
	ctrl := NewController(config.DefaultConfig(), "", "", backends, nil, nil)
	defer ctrl.Close()

	for _, want := range []toolchain.Kind{toolchain.KindNASM, toolchain.KindClang} {
		got, ok := ctrl.CycleAssembler()
		require.True(t, ok, "CycleAssembler() = %q, %v, want %q", got, ok, want)
		require.Equal(t, want, got, "CycleAssembler() = %q, %v, want %q", got, ok, want)
	}
	snap := ctrl.Snapshot()
	if assert.Equal(t, "main.s", snap.Tabs[0].Title, "scratch tab on Clang") {
		assert.Equal(t, toolchain.DefaultSource(toolchain.KindGAS), snap.ActiveContent, "scratch tab on Clang")
	}
	got, ok := ctrl.CycleAssembler()
	require.True(t, ok, "CycleAssembler() = %q, %v, want gas", got, ok)
	require.Equal(t, toolchain.KindGAS, got, "CycleAssembler() = %q, %v, want gas", got, ok)
}

// TestNewTabIsBlank: a new tab has no name and no text, and switching assembler
// does not fill it with a starter program.
func TestNewTabIsBlank(t *testing.T) {
	tmp := t.TempDir()
	var backends []toolchain.Backend
	for _, kind := range []toolchain.Kind{toolchain.KindGAS, toolchain.KindNASM} {
		backends = append(backends, &fakeBackend{kind: kind, available: true, baseDir: tmp})
	}
	ctrl := NewController(config.DefaultConfig(), "", "", backends, nil, nil)
	defer ctrl.Close()
	doc := ctrl.NewScratchTab("")
	assert.Equal(t, "Untitled", doc.Title)
	assert.Empty(t, doc.Content)

	_, ok := ctrl.CycleAssembler()
	require.True(t, ok, "CycleAssembler")
	snap := ctrl.Snapshot()
	assert.Equal(t, doc.ID, snap.ActiveTabID, "active tab after switching assembler")
	assert.Empty(t, snap.ActiveContent, "text after switching assembler")
}

// TestClangKeepsGASScratch: Clang reads GAS syntax, so neither opening a GAS
// template nor switching between the two may disturb the other's work.
func TestClangKeepsGASScratch(t *testing.T) {
	tmp := t.TempDir()
	var backends []toolchain.Backend
	for _, kind := range []toolchain.Kind{toolchain.KindGAS, toolchain.KindClang} {
		backends = append(backends, &fakeBackend{kind: kind, available: true, baseDir: tmp})
	}
	cfg := config.DefaultConfig()
	cfg.Toolchain.DefaultAssembler = "clang"
	ctrl := NewController(cfg, "", "", backends, nil, nil)
	defer ctrl.Close()

	doc := ctrl.NewScratchTab("gas-main")
	before := ctrl.Snapshot()
	require.Equal(t, toolchain.KindClang, before.Assembler, "a GAS template switched Clang")
	got, ok := ctrl.CycleAssembler()
	require.True(t, ok, "CycleAssembler() = %q, %v, want gas", got, ok)
	require.Equal(t, toolchain.KindGAS, got, "CycleAssembler() = %q, %v, want gas", got, ok)
	after := ctrl.Snapshot()
	assert.Equal(t, doc.ID, after.ActiveTabID, "active tab")
	assert.Equal(t, before.ActiveContent, after.ActiveContent, "active tab")
	assert.Len(t, after.Tabs, len(before.Tabs), "active tab")
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	assert.True(t, ctrl.scratchLibc[doc.ID], "the tab no longer links libc")
}
