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

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/pty"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/workspace"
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
	}
	fn := b.buildFn
	baseDir := b.baseDir
	b.mu.Unlock()

	if fn != nil {
		return fn(ctx, req)
	}

	workDir, err := os.MkdirTemp(baseDir, "asm-ide-fake-build-*")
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
	if i >= len(e.held) {
		t.Fatalf("held sessions = %d, want > %d", len(e.held), i)
	}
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
	t.Fatalf("timed out waiting for %s", desc)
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

	if got := ctrl.ThemesDir(); got != themesDir {
		t.Fatalf("ThemesDir() = %q, want %q", got, themesDir)
	}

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
	if snap.Config.Theme != "gruvbox-dark" {
		t.Fatalf("Snapshot().Config.Theme = %q, want %q", snap.Config.Theme, "gruvbox-dark")
	}
	gotConsole := snap.Config.FontFor(config.SectionConsole)
	wantConsole := config.FontConfig{Family: "JetBrains Mono", Size: 16.0, LineHeight: 1.5}
	if gotConsole != wantConsole {
		t.Fatalf("Snapshot().Config.FontFor(SectionConsole) = %+v, want %+v", gotConsole, wantConsole)
	}
	if snap.ConfigVersion != 1 {
		t.Fatalf("Snapshot().ConfigVersion = %d, want 1", snap.ConfigVersion)
	}
	if invalidations.Load() == 0 {
		t.Fatal("expected invalidate callback to be invoked on UpdateConfig")
	}

	// Mutating the snapshot must not affect live controller state.
	snap.Config.ThemeOverrides["bg"] = "#ffffff"
	if ctrl.Snapshot().Config.ThemeOverrides["bg"] != "#111111" {
		t.Fatal("Snapshot().Config.ThemeOverrides was not deep-copied")
	}

	loaded, warnings, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load(%q) error = %v", cfgPath, err)
	}
	if len(warnings) != 0 {
		t.Fatalf("config.Load(%q) warnings = %v, want none", cfgPath, warnings)
	}
	if loaded.Theme != "gruvbox-dark" {
		t.Fatalf("persisted Theme = %q, want %q", loaded.Theme, "gruvbox-dark")
	}
	if loaded.FontFor(config.SectionConsole) != wantConsole {
		t.Fatalf("persisted Console font = %+v, want %+v", loaded.FontFor(config.SectionConsole), wantConsole)
	}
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
	if ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, -1) {
		t.Fatal("HasBreakpoint(-1) = true, want false")
	}
	if len(ctrl.Snapshot().Breakpoints) != 0 {
		t.Fatalf("Breakpoints = %v, want empty", ctrl.Snapshot().Breakpoints)
	}

	// Toggle 0-based line 4 -> 1-based line 5.
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	if !ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 4) {
		t.Fatal("HasBreakpoint(4) = false, want true")
	}
	if got := ctrl.Snapshot().Breakpoints; !slices.Equal(got, []int{5}) {
		t.Fatalf("Breakpoints = %v, want [5]", got)
	}

	// Adding 0-based line 1 -> sorted [2, 5].
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1)
	if got := ctrl.Snapshot().Breakpoints; !slices.Equal(got, []int{2, 5}) {
		t.Fatalf("Breakpoints = %v, want [2 5]", got)
	}

	// Toggling line 4 again removes 5.
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 4)
	if ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 4) {
		t.Fatal("HasBreakpoint(4) = true after second toggle, want false")
	}
	if got := ctrl.Snapshot().Breakpoints; !slices.Equal(got, []int{2}) {
		t.Fatalf("Breakpoints = %v, want [2]", got)
	}

	// Register decimal toggle.
	if ctrl.Snapshot().RegisterFormat != RegFmtHex {
		t.Fatalf("initial RegisterFormat = %v, want RegFmtHex", ctrl.Snapshot().RegisterFormat)
	}
	ctrl.CycleRegisterFormat()
	if ctrl.Snapshot().RegisterFormat != RegFmtDec {
		t.Fatalf("RegisterFormat = %v after cycle, want RegFmtDec", ctrl.Snapshot().RegisterFormat)
	}
	ctrl.SetRegisterFormat(RegFmtHex)
	if ctrl.Snapshot().RegisterFormat != RegFmtHex {
		t.Fatalf("RegisterFormat = %v after reset, want RegFmtHex", ctrl.Snapshot().RegisterFormat)
	}

	// Logs cap at 400 lines and ClearLogs empties them.
	many := make([]string, 450)
	for i := range many {
		many[i] = fmt.Sprintf("line-%d", i)
	}
	ctrl.AppendLog(many...)
	logs := ctrl.Snapshot().Logs
	if len(logs) != 400 {
		t.Fatalf("len(Logs) = %d, want 400", len(logs))
	}
	if logs[0] != "line-50" || logs[399] != "line-449" {
		t.Fatalf("Logs ring buffer boundaries = [%q .. %q], want [line-50 .. line-449]", logs[0], logs[399])
	}

	ctrl.ClearLogs()
	if got := ctrl.Snapshot().Logs; len(got) != 0 {
		t.Fatalf("Logs after ClearLogs = %v, want empty", got)
	}

	// CycleAssembler switches between GAS and NASM.
	if got := ctrl.Snapshot().Assembler; got != toolchain.KindGAS {
		t.Fatalf("initial Assembler = %q, want %q", got, toolchain.KindGAS)
	}
	next, ok := ctrl.CycleAssembler()
	if !ok || next != toolchain.KindNASM {
		t.Fatalf("CycleAssembler() = (%q, %v), want (%q, true)", next, ok, toolchain.KindNASM)
	}
	if got := ctrl.Snapshot().Assembler; got != toolchain.KindNASM {
		t.Fatalf("Assembler after cycle = %q, want %q", got, toolchain.KindNASM)
	}
}

func TestControllerStartDebugIntelSyntax(t *testing.T) {
	backend := &fakeBackend{kind: toolchain.KindNASM, available: true, baseDir: t.TempDir()}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, func() {})
	defer ctrl.Close()

	ctrl.StartDebug("mov rax, 1\n")
	waitUntil(t, 2*time.Second, "StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	if got := dbg.getLastSpec().Syntax; got != "intel" {
		t.Fatalf("LaunchSpec.Syntax = %q, want intel", got)
	}
}

// startStoppedSession starts a debug session on a fresh controller and waits
// for the initial stop.
func startStoppedSession(t *testing.T, dbg *fakeDebugEngine) (*Controller, *fakeBackend) {
	t.Helper()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(ctrl.Close)
	ctrl.StartDebug("nop\n")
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

	ctrl.StartDebug("nop\n")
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
	if got := ctrl.Snapshot().DebugState; got != DebugRunning {
		t.Fatalf("DebugState right after StepDebug(continue) = %v, want DebugRunning", got)
	}
	dbg.send(debug.Event{Kind: debug.EventRunning})
	waitUntil(t, 2*time.Second, "continue reached engine", func() bool { return dbg.countCalls("continue") == 1 })
	waitUntil(t, 2*time.Second, "Running status", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugRunning && s.StatusText == "Running…"
	})
	if got := ctrl.Snapshot().ActiveLine; got != 0 {
		t.Fatalf("ActiveLine while running = %d, want 0 (the old stop line is stale)", got)
	}

	// 3. Steps are dropped while running.
	ctrl.StepDebug("si")

	// 4. Interrupt reaches the engine.
	ctrl.InterruptDebug()
	waitUntil(t, 2*time.Second, "interrupt call", func() bool { return dbg.countCalls("interrupt") == 1 })
	if n := dbg.countCalls("si"); n != 0 {
		t.Fatalf("si reached the engine %d times while running, want 0", n)
	}

	// 5. Interrupt stop.
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 6, RIP: 0x40100a, Signal: "SIGINT"}})
	waitUntil(t, 2*time.Second, "interrupted stop", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.ActiveLine == 6
	})
	if st := ctrl.Snapshot().StatusText; !strings.HasPrefix(st, "Interrupted @ line 6") {
		t.Fatalf("StatusText = %q, want prefix %q", st, "Interrupted @ line 6")
	}

	// 6. Exit.
	buildDir := backend.lastWorkDir()
	dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 3})
	// The exit is logged after the build is cleaned up.
	waitUntil(t, 2*time.Second, "exit logged", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugIdle && slices.Contains(s.Logs, "[debug] exited with code 3")
	})
	snap := ctrl.Snapshot()
	if snap.StatusText != "Process exited (3)" || snap.StatusKind != statusOk || snap.ActiveLine != 0 {
		t.Fatalf("after exit: status (%q, %q) line %d, want (ok, Process exited (3)) line 0", snap.StatusKind, snap.StatusText, snap.ActiveLine)
	}
	if _, err := os.Stat(buildDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("build WorkDir %q not removed after exit: %v", buildDir, err)
	}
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
	if snap.StatusKind != statusErr || snap.StatusText != "Debugger terminated" {
		t.Fatalf("status = (%q, %q), want (err, Debugger terminated)", snap.StatusKind, snap.StatusText)
	}
	if _, err := os.Stat(buildDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("build WorkDir %q not removed: %v", buildDir, err)
	}
}

