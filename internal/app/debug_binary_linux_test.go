package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

// stopProgram keeps target far beyond what the entry stop's disassembly
// vouches for, so a stripped copy needs LaunchSpec.InsnStart.
const stopProgram = `_start:
	jmp target
	.skip 512, 0x90
target:
	mov eax, 60
	xor edi, edi
	syscall
`

func gdbController(t *testing.T, dbg debug.Engine) *Controller {
	t.Helper()
	requireBinutils(t)
	if !dbg.Available() {
		t.Skip("gdb not installed")
	}
	ctrl := NewController(config.DefaultConfig(), "", "", toolchain.NewLinuxBackends(), dbg, nil)
	t.Cleanup(ctrl.Close)
	return ctrl
}

// waitStop waits for the n-th stop of the controller.
func waitStop(t *testing.T, ctrl *Controller, n uint64) StateSnapshot {
	t.Helper()
	var s StateSnapshot
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s = ctrl.Snapshot()
		if s.StopSeq >= n && s.DebugState == DebugStopped && !s.Busy && !s.Analysis.Busy {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no stop %d: state %v, stops %d, logs %q", n, s.DebugState, s.StopSeq, s.Logs)
	return s
}

func debugAgreed(t *testing.T, ctrl *Controller) {
	t.Helper()
	ctrl.DebugBinary(false)
	ctrl.DebugBinary(true)
}

func insnWithPrefix(t *testing.T, a Analysis, prefix string) uint64 {
	t.Helper()
	i := slices.IndexFunc(a.Listing.Insns, func(in toolchain.Insn) bool { return strings.HasPrefix(in.Text, prefix) })
	if i < 0 {
		t.Fatalf("no %q instruction", prefix)
	}
	return a.Listing.Insns[i].Addr
}

func TestDebugBinaryNeedsConfirmation(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "confirm")
	openAndWait(t, ctrl, bin)

	// An answer nobody was asked for runs nothing.
	ctrl.DebugBinary(true)
	if s := ctrl.Snapshot(); s.BinaryConfirm != bin || s.DebugState != DebugIdle {
		t.Fatalf("confirm %q, state %v", s.BinaryConfirm, s.DebugState)
	}
	ctrl.CancelDebugBinary()
	ctrl.DebugBinary(false)
	if s := ctrl.Snapshot(); s.BinaryConfirm != bin || s.BinaryDebug || dbg.startCalls.Load() != 0 {
		t.Fatalf("asked: %q, started %d", s.BinaryConfirm, dbg.startCalls.Load())
	}
	ctrl.DebugBinary(true)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	if s := ctrl.Snapshot(); s.BinaryConfirm != "" || !s.BinaryDebug || s.BinaryName != "confirm" {
		t.Fatalf("after agreeing: %q %v %q", s.BinaryConfirm, s.BinaryDebug, s.BinaryName)
	}
	if spec := dbg.getLastSpec(); spec.BinaryPath != bin || spec.WorkDir != filepath.Dir(bin) || len(spec.Args) != 0 {
		t.Fatalf("spec %+v", spec)
	}

	ctrl.StopDebug()
	ctrl.DebugBinary(false) // agreed for this version of the file
	waitUntil(t, 5*time.Second, "second start", func() bool { return dbg.startCalls.Load() == 2 && !ctrl.Snapshot().Busy })
	ctrl.StopDebug()

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(bin, later, later); err != nil {
		t.Fatal(err)
	}
	ctrl.DebugBinary(false) // changed: reloads instead of running
	if s := ctrl.Snapshot(); s.DebugState != DebugIdle || !strings.Contains(s.StatusText, "changed on disk") {
		t.Fatalf("status %q, state %v", s.StatusText, s.DebugState)
	}
	waitAnalysis(t, ctrl, "reload", listed)
	ctrl.DebugBinary(false)
	if s := ctrl.Snapshot(); s.BinaryConfirm != bin || dbg.startCalls.Load() != 2 {
		t.Fatalf("new mtime not asked about: %q", s.BinaryConfirm)
	}
}

func TestDebugBinaryKeepsFile(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "keep")
	openAndWait(t, ctrl, bin)
	exists := func(after string) {
		t.Helper()
		if _, err := os.Stat(bin); err != nil {
			t.Fatalf("file gone after %s: %v", after, err)
		}
	}
	started := func(n int32) {
		t.Helper()
		waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == n && !ctrl.Snapshot().Busy })
	}
	debugAgreed(t, ctrl)
	started(1)
	ctrl.StopDebug()
	exists("stop")
	ctrl.DebugBinary(false)
	started(2)
	ctrl.RestartDebug("")
	started(3)
	exists("restart")
	ctrl.Close()
	exists("close")
}

