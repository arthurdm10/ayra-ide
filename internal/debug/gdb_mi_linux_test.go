package debug

import (
	"bytes"
	"compress/zlib"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/pty"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// gdbFixture builds src (the GAS default program when empty) and returns an
// engine, skipping when the toolchain or gdb is missing.
func gdbFixture(t *testing.T, src string) (*GDBEngine, *toolchain.BuildResult) {
	t.Helper()
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}
	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}
	if src == "" {
		src = toolchain.DefaultSource(toolchain.KindGAS)
	}
	br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: src})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	require.NoError(t, err, "GASBackend.Build failed")
	t.Cleanup(eng.Stop)
	return eng, br
}

// waitEvent returns the next event of kind, skipping others. It fails on
// timeout or when the channel closes first.
func waitEvent(t *testing.T, ch <-chan Event, kind EventKind, timeout time.Duration) Event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed while waiting for kind %d", kind)
			if ev.Kind == kind {
				return ev
			}
		case <-deadline:
			require.FailNow(t, fmt.Sprintf("timed out after %v waiting for event kind %d", timeout, kind))
		}
	}
}

// waitClosed drains ch and fails unless it closes within timeout.
func waitClosed(t *testing.T, ch <-chan Event, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			require.FailNow(t, fmt.Sprintf("event channel not closed within %v", timeout))
		}
	}
}

func startSession(t *testing.T, eng *GDBEngine, spec LaunchSpec) (<-chan Event, Snapshot) {
	t.Helper()
	ch, err := eng.Start(t.Context(), spec)
	require.NoError(t, err, "GDBEngine.Start failed")
	return ch, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
}

func regValue(snap Snapshot, name string) (RegisterEntry, bool) {
	for _, r := range snap.Registers {
		if r.Name == name {
			return r, true
		}
	}
	return RegisterEntry{}, false
}

func TestGDBEngineStepAndReadMemory(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.NotZero(t, snap.RIP, "expected initial snapshot with non-zero RIP/RSP")
	require.NotZero(t, snap.RSP, "expected initial snapshot with non-zero RIP/RSP")
	ef, err := elf.Open(br.BinaryPath)
	require.NoError(t, err, "elf.Open")
	entry := ef.Entry
	_ = ef.Close()
	require.Equal(t, "entry", snap.StopReason, "initial stop = reason")
	require.Empty(t, snap.Signal, "initial stop = reason")
	require.Equal(t, br.SourcePath, snap.File, "initial stop = reason")
	require.Equal(t, entry, snap.RIP, "initial stop = reason")
	require.Len(t, snap.Registers, len(displayRegOrder), "expected %d registers, got %d", len(displayRegOrder), len(snap.Registers))
	require.Len(t, snap.Flags, len(flagDefs), "expected %d flags, got %d", len(flagDefs), len(snap.Flags))
	require.NotEmpty(t, snap.Stack, "expected non-empty stack preview at RSP 0x%x", snap.RSP)

	_, err = eng.ReadMemory(snap.RSP, 0)
	require.Error(t, err, "expected error for length=0")
	_, err = eng.ReadMemory(snap.RSP, 4097)
	require.Error(t, err, "expected error for length=4097")
	mem, err := eng.ReadMemory(snap.RSP, 16)
	require.NoError(t, err, "ReadMemory(RSP, 16) failed")
	require.Len(t, mem, 16, "expected 16 bytes from ReadMemory")
	q := binary.LittleEndian.Uint64(mem[:8])
	require.Equal(t, snap.Stack[0].Value, q, "ReadMemory first qword 0x%x != Stack[0].Value 0x%x", q, snap.Stack[0].Value)

	// Step twice: `xor rax, rax` then `mov rcx, 5`.
	require.NoError(t, eng.StepInstruction(), "step 1 failed")
	snap1 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.NoError(t, eng.StepInstruction(), "step 2 failed")
	snap2 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.NotEqual(t, snap1.RIP, snap2.RIP, "expected RIP to advance after step: 0x%x -> 0x%x", snap1.RIP, snap2.RIP)
	rcx, ok := regValue(snap2, "RCX")
	require.True(t, ok, "expected RCX=5 (Changed=true) after `mov rcx, 5`, got found=%v entry=%+v", ok, rcx)
	require.Equal(t, uint64(5), rcx.Value, "expected RCX=5 (Changed=true) after `mov rcx, 5`, got found=%v entry=%+v", ok, rcx)
	require.True(t, rcx.Changed, "expected RCX=5 (Changed=true) after `mov rcx, 5`, got found=%v entry=%+v", ok, rcx)

	// Continue to program exit and confirm exit code 15 (sum 1..5).
	require.NoError(t, eng.Continue(), "Continue failed")
	require.Equal(t, 15, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
	waitClosed(t, ch, 5*time.Second)

	require.ErrorIs(t, eng.StepInstruction(), ErrNotActive, "expected ErrNotActive after target exit")
	eng.Stop()
	eng.Stop()
}

func TestGDBEngineLineBreakpoint(t *testing.T) {
	eng, br := gdbFixture(t, "")

	// Line 24 is `push rax` right after the 1..5 sum loop in DefaultSource(KindGAS).
	const bpLine = 24
	ch, _ := startSession(t, eng, LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: bpLine}},
	})

	require.NoError(t, eng.Continue(), "Continue to breakpoint failed")
	bpSnap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, bpLine, bpSnap.Line, "expected stop at line %d, got line=%d reason=%q", bpLine, bpSnap.Line, bpSnap.StopReason)
	rax, _ := regValue(bpSnap, "RAX")
	require.Equal(t, uint64(15), rax.Value, "expected RAX=15 at line %d", bpLine)

	require.NoError(t, eng.Continue(), "Continue to exit failed")
	require.Equal(t, 15, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
}

const infiniteLoopSrc = ".section .text\n.global _start\n_start:\n    mov $1, %rax\n1:  inc %rax\n    jmp 1b\n"

func TestGDBEngineConcurrentStopDuringContinue(t *testing.T) {
	eng, br := gdbFixture(t, infiniteLoopSrc)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.NoError(t, eng.Continue(), "Continue failed")
	waitEvent(t, ch, EventRunning, 5*time.Second)
	time.Sleep(100 * time.Millisecond)
	pid := eng.currentSession().cmd.Process.Pid

	stopDone := make(chan struct{})
	go func() {
		eng.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "GDBEngine.Stop deadlocked while the target was running")
	}
	waitClosed(t, ch, 2*time.Second)

	// The channel closes only after GDB is reaped, so not even a zombie remains.
	require.ErrorIs(t, syscall.Kill(pid, 0), syscall.ESRCH, "gdb pid %d still exists after Stop: kill(0)", pid)
	require.ErrorIs(t, eng.StepInstruction(), ErrNotActive, "expected ErrNotActive after Stop")
}

func TestGDBEngineInterruptInfiniteLoop(t *testing.T) {
	eng, br := gdbFixture(t, infiniteLoopSrc)
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	require.Equal(t, "entry", snap.StopReason, "initial StopReason = %q, want entry", snap.StopReason)
	require.NoError(t, eng.Interrupt(), "Interrupt while stopped must be a no-op")

	require.NoError(t, eng.Continue(), "Continue failed")
	waitEvent(t, ch, EventRunning, 5*time.Second)
	time.Sleep(200 * time.Millisecond)
	err := eng.StepInstruction()
	require.ErrorIs(t, err, ErrRunning, "StepInstruction while running = %v, want ErrRunning", err)
	require.NoError(t, eng.Interrupt(), "Interrupt failed")
	intr := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "SIGINT", intr.Signal, "interrupt stop = signal")
	require.NotEqual(t, 0, intr.Line, "interrupt stop = signal")

	require.NoError(t, eng.NextInstruction(), "NextInstruction after interrupt failed")
	require.Empty(t, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.Signal, "step stop Signal")

	eng.Stop()
	waitClosed(t, ch, 2*time.Second)
}

func TestGDBEngineBackToBackSteps(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.NoError(t, eng.StepInstruction(), "first step failed")
	err := eng.StepInstruction()
	require.ErrorIs(t, err, ErrRunning, "second step = %v, want ErrRunning", err)
	waitEvent(t, ch, EventStopped, 2*time.Second)

	quiet := time.After(300 * time.Millisecond)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed unexpectedly")
			require.NotEqual(t, EventStopped, ev.Kind, "second EventStopped arrived: the rejected step reached gdb")
		case <-quiet:
			return
		}
	}
}

func TestGDBStartWithArgs(t *testing.T) {
	const argcExitSrc = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rdi, [rsp]
    mov rax, 60
    syscall
`
	eng, br := gdbFixture(t, argcExitSrc)

	ch, _ := startSession(t, eng, LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{"arg1", "arg2"},
		WorkDir:    t.TempDir(),
	})
	require.NoError(t, eng.Continue(), "Continue failed")
	ev := waitEvent(t, ch, EventExited, 5*time.Second)
	require.Equal(t, 3, ev.ExitCode, "exit code = %d, want 3 (argv[0] + 2 args)", ev.ExitCode)

	// An argument containing spaces stays a single argv element (argc == 3).
	ch2, _ := startSession(t, eng, LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{"arg with space", "arg2"},
	})
	waitClosed(t, ch, 2*time.Second) // the first session is gone
	require.NoError(t, eng.Continue(), "Continue (spaced arg) failed")
	ev = waitEvent(t, ch2, EventExited, 5*time.Second)
	require.Equal(t, 3, ev.ExitCode, "exit code = %d, want 3 for spaced arg", ev.ExitCode)
}

// TestGDBStartIgnoresLoginShell checks that launching does not depend on the
// user's SHELL: with a SHELL that cannot run anything, the program still stops
// at its entry point, argv[1] arrives byte for byte (shell metacharacters
// included), and the program still sees the original SHELL value.
func TestGDBStartIgnoresLoginShell(t *testing.T) {
	const (
		shell = "/bin/false"
		arg   = `a b"c\d$HOME*;'e`
	)
	t.Setenv("SHELL", shell)
	// Exit code: len(argv[1]) plus 64 when envp contains "SHELL=/bin/false".
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rsi, [rsp+16]
    xor rdi, rdi
1:  cmp byte ptr [rsi+rdi], 0
    je 2f
    inc rdi
    jmp 1b
2:  mov rax, [rsp]
    lea rbx, [rsp+rax*8+16]
3:  mov rsi, [rbx]
    test rsi, rsi
    jz 5f
    lea rdx, [rip+want]
    mov ecx, 17
    mov r8, rsi
    mov r9, rdx
4:  mov al, [r8]
    cmp al, [r9]
    jne 6f
    inc r8
    inc r9
    dec ecx
    jnz 4b
    add rdi, 64
    jmp 5f
6:  add rbx, 8
    jmp 3b
5:  mov rax, 60
    syscall
.section .rodata
want: .asciz "SHELL=/bin/false"
`
	eng, br := gdbFixture(t, src)

	ch, snap := startSession(t, eng, LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{arg},
		WorkDir:    t.TempDir(),
	})
	ef, err := elf.Open(br.BinaryPath)
	require.NoError(t, err, "elf.Open")
	entry := ef.Entry
	_ = ef.Close()
	require.Equal(t, "entry", snap.StopReason, "initial stop = reason")
	require.Equal(t, entry, snap.RIP, "initial stop = reason")
	require.NoError(t, eng.Continue(), "Continue failed")
	ev := waitEvent(t, ch, EventExited, 5*time.Second)
	require.Equal(t, len(arg)+64, ev.ExitCode, "exit code = %d, want %d (len(argv[1]) + 64 for the original SHELL)", ev.ExitCode, len(arg)+64)
}

func TestGDBStartInvalidWorkDirFailsCleanly(t *testing.T) {
	eng, br := gdbFixture(t, "")

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	_, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
		WorkDir:    missingDir,
	})
	require.Error(t, err, "expected Start to fail for non-existent WorkDir %q", missingDir)

	// Verify session was cleaned up and GDB process reaped.
	require.ErrorIs(t, eng.StepInstruction(), ErrNotActive, "expected ErrNotActive after failed Start")
}

// ptyStdinSrc prompts without a newline, echoes one stdin line as
// "got:<line>", then spins so the test can interrupt it.
const ptyStdinSrc = `.intel_syntax noprefix
.section .data
prompt: .ascii "Enter:"
gotmsg: .ascii "got:"
.section .bss
buf: .skip 64
.section .text
.global _start
_start:
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + prompt]
    mov edx, 6
    syscall
    xor eax, eax
    xor edi, edi
    lea rsi, [rip + buf]
    mov edx, 64
    syscall
    mov r12, rax
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + gotmsg]
    mov edx, 4
    syscall
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + buf]
    mov rdx, r12
    syscall
1:  jmp 1b
`

// TestGDBEngineStdinAndInterruptOnPTY proves the inferior's stdio runs on the
// pty given as LaunchSpec.TTY: its output (even a partial line written right
// before a stop) reaches the master, stdin typed there reaches it, and MI stop
// records still parse because inferior output no longer shares GDB's pipe.
func TestGDBEngineStdinAndInterruptOnPTY(t *testing.T) {
	eng, br := gdbFixture(t, ptyStdinSrc)
	master, slave, err := pty.Open()
	require.NoError(t, err, "pty.Open")
	var mu sync.Mutex
	var out strings.Builder
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			mu.Lock()
			out.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		eng.Stop()
		_ = slave.Close()
		_ = master.Close()
		<-pumpDone
	})
	waitOutput := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			got := out.String()
			mu.Unlock()
			if strings.Contains(got, want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		require.FailNow(t, fmt.Sprintf("master output %q does not contain %q within 2s", out.String(), want))
	}

	// The line right after the prompt write: the stop lands just after the
	// inferior wrote "Enter:" with no trailing newline.
	readLine := slices.Index(strings.Split(ptyStdinSrc, "\n"), "    xor eax, eax") + 1
	ch, snap := startSession(t, eng, LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: readLine}},
		TTY:         slave.Name(),
	})
	require.True(t, strings.HasSuffix(snap.File, filepath.Base(br.SourcePath)), "entry stop File = %q, want suffix %q", snap.File, filepath.Base(br.SourcePath))

	require.NoError(t, eng.Continue(), "Continue to breakpoint failed")
	require.Equal(t, readLine, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.Line, "stop after partial-line write at line")
	waitOutput("Enter:")

	require.NoError(t, eng.Continue(), "Continue failed")
	_, err = master.WriteString("ping\n")
	require.NoError(t, err, "master write")
	waitOutput("got:ping")

	require.NoError(t, eng.Interrupt(), "Interrupt failed")
	intr := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "SIGINT", intr.Signal, "interrupt stop Signal = %q, want SIGINT", intr.Signal)
	require.NoError(t, eng.StepInstruction(), "StepInstruction failed")
	waitEvent(t, ch, EventStopped, 5*time.Second)

	eng.Stop()
	waitClosed(t, ch, 3*time.Second)
}

// TestGDBEngineBreakpointInIncludeFile checks source-line breakpoints in an
// included file, for a build from disk (clean) and from a buffer staged in a
// temp directory (dirty), and live SetBreakpoints updates.
func TestGDBEngineBreakpointInIncludeFile(t *testing.T) {
	const (
		libLine  = 2 // `inc rax` in add_one
		mainLine = 7 // the instruction after `call add_one`
		timeout  = 30 * time.Second
	)
	flavors := []struct {
		name    string
		backend toolchain.Backend
		main    string
		src     string
		lib     string
	}{
		{
			name:    "GAS",
			backend: toolchain.GASBackend{},
			main:    "main.s",
			src:     ".section .text\n.global _start\n.include \"lib.inc\"\n_start:\n    mov $41, %rax\n    call add_one\n    mov %rax, %rdi\n    mov $60, %rax\n    syscall\n",
			lib:     "add_one:\n    inc %rax\n    ret\n",
		},
		{
			name:    "Clang",
			backend: toolchain.ClangBackend{},
			main:    "main.s",
			src:     ".section .text\n.global _start\n.include \"lib.inc\"\n_start:\n    mov $41, %rax\n    call add_one\n    mov %rax, %rdi\n    mov $60, %rax\n    syscall\n",
			lib:     "add_one:\n    inc %rax\n    ret\n",
		},
		{
			name:    "NASM",
			backend: toolchain.NASMBackend{},
			main:    "main.asm",
			src:     "section .text\nglobal _start\n%include \"lib.inc\"\n_start:\n    mov rax, 41\n    call add_one\n    mov rdi, rax\n    mov rax, 60\n    syscall\n",
			lib:     "add_one:\n    inc rax\n    ret\n",
		},
	}
	for _, fl := range flavors {
		for _, dirty := range []bool{false, true} {
			name := fl.name + "/clean"
			if dirty {
				name = fl.name + "/dirty"
			}
			t.Run(name, func(t *testing.T) {
				if !fl.backend.Available() {
					t.Skipf("%s toolchain not available on PATH", fl.name)
				}
				eng := NewGDBEngine()
				if !eng.Available() {
					t.Skip("gdb not available on PATH")
				}
				t.Cleanup(eng.Stop)
				require.ErrorIs(t, eng.SetBreakpoints(nil), ErrNotActive, "SetBreakpoints with no session")

				dir, err := filepath.EvalSymlinks(t.TempDir())
				require.NoError(t, err, "EvalSymlinks")
				mainPath := filepath.Join(dir, fl.main)
				libPath := filepath.Join(dir, "lib.inc")
				require.NoError(t, os.WriteFile(mainPath, []byte(fl.src), 0o644))
				require.NoError(t, os.WriteFile(libPath, []byte(fl.lib), 0o644))
				req := toolchain.BuildRequest{SourcePath: mainPath}
				if dirty {
					req.Source = fl.src
				}
				br, err := fl.backend.Build(t.Context(), req)
				if br != nil {
					t.Cleanup(func() { _ = br.Cleanup() })
				}
				require.NoError(t, err, "Build")
				if dirty {
					require.NotEqual(t, mainPath, br.SourcePath, "dirty build was not staged")
				}

				ch, err := eng.Start(t.Context(), LaunchSpec{
					BinaryPath:  br.BinaryPath,
					Breakpoints: []Breakpoint{{File: "/nope.s", Line: 1}, {File: libPath, Line: libLine}},
				})
				require.NoError(t, err, "Start")
				// A bad launch breakpoint is reported as output, not a failed start.
				var out strings.Builder
				deadline := time.After(timeout)
				for entry := false; !entry; {
					select {
					case ev, ok := <-ch:
						require.True(t, ok, "event channel closed before the entry stop")
						out.WriteString(ev.Text)
						entry = ev.Kind == EventStopped
					case <-deadline:
						require.FailNow(t, "timed out waiting for the entry stop")
					}
				}
				require.Contains(t, out.String(), "breakpoint /nope.s:1: ", "startup output does not report the /nope.s:1 breakpoint")

				// 1. The breakpoint in the include file hits.
				require.NoError(t, eng.Continue(), "Continue")
				snap := waitEvent(t, ch, EventStopped, timeout).Snapshot
				require.Equal(t, libPath, snap.File)
				require.Equal(t, libLine, snap.Line)

				// 2. A bad breakpoint is reported; the valid one still applies.
				err = eng.SetBreakpoints([]Breakpoint{{File: "/nope.s", Line: 1}, {File: br.SourcePath, Line: mainLine}})
				require.Error(t, err, "SetBreakpoints error")
				require.Contains(t, err.Error(), "/nope.s:1", "SetBreakpoints error")
				require.NoError(t, eng.Continue(), "Continue")
				snap = waitEvent(t, ch, EventStopped, timeout).Snapshot
				require.Equal(t, br.SourcePath, snap.File)
				require.Equal(t, mainLine, snap.Line)

				// 3. Clearing every breakpoint lets the program run to its exit.
				require.NoError(t, eng.SetBreakpoints(nil), "SetBreakpoints(nil)")
				require.NoError(t, eng.Continue(), "Continue")
				require.Equal(t, 42, waitEvent(t, ch, EventExited, timeout).ExitCode)
			})
		}
	}
}

// TestGDBEngineClangBreakpointAroundInclude: Clang is given the included text
// inline, so lines before, inside and after the .include must still be the ones
// the user sees. The space checks that such a path survives the line markers.
func TestGDBEngineClangBreakpointAroundInclude(t *testing.T) {
	const (
		src = ".globl _start\n_start:\n    mov $41, %rax\n.include \"lib.inc\"\n    mov %rax, %rdi\n    mov $60, %rax\n    syscall\n"
		lib = "    nop\n    inc %rax"
	)
	backend := toolchain.ClangBackend{}
	if !backend.Available() {
		t.Skip("clang/ld not available on PATH")
	}
	for _, dirty := range []bool{false, true} {
		t.Run(map[bool]string{false: "clean", true: "dirty"}[dirty], func(t *testing.T) {
			eng := NewGDBEngine()
			if !eng.Available() {
				t.Skip("gdb not available on PATH")
			}
			t.Cleanup(eng.Stop)
			dir, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			dir = filepath.Join(dir, "my dir")
			require.NoError(t, os.Mkdir(dir, 0o755))
			mainPath, libPath := filepath.Join(dir, "prog.s"), filepath.Join(dir, "lib.inc")
			err = errors.Join(
				os.WriteFile(mainPath, []byte(src), 0o600),
				os.WriteFile(libPath, []byte(lib), 0o600),
			)
			require.NoError(t, err)
			req := toolchain.BuildRequest{SourcePath: mainPath}
			if dirty {
				req.Source = src
			}
			br, err := backend.Build(t.Context(), req)
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			require.NoError(t, err, "Build")
			stops := []Breakpoint{
				{File: br.SourcePath, Line: 5},
				{File: libPath, Line: 2},
				{File: br.SourcePath, Line: 6},
			}
			ch, err := eng.Start(t.Context(), LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: stops})
			require.NoError(t, err, "Start")
			// The entry stop is the instruction before the include.
			want := []Breakpoint{{File: br.SourcePath, Line: 3}, stops[1], stops[0], stops[2]}
			for i, w := range want {
				if i > 0 {
					require.NoError(t, eng.Continue(), "Continue")
				}
				snap := waitEvent(t, ch, EventStopped, 30*time.Second).Snapshot
				require.Equal(t, w.File, snap.File, "stop %d", i)
				require.Equal(t, w.Line, snap.Line, "stop %d", i)
			}
		})
	}
}

// TestLibcStopAtMain runs the StopAtMain launch path against a real gcc libc
// build: a temporary breakpoint at main, -exec-run on a pty, and an argument
// with a space. main returns argc-2, so exit code 0 also proves the argument
// stayed one argv element. Its name avoids "GDB" on purpose: the GDB version
// matrix runs -run GDB in containers without gcc.
func TestLibcStopAtMain(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not available on PATH")
	}
	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}
	const src = `.text