func TestStopDuringStarting(t *testing.T) {
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	gate := make(chan struct{})
	dbg := &fakeDebugEngine{available: true, startGate: gate, holdOnStop: true}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "Start entered", func() bool { return dbg.startCalls.Load() == 1 })
	if got := ctrl.Snapshot().DebugState; got != DebugStarting {
		t.Fatalf("DebugState while starting = %v, want DebugStarting", got)
	}

	ctrl.StopDebug()
	close(gate)
	waitUntil(t, 2*time.Second, "start goroutine finished", func() bool { return !ctrl.Snapshot().Busy })

	calls := dbg.getCalls()
	ret := slices.Index(calls, "start-returned")
	if ret < 0 || !slices.Contains(calls[ret+1:], "stop") {
		t.Fatalf("calls = %v, want a stop after start-returned (no leaked session)", calls)
	}

	// The superseded session's channel must have no consumer: an event sent
	// on it stays unread and changes nothing.
	stale := dbg.heldSession(t, 0)
	stale <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 9}}
	time.Sleep(100 * time.Millisecond)
	if n := len(stale); n != 1 {
		t.Fatalf("stale session channel has %d queued events, want 1 (no consumer may read it)", n)
	}
	snap := ctrl.Snapshot()
	if snap.DebugState != DebugIdle || snap.ActiveLine != 0 {
		t.Fatalf("after stop during start: state %v line %d, want DebugIdle line 0", snap.DebugState, snap.ActiveLine)
	}
}

func TestStaleSessionEventsIgnored(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, holdOnStop: true, startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000})}
	ctrl, backend := startStoppedSession(t, dbg)

	// Phase 1: after StopDebug, events still queued by the old session are dropped.
	ctrl.StopDebug()
	old := dbg.heldSession(t, 0)
	deliverStale(t, old, staleEvents...)
	snap := ctrl.Snapshot()
	if snap.DebugState != DebugIdle || snap.ActiveLine != 0 || snap.Debug.RIP != 0 {
		t.Errorf("after stale events: state %v line %d rip 0x%x, want DebugIdle/0/0", snap.DebugState, snap.ActiveLine, snap.Debug.RIP)
	}
	if snap.StatusKind != statusIdle || snap.StatusText != "Debug stopped" {
		t.Errorf("status = (%q, %q), want (idle, Debug stopped)", snap.StatusKind, snap.StatusText)
	}
	if hasLogContaining(snap.Logs, "stale") || hasLogContaining(snap.Logs, "exited with code 7") {
		t.Errorf("stale session events were logged: %v", snap.Logs)
	}

	// Phase 2: a new session is running; the old session's events must not touch it.
	dbg.startEvents = stoppedAt(debug.Snapshot{Line: 5, RIP: 0x401010})
	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "new session stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && s.ActiveLine == 5
	})
	newDir := backend.lastWorkDir()
	deliverStale(t, old, staleEvents...)
	snap = ctrl.Snapshot()
	if snap.DebugState != DebugStopped || snap.ActiveLine != 5 || snap.Debug.RIP != 0x401010 {
		t.Errorf("new session after stale events: state %v line %d rip 0x%x, want DebugStopped/5/0x401010", snap.DebugState, snap.ActiveLine, snap.Debug.RIP)
	}
	if snap.StatusText != "Paused @ line 5 (RIP 0x401010)" {
		t.Errorf("StatusText = %q, want the new session's pause", snap.StatusText)
	}
	if hasLogContaining(snap.Logs, "stale") || hasLogContaining(snap.Logs, "exited with code 7") {
		t.Errorf("stale session events were logged: %v", snap.Logs)
	}
	if _, err := os.Stat(newDir); err != nil {
		t.Errorf("new session build dir %q removed by a stale exit: %v", newDir, err)
	}
}

func TestRestartDebug(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _ := startStoppedSession(t, dbg)

	ctrl.RestartDebug("nop\n")
	waitUntil(t, 2*time.Second, "restarted session stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && dbg.startCalls.Load() == 2
	})
	calls := dbg.getCalls()
	first := slices.Index(calls, "start-returned")
	last := slices.Index(calls[first+1:], "start-returned") + first + 1
	if !slices.Contains(calls[first:last], "stop") {
		t.Fatalf("calls = %v, want stop between the two starts", calls)
	}
}

func TestRestartDebugWhileStartingLogsIgnored(t *testing.T) {
	gate := make(chan struct{})
	dbg := &fakeDebugEngine{available: true, startGate: gate, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	t.Cleanup(ctrl.Close)

	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "Start entered", func() bool { return dbg.startCalls.Load() == 1 })
	ctrl.RestartDebug("nop\n")
	if !hasLogContaining(ctrl.Snapshot().Logs, "[debug] restart ignored while busy") {
		t.Errorf("logs = %v, want the dropped restart reported", ctrl.Snapshot().Logs)
	}
	if got := ctrl.Snapshot().DebugState; got != DebugIdle {
		t.Errorf("DebugState = %v, want idle after the stop", got)
	}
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
	if n := dbg.countCalls("si"); n != 1 {
		t.Fatalf("si calls = %d, want exactly 1", n)
	}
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
	ctrl.StartDebug("nop\n")

	waitUntil(t, 2*time.Second, "StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})

	snap := ctrl.Snapshot()
	if snap.ActiveLine != 12 {
		t.Fatalf("ActiveLine = %d, want 12", snap.ActiveLine)
	}
	if snap.BinarySize != 4096 {
		t.Fatalf("BinarySize = %d, want 4096", snap.BinarySize)
	}
	if snap.Debug.RIP != 0x401000 {
		t.Fatalf("Debug.RIP = 0x%x, want 0x401000", snap.Debug.RIP)
	}
	wantBPs := []debug.Breakpoint{{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 12}}
	spec := dbg.getLastSpec()
	if !slices.Equal(spec.Breakpoints, wantBPs) {
		t.Fatalf("LaunchSpec.Breakpoints = %v, want %v", spec.Breakpoints, wantBPs)
	}
	if spec.Syntax != "" || spec.StopAtMain {
		t.Fatalf("LaunchSpec Syntax/StopAtMain = %q/%v, want \"\"/false", spec.Syntax, spec.StopAtMain)
	}
	if got := dbg.startCalls.Load(); got != 1 {
		t.Fatalf("startCalls = %d, want 1", got)
	}
	firstDir := backend.lastWorkDir()
	if firstDir == "" {
		t.Fatal("expected fake backend to create a build WorkDir")
	}
	if _, err := os.Stat(firstDir); err != nil {
		t.Fatalf("expected WorkDir %q to stay alive while debugging: %v", firstDir, err)
	}

	// Verify deep copy of debug slices in Snapshot.
	snap.Debug.Registers[0].Value = 0xdeadbeef
	if ctrl.Snapshot().Debug.Registers[0].Value == 0xdeadbeef {
		t.Fatal("Snapshot().Debug.Registers was not deep-copied")
	}

	// Step instruction ("si"): the stop arrives as an event.
	ctrl.StepDebug("si")
	waitUntil(t, 2*time.Second, "si reached engine", func() bool { return dbg.countCalls("si") == 1 })
	dbg.send(debug.Event{Kind: debug.EventRunning})
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{Line: 13, RIP: 0x401003}})
	waitUntil(t, 2*time.Second, "si stop", func() bool {
		s := ctrl.Snapshot()
		return s.DebugState == DebugStopped && s.ActiveLine == 13
	})
	if got := ctrl.Snapshot().Debug.RIP; got != 0x401003 {
		t.Fatalf("Debug.RIP after si = 0x%x, want 0x401003", got)
	}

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
	if snap.ActiveLine != 0 || snap.Debug.RIP != 0 {
		t.Fatalf("after exit: ActiveLine %d RIP 0x%x, want 0/0", snap.ActiveLine, snap.Debug.RIP)
	}
	if _, err := os.Stat(firstDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected first build WorkDir %q to be cleaned up after exit, err = %v", firstDir, err)
	}

	// Start a second debug session and verify StopDebug cleans up WorkDir.
	stopsBefore := dbg.stopCalls.Load()
	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "second StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	secondDir := backend.lastWorkDir()
	if secondDir == firstDir {
		t.Fatal("expected second StartDebug to create a new WorkDir")
	}

	ctrl.StopDebug()
	if ctrl.Snapshot().DebugState != DebugIdle {
		t.Fatal("expected DebugIdle after StopDebug")
	}
	if dbg.stopCalls.Load() <= stopsBefore {
		t.Fatalf("expected StopDebug() to call dbg.Stop(), stopsBefore=%d stopsAfter=%d", stopsBefore, dbg.stopCalls.Load())
	}
	if _, err := os.Stat(secondDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected StopDebug() to remove tracked build WorkDir %q, err = %v", secondDir, err)
	}

	// Start a third debug session and verify Close() stops debugger and cleans up WorkDir.
	stopsBefore = dbg.stopCalls.Load()
	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "third StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	thirdDir := backend.lastWorkDir()

	ctrl.Close()
	ctrl.Close() // idempotent

	if dbg.stopCalls.Load() <= stopsBefore {
		t.Fatalf("expected Close() to call dbg.Stop(), stopsBefore=%d stopsAfter=%d", stopsBefore, dbg.stopCalls.Load())
	}
	if _, err := os.Stat(thirdDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected Close() to remove tracked build WorkDir %q, err = %v", thirdDir, err)
	}
	if invalidations.Load() == 0 {
		t.Fatal("expected invalidate callback to be called during debug lifecycle")
	}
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

	ctrl.RunBuildAndExec("bad_insn\n")
	waitUntil(t, 2*time.Second, "RunBuildAndExec build failure", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "err"
	})

	snap := ctrl.Snapshot()
	if snap.StatusKind != "err" {
		t.Fatalf("StatusKind = %q, want %q", snap.StatusKind, "err")
	}
	if createdDir == "" {
		t.Fatal("expected fake build to create temp dir")
	}
	if _, err := os.Stat(createdDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected RunBuildAndExec to clean up WorkDir %q, err = %v", createdDir, err)
	}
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

	ctrl.RunBuildAndExec("nop\n")
	waitUntil(t, 2*time.Second, "RunBuildAndExec completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})

	snap := ctrl.Snapshot()
	if snap.BinarySize != 8192 {
		t.Fatalf("BinarySize = %d, want 8192", snap.BinarySize)
	}
	if snap.StatusKind != "ok" {
		t.Fatalf("StatusKind = %q, want %q", snap.StatusKind, "ok")
	}
	if !strings.Contains(snap.StatusText, "Exited 7") {
		t.Fatalf("StatusText = %q, want substring %q", snap.StatusText, "Exited 7")
	}
	if !slices.Contains(snap.Logs, "│ hello from bin") {
		t.Fatalf("expected stdout log line, logs = %v", snap.Logs)
	}
	if !slices.ContainsFunc(snap.Logs, func(ln string) bool { return strings.Contains(ln, "exit code = 7") }) {
		t.Fatalf("expected exit code log line, logs = %v", snap.Logs)
	}
	if _, err := os.Stat(createdDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected RunBuildAndExec to clean up WorkDir %q, err = %v", createdDir, err)
	}
}