func TestDebugBinaryStrippedBreakpoint(t *testing.T) {
	t.Parallel()
	for name, ldArgs := range map[string][]string{
		"static": {"-s"},
		"pie":    {"-s", "-pie", "--no-dynamic-linker"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := gdbController(t, debug.NewGDBEngine())
			a := openAndWait(t, ctrl, assemble(t, stopProgram, true, ldArgs...))
			target := insnWithPrefix(t, a, "mov")

			ctrl.ToggleBinaryBreakpoint(target + 1)
			if bps := ctrl.Snapshot().BinaryBreakpoints; len(bps) != 0 {
				t.Fatalf("mid-instruction breakpoint accepted: %x", bps)
			}
			ctrl.ToggleBinaryBreakpoint(target)
			if bps := ctrl.Snapshot().BinaryBreakpoints; !slices.Equal(bps, []uint64{target}) {
				t.Fatalf("breakpoints %x", bps)
			}
			debugAgreed(t, ctrl)
			s := waitStop(t, ctrl, 1)
			if name == "pie" && s.BinaryLoadBias == 0 || name == "static" && s.BinaryLoadBias != 0 {
				t.Fatalf("load bias 0x%x", s.BinaryLoadBias)
			}
			if !s.BinaryPCInside || s.BinaryPC != a.Info.Entry || selectedAddr(s.Analysis) != a.Info.Entry || s.Analysis.CanBack {
				t.Fatalf("entry: pc 0x%x inside %v, selected 0x%x", s.BinaryPC, s.BinaryPCInside, selectedAddr(s.Analysis))
			}
			ctrl.StepDebug("continue")
			s = waitStop(t, ctrl, 2)
			if s.BinaryPC != target || s.Debug.RIP != target+s.BinaryLoadBias || selectedAddr(s.Analysis) != target || s.Analysis.CanBack {
				t.Fatalf("hit: pc 0x%x, selected 0x%x, logs %q", s.BinaryPC, selectedAddr(s.Analysis), s.Logs)
			}

			// The live window's toggle and the file's breakpoints are one set.
			ctrl.ToggleAddressBreakpoint(target + s.BinaryLoadBias)
			waitUntil(t, 5*time.Second, "removed", func() bool { return len(ctrl.Snapshot().BinaryBreakpoints) == 0 })
			ctrl.ToggleBinaryBreakpoint(target)
			waitUntil(t, 5*time.Second, "set again", func() bool {
				s := ctrl.Snapshot()
				return slices.Equal(s.AddressBreakpoints, []uint64{target + s.BinaryLoadBias})
			})
			ctrl.StopDebug()
			if s := ctrl.Snapshot(); s.BinaryDebug || !slices.Equal(s.BinaryBreakpoints, []uint64{target}) {
				t.Fatalf("after stop: %v %x", s.BinaryDebug, s.BinaryBreakpoints)
			}
		})
	}
}

func TestBinaryBreakpointSurvivesNavigation(t *testing.T) {
	t.Parallel()
	dbg := debug.NewGDBEngine()
	ctrl := gdbController(t, dbg)
	ctrl.mu.Lock()
	ctrl.an.maxOutput = 1200
	ctrl.mu.Unlock()
	first := openAndWait(t, ctrl, assemble(t, longProgram, true, "-s"))
	ctrl.ContinueListing()
	second := waitAnalysis(t, ctrl, "second window", func(a Analysis) bool { return a.Listing != first.Listing })
	target := second.Listing.Insns[5].Addr
	ctrl.ToggleBinaryBreakpoint(target)
	ctrl.BinaryBack()
	waitAnalysis(t, ctrl, "first window", func(a Analysis) bool { return a.Listing == first.Listing })

	debugAgreed(t, ctrl)
	waitStop(t, ctrl, 1)
	ctrl.StepDebug("continue")
	s := waitStop(t, ctrl, 2)
	if s.BinaryPC != target || selectedAddr(s.Analysis) != target {
		t.Fatalf("pc 0x%x, selected 0x%x, want 0x%x, logs %q", s.BinaryPC, selectedAddr(s.Analysis), target, s.Logs)
	}
}

