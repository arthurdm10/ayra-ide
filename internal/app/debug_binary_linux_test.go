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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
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
	require.FailNow(t, fmt.Sprintf("no stop %d: state %v, stops %d, logs %q", n, s.DebugState, s.StopSeq, s.Logs))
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
	require.GreaterOrEqual(t, i, 0, "no %q instruction", prefix)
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
	s := ctrl.Snapshot()
	require.Equal(t, bin, s.BinaryConfirm)
	require.Equal(t, DebugIdle, s.DebugState)
	ctrl.CancelDebugBinary()
	ctrl.DebugBinary(false)
	s = ctrl.Snapshot()
	require.Equal(t, bin, s.BinaryConfirm, "asked")
	require.False(t, s.BinaryDebug, "asked: debugging")
	require.Zero(t, dbg.startCalls.Load(), "asked: started")
	ctrl.DebugBinary(true)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	s = ctrl.Snapshot()
	require.Empty(t, s.BinaryConfirm, "after agreeing: %q %v %q", s.BinaryConfirm, s.BinaryDebug, s.BinaryName)
	require.True(t, s.BinaryDebug, "after agreeing: %q %v %q", s.BinaryConfirm, s.BinaryDebug, s.BinaryName)
	require.Equal(t, "confirm", s.BinaryName, "after agreeing: %q %v %q", s.BinaryConfirm, s.BinaryDebug, s.BinaryName)
	spec := dbg.getLastSpec()
	require.Equal(t, bin, spec.BinaryPath)
	require.Equal(t, filepath.Dir(bin), spec.WorkDir)
	require.Empty(t, spec.Args)

	ctrl.StopDebug()
	ctrl.DebugBinary(false) // agreed for this version of the file
	waitUntil(t, 5*time.Second, "second start", func() bool { return dbg.startCalls.Load() == 2 && !ctrl.Snapshot().Busy })
	ctrl.StopDebug()

	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(bin, later, later))
	ctrl.DebugBinary(false) // changed: reloads instead of running
	s = ctrl.Snapshot()
	require.Equal(t, DebugIdle, s.DebugState)
	require.Contains(t, s.StatusText, "changed on disk")
	waitAnalysis(t, ctrl, "reload", listed)
	ctrl.DebugBinary(false)
	require.Equal(t, bin, ctrl.Snapshot().BinaryConfirm, "new mtime not asked about")
	require.Equal(t, int32(2), dbg.startCalls.Load(), "new mtime not asked about")
}

func TestDebugBinaryKeepsFile(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "keep")
	openAndWait(t, ctrl, bin)
	exists := func(after string) {
		t.Helper()
		_, err := os.Stat(bin)
		require.NoError(t, err, "file gone after %s", after)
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
	ctrl.RestartDebug("", activeTab(ctrl))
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
			require.Empty(t, ctrl.Snapshot().BinaryBreakpoints, "mid-instruction breakpoint accepted")
			ctrl.ToggleBinaryBreakpoint(target)
			require.Equal(t, []uint64{target}, ctrl.Snapshot().BinaryBreakpoints, "breakpoints")
			debugAgreed(t, ctrl)
			s := waitStop(t, ctrl, 1)
			require.False(t, name == "pie" && s.BinaryLoadBias == 0, "load bias 0x%x", s.BinaryLoadBias)
			require.False(t, name == "static" && s.BinaryLoadBias != 0, "load bias 0x%x", s.BinaryLoadBias)
			require.True(t, s.BinaryPCInside, "entry: pc 0x%x inside", s.BinaryPC)
			require.Equal(t, a.Info.Entry, s.BinaryPC, "entry: pc")
			require.Equal(t, a.Info.Entry, selectedAddr(s.Analysis), "entry: selected")
			require.False(t, s.Analysis.CanBack, "entry: back")
			ctrl.StepDebug("continue")
			s = waitStop(t, ctrl, 2)
			require.Equal(t, target, s.BinaryPC, "hit: pc, logs %q", s.Logs)
			require.Equal(t, target+s.BinaryLoadBias, s.Debug.RIP, "hit: rip, logs %q", s.Logs)
			require.Equal(t, target, selectedAddr(s.Analysis), "hit: selected, logs %q", s.Logs)
			require.False(t, s.Analysis.CanBack, "hit: back")

			// The live window's toggle and the file's breakpoints are one set.
			ctrl.ToggleAddressBreakpoint(target + s.BinaryLoadBias)
			waitUntil(t, 5*time.Second, "removed", func() bool { return len(ctrl.Snapshot().BinaryBreakpoints) == 0 })
			ctrl.ToggleBinaryBreakpoint(target)
			waitUntil(t, 5*time.Second, "set again", func() bool {
				s := ctrl.Snapshot()
				return slices.Equal(s.AddressBreakpoints, []uint64{target + s.BinaryLoadBias})
			})
			ctrl.StopDebug()
			s = ctrl.Snapshot()
			require.False(t, s.BinaryDebug, "after stop: debugging")
			require.Equal(t, []uint64{target}, s.BinaryBreakpoints, "after stop")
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
	require.Equal(t, target, s.BinaryPC, "pc, logs %q", s.Logs)
	require.Equal(t, target, selectedAddr(s.Analysis), "selected, logs %q", s.Logs)
}