func TestControllerEmptyAndUnavailableBackendsAndDebugger(t *testing.T) {
	// Case 1: nil backends and nil debugger.
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()

	snap := ctrl.Snapshot()
	if snap.Assembler != toolchain.KindGAS {
		t.Fatalf("Assembler = %q, want %q", snap.Assembler, toolchain.KindGAS)
	}
	if !slices.Equal(snap.AssemblerList, []toolchain.Kind{toolchain.KindGAS}) {
		t.Fatalf("AssemblerList = %v, want [gas]", snap.AssemblerList)
	}
	if snap.DebugAvail {
		t.Fatal("DebugAvail = true with nil debugger, want false")
	}
	if kind, ok := ctrl.CycleAssembler(); ok || kind != toolchain.KindGAS {
		t.Fatalf("CycleAssembler() = (%q, %v), want (%q, false)", kind, ok, toolchain.KindGAS)
	}

	ctrl.RunBuildAndExec("nop\n")
	waitUntil(t, 2*time.Second, "RunBuildAndExec unavailable backend", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "err"
	})
	if !strings.Contains(ctrl.Snapshot().StatusText, "unavailable") {
		t.Fatalf("StatusText = %q, want unavailable message", ctrl.Snapshot().StatusText)
	}

	ctrl.StartDebug("nop\n")
	if snap := ctrl.Snapshot(); snap.StatusKind != "err" || snap.DebugState != DebugIdle {
		t.Fatalf("StartDebug with nil debugger produced (StatusKind=%q, DebugState=%v), want (err, DebugIdle)", snap.StatusKind, snap.DebugState)
	}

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

	if ctrl2.Snapshot().DebugAvail {
		t.Fatal("DebugAvail = true with unavailable debugger, want false")
	}
	ctrl2.StartDebug("nop\n")
	if unavailDbg.startCalls.Load() != 0 {
		t.Fatalf("Start called %d times on unavailable debugger, want 0", unavailDbg.startCalls.Load())
	}
	if ctrl2.Snapshot().StatusKind != "err" {
		t.Fatalf("StatusKind = %q, want err", ctrl2.Snapshot().StatusKind)
	}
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
	if snap.DebugState != DebugIdle {
		t.Fatalf("DebugState = %v, want DebugIdle after StopDebug", snap.DebugState)
	}
	if snap.ActiveLine != 0 {
		t.Fatalf("ActiveLine = %d, want 0", snap.ActiveLine)
	}
	if snap.StatusKind != "idle" || snap.StatusText != "Debug stopped" {
		t.Fatalf("Status = (%q, %q), want (idle, Debug stopped)", snap.StatusKind, snap.StatusText)
	}
	if snap.Debug.RIP != 0 {
		t.Fatalf("Debug.RIP = 0x%x, want 0", snap.Debug.RIP)
	}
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
	if got := ctrl.Snapshot().ConfigVersion; got != versionAfterClose {
		t.Fatalf("ConfigVersion changed after Close: got %d, want %d", got, versionAfterClose)
	}
	if got := ctrl.Snapshot().Config.Theme; got == "should-not-apply" {
		t.Fatal("UpdateConfig mutated state after Close")
	}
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
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if saved.Theme != "cvd-safe-dark" {
		t.Errorf("persisted theme = %q, want cvd-safe-dark", saved.Theme)
	}
	if saved.Accessibility.UIScale < 1.69 || saved.Accessibility.UIScale > 1.71 {
		t.Errorf("persisted UIScale = %v, want 1.7", saved.Accessibility.UIScale)
	}

	// UpdateConfigDeferred after Close must be ignored.
	versionAfterClose := ctrl.Snapshot().ConfigVersion
	ctrl.UpdateConfigDeferred(func(cfg *config.Config) {
		cfg.Theme = "should-not-apply"
	})
	if got := ctrl.Snapshot().ConfigVersion; got != versionAfterClose {
		t.Fatalf("ConfigVersion changed after Close: got %d, want %d", got, versionAfterClose)
	}
}

