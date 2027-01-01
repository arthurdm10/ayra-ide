//go:build linux && qemu

package debug

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const qemuTimeout = 20 * time.Second

const bootEnd = "\n.org 510\n.word 0xaa55\n"

// qemuFixture builds src for machine and returns an engine and the spec that
// boots it. It never skips.
func qemuFixture(t *testing.T, b toolchain.Backend, machine, src string) (*GDBEngine, LaunchSpec) {
	t.Helper()
	br, err := b.Build(t.Context(), toolchain.BuildRequest{Source: src, Machine: machine})
	t.Cleanup(func() { _ = br.Cleanup() })
	require.NoError(t, err, "build: %s", br.BuildLog)
	eng := NewGDBEngine()
	t.Cleanup(eng.Stop)
	return eng, LaunchSpec{BinaryPath: br.BinaryPath, Machine: &MachineSpec{Image: br.ImagePath}}
}

func qemuStart(t *testing.T, eng *GDBEngine, spec LaunchSpec) (<-chan Event, Snapshot) {
	t.Helper()
	ch, err := eng.Start(t.Context(), spec)
	require.NoError(t, err, "Start")
	return ch, waitEvent(t, ch, EventStopped, qemuTimeout).Snapshot
}

// bootGASSector starts a GAS boot sector and returns its entry stop.
func bootGASSector(t *testing.T, code string) (*GDBEngine, <-chan Event, Snapshot) {
	t.Helper()
	eng, spec := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, ".code16\n"+code+bootEnd)
	ch, snap := qemuStart(t, eng, spec)
	return eng, ch, snap
}

func qemuDo(t *testing.T, ch <-chan Event, cmd func() error) Snapshot {
	t.Helper()
	require.NoError(t, cmd(), "command")
	return waitEvent(t, ch, EventStopped, qemuTimeout).Snapshot
}

// qemuGone fails unless the QEMU process of s is gone and its pipes are closed.
func qemuGone(t *testing.T, s *gdbSession) {
	t.Helper()
	select {
	case <-s.finished:
	case <-time.After(qemuTimeout):
		require.FailNow(t, "the session did not end")
	}
	require.NotNil(t, s.server)
	require.ErrorIs(t, syscall.Kill(s.server.Process.Pid, 0), syscall.ESRCH)
	for _, f := range s.serverPipes {
		require.ErrorIs(t, f.Close(), os.ErrClosed)
	}
}

func TestQEMUStopsAtTheStart(t *testing.T) {
	const nasmNote = "section .note.pvh note alloc noexec nowrite align=4\ndd 4, 4, 18\ndb 'Xen', 0\ndd boot\n"
	gasKernel := pvhNote + ".text\n.code32\n.globl _start\n_start: nop\nboot: hlt\n"
	for _, tt := range []struct {
		backend      toolchain.Backend
		boot, kernel string
		kernelLine   int
	}{
		{toolchain.GASBackend{}, ".code16\nhlt" + bootEnd, gasKernel, 9},
		{toolchain.ClangBackend{}, ".code16\nhlt" + bootEnd, gasKernel, 9},
		{
			toolchain.NASMBackend{}, "bits 16\nhlt\ntimes 510-($-$$) db 0\ndw 0xaa55\n",
			nasmNote + "section .text\nbits 32\nglobal _start\n_start: nop\nboot: hlt\n", 9,
		},
	} {
		t.Run(string(tt.backend.Kind()), func(t *testing.T) {
			eng, spec := qemuFixture(t, tt.backend, toolchain.MachineBootSector, tt.boot)
			_, snap := qemuStart(t, eng, spec)
			assert.Equal(t, "entry", snap.StopReason)
			assert.Equal(t, uint64(0x7c00), snap.RIP)
			assert.Equal(t, 2, snap.Line)
			eng.Stop()

			eng, spec = qemuFixture(t, tt.backend, toolchain.MachineKernel, tt.kernel)
			_, snap = qemuStart(t, eng, spec)
			assert.Equal(t, "entry", snap.StopReason)
			assert.Equal(t, tt.kernelLine, snap.Line, "the PVH note names boot, which is not the ELF entry")
			assert.NotEqual(t, loadELFSymbols(spec.BinaryPath).entry, snap.RIP)
		})
	}
}

// A breakpoint of the user's there is the one GDB names.
func TestQEMUStopsAtTheStartOnABreakpoint(t *testing.T) {
	eng, spec := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, ".code16\nnop\nhlt"+bootEnd)
	spec.Breakpoints = []Breakpoint{{File: filepath.Join(filepath.Dir(spec.BinaryPath), "main.s"), Line: 2}}
	_, snap := qemuStart(t, eng, spec)
	assert.Equal(t, "entry", snap.StopReason)
	assert.Equal(t, uint64(0x7c00), snap.RIP)
}

func TestQEMUExitStatus(t *testing.T) {
	for name, tt := range map[string]struct {
		code string
		want int
	}{
		"debug exit": {"mov $0x10, %al\nout %al, $0xf4\nhlt", 33},
		"power off":  {"mov $0x604, %dx\nmov $0x2000, %ax\nout %ax, %dx\nhlt", 0},
	} {
		t.Run(name, func(t *testing.T) {
			eng, ch, _ := bootGASSector(t, tt.code)
			s := eng.currentSession()
			require.NoError(t, eng.Continue())
			assert.Equal(t, tt.want, waitEvent(t, ch, EventExited, qemuTimeout).ExitCode)
			waitClosed(t, ch, qemuTimeout)
			qemuGone(t, s)
		})
	}
}