func TestUnanchoredWindowRefusesBreakpoint(t *testing.T) {
	t.Parallel()
	ctrl, _ := openCapped(t, assemble(t, longProgram, true, "-s"))
	a := mustGoto(t, ctrl, "0x401320", 0x401320)
	if a.Listing.Anchored {
		t.Fatal("window is anchored")
	}
	ctrl.ToggleBinaryBreakpoint(0x401320)
	if s := ctrl.Snapshot(); len(s.BinaryBreakpoints) != 0 || !strings.Contains(s.StatusText, "not a known instruction start") {
		t.Fatalf("breakpoints %x, status %q", s.BinaryBreakpoints, s.StatusText)
	}
}

// recordingEngine notes how many stops had been published when the address
// breakpoints were sent.
type recordingEngine struct {
	debug.Engine
	sent func(addrs []uint64)
}

func (e *recordingEngine) SetAddressBreakpoints(addrs []uint64) error {
	e.sent(addrs)
	return e.Engine.SetAddressBreakpoints(addrs)
}

func TestDebugBinaryDynamicStopsAtEntry(t *testing.T) {
	t.Parallel()
	const bin = "/usr/bin/true"
	if _, err := os.Stat(bin); err != nil {
		t.Skip(err)
	}
	rec := &recordingEngine{Engine: debug.NewGDBEngine()}
	ctrl := gdbController(t, rec)
	sentAt := make(chan uint64, 16)
	rec.sent = func([]uint64) { sentAt <- ctrl.Snapshot().StopSeq }
	a := openAndWait(t, ctrl, bin)
	if !a.Info.Dynamic {
		t.Skip("static /usr/bin/true")
	}
	mustGoto(t, ctrl, fmt.Sprintf("0x%x", a.Info.Entry), a.Info.Entry)
	a = ctrl.Snapshot().Analysis
	second := a.Listing.Insns[a.Selected+1].Addr
	ctrl.ToggleBinaryBreakpoint(second)

	debugAgreed(t, ctrl)
	s := waitStop(t, ctrl, 1)
	if s.StopSeq != 1 || len(s.History) != 1 || s.Debug.RIP-s.BinaryLoadBias != a.Info.Entry || s.Debug.StopReason != "entry" {
		t.Fatalf("first stop: seq %d, history %d, rip 0x%x, reason %q, logs %q", s.StopSeq, len(s.History), s.Debug.RIP, s.Debug.StopReason, s.Logs)
	}
	for _, line := range s.Logs {
		if strings.HasPrefix(line, "[gdb]") || strings.HasPrefix(line, "[abi]") {
			t.Errorf("loader stop reached the console: %q", line)
		}
	}
	select {
	case n := <-sentAt:
		if n != 1 {
			t.Fatalf("breakpoints sent after %d stops", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("breakpoints never sent")
	}
	ctrl.StepDebug("continue")
	if s = waitStop(t, ctrl, 2); s.BinaryPC != second {
		t.Fatalf("pc 0x%x, want 0x%x, logs %q", s.BinaryPC, second, s.Logs)
	}
	// Later output must not flush anything held back from the loader stop.
	for _, line := range s.Logs {
		if strings.Contains(line, "Program stopped") || strings.Contains(line, "Temporary breakpoint") {
			t.Errorf("loader hop reached the console: %q", line)
		}
	}
}

// A hop that cannot be made publishes the loader stop as an ordinary one.
func TestDebugBinaryHopFailure(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{RIP: 0x1000, StopReason: "entry"})}
	ctrl := analysisController(t, dbg)
	if a := openAndWait(t, ctrl, "/usr/bin/true"); !a.Info.Dynamic {
		t.Skip("static /usr/bin/true")
	}
	debugAgreed(t, ctrl)
	s := waitStop(t, ctrl, 1)
	if !hasLogContaining(s.Logs, "stopped in the program loader") || s.BinaryPCInside {
		t.Fatalf("logs %q", s.Logs)
	}
}