func TestControllerWorkspaceFolderTabsAndSave(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "demo-proj")
	if err := os.MkdirAll(filepath.Join(wsDir, "inc"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "main.asm"), []byte("; main entry\n"), 0o644); err != nil {
		t.Fatalf("WriteFile main.asm: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "inc", "defs.inc"), []byte("%define CODE 7\n"), 0o644); err != nil {
		t.Fatalf("WriteFile defs.inc: %v", err)
	}
	if err := workspace.SaveProjectConfig(wsDir, workspace.ProjectConfig{
		Assembler:    "nasm",
		EntryFile:    "main.asm",
		IncludePaths: []string{"inc"},
		Args:         []string{"--flag", "1"},
	}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}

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
	if initSnap.DocVersion != 1 {
		t.Fatalf("initial DocVersion = %d, want 1", initSnap.DocVersion)
	}
	if len(initSnap.Tabs) != 1 || !initSnap.Tabs[0].Scratch || initSnap.Tabs[0].Title != "main.s" {
		t.Fatalf("initial Tabs = %+v, want single GAS scratch main.s", initSnap.Tabs)
	}
	if initSnap.ActiveContent != toolchain.DefaultSource(toolchain.KindGAS) {
		t.Fatal("initial ActiveContent does not match GAS default source")
	}

	// CycleAssembler on unmodified scratch tab replaces template & bumps DocVersion.
	if next, ok := ctrl.CycleAssembler(); !ok || next != toolchain.KindNASM {
		t.Fatalf("CycleAssembler() = (%q, %v), want (nasm, true)", next, ok)
	}
	afterCycle := ctrl.Snapshot()
	if afterCycle.DocVersion != 2 {
		t.Fatalf("DocVersion after unmodified scratch cycle = %d, want 2", afterCycle.DocVersion)
	}
	if len(afterCycle.Tabs) != 1 || afterCycle.Tabs[0].Title != "main.asm" || afterCycle.Tabs[0].Dirty {
		t.Fatalf("Tabs after cycle = %+v, want clean main.asm", afterCycle.Tabs)
	}

	// Dirty scratch tab must NOT be overwritten by CycleAssembler.
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; custom unsaved scratch\n")
	dirtySnap := ctrl.Snapshot()
	if dirtySnap.DocVersion != 2 {
		t.Fatalf("UpdateTabContent bumped DocVersion to %d, want 2", dirtySnap.DocVersion)
	}
	if !dirtySnap.Tabs[0].Dirty {
		t.Fatal("expected scratch tab Dirty = true after UpdateTabContent")
	}
	if next, ok := ctrl.CycleAssembler(); !ok || next != toolchain.KindGAS {
		t.Fatalf("second CycleAssembler() = (%q, %v), want (gas, true)", next, ok)
	}
	if got := ctrl.Snapshot().ActiveContent; got != "; custom unsaved scratch\n" {
		t.Fatalf("CycleAssembler overwrote dirty scratch content: got %q", got)
	}

	// Open workspace folder asynchronously and verify project/tree/entry state.
	ctrl.SetSessionPath(sessionPath)
	ctrl.OpenFolder(wsDir)
	// The dirty scratch tab holds the folder switch back until it is discarded.
	if ctrl.Snapshot().Unsaved == nil {
		t.Fatal("OpenFolder with a dirty scratch tab was not held back")
	}
	if _, err := ctrl.ResolveUnsaved(UnsavedDiscard); err != nil {
		t.Fatalf("ResolveUnsaved(Discard): %v", err)
	}
	waitUntil(t, 2*time.Second, "OpenFolder completion", func() bool {
		return ctrl.Snapshot().WorkspaceRoot == evalWsDir
	})

	snap := ctrl.Snapshot()
	if snap.WorkspaceName != filepath.Base(evalWsDir) {
		t.Fatalf("WorkspaceName = %q, want %q", snap.WorkspaceName, filepath.Base(evalWsDir))
	}
	if snap.FileTree == nil || len(snap.FileTree.Children) == 0 {
		t.Fatalf("expected non-empty FileTree, got %+v", snap.FileTree)
	}
	if snap.Project.EntryFile != "main.asm" || snap.Project.Assembler != "nasm" || !slices.Equal(snap.Project.IncludePaths, []string{"inc"}) {
		t.Fatalf("unexpected Project = %+v", snap.Project)
	}
	if snap.Assembler != toolchain.KindNASM {
		t.Fatalf("Assembler = %q, want nasm from .asmide.json", snap.Assembler)
	}
	if snap.ActiveTabID != "main.asm" || snap.ActiveRelPath != "main.asm" || snap.ActiveContent != "; main entry\n" {
		t.Fatalf("active tab = (%q, %q, %q), want main.asm", snap.ActiveTabID, snap.ActiveRelPath, snap.ActiveContent)
	}
	if len(snap.Tabs) != 1 || !snap.Tabs[0].IsEntry || snap.Tabs[0].Dirty || snap.Tabs[0].Scratch {
		t.Fatalf("Tabs after OpenFolder = %+v, want single clean IsEntry main.asm", snap.Tabs)
	}
	// Mutating deep-copied snapshot fields must not affect live controller state.
	snap.Project.IncludePaths[0] = "mutated"
	snap.FileTree.Name = "mutated"
	if ctrl.Snapshot().Project.IncludePaths[0] != "inc" || ctrl.Snapshot().FileTree.Name == "mutated" {
		t.Fatal("Snapshot().Project or FileTree was not deep-copied")
	}

	// UpdateTabContent marks Dirty without changing DocVersion; invalidation fires only when Dirty flips.
	docVerBeforeEdit := snap.DocVersion
	invBeforeEdit := invalidations.Load()
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited entry\n")
	editedSnap := ctrl.Snapshot()
	if editedSnap.DocVersion != docVerBeforeEdit {
		t.Fatalf("UpdateTabContent changed DocVersion from %d to %d", docVerBeforeEdit, editedSnap.DocVersion)
	}
	if !editedSnap.Tabs[0].Dirty || editedSnap.ActiveContent != "; edited entry\n" {
		t.Fatalf("edited state = (dirty=%v, content=%q)", editedSnap.Tabs[0].Dirty, editedSnap.ActiveContent)
	}
	if invalidations.Load() <= invBeforeEdit {
		t.Fatal("expected notify when Dirty flipped false -> true")
	}
	invWhileDirty := invalidations.Load()
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "; edited entry 2\n")
	if invalidations.Load() != invWhileDirty {
		t.Fatal("expected no redraw notification when Dirty stayed true")
	}

	// SaveActiveTab writes atomically to disk and clears Dirty.
	if err := ctrl.SaveActiveTab(); err != nil {
		t.Fatalf("SaveActiveTab() error = %v", err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(wsDir, "main.asm"))
	if err != nil {
		t.Fatalf("ReadFile main.asm: %v", err)
	}
	if string(diskBytes) != "; edited entry 2\n" {
		t.Fatalf("saved main.asm = %q, want %q", string(diskBytes), "; edited entry 2\n")
	}
	if ctrl.Snapshot().Tabs[0].Dirty {
		t.Fatal("expected Dirty = false after SaveActiveTab")
	}

	// CreateFile with templateID creates file, opens tab, and bumps DocVersion.
	docVerBeforeCreate := ctrl.Snapshot().DocVersion
	if err := ctrl.CreateFile("sub/util.s", "gas-start"); err != nil {
		t.Fatalf("CreateFile() error = %v", err)
	}
	afterCreate := ctrl.Snapshot()
	if afterCreate.ActiveTabID != "sub/util.s" || afterCreate.DocVersion <= docVerBeforeCreate {
		t.Fatalf("after CreateFile: ActiveTabID=%q DocVersion=%d (prev %d)", afterCreate.ActiveTabID, afterCreate.DocVersion, docVerBeforeCreate)
	}
	gasTpl, _ := toolchain.TemplateByID("gas-start")
	if afterCreate.ActiveContent != gasTpl.Source {
		t.Fatal("CreateFile did not populate gas-start template source")
	}

	// RenameFile moves on disk, updates open tab in place, and bumps DocVersion.
	docVerBeforeRename := afterCreate.DocVersion
	if err := ctrl.RenameFile("sub/util.s", "sub/math.s"); err != nil {
		t.Fatalf("RenameFile() error = %v", err)
	}
	afterRename := ctrl.Snapshot()
	if afterRename.ActiveTabID != "sub/math.s" || afterRename.DocVersion <= docVerBeforeRename {
		t.Fatalf("after RenameFile: ActiveTabID=%q DocVersion=%d (prev %d)", afterRename.ActiveTabID, afterRename.DocVersion, docVerBeforeRename)
	}
	if _, err := os.Stat(filepath.Join(wsDir, "sub", "math.s")); err != nil {
		t.Fatalf("expected renamed file on disk: %v", err)
	}

	// OpenFile, SelectTab, CloseTab, and verify session.json persistence.
	if err := ctrl.OpenFile("inc/defs.inc"); err != nil {
		t.Fatalf("OpenFile(inc/defs.inc) error = %v", err)
	}
	if got := ctrl.Snapshot().ActiveTabID; got != "inc/defs.inc" {
		t.Fatalf("ActiveTabID = %q, want inc/defs.inc", got)
	}

	docVerBeforeSelect := ctrl.Snapshot().DocVersion
	if !ctrl.SelectTab("main.asm") {
		t.Fatal("SelectTab(main.asm) = false, want true")
	}
	if got := ctrl.Snapshot().DocVersion; got != docVerBeforeSelect+1 {
		t.Fatalf("DocVersion after SelectTab = %d, want %d", got, docVerBeforeSelect+1)
	}
	// Selecting already-active tab must not bump DocVersion.
	if !ctrl.SelectTab("main.asm") {
		t.Fatal("SelectTab(main.asm) second call = false, want true")
	}
	if got := ctrl.Snapshot().DocVersion; got != docVerBeforeSelect+1 {
		t.Fatalf("DocVersion bumped on same-tab SelectTab: got %d, want %d", got, docVerBeforeSelect+1)
	}

	if !ctrl.CloseTab("sub/math.s") {
		t.Fatal("CloseTab(sub/math.s) = false, want true")
	}

	sess, warns, err := workspace.LoadSession(sessionPath)
	if err != nil {
		t.Fatalf("LoadSession error = %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("LoadSession warnings = %v, want none", warns)
	}
	if sess.LastFolder != evalWsDir {
		t.Fatalf("session.LastFolder = %q, want %q", sess.LastFolder, evalWsDir)
	}
	if !slices.Equal(sess.OpenTabs, []string{"main.asm", "inc/defs.inc"}) {
		t.Fatalf("session.OpenTabs = %v, want [main.asm inc/defs.inc]", sess.OpenTabs)
	}
	if sess.ActiveTab != "main.asm" {
		t.Fatalf("session.ActiveTab = %q, want main.asm", sess.ActiveTab)
	}

	// RefreshWorkspace picks up files added externally on disk.
	if err := os.WriteFile(filepath.Join(wsDir, "extra.s"), []byte("nop\n"), 0o644); err != nil {
		t.Fatalf("WriteFile extra.s: %v", err)
	}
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

	// Closing all remaining tabs creates a fallback scratch tab.
	ctrl.CloseTab("main.asm")
	ctrl.CloseTab("inc/defs.inc")
	fallbackSnap := ctrl.Snapshot()
	if len(fallbackSnap.Tabs) != 1 || !fallbackSnap.Tabs[0].Scratch {
		t.Fatalf("Tabs after closing all = %+v, want fallback scratch tab", fallbackSnap.Tabs)
	}
}

func TestControllerBuildUsesProjectConfigIncludePathsAndArgs(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "proj-build")
	if err := os.MkdirAll(filepath.Join(wsDir, "src"), 0o755); err != nil {
		t.Fatalf("MkdirAll src: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(wsDir, "inc"), 0o755); err != nil {
		t.Fatalf("MkdirAll inc: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "src", "main.s"), []byte("# entry source\n"), 0o644); err != nil {
		t.Fatalf("WriteFile main.s: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "inc", "defs.inc"), []byte("# header\n"), 0o644); err != nil {
		t.Fatalf("WriteFile defs.inc: %v", err)
	}
	if err := workspace.SaveProjectConfig(wsDir, workspace.ProjectConfig{
		Assembler:      "gas",
		EntryFile:      "src/main.s",
		IncludePaths:   []string{"inc", "common"},
		Args:           []string{"alpha", "beta"},
		ExtraAsmFlags:  []string{"--warn"},
		ExtraLinkFlags: []string{"-z", "noexecstack"},
		LinkLibc:       true,
	}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}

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
	ctrl.RunBuildAndExec(ctrl.Snapshot().ActiveContent)
	waitUntil(t, 2*time.Second, "RunBuildAndExec workspace project", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})

	req := backend.getLastReq()
	wantEntryAbs := filepath.Join(evalWsDir, "src", "main.s")
	if req.Source != "" {
		t.Fatalf("clean workspace file req.Source = %q, want empty (direct disk path)", req.Source)
	}
	if req.SourcePath != wantEntryAbs {
		t.Fatalf("req.SourcePath = %q, want %q", req.SourcePath, wantEntryAbs)
	}
	if req.WorkDir != evalWsDir {
		t.Fatalf("req.WorkDir = %q, want %q", req.WorkDir, evalWsDir)
	}
	if !slices.Equal(req.IncludePaths, []string{"inc", "common"}) {
		t.Fatalf("req.IncludePaths = %v, want [inc common]", req.IncludePaths)
	}
	if !slices.Equal(req.ExtraAsm, []string{"--warn"}) {
		t.Fatalf("req.ExtraAsm = %v, want [--warn]", req.ExtraAsm)
	}
	if !slices.Equal(req.ExtraLink, []string{"-z", "noexecstack"}) {
		t.Fatalf("req.ExtraLink = %v, want [-z noexecstack]", req.ExtraLink)
	}
	if !req.LinkLibc {
		t.Fatal("req.LinkLibc = false, want true")
	}

	wantOutLine := fmt.Sprintf("│ args=alpha|beta pwd=%s", evalWsDir)
	if !slices.Contains(ctrl.Snapshot().Logs, wantOutLine) {
		t.Fatalf("expected stdout %q in logs, got %v", wantOutLine, ctrl.Snapshot().Logs)
	}

	// 2. StartDebug forwards Args and WorkDir in LaunchSpec.
	ctrl.StartDebug("")
	waitUntil(t, 2*time.Second, "StartDebug project", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	spec := dbg.getLastSpec()
	if !slices.Equal(spec.Args, []string{"alpha", "beta"}) {
		t.Fatalf("LaunchSpec.Args = %v, want [alpha beta]", spec.Args)
	}
	if spec.WorkDir != evalWsDir {
		t.Fatalf("LaunchSpec.WorkDir = %q, want %q", spec.WorkDir, evalWsDir)
	}
	ctrl.StopDebug()

	// 3. Active .inc header falls back to project EntryFile (clean on disk).
	if err := ctrl.OpenFile("inc/defs.inc"); err != nil {
		t.Fatalf("OpenFile(inc/defs.inc) error = %v", err)
	}
	ctrl.RunBuildAndExec(ctrl.Snapshot().ActiveContent)
	waitUntil(t, 2*time.Second, "RunBuildAndExec from .inc tab", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	incReq := backend.getLastReq()
	if incReq.SourcePath != wantEntryAbs || incReq.Source != "" {
		t.Fatalf(".inc fallback BuildRequest = (SourcePath=%q, Source=%q), want (%q, \"\")", incReq.SourcePath, incReq.Source, wantEntryAbs)
	}

	// 4. Active .inc header uses open dirty EntryFile buffer if EntryFile has unsaved edits.
	ctrl.SelectTab("src/main.s")
	ctrl.UpdateTabContent(ctrl.Snapshot().ActiveTabID, "# dirty entry buffer\n")
	ctrl.SelectTab("inc/defs.inc")
	ctrl.RunBuildAndExec(ctrl.Snapshot().ActiveContent)
	waitUntil(t, 2*time.Second, "RunBuildAndExec from .inc with dirty entry", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	dirtyIncReq := backend.getLastReq()
	if dirtyIncReq.SourcePath != wantEntryAbs || dirtyIncReq.Source != "# dirty entry buffer\n" {
		t.Fatalf("dirty entry .inc fallback = (SourcePath=%q, Source=%q), want (%q, dirty)", dirtyIncReq.SourcePath, dirtyIncReq.Source, wantEntryAbs)
	}

	// 4b. Scratch tabs inside a link_libc:true workspace must isolate LinkLibc to the scratch template.
	startScratch := ctrl.NewScratchTab("gas-start")
	if !startScratch.Scratch {
		t.Fatalf("expected scratch tab for gas-start, got %+v", startScratch)
	}
	ctrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "RunBuildAndExec gas-start scratch inside libc workspace", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	if got := backend.getLastReq(); got.LinkLibc {
		t.Fatal("gas-start scratch tab inside link_libc:true workspace built with LinkLibc = true, want false")
	}

	mainScratch := ctrl.NewScratchTab("gas-main")
	if !mainScratch.Scratch {
		t.Fatalf("expected scratch tab for gas-main, got %+v", mainScratch)
	}
	ctrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "RunBuildAndExec gas-main scratch inside libc workspace", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	if got := backend.getLastReq(); !got.LinkLibc {
		t.Fatal("gas-main scratch tab inside link_libc:true workspace built with LinkLibc = false, want true")
	}

	// 5. NewScratchTab("gas-main") sets LinkLibc: true even without a workspace/.asmide.json,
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
	if !doc.Scratch || doc.Title != "main.s" {
		t.Fatalf("NewScratchTab(gas-main) = %+v", doc)
	}
	scratchCtrl.RunBuildAndExec("")
	waitUntil(t, 2*time.Second, "RunBuildAndExec gas-main scratch", func() bool {
		s := scratchCtrl.Snapshot()
		return !s.Busy && s.StatusKind == "ok"
	})
	scratchReq := scratchBackend.getLastReq()
	if !scratchReq.LinkLibc {
		t.Fatal("NewScratchTab(gas-main) did not set BuildRequest.LinkLibc = true")
	}
	if scratchReq.Source != doc.Content {
		t.Fatal("NewScratchTab(gas-main) did not build scratch tab source")
	}

	nasmDoc := scratchCtrl.NewScratchTab("nasm-main")
	if !nasmDoc.Scratch || nasmDoc.Title != "main.asm" {
		t.Fatalf("NewScratchTab(nasm-main) = %+v", nasmDoc)
	}
	if got := scratchCtrl.Snapshot().Assembler; got != toolchain.KindNASM {
		t.Fatalf("Assembler after NewScratchTab(nasm-main) = %q, want nasm", got)
	}
}

func TestControllerStartupSessionRestore(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "restored-ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "main.s"), []byte("# main\n"), 0o644); err != nil {
		t.Fatalf("WriteFile main.s: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "helper.s"), []byte("# helper\n"), 0o644); err != nil {
		t.Fatalf("WriteFile helper.s: %v", err)
	}
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}

	sessionPath := filepath.Join(tmp, "session.json")
	if err := workspace.SaveSession(sessionPath, workspace.SessionState{
		LastFolder: wsDir,
		OpenTabs:   []string{"main.s", "helper.s"},
		ActiveTab:  "helper.s",
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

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
	if snap.ActiveTabID != "helper.s" || snap.ActiveContent != "# helper\n" {
		t.Fatalf("restored active tab = (%q, %q), want helper.s", snap.ActiveTabID, snap.ActiveContent)
	}
	var tabIDs []string
	for _, tab := range snap.Tabs {
		tabIDs = append(tabIDs, tab.ID)
	}
	if !slices.Equal(tabIDs, []string{"main.s", "helper.s"}) {
		t.Fatalf("restored Tabs = %v, want [main.s helper.s]", tabIDs)
	}

	// Missing folder in session must leave default scratch tab untouched.
	missingSession := filepath.Join(tmp, "missing-session.json")
	if err := workspace.SaveSession(missingSession, workspace.SessionState{
		LastFolder: filepath.Join(tmp, "does-not-exist"),
		OpenTabs:   []string{"main.s"},
		ActiveTab:  "main.s",
	}); err != nil {
		t.Fatalf("SaveSession missing: %v", err)
	}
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
	if snap2.WorkspaceRoot != "" {
		t.Fatalf("WorkspaceRoot = %q, want empty when restored folder missing", snap2.WorkspaceRoot)
	}
	if len(snap2.Tabs) != 1 || !snap2.Tabs[0].Scratch {
		t.Fatalf("Tabs = %+v, want initial scratch tab untouched", snap2.Tabs)
	}
}

func TestControllerOpenPathFileAndDir(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "open-path")
	subDir := filepath.Join(wsDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "a.s"), []byte("# a\n"), 0o644); err != nil {
		t.Fatalf("WriteFile a.s: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "b.s"), []byte("# b\n"), 0o644); err != nil {
		t.Fatalf("WriteFile b.s: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "other.s"), []byte("# other\n"), 0o644); err != nil {
		t.Fatalf("WriteFile other.s: %v", err)
	}
	evalWsDir, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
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
	if got := ctrl.Snapshot().ActiveContent; got != "# b\n" {
		t.Fatalf("ActiveContent = %q, want %q", got, "# b\n")
	}

	// OpenPath with a directory opens that directory and its first assembly file.
	ctrl.OpenPath(subDir)
	waitUntil(t, 2*time.Second, "OpenPath dir completion", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalSubDir && s.ActiveTabID == "other.s"
	})
	if got := ctrl.Snapshot().ActiveContent; got != "# other\n" {
		t.Fatalf("ActiveContent = %q, want %q", got, "# other\n")
	}

	// OpenPath with a symlink pointing to a regular file in another directory resolves and focuses the target.
	linkDir := filepath.Join(tmp, "links")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatalf("MkdirAll links: %v", err)
	}
	linkPath := filepath.Join(linkDir, "alias.s")
	if err := os.Symlink(filepath.Join(wsDir, "a.s"), linkPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	ctrl.OpenPath(linkPath)
	waitUntil(t, 2*time.Second, "OpenPath symlink completion", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalWsDir && s.ActiveTabID == "a.s"
	})
	if got := ctrl.Snapshot().ActiveContent; got != "# a\n" {
		t.Fatalf("ActiveContent via symlink = %q, want %q", got, "# a\n")
	}
}

func TestControllerOpenFolderStopsActiveDebugSession(t *testing.T) {
	tmp := t.TempDir()
	ws1 := filepath.Join(tmp, "ws1")
	ws2 := filepath.Join(tmp, "ws2")
	for _, dir := range []string{ws1, ws2} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll %q: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws1, "first.s"), []byte("nop\n"), 0o644); err != nil {
		t.Fatalf("WriteFile first.s: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws2, "second.s"), []byte("nop\n"), 0o644); err != nil {
		t.Fatalf("WriteFile second.s: %v", err)
	}
	evalWS1, err := filepath.EvalSymlinks(ws1)
	if err != nil {
		t.Fatalf("EvalSymlinks ws1: %v", err)
	}
	evalWS2, err := filepath.EvalSymlinks(ws2)
	if err != nil {
		t.Fatalf("EvalSymlinks ws2: %v", err)
	}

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

	ctrl.StartDebug("")
	waitUntil(t, 2*time.Second, "debug active in ws1", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	buildDir := backend.lastWorkDir()
	if buildDir == "" {
		t.Fatal("expected build WorkDir while debugging")
	}
	if _, err := os.Stat(buildDir); err != nil {
		t.Fatalf("expected build WorkDir %q to exist while debugging: %v", buildDir, err)
	}

	stopsBefore := dbg.stopCalls.Load()
	// Opening ws2 (same GAS assembler) must stop the active debug session and clean up its build dir.
	ctrl.OpenFolder(ws2)
	waitUntil(t, 2*time.Second, "ws2 opened and debug stopped", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceRoot == evalWS2 && s.DebugState == DebugIdle
	})

	snap := ctrl.Snapshot()
	if snap.DebugState != DebugIdle || snap.ActiveLine != 0 || snap.Debug.RIP != 0 {
		t.Fatalf("debug state not cleared after OpenFolder: state=%v line=%d rip=0x%x", snap.DebugState, snap.ActiveLine, snap.Debug.RIP)
	}
	if snap.StatusKind != statusIdle || snap.StatusText != "Ready" {
		t.Fatalf("status after stopping debug on OpenFolder = (%q, %q), want (idle, Ready)", snap.StatusKind, snap.StatusText)
	}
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
	ctrl.RunBuildAndExec(src)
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
			waitUntil(t, 15*time.Second, "the limit to end the program", func() bool {
				return strings.HasPrefix(lastLog(ctrl), "[run] stopped the program after 1s of processor time")
			})
			if snap := ctrl.Snapshot(); snap.StatusText != "Timed out (1s)" || snap.ProgramRunning {
				t.Errorf("status = %q, running = %v; want timed out", snap.StatusText, snap.ProgramRunning)
			}
		})
	}
}

