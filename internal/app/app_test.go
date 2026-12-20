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
	"asm-ide/internal/toolchain"
)

type fakeBackend struct {
	kind      toolchain.Kind
	available bool
	baseDir   string

	mu           sync.Mutex
	buildFn      func(ctx context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error)
	createdDirs  []string
	buildCounter int
}

func (b *fakeBackend) Kind() toolchain.Kind { return b.kind }
func (b *fakeBackend) Available() bool      { return b.available }

func (b *fakeBackend) Build(ctx context.Context, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	b.mu.Lock()
	b.buildCounter++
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
	available bool

	mu          sync.Mutex
	startSnap   debug.Snapshot
	startErr    error
	stepSnap    debug.Snapshot
	stepErr     error
	nextSnap    debug.Snapshot
	nextErr     error
	contSnap    debug.Snapshot
	contErr     error
	contFn      func() (debug.Snapshot, error)
	lastSpec    debug.LaunchSpec
	startCalls  atomic.Int32
	stepCalls   atomic.Int32
	nextCalls   atomic.Int32
	contCalls   atomic.Int32
	stopCalls   atomic.Int32
}

func (e *fakeDebugEngine) getLastSpec() debug.LaunchSpec {
	e.mu.Lock()
	defer e.mu.Unlock()
	return debug.LaunchSpec{
		BinaryPath:  e.lastSpec.BinaryPath,
		SourcePath:  e.lastSpec.SourcePath,
		Breakpoints: slices.Clone(e.lastSpec.Breakpoints),
	}
}

func (e *fakeDebugEngine) Available() bool { return e.available }

func (e *fakeDebugEngine) Start(_ context.Context, spec debug.LaunchSpec) (debug.Snapshot, error) {
	e.startCalls.Add(1)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastSpec = debug.LaunchSpec{
		BinaryPath:  spec.BinaryPath,
		SourcePath:  spec.SourcePath,
		Breakpoints: slices.Clone(spec.Breakpoints),
	}
	return e.startSnap, e.startErr
}

func (e *fakeDebugEngine) StepInstruction() (debug.Snapshot, error) {
	e.stepCalls.Add(1)
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stepSnap, e.stepErr
}

func (e *fakeDebugEngine) NextInstruction() (debug.Snapshot, error) {
	e.nextCalls.Add(1)
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.nextSnap, e.nextErr
}

func (e *fakeDebugEngine) Continue() (debug.Snapshot, error) {
	e.contCalls.Add(1)
	e.mu.Lock()
	fn := e.contFn
	snap, err := e.contSnap, e.contErr
	e.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return snap, err
}

func (e *fakeDebugEngine) ReadMemory(_ uint64, _ int) ([]byte, error) {
	return nil, nil
}

