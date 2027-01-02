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

	"github.com/arthurdm10/ayra-ide/internal/pty"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const qemuTimeout = 10 * time.Second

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
		assert.Equal(t, 3, snap.Line, "at the instruction that caused it")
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

// modesProgram goes from real mode to 64-bit code.
const modesProgram = `.code16
start:
	cli
	xor %ax, %ax
	mov %ax, %ds
	mov %ax, %ss
	mov $0x7000, %sp
	lgdt gdtr
	mov %cr0, %eax
	or $1, %al
	mov %eax, %cr0
	ljmp $0x08, $pm # switch32
.code32
pm:
	mov $0x10, %ax # pm
	mov %ax, %ds
	mov %ax, %es
	mov %ax, %ss
	mov $0x7000, %esp
	mov $0x1000, %edi
	xor %eax, %eax
	mov $0xc00, %ecx
	rep stosl # fill
	movl $0x2003, 0x1000
	movl $0x3003, 0x2000
	movl $0x83, 0x3000
	push $0x12345678
	call func32 # pushed32
	mov %cr4, %eax # after32
	or $0x20, %eax
	mov %eax, %cr4
	mov $0x1000, %eax
	mov %eax, %cr3
	mov $0xc0000080, %ecx
	rdmsr
	or $0x100, %eax
	wrmsr
	mov %cr0, %eax
	or $0x80000000, %eax
	mov %eax, %cr0
	ljmp $0x18, $lm # switch64
func32:
	ret
.code64
lm:
	mov $0x6000, %rsp # lm
	push $0x55
	call func # call64
	pushf # pushf64
	pop %rax # popflags
	hlt
func:
	ret # infunc
.align 8
gdt:
	.quad 0
	.quad 0x00cf9a000000ffff
	.quad 0x00cf92000000ffff
	.quad 0x00af9a000000ffff
gdtr:
	.word . - gdt - 1
	.long gdt
` + bootEnd

func markedLine(t *testing.T, src, marker string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.HasSuffix(l, "# "+marker) {
			return i + 1
		}
	}
	require.FailNow(t, "no line marked "+marker)
	return 0
}

// qemuSession boots a GAS boot sector, whose source is src, for a test that runs
// to marked lines of it.
type qemuSession struct {
	t    *testing.T
	eng  *GDBEngine
	ch   <-chan Event
	src  string
	file string
}

func newQEMUSession(t *testing.T, src string) (*qemuSession, Snapshot) {
	t.Helper()
	eng, spec := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, src)
	ch, snap := qemuStart(t, eng, spec)
	return &qemuSession{t, eng, ch, src, filepath.Join(filepath.Dir(spec.BinaryPath), "main.s")}, snap
}

func (q *qemuSession) line(marker string) int {
	q.t.Helper()
	return markedLine(q.t, q.src, marker)
}

func (q *qemuSession) do(cmd func() error) Snapshot {
	q.t.Helper()
	return qemuDo(q.t, q.ch, cmd)
}

func (q *qemuSession) runTo(marker string) Snapshot {
	q.t.Helper()
	return q.do(func() error { return q.eng.RunToLocation(Breakpoint{File: q.file, Line: q.line(marker)}) })
}

func TestQEMUMachineState(t *testing.T) {
	q, snap := newQEMUSession(t, modesProgram)
	require.NotNil(t, snap.Machine)
	assert.Equal(t, 16, snap.Machine.Bits)
	assert.Equal(t, 2, snap.WordSize)
	require.Len(t, snap.Machine.Screen, 2000)
	var text strings.Builder
	for _, c := range snap.Machine.Screen {
		text.WriteByte(byte(c))
	}
	assert.Contains(t, text.String(), "SeaBIOS")
	assert.Empty(t, snap.VMMap, "the process ID QEMU reports is not one of this computer")
	assert.Nil(t, snap.SyscallCall)
	assert.Empty(t, snap.Frames)
	assert.NotEmpty(t, snap.FramesReason)
	assert.Equal(t, StepOutDisabled, snap.StepOut.Method)
	assert.Contains(t, snap.StepOut.Reason, "16-bit")

	snap = q.runTo("switch32")
	assert.Equal(t, "16-bit protected", snap.Machine.Mode())
	snap = q.runTo("pm")
	assert.Equal(t, "32-bit protected", snap.Machine.Mode())
	assert.Equal(t, uint64(0x1f), uint64(snap.Machine.GDT.Limit))
	snap = q.runTo("pushed32")
	assert.Equal(t, 4, snap.WordSize)
	require.Len(t, snap.Stack, StackPreviewSlots)
	assert.Equal(t, uint64(0x12345678), snap.Stack[0].Value)
	assert.Equal(t, snap.Stack[0].Address+4, snap.Stack[1].Address)
	snap = q.runTo("call64")
	assert.Equal(t, "64-bit long", snap.Machine.Mode())
	assert.Equal(t, 8, snap.WordSize)
	assert.Equal(t, uint64(0x55), snap.Stack[0].Value)
	assert.Equal(t, "LME LMA", snap.Machine.Control[4].Summary())
}