// Time spent waiting for input does not count towards the Run limit.
func TestRunLimitSkipsWaitingForInput(t *testing.T) {
	t.Parallel()
	ctrl := runGAS(t, gasReadExitSrc, 1)
	waitUntil(t, 5*time.Second, "program running", func() bool { return ctrl.Snapshot().ProgramRunning })
	time.Sleep(1500 * time.Millisecond)
	ctrl.RunTestcases("")
	if !strings.HasPrefix(lastLog(ctrl), "[run] a program is still running") {
		t.Errorf("Run Testcases beside a waiting program logged %q, want how to end it", lastLog(ctrl))
	}
	if err := ctrl.SendConsoleInput("abc"); err != nil {
		t.Fatalf("SendConsoleInput after the limit: %v", err)
	}
	waitUntil(t, 5*time.Second, "exit with the byte count", func() bool {
		return strings.HasPrefix(lastLog(ctrl), "[run] exit code = 4 ")
	})
}

func TestRunPromptWithoutNewline(t *testing.T) {
	ctrl := runGAS(t, gasPromptSrc, 5)
	waitUntil(t, 5*time.Second, `prompt "│ Enter: " shown before input`, func() bool {
		return lastLog(ctrl) == "│ Enter: "
	})
	if !ctrl.Snapshot().ProgramRunning {
		t.Fatal("ProgramRunning = false while the program waits for input")
	}
	if err := ctrl.SendConsoleInput("x"); err != nil {
		t.Fatalf("SendConsoleInput: %v", err)
	}
	waitUntil(t, 5*time.Second, "run completes", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && !s.ProgramRunning && hasLogContaining(s.Logs, "[run] exit code = 0")
	})
	if logs := ctrl.Snapshot().Logs; !slices.Contains(logs, "│ Enter: x") {
		t.Fatalf("expected the echoed input on the prompt line, logs = %q", logs)
	}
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
	if bye < 0 || exit < 0 || bye > exit {
		t.Fatalf(`"│ bye" at %d, exit line at %d; want output before exit, logs = %q`, bye, exit, logs)
	}
}