.globl main
.type main, @function
main:
    lea -2(%rdi), %eax
    ret
.size main, .-main
.section .note.GNU-stack,"",@progbits
`
	br, err := toolchain.GASBackend{}.Build(t.Context(), toolchain.BuildRequest{Source: src, LinkLibc: true})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	require.NoError(t, err, "libc build failed")
	t.Cleanup(eng.Stop)

	ef, err := elf.Open(br.BinaryPath)
	require.NoError(t, err, "elf.Open")
	syms, err := ef.Symbols()
	_ = ef.Close()
	require.NoError(t, err, "ELF symbols")
	i := slices.IndexFunc(syms, func(s elf.Symbol) bool { return s.Name == "main" })
	require.GreaterOrEqual(t, i, 0, "no main symbol")
	mainSym := syms[i]

	master, slave, err := pty.Open()
	require.NoError(t, err, "pty.Open")
	t.Cleanup(func() {
		eng.Stop()
		_ = slave.Close()
		_ = master.Close()
	})

	ch, snap := startSession(t, eng, LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{"arg with space"},
		TTY:        slave.Name(),
		StopAtMain: true,
	})
	require.GreaterOrEqual(t, snap.RIP, mainSym.Value, "first stop RIP")
	require.Less(t, snap.RIP, mainSym.Value+mainSym.Size, "first stop RIP")
	require.NoError(t, eng.Continue(), "Continue failed")
	ev := waitEvent(t, ch, EventExited, 5*time.Second)
	require.Equal(t, 0, ev.ExitCode, "exit code = %d, want 0 (argc 2: the spaced argument is one element)", ev.ExitCode)
}

// TestGDBStopAtEntry starts the system's shell, a stripped dynamic program, and
// a static one: both must stop first at their own entry point.
func TestGDBStopAtEntry(t *testing.T) {
	_, br := gdbFixture(t, "")
	for _, bin := range []string{"/bin/sh", br.BinaryPath} {
		t.Run(filepath.Base(bin), func(t *testing.T) {
			ef, err := elf.Open(bin)
			require.NoError(t, err)
			entry := ef.Entry
			require.NoError(t, ef.Close())

			eng := NewGDBEngine()
			t.Cleanup(eng.Stop)
			ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: bin, Args: []string{"-c", ":"}, StopAtEntry: true})
			require.True(t, snap.LoadBiasKnown)
			assert.Equal(t, entry, snap.RIP-snap.LoadBias)
			assert.Equal(t, "entry", snap.StopReason)
			assert.True(t, snap.ABI.Checked, "the ABI checker is off: %q", snap.ABI.Reason)
			assert.False(t, slices.ContainsFunc(snap.Registers, func(r RegisterEntry) bool { return r.Changed }))

			require.NoError(t, eng.StepInstruction())
			next := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			assert.NotEqual(t, snap.RIP, next.RIP)
			assert.True(t, next.ABI.Checked)
			require.NoError(t, eng.Continue())
			waitEvent(t, ch, EventExited, 5*time.Second)
		})
	}
}

func TestGDBEngineDisassemblyAndFlavor(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.NotEmpty(t, snap.Disasm, "expected non-empty disassembly snapshot at entry")
	foundRIP := false
	for _, dl := range snap.Disasm {
		if dl.Address == snap.RIP {
			foundRIP = true
			require.NotEmpty(t, dl.Opcodes, "incomplete RIP disasm line")
			require.NotEmpty(t, dl.Bytes, "incomplete RIP disasm line")
			require.NotEmpty(t, dl.Text, "incomplete RIP disasm line")
			require.NotEmpty(t, dl.File, "expected mode-5 source info on RIP line")
			require.NotEqual(t, 0, dl.Line, "expected mode-5 source info on RIP line")
		}
	}
	require.True(t, foundRIP, "RIP 0x%x not found in snap.Disasm", snap.RIP)

	require.NoError(t, eng.SetDisassemblyFlavor("intel"), "SetDisassemblyFlavor(intel)")
	intelSnap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "intel", intelSnap.DisasmFlavor, "DisasmFlavor = %q, want intel", intelSnap.DisasmFlavor)
	for _, dl := range intelSnap.Disasm {
		require.False(t, dl.Address == intelSnap.RIP && strings.Contains(dl.Text, "%"), "intel disassembly unexpectedly contains '%%': %q", dl.Text)
	}

	require.NoError(t, eng.SetDisassemblyFlavor("att"), "SetDisassemblyFlavor(att)")
	attSnap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "att", attSnap.DisasmFlavor, "DisasmFlavor = %q, want att", attSnap.DisasmFlavor)
	for _, dl := range attSnap.Disasm {
		require.False(t, dl.Address == attSnap.RIP && !strings.Contains(dl.Text, "%"), "att disassembly missing '%%' register prefix: %q", dl.Text)
	}
}

func TestGDBEngineRefusesMidInstructionBreakpoint(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rax, 1
    mov rdi, rax
    mov rax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	var movLine DisasmLine
	for _, dl := range snap.Disasm {
		if dl.Address == snap.RIP {
			movLine = dl
			break
		}
	}
	require.GreaterOrEqual(t, len(movLine.Bytes), 4, "expected multi-byte mov instruction at RIP, got %+v", movLine)
	midAddr := movLine.Address + 3
	err := eng.SetAddressBreakpoints([]uint64{midAddr})
	require.ErrorIs(t, err, ErrMidInstruction, "SetAddressBreakpoints(0x%x) = %v, want ErrMidInstruction", midAddr, err)

	require.NoError(t, eng.StepInstruction(), "StepInstruction")
	after := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	rax, _ := regValue(after, "RAX")
	require.Equal(t, uint64(1), rax.Value, "RAX after stepping mov rax,1 = %d, want 1 (instruction corrupted?)", rax.Value)
}

func TestGDBEngineUnifiedAndAddressBreakpoints(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    xor rax, rax
    mov rbx, 7
    mov rdi, rbx
    mov rax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, snap := startSession(t, eng, LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: 6}},
		Syntax:      "intel",
	})

	require.NotEmpty(t, snap.BreakpointAddrs, "expected source breakpoint address in snap.BreakpointAddrs, got empty")

	// Pick the 3rd instruction (`mov rdi, rbx`) from Disasm for an address BP.
	var targetAddr uint64
	for _, dl := range snap.Disasm {
		if dl.Address > snap.RIP && strings.Contains(dl.Text, "rdi") {
			targetAddr = dl.Address
			break
		}
	}
	require.NotZero(t, targetAddr, "could not find `mov rdi, rbx` in Disasm: %+v", snap.Disasm)
	require.NoError(t, eng.SetAddressBreakpoints([]uint64{targetAddr}), "SetAddressBreakpoints(0x%x)", targetAddr)

	// First Continue hits source BP at line 6.
	require.NoError(t, eng.Continue(), "Continue 1")
	s1 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, 6, s1.Line, "stop 1 line")
	require.Contains(t, s1.BreakpointAddrs, targetAddr, "expected targetAddr 0x%x in BreakpointAddrs %v", targetAddr, s1.BreakpointAddrs)

	// Second Continue hits address BP at targetAddr.
	require.NoError(t, eng.Continue(), "Continue 2")
	s2 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, targetAddr, s2.RIP, "stop 2 RIP")

	// Clearing address BPs lets the target exit with 7.
	require.NoError(t, eng.SetAddressBreakpoints(nil), "SetAddressBreakpoints(nil)")
	require.NoError(t, eng.Continue(), "Continue 3")
	require.Equal(t, 7, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
}

func TestGDBEngineStepOutGASAndNASM(t *testing.T) {
	const gasSrc = `.intel_syntax noprefix
.section .text
.global _start
_start:
    call outer
    call framed
    mov rdi, 0
    mov rax, 60
    syscall
outer:
    call midpush
    nop
    ret
midpush:
    mov rax, 1
    push rax
    nop
    pop rax
    ret
framed:
    push rbp
    mov rbp, rsp
    nop
    pop rbp
    ret
`
	const nasmSrc = `section .text
global _start
_start:
    call outer
    call framed
    mov rdi, 0
    mov rax, 60
    syscall
outer:
    call midpush
    nop
    ret
midpush:
    mov rax, 1
    push rax
    nop
    pop rax
    ret
framed:
    push rbp
    mov rbp, rsp
    nop
    pop rbp
    ret
`
	cases := []struct {
		name    string
		backend toolchain.Backend
		src     string
	}{
		{"GAS", toolchain.GASBackend{}, gasSrc},
		{"NASM", toolchain.NASMBackend{}, nasmSrc},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.backend.Available() {
				t.Skipf("%s toolchain not available", tc.name)
			}
			eng := NewGDBEngine()
			if !eng.Available() {
				t.Skip("gdb not available")
			}
			br, err := tc.backend.Build(t.Context(), toolchain.BuildRequest{Source: tc.src})
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			require.NoError(t, err, "Build")
			t.Cleanup(eng.Stop)

			ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			require.Equal(t, StepOutDisabled, snap.StepOut.Method, "at _start StepOut = %+v, want Disabled", snap.StepOut)

			// Single-step into outer -> midpush -> past push rax onto nop.
			step := func() Snapshot {
				t.Helper()
				require.NoError(t, eng.StepInstruction(), "StepInstruction")
				return waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			}
			step()      // into outer (`call midpush`)
			step()      // into midpush (`mov rax, 1`)
			step()      // `push rax`
			s := step() // `nop` inside midpush with modified RSP
			require.NotEqual(t, StepOutDisabled, s.StepOut.Method, "inside single-stepped midpush StepOut = %+v, want enabled (shadow or finish)", s.StepOut)
			require.NoError(t, eng.StepOut(), "StepOut from midpush")
			inOuter := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			require.NotEqual(t, StepOutDisabled, inOuter.StepOut.Method, "back in outer StepOut = %+v, want enabled", inOuter.StepOut)
			require.NoError(t, eng.StepOut(), "StepOut from outer")
			backStart := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			require.Equal(t, StepOutDisabled, backStart.StepOut.Method, "back at _start StepOut = %+v, want Disabled", backStart.StepOut)

			// Restart and Continue directly to midpush's nop (line 17 in GAS / 16 in NASM):
			// shadow stack is invalidated by Continue.
			midpushNopLine := 17
			framedNopLine := 23
			if tc.name == "NASM" {
				midpushNopLine = 16
				framedNopLine = 22
			}
			ch2, _ := startSession(t, eng, LaunchSpec{
				BinaryPath:  br.BinaryPath,
				Breakpoints: []Breakpoint{{File: br.SourcePath, Line: midpushNopLine}, {File: br.SourcePath, Line: framedNopLine}},
				Syntax:      "intel",
			})
			require.NoError(t, eng.Continue(), "Continue to midpush nop")
			atMid := waitEvent(t, ch2, EventStopped, 5*time.Second).Snapshot
			require.NotEqual(t, StepOutShadow, atMid.StepOut.Method, "after Continue, shadow stack should be invalidated: %+v", atMid.StepOut)
			if atMid.StepOut.Method == StepOutDisabled {
				require.Error(t, eng.StepOut(), "expected StepOut error when Disabled")
			}
			// Session must still be responsive.
			require.NoError(t, eng.StepInstruction(), "StepInstruction after disabled StepOut")
			waitEvent(t, ch2, EventStopped, 5*time.Second)

			// Continue to framed nop: -exec-finish should succeed.
			require.NoError(t, eng.Continue(), "Continue to framed nop")
			atFramed := waitEvent(t, ch2, EventStopped, 5*time.Second).Snapshot
			require.Equal(t, StepOutFinish, atFramed.StepOut.Method, "inside framed callee StepOut = %+v, want StepOutFinish", atFramed.StepOut)
			require.NoError(t, eng.StepOut(), "StepOut from framed")
			waitEvent(t, ch2, EventStopped, 5*time.Second)
		})
	}
}

func TestGDBEngineRunToLocationAndAddress(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    xor rax, rax
    mov rbx, 3
    mov rdi, rbx
    mov rax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	require.NoError(t, eng.RunToLocation(Breakpoint{File: br.SourcePath, Line: 7}), "RunToLocation")
	s1 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, 7, s1.Line, "RunToLocation stopped at line")

	// Refuse mid-instruction address.
	err := eng.RunToAddress(snap.RIP + 1)
	require.ErrorIs(t, err, ErrMidInstruction, "RunToAddress mid-insn = %v, want ErrMidInstruction", err)

	// Run to `syscall`.
	var sysAddr uint64
	for _, dl := range s1.Disasm {
		if strings.Contains(dl.Text, "syscall") {
			sysAddr = dl.Address
			break
		}
	}
	require.NotZero(t, sysAddr, "could not find syscall in Disasm: %+v", s1.Disasm)
	require.NoError(t, eng.RunToAddress(sysAddr), "RunToAddress(0x%x)", sysAddr)
	s2 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, sysAddr, s2.RIP, "RunToAddress stopped")
}

func TestGDBEngineEvalConsole(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.Error(t, eng.EvalConsole("p 1\np 2"), "expected newline injection error from EvalConsole")

	require.NoError(t, eng.EvalConsole("info registers rax"), "EvalConsole(info registers rax)")
	outEv := waitEvent(t, ch, EventOutput, 5*time.Second)
	require.Contains(t, strings.ToLower(outEv.Text), "rax", "expected rax in EvalConsole output, got %q", outEv.Text)
	// Wait for the snapshot refresh triggered by the first EvalConsole.
	waitEvent(t, ch, EventStopped, 5*time.Second)

	require.NoError(t, eng.EvalConsole("set $rax = 0x1234"), "EvalConsole(set $rax = 0x1234)")
	snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	rax, _ := regValue(snap, "RAX")
	require.Equal(t, uint64(0x1234), rax.Value, "RAX after set")
}

func TestReadsLines(t *testing.T) {
	refused := []string{
		"define foo", "def foo", "document foo", "doc foo", "commands", "commands 1", "comm 1", "actions", "act 2",
		"if 1", "if(1)", "while 0", "whi 0", "  if $rax == 0",
		"python", "py", "pi", "python-interactive", "python-", "guile", "gu", "guile-repl", "gr",
		"compile", "compi code", "compile c", "compile code -r --", "compile -raw", "compile print /x",
		"compile print/x", "compile p -pretty --", "expression --", "expr",
		"with pagination off -- define z", "w pag off --if 1", "wit print pretty -- python",
		"maint with profile off -- if 1", "mt wit profile off -- python",
		"thread apply all if 1", "faas define q", "w pag off -- frame apply all wit pag off -- if 1",
		"pipe if 1 | cat", "| python | cat", "pip -d X define q X cat",
		`eval "if 1"`, `interpreter-exec console "define q"`, "inte console python",
	}
	for _, cmd := range refused {
		assert.True(t, readsLines(cmd), "%q must be refused", cmd)
	}
	allowed := []string{
		"python print(1)", "py print(1)", "pi print(1)", "python(1)", "python-interactive print(1)", "guile (display 1)",
		"compile code int x = 1;", "compile code -r -- int y;", "compile print 1", "compile print/x $rax",
		"compile file x.c", "define-prefix x", "help define", "help if", "echo if 1", "source f.gdb",
		"while-stepping 1", "ws 1", "show commands", "info display", "shell ls", "make", "p $rax",
		"with pagination off -- python print(1)", "pipe echo x | cat", `eval "echo %d\n", 1`,
		`interpreter-exec console "p 1"`, "maint time 1", "set $if = 1", "",
	}
	for _, cmd := range allowed {
		assert.False(t, readsLines(cmd), "%q must be allowed", cmd)
	}
}

// GDB would read the engine's next commands as lines of a typed define, so it
// is refused and the session goes on.
func TestGDBConsoleRefusedDefineKeepsSession(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.ErrorIs(t, eng.EvalConsole("define foo"), errReadsLines)
	require.NoError(t, eng.EvalConsole("set $rax = 0x1234"))
	snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	rax, _ := regValue(snap, "RAX")
	require.Equal(t, uint64(0x1234), rax.Value, "RAX after set")
	require.NoError(t, eng.StepInstruction())
	waitEvent(t, ch, EventStopped, 5*time.Second)
}

func TestGDBEngineReadMemoryRangeGaps(t *testing.T) {
	eng, br := gdbFixture(t, "")
	_, _ = startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	ef, err := elf.Open(br.BinaryPath)
	require.NoError(t, err, "elf.Open")
	var base uint64
	for _, p := range ef.Progs {
		if p.Type == elf.PT_LOAD && p.Off == 0 {
			base = p.Vaddr
			break
		}
	}
	_ = ef.Close()
	require.NotZero(t, base, "could not determine ELF load base")

	reg, err := eng.ReadMemoryRange(base-16, 32)
	require.NoError(t, err, "ReadMemoryRange(base-16, 32)")
	for i := range 16 {
		require.False(t, reg.Valid[i], "expected unmapped byte at offset %d to be invalid", i)
	}
	for i := 16; i < 32; i++ {
		require.True(t, reg.Valid[i], "expected mapped byte at offset %d to be valid", i)
	}
	require.Equal(t, "\x7fELF", string(reg.Data[16:20]), "mapped header")

	zeroReg, err := eng.ReadMemoryRange(0, 16)
	require.NoError(t, err, "ReadMemoryRange(0, 16) returned error")
	for i, v := range zeroReg.Valid {
		require.False(t, v, "zero page byte %d unexpectedly valid", i)
	}
}

func TestGDBEngineStackELFSymbolsAndBranchExplainer(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .text
.global _start
_start:
    xor rax, rax
    cmp rax, 0
    je target
    nop
target:
    call helper
    mov rdi, 0
    mov rax, 60
    syscall
helper:
    nop
    ret
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	step := func() Snapshot {
		t.Helper()
		require.NoError(t, eng.StepInstruction(), "StepInstruction")
		return waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	}
	step()         // after xor -> cmp
	atJe := step() // after cmp -> je target
	require.NotNil(t, atJe.Branch, "at je target Branch = %+v, want je Taken ZF=1", atJe.Branch)
	require.Equal(t, "je", atJe.Branch.Mnemonic, "at je target Branch = %+v, want je Taken ZF=1", atJe.Branch)
	require.True(t, atJe.Branch.Taken, "at je target Branch = %+v, want je Taken ZF=1", atJe.Branch)
	require.Equal(t, "ZF=1", atJe.Branch.FlagState, "at je target Branch = %+v, want je Taken ZF=1", atJe.Branch)
	atCall := step() // after je -> call helper
	preCallRSP := atCall.RSP
	inHelper := step() // after call -> helper
	require.NotEmpty(t, inHelper.Stack, "expected stack[0].Symbol starting with target+, got %+v", inHelper.Stack)
	require.True(t, strings.HasPrefix(inHelper.Stack[0].Symbol, "target+"), "expected stack[0].Symbol starting with target+, got %+v", inHelper.Stack)
	rspEntry, ok := regValue(inHelper, "RSP")
	require.True(t, ok, "RSP PrevValue = 0x%x (Changed=%v), want 0x%x (true)", rspEntry.PrevValue, rspEntry.Changed, preCallRSP)
	require.True(t, rspEntry.Changed, "RSP PrevValue = 0x%x (Changed=%v), want 0x%x (true)", rspEntry.PrevValue, rspEntry.Changed, preCallRSP)
	require.Equal(t, preCallRSP, rspEntry.PrevValue, "RSP PrevValue = 0x%x (Changed=%v), want 0x%x (true)", rspEntry.PrevValue, rspEntry.Changed, preCallRSP)
}

// A .data pointer to a .rodata string pushed on the stack classifies as data
// and telescopes to the string; the VMMap lists [stack] and the binary; a plain
// integer slot stays unclassified and argv[0] near the stack top still previews.
func TestGDBEngineTelescopeStackAndVMMap(t *testing.T) {
	const src = `.intel_syntax noprefix