const tripleFault = "lidt idt\nint3\nhlt\nidt: .word 0\n.long 0"

func TestQEMUTripleFault(t *testing.T) {
	t.Run("continue", func(t *testing.T) {
		eng, ch, _ := bootGASSector(t, tripleFault)
		snap := qemuDo(t, ch, eng.Continue)
		assert.Equal(t, "cpu-reset", snap.StopReason)
		assert.Empty(t, snap.Signal)
		assert.Equal(t, 3, snap.Line, "at the instruction that caused it")
	})
	t.Run("step", func(t *testing.T) {
		eng, ch, _ := bootGASSector(t, tripleFault)
		qemuDo(t, ch, eng.StepInstruction)
		snap := qemuDo(t, ch, eng.StepInstruction)
		assert.Equal(t, "cpu-reset", snap.StopReason)
	})
}

func TestQEMUStopLeavesNothing(t *testing.T) {
	t.Run("during startup", func(t *testing.T) {
		eng, spec := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, ".code16\nhlt"+bootEnd)
		for delay := range 8 {
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = eng.Start(t.Context(), spec)
			}()
			time.Sleep(time.Duration(delay) * 20 * time.Millisecond)
			s := eng.currentSession()
			eng.Stop()
			<-done
			eng.Stop()
			if s != nil && s.server != nil {
				qemuGone(t, s)
			}
		}
	})
	t.Run("stopped and running", func(t *testing.T) {
		for _, run := range []bool{false, true} {
			eng, ch, _ := bootGASSector(t, "1: jmp 1b")
			s := eng.currentSession()
			if run {
				require.NoError(t, eng.Continue())
				waitEvent(t, ch, EventRunning, qemuTimeout)
			}
			eng.Stop()
			qemuGone(t, s)
		}
	})
	t.Run("while powering off", func(t *testing.T) {
		for delay := range 5 {
			eng, _, _ := bootGASSector(t, "mov $0x604, %dx\nmov $0x2000, %ax\nout %ax, %dx\nhlt")
			s := eng.currentSession()
			require.NoError(t, eng.Continue())
			time.Sleep(time.Duration(delay) * 3 * time.Millisecond)
			eng.Stop()
			qemuGone(t, s)
		}
	})
}

func TestQEMUInterrupt(t *testing.T) {
	eng, ch, _ := bootGASSector(t, "1: jmp 1b")
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventRunning, qemuTimeout)
	snap := qemuDo(t, ch, eng.Interrupt)
	assert.Equal(t, "SIGINT", snap.Signal)
	assert.Equal(t, uint64(0x7c00), snap.RIP)
}

// QEMU splits its options at commas, and a socket path has a short limit.
func TestQEMUBuildFolderName(t *testing.T) {
	for _, name := range []string{"a,snapshot=on b", strings.Repeat("long", 40)} {
		_, built := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, ".code16\nhlt"+bootEnd)
		dir := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Dir(built.BinaryPath))))
		eng := NewGDBEngine()
		t.Cleanup(eng.Stop)
		_, snap := qemuStart(t, eng, LaunchSpec{
			BinaryPath: filepath.Join(dir, filepath.Base(built.BinaryPath)),
			Machine:    &MachineSpec{Image: filepath.Join(dir, filepath.Base(built.Machine.Image))},
		})
		assert.Equal(t, uint64(0x7c00), snap.RIP)
		eng.Stop()
		assert.NoFileExists(t, filepath.Join(dir, "gdb.sock"))
	}
}

// The program's serial port, without a terminal, is output of the session.
func TestQEMUSerialOutput(t *testing.T) {
	eng, ch, _ := bootGASSector(t, "mov $0x3f8, %dx\nmov $'X', %al\nout %al, %dx\nmov $'\\n', %al\nout %al, %dx\n1: jmp 1b")
	require.NoError(t, eng.Continue())
	deadline := time.After(qemuTimeout)
	for {
		select {
		case ev := <-ch:
			if ev.Kind == EventOutput && strings.Contains(ev.Text, "X") {
				return
			}
		case <-deadline:
			require.FailNow(t, "no serial output")
		}
	}
}

func TestQEMUCannotStart(t *testing.T) {
	eng, spec := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, ".code16\nhlt"+bootEnd)
	require.NoError(t, os.Remove(spec.Machine.Image))
	_, err := eng.Start(t.Context(), spec)
	require.ErrorContains(t, err, "boot.img")
}

func TestQEMUDiesDuringTheSession(t *testing.T) {
	eng, ch, _ := bootGASSector(t, "1: jmp 1b")
	s := eng.currentSession()
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventRunning, qemuTimeout)
	require.NoError(t, s.server.Process.Kill())
	ev := waitEvent(t, ch, EventExited, qemuTimeout)
	assert.Equal(t, -1, ev.ExitCode)
	assert.Equal(t, "signal: killed", ev.Text)
	waitClosed(t, ch, qemuTimeout)
	qemuGone(t, s)
}