func TestRunOutputFloodBounded(t *testing.T) {
	ctrl := runGAS(t, gasFloodSrc, 0)
	waitUntil(t, 5*time.Second, "flood program running", func() bool { return ctrl.Snapshot().ProgramRunning })
	time.Sleep(time.Second)

	if n := len(ctrl.Snapshot().Logs); n > maxLogLines {
		t.Fatalf("len(Logs) = %d, want <= %d", n, maxLogLines)
	}
	start := time.Now()
	for range 100 {
		_ = ctrl.Snapshot()
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("100 Snapshot calls took %v under output flood, want <= 1s", d)
	}

	ctrl.StopDebug()
	waitUntil(t, 2*time.Second, "StopDebug ends the run", func() bool {
		s := ctrl.Snapshot()
		return !s.ProgramRunning && !s.Busy
	})
	if !hasLogContaining(ctrl.Snapshot().Logs, "[run] stopped") {
		t.Fatalf("expected [run] stopped, logs tail = %q", lastLog(ctrl))
	}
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
		if err := ctrl.SendConsoleEOF(); err != nil {
			t.Fatalf("SendConsoleEOF: %v", err)
		}
		waitUntil(t, 5*time.Second, "read(0) returns 0 at EOF", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[run] exit code = 0")
		})
	})
}

func TestConsoleInputWithoutProgram(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	if err := ctrl.SendConsoleInput("x"); !errors.Is(err, ErrNoProgram) {
		t.Fatalf("SendConsoleInput without a program = %v, want ErrNoProgram", err)
	}
	if err := ctrl.SendConsoleEOF(); !errors.Is(err, ErrNoProgram) {
		t.Fatalf("SendConsoleEOF without a program = %v, want ErrNoProgram", err)
	}

	ran := runGAS(t, gasByeSrc, 5)
	waitUntil(t, 5*time.Second, "run completes", func() bool {
		s := ran.Snapshot()
		return !s.Busy && hasLogContaining(s.Logs, "[run] exit code")
	})
	if err := ran.SendConsoleInput("x"); !errors.Is(err, ErrNoProgram) {
		t.Fatalf("SendConsoleInput after the run = %v, want ErrNoProgram", err)
	}
}

func TestAppendProgramOutputPartialLines(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.ClearLogs()

	for _, chunk := range []string{"a", "b\nc", "\n"} {
		ctrl.appendProgramOutput(chunk)
	}
	if got, want := ctrl.Snapshot().Logs, []string{"│ ab", "│ c"}; !slices.Equal(got, want) {
		t.Fatalf("logs = %q, want %q", got, want)
	}

	ctrl.ClearLogs()
	ctrl.appendProgramOutput("p")
	ctrl.AppendLog("[x]")
	ctrl.appendProgramOutput("q")
	if got, want := ctrl.Snapshot().Logs, []string{"│ p", "[x]", "│ q"}; !slices.Equal(got, want) {
		t.Fatalf("AppendLog must close the open program line: logs = %q, want %q", got, want)
	}

	ctrl.ClearLogs()
	ctrl.appendProgramOutput(strings.Repeat("é", 5000))
	want := []string{"│ " + strings.Repeat("é", maxProgramLineRunes), "│ " + strings.Repeat("é", 5000-maxProgramLineRunes)}
	if got := ctrl.Snapshot().Logs; !slices.Equal(got, want) {
		t.Fatalf("5000-rune chunk split into %d lines, want 4096 + 904 runes", len(got))
	}
	ctrl.appendProgramOutput("é")
	if got := ctrl.Snapshot().Logs; len(got) != 2 || got[1] != want[1]+"é" {
		t.Fatal("the remainder line must stay open")
	}

	// A line of exactly 4,096 runes whose newline arrives in the next read
	// must not leave an empty program line behind.
	ctrl.ClearLogs()
	ctrl.appendProgramOutput(strings.Repeat("y", maxProgramLineRunes))
	ctrl.appendProgramOutput("\nz")
	if got, want := ctrl.Snapshot().Logs, []string{"│ " + strings.Repeat("y", maxProgramLineRunes), "│ z"}; !slices.Equal(got, want) {
		t.Fatalf("4096-rune line + newline gave %d lines %q..., want 2", len(got), got[len(got)-1])
	}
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
		if got := completeRunePrefix(tc.in); got != tc.want {
			t.Errorf("completeRunePrefix(%x) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// openFDs counts this process's open file descriptors.
func openFDs(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatalf("cannot list /proc/self/fd: %v", err)
	}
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
		if err := ctrl.SendConsoleInput("x"); !errors.Is(err, ErrNoProgram) {
			t.Fatalf("SendConsoleInput after the session = %v, want ErrNoProgram", err)
		}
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
		ctrl.StartDebug("nop\n")
		started(t, ctrl)
		tty := dbg.getLastSpec().TTY
		if !strings.HasPrefix(tty, "/dev/pts/") {
			t.Fatalf("LaunchSpec.TTY = %q, want /dev/pts/N", tty)
		}
		if err := ctrl.SendConsoleInput("x"); err != nil {
			t.Fatalf("SendConsoleInput during the session: %v", err)
		}
		// Play the inferior: write a last line, then exit.
		inferior, err := os.OpenFile(tty, os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("open %s: %v", tty, err)
		}
		_, _ = inferior.WriteString("bye\n")
		_ = inferior.Close()
		dbg.send(debug.Event{Kind: debug.EventExited, ExitCode: 3})
		waitUntil(t, 3*time.Second, "exit logged", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[debug] exited with code 3")
		})
		logs := ctrl.Snapshot().Logs
		bye := logIndex(logs, func(l string) bool { return l == "│ bye" })
		exit := logIndex(logs, func(l string) bool { return strings.HasPrefix(l, "[debug] exited") })
		if bye < 0 || bye > exit {
			t.Fatalf(`"│ bye" at %d, exit line at %d; want output first, logs = %q`, bye, exit, logs)
		}
		released(t, ctrl, base)
	})

	t.Run("channel closed", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n")
		started(t, ctrl)
		dbg.closeEvents()
		released(t, ctrl, base)
	})

	t.Run("stop", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n")
		started(t, ctrl)
		ctrl.StopDebug()
		released(t, ctrl, base)
	})

	t.Run("restart", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n")
		started(t, ctrl)
		ctrl.RestartDebug("nop\n")
		waitUntil(t, 2*time.Second, "restarted session", func() bool { return dbg.startCalls.Load() == 2 })
		started(t, ctrl)
		waitUntil(t, 3*time.Second, "only the new console stays open", func() bool { return openFDs(t) == base+2 })
		ctrl.StopDebug()
		released(t, ctrl, base)
	})

	t.Run("start failure", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, startErr: errors.New("boom")}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n")
		waitUntil(t, 2*time.Second, "start failure reported", func() bool {
			return hasLogContaining(ctrl.Snapshot().Logs, "[debug] boom")
		})
		released(t, ctrl, base)
	})

	t.Run("stale start", func(t *testing.T) {
		gate := make(chan struct{})
		dbg := &fakeDebugEngine{available: true, startGate: gate, startEvents: entry}
		ctrl, base := newCtrl(t, dbg)
		ctrl.StartDebug("nop\n")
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
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for name, body := range map[string]string{
		"main.s":  ".include \"lib.inc\"\n_start:\n    call add_one\n",
		"lib.inc": "add_one:\n    inc %rax\n    ret\n",
	} {
		if err := os.WriteFile(filepath.Join(wsDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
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
	if err := ctrl.OpenFile("lib.inc"); err != nil {
		t.Fatalf("OpenFile(lib.inc): %v", err)
	}
	if ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 2) {
		t.Fatal("lib.inc shows main.s's breakpoint on line 3")
	}
	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 1) // lib.inc line 2
	if !ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 1) || !slices.Equal(ctrl.Snapshot().Breakpoints, []int{2}) {
		t.Fatalf("lib.inc breakpoints = %v, want [2]", ctrl.Snapshot().Breakpoints)
	}
	if !ctrl.SelectTab("main.s") {
		t.Fatal("SelectTab(main.s) failed")
	}
	if ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 1) || !ctrl.HasBreakpoint(ctrl.Snapshot().ActiveTabID, 2) || !slices.Equal(ctrl.Snapshot().Breakpoints, []int{3}) {
		t.Fatalf("main.s breakpoints = %v, want [3]", ctrl.Snapshot().Breakpoints)
	}

	ctrl.StartDebug("")
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	want := []debug.Breakpoint{
		{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 3},
		{File: filepath.Join(root, "lib.inc"), Line: 2},
	}
	slices.SortFunc(want, compareBreakpoints)
	if got := dbg.getLastSpec().Breakpoints; !slices.Equal(got, want) {
		t.Fatalf("LaunchSpec.Breakpoints = %v, want %v", got, want)
	}
}