.section .rodata
msg: .asciz "hello"
.section .data
ptr: .quad msg
.section .text
.global _start
_start:
    lea rax, [rip + ptr]
    push rax
    nop
    mov rax, 60
    xor rdi, rdi
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	var snap Snapshot
	for range 2 { // lea, then push
		require.NoError(t, eng.StepInstruction(), "StepInstruction")
		snap = waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	}

	var sawStack, sawBinary bool
	for _, m := range snap.VMMap {
		sawStack = sawStack || m.Path == "[stack]"
		sawBinary = sawBinary || strings.HasSuffix(m.Path, filepath.Base(br.BinaryPath))
	}
	require.True(t, sawStack, "VMMap stack=%v binary=%v, want both: %+v", sawStack, sawBinary, snap.VMMap)
	require.True(t, sawBinary, "VMMap stack=%v binary=%v, want both: %+v", sawStack, sawBinary, snap.VMMap)
	require.GreaterOrEqual(t, len(snap.Stack), 3, "Stack has %d slots, want at least 3", len(snap.Stack))
	top := snap.Stack[0]
	require.Equal(t, "data", top.Class, "top slot class = %q, want data: %+v", top.Class, top)
	require.NotEmpty(t, top.Chain, "top slot chain")
	require.Equal(t, "hello", top.Chain[len(top.Chain)-1].ASCII, "top slot chain")
	argc := snap.Stack[1]
	require.Equal(t, uint64(1), argc.Value, "argc slot")
	require.Empty(t, argc.Class, "argc slot")
	require.Empty(t, argc.Chain, "argc slot")
	argv0 := snap.Stack[2]
	require.Equal(t, "stack", argv0.Class, "argv[0] slot = %+v, want a stack pointer previewing the program path", argv0)
	require.NotEmpty(t, argv0.Chain, "argv[0] slot = %+v, want a stack pointer previewing the program path", argv0)
	require.True(t, strings.HasPrefix(argv0.Chain[0].ASCII, "/"), "argv[0] slot = %+v, want a stack pointer previewing the program path", argv0)
}

func TestGDBEngineSetDisassemblyFlavorPreservesDelta(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	// Step twice: first is xor rax,rax (already 0), second is mov rcx,5.
	require.NoError(t, eng.StepInstruction(), "StepInstruction 1")
	waitEvent(t, ch, EventStopped, 5*time.Second)
	require.NoError(t, eng.StepInstruction(), "StepInstruction 2")
	afterStep := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var changedName string
	var prevVal, curVal uint64
	for _, r := range afterStep.Registers {
		if r.Changed && r.Name != "RIP" {
			changedName = r.Name
			prevVal = r.PrevValue
			curVal = r.Value
			break
		}
	}
	require.NotEmpty(t, changedName, "expected at least one changed non-RIP register after step, got %+v", afterStep.Registers)

	require.NoError(t, eng.SetDisassemblyFlavor("intel"), "SetDisassemblyFlavor(intel)")
	refreshed := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "refresh", refreshed.StopReason, "StopReason = %q, want refresh", refreshed.StopReason)
	got, ok := regValue(refreshed, changedName)
	require.True(t, ok, "after flavor toggle %s = %+v, want Value=0x%x PrevValue=0x%x Changed=true", changedName, got, curVal, prevVal)
	require.True(t, got.Changed, "after flavor toggle %s = %+v, want Value=0x%x PrevValue=0x%x Changed=true", changedName, got, curVal, prevVal)
	require.Equal(t, prevVal, got.PrevValue, "after flavor toggle %s = %+v, want Value=0x%x PrevValue=0x%x Changed=true", changedName, got, curVal, prevVal)
	require.Equal(t, curVal, got.Value, "after flavor toggle %s = %+v, want Value=0x%x PrevValue=0x%x Changed=true", changedName, got, curVal, prevVal)
}