// basesProgram runs with CS and SS bases that are not 0.
const basesProgram = `.code16
start:
	mov $0x0900, %ax
	mov %ax, %ss
	mov $0x100, %sp
	ljmp $0x07c0, $high - start
high:
	mov $0x1234, %ax # high
	push %ax
	nop # pushed
	hlt
` + bootEnd

func TestQEMUSegmentBases(t *testing.T) {
	q, _ := newQEMUSession(t, basesProgram)
	for range 4 {
		q.do(q.eng.StepInstruction)
	}
	q.do(q.eng.StepInstruction)
	snap := q.do(q.eng.StepInstruction)
	require.NotNil(t, snap.Machine)
	assert.Equal(t, uint64(0x7c00), snap.Machine.Segments[0].Base)
	raw, ok := regValue(snap, "RIP")
	require.True(t, ok)
	assert.Less(t, raw.Value, uint64(0x200), "the register row keeps the offset")
	assert.Equal(t, 0x7c00+raw.Value, snap.RIP)
	assert.Equal(t, uint64(0x90fe), snap.RSP)
	assert.Equal(t, uint64(0x1234), snap.Stack[0].Value)
	assert.Equal(t, uint64(0x90fe), snap.Stack[0].Address)
}

// Every stop from real mode to 64-bit code has the right line and instruction.
func TestQEMUStepThroughTheModes(t *testing.T) {
	q, snap := newQEMUSession(t, modesProgram)
	lines := strings.Split(modesProgram, "\n")
	for snap.Line != q.line("call64") {
		require.Equal(t, q.file, snap.File)
		require.Positive(t, snap.Line)
		src := strings.Fields(strings.TrimPrefix(lines[snap.Line-1], "\trep "))
		if snap.Line == 2 {
			src = []string{"cli"} // the label's line has the first instruction's address
		}
		require.NotEmpty(t, snap.CurrentInsn)
		got := mnemonicOf(snap.CurrentInsn)
		require.Equal(t, src[0][:2], got[:2], "line %d: %q is shown as %q", snap.Line, lines[snap.Line-1], snap.CurrentInsn)
		if snap.Line == q.line("fill") {
			snap = q.runTo("pushed32")
			continue
		}
		snap = q.do(q.eng.StepInstruction)
	}
	assert.Equal(t, 64, snap.Machine.Bits)
}

func TestQEMUAddressBreakpoints(t *testing.T) {
	q, snap := newQEMUSession(t, basesProgram)
	next := snap.RIP + 3
	require.NoError(t, q.eng.SetAddressBreakpoints([]uint64{next}))
	require.ErrorIs(t, q.eng.RunToAddress(next+1), ErrMidInstruction)
	snap = q.do(func() error { return q.eng.RunToAddress(next + 2) })
	assert.Equal(t, next, snap.RIP, "the breakpoint comes first")
}

// waitKey waits for a key in the BIOS.
const waitKey = `.code16
start:
	xor %ax, %ax
	int $0x16 # wait
	nop # after
1:	jmp 1b
` + bootEnd

func TestQEMUPauseInTheBIOS(t *testing.T) {
	master, slave, err := pty.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = master.Close(), slave.Close() })
	eng, spec := qemuFixture(t, toolchain.GASBackend{}, toolchain.MachineBootSector, waitKey)
	spec.TTY = slave.Name()
	ch, _ := qemuStart(t, eng, spec)
	q := &qemuSession{t, eng, ch, waitKey, filepath.Join(filepath.Dir(spec.BinaryPath), "main.s")}
	require.NoError(t, q.eng.Continue())
	waitEvent(t, q.ch, EventRunning, qemuTimeout)
	time.Sleep(300 * time.Millisecond) // for the BIOS to reach its wait loop
	snap := q.do(q.eng.Interrupt)
	assert.Equal(t, uint64(0xf0000), snap.RIP&^0xffff)
	assert.Empty(t, snap.File)
	assert.Zero(t, snap.Line)
	require.NotEmpty(t, snap.Disasm)
	assert.Equal(t, snap.RIP, snap.Disasm[0].Address, "nothing says where an instruction before it starts")
	assert.NotEmpty(t, snap.CurrentInsn)

	require.NoError(t, q.eng.SetBreakpoints([]Breakpoint{{File: q.file, Line: q.line("after")}}))
	_, err = master.WriteString("a") // the BIOS reads keys from the serial port too
	require.NoError(t, err)
	snap = q.do(q.eng.Continue)
	assert.Equal(t, q.line("after"), snap.Line)
}