func TestUnanchoredWindowRefusesBreakpoint(t *testing.T) {
	t.Parallel()
	ctrl, _ := openCapped(t, assemble(t, longProgram, true, "-s"))
	a := mustGoto(t, ctrl, "0x401320", 0x401320)
	require.False(t, a.Listing.Anchored, "window is anchored")
	ctrl.ToggleBinaryBreakpoint(0x401320)
	s := ctrl.Snapshot()
	require.Empty(t, s.BinaryBreakpoints)
	require.Contains(t, s.StatusText, "not a known instruction start")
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
	require.Equal(t, uint64(1), s.StopSeq, "first stop: seq %d, history %d, rip 0x%x, reason %q, logs %q", s.StopSeq, len(s.History), s.Debug.RIP, s.Debug.StopReason, s.Logs)
	require.Len(t, s.History, 1, "first stop: seq %d, history %d, rip 0x%x, reason %q, logs %q", s.StopSeq, len(s.History), s.Debug.RIP, s.Debug.StopReason, s.Logs)
	require.Equal(t, a.Info.Entry, s.Debug.RIP-s.BinaryLoadBias, "first stop: seq %d, history %d, rip 0x%x, reason %q, logs %q", s.StopSeq, len(s.History), s.Debug.RIP, s.Debug.StopReason, s.Logs)
	require.Equal(t, "entry", s.Debug.StopReason, "first stop: seq %d, history %d, rip 0x%x, reason %q, logs %q", s.StopSeq, len(s.History), s.Debug.RIP, s.Debug.StopReason, s.Logs)
	for _, line := range s.Logs {
		assert.False(t, strings.HasPrefix(line, "[gdb]"), "loader stop reached the console: %q", line)
		assert.False(t, strings.HasPrefix(line, "[abi]"), "loader stop reached the console: %q", line)
	}
	select {
	case n := <-sentAt:
		require.Equal(t, uint64(1), n, "breakpoints sent after %d stops", n)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "breakpoints never sent")
	}
	ctrl.StepDebug("continue")
	s = waitStop(t, ctrl, 2)
	require.Equal(t, second, s.BinaryPC, "pc 0x%x, want 0x%x, logs %q", s.BinaryPC, second, s.Logs)
	// Later output must not flush anything held back from the loader stop.
	for _, line := range s.Logs {
		assert.NotContains(t, line, "Program stopped", "loader hop reached the console")
		assert.NotContains(t, line, "Temporary breakpoint", "loader hop reached the console")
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
	require.True(t, hasLogContaining(s.Logs, "stopped in the program loader"), "logs %q", s.Logs)
	require.False(t, s.BinaryPCInside, "logs %q", s.Logs)
}