func TestGDBEngineEvalConsoleContinue(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	require.NoError(t, eng.EvalConsole("continue"), "EvalConsole(continue)")
	require.Equal(t, 15, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
	waitClosed(t, ch, 5*time.Second)
}

// A typed resume runs in the background, so Pause works as it does for the
// buttons. GDB still counts: the interrupt ends the count.
func TestGDBEngineInterruptTypedResume(t *testing.T) {
	for _, cmd := range []string{"continue", "c 3", "stepi 100000000", "nexti 100000000&", "step 100000000"} {
		t.Run(cmd, func(t *testing.T) {
			eng, br := gdbFixture(t, ".intel_syntax noprefix\n.global _start\n_start:\n    jmp _start\n")
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
			require.NoError(t, eng.EvalConsole(cmd))
			waitEvent(t, ch, EventRunning, 5*time.Second)
			require.NoError(t, eng.Interrupt())
			assert.Equal(t, "SIGINT", waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.Signal)
		})
	}
}

func TestGDBEngineLiveEditsAndSetNextInsn(t *testing.T) {
	const src = `.intel_syntax noprefix
.data
val:
    .byte 0x11
.text
.global _start
_start:
    mov rdi, 1
    cmp rdi, 1
    jz skip
    mov rdi, 2
skip:
exit_here:
    movzx rdi, byte ptr [val]
    mov eax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	// 1. WriteRegister updates RDI and re-publishes snapshot.
	require.NoError(t, eng.WriteRegister("rdi", 42), "WriteRegister(rdi, 42)")
	afterReg := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	rdi, ok := regValue(afterReg, "RDI")
	require.True(t, ok, "after WriteRegister RDI = %+v (ok=%v), want 42 changed=true", rdi, ok)
	require.Equal(t, uint64(42), rdi.Value, "after WriteRegister RDI = %+v (ok=%v), want 42 changed=true", rdi, ok)
	require.True(t, rdi.Changed, "after WriteRegister RDI = %+v (ok=%v), want 42 changed=true", rdi, ok)

	// 2. ToggleFlag flips ZF.
	var zfBefore bool
	for _, f := range afterReg.Flags {
		if f.Name == "ZF" {
			zfBefore = f.Set
		}
	}
	require.NoError(t, eng.ToggleFlag("ZF"), "ToggleFlag(ZF)")
	afterFlag := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var zfAfter, zfChanged bool
	for _, f := range afterFlag.Flags {
		if f.Name == "ZF" {
			zfAfter = f.Set
			zfChanged = f.Changed
		}
	}
	require.NotEqual(t, zfBefore, zfAfter, "after ToggleFlag ZF = %v (changed=%v), want %v changed=true", zfAfter, zfChanged, !zfBefore)
	require.True(t, zfChanged, "after ToggleFlag ZF = %v (changed=%v), want %v changed=true", zfAfter, zfChanged, !zfBefore)

	// 3. WriteMemory modifies data byte read back by ReadMemory.
	bufAddr, err := eng.EvalAddress("val")
	require.NoError(t, err, "EvalAddress(val)")
	require.NoError(t, eng.WriteMemory(bufAddr, []byte{0x33}), "WriteMemory")
	afterMem := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "refresh", afterMem.StopReason, "WriteMemory republish StopReason = %q, want refresh", afterMem.StopReason)
	var zfAfterMemChanged bool
	for _, f := range afterMem.Flags {
		if f.Name == "ZF" {
			zfAfterMemChanged = f.Changed
		}
	}
	require.True(t, zfAfterMemChanged, "WriteMemory cleared previous ZF Changed highlight: %+v", afterMem.Flags)
	gotMem, err := eng.ReadMemory(bufAddr, 1)
	require.NoError(t, err, "ReadMemory after WriteMemory")
	require.Len(t, gotMem, 1, "ReadMemory after WriteMemory")
	require.Equal(t, byte(0x33), gotMem[0], "ReadMemory after WriteMemory")

	// Concurrent ToggleFlag calls serialize via editMu and flip both CF and ZF.
	var cfBefore, zfBefore2 bool
	for _, f := range afterMem.Flags {
		switch f.Name {
		case "CF":
			cfBefore = f.Set
		case "ZF":
			zfBefore2 = f.Set
		}
	}
	var flagWG sync.WaitGroup
	flagErrs := make(chan error, 2)
	flagWG.Go(func() { flagErrs <- eng.ToggleFlag("CF") })
	flagWG.Go(func() { flagErrs <- eng.ToggleFlag("ZF") })
	flagWG.Wait()
	close(flagErrs)
	for fErr := range flagErrs {
		require.NoError(t, fErr, "concurrent ToggleFlag")
	}
	_ = waitEvent(t, ch, EventStopped, 5*time.Second)
	afterBoth := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var cfAfter, zfAfter2 bool
	for _, f := range afterBoth.Flags {
		switch f.Name {
		case "CF":
			cfAfter = f.Set
		case "ZF":
			zfAfter2 = f.Set
		}
	}
	require.NotEqual(t, cfBefore, cfAfter, "concurrent ToggleFlag lost an update")
	require.NotEqual(t, zfBefore2, zfAfter2, "concurrent ToggleFlag lost an update")

	// 4. SetNextInstruction rejects mid-instruction target without moving PC.
	err = eng.SetNextInstruction(entry.RIP + 1)
	require.ErrorIs(t, err, ErrMidInstruction, "SetNextInstruction(entry+1) err = %v, want ErrMidInstruction", err)

	// 5. SetNextInstruction to exit_here jumps $pc, refreshes Line, clears stale signal/crash, and exits with patched byte 0x33.
	exitAddr, err := eng.EvalAddress("exit_here")
	require.NoError(t, err, "EvalAddress(exit_here)")
	require.NoError(t, eng.SetNextInstruction(exitAddr), "SetNextInstruction(exit_here)")
	afterJump := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, exitAddr, afterJump.RIP, "after SetNextInstruction RIP")
	require.NotEqual(t, entry.Line, afterJump.Line, "after SetNextInstruction Line")
	require.NotEqual(t, 0, afterJump.Line, "after SetNextInstruction Line")
	require.Empty(t, afterJump.Signal, "after SetNextInstruction stale context")
	require.Nil(t, afterJump.Crash, "after SetNextInstruction stale context")
	require.Nil(t, afterJump.Syscall, "after SetNextInstruction stale context")
	require.NoError(t, eng.Continue(), "Continue")
	require.Equal(t, 0x33, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
	waitClosed(t, ch, 5*time.Second)
}

func TestGDBEngineSIMDReadAndEdit(t *testing.T) {
	const src = `.intel_syntax noprefix
.data
vec:
    .long 0x3f800000, 0xc0200000, 0x40400000, 0x00000000
.text
.global _start
_start:
    movdqu xmm0, xmmword ptr [vec]
    nop
    xor edi, edi
    mov eax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	require.NoError(t, eng.StepInstruction(), "StepInstruction")
	afterLoad := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var xmm0 *SIMDRegister
	for i := range afterLoad.SIMD {
		if strings.HasSuffix(afterLoad.SIMD[i].Name, "MM0") {
			xmm0 = &afterLoad.SIMD[i]
			break
		}
	}
	require.NotNil(t, xmm0, "expected XMM0/YMM0/ZMM0 in snap.SIMD, got %d entries", len(afterLoad.SIMD))
	lanes := DecodeSIMDLanes(xmm0.Bytes, SIMDFmtF32)
	require.GreaterOrEqual(t, len(lanes), 4, "decoded %s f32 lanes = %v", xmm0.Name, lanes)
	require.Equal(t, []string{"1", "-2.5", "3"}, lanes[:3], "decoded %s f32 lanes", xmm0.Name)

	err := eng.WriteSIMDLane(xmm0.Name, string(SIMDFmtF32), 0, "2.5")
	if xstateUnwritable(t, eng, err) {
		return
	}
	require.NoError(t, err, "WriteSIMDLane")
	afterEdit := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var edited *SIMDRegister
	for i := range afterEdit.SIMD {
		if afterEdit.SIMD[i].Name == xmm0.Name {
			edited = &afterEdit.SIMD[i]
			break
		}
	}
	require.NotNil(t, edited, "%s after WriteSIMDLane", xmm0.Name)
	require.True(t, edited.Changed, "expected %s Changed=true after WriteSIMDLane, got %+v", xmm0.Name, edited)
	require.Len(t, edited.PrevBytes, len(edited.Bytes), "expected %s PrevBytes to match Bytes length", xmm0.Name)
	assert.True(t, SIMDLaneChanged(*edited, SIMDFmtF32, 0), "expected lane 0 changed after WriteSIMDLane")
	assert.False(t, SIMDLaneChanged(*edited, SIMDFmtF32, 1), "expected lane 1 unchanged after WriteSIMDLane")
	editedLanes := DecodeSIMDLanes(edited.Bytes, SIMDFmtF32)
	require.NotEmpty(t, editedLanes, "after WriteSIMDLane %s lanes", xmm0.Name)
	require.Equal(t, "2.5", editedLanes[0], "after WriteSIMDLane %s lane 0", xmm0.Name)
}

func TestGDBEngineWatchpointLimitAndTrigger(t *testing.T) {
	const src = `.intel_syntax noprefix
.data
.align 8
v0: .quad 0
v1: .quad 0
v2: .quad 0
v3: .quad 0
v4: .quad 0
.text
.global _start
_start:
    mov qword ptr [v0], 1
    xor edi, edi
    mov eax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	names := []string{"v0", "v1", "v2", "v3"}
	wps := make([]Watchpoint, 0, 4)
	for _, name := range names {
		wp, err := eng.AddWatchpoint(WatchpointSpec{Expr: name, Width: 8, Kind: WatchWrite})
		require.NoError(t, err, "AddWatchpoint(%s)", name)
		wps = append(wps, wp)
	}
	_, err := eng.AddWatchpoint(WatchpointSpec{Expr: "v4", Width: 8, Kind: WatchWrite})
	require.ErrorIs(t, err, ErrWatchpointLimit, "5th AddWatchpoint err = %v, want ErrWatchpointLimit", err)

	require.NoError(t, eng.Continue(), "Continue")
	hit := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, "watchpoint-trigger", hit.StopReason, "StopReason = %q, want watchpoint-trigger", hit.StopReason)

	require.NoError(t, eng.RemoveWatchpoint(wps[0].ID), "RemoveWatchpoint(v0)")
	_, err = eng.AddWatchpoint(WatchpointSpec{Expr: "v4", Width: 8, Kind: WatchWrite})
	require.NoError(t, err, "AddWatchpoint(v4) after removing v0")
	require.Len(t, eng.Watchpoints(), 4, "Watchpoints")
}

func TestGDBEngineSyscallCatchAndContinueUntil(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov eax, 39
    syscall
    xor edi, edi
    mov eax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	// Persistent syscall catchpoint stops on getpid entry and return.
	require.NoError(t, eng.SetSyscallCatch(true), "SetSyscallCatch(true)")
	require.NoError(t, eng.Continue(), "Continue 1")
	entryStop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.NotNil(t, entryStop.Syscall, "entry syscall")
	require.Equal(t, "entry", entryStop.Syscall.Phase, "entry syscall")
	require.Equal(t, 39, entryStop.Syscall.Number, "entry syscall")
	require.NoError(t, eng.Continue(), "Continue 2")
	retStop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.NotNil(t, retStop.Syscall, "return syscall")
	require.Equal(t, "return", retStop.Syscall.Phase, "return syscall")
	require.Equal(t, 39, retStop.Syscall.Number, "return syscall")
	require.Positive(t, retStop.Syscall.RetVal, "return syscall")
	require.Empty(t, retStop.Syscall.Errno, "return syscall")
	require.NoError(t, eng.SetSyscallCatch(false), "SetSyscallCatch(false)")

	// One-shot ContinueUntilSyscall stops on next syscall (exit=60) without staying armed.
	require.NoError(t, eng.ContinueUntilSyscall(), "ContinueUntilSyscall")
	exitSys := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.NotNil(t, exitSys.Syscall, "one-shot syscall")
	require.Equal(t, 60, exitSys.Syscall.Number, "one-shot syscall")
	require.NoError(t, eng.Continue(), "Continue to exit")
	require.Equal(t, 0, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
	waitClosed(t, ch, 5*time.Second)
}

func TestGDBEngineContinueUntilCall(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    nop
    nop
    call helper
    xor edi, edi
    mov eax, 60
    syscall
helper:
    ret
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	callAddr, err := eng.EvalAddress("_start")
	require.NoError(t, err, "EvalAddress(_start)")
	require.NoError(t, eng.ContinueUntilCall(), "ContinueUntilCall")
	stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, callAddr+2, stop.RIP, "stopped RIP (call helper)") // after two 1-byte NOPs
	sess := eng.currentSession()
	sess.bpMu.Lock()
	remaining := len(sess.tempBPs)
	sess.bpMu.Unlock()
	require.Equal(t, 0, remaining, "remaining tempBPs")
	require.NoError(t, eng.Continue(), "Continue")
	require.Equal(t, 0, waitEvent(t, ch, EventExited, 5*time.Second).ExitCode)
	waitClosed(t, ch, 5*time.Second)
}

func TestGDBEngineCrashExplainer(t *testing.T) {
	t.Run("null_deref", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.text
.global _start
_start:
    xor eax, eax
    mov rax, [rax]
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.Continue(), "Continue")
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		require.NotNil(t, stop.Crash)
		require.Equal(t, "SIGSEGV", stop.Crash.Signal)
		require.Equal(t, "SEGV_MAPERR", stop.Crash.CodeName)
		require.Zero(t, stop.Crash.FaultAddr)
		require.NotEmpty(t, stop.Crash.Summary, "expected Summary and Hint")
		require.NotEmpty(t, stop.Crash.Hint, "expected Summary and Hint")
	})

	t.Run("misaligned_movdqa", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.text
.global _start
_start:
    movdqa xmm0, [rsp + 4]
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.Continue(), "Continue")
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		require.NotNil(t, stop.Crash)
		require.Equal(t, "SI_KERNEL", stop.Crash.CodeName)
		require.Contains(t, stop.Crash.Hint, "multiple of 16")
	})

	t.Run("div_by_zero", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.text
.global _start
_start:
    xor edx, edx
    xor eax, eax
    div edx
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.Continue(), "Continue")
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		require.NotNil(t, stop.Crash)
		require.Equal(t, "SIGFPE", stop.Crash.Signal)
		require.Equal(t, "FPE_INTDIV", stop.Crash.CodeName)
	})

	t.Run("write_rodata", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.section .rodata
ro: .byte 0x41
.text
.global _start
_start:
    lea rax, [rip + ro]
    mov byte ptr [rax], 0x42
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.Continue(), "Continue")
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		require.NotNil(t, stop.Crash)
		require.Equal(t, "SIGSEGV", stop.Crash.Signal)
		require.Equal(t, "SEGV_ACCERR", stop.Crash.CodeName)
		require.False(t, !strings.Contains(stop.Crash.Mapping, "r--p") && !strings.Contains(stop.Crash.Summary, "r"), "expected read-only mapping perms in %+v", stop.Crash)
	})
}

// stepWait runs one exec command and returns the stop it produces.
func stepWait(t *testing.T, ch <-chan Event, exec func() error) Snapshot {
	t.Helper()
	require.NoError(t, exec(), "exec command")
	return waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
}

func raxOf(t *testing.T, snap Snapshot) uint64 {
	t.Helper()
	r, ok := regValue(snap, "RAX")
	require.True(t, ok, "RAX missing from snapshot")
	return r.Value
}

func TestGDBEngineReverseStepCallRet(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov rax, 1
    call helper
    xor edi, edi
    mov eax, 60
    syscall
helper:
    add rax, 40
    ret
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	err := eng.ReverseStepInstruction()
	require.ErrorIs(t, err, ErrNoHistory, "ReverseStepInstruction before recording = %v, want ErrNoHistory", err)
	require.NoError(t, eng.SetRecording(true), "SetRecording(true)")
	st := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, RecordFull, st.Record.Mode, "Record.Mode after SetRecording = %v, want full", st.Record.Mode)

	var afterRet Snapshot
	for range 4 { // mov, call, add, ret
		afterRet = stepWait(t, ch, eng.StepInstruction)
	}
	require.Equal(t, uint64(41), raxOf(t, afterRet), "RAX after ret")
	require.Equal(t, RecordFull, afterRet.Record.Mode, "Record after 4 steps")
	require.GreaterOrEqual(t, afterRet.Record.Logged, 4, "Record after 4 steps")

	stepWait(t, ch, eng.ReverseStepInstruction) // undo ret
	atAdd := stepWait(t, ch, eng.ReverseStepInstruction)
	require.Equal(t, uint64(1), raxOf(t, atAdd), "RAX after reversing add")

	atStart := stepWait(t, ch, eng.ReverseContinue)
	require.Equal(t, "no-history", atStart.StopReason, "ReverseContinue stop = reason %q record %+v, want no-history at history start", atStart.StopReason, atStart.Record)
	require.True(t, atStart.Record.AtHistoryStart, "ReverseContinue stop = reason %q record %+v, want no-history at history start", atStart.StopReason, atStart.Record)
	require.Zero(t, raxOf(t, atStart), "RAX at history start")

	// GDB 18.1 steps forward when asked to reverse again at no-history.
	err = eng.ReverseStepInstruction()
	require.ErrorIs(t, err, ErrNoHistory, "ReverseStepInstruction at history start = %v, want ErrNoHistory", err)
	require.False(t, eng.currentSession().running.Load(), "refused reverse step left the session running")

	// A forward exec lifts the guard. GDB 18.1 replays the first step after the
	// history start unevenly (it can skip ahead), so only the state machine is
	// asserted here: the session left the start and reverse stepping is allowed.
	forward := stepWait(t, ch, eng.StepInstruction)
	require.False(t, forward.Record.AtHistoryStart, "forward step stayed at history start: rip 0x%x record %+v", forward.RIP, forward.Record)
	require.NotEqual(t, atStart.RIP, forward.RIP, "forward step stayed at history start: rip 0x%x record %+v", forward.RIP, forward.Record)
	stepWait(t, ch, eng.ReverseStepInstruction)
}

func TestGDBEngineRecordCapDegradesToReadOnly(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov ecx, 20
spin:
    dec ecx
    jnz spin
    xor edi, edi
    mov eax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel", RecordMaxInsns: 6})

	require.NoError(t, eng.SetRecording(true), "SetRecording(true)")
	st := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	require.Equal(t, RecordFull, st.Record.Mode, "Record after enabling")
	require.Equal(t, 6, st.Record.Max, "Record after enabling")

	var degraded Snapshot
	for range 12 {
		snap := stepWait(t, ch, eng.StepInstruction)
		if snap.Record.Mode == RecordReadOnly {
			degraded = snap
			break
		}
	}
	require.Equal(t, RecordReadOnly, degraded.Record.Mode, "recording never degraded to read-only after exceeding the 6-instruction cap")
	require.Contains(t, degraded.Record.Message, "Record cap reached (6 instructions)", "Record.Message = %q, want cap-reached text", degraded.Record.Message)
	err := eng.ReverseStepInstruction()
	require.ErrorIs(t, err, ErrNoHistory, "ReverseStepInstruction in read-only mode = %v, want ErrNoHistory", err)
	next := stepWait(t, ch, eng.StepInstruction) // forward stepping must keep working
	require.Equal(t, RecordReadOnly, next.Record.Mode, "Record.Mode after forward step = %v, want readonly", next.Record.Mode)
}

func TestGDBEngineRecordAVXAndUnsupported(t *testing.T) {
	requireFMA(t)
	ymm1 := func(t *testing.T, snap Snapshot) []byte {
		t.Helper()
		for _, r := range snap.SIMD {
			if strings.HasSuffix(r.Name, "MM1") {
				return r.Bytes
			}
		}
		require.FailNow(t, "YMM1 missing from snapshot")
		return nil
	}
	nonZero := func(b []byte) bool { return slices.ContainsFunc(b, func(v byte) bool { return v != 0 }) }

	t.Run("supported_avx_reverses", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov rax, 0x1122334455667788
    vmovq xmm1, rax
    vpbroadcastq ymm1, xmm1
    vpaddq ymm1, ymm1, ymm1
    vzeroupper
    nop
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.SetRecording(true), "SetRecording(true)")
		waitEvent(t, ch, EventStopped, 5*time.Second)

		// GDB 12–15 cannot log any VEX instruction and degrade at the first one;
		// GDB 16+ record the basic AVX/AVX2 subset. Either way the engine must end
		// in a coherent state: full recording that reverses, or read-only history
		// with GDB's reason.
		var snap Snapshot
		for range 3 { // mov, vmovq, vpbroadcastq
			snap = stepWait(t, ch, eng.StepInstruction)
			if snap.Record.Mode != RecordFull {
				break
			}
		}
		if snap.Record.Mode == RecordReadOnly {
			require.Contains(t, strings.ToLower(snap.Record.Message), "does not support", "read-only without GDB's reason: %q", snap.Record.Message)
			return
		}
		require.Equal(t, RecordFull, snap.Record.Mode, "Record.Mode after AVX = %v (%q), want full or readonly", snap.Record.Mode, snap.Record.Message)
		require.True(t, nonZero(ymm1(t, snap)), "YMM1 still zero after vpbroadcastq")
		stepWait(t, ch, eng.ReverseStepInstruction)        // undo vpbroadcastq
		snap = stepWait(t, ch, eng.ReverseStepInstruction) // undo vmovq
		ymm := ymm1(t, snap)
		require.False(t, nonZero(ymm), "YMM1 = %x after reversing vmovq, want all zero", ymm)
	})

	// The guard looks at the instruction about to run: stopping the recording
	// first keeps GDB 16–18 from wedging on it, so the session stays usable.
	t.Run("fma_single_step_is_guarded", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.text
.global _start
_start:
    nop
    vfmadd213ps ymm0, ymm1, ymm2
    nop
    nop
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.SetRecording(true), "SetRecording(true)")
		waitEvent(t, ch, EventStopped, 5*time.Second)
		atFMA := stepWait(t, ch, eng.StepInstruction) // nop
		past := stepWait(t, ch, eng.StepInstruction)  // the FMA itself
		require.Greater(t, past.RIP, atFMA.RIP, "RIP after stepping the FMA = 0x%x, want past 0x%x", past.RIP, atFMA.RIP)
		require.Equal(t, RecordReadOnly, past.Record.Mode, "Record = %v %q, want read-only naming vfmadd213ps and that recording stopped before it ran", past.Record.Mode, past.Record.Message)
		require.Contains(t, past.Record.Message, "vfmadd213ps", "Record = %v %q, want read-only naming vfmadd213ps and that recording stopped before it ran", past.Record.Mode, past.Record.Message)
		require.Contains(t, past.Record.Message, "before it ran", "Record = %v %q, want read-only naming vfmadd213ps and that recording stopped before it ran", past.Record.Mode, past.Record.Message)
		require.Greater(t, stepWait(t, ch, eng.StepInstruction).RIP, past.RIP, "session did not resume after the FMA: RIP")
	})

	// Resuming on the refused instruction is guarded for every command, not only
	// for single steps.
	t.Run("resuming_on_an_fma_is_guarded", func(t *testing.T) {
		start := func(t *testing.T) (*GDBEngine, <-chan Event, Snapshot) {
			eng, br := gdbFixture(t, recordExitProgram("nop\nvfmadd213ps ymm0, ymm1, ymm2\nnop"))
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			startRecording(t, eng, ch)
			atFMA := stepWait(t, ch, eng.StepInstruction)
			require.Contains(t, atFMA.CurrentInsn, "vfmadd213ps")
			return eng, ch, atFMA
		}
		t.Run("continue", func(t *testing.T) {
			eng, ch, _ := start(t)
			require.NoError(t, eng.Continue())
			waitEvent(t, ch, EventExited, 10*time.Second)
		})
		for name, resume := range map[string]func(*GDBEngine, Snapshot) error{
			"run_to_cursor": func(eng *GDBEngine, at Snapshot) error {
				return eng.RunToLocation(Breakpoint{File: at.File, Line: at.Line + 1})
			},
			"next": func(eng *GDBEngine, _ Snapshot) error { return eng.NextInstruction() },
		} {
			t.Run(name, func(t *testing.T) {
				eng, ch, atFMA := start(t)
				past := stepWait(t, ch, func() error { return resume(eng, atFMA) })
				assert.Greater(t, past.RIP, atFMA.RIP)
				assert.Equal(t, RecordReadOnly, past.Record.Mode)
				assert.Contains(t, past.Record.Message, "vfmadd213ps")
				assert.Contains(t, past.Record.Message, "before it ran")
			})
		}
	})
}

// recordExitProgram is a GAS program that runs body from _start and exits with
// status 0. Each line of body is one source line, the first being line 5.
func recordExitProgram(body string) string {
	return ".intel_syntax noprefix\n.text\n.global _start\n_start:\n" + body + "\nxor edi, edi\nmov eax, 60\nsyscall\n"
}

// startRecording turns Rec on and waits for the refreshed stop.
func startRecording(t *testing.T, eng *GDBEngine, ch <-chan Event) {
	t.Helper()
	require.Equal(t, RecordFull, stepWait(t, ch, func() error { return eng.SetRecording(true) }).Record.Mode)
}

// xstateUnwritable reports whether err is GDB 12 or 13 refusing to write the
// extended register state, as both do on some processors, those of GitHub's
// runners among them. GDB writes it to set an SSE or AVX register and to call
// a function of the program. The caller then ends the test: a skipped test
// fails its row of the GDB matrix.
func xstateUnwritable(t *testing.T, eng *GDBEngine, err error) bool {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "Couldn't write extended state status") {
		return false
	}
	// Only those two: a version that cannot be read is 0 and excuses nothing.
	s := eng.currentSession()
	if s == nil || !slices.Contains([]int{12, 13}, s.gdbMajor(t.Context())) {
		return false
	}
	t.Logf("not checked, this GDB cannot write the extended state of this processor: %v", err)
	return true
}

// requireFMA skips the test when the host would raise SIGILL on a VEX instruction.
func requireFMA(t *testing.T) {
	t.Helper()
	cpu, _ := os.ReadFile("/proc/cpuinfo")
	if !strings.Contains(string(cpu), " avx2") || !strings.Contains(string(cpu), " fma") {
		t.Skip("host CPU lacks AVX2/FMA; VEX instructions would raise SIGILL")
	}
}

// refusedInsns are instructions no supported GDB records. Only the VEX-encoded
// one leaves the thread marked as running when GDB 16+ refuses it.
var refusedInsns = map[string]string{"lahf": "lahf", "fma": "vfmadd213ps ymm0, ymm1, ymm2"}

func TestGDBRecordGuardWithBreakpointOnRefusedInstruction(t *testing.T) {
	requireFMA(t)
	for name, insn := range refusedInsns {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram("nop\nnop\n"+insn+"\nnop"))
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 7}}))
			startRecording(t, eng, ch)
			at := stepWait(t, ch, eng.Continue)
			require.Equal(t, 7, at.Line)
			require.Equal(t, RecordFull, at.Record.Mode, at.Record.Message)
			require.NoError(t, eng.Continue())
			waitEvent(t, ch, EventExited, 10*time.Second)
		})
	}
}

func TestGDBRecordGuardFollowsEditedRIP(t *testing.T) {
	// lahf is one byte, like the nops around it.
	start := func(t *testing.T) (*GDBEngine, <-chan Event, uint64) {
		eng, br := gdbFixture(t, recordExitProgram("nop\nlahf\nnop\nnop"))
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		startRecording(t, eng, ch)
		return eng, ch, entry.RIP + 1
	}
	setRIP := func(eng *GDBEngine, addr uint64) func() error {
		return func() error { return eng.EvalConsole(fmt.Sprintf("set $rip = 0x%x", addr)) }
	}
	t.Run("onto_it", func(t *testing.T) {
		t.Parallel()
		eng, ch, lahf := start(t)
		require.Equal(t, lahf, stepWait(t, ch, setRIP(eng, lahf)).RIP)
		past := stepWait(t, ch, eng.StepInstruction)
		assert.Equal(t, lahf+1, past.RIP)
		assert.Equal(t, RecordReadOnly, past.Record.Mode)
	})
	t.Run("off_it", func(t *testing.T) {
		t.Parallel()
		eng, ch, lahf := start(t)
		require.Equal(t, lahf, stepWait(t, ch, eng.StepInstruction).RIP)
		require.Equal(t, lahf+1, stepWait(t, ch, setRIP(eng, lahf+1)).RIP)
		past := stepWait(t, ch, eng.StepInstruction)
		assert.Equal(t, lahf+2, past.RIP)
		assert.Equal(t, RecordFull, past.Record.Mode, past.Record.Message)
	})
}

// stopWithOutput runs exec and returns the next stop with the text emitted
// before it.
func stopWithOutput(t *testing.T, ch <-chan Event, exec func() error) (Snapshot, string) {
	t.Helper()
	require.NoError(t, exec(), "exec command")
	var out strings.Builder
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed while waiting for a stop; output:\n%s", &out)
			switch ev.Kind {
			case EventStopped:
				return ev.Snapshot, out.String()
			case EventOutput:
				out.WriteString(ev.Text)
			case EventExited:
				require.FailNow(t, "the program exited while waiting for a stop", "output:\n%s", &out)
			}
		case <-deadline:
			require.FailNow(t, "timed out waiting for a stop", "output:\n%s", &out)
		}
	}
}

func TestGDBRecordStopsMidRun(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("nop\nnop\nlahf\nnop"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	startRecording(t, eng, ch)
	stop, out := stopWithOutput(t, ch, eng.Continue)
	require.Equal(t, RecordReadOnly, stop.Record.Mode)
	assert.Contains(t, stop.Record.Message, "does not support instruction 0x9f")
	assert.Contains(t, out, "[record] "+stop.Record.Message)
	assert.Equal(t, "record-stopped", stop.StopReason)
	assert.Empty(t, stop.Signal)
	assert.Contains(t, stop.CurrentInsn, "lahf")

	for _, on := range []bool{true, false} {
		again := stepWait(t, ch, func() error { return eng.SetRecording(on) })
		assert.Equal(t, "refresh", again.StopReason)
	}
	again := stepWait(t, ch, func() error { return eng.WriteRegister("RAX", 5) })
	assert.NotEqual(t, "entry", again.StopReason)
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventExited, 10*time.Second)
}

func TestGDBRecordInvalidWrite(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("nop\nnop\nmov [16], rax"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	startRecording(t, eng, ch)
	stop := stepWait(t, ch, eng.Continue)
	require.Equal(t, RecordReadOnly, stop.Record.Mode)
	assert.Contains(t, stop.Record.Message, "may use an invalid address")
	fault := stepWait(t, ch, eng.Continue)
	assert.Equal(t, "SIGSEGV", fault.Signal)
	assert.NotNil(t, fault.Crash)
}

// GDB does not run a recorded program's exit system call. The log is still
// good there, so the user can step back from the end of the program.
func TestGDBRecordReachesExit(t *testing.T) {
	const src = ".intel_syntax noprefix\n.text\n.global _start\n_start:\nmov rax, 1\nadd rax, 2\nmov eax, 60\nxor edi, edi\nsyscall\n"
	for _, onSyscall := range []bool{false, true} {
		t.Run(fmt.Sprintf("breakpoint_%v", onSyscall), func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, src)
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			if onSyscall {
				require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 9}}))
			}
			startRecording(t, eng, ch)
			end, out := stopWithOutput(t, ch, eng.Continue)
			require.Equal(t, 9, end.Line)
			require.Equal(t, RecordFull, end.Record.Mode, end.Record.Message)
			if !onSyscall {
				assert.Equal(t, "record-stopped", end.StopReason)
				assert.Contains(t, out, "about to exit")
			}
			for name, resume := range map[string]func() error{"Continue": eng.Continue, "StepInstruction": eng.StepInstruction} {
				require.ErrorIs(t, resume(), ErrRecordedExit, name)
				require.False(t, eng.currentSession().running.Load(), "refused %s left the session running", name)
			}
			require.Equal(t, 8, stepWait(t, ch, eng.ReverseStepInstruction).Line)
			require.Equal(t, 9, stepWait(t, ch, eng.StepInstruction).Line)
			stepWait(t, ch, func() error { return eng.SetRecording(false) })
			require.NoError(t, eng.Continue())
			waitEvent(t, ch, EventExited, 10*time.Second)
		})
	}
}

const restartHint = "stop and restart the debug session"

// GDB prints a refusal and nothing else when it resumed the program by itself,
// so the engine has to notice the stop.
func TestGDBRecordSilentRefusal(t *testing.T) {
	requireFMA(t)
	for name, insn := range refusedInsns {
		// GDB 16+ cannot resume after refusing a VEX instruction this way.
		stuckVEX := func(eng *GDBEngine) bool {
			return name == "fma" && eng.currentSession().gdbMajor(t.Context()) >= 16
		}
		check := func(t *testing.T, eng *GDBEngine, ch <-chan Event, stop Snapshot, out string, stuck bool) {
			t.Helper()
			assert.Equal(t, RecordReadOnly, stop.Record.Mode)
			assert.Contains(t, stop.Record.Message, "does not support")
			if stuck {
				assert.Contains(t, out, restartHint)
				require.ErrorIs(t, eng.Continue(), ErrRecordUnsupported)
				require.ErrorIs(t, eng.ReverseStepInstruction(), ErrRecordUnsupported)
				require.ErrorIs(t, eng.SetRecording(true), ErrRecordUnsupported)
				return
			}
			assert.NotContains(t, out, restartHint)
			assert.Equal(t, "record-stopped", stop.StopReason)
			assert.Contains(t, stop.CurrentInsn, strings.Fields(insn)[0])
			require.NoError(t, eng.Continue())
			waitEvent(t, ch, EventExited, 10*time.Second)
		}
		t.Run("after_breakpoint/"+name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram("nop\nnop\n"+insn+"\nnop"))
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 6}}))
			startRecording(t, eng, ch)
			require.Equal(t, 6, stepWait(t, ch, eng.Continue).Line)
			stop, out := stopWithOutput(t, ch, eng.Continue)
			check(t, eng, ch, stop, out, stuckVEX(eng))
		})
		t.Run("next_over_call/"+name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram("call f\nnop")+"f:\n"+insn+"\nret\n")
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			startRecording(t, eng, ch)
			stop, out := stopWithOutput(t, ch, eng.NextInstruction)
			check(t, eng, ch, stop, out, stuckVEX(eng))
		})
		t.Run("false_condition/"+name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram("nop\nnop\n"+insn+"\nnop"))
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 7, Condition: "$rax==12345"}}))
			startRecording(t, eng, ch)
			stop, out := stopWithOutput(t, ch, eng.Continue)
			check(t, eng, ch, stop, out, true)
		})
	}
}

func TestGDBRecordSilentExit(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("nop"))
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 7}}))
	startRecording(t, eng, ch)
	require.Equal(t, 7, stepWait(t, ch, eng.Continue).Line)
	end, out := stopWithOutput(t, ch, eng.Continue)
	assert.Equal(t, 8, end.Line)
	assert.Equal(t, "record-stopped", end.StopReason)
	assert.Equal(t, RecordFull, end.Record.Mode, end.Record.Message)
	assert.Contains(t, out, "about to exit")
	assert.Equal(t, 7, stepWait(t, ch, eng.ReverseStepInstruction).Line)
}

// The guard cannot foresee this refusal, and GDB cannot resume from a refused
// instruction that has a breakpoint on it, wherever the breakpoint was set.
func TestGDBRecordBreakpointOnInvalidWrite(t *testing.T) {
	for name, set := range map[string]func(*testing.T, *GDBEngine, <-chan Event, string){
		"editor": func(t *testing.T, eng *GDBEngine, _ <-chan Event, file string) {
			require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: file, Line: 7}}))
		},
		"console": func(t *testing.T, eng *GDBEngine, ch <-chan Event, _ string) {
			stepWait(t, ch, func() error { return eng.EvalConsole("break 7") })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eng, br := gdbFixture(t, recordExitProgram("nop\nnop\nmov [16], rax"))
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			set(t, eng, ch, entry.File)
			startRecording(t, eng, ch)
			require.Equal(t, 7, stepWait(t, ch, eng.Continue).Line)
			stop, out := stopWithOutput(t, ch, eng.Continue)
			assert.Equal(t, RecordReadOnly, stop.Record.Mode)
			assert.Contains(t, stop.Record.Message, "may use an invalid address")
			assert.Contains(t, out, restartHint)
			require.ErrorIs(t, eng.Continue(), ErrRecordUnsupported)
		})
	}
}

// GDB 18 records opcode 0x67, which is missing from the engine's list. While GDB
// replays the log it runs nothing, so the guard must not end the recording there.
func TestGDBRecordGuardSparesReplayedInstruction(t *testing.T) {
	requireFMA(t)
	eng, br := gdbFixture(t, recordExitProgram("nop\nvpackuswb ymm0, ymm1, ymm2\nnop"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	startRecording(t, eng, ch)
	end := stepWait(t, ch, eng.Continue)
	if end.Record.Mode != RecordFull {
		require.Equal(t, 6, end.Line, "this GDB does not record the instruction")
		return
	}
	for end.Line > 6 {
		end = stepWait(t, ch, eng.ReverseStepInstruction)
	}
	require.Equal(t, 6, end.Line)
	past := stepWait(t, ch, eng.StepInstruction)
	assert.Equal(t, 7, past.Line)
	assert.Equal(t, RecordFull, past.Record.Mode, past.Record.Message)
}

// The guard does not see commands typed in the console, so GDB refuses the
// resume itself, possibly before the console command has returned.
func TestGDBRecordRefusalFromConsole(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("nop\nlahf\nnop"))
	for range 10 {
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		startRecording(t, eng, ch)
		stepWait(t, ch, eng.StepInstruction)
		stop := stepWait(t, ch, func() error { return eng.EvalConsole("continue") })
		require.Equal(t, RecordReadOnly, stop.Record.Mode)
		require.NoError(t, eng.Continue())
		waitEvent(t, ch, EventExited, 10*time.Second)
	}
}

// A user-defined rc that does not run the program must not leave the session
// running.
func TestGDBUserCommandInPlaceOfReverseContinue(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("nop\nnop\nnop"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	script := filepath.Join(t.TempDir(), "rc.gdb")
	require.NoError(t, os.WriteFile(script, []byte("define rc\necho mine\\n\nend\n"), 0o600))
	stepWait(t, ch, func() error { return eng.EvalConsole("source " + script) })
	startRecording(t, eng, ch)
	at := stepWait(t, ch, eng.StepInstruction)
	require.Equal(t, at.RIP, stepWait(t, ch, func() error { return eng.EvalConsole("rc") }).RIP)
	require.Less(t, at.RIP, stepWait(t, ch, eng.StepInstruction).RIP)
}

// GDB answers a step of no instructions with a stop, and then with "done" as for a
// command that ran nothing. That stop must not be published twice.
func TestGDBStepOfZeroStopsOnce(t *testing.T) {
	eng, br := gdbFixture(t, recordExitProgram("nop\nnop\nnop"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	at := stepWait(t, ch, eng.StepInstruction)
	require.Equal(t, at.RIP, stepWait(t, ch, func() error { return eng.EvalConsole("stepi 0") }).RIP)
	require.Less(t, at.RIP, stepWait(t, ch, eng.StepInstruction).RIP)
}

// GDB can record every instruction of the io64 macros, so a program that uses
// them runs backward to its start.
func TestGDBRecordThroughIO64Macro(t *testing.T) {
	const body = "mov rbx, 42\nGET_DEC rcx\nPRINT_DEC rbx\nPRINT_HEX rbx\nPRINT_STRING msg\nNEWLINE\nmov edi, 0\nmov eax, 60\nsyscall\n"
	for _, tc := range []struct {
		backend toolchain.Backend
		head    string
	}{
		{toolchain.GASBackend{}, ".intel_syntax noprefix\n.include \"io64.s\"\n.data\nmsg: .asciz \"ok\"\n.text\n.global _start\n_start:\n"},
		{toolchain.NASMBackend{}, "%include \"io64.inc\"\nsection .data\nmsg: db \"ok\", 0\nsection .text\nglobal _start\n_start:\n"},
	} {
		t.Run(fmt.Sprintf("%T", tc.backend), func(t *testing.T) {
			t.Parallel()
			eng := NewGDBEngine()
			if !tc.backend.Available() || !eng.Available() {
				t.Skip("assembler or gdb not available on PATH")
			}
			br, err := tc.backend.Build(t.Context(), toolchain.BuildRequest{Source: tc.head + body})
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			require.NoError(t, err, "build")
			t.Cleanup(eng.Stop)
			ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, StdinPath: os.DevNull})
			startRecording(t, eng, ch)

			exit := stepWait(t, ch, eng.Continue)
			require.Equal(t, RecordFull, exit.Record.Mode, exit.Record.Message)
			require.Equal(t, uint64(60), regOf(t, exit, "RAX"), "stopped at %s", exit.CurrentInsn)
			start := stepWait(t, ch, eng.ReverseContinue)
			assert.Equal(t, entry.RIP, start.RIP)
			assert.True(t, start.Record.AtHistoryStart)
		})
	}
}

// PreviousInsn feeds "Why Flag Changed", so it may only name an instruction
// when the stop was exactly one forward instruction away from the last one.
func TestGDBEngineExecKindAttribution(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov rax, 1
    add rax, 2
    sub rax, 3
    nop
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
	require.NoError(t, eng.SetRecording(true), "SetRecording(true)")
	waitEvent(t, ch, EventStopped, 5*time.Second)

	fwd := stepWait(t, ch, eng.StepInstruction)
	require.Contains(t, fwd.PreviousInsn, "mov", "forward step Previous/Current")
	require.Contains(t, fwd.CurrentInsn, "add", "forward step Previous/Current")
	stepWait(t, ch, eng.StepInstruction)

	back := stepWait(t, ch, eng.ReverseStepInstruction)
	require.Empty(t, back.PreviousInsn, "reverse step PreviousInsn = %q, want empty (the delta runs backward)", back.PreviousInsn)
	atStart := stepWait(t, ch, eng.ReverseContinue)
	require.Empty(t, atStart.PreviousInsn, "reverse continue = previous %q record %+v, want empty previous at history start", atStart.PreviousInsn, atStart.Record)
	require.True(t, atStart.Record.AtHistoryStart, "reverse continue = previous %q record %+v, want empty previous at history start", atStart.PreviousInsn, atStart.Record)

	// A console-driven forward step runs like Step: it lifts the history-start
	// guard and owns its flag delta.
	console := stepWait(t, ch, func() error { return eng.EvalConsole("stepi") })
	require.Contains(t, console.PreviousInsn, "mov", "console stepi = previous %q record %+v", console.PreviousInsn, console.Record)
	require.False(t, console.Record.AtHistoryStart, "console stepi = previous %q record %+v, want a lifted history-start guard", console.PreviousInsn, console.Record)
	stepWait(t, ch, eng.ReverseStepInstruction) // fails with ErrNoHistory while the guard is stale

	// A manual flag edit after a single step must not blame the unexecuted
	// instruction currently at RIP for the flag change.
	stepWait(t, ch, eng.StepInstruction)
	require.NoError(t, eng.ToggleFlag("ZF"), "ToggleFlag(ZF)")
	edited := waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
	require.Empty(t, edited.PreviousInsn, "ToggleFlag after StepInstruction = PreviousInsn")
	require.Empty(t, edited.FlagReasons, "ToggleFlag after StepInstruction = PreviousInsn")
}

const abiCheckerSource = `.intel_syntax noprefix
.text
.globl _start
_start:
    mov rbx, 1
    call clobber
    call clean
    sub rsp, 8
    call clean
    add rsp, 8
    mov eax, 60
    xor edi, edi
    syscall
clobber:
    mov rbx, 0x99
    ret
clean:
    push rbx
    mov rbx, 5
    pop rbx
    ret
`

func TestGDBEngineABIChecker(t *testing.T) {
	t.Run("step_and_next", func(t *testing.T) {
		eng, br := gdbFixture(t, abiCheckerSource)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		step := func() Snapshot { return stepWait(t, ch, eng.StepInstruction) }
		next := func() Snapshot { return stepWait(t, ch, eng.NextInstruction) }

		step() // mov rbx, 1
		// Step into clobber; the stop after its ret reports the clobber.
		for _, what := range []string{"call", "mov rbx, 0x99"} {
			snap := step()
			require.Empty(t, snap.ABI.Violations, "stop after %s: ABI = %+v, want checked and clean", what, snap.ABI)
			require.True(t, snap.ABI.Checked, "stop after %s: ABI = %+v, want checked and clean", what, snap.ABI)
		}
		snap := step() // ret
		require.Len(t, snap.ABI.Violations, 1, "after clobber returns: ABI = %+v, want one violation", snap.ABI)
		v := snap.ABI.Violations[0]
		require.Equal(t, ABIClobber, v.Kind)
		require.Equal(t, "rbx", v.Register)
		require.Equal(t, uint64(1), v.Before)
		require.Equal(t, uint64(0x99), v.After)

		// A balanced callee under next.
		snap = next() // call clean
		require.True(t, snap.ABI.Checked, "next over clean call: ABI = %+v, want checked and clean", snap.ABI)
		require.Empty(t, snap.ABI.Violations, "next over clean call: ABI = %+v, want checked and clean", snap.ABI)
		// GDB's nexti on a frameless `sub rsp` runs to exit (it mistakes the new
		// rsp for a call), so use stepi here.
		step()        // sub rsp, 8
		snap = next() // misaligned call clean
		require.Len(t, snap.ABI.Violations, 1, "next over misaligned call")
		require.Equal(t, ABIMisalignedCall, snap.ABI.Violations[0].Kind, "next over misaligned call")
		require.Equal(t, uint64(8), snap.ABI.Violations[0].RSP%16, "next over misaligned call")
	})

	t.Run("continue_pauses_checks", func(t *testing.T) {
		eng, br := gdbFixture(t, abiCheckerSource)
		ch, _ := startSession(t, eng, LaunchSpec{
			BinaryPath:  br.BinaryPath,
			Syntax:      "intel",
			Breakpoints: []Breakpoint{{File: br.SourcePath, Line: 19}}, // inside clean
		})
		snap := stepWait(t, ch, eng.Continue)
		require.False(t, snap.ABI.Checked, "ABI after Continue = %+v, want unchecked with a Continue reason", snap.ABI)
		require.Contains(t, snap.ABI.Reason, "Continue", "ABI after Continue = %+v, want unchecked with a Continue reason", snap.ABI)
	})

	t.Run("a_step_after_continue_is_checked", func(t *testing.T) {
		eng, br := gdbFixture(t, recordExitProgram("mov ebx, 1\ncall f\njmp 1f\nf: push rbx\ncall g\npop rbx\nret\ng: mov ebx, 2\nret\n1: nop"))
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: entry.File, Line: 9}}))
		require.False(t, stepWait(t, ch, eng.Continue).ABI.Checked)
		snap := stepWait(t, ch, eng.NextInstruction)
		require.True(t, snap.ABI.Checked)
		require.Len(t, snap.ABI.Violations, 1)
		assert.Equal(t, "rbx", snap.ABI.Violations[0].Register)
		// f was called during the Continue: its return is not checked.
		for range 2 {
			snap = stepWait(t, ch, eng.StepInstruction)
		}
		assert.Equal(t, 7, snap.Line)
		assert.Empty(t, snap.ABI.Violations)
	})
}

// bpPipelineSource has one loop whose lines the breakpoint tests address:
// line 8 add, line 9 dec, line 10 jnz.
const bpPipelineSource = `.intel_syntax noprefix
.text
.globl _start
_start:
    mov rcx, 3
    xor eax, eax
loop:
    add rax, rcx
    dec rcx
    jnz loop
    mov eax, 60
    xor edi, edi
    syscall
`

func regOf(t *testing.T, snap Snapshot, name string) uint64 {
	t.Helper()
	r, ok := regValue(snap, name)
	require.True(t, ok, "%s missing from snapshot", name)
	return r.Value
}

// drainUntilExit collects output text and counts stops until EventExited.
func drainUntilExit(t *testing.T, ch <-chan Event) (output string, stops int) {
	t.Helper()
	var b strings.Builder
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed before EventExited")
			switch ev.Kind {
			case EventOutput:
				b.WriteString(ev.Text)
			case EventStopped:
				stops++
			case EventExited:
				return b.String(), stops
			}
		case <-deadline:
			require.FailNow(t, fmt.Sprintf("timed out waiting for EventExited; output so far: %q", b.String()))
		}
	}
}

func TestGDBEngineBreakpointPipeline(t *testing.T) {
	launch := func(t *testing.T, bps ...Breakpoint) (*GDBEngine, <-chan Event, Snapshot, *toolchain.BuildResult) {
		eng, br := gdbFixture(t, bpPipelineSource)
		for i := range bps {
			bps[i].File = br.SourcePath
		}
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel", Breakpoints: bps})
		return eng, ch, entry, br
	}

	t.Run("condition", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 8, Condition: "$rcx == 2"})
		snap := stepWait(t, ch, eng.Continue)
		require.Equal(t, 8, snap.Line, "stop line")
		require.Equal(t, uint64(2), regOf(t, snap, "RCX"), "stop line")
	})

	t.Run("ignore count", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 9, IgnoreCount: 1})
		snap := stepWait(t, ch, eng.Continue)
		require.Equal(t, 9, snap.Line, "stop line")
		require.Equal(t, uint64(5), raxOf(t, snap), "stop line")
	})

	t.Run("disabled", func(t *testing.T) {
		eng, ch, entry, _ := launch(t, Breakpoint{Line: 8, Disabled: true})
		require.Empty(t, entry.BreakpointAddrs, "entry BreakpointAddrs = %v, want none for a disabled breakpoint", entry.BreakpointAddrs)
		require.NoError(t, eng.Continue(), "Continue")
		_, stops := drainUntilExit(t, ch)
		require.Equal(t, 0, stops, "stopped %d times, want a straight run to exit", stops)
	})

	t.Run("logpoint", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 10, LogMessage: "rax={$rax} rcx={$rcx:d}"})
		require.NoError(t, eng.Continue(), "Continue")
		out, stops := drainUntilExit(t, ch)
		for _, want := range []string{"rax=0x3 rcx=2", "rax=0x5 rcx=1", "rax=0x6 rcx=0"} {
			assert.Contains(t, out, want, "output %q lacks %q", out, want)
		}
		assert.Equal(t, 0, stops, "logpoint stopped the program %d times", stops)
	})

	t.Run("leading dash logpoint", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 10, LogMessage: "-rax={$rax}"})
		require.NoError(t, eng.Continue(), "Continue")
		out, stops := drainUntilExit(t, ch)
		assert.Contains(t, out, "-rax=0x3", "output %q lacks %q", out, "-rax=0x3")
		assert.Equal(t, 0, stops, "logpoint stopped the program %d times", stops)
	})

	t.Run("live condition change", func(t *testing.T) {
		eng, ch, _, br := launch(t, Breakpoint{Line: 8, Condition: "$rcx == 2"})
		require.Equal(t, uint64(2), regOf(t, stepWait(t, ch, eng.Continue), "RCX"), "first stop rcx")
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{{File: br.SourcePath, Line: 8, Condition: "$rcx == 1"}}), "SetBreakpoints")
		require.Equal(t, uint64(1), regOf(t, stepWait(t, ch, eng.Continue), "RCX"), "second stop rcx")
	})

	t.Run("bad condition reported and others applied", func(t *testing.T) {
		eng, ch, _, br := launch(t)
		err := eng.SetBreakpoints([]Breakpoint{
			{File: br.SourcePath, Line: 8, Condition: "$rcx =="},
			{File: br.SourcePath, Line: 9},
		})
		require.ErrorContains(t, err, br.SourcePath+":8", "SetBreakpoints")
		snap := stepWait(t, ch, eng.Continue)
		require.Equal(t, 9, snap.Line, "stopped at line %d, want the valid breakpoint on line 9", snap.Line)
	})
}

func TestGDBEngineLogpointFailurePauses(t *testing.T) {
	eng, br := gdbFixture(t, bpPipelineSource)
	ch, _ := startSession(t, eng, LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Syntax:      "intel",
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: 9, LogMessage: "{nosuch}"}},
	})
	require.NoError(t, eng.Continue(), "Continue")
	sawFailure := false
	deadline := time.After(5 * time.Second)
	var stop Snapshot
wait:
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed")
			if ev.Kind == EventOutput && strings.Contains(ev.Text, "logpoint failed") {
				sawFailure = true
			}
			if ev.Kind == EventStopped {
				stop = ev.Snapshot
				break wait
			}
		case <-deadline:
			require.FailNow(t, fmt.Sprintf("no stop within 5s (saw failure line: %v)", sawFailure))
		}
	}
	require.Equal(t, "logpoint-error", stop.StopReason)
	require.Equal(t, 9, stop.Line)
	assert.True(t, sawFailure, "no \"logpoint failed\" output before the stop")
	require.NoError(t, eng.SetBreakpoints(nil), "SetBreakpoints(nil)")
	require.NoError(t, eng.Continue(), "Continue after the failed logpoint")
	drainUntilExit(t, ch)
}

func TestGDBEngineCondBreakpointErrorWithLogpointEnabled(t *testing.T) {
	eng, br := gdbFixture(t, bpPipelineSource)
	ch, _ := startSession(t, eng, LaunchSpec{
		BinaryPath: br.BinaryPath,
		Syntax:     "intel",
		Breakpoints: []Breakpoint{
			{File: br.SourcePath, Line: 8, Condition: "*(int*)0 == 1"},
			{File: br.SourcePath, Line: 10, LogMessage: "rcx={$rcx:d}"},
		},
	})
	require.NoError(t, eng.Continue(), "Continue")
	sawLogpointFailure := false
	deadline := time.After(5 * time.Second)
	var stop Snapshot
wait:
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed")
			if ev.Kind == EventOutput && strings.Contains(ev.Text, "logpoint failed") {
				sawLogpointFailure = true
			}
			if ev.Kind == EventStopped {
				stop = ev.Snapshot
				break wait
			}
		case <-deadline:
			require.FailNow(t, "no stop within 5s")
		}
	}
	require.Equal(t, 8, stop.Line)
	require.Equal(t, "breakpoint-hit", stop.StopReason)
	require.False(t, sawLogpointFailure, "conditional breakpoint error was misclassified as logpoint failure")
}

// A replay server that exits before listening (an unusable trace, rr's Zen
// check) must fail Start at once with everything it said.
func TestGDBReplayServerExitReportsStderr(t *testing.T) {
	eng, br := gdbFixture(t, "")
	trace := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(trace, "version"), nil, 0o600))
	for name, lines := range map[string][]string{
		"one line":      {"rr: fatal: unreadable trace"},
		"several lines": {"On Zen CPUs, rr will not work reliably", "[FATAL] check_for_zen_speclockmap", "rr recording terminated abnormally", "the trace is incomplete"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\n"
			for _, l := range lines {
				script += "echo '" + l + "' >&2\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(bin, "rr"), []byte(script+"exit 1\n"), 0o700))
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			began := time.Now()
			_, err := eng.Start(ctx, LaunchSpec{BinaryPath: br.BinaryPath, ReplayTrace: trace})
			assert.LessOrEqual(t, time.Since(began), 10*time.Second, "Start took")
			require.Error(t, err, "Start succeeded")
			for _, l := range lines {
				assert.Contains(t, err.Error(), l, "error %q lacks", err)
			}
		})
	}
}

func TestGDBEngineFPControlRegisters(t *testing.T) {
	const src = `.intel_syntax noprefix
.data
upcsr: .long 0x5f80
.text
.global _start
_start:
    fldz
    ldmxcsr [rip+upcsr]
    xor edi, edi
    mov eax, 60
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	fp := entry.FPControl
	require.Len(t, fp, 3, "entry FPControl")
	for i, want := range []uint64{0x1f80, 0x37f, 0} {
		assert.Equal(t, want, fp[i].Value, "entry %s = 0x%x changed=%v, want 0x%x unchanged", fp[i].Name, fp[i].Value, fp[i].Changed, want)
		assert.False(t, fp[i].Changed, "entry %s = 0x%x changed=%v, want 0x%x unchanged", fp[i].Name, fp[i].Value, fp[i].Changed, want)
	}
	for _, r := range entry.Registers {
		assert.NotEqual(t, "MXCSR", r.Name)
		assert.NotEqual(t, "FCTRL", r.Name)
		assert.NotEqual(t, "FSTAT", r.Name)
	}

	step := func() []ControlRegister {
		require.NoError(t, eng.StepInstruction(), "StepInstruction")
		return waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.FPControl
	}
	field := func(r ControlRegister, name string) ControlField {
		i := slices.IndexFunc(r.Fields, func(f ControlField) bool { return f.Name == name })
		return r.Fields[i]
	}

	fp = step() // fldz
	top := field(fp[2], "TOP")
	assert.True(t, fp[2].Changed, "after fldz FSW = %+v", fp[2])
	assert.True(t, top.Changed, "after fldz FSW = %+v", fp[2])
	assert.Equal(t, "7", top.Text, "after fldz FSW = %+v", fp[2])
	assert.False(t, fp[0].Changed, "after fldz MXCSR changed")
	assert.False(t, fp[1].Changed, "after fldz FCW changed")

	fp = step() // ldmxcsr
	rc := field(fp[0], "RC")
	assert.True(t, fp[0].Changed, "after ldmxcsr MXCSR = %+v", fp[0])
	assert.True(t, rc.Changed, "after ldmxcsr MXCSR = %+v", fp[0])
	assert.Equal(t, "up", rc.Text, "after ldmxcsr MXCSR = %+v", fp[0])
}

func TestGDBEngineStopNamesItsBreakpoint(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $0, %rax\n1:  inc %rax\n    nop\n    cmp $3, %rax\n    jl 1b\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	bp := Breakpoint{File: br.SourcePath, Line: 5, Condition: "$rax == 2"}
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: []Breakpoint{bp}})
	assert.Nil(t, entry.Breakpoint, "entry stop names")
	hit := stepWait(t, ch, eng.Continue)
	require.NotNil(t, hit.Breakpoint, "breakpoint at the stop")
	require.Equal(t, bp, *hit.Breakpoint, "breakpoint at the stop")
	require.Equal(t, uint64(2), raxOf(t, hit), "RAX at the hit")
	assert.Nil(t, stepWait(t, ch, eng.StepInstruction).Breakpoint, "step names")
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventExited, 5*time.Second)
}