func TestDebugBinaryRejects(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	requireBinutils(t)
	dir := t.TempDir()
	shared := filepath.Join(dir, "lib.so")
	run("ld", "-shared", "-o", shared, assemble(t, "_start:\n\tret\n", false))
	if err := os.Chmod(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	src, obj32, bin32 := filepath.Join(dir, "p.s"), filepath.Join(dir, "p32.o"), filepath.Join(dir, "p32")
	if err := os.WriteFile(src, []byte(".globl _start\n_start:\n\tret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("as", "--32", "-o", obj32, src)
	run("ld", "-m", "elf_i386", "-o", bin32, obj32)
	plain := buildProgram(t, "noexec")
	if err := os.Chmod(plain, 0o600); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		assemble(t, "_start:\n\tret\n", false): "object file",
		shared:                                 "not a program",
		bin32:                                  "not an x86-64 program",
		plain:                                  "no execute permission",
	} {
		ctrl := analysisController(t, dbg)
		openAndWait(t, ctrl, path)
		ctrl.DebugBinary(false)
		ctrl.DebugBinary(true)
		if s := ctrl.Snapshot(); s.BinaryConfirm != "" || s.DebugState != DebugIdle || !strings.Contains(s.StatusText, want) {
			t.Errorf("%s: confirm %q, status %q, want %q", path, s.BinaryConfirm, s.StatusText, want)
		}
	}
	if st, err := os.Stat(plain); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("permissions changed: %v %v", st.Mode(), err)
	}
	if n := dbg.startCalls.Load(); n != 0 {
		t.Fatalf("started %d times", n)
	}
}

func TestRestartDebugBinary(t *testing.T) {
	t.Parallel()
	ctrl := gdbController(t, debug.NewGDBEngine())
	a := openAndWait(t, ctrl, assemble(t, stopProgram, true, "-s"))
	target := insnWithPrefix(t, a, "mov")
	ctrl.ToggleBinaryBreakpoint(target)
	debugAgreed(t, ctrl)
	waitStop(t, ctrl, 1)
	ctrl.StepDebug("continue")
	waitStop(t, ctrl, 2)

	// The source argument is ignored while a binary is debugged.
	ctrl.RestartDebug(exitProgram)
	s := waitStop(t, ctrl, 3)
	if !s.BinaryDebug || s.BinaryPC != a.Info.Entry {
		t.Fatalf("restart: binary %v, pc 0x%x, logs %q", s.BinaryDebug, s.BinaryPC, s.Logs)
	}
	ctrl.StepDebug("continue")
	if s = waitStop(t, ctrl, 4); s.BinaryPC != target {
		t.Fatalf("breakpoint lost: pc 0x%x", s.BinaryPC)
	}
	ctrl.StepDebug("continue")
	waitIdle(t, ctrl)
	if ctrl.Snapshot().BinaryDebug {
		t.Fatal("still debugging after exit")
	}
}

// rebuild stands for a build outside the IDE: the session keeps running the old
// file while the view is reloaded from the new one.
func rebuild(t *testing.T, ctrl *Controller, bin string) Analysis {
	t.Helper()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(bin, later, later); err != nil {
		t.Fatal(err)
	}
	old := ctrl.Snapshot().Analysis.Listing
	ctrl.OpenBinary(bin)
	return waitAnalysis(t, ctrl, "rebuilt listing", func(a Analysis) bool { return listed(a) && a.Listing != old })
}

func stopSession(dbg *fakeDebugEngine, rip uint64) {
	dbg.mu.Lock()
	defer dbg.mu.Unlock()
	dbg.ch <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: rip, LoadBiasKnown: true}}
}

func TestRebuiltBinaryLeavesSessionAlone(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "rebuilt")
	entry := openAndWait(t, ctrl, bin).Info.Entry
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	stopSession(dbg, entry)
	if s := waitStop(t, ctrl, 1); !s.BinaryPCInside {
		t.Fatal("no pc before the rebuild")
	}

	rebuild(t, ctrl, bin)
	if s := ctrl.Snapshot(); s.BinaryPCInside {
		t.Fatalf("pc 0x%x of the old process shown in the new listing", s.BinaryPC)
	}
	if ctrl.insnStart(entry) {
		t.Fatal("the new listing vouches for the old process")
	}
	ctrl.ToggleBinaryBreakpoint(entry)
	s := ctrl.Snapshot()
	if !slices.Equal(s.BinaryBreakpoints, []uint64{entry}) || len(s.AddressBreakpoints) != 0 {
		t.Fatalf("breakpoints %x, sent %x", s.BinaryBreakpoints, s.AddressBreakpoints)
	}
	if ctrl.insnStart(entry) {
		t.Fatal("the new file's breakpoint vouches for the old process")
	}

	// The live window belongs to the old process: it leaves the new file alone.
	ctrl.ToggleAddressBreakpoint(entry)
	ctrl.ToggleAddressBreakpoint(entry)
	if bps := ctrl.Snapshot().BinaryBreakpoints; !slices.Equal(bps, []uint64{entry}) {
		t.Fatalf("live window changed the new file's breakpoints: %x", bps)
	}
}