func TestDebugBinaryRejects(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	run := func(args ...string) {
		t.Helper()
		out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%v: %v: %s", args, err, out)
	}
	requireBinutils(t)
	dir := t.TempDir()
	shared := filepath.Join(dir, "lib.so")
	run("ld", "-shared", "-o", shared, assemble(t, "_start:\n\tret\n", false))
	require.NoError(t, os.Chmod(shared, 0o700))
	src, obj32, bin32 := filepath.Join(dir, "p.s"), filepath.Join(dir, "p32.o"), filepath.Join(dir, "p32")
	require.NoError(t, os.WriteFile(src, []byte(".globl _start\n_start:\n\tret\n"), 0o600))
	run("as", "--32", "-o", obj32, src)
	run("ld", "-m", "elf_i386", "-o", bin32, obj32)
	plain := buildProgram(t, "noexec")
	require.NoError(t, os.Chmod(plain, 0o600))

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
		s := ctrl.Snapshot()
		assert.Empty(t, s.BinaryConfirm, "%s", path)
		assert.Equal(t, DebugIdle, s.DebugState, "%s", path)
		assert.Contains(t, s.StatusText, want, "%s", path)
	}
	st, err := os.Stat(plain)
	require.NoError(t, err, "permissions changed")
	require.Equal(t, os.FileMode(0o600), st.Mode().Perm(), "permissions changed")
	n := dbg.startCalls.Load()
	require.Zero(t, n, "started %d times", n)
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
	ctrl.RestartDebug(exitProgram, activeTab(ctrl))
	s := waitStop(t, ctrl, 3)
	require.True(t, s.BinaryDebug, "restart: binary %v, pc 0x%x, logs %q", s.BinaryDebug, s.BinaryPC, s.Logs)
	require.Equal(t, a.Info.Entry, s.BinaryPC, "restart: binary %v, pc 0x%x, logs %q", s.BinaryDebug, s.BinaryPC, s.Logs)
	ctrl.StepDebug("continue")
	s = waitStop(t, ctrl, 4)
	require.Equal(t, target, s.BinaryPC, "breakpoint lost: pc")
	ctrl.StepDebug("continue")
	waitIdle(t, ctrl)
	require.False(t, ctrl.Snapshot().BinaryDebug, "still debugging after exit")
}

// rebuild stands for a build outside the IDE: the session keeps running the old
// file while the view is reloaded from the new one.
func rebuild(t *testing.T, ctrl *Controller, bin string) Analysis {
	t.Helper()
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(bin, later, later))
	old := ctrl.Snapshot().Analysis.Listing
	ctrl.OpenBinary(bin)
	return waitAnalysis(t, ctrl, "rebuilt listing", func(a Analysis) bool { return listed(a) && a.Listing != old })
}

func stopSession(dbg *fakeDebugEngine, rip uint64) {
	dbg.mu.Lock()
	defer dbg.mu.Unlock()
	dbg.ch <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{RIP: rip, LoadBiasKnown: true}}
}