// A comment above directives is bound to the next instruction.
func TestGDBEngineStopListsBreakpointsHere(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    nop\n# comment\n    .align 16\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	above := Breakpoint{File: br.SourcePath, Line: 4, Condition: "$rax == 99"}
	log := Breakpoint{File: br.SourcePath, Line: 4, LogMessage: "seen"}
	mov := Breakpoint{File: br.SourcePath, Line: 6}
	off := Breakpoint{File: br.SourcePath, Line: 6, Disabled: true}
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: []Breakpoint{above, log, mov, off}})
	assert.Empty(t, entry.BreakpointsHere, "at the entry")
	assert.ElementsMatch(t, []Breakpoint{above, log, mov}, stepWait(t, ch, eng.Continue).BreakpointsHere)
	assert.Empty(t, stepWait(t, ch, eng.StepInstruction).BreakpointsHere, "after the step")
}

// At the entry stop GDB hits nothing, so what is bound there is asked for after
// a later SetBreakpoints, and a refusal names its breakpoint.
func TestGDBEngineBreakpointsAt(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	_, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	bp := Breakpoint{File: br.SourcePath, Line: 3}
	bad := Breakpoint{File: br.SourcePath, Line: 3, Condition: "nosuch"}
	err := eng.SetBreakpoints([]Breakpoint{bp, bad})
	refused, ok := errors.AsType[*BreakpointError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, bad, refused.Breakpoint)
	assert.True(t, strings.HasPrefix(err.Error(), br.SourcePath+":3: "), "%v", err)
	assert.Equal(t, []Breakpoint{bp}, eng.BreakpointsAt(entry.RIP))
}