func (e *fakeDebugEngine) Stop() {
	e.stopCalls.Add(1)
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
	ctrl.ToggleBreakpoint(-1)
	if ctrl.HasBreakpoint(-1) {
		t.Fatal("HasBreakpoint(-1) = true, want false")
	}
	if len(ctrl.Snapshot().Breakpoints) != 0 {
		t.Fatalf("Breakpoints = %v, want empty", ctrl.Snapshot().Breakpoints)
	}

	// Toggle 0-based line 4 -> 1-based line 5.
	ctrl.ToggleBreakpoint(4)
	if !ctrl.HasBreakpoint(4) {
		t.Fatal("HasBreakpoint(4) = false, want true")
	}
	if got := ctrl.Snapshot().Breakpoints; !slices.Equal(got, []int{5}) {
		t.Fatalf("Breakpoints = %v, want [5]", got)
	}

	// Adding 0-based line 1 -> sorted [2, 5].
	ctrl.ToggleBreakpoint(1)
	if got := ctrl.Snapshot().Breakpoints; !slices.Equal(got, []int{2, 5}) {
		t.Fatalf("Breakpoints = %v, want [2 5]", got)
	}

	// Toggling line 4 again removes 5.
	ctrl.ToggleBreakpoint(4)
	if ctrl.HasBreakpoint(4) {
		t.Fatal("HasBreakpoint(4) = true after second toggle, want false")
	}
	if got := ctrl.Snapshot().Breakpoints; !slices.Equal(got, []int{2}) {
		t.Fatalf("Breakpoints = %v, want [2]", got)
	}

	// Register decimal toggle.
	if ctrl.Snapshot().ShowDecimal {
		t.Fatal("initial ShowDecimal = true, want false")
	}
	ctrl.ToggleRegisterDecimal()
	if !ctrl.Snapshot().ShowDecimal {
		t.Fatal("ShowDecimal = false after toggle, want true")
	}
	ctrl.ToggleRegisterDecimal()
	if ctrl.Snapshot().ShowDecimal {
		t.Fatal("ShowDecimal = true after second toggle, want false")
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

func TestControllerAsyncDebugFlowAndStop(t *testing.T) {
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}
	dbg := &fakeDebugEngine{
		available: true,
		startSnap: debug.Snapshot{
			Running: true,
			Line:    12,
			RIP:     0x401000,
			RSP:     0x7fffffffde00,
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
		},
		stepSnap: debug.Snapshot{
			Running: true,
			Line:    13,
			RIP:     0x401003,
			RSP:     0x7fffffffde00,
			Registers: []debug.RegisterEntry{
				{Name: "rax", Value: 5, Changed: true},
				{Name: "rip", Value: 0x401003, Changed: true},
			},
			Flags: []debug.FlagEntry{
				{Name: "ZF", Bit: 6, Set: true, Changed: true},
			},
		},
		nextSnap: debug.Snapshot{
			Running: true,
			Line:    14,
			RIP:     0x401008,
			RSP:     0x7fffffffde00,
			Registers: []debug.RegisterEntry{
				{Name: "rax", Value: 5},
				{Name: "rip", Value: 0x401008, Changed: true},
			},
		},
		contSnap: debug.Snapshot{
			Running:   false,
			Exited:    true,
			ExitCode:  15,
			TargetOut: "Hello from x86-64!\n",
		},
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

	ctrl.ToggleBreakpoint(11) // 1-based line 12
	ctrl.StartDebug("nop\n")

	waitUntil(t, 2*time.Second, "StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Debugging
	})

	snap := ctrl.Snapshot()
	if !snap.Debugging {
		t.Fatal("expected Debugging = true after StartDebug")
	}
	if snap.ActiveLine != 12 {
		t.Fatalf("ActiveLine = %d, want 12", snap.ActiveLine)
	}
	if snap.BinarySize != 4096 {
		t.Fatalf("BinarySize = %d, want 4096", snap.BinarySize)
	}
	if snap.Debug.RIP != 0x401000 {
		t.Fatalf("Debug.RIP = 0x%x, want 0x401000", snap.Debug.RIP)
	}
	if gotBPs := dbg.getLastSpec().Breakpoints; !slices.Equal(gotBPs, []int{12}) {
		t.Fatalf("LaunchSpec.Breakpoints = %v, want [12]", gotBPs)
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

	// Step instruction ("si").
	ctrl.StepDebug("si")
	waitUntil(t, 2*time.Second, "StepDebug(si) completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.ActiveLine == 13
	})
	snap = ctrl.Snapshot()
	if snap.Debug.RIP != 0x401003 {
		t.Fatalf("Debug.RIP after si = 0x%x, want 0x401003", snap.Debug.RIP)
	}
	if got := dbg.stepCalls.Load(); got != 1 {
		t.Fatalf("stepCalls = %d, want 1", got)
	}

	// Next instruction ("ni").
	ctrl.StepDebug("ni")
	waitUntil(t, 2*time.Second, "StepDebug(ni) completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.ActiveLine == 14
	})
	snap = ctrl.Snapshot()
	if snap.Debug.RIP != 0x401008 {
		t.Fatalf("Debug.RIP after ni = 0x%x, want 0x401008", snap.Debug.RIP)
	}
	if got := dbg.nextCalls.Load(); got != 1 {
		t.Fatalf("nextCalls = %d, want 1", got)
	}

	// Continue to program exit.
	ctrl.StepDebug("continue")
	waitUntil(t, 2*time.Second, "StepDebug(continue) exit", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && !s.Debugging
	})
	if got := dbg.contCalls.Load(); got != 1 {
		t.Fatalf("contCalls = %d, want 1", got)
	}
	snap = ctrl.Snapshot()
	if snap.Debugging {
		t.Fatal("expected Debugging = false after target exited")
	}
	if snap.ActiveLine != 0 {
		t.Fatalf("ActiveLine after exit = %d, want 0", snap.ActiveLine)
	}
	if !snap.Debug.Exited || snap.Debug.ExitCode != 15 {
		t.Fatalf("Debug exit state = (Exited=%v, ExitCode=%d), want (true, 15)", snap.Debug.Exited, snap.Debug.ExitCode)
	}
	if dbg.stopCalls.Load() < 1 {
		t.Fatalf("expected dbg.Stop() to be called on exit, stopCalls = %d", dbg.stopCalls.Load())
	}
	if !slices.ContainsFunc(snap.Logs, func(ln string) bool { return strings.Contains(ln, "Hello from x86-64!") }) {
		t.Fatalf("expected TargetOut to be logged, logs = %v", snap.Logs)
	}
	if _, err := os.Stat(firstDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected first build WorkDir %q to be cleaned up after exit, err = %v", firstDir, err)
	}

	// Start a second debug session and verify StopDebug cleans up WorkDir.
	stopsBefore := dbg.stopCalls.Load()
	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "second StartDebug completion", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Debugging
	})
	secondDir := backend.lastWorkDir()
	if secondDir == firstDir {
		t.Fatal("expected second StartDebug to create a new WorkDir")
	}

	ctrl.StopDebug()
	if ctrl.Snapshot().Debugging {
		t.Fatal("expected Debugging = false after StopDebug")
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
		return !s.Busy && s.Debugging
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
	if !slices.Contains(snap.Logs, "stdout │ hello from bin") {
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
	if snap := ctrl.Snapshot(); snap.StatusKind != "err" || snap.Debugging {
		t.Fatalf("StartDebug with nil debugger produced (StatusKind=%q, Debugging=%v), want (err, false)", snap.StatusKind, snap.Debugging)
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
	tmp := t.TempDir()
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: tmp}

	inContinue := make(chan struct{})
	releaseContinue := make(chan struct{})
	dbg := &fakeDebugEngine{
		available: true,
		startSnap: debug.Snapshot{
			Running: true,
			Line:    10,
			RIP:     0x401000,
		},
		contFn: func() (debug.Snapshot, error) {
			close(inContinue)
			<-releaseContinue
			return debug.Snapshot{
				Running:   true,
				Line:      99,
				RIP:       0x409999,
				TargetOut: "stale output should be dropped\n",
			}, nil
		},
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

	ctrl.StartDebug("nop\n")
	waitUntil(t, 2*time.Second, "StartDebug ready", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.Debugging
	})

	ctrl.StepDebug("continue")
	<-inContinue

	// Interrupt while StepDebug is still blocked in Continue.
	ctrl.StopDebug()
	close(releaseContinue)

	waitUntil(t, 2*time.Second, "interrupted StepDebug exit", func() bool {
		return !ctrl.Snapshot().Busy
	})

	snap := ctrl.Snapshot()
	if snap.Debugging {
		t.Fatal("expected Debugging = false after StopDebug")
	}
	if snap.ActiveLine != 0 {
		t.Fatalf("ActiveLine = %d, want 0", snap.ActiveLine)
	}
	if snap.StatusKind != "idle" || snap.StatusText != "Debug stopped" {
		t.Fatalf("Status = (%q, %q), want (idle, Debug stopped)", snap.StatusKind, snap.StatusText)
	}
	if snap.Debug.RIP != 0 {
		t.Fatalf("Debug.RIP = 0x%x, want 0 (stale snapshot must not apply)", snap.Debug.RIP)
	}
	if slices.ContainsFunc(snap.Logs, func(ln string) bool { return strings.Contains(ln, "stale output should be dropped") }) {
		t.Fatalf("stale TargetOut was logged after StopDebug: %v", snap.Logs)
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