// The listing is what a binary session shows, so the flavor applies to it too.
func TestFlavorInBinarySessionSwitchesListing(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "flavor")
	a := openAndWait(t, ctrl, bin)
	require.Equal(t, "intel", a.Listing.Syntax)
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	stopSession(dbg, a.Info.Entry)
	waitStop(t, ctrl, 1)

	toggleAndWait(t, ctrl, "att")
	s := ctrl.Snapshot()
	require.Equal(t, "att", s.DisasmFlavor, "live window")
	require.True(t, s.BinaryPCInside, "pc lost")
	require.Equal(t, a.Info.Entry, selectedAddr(s.Analysis), "selection lost")

	ctrl.StopDebug()
	require.Equal(t, "att", ctrl.Snapshot().Analysis.Listing.Syntax, "after the session")
	toggleAndWait(t, ctrl, "intel")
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
	require.True(t, waitStop(t, ctrl, 1).BinaryPCInside, "no pc before the rebuild")

	rebuild(t, ctrl, bin)
	rebuilt := ctrl.Snapshot()
	require.False(t, rebuilt.BinaryPCInside, "pc 0x%x of the old process shown in the new listing", rebuilt.BinaryPC)
	require.False(t, ctrl.insnStart(entry), "the new listing vouches for the old process")
	ctrl.ToggleBinaryBreakpoint(entry)
	s := ctrl.Snapshot()
	require.Equal(t, []uint64{entry}, s.BinaryBreakpoints)
	require.Empty(t, s.AddressBreakpoints)
	require.False(t, ctrl.insnStart(entry), "the new file's breakpoint vouches for the old process")

	// The live window belongs to the old process: it leaves the new file alone.
	ctrl.ToggleAddressBreakpoint(entry)
	ctrl.ToggleAddressBreakpoint(entry)
	require.Equal(t, []uint64{entry}, ctrl.Snapshot().BinaryBreakpoints, "live window changed the new file's breakpoints")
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
	require.Empty(t, s.AddressBreakpoints, "sent %x, pc inside %v", s.AddressBreakpoints, s.BinaryPCInside)
	require.False(t, s.BinaryPCInside, "sent %x, pc inside %v", s.AddressBreakpoints, s.BinaryPCInside)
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
	require.NoError(t, os.Chtimes(bin, later, later))
	const far = 0x401320
	stopSession(dbg, far)
	s := waitStop(t, ctrl, 2)
	a := s.Analysis
	require.False(t, s.BinaryPCInside, "pc inside")
	require.NotEqual(t, uint64(far), selectedAddr(a), "selected the far pc")
	require.NotSame(t, first.Listing, a.Listing, "listing not reloaded")
	require.True(t, a.Listing.Anchored, "anchored")
}

// No name is refused: the engine starts the file itself, whatever it is called.
func TestDebugBinaryAcceptsShellName(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	image, err := os.ReadFile(buildProgram(t, "shell"))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "Lab #3 x[1]")
	require.NoError(t, os.WriteFile(path, image, 0o700))
	openAndWait(t, ctrl, path)
	ctrl.DebugBinary(false)
	s := ctrl.Snapshot()
	require.NotEmpty(t, s.BinaryConfirm, "confirm, status %q", s.StatusText)
	require.Zero(t, dbg.startCalls.Load(), "started, status %q", s.StatusText)
}

// cp -p and archive extraction keep the modification time.
func TestDebugBinaryAsksAgainForSameMtime(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "agreed")
	before, err := os.Stat(bin)
	require.NoError(t, err)
	openAndWait(t, ctrl, bin)
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	ctrl.StopDebug()

	other, err := os.ReadFile(buildProgram(t, "a_much_longer_replacement_label"))
	require.NoError(t, err)
	require.NotEqual(t, before.Size(), int64(len(other)), "same size: the fixture proves nothing")
	require.NoError(t, os.WriteFile(bin, other, 0o700))
	require.NoError(t, os.Chtimes(bin, before.ModTime(), before.ModTime()))
	old := ctrl.Snapshot().Analysis.Listing
	ctrl.OpenBinary(bin)
	waitAnalysis(t, ctrl, "reload", func(a Analysis) bool { return listed(a) && a.Listing != old })
	ctrl.DebugBinary(false)
	s := ctrl.Snapshot()
	require.Equal(t, bin, s.BinaryConfirm, "replacement not asked about")
	require.Equal(t, DebugIdle, s.DebugState, "replacement not asked about")
	require.Equal(t, int32(1), dbg.startCalls.Load(), "replacement not asked about")
}