// The breakpoint an ASSERT annotation becomes stops only when the expression
// is false, and an expression GDB cannot resolve is refused on every sync.
func TestGDBEngineAssertAnnotationShape(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $1, %rax\n    nop\n    mov $5, %rax\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	bad := Breakpoint{File: br.SourcePath, Line: 4, Condition: "!(that rax is positive)"}
	for range 2 {
		err := eng.SetBreakpoints([]Breakpoint{bad})
		want := br.SourcePath + ":4: "
		require.Error(t, err, "SetBreakpoints = %v, want prefix %q", err, want)
		require.True(t, strings.HasPrefix(err.Error(), want), "SetBreakpoints = %v, want prefix %q", err, want)
	}
	holds := Breakpoint{File: br.SourcePath, Line: 4, Condition: "!($rax == 1)"}
	fails := Breakpoint{File: br.SourcePath, Line: 6, Condition: "!($rax == 1)"}
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{holds, fails}))
	hit := stepWait(t, ch, eng.Continue)
	require.Equal(t, 6, hit.Line, "stopped at line")
	require.NotNil(t, hit.Breakpoint, "stopped at line")
	require.Equal(t, fails, *hit.Breakpoint, "stopped at line")
}

// Two comment-only annotations bind to one address: the LOG must print without
// resuming past the failed ASSERT.
func TestGDBEngineAssertSharesAddressWithLog(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $5, %rax\n# log\n# assert\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	log := Breakpoint{File: br.SourcePath, Line: 4, LogMessage: "seen {$rax}"}
	fails := Breakpoint{File: br.SourcePath, Line: 5, Condition: "!($rax == 1)"}
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	require.NoError(t, eng.SetBreakpoints([]Breakpoint{log, fails}))
	hit := stepWait(t, ch, eng.Continue)
	require.Equal(t, 6, hit.Line, "stopped at line")
	require.NotNil(t, hit.Breakpoint, "stopped at line")
	require.Equal(t, fails, *hit.Breakpoint, "stopped at line")
}

// A failed ASSERT stays reported when the instruction before it triggers a
// watchpoint, whichever of the two was set first.
func TestGDBEngineAssertSharesStopWithWatchpoint(t *testing.T) {
	for _, watchFirst := range []bool{true, false} {
		eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $1, %rax\n    mov %rax, c(%rip)\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n.bss\nc: .quad 0\n")
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
		fails := Breakpoint{File: br.SourcePath, Line: 5, Condition: "!($rax == 2)"}
		watch := func() {
			_, err := eng.AddWatchpoint(WatchpointSpec{Expr: "c", Width: 8, Kind: WatchWrite})
			require.NoError(t, err)
		}
		if watchFirst {
			watch()
		}
		require.NoError(t, eng.SetBreakpoints([]Breakpoint{fails}))
		if !watchFirst {
			watch()
		}
		hit := stepWait(t, ch, eng.Continue)
		assert.Equal(t, 5, hit.Line, "watch first %v: line, reason %s", watchFirst, hit.StopReason)
		if assert.NotNil(t, hit.Breakpoint, "watch first %v: reason %s", watchFirst, hit.StopReason) {
			assert.Equal(t, fails, *hit.Breakpoint, "watch first %v: reason %s", watchFirst, hit.StopReason)
		}
	}
}

func TestGDBEvalAddressComparison(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.global _start
_start:
    mov rax, 42
    nop
    mov rax, 60
    xor rdi, rdi
    syscall
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})

	// At _start, stack pointer is 16-byte aligned.
	got, err := eng.EvalAddress("(long)$rsp % 16")
	require.NoError(t, err, "EvalAddress((long)$rsp % 16)")
	require.Zero(t, got, "EvalAddress((long)$rsp % 16)")
	stepWait(t, ch, eng.StepInstruction)
	got, err = eng.EvalAddress("$rax == 42")
	require.NoError(t, err, "EvalAddress($rax == 42)")
	require.Equal(t, uint64(1), got, "EvalAddress($rax == 42)")
	got, err = eng.EvalAddress("$rax == 7")
	require.NoError(t, err, "EvalAddress($rax == 7)")
	require.Zero(t, got, "EvalAddress($rax == 7)")
}

// ldFixture assembles src with as and links it with ld and ldArgs, for the
// stripped and PIE shapes the toolchain backends never produce. It returns the
// binary and its ELF entry address.
func ldFixture(t *testing.T, src string, ldArgs ...string) (string, uint64) {
	t.Helper()
	for _, tool := range []string{"as", "ld"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available on PATH", tool)
		}
	}
	dir := t.TempDir()
	srcPath, obj, bin := filepath.Join(dir, "a.s"), filepath.Join(dir, "a.o"), filepath.Join(dir, "a.out")
	require.NoError(t, os.WriteFile(srcPath, []byte(src), 0o600))
	for _, args := range [][]string{
		{"as", "--64", "-o", obj, srcPath},
		append([]string{"ld", "-o", bin, obj}, ldArgs...),
	} {
		out, err := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput()
		require.NoError(t, err, "%v: %v\n%s", args, err, out)
	}
	ef, err := elf.Open(bin)
	require.NoError(t, err, "elf.Open")
	defer func() { _ = ef.Close() }()
	return bin, ef.Entry
}

func gdbEngine(t *testing.T) *GDBEngine {
	t.Helper()
	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}
	t.Cleanup(eng.Stop)
	return eng
}

// The padding keeps target outside the instruction window disassembled at the
// entry stop, whose addresses the engine already trusts.
const strippedTargetSrc = `.intel_syntax noprefix
.global _start
_start:
    .skip 512, 0x90
    mov ebx, 7
    mov eax, 60
    xor edi, edi
    syscall
`

func TestGDBStrippedAddressBreakpoint(t *testing.T) {
	bin, entry := ldFixture(t, strippedTargetSrc, "-s")
	target := entry + 512

	t.Run("InsnStart", func(t *testing.T) {
		eng := gdbEngine(t)
		ch, snap := startSession(t, eng, LaunchSpec{
			BinaryPath: bin,
			InsnStart:  func(a uint64) bool { return a == target },
		})
		require.True(t, snap.LoadBiasKnown, "load bias = 0x%x known %v, want 0, true", snap.LoadBias, snap.LoadBiasKnown)
		require.Zero(t, snap.LoadBias, "load bias = 0x%x known %v, want 0, true", snap.LoadBias, snap.LoadBiasKnown)
		err := eng.SetAddressBreakpoints([]uint64{target + 3})
		require.ErrorIs(t, err, ErrMidInstruction, "mid-instruction breakpoint = %v, want ErrMidInstruction", err)
		require.NoError(t, eng.SetAddressBreakpoints([]uint64{target}), "SetAddressBreakpoints(0x%x)", target)
		require.NoError(t, eng.Continue(), "Continue")
		got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP
		require.Equal(t, target, got, "stopped at 0x%x, want the breakpoint at 0x%x", got, target)
	})

	t.Run("nil InsnStart", func(t *testing.T) {
		eng := gdbEngine(t)
		startSession(t, eng, LaunchSpec{BinaryPath: bin})
		err := eng.SetAddressBreakpoints([]uint64{target})
		require.ErrorIs(t, err, ErrMidInstruction, "breakpoint without InsnStart = %v, want ErrMidInstruction", err)
	})
}