func TestBreakpointToggleWhileDebuggingUpdatesEngine(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n")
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

	ctrl.StartDebug("nop\n")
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

	ctrl.StartDebug("")
	waitUntil(t, 2*time.Second, "entry stop in main.s", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped && s.ActiveTabID == "main.s" && s.ActiveLine == 1
	})

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: root + "/lib.inc", Line: 2, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "tab switched to lib.inc", func() bool {
		s := ctrl.Snapshot()
		return s.ActiveTabID == "lib.inc" && s.ActiveLine == 2
	})
	if st := ctrl.Snapshot().StatusText; st != "Paused @ line 2 (RIP 0x401000)" {
		t.Fatalf("StatusText = %q, want %q", st, "Paused @ line 2 (RIP 0x401000)")
	}

	// The stop line belongs to lib.inc only.
	ctrl.SelectTab("main.s")
	if got := ctrl.Snapshot().ActiveLine; got != 0 {
		t.Fatalf("ActiveLine on main.s = %d, want 0", got)
	}

	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: 0x7ffff7fe3290}})
	waitUntil(t, 2*time.Second, "unmapped stop status", func() bool {
		return ctrl.Snapshot().StatusText == "Paused @ 0x7ffff7fe3290 (no source)"
	})
	if s := ctrl.Snapshot(); s.ActiveTabID != "main.s" || s.ActiveLine != 0 {
		t.Fatalf("after unmapped stop: tab %q line %d, want main.s/0", s.ActiveTabID, s.ActiveLine)
	}
}

// TestEditsBindToLoadedTab covers a stop switching tabs between the UI's
// snapshot and its edit/F9: both must land on the tab the editor holds.
func TestEditsBindToLoadedTab(t *testing.T) {
	ctrl, _, _ := newBreakpointWorkspace(t, &fakeDebugEngine{available: true})
	loaded := ctrl.Snapshot() // the editor holds main.s
	if err := ctrl.OpenFile("lib.inc"); err != nil {
		t.Fatalf("OpenFile(lib.inc): %v", err)
	}

	typed := loaded.ActiveContent + "; typed\n"
	ctrl.UpdateTabContent(loaded.ActiveTabID, typed)
	ctrl.ToggleBreakpoint(loaded.ActiveTabID, 2)

	ctrl.mu.Lock()
	lib, _ := ctrl.ws.DocumentByID("lib.inc")
	main, _ := ctrl.ws.DocumentByID("main.s")
	libBPs, mainBPs := len(ctrl.breakpoints["lib.inc"]), len(ctrl.breakpoints["main.s"])
	ctrl.mu.Unlock()
	if lib.Dirty || lib.Content != "add_one:\n    inc %rax\n    ret\n" {
		t.Fatalf("lib.inc = %q (dirty %v), want untouched", lib.Content, lib.Dirty)
	}
	if !main.Dirty || main.Content != typed {
		t.Fatalf("main.s = %q (dirty %v), want the typed text", main.Content, main.Dirty)
	}
	if libBPs != 0 || mainBPs != 1 {
		t.Fatalf("breakpoints lib.inc=%d main.s=%d, want 0 and 1", libBPs, mainBPs)
	}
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

	ctrl.StartDebug("")
	stopped("entry stop in main.s")
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: root + "/lib.inc", Line: 2, RIP: 0x401000}})
	waitUntil(t, 2*time.Second, "tab switched to lib.inc", func() bool {
		return ctrl.Snapshot().ActiveTabID == "lib.inc"
	})

	const edited = ".include \"lib.inc\"\n_start:\n    call add_one\n    nop\n"
	ctrl.UpdateTabContent("main.s", edited) // unsaved edit in the program's tab
	ctrl.RestartDebug(ctrl.Snapshot().ActiveContent)
	stopped("restarted session")
	if req := backend.getLastReq(); filepath.Base(req.SourcePath) != "main.s" || req.Source != edited {
		t.Fatalf("restart built %q from %q, want main.s from its buffer", filepath.Base(req.SourcePath), req.Source)
	}

	dbg.send(debug.Event{Kind: debug.EventExited})
	waitUntil(t, 2*time.Second, "session ended", func() bool {
		return ctrl.Snapshot().DebugState == DebugIdle
	})
	ctrl.SelectTab("lib.inc")
	ctrl.RestartDebug("")
	stopped("idle restart")
	if got := filepath.Base(backend.getLastReq().SourcePath); got != "lib.inc" {
		t.Fatalf("idle restart built %q, want lib.inc", got)
	}
}