func TestSplitArgs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"empty", "", nil},
		{"only whitespace", " \t ", nil},
		{"runs of whitespace", "  a\t b  ", []string{"a", "b"}},
		{"double quotes", `"a b" c`, []string{"a b", "c"}},
		{"single quotes", `'a "b" \n' c`, []string{`a "b" \n`, "c"}},
		{"quotes inside a word", `--name="a b"'c d'e`, []string{"--name=a bc de"}},
		{"empty arguments", `"" a ''`, []string{"", "a", ""}},
		{"escapes", `a\ b \"c\' \\d`, []string{"a b", `"c'`, `\d`}},
		{"escapes in double quotes", `"a\"b\\c\$d\n"`, []string{`a"b\c$d\n`}},
		{"final backslash", `a\`, []string{`a\`}},
		{"nothing is expanded or redirected", "$HOME ~ *.s `id` <in >out | a;b & #c", []string{"$HOME", "~", "*.s", "`id`", "<in", ">out", "|", "a;b", "&", "#c"}},
		{"bytes are kept", "é\xff\u00a0b", []string{"é\xff\u00a0b"}},
	} {
		got, err := splitArgs(tc.text)
		require.NoError(t, err, tc.name)
		assert.Equal(t, tc.want, got, tc.name)
	}
	for text, quote := range map[string]string{
		`a "b c`: `"`, `'a`: `'`, `"a\"`: `"`, `'a"`: `'`, `"`: `"`, `"a\`: `"`,
	} {
		_, err := splitArgs(text)
		assert.ErrorContains(t, err, "unclosed "+quote, "%s", text)
	}
}

func TestDebugBinaryArgs(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	first, second := buildProgram(t, "first"), buildProgram(t, "second")
	started := func(n int32) []string {
		t.Helper()
		waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == n && !ctrl.Snapshot().Busy })
		return dbg.getLastSpec().Args
	}

	openAndWait(t, ctrl, first)
	ctrl.SetBinaryArgs(first, `-n 3 "a b"`)
	require.Equal(t, `-n 3 "a b"`, ctrl.Snapshot().BinaryArgs)
	debugAgreed(t, ctrl)
	require.Equal(t, []string{"-n", "3", "a b"}, started(1))

	// An edit is for the next start, here a restart.
	ctrl.SetBinaryArgs(first, "later")
	require.Equal(t, []string{"-n", "3", "a b"}, dbg.getLastSpec().Args, "the running session")

	// Each file has its own, whichever is listed when the session restarts.
	openAndWait(t, ctrl, second)
	require.Empty(t, ctrl.Snapshot().BinaryArgs, "arguments of the other file")
	ctrl.SetBinaryArgs(second, "other")
	ctrl.RestartDebug("", "")
	require.Equal(t, []string{"later"}, started(2), "restart")
	require.Equal(t, first, dbg.getLastSpec().BinaryPath, "restart")
	ctrl.StopDebug()
	debugAgreed(t, ctrl)
	require.Equal(t, []string{"other"}, started(3))
	ctrl.StopDebug()

	openAndWait(t, ctrl, first)
	require.Equal(t, "later", ctrl.Snapshot().BinaryArgs, "after listing another file")
	ctrl.SetBinaryArgs(first, "")
	ctrl.DebugBinary(false)
	require.Empty(t, started(4), "cleared")
}

func TestDebugBinaryUnclosedQuote(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	bin := buildProgram(t, "quote")
	openAndWait(t, ctrl, bin)
	refused := func(starts int32) {
		t.Helper()
		s := ctrl.Snapshot()
		require.Empty(t, s.BinaryConfirm, "asked about a start that cannot happen")
		require.Equal(t, DebugIdle, s.DebugState)
		require.Equal(t, "warn", s.StatusKind)
		require.Contains(t, s.StatusText, "unclosed '")
		require.True(t, hasLogContaining(s.Logs, "unclosed '"), "logs %q", s.Logs)
		require.Equal(t, starts, dbg.startCalls.Load())
	}
	ctrl.SetBinaryArgs(bin, "a 'b c")
	ctrl.DebugBinary(false)
	refused(0)
	ctrl.DebugBinary(true)
	refused(0)

	ctrl.SetBinaryArgs(bin, "a 'b c'")
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	ctrl.SetBinaryArgs(bin, "a 'b c")
	ctrl.RestartDebug("", "")
	refused(1)
}

// argsProgram prints each of its arguments on a line.
const argsProgram = `_start:
	lea rbx, [rsp+16]
next:
	mov rsi, [rbx]
	test rsi, rsi
	jz done
	xor edx, edx
scan:
	cmp byte ptr [rsi+rdx], 0
	je print
	inc edx
	jmp scan
print:
	mov byte ptr [rsi+rdx], 10
	inc edx
	mov eax, 1
	mov edi, 1
	syscall
	add rbx, 8
	jmp next
done:
	mov eax, 60
	xor edi, edi
	syscall
`

func TestDebugBinaryProgramReceivesArgs(t *testing.T) {
	t.Parallel()
	ctrl := gdbController(t, debug.NewGDBEngine())
	bin := assemble(t, argsProgram, true)
	openAndWait(t, ctrl, bin)
	ctrl.SetBinaryArgs(bin, `"two  words" 'say "hi"' it\'s "" $HOME * '$(id);'`)
	debugAgreed(t, ctrl)
	waitStop(t, ctrl, 1)
	ctrl.StepDebug("continue")
	waitIdle(t, ctrl)
	logs := ctrl.Snapshot().Logs
	want := []string{"│ two  words", `│ say "hi"`, "│ it's", "│ ", "│ $HOME", "│ *", "│ $(id);"}
	i := slices.Index(logs, want[0])
	require.GreaterOrEqual(t, i, 0, "logs %q", logs)
	require.GreaterOrEqual(t, len(logs), i+len(want), "logs %q", logs)
	require.Equal(t, want, logs[i:i+len(want)])
}