func TestGDBStrippedRunToEntry(t *testing.T) {
	bin, entry := ldFixture(t, `.intel_syntax noprefix
.global _start
_start:
    inc r12d
    cmp r12d, 3
    jl _start
    mov eax, 60
    xor edi, edi
    syscall
`, "-s")
	for name, insnStart := range map[string]func(uint64) bool{
		"nil":   nil,
		"false": func(uint64) bool { return false },
	} {
		t.Run(name, func(t *testing.T) {
			eng := gdbEngine(t)
			ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: bin, InsnStart: insnStart})
			require.NoError(t, eng.StepInstruction(), "StepInstruction")
			waitEvent(t, ch, EventStopped, 5*time.Second)
			// The entry stop's disassembly would vouch for the address by itself.
			s := eng.currentSession()
			s.gatherMu.Lock()
			clear(s.knownInsns)
			s.gatherMu.Unlock()
			require.NoError(t, eng.RunToAddress(entry), "RunToAddress(entry 0x%x)", entry)
			got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP
			require.Equal(t, entry, got, "stopped at 0x%x, want entry 0x%x", got, entry)
		})
	}
}

func TestGDBStrippedPIELoadBias(t *testing.T) {
	const src = `.intel_syntax noprefix
.global _start
_start:
    mov eax, 60
    xor edi, edi
    syscall
`
	t.Run("static", func(t *testing.T) {
		bin, entry := ldFixture(t, src, "-pie", "--no-dynamic-linker", "-s")
		_, snap := startSession(t, gdbEngine(t), LaunchSpec{BinaryPath: bin})
		require.True(t, snap.LoadBiasKnown, "RIP 0x%x - bias 0x%x (known %v), want entry 0x%x", snap.RIP, snap.LoadBias, snap.LoadBiasKnown, entry)
		require.NotZero(t, snap.LoadBias, "RIP 0x%x - bias 0x%x (known %v), want entry 0x%x", snap.RIP, snap.LoadBias, snap.LoadBiasKnown, entry)
		require.Equal(t, entry, snap.RIP-snap.LoadBias, "RIP 0x%x - bias 0x%x (known %v), want entry 0x%x", snap.RIP, snap.LoadBias, snap.LoadBiasKnown, entry)
	})

	// starti stops in the loader here, so only the auxiliary vector can tell
	// where the program landed.
	t.Run("dynamic", func(t *testing.T) {
		bin, entry := ldFixture(t, src, "-pie", "--dynamic-linker", systemLoader(t), "-s")
		eng := gdbEngine(t)
		ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: bin})
		require.True(t, snap.LoadBiasKnown, "load bias = 0x%x known %v, want a relocation", snap.LoadBias, snap.LoadBiasKnown)
		require.NotZero(t, snap.LoadBias, "load bias = 0x%x known %v, want a relocation", snap.LoadBias, snap.LoadBiasKnown)
		want := entry + snap.LoadBias
		require.NoError(t, eng.RunToAddress(want), "RunToAddress(0x%x)", want)
		got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP
		require.Equal(t, want, got, "stopped at 0x%x, want the relocated entry 0x%x", got, want)
	})
}

func TestLoadELFSymbolsSkipsCompressedTables(t *testing.T) {
	bin, entry := ldFixture(t, ".global _start\n_start:\n    ret\n")
	es := loadELFSymbols(bin)
	require.NotNil(t, es, "plain binary")
	require.NotEmpty(t, es.syms, "plain binary")
	for _, name := range []string{".symtab", ".strtab"} {
		es := loadELFSymbols(compressSection(t, bin, name))
		if assert.NotNil(t, es, "compressed %s", name) {
			assert.Empty(t, es.syms, "compressed %s", name)
			assert.NotEmpty(t, es.segs, "compressed %s", name)
			assert.Equal(t, entry, es.entry, "compressed %s", name)
		}
	}
}

// compressSection returns a copy of bin whose section name is a valid
// SHF_COMPRESSED one, which debug/elf would expand transparently.
func compressSection(t *testing.T, bin, name string) string {
	t.Helper()
	raw, err := os.ReadFile(bin)
	require.NoError(t, err)
	ef, err := elf.NewFile(bytes.NewReader(raw))
	require.NoError(t, err)
	idx := slices.IndexFunc(ef.Sections, func(s *elf.Section) bool { return s.Name == name })
	require.GreaterOrEqual(t, idx, 0, "no section %s", name)
	data, err := ef.Sections[idx].Data()
	require.NoError(t, err)
	le := binary.LittleEndian
	var packed bytes.Buffer
	require.NoError(t, binary.Write(&packed, le, elf.Chdr64{Type: uint32(elf.COMPRESS_ZLIB), Size: uint64(len(data)), Addralign: 1}))
	zw := zlib.NewWriter(&packed)
	_, err = zw.Write(data)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	// Elf64_Ehdr.e_shoff and e_shentsize, then Elf64_Shdr flags, offset and size.
	hdr := raw[le.Uint64(raw[0x28:])+uint64(idx)*uint64(le.Uint16(raw[0x3a:])):]
	le.PutUint64(hdr[0x08:], le.Uint64(hdr[0x08:])|uint64(elf.SHF_COMPRESSED))
	le.PutUint64(hdr[0x18:], uint64(len(raw)))
	le.PutUint64(hdr[0x20:], uint64(packed.Len()))
	out := filepath.Join(t.TempDir(), "compressed")
	require.NoError(t, os.WriteFile(out, append(raw, packed.Bytes()...), 0o700))
	return out
}

// systemLoader returns the dynamic linker /bin/sh asks for, which differs
// between glibc and musl systems.
func systemLoader(t *testing.T) string {
	t.Helper()
	ef, err := elf.Open("/bin/sh")
	require.NoError(t, err, "elf.Open")
	defer func() { _ = ef.Close() }()
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			path, err := io.ReadAll(p.Open())
			require.NoError(t, err, "read PT_INTERP")
			return strings.TrimRight(string(path), "\x00")
		}
	}
	t.Skip("/bin/sh is statically linked")
	return ""
}

// exitSevenSrc exits 7; exitDecoy patches a copy to exit 9.
const exitSevenSrc = `.intel_syntax noprefix
.globl _start
.text
_start:
    mov eax, 60
    mov edi, 7
    syscall
`

// programImage builds src and returns the executable's bytes and entry point.
func programImage(t *testing.T, src string) (*GDBEngine, []byte, uint64) {
	t.Helper()
	eng, br := gdbFixture(t, src)
	image, err := os.ReadFile(br.BinaryPath)
	require.NoError(t, err)
	ef, err := elf.Open(br.BinaryPath)
	require.NoError(t, err)
	defer func() { _ = ef.Close() }()
	return eng, image, ef.Entry
}

func writeProgram(t *testing.T, path string, image []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, image, 0o700))
}

func exitCode(t *testing.T, eng *GDBEngine, ch <-chan Event) int {
	t.Helper()
	require.NoError(t, eng.Continue(), "Continue")
	return waitEvent(t, ch, EventExited, 5*time.Second).ExitCode
}

// Whatever the program is called, that file runs: nothing in its name is read by
// the shell GDB starts it through.
func TestGDBStartRunsHostileNames(t *testing.T) {
	eng, image, entry := programImage(t, exitSevenSrc)
	decoy := bytes.Replace(image, []byte{0xbf, 7, 0, 0, 0}, []byte{0xbf, 9, 0, 0, 0}, 1)

	run := func(t *testing.T, dir, path string) {
		t.Helper()
		ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: path, WorkDir: dir})
		require.Equal(t, entry, snap.RIP, "stopped at 0x%x, want the program's entry 0x%x", snap.RIP, entry)
		require.Equal(t, 7, exitCode(t, eng, ch), "exit code")
		eng.Stop()
		_, err := os.Stat(filepath.Join(dir, "marker"))
		require.Error(t, err, "the name ran a command")
	}

	for _, name := range []string{
		"a`b", "a|b", `a\b`, "a*b", "a?b", "a[b", "a]b", "a{b", "a}b", "~ab", "a~b", "#ab", "a#b",
		"a'b", "a!b", `a"b`, "a(b", "a)b", "a$HOME", "a&b", "a;b", "a<b", "a>b", "a b",
		"a\tb", "a\nb", "a`touch marker`", "a$(touch marker)", `a '"$(>marker);&(!>n`,
		"Lab #3/prog", "data[old]/a.out",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			writeProgram(t, path, image)
			run(t, dir, path)
		})
	}

	// A shell would read e[1] as a pattern and run e1.
	t.Run("decoy", func(t *testing.T) {
		dir := t.TempDir()
		writeProgram(t, filepath.Join(dir, "e[1]"), image)
		writeProgram(t, filepath.Join(dir, "e1"), decoy)
		run(t, dir, filepath.Join(dir, "e[1]"))
	})

	// GDB resolves a symlinked directory: safe/p is d[1]/p, not d1/p.
	t.Run("symlinked directory", func(t *testing.T) {
		dir := t.TempDir()
		writeProgram(t, filepath.Join(dir, "d[1]", "p"), image)
		writeProgram(t, filepath.Join(dir, "d1", "p"), decoy)
		require.NoError(t, os.Symlink("d[1]", filepath.Join(dir, "safe")))
		// The script names the resolved directory, so argv[0] does too.
		startSession(t, eng, LaunchSpec{BinaryPath: filepath.Join(dir, "safe", "p")})
		script, err := os.ReadFile(fmt.Sprintf("/proc/self/fd/%d", eng.currentSession().launcher.Fd()))
		require.NoError(t, err)
		real, err := filepath.EvalSymlinks(filepath.Join(dir, "d[1]"))
		require.NoError(t, err)
		want := "exec '" + filepath.Join(real, "p") + "'\n"
		require.True(t, strings.HasSuffix(string(script), want), "launcher = %q, want it to end in %q", script, want)
		run(t, dir, filepath.Join(dir, "safe", "p"))
	})
}

// argsStdinSrc exits with len(argv[1]) plus the number of bytes read from stdin
// (at most 16).
const argsStdinSrc = `.intel_syntax noprefix
.globl _start
.text
_start:
    xor eax, eax
    xor edi, edi
    lea rsi, [rip+buf]
    mov edx, 16
    syscall
    mov rdi, rax
    mov rsi, [rsp+16]
1:  cmp byte ptr [rsi], 0
    je 2f
    inc rsi
    inc rdi
    jmp 1b
2:  mov eax, 60
    syscall
.bss
buf: .skip 16
`

func TestGDBStartArgumentsAndStdin(t *testing.T) {
	eng, br := gdbFixture(t, argsStdinSrc)
	stdin := filepath.Join(t.TempDir(), "it's [in] file")
	require.NoError(t, os.WriteFile(stdin, []byte("12345"), 0o600))
	const arg = "two  words \"q\" 'r'\n`x`"
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Args: []string{arg}, StdinPath: stdin})
	require.Equal(t, len(arg)+5, exitCode(t, eng, ch), "exit code")
}

// The launcher must outlive the first run and go away with the session. It needs
// no temporary directory, which may forbid execution or keep what a killed IDE
// left there.
func TestGDBStartLauncherLifetime(t *testing.T) {
	eng, image, entry := programImage(t, exitSevenSrc)
	path := filepath.Join(t.TempDir(), "p[1]")
	writeProgram(t, path, image)

	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: path, WorkDir: t.TempDir()})
	launcher := eng.currentSession().launcher
	require.NoError(t, eng.EvalConsole("starti"), "restart")
	require.Equal(t, entry, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP, "restart stopped")
	require.Equal(t, 7, exitCode(t, eng, ch), "exit code after restart")
	eng.Stop()
	require.ErrorIs(t, launcher.Close(), os.ErrClosed, "still open after Stop")
}

// A session keeps running the file it started with, whatever a symlinked
// directory in its path points to later.
func TestGDBStartPinsProgramDirectory(t *testing.T) {
	eng, image, entry := programImage(t, exitSevenSrc)
	decoy := bytes.Replace(image, []byte{0xbf, 7, 0, 0, 0}, []byte{0xbf, 9, 0, 0, 0}, 1)
	dir := t.TempDir()
	writeProgram(t, filepath.Join(dir, "a", "p"), image)
	writeProgram(t, filepath.Join(dir, "b", "p"), decoy)
	link := filepath.Join(dir, "cur")
	require.NoError(t, os.Symlink("a", link))
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: filepath.Join(link, "p")})
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink("b", link))
	require.NoError(t, eng.EvalConsole("starti"), "restart")
	require.Equal(t, entry, waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP, "restart stopped")
	code := exitCode(t, eng, ch)
	require.Equal(t, 7, code, "exit code %d, want 7 (9 is the retargeted directory)", code)
}

// GDB runs its console's "shell" through $SHELL too, which is the launcher: it
// must run the command, not the program.
func TestGDBConsoleShellStillRunsCommands(t *testing.T) {
	eng, br := gdbFixture(t, exitSevenSrc)
	startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	out := filepath.Join(t.TempDir(), "out")
	require.NoError(t, eng.EvalConsole(`shell echo "$SHELL" > `+out), "EvalConsole")
	got, err := os.ReadFile(out)
	require.NoError(t, err, "the shell command did not run")
	require.Equal(t, "/bin/sh\n", string(got), "SHELL in the shell command = %q", got)
}

// A relative $TMPDIR makes build outputs relative. Start must keep accepting
// them, and they must name the same file whatever WorkDir GDB is given.
func TestGDBStartRelativeProgramPath(t *testing.T) {
	eng, br := gdbFixture(t, "")
	image, err := os.ReadFile(br.BinaryPath)
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("prog", image, 0o700))
	startSession(t, eng, LaunchSpec{BinaryPath: "prog", WorkDir: t.TempDir()})
}

// traceUntil collects trace hits and output until the program stops or exits;
// stop is nil after an exit.
func traceUntil(t *testing.T, ch <-chan Event) (hits [][]uint64, output string, stop *Snapshot) {
	t.Helper()
	hits, output, stop, errs := traceErrsUntil(t, ch)
	assert.Empty(t, errs, "trace errors = %q, want none", errs)
	return hits, output, stop
}

// traceErrsUntil is traceUntil for a trace that may be impossible to evaluate.
func traceErrsUntil(t *testing.T, ch <-chan Event) (hits [][]uint64, output string, stop *Snapshot, errs []string) {
	t.Helper()
	var b strings.Builder
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			require.True(t, ok, "event channel closed")
			switch ev.Kind {
			case EventTrace:
				assert.Equal(t, uint32(traceTestID), ev.Trace.ID, "trace hit has ID")
				if ev.Trace.Err != "" {
					errs = append(errs, ev.Trace.Err)
					continue
				}
				hits = append(hits, ev.Trace.Values)
			case EventOutput:
				b.WriteString(ev.Text)
			case EventStopped:
				return hits, b.String(), &ev.Snapshot, errs
			case EventExited:
				return hits, b.String(), nil, errs
			}
		case <-deadline:
			require.FailNow(t, fmt.Sprintf("no stop or exit in 10s; %d hits, output %q", len(hits), b.String()))
		}
	}
}

const traceTestID = 7

func traceBP(file string, line int, exprs ...string) Breakpoint {
	return Breakpoint{File: file, Line: line, TraceID: traceTestID, TraceExprs: strings.Join(exprs, "\n")}
}

func wantHits(t *testing.T, got [][]uint64, want ...[]uint64) {
	t.Helper()
	assert.True(t, slices.EqualFunc(got, want, slices.Equal), "hits = %v, want %v", got, want)
}