func TestRebuiltBinaryBreakpointsNotSentAtFirstStop(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "early")
	entry := openAndWait(t, ctrl, bin).Info.Entry
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })

	rebuild(t, ctrl, bin)
	ctrl.ToggleBinaryBreakpoint(entry)
	stopSession(dbg, entry)
	s := waitStop(t, ctrl, 1)
	if len(s.AddressBreakpoints) != 0 || s.BinaryPCInside {
		t.Fatalf("sent %x, pc inside %v", s.AddressBreakpoints, s.BinaryPCInside)
	}
}

// A window loaded to follow RIP can be the first to read the rebuilt file.
func TestFollowDoesNotCrossIntoRebuiltBinary(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	ctrl.mu.Lock()
	ctrl.an.maxOutput = 1200
	ctrl.mu.Unlock()
	bin := assemble(t, longProgram, true, "-s")
	first := openAndWait(t, ctrl, bin)
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	stopSession(dbg, first.Info.Entry)
	waitStop(t, ctrl, 1)

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(bin, later, later); err != nil {
		t.Fatal(err)
	}
	const far = 0x401320
	stopSession(dbg, far)
	s := waitStop(t, ctrl, 2)
	if a := s.Analysis; s.BinaryPCInside || selectedAddr(a) == far || a.Listing == first.Listing || !a.Listing.Anchored {
		t.Fatalf("pc inside %v, selected 0x%x, anchored %v", s.BinaryPCInside, selectedAddr(a), a.Listing.Anchored)
	}
}

// A shell would read x[1] as a pattern and run x1 instead.
func TestDebugBinaryRefusesShellName(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	image, err := os.ReadFile(buildProgram(t, "shell"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"x[1]", "x1"} {
		if err := os.WriteFile(filepath.Join(dir, name), image, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	openAndWait(t, ctrl, filepath.Join(dir, "x[1]"))
	ctrl.DebugBinary(false)
	ctrl.DebugBinary(true)
	s := ctrl.Snapshot()
	if s.BinaryConfirm != "" || s.DebugState != DebugIdle || dbg.startCalls.Load() != 0 || !strings.Contains(s.StatusText, "rename or move") {
		t.Fatalf("confirm %q, state %v, started %d, status %q", s.BinaryConfirm, s.DebugState, dbg.startCalls.Load(), s.StatusText)
	}
}

// GDB resolves a symlinked directory, so safe/p would reach the shell as d[1]/p.
func TestDebugBinaryRefusesShellNameBehindSymlink(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	image, err := os.ReadFile(buildProgram(t, "shell"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "d[1]"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "d[1]", "p"), image, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d[1]", filepath.Join(dir, "safe")); err != nil {
		t.Fatal(err)
	}
	openAndWait(t, ctrl, filepath.Join(dir, "safe", "p"))
	ctrl.DebugBinary(false)
	s := ctrl.Snapshot()
	if s.BinaryConfirm != "" || s.DebugState != DebugIdle || dbg.startCalls.Load() != 0 || !strings.Contains(s.StatusText, "d[1]") {
		t.Fatalf("confirm %q, state %v, started %d, status %q", s.BinaryConfirm, s.DebugState, dbg.startCalls.Load(), s.StatusText)
	}
}

// cp -p and archive extraction keep the modification time.
func TestDebugBinaryAsksAgainForSameMtime(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "agreed")
	before, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	openAndWait(t, ctrl, bin)
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	ctrl.StopDebug()

	other, err := os.ReadFile(buildProgram(t, "a_much_longer_replacement_label"))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(other)) == before.Size() {
		t.Fatal("same size: the fixture proves nothing")
	}
	if err := os.WriteFile(bin, other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(bin, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	old := ctrl.Snapshot().Analysis.Listing
	ctrl.OpenBinary(bin)
	waitAnalysis(t, ctrl, "reload", func(a Analysis) bool { return listed(a) && a.Listing != old })
	ctrl.DebugBinary(false)
	if s := ctrl.Snapshot(); s.BinaryConfirm != bin || s.DebugState != DebugIdle || dbg.startCalls.Load() != 1 {
		t.Fatalf("replacement not asked about: %q, state %v", s.BinaryConfirm, s.DebugState)
	}
}