// A stop far from its symbol misses the window started there. The program is
// executing at the address, so the window started at it is trusted.
func TestFollowRetryKeepsAnchor(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true}
	ctrl := analysisController(t, dbg)
	ctrl.mu.Lock()
	ctrl.an.maxOutput = 1200
	ctrl.mu.Unlock()
	first := openAndWait(t, ctrl, assemble(t, longProgram, true))
	debugAgreed(t, ctrl)
	waitUntil(t, 5*time.Second, "start", func() bool { return dbg.startCalls.Load() == 1 && !ctrl.Snapshot().Busy })
	stopSession(dbg, first.Info.Entry)
	waitStop(t, ctrl, 1)
	const far = 0x401320
	stopSession(dbg, far)
	waitStop(t, ctrl, 2)
	waitSelected(t, ctrl, far)
	ctrl.ToggleBinaryBreakpoint(far)
	s := ctrl.Snapshot()
	require.Equal(t, []uint64{far}, s.BinaryBreakpoints, "status %q", s.StatusText)
}

// Another stop on the way to the entry point is the first one shown: say that
// the program has not started yet.
func TestDebugBinaryHopInterrupted(t *testing.T) {
	t.Parallel()
	dbg := &fakeDebugEngine{available: true, startEvents: append(
		stoppedAt(debug.Snapshot{RIP: 0x1000, LoadBiasKnown: true}),
		stoppedAt(debug.Snapshot{RIP: 0x2000, LoadBiasKnown: true, StopReason: "signal-received"})...)}
	ctrl := analysisController(t, dbg)
	if a := openAndWait(t, ctrl, "/usr/bin/true"); !a.Info.Dynamic {
		t.Skip("static /usr/bin/true")
	}
	debugAgreed(t, ctrl)
	s := waitStop(t, ctrl, 1)
	require.Equal(t, uint64(0x2000), s.Debug.RIP)
	require.True(t, hasLogContaining(s.Logs, "[debug] stopped before the entry point"), "logs %q", s.Logs)
}