func TestGDBEngineTrace(t *testing.T) {
	launch := func(t *testing.T, mk func(file string) []Breakpoint) (*GDBEngine, <-chan Event, string) {
		eng, br := gdbFixture(t, bpPipelineSource)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel", Breakpoints: mk(br.SourcePath)})
		return eng, ch, br.SourcePath
	}
	cont := func(t *testing.T, eng *GDBEngine) {
		t.Helper()
		require.NoError(t, eng.Continue(), "Continue")
	}
	const rcx, rax = "(long)$rcx", "(long)$rax"

	t.Run("hits", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx, rax)} })
		cont(t, eng)
		hits, out, stop := traceUntil(t, ch)
		wantHits(t, hits, []uint64{3, 0}, []uint64{2, 3}, []uint64{1, 5})
		assert.Nil(t, stop, "want a straight run to exit")
		assert.NotContains(t, out, traceTag, "trace text reached the output")
	})

	t.Run("skip", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			bp := traceBP(f, 8, rcx, rax)
			bp.IgnoreCount = 2
			return []Breakpoint{bp}
		})
		cont(t, eng)
		hits, _, _ := traceUntil(t, ch)
		wantHits(t, hits, []uint64{1, 5})
	})

	t.Run("condition", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			bp := traceBP(f, 8, rcx, rax)
			bp.Condition, bp.IgnoreCount = "$rcx < 3", 1 // only passes that meet it are skipped
			return []Breakpoint{bp}
		})
		cont(t, eng)
		hits, _, stop := traceUntil(t, ch)
		wantHits(t, hits, []uint64{1, 5})
		assert.Nil(t, stop)
	})

	// A pass whose condition cannot be read is not lost: it adds a row.
	t.Run("unreadable condition", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			bp := traceBP(f, 8, rcx)
			bp.Condition = "*(int*)0 == 1"
			return []Breakpoint{bp}
		})
		cont(t, eng)
		hits, out, stop := traceUntil(t, ch)
		wantHits(t, hits, []uint64{3}, []uint64{2}, []uint64{1})
		assert.Nil(t, stop)
		assert.Contains(t, out, "Cannot access memory")
	})

	for _, first := range []string{"breakpoint first", "trace first"} {
		t.Run(first, func(t *testing.T) {
			eng, ch, file := launch(t, func(string) []Breakpoint { return nil })
			bps := []Breakpoint{{File: file, Line: 8}, traceBP(file, 8, rcx)}
			if first == "trace first" {
				slices.Reverse(bps)
			}
			for n := range bps {
				require.NoError(t, eng.SetBreakpoints(bps[:n+1]), "SetBreakpoints")
			}
			for want := uint64(3); want >= 1; want-- {
				cont(t, eng)
				hits, _, stop := traceUntil(t, ch)
				wantHits(t, hits, []uint64{want})
				require.NotNil(t, stop)
				require.Equal(t, 8, stop.Line)
			}
		})
	}

	t.Run("step onto the line", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx)} })
		var all [][]uint64
		for range 3 { // mov, xor, then add itself
			require.NoError(t, eng.StepInstruction())
			hits, _, _ := traceUntil(t, ch)
			all = append(all, hits...)
		}
		wantHits(t, all, []uint64{3})
	})

	for _, unreadable := range []string{
		"*(unsigned long*)(0)", "*(unsigned int*)(0)", "*(unsigned short*)(0)", "*(unsigned char*)(0)", "*(int*)$rax+1",
	} {
		t.Run("unreadable "+unreadable, func(t *testing.T) {
			eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx, unreadable, rax)} })
			cont(t, eng)
			hits, out, stop := traceUntil(t, ch)
			wantHits(t, hits, []uint64{3})
			require.NotNil(t, stop)
			require.Equal(t, "logpoint-error", stop.StopReason)
			require.Equal(t, 8, stop.Line)
			assert.NotContains(t, out, traceTag)
			assert.Contains(t, out, "Cannot access memory")
			require.NoError(t, eng.SetBreakpoints(nil))
			cont(t, eng)
			_, _, again := traceUntil(t, ch)
			assert.Nil(t, again, "stopped again")
		})
	}

	t.Run("a failing logpoint beside it", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			return []Breakpoint{traceBP(f, 8, rcx), {File: f, Line: 8, LogMessage: "v {nosuch}"}}
		})
		cont(t, eng)
		_, _, stop := traceUntil(t, ch) // fails on a trace error
		require.NotNil(t, stop)
		require.Equal(t, "logpoint-error", stop.StopReason)
	})

	t.Run("unknown symbol", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx, "(long)&nosuch")} })
		cont(t, eng)
		hits, _, stop, errs := traceErrsUntil(t, ch)
		wantHits(t, hits)
		require.NotNil(t, stop)
		require.Equal(t, "logpoint-error", stop.StopReason)
		if assert.Len(t, errs, 1, "trace errors") {
			assert.Contains(t, errs[0], "nosuch", "trace errors")
		}
	})

	t.Run("reverse adds nothing", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			return []Breakpoint{traceBP(f, 8, rcx), {File: f, Line: 11}}
		})
		require.NoError(t, eng.SetRecording(true))
		traceUntil(t, ch) // the refresh that announces recording
		cont(t, eng)
		hits, _, _ := traceUntil(t, ch)
		wantHits(t, hits, []uint64{3}, []uint64{2}, []uint64{1})
		require.NoError(t, eng.ReverseContinue())
		hits, _, _ = traceUntil(t, ch)
		wantHits(t, hits)
		// Forward again, each way a program can be resumed. Only the rows are
		// counted: back at the start of a recording, GDB 18 itself shows a stale
		// rcx at the first stop.
		for _, resume := range []func() error{
			func() error { return eng.EvalConsole("continue") },
			eng.Continue,
		} {
			require.NoError(t, resume())
			hits, _, _ = traceUntil(t, ch)
			assert.Len(t, hits, 3, "forward again: hits")
			require.NoError(t, eng.ReverseContinue())
			hits, _, _ = traceUntil(t, ch)
			assert.Empty(t, hits, "backward again: hits = %v, want none", hits)
		}
	})
}

// Every kind of expression the column compiler in internal/app writes must
// evaluate on every GDB.
func TestGDBEngineTraceExpressions(t *testing.T) {
	const src = `.intel_syntax noprefix
.data
arr: .quad 12, -7, 30
.text
.globl _start
_start:
    mov rax, -1
    mov r8, 0x1234
    mov rcx, 1
    cmp rcx, 1
    nop
    mov eax, 60
    xor edi, edi
    syscall
`
	cases := []struct {
		expr string
		want uint64
	}{
		{"(long)$rax", ^uint64(0)},
		{"(long)$rax&0xffffffff", 0xffffffff},
		{"(unsigned long)$rax>>8&0xff", 0xff},
		{"(long)$r8&0xff", 0x34},
		{"$eflags>>6&1", 1},
		{"$eflags&0xffffffff", 0x246},
		{"(long)$rsp&0xf", 0},
		{"*(unsigned long*)((long)&arr+(long)$rcx*8)", ^uint64(6)},
		{"*(unsigned int*)((long)&arr+((long)$rcx&0xffffffff)*8)", 0xfffffff9},
		{"*(unsigned short*)((long)&arr+8)", 0xfff9},
		{"*(unsigned char*)((long)&arr+16)", 30},
	}
	for chunk := range slices.Chunk(cases, MaxTraceValues) {
		eng, br := gdbFixture(t, src)
		var exprs []string
		var want []uint64
		for _, c := range chunk {
			exprs, want = append(exprs, c.expr), append(want, c.want)
		}
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: []Breakpoint{traceBP(br.SourcePath, 11, exprs...)}})
		require.NoError(t, eng.Continue())
		hits, out, _ := traceUntil(t, ch)
		if assert.Len(t, hits, 1, "%q\n = %#x\nwant %#x\noutput %q", exprs, hits, want, out) {
			assert.True(t, slices.Equal(hits[0], want), "%q\n = %#x\nwant %#x\noutput %q", exprs, hits, want, out)
		}
	}
}

// The addresses of strings and arrays that internal/app compiles for the watched
// values, and the expressions with $ that a user may write for them.
func TestGDBWatchedValueExpressions(t *testing.T) {
	t.Parallel()
	eng, _, _ := startAsm(t, "nop\nnop\n.data\nmsg: .asciz \"Hello\"\n.balign 8\nptr: .quad msg\n.text")
	base, err := eng.EvalAddress("(long)&msg")
	require.NoError(t, err)
	text, err := eng.ReadMemoryRange(base, 6)
	require.NoError(t, err)
	assert.Equal(t, "Hello\x00", string(text.Data))
	for expr, want := range map[string]uint64{
		"((long)&msg)":     base,
		"((long)&msg+2)":   base + 2,
		"(2+(long)&msg)":   base + 2,
		"((long)$rsp&0xf)": 0,
	} {
		got, err := eng.EvalAddress(expr)
		if assert.NoError(t, err, expr) {
			assert.Equal(t, want, got, expr)
		}
	}
	const raw = "*(char**)((long)$rsp*0+(long)&ptr)"
	// Refused at most by a GDB that cannot be told not to call functions.
	if err := eng.CheckExpr(raw); err != nil {
		require.ErrorIs(t, err, ErrMayCall)
	}
	got, err := eng.EvalAddress(raw)
	require.NoError(t, err)
	assert.Equal(t, base, got)
	assert.ErrorIs(t, eng.CheckExpr("((long(*)())&_start)($rax)"), ErrMayCall)

	_, err = eng.EvalAddress("*(unsigned long*)((long)0x10)")
	assert.ErrorContains(t, err, "annot access memory")
}

func TestGDBEngineTraceRemovedWhileRunning(t *testing.T) {
	const src = `.intel_syntax noprefix
.text
.globl _start
_start:
    xor eax, eax
again:
    inc rax
    jmp again
`
	eng, br := gdbFixture(t, src)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: []Breakpoint{traceBP(br.SourcePath, 7, "(long)$rax")}})
	require.NoError(t, eng.Continue())
	waitEvent(t, ch, EventTrace, 5*time.Second)
	removed := make(chan error, 1)
	go func() { removed <- eng.SetBreakpoints(nil) }()
	// Hits already under way keep arriving; the channel must be drained.
	hits := 0
	quiet := time.NewTimer(10 * time.Second)
	defer quiet.Stop()
	var done bool
	for !done {
		select {
		case ev := <-ch:
			if ev.Kind == EventTrace {
				hits++
			}
		case err := <-removed:
			require.NoError(t, err, "SetBreakpoints(nil) while running")
			quiet.Reset(300 * time.Millisecond)
			removed = nil
		case <-quiet.C:
			done = true
		}
	}
	require.Nil(t, removed, "SetBreakpoints(nil) did not return; %d hits", hits)
	require.NoError(t, eng.Interrupt())
	late, _, stop := traceUntil(t, ch)
	assert.Empty(t, late, "after removal")
	assert.NotNil(t, stop, "after removal")
}

func TestGDBConsoleReverseCommands(t *testing.T) {
	start := func(t *testing.T) (*GDBEngine, <-chan Event, Snapshot) {
		eng, br := gdbFixture(t, "")
		ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
		return eng, ch, entry
	}
	recorded := func(t *testing.T) (*GDBEngine, <-chan Event, Snapshot) {
		eng, ch, entry := start(t)
		stepWait(t, ch, func() error { return eng.SetRecording(true) })
		for range 3 {
			stepWait(t, ch, eng.StepInstruction)
		}
		return eng, ch, entry
	}
	typed := func(eng *GDBEngine, cmd string) func() error {
		return func() error { return eng.EvalConsole(cmd) }
	}

	t.Run("parks at the start", func(t *testing.T) {
		eng, ch, entry := recorded(t)
		snap := stepWait(t, ch, typed(eng, "reverse-continue"))
		require.Equal(t, "no-history", snap.StopReason, "stop = %q %+v rip=%#x, want the start %#x", snap.StopReason, snap.Record, snap.RIP, entry.RIP)
		require.True(t, snap.Record.AtHistoryStart, "stop = %q %+v rip=%#x, want the start %#x", snap.StopReason, snap.Record, snap.RIP, entry.RIP)
		require.Equal(t, entry.RIP, snap.RIP, "stop = %q %+v rip=%#x, want the start %#x", snap.StopReason, snap.Record, snap.RIP, entry.RIP)
		err := eng.EvalConsole("reverse-continue")
		require.ErrorIs(t, err, ErrNoHistory, "typed at the start = %v, want ErrNoHistory", err)
	})

	t.Run("commands that do not run", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		paused := func(cmd string) {
			t.Helper()
			waitEvent(t, ch, EventStopped, 5*time.Second)
			require.False(t, eng.currentSession().running.Load(), "%s left the session running", cmd)
		}
		require.NoError(t, eng.EvalConsole("reverse-search start"), "reverse-search")
		paused("reverse-search")
		err := eng.EvalConsole("reverse-stepi nowhere")
		require.Error(t, err, "reverse-stepi nowhere")
		require.Contains(t, err.Error(), "No symbol", "reverse-stepi nowhere")
		paused("reverse-stepi nowhere")
		require.NoError(t, eng.EvalConsole("rsi 0"), "rsi 0")
		paused("rsi 0")
		stepWait(t, ch, eng.StepInstruction)
	})

	// GDB's position changes on a refresh here, right after a forward run that
	// ended at the end of the log.
	t.Run("a refused command is not a backward run", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		end := stepWait(t, ch, eng.StepInstruction)
		stepWait(t, ch, eng.ReverseStepInstruction)
		stepWait(t, ch, eng.ReverseStepInstruction)
		snap := stepWait(t, ch, eng.Continue)
		require.Equal(t, end.RIP, snap.RIP, "continue stopped at %#x, want the end of the log %#x", snap.RIP, end.RIP)
		require.Error(t, eng.EvalConsole("reverse-stepi nowhere"), "reverse-stepi nowhere was accepted")
		waitEvent(t, ch, EventStopped, 5*time.Second)
		snap = stepWait(t, ch, typed(eng, "record goto 3"))
		require.False(t, snap.Record.AtHistoryStart, "parked at %#x: %+v", snap.RIP, snap.Record)
		stepWait(t, ch, eng.ReverseStepInstruction)
	})

	t.Run("record goto leaves the start", func(t *testing.T) {
		eng, ch, entry := recorded(t)
		stepWait(t, ch, eng.ReverseContinue)
		off := stepWait(t, ch, typed(eng, "print 1"))
		require.True(t, off.Record.AtHistoryStart, "print moved the session off the start: %+v", off.Record)
		snap := stepWait(t, ch, typed(eng, "record goto end"))
		require.NotEqual(t, entry.RIP, snap.RIP, "goto end: rip=%#x %+v, want the end of the log", snap.RIP, snap.Record)
		require.False(t, snap.Record.AtHistoryStart, "goto end: rip=%#x %+v, want the end of the log", snap.RIP, snap.Record)
		require.Empty(t, snap.Record.Message, "goto end: rip=%#x %+v, want the end of the log", snap.RIP, snap.Record)
		require.NotEqual(t, snap.RIP, stepWait(t, ch, typed(eng, "reverse-stepi")).RIP, "reverse-stepi stayed")
		// GDB 18.1 itself can stop one instruction late here.
		snap = stepWait(t, ch, eng.ReverseContinue)
		require.True(t, snap.Record.AtHistoryStart, "not parked at %#x: %+v", snap.RIP, snap.Record)
	})

	t.Run("a refused forward command stays at the start", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		stepWait(t, ch, eng.ReverseContinue)
		err := eng.runExecWithPrep(func(*gdbSession) (string, string, error) { return "-exec-until nowhere", "", nil })
		require.Error(t, err, "-exec-until nowhere was accepted")
		snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		require.True(t, snap.Record.AtHistoryStart, "the refused command lost the start: %+v", snap.Record)
	})

	t.Run("a late answer still parks at the start", func(t *testing.T) {
		eng, ch, entry := recorded(t)
		gdb := eng.currentSession().cmd.Process
		require.NoError(t, gdb.Signal(syscall.SIGSTOP))
		err := eng.ReverseContinue()
		require.NoError(t, gdb.Signal(syscall.SIGCONT))
		require.ErrorIs(t, err, context.DeadlineExceeded, "ReverseContinue = %v, want a timeout", err)
		snap := waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
		require.Equal(t, entry.RIP, snap.RIP, "rip=%#x %+v, want the start %#x", snap.RIP, snap.Record, entry.RIP)
		require.True(t, snap.Record.AtHistoryStart, "rip=%#x %+v, want the start %#x", snap.RIP, snap.Record, entry.RIP)
	})

	t.Run("a user command with a similar name", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		script := filepath.Join(t.TempDir(), "helpers.gdb")
		require.NoError(t, os.WriteFile(script, []byte("define rc_info\ninfo registers rip\nend\n"), 0o600))
		stepWait(t, ch, typed(eng, "source "+script))
		stepWait(t, ch, typed(eng, "rc_info"))
		stepWait(t, ch, eng.ReverseStepInstruction)
	})

	t.Run("a typed record", func(t *testing.T) {
		eng, ch, entry := start(t)
		err := eng.EvalConsole("reverse-stepi")
		require.Error(t, err, "reverse-stepi without a recording")
		require.NotErrorIs(t, err, ErrNoHistory, "reverse-stepi without a recording")
		require.False(t, eng.currentSession().running.Load(), "the refused command left the session running")
		stepWait(t, ch, typed(eng, "record"))
		stepWait(t, ch, eng.StepInstruction)
		require.Equal(t, entry.RIP, stepWait(t, ch, typed(eng, "reverse-stepi")).RIP)
	})
}

// The io64 macros have to work without pushfq and popfq, which still leave the
// trap flag set when a recording or a command typed in the GDB console steps
// over them, and Continue then stops with SIGTRAP. They also keep the stack
// aligned at their calls, or the learner sees a warning about it.
func TestGDBStepThroughIO64Macro(t *testing.T) {
	sources := map[toolchain.Kind]string{
		toolchain.KindGAS: `.intel_syntax noprefix
.include "io64.s"
.data
msg: .asciz "ok"
.text
.global _start
_start:
    MACRO
    mov ebp, 77
    mov edi, 0
    mov eax, 60
    syscall
`,
		toolchain.KindNASM: `%include "io64.inc"
section .data
msg: db "ok", 0
section .text
global _start
_start:
    MACRO
    mov ebp, 77
    mov edi, 0
    mov eax, 60
    syscall
`,
	}
	backends := map[toolchain.Kind]toolchain.Backend{
		toolchain.KindGAS:  toolchain.GASBackend{},
		toolchain.KindNASM: toolchain.NASMBackend{},
	}
	for kind, src := range sources {
		for _, macro := range []string{"PRINT_DEC rbx", "PRINT_HEX rbx", "PRINT_STRING msg", "GET_DEC rbx", "NEWLINE"} {
			t.Run(string(kind)+"/"+macro, func(t *testing.T) {
				t.Parallel()
				eng := NewGDBEngine()
				if !backends[kind].Available() || !eng.Available() {
					t.Skip("assembler or gdb not available on PATH")
				}
				br, err := backends[kind].Build(t.Context(), toolchain.BuildRequest{Source: strings.Replace(src, "MACRO", macro, 1)})
				if br != nil {
					t.Cleanup(func() { _ = br.Cleanup() })
				}
				require.NoError(t, err, "build")
				t.Cleanup(eng.Stop)
				// Without a terminal the program's text lands in GDB's own output.
				master, slave, err := pty.Open()
				require.NoError(t, err)
				t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
				spec := LaunchSpec{BinaryPath: br.BinaryPath, StdinPath: os.DevNull, TTY: slave.Name()}
				ch, _ := startSession(t, eng, spec)
				// Go one instruction past the macro: the flag shows up a step late.
				for steps := 0; ; steps++ {
					require.NotEqual(t, 20, steps, "the macro did not end after 20 steps")
					require.NoError(t, eng.NextInstruction())
					snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
					for _, v := range snap.ABI.Violations {
						assert.Fail(t, fmt.Sprintf("ABI finding: %s", v.Message))
					}
					if rbp, _ := regValue(snap, "RBP"); rbp.Value == 77 {
						break
					}
				}
				require.NoError(t, eng.Continue())
				for ev := range ch {
					require.NotEqual(t, EventStopped, ev.Kind, "Continue stopped on line %d with %q", ev.Snapshot.Line, ev.Snapshot.Signal)
				}
				if strings.HasPrefix(macro, "GET_DEC") {
					return // it calls nothing
				}

				// The call inside the macro's function, for a learner who steps in.
				spec.AddressBreakpoints = []uint64{symbolAddr(t, br.BinaryPath, "__ayra_write_all")}
				ch, _ = startSession(t, eng, spec)
				require.NoError(t, eng.Continue())
				snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
				assert.Equal(t, spec.AddressBreakpoints[0], snap.RIP, "rip = %#x, rsp = %#x, want an aligned call of %#x", snap.RIP, snap.RSP, spec.AddressBreakpoints[0])
				assert.Equal(t, uint64(8), snap.RSP%16, "rip = %#x, rsp = %#x, want an aligned call of %#x", snap.RIP, snap.RSP, spec.AddressBreakpoints[0])
			})
		}
	}
}

func symbolAddr(t *testing.T, path, name string) uint64 {
	t.Helper()
	f, err := elf.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	syms, err := f.Symbols()
	require.NoError(t, err)
	for _, s := range syms {
		if s.Name == name {
			return s.Value
		}
	}
	require.FailNow(t, fmt.Sprintf("no symbol %s", name))
	return 0
}