func TestBreakpointsFollowRenameAndResetOnFolderSwitch(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _, _ := newBreakpointWorkspace(t, dbg)

	ctrl.ToggleBreakpoint(ctrl.Snapshot().ActiveTabID, 2)
	if err := ctrl.RenameFile("main.s", "start.s"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if s := ctrl.Snapshot(); s.ActiveTabID != "start.s" || !slices.Equal(s.Breakpoints, []int{3}) {
		t.Fatalf("after rename: tab %q breakpoints %v, want start.s [3]", s.ActiveTabID, s.Breakpoints)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "start.s"), []byte("nop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctrl.OpenFolder(other)
	waitUntil(t, 2*time.Second, "second folder open", func() bool {
		s := ctrl.Snapshot()
		return s.WorkspaceName == filepath.Base(other) && s.ActiveTabID == "start.s"
	})
	if bps := ctrl.Snapshot().Breakpoints; len(bps) != 0 {
		t.Fatalf("breakpoints after folder switch = %v, want none", bps)
	}
	ctrl.StartDebug("")
	waitUntil(t, 2*time.Second, "debug stopped", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	if bps := dbg.getLastSpec().Breakpoints; len(bps) != 0 {
		t.Fatalf("LaunchSpec.Breakpoints after folder switch = %v, want none", bps)
	}
}

func TestBreakpointToggleDuringStartingUpdatesEngine(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{available: true} // no entry stop: the session stays DebugStarting
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{backend}, dbg, nil)
	defer ctrl.Close()

	ctrl.StartDebug("nop\n")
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
		if got := expandTabs(tc.in, tc.col); got != tc.want {
			t.Errorf("expandTabs(%q, %d) = %q, want %q", tc.in, tc.col, got, tc.want)
		}
	}

	if got, want := gdbLogLines("10\tmov $1, %rax\n"), []string{"[gdb] 10      mov $1, %rax"}; !slices.Equal(got, want) {
		t.Errorf("gdbLogLines = %q, want %q", got, want)
	}

	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	ctrl.ClearLogs()
	ctrl.appendProgramOutput("ab")
	ctrl.appendProgramOutput("\tc\n\td\n")
	if got, want := ctrl.Snapshot().Logs, []string{"│ ab      c", "│         d"}; !slices.Equal(got, want) {
		t.Fatalf("program tabs: logs = %q, want %q", got, want)
	}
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

	ctrl.StartDebug("")
	stopped("entry stop in main.s")
	if got := ctrl.Snapshot().ActiveLine; got != 1 {
		t.Fatalf("ActiveLine before rename = %d, want 1", got)
	}
	if err := ctrl.RenameFile("main.s", "start.s"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if got := ctrl.Snapshot().ActiveLine; got != 1 {
		t.Fatalf("ActiveLine after rename = %d, want 1 (the stop marker follows the file)", got)
	}

	ctrl.SelectTab("lib.inc")
	ctrl.RestartDebug("")
	stopped("restarted session")
	if got := filepath.Base(backend.getLastReq().SourcePath); got != "start.s" {
		t.Fatalf("restart after rename built %q, want start.s", got)
	}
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
		if (err != nil) != tc.err || (!tc.err && got != tc.want) {
			t.Errorf("ParseUintValue(%q) = (0x%x, %v), want (0x%x, err=%v)", tc.in, got, err, tc.want, tc.err)
		}
	}

	got, err := ParseHexBytes("de ad be ef")
	if err != nil || string(got) != "\xde\xad\xbe\xef" {
		t.Fatalf("ParseHexBytes spaced = (%x, %v), want deadbeef", got, err)
	}
	got, err = ParseHexBytes("dead01")
	if err != nil || string(got) != "\xde\xad\x01" {
		t.Fatalf("ParseHexBytes compact = (%x, %v), want dead01", got, err)
	}
	for _, bad := range []string{"", "   ", "abc", "zz", strings.Repeat("aa", 65)} {
		if _, err := ParseHexBytes(bad); err == nil {
			t.Errorf("ParseHexBytes(%q) succeeded, want error", bad)
		}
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
	if calls := eng.getCalls(); len(calls) != 0 {
		t.Fatalf("expected no engine calls while idle, got %v", calls)
	}

	ctrl.StartDebug("mov $0, %eax\n")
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

	if ctrl.Snapshot().SIMDFormat != debug.SIMDFmtF32 {
		t.Fatalf("default SIMDFormat = %q, want f32", ctrl.Snapshot().SIMDFormat)
	}
	ctrl.CycleSIMDFormat()
	if ctrl.Snapshot().SIMDFormat != debug.SIMDFmtF64 {
		t.Fatalf("cycled SIMDFormat = %q, want f64", ctrl.Snapshot().SIMDFormat)
	}
	ctrl.SetSIMDFormat(debug.SIMDFmtF32)

	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	txt := FormatSIMDText(ctrl.Snapshot().Debug.SIMD, nil, debug.SIMDFmtF32)
	if !strings.Contains(txt, "* XMM0") || !strings.Contains(txt, "[f32] 1") {
		t.Fatalf("FormatSIMDText = %q", txt)
	}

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

	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	for _, name := range []string{"v0", "v1", "v2", "v3"} {
		ctrl.AddWatchpoint(name, 8, debug.WatchWrite)
	}
	waitUntil(t, 2*time.Second, "4 watchpoints", func() bool { return len(ctrl.Snapshot().Watchpoints) == 4 })
	if ctrl.Snapshot().WatchLimit != debug.MaxHardwareWatchpoints {
		t.Fatalf("WatchLimit = %d, want %d", ctrl.Snapshot().WatchLimit, debug.MaxHardwareWatchpoints)
	}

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

	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "syscall enriched", func() bool {
		return ctrl.Snapshot().LastSyscall != nil
	})
	info := ctrl.Snapshot().LastSyscall
	if info.Name != "write" || len(info.ArgNames) != 3 {
		t.Fatalf("LastSyscall = %+v, want write with 3 arg names", info)
	}
	if !slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool { return strings.Contains(s, "[syscall] entry write") }) {
		t.Fatalf("expected [syscall] log line, got %v", ctrl.Snapshot().Logs)
	}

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

	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "crash snapshot", func() bool {
		return ctrl.Snapshot().Debug.Crash != nil
	})
	snap := ctrl.Snapshot()
	snap.Debug.Crash.Summary = "mutated"
	if ctrl.Snapshot().Debug.Crash.Summary == "mutated" {
		t.Fatal("cloneDebugSnapshot did not deep-copy Crash")
	}
	if !slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool { return strings.Contains(s, "[crash] Null pointer") }) {
		t.Fatalf("expected [crash] log line, got %v", ctrl.Snapshot().Logs)
	}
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

	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "DebugStopped", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })

	activeID := ctrl.Snapshot().ActiveTabID
	ctrl.SetNextInstructionAtLine(activeID, 4) // 1-based line 5
	waitUntil(t, 2*time.Second, "no match logged", func() bool {
		return slices.ContainsFunc(ctrl.Snapshot().Logs, func(s string) bool {
			return strings.Contains(s, "no disassembled instruction for cursor line in this file")
		})
	})
	if slices.ContainsFunc(eng.getCalls(), func(c string) bool { return strings.HasPrefix(c, "set-pc:") }) {
		t.Fatalf("SetNextInstructionAtLine jumped to another file's line: calls=%v", eng.getCalls())
	}

	txt := FormatWatchpointsText([]debug.Watchpoint{{ID: 1, Spec: debug.WatchpointSpec{Width: 4, Kind: debug.WatchAccess}, Wrapped: "*(unsigned int*)&(x)"}})
	if !strings.Contains(txt, "#1 [RW 4B] *(unsigned int*)&(x)") {
		t.Fatalf("FormatWatchpointsText = %q", txt)
	}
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

	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "abi logged", func() bool {
		return slices.Contains(ctrl.Snapshot().Logs, "[abi] callee-saved rbx changed")
	})
	if got := ctrl.Snapshot().Debug.ABI.Violations; len(got) != 1 {
		t.Fatalf("Debug.ABI.Violations = %+v", got)
	}

	eng.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 2, RIP: 0x401002, StopReason: "refresh",
		ABI: debug.ABIReport{Checked: true, Violations: []debug.ABIViolation{abiViolation("refresh must not log")}},
	}})
	waitUntil(t, 2*time.Second, "refresh stop", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401002 })
	if n := logCount(ctrl.Snapshot().Logs, "refresh must not log"); n != 0 {
		t.Fatalf("refresh stop logged %d [abi] lines", n)
	}
}

func TestABICheckPausedAndResumedLoggedOnce(t *testing.T) {
	eng := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000, ABI: debug.ABIReport{Checked: true}}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()
	ctrl.StartDebug("mov $0, %eax\n")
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
	if n := logCount(logs, "[abi] checks paused: shadow stack cleared by Continue"); n != 1 {
		t.Fatalf("paused logged %d times, want 1: %v", n, logs)
	}
}

func TestToggleABICheckSilences(t *testing.T) {
	eng := &fakeDebugEngine{
		available:   true,
		startEvents: stoppedAt(debug.Snapshot{Line: 1, RIP: 0x401000, ABI: debug.ABIReport{Checked: true}}),
	}
	fb := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := NewController(config.DefaultConfig(), "", "", []toolchain.Backend{fb}, eng, nil)
	defer ctrl.Close()
	if !ctrl.Snapshot().ABICheck {
		t.Fatal("ABICheck should default to true")
	}
	ctrl.ToggleABICheck()
	if ctrl.Snapshot().ABICheck {
		t.Fatal("ToggleABICheck did not turn the checker off")
	}
	ctrl.StartDebug("mov $0, %eax\n")
	waitUntil(t, 2*time.Second, "entry stop", func() bool { return ctrl.Snapshot().DebugState == DebugStopped })
	eng.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 2, RIP: 0x401002,
		ABI: debug.ABIReport{Checked: true, Violations: []debug.ABIViolation{abiViolation("silenced")}},
	}})
	waitUntil(t, 2*time.Second, "stop", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401002 })
	if n := logCount(ctrl.Snapshot().Logs, "[abi]"); n != 0 {
		t.Fatalf("%d [abi] lines logged while the checker is off", n)
	}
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
		if got, ok := ctrl.CycleAssembler(); !ok || got != want {
			t.Fatalf("CycleAssembler() = %q, %v, want %q", got, ok, want)
		}
	}
	snap := ctrl.Snapshot()
	if snap.Tabs[0].Title != "main.s" || snap.ActiveContent != toolchain.DefaultSource(toolchain.KindGAS) {
		t.Errorf("scratch tab on Clang is %q, want main.s with the GAS starter", snap.Tabs[0].Title)
	}
	if got, ok := ctrl.CycleAssembler(); !ok || got != toolchain.KindGAS {
		t.Fatalf("CycleAssembler() = %q, %v, want gas", got, ok)
	}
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
	if before.Assembler != toolchain.KindClang {
		t.Fatalf("a GAS template switched Clang to %q", before.Assembler)
	}
	if got, ok := ctrl.CycleAssembler(); !ok || got != toolchain.KindGAS {
		t.Fatalf("CycleAssembler() = %q, %v, want gas", got, ok)
	}
	after := ctrl.Snapshot()
	if after.ActiveTabID != doc.ID || after.ActiveContent != before.ActiveContent || len(after.Tabs) != len(before.Tabs) {
		t.Errorf("active tab %q of %d after the switch, want the untouched %q of %d", after.ActiveTabID, len(after.Tabs), doc.ID, len(before.Tabs))
	}
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	if !ctrl.scratchLibc[doc.ID] {
		t.Error("the tab no longer links libc")
	}
}
