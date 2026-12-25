package debug

import (
	"bytes"
	"compress/zlib"
	"context"
	"debug/elf"
	"encoding/binary"
	"errors"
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

	"asm-ide/internal/pty"
	"asm-ide/internal/toolchain"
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
	if err != nil {
		t.Fatalf("GASBackend.Build failed: %v", err)
	}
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
			if !ok {
				t.Fatalf("event channel closed while waiting for kind %d", kind)
			}
			if ev.Kind == kind {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out after %v waiting for event kind %d", timeout, kind)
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
			t.Fatalf("event channel not closed within %v", timeout)
		}
	}
}

func startSession(t *testing.T, eng *GDBEngine, spec LaunchSpec) (<-chan Event, Snapshot) {
	t.Helper()
	ch, err := eng.Start(t.Context(), spec)
	if err != nil {
		t.Fatalf("GDBEngine.Start failed: %v", err)
	}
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

	if snap.RIP == 0 || snap.RSP == 0 {
		t.Fatalf("expected initial snapshot with non-zero RIP/RSP, got %+v", snap)
	}
	ef, err := elf.Open(br.BinaryPath)
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
	entry := ef.Entry
	_ = ef.Close()
	if snap.StopReason != "entry" || snap.Signal != "" || snap.File != br.SourcePath || snap.RIP != entry {
		t.Fatalf("initial stop = reason %q signal %q file %q rip 0x%x, want entry %q 0x%x", snap.StopReason, snap.Signal, snap.File, snap.RIP, br.SourcePath, entry)
	}
	if len(snap.Registers) != len(displayRegOrder) {
		t.Fatalf("expected %d registers, got %d", len(displayRegOrder), len(snap.Registers))
	}
	if len(snap.Flags) != len(flagDefs) {
		t.Fatalf("expected %d flags, got %d", len(flagDefs), len(snap.Flags))
	}
	if len(snap.Stack) == 0 {
		t.Fatalf("expected non-empty stack preview at RSP 0x%x", snap.RSP)
	}

	if _, err := eng.ReadMemory(snap.RSP, 0); err == nil {
		t.Fatalf("expected error for length=0")
	}
	if _, err := eng.ReadMemory(snap.RSP, 4097); err == nil {
		t.Fatalf("expected error for length=4097")
	}
	mem, err := eng.ReadMemory(snap.RSP, 16)
	if err != nil {
		t.Fatalf("ReadMemory(RSP, 16) failed: %v", err)
	}
	if len(mem) != 16 {
		t.Fatalf("expected 16 bytes from ReadMemory, got %d", len(mem))
	}
	if q := binary.LittleEndian.Uint64(mem[:8]); q != snap.Stack[0].Value {
		t.Fatalf("ReadMemory first qword 0x%x != Stack[0].Value 0x%x", q, snap.Stack[0].Value)
	}

	// Step twice: `xor rax, rax` then `mov rcx, 5`.
	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("step 1 failed: %v", err)
	}
	snap1 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("step 2 failed: %v", err)
	}
	snap2 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if snap2.RIP == snap1.RIP {
		t.Fatalf("expected RIP to advance after step: 0x%x -> 0x%x", snap1.RIP, snap2.RIP)
	}
	if rcx, ok := regValue(snap2, "RCX"); !ok || rcx.Value != 5 || !rcx.Changed {
		t.Fatalf("expected RCX=5 (Changed=true) after `mov rcx, 5`, got found=%v entry=%+v", ok, rcx)
	}

	// Continue to program exit and confirm exit code 15 (sum 1..5).
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 15 {
		t.Fatalf("exit code = %d, want 15", ev.ExitCode)
	}
	waitClosed(t, ch, 5*time.Second)

	if err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive after target exit, got %v", err)
	}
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

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue to breakpoint failed: %v", err)
	}
	bpSnap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if bpSnap.Line != bpLine {
		t.Fatalf("expected stop at line %d, got line=%d reason=%q", bpLine, bpSnap.Line, bpSnap.StopReason)
	}
	if rax, _ := regValue(bpSnap, "RAX"); rax.Value != 15 {
		t.Fatalf("expected RAX=15 at line %d, got %d", bpLine, rax.Value)
	}

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue to exit failed: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 15 {
		t.Fatalf("exit code = %d, want 15", ev.ExitCode)
	}
}

const infiniteLoopSrc = ".section .text\n.global _start\n_start:\n    mov $1, %rax\n1:  inc %rax\n    jmp 1b\n"

func TestGDBEngineConcurrentStopDuringContinue(t *testing.T) {
	eng, br := gdbFixture(t, infiniteLoopSrc)
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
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
		t.Fatalf("GDBEngine.Stop deadlocked while the target was running")
	}
	waitClosed(t, ch, 2*time.Second)

	// The channel closes only after GDB is reaped, so not even a zombie remains.
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("gdb pid %d still exists after Stop: kill(0) = %v", pid, err)
	}
	if err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive after Stop, got %v", err)
	}
}

func TestGDBEngineInterruptInfiniteLoop(t *testing.T) {
	eng, br := gdbFixture(t, infiniteLoopSrc)
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	if snap.StopReason != "entry" {
		t.Fatalf("initial StopReason = %q, want entry", snap.StopReason)
	}
	if err := eng.Interrupt(); err != nil {
		t.Fatalf("Interrupt while stopped must be a no-op, got %v", err)
	}

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	waitEvent(t, ch, EventRunning, 5*time.Second)
	time.Sleep(200 * time.Millisecond)
	if err := eng.StepInstruction(); !errors.Is(err, ErrRunning) {
		t.Fatalf("StepInstruction while running = %v, want ErrRunning", err)
	}
	if err := eng.Interrupt(); err != nil {
		t.Fatalf("Interrupt failed: %v", err)
	}
	intr := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if intr.Signal != "SIGINT" || intr.Line == 0 {
		t.Fatalf("interrupt stop = signal %q line %d, want SIGINT at a source line", intr.Signal, intr.Line)
	}

	if err := eng.NextInstruction(); err != nil {
		t.Fatalf("NextInstruction after interrupt failed: %v", err)
	}
	if next := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot; next.Signal != "" {
		t.Fatalf("step stop Signal = %q, want empty", next.Signal)
	}

	eng.Stop()
	waitClosed(t, ch, 2*time.Second)
}

func TestGDBEngineBackToBackSteps(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("first step failed: %v", err)
	}
	if err := eng.StepInstruction(); !errors.Is(err, ErrRunning) {
		t.Fatalf("second step = %v, want ErrRunning", err)
	}
	waitEvent(t, ch, EventStopped, 2*time.Second)

	quiet := time.After(300 * time.Millisecond)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("event channel closed unexpectedly")
			}
			if ev.Kind == EventStopped {
				t.Fatal("second EventStopped arrived: the rejected step reached gdb")
			}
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
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3 (argv[0] + 2 args)", ev.ExitCode)
	}

	// An argument containing spaces stays a single argv element (argc == 3).
	ch2, _ := startSession(t, eng, LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{"arg with space", "arg2"},
	})
	waitClosed(t, ch, 2*time.Second) // the first session is gone
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue (spaced arg) failed: %v", err)
	}
	if ev := waitEvent(t, ch2, EventExited, 5*time.Second); ev.ExitCode != 3 {
		t.Fatalf("exit code = %d, want 3 for spaced arg", ev.ExitCode)
	}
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
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
	entry := ef.Entry
	_ = ef.Close()
	if snap.StopReason != "entry" || snap.RIP != entry {
		t.Fatalf("initial stop = reason %q rip 0x%x, want entry 0x%x", snap.StopReason, snap.RIP, entry)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != len(arg)+64 {
		t.Fatalf("exit code = %d, want %d (len(argv[1]) + 64 for the original SHELL)", ev.ExitCode, len(arg)+64)
	}
}

func TestGDBStartInvalidWorkDirFailsCleanly(t *testing.T) {
	eng, br := gdbFixture(t, "")

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
		WorkDir:    missingDir,
	}); err == nil {
		t.Fatalf("expected Start to fail for non-existent WorkDir %q", missingDir)
	}

	// Verify session was cleaned up and GDB process reaped.
	if err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive after failed Start, got %v", err)
	}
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
	if err != nil {
		t.Fatalf("pty.Open: %v", err)
	}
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
		t.Fatalf("master output %q does not contain %q within 2s", out.String(), want)
	}

	// The line right after the prompt write: the stop lands just after the
	// inferior wrote "Enter:" with no trailing newline.
	readLine := slices.Index(strings.Split(ptyStdinSrc, "\n"), "    xor eax, eax") + 1
	ch, snap := startSession(t, eng, LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: readLine}},
		TTY:         slave.Name(),
	})
	if !strings.HasSuffix(snap.File, filepath.Base(br.SourcePath)) {
		t.Fatalf("entry stop File = %q, want suffix %q", snap.File, filepath.Base(br.SourcePath))
	}

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue to breakpoint failed: %v", err)
	}
	if bp := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot; bp.Line != readLine {
		t.Fatalf("stop after partial-line write at line %d, want %d", bp.Line, readLine)
	}
	waitOutput("Enter:")

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if _, err := master.WriteString("ping\n"); err != nil {
		t.Fatalf("master write: %v", err)
	}
	waitOutput("got:ping")

	if err := eng.Interrupt(); err != nil {
		t.Fatalf("Interrupt failed: %v", err)
	}
	if intr := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot; intr.Signal != "SIGINT" {
		t.Fatalf("interrupt stop Signal = %q, want SIGINT", intr.Signal)
	}
	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("StepInstruction failed: %v", err)
	}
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
				if err := eng.SetBreakpoints(nil); !errors.Is(err, ErrNotActive) {
					t.Fatalf("SetBreakpoints with no session = %v, want ErrNotActive", err)
				}

				dir, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatalf("EvalSymlinks: %v", err)
				}
				mainPath := filepath.Join(dir, fl.main)
				libPath := filepath.Join(dir, "lib.inc")
				if err := os.WriteFile(mainPath, []byte(fl.src), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(libPath, []byte(fl.lib), 0o644); err != nil {
					t.Fatal(err)
				}
				req := toolchain.BuildRequest{SourcePath: mainPath}
				if dirty {
					req.Source = fl.src
				}
				br, err := fl.backend.Build(t.Context(), req)
				if br != nil {
					t.Cleanup(func() { _ = br.Cleanup() })
				}
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				if dirty && br.SourcePath == mainPath {
					t.Fatalf("dirty build was not staged: SourcePath = %q", br.SourcePath)
				}

				ch, err := eng.Start(t.Context(), LaunchSpec{
					BinaryPath:  br.BinaryPath,
					Breakpoints: []Breakpoint{{File: "/nope.s", Line: 1}, {File: libPath, Line: libLine}},
				})
				if err != nil {
					t.Fatalf("Start: %v", err)
				}
				// A bad launch breakpoint is reported as output, not a failed start.
				var out strings.Builder
				deadline := time.After(timeout)
				for entry := false; !entry; {
					select {
					case ev, ok := <-ch:
						if !ok {
							t.Fatal("event channel closed before the entry stop")
						}
						out.WriteString(ev.Text)
						entry = ev.Kind == EventStopped
					case <-deadline:
						t.Fatal("timed out waiting for the entry stop")
					}
				}
				if !strings.Contains(out.String(), "breakpoint /nope.s:1: ") {
					t.Fatalf("startup output %q does not report the /nope.s:1 breakpoint", out.String())
				}

				// 1. The breakpoint in the include file hits.
				if err := eng.Continue(); err != nil {
					t.Fatalf("Continue: %v", err)
				}
				snap := waitEvent(t, ch, EventStopped, timeout).Snapshot
				if snap.File != libPath || snap.Line != libLine {
					t.Fatalf("stop = %s:%d, want %s:%d", snap.File, snap.Line, libPath, libLine)
				}

				// 2. A bad breakpoint is reported; the valid one still applies.
				err = eng.SetBreakpoints([]Breakpoint{{File: "/nope.s", Line: 1}, {File: br.SourcePath, Line: mainLine}})
				if err == nil || !strings.Contains(err.Error(), "/nope.s:1") {
					t.Fatalf("SetBreakpoints error = %v, want one mentioning /nope.s:1", err)
				}
				if err := eng.Continue(); err != nil {
					t.Fatalf("Continue: %v", err)
				}
				snap = waitEvent(t, ch, EventStopped, timeout).Snapshot
				if snap.File != br.SourcePath || snap.Line != mainLine {
					t.Fatalf("stop = %s:%d, want %s:%d", snap.File, snap.Line, br.SourcePath, mainLine)
				}

				// 3. Clearing every breakpoint lets the program run to its exit.
				if err := eng.SetBreakpoints(nil); err != nil {
					t.Fatalf("SetBreakpoints(nil): %v", err)
				}
				if err := eng.Continue(); err != nil {
					t.Fatalf("Continue: %v", err)
				}
				if ev := waitEvent(t, ch, EventExited, timeout); ev.ExitCode != 42 {
					t.Fatalf("exit code = %d, want 42", ev.ExitCode)
				}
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
			if err != nil {
				t.Fatal(err)
			}
			dir = filepath.Join(dir, "my dir")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			mainPath, libPath := filepath.Join(dir, "prog.s"), filepath.Join(dir, "lib.inc")
			if err := errors.Join(
				os.WriteFile(mainPath, []byte(src), 0o600),
				os.WriteFile(libPath, []byte(lib), 0o600),
			); err != nil {
				t.Fatal(err)
			}
			req := toolchain.BuildRequest{SourcePath: mainPath}
			if dirty {
				req.Source = src
			}
			br, err := backend.Build(t.Context(), req)
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			stops := []Breakpoint{
				{File: br.SourcePath, Line: 5},
				{File: libPath, Line: 2},
				{File: br.SourcePath, Line: 6},
			}
			ch, err := eng.Start(t.Context(), LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: stops})
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			// The entry stop is the instruction before the include.
			want := []Breakpoint{{File: br.SourcePath, Line: 3}, stops[1], stops[0], stops[2]}
			for i, w := range want {
				if i > 0 {
					if err := eng.Continue(); err != nil {
						t.Fatalf("Continue: %v", err)
					}
				}
				snap := waitEvent(t, ch, EventStopped, 30*time.Second).Snapshot
				if snap.File != w.File || snap.Line != w.Line {
					t.Fatalf("stop %d = %s:%d, want %s:%d", i, snap.File, snap.Line, w.File, w.Line)
				}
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
	if err != nil {
		t.Fatalf("libc build failed: %v", err)
	}
	t.Cleanup(eng.Stop)

	ef, err := elf.Open(br.BinaryPath)
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
	syms, err := ef.Symbols()
	_ = ef.Close()
	if err != nil {
		t.Fatalf("ELF symbols: %v", err)
	}
	i := slices.IndexFunc(syms, func(s elf.Symbol) bool { return s.Name == "main" })
	if i < 0 {
		t.Fatal("no main symbol")
	}
	mainSym := syms[i]

	master, slave, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open: %v", err)
	}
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
	if snap.RIP < mainSym.Value || snap.RIP >= mainSym.Value+mainSym.Size {
		t.Fatalf("first stop RIP 0x%x, want inside main [0x%x, 0x%x)", snap.RIP, mainSym.Value, mainSym.Value+mainSym.Size)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0 (argc 2: the spaced argument is one element)", ev.ExitCode)
	}
}

func TestGDBEngineDisassemblyAndFlavor(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	if len(snap.Disasm) == 0 {
		t.Fatal("expected non-empty disassembly snapshot at entry")
	}
	foundRIP := false
	for _, dl := range snap.Disasm {
		if dl.Address == snap.RIP {
			foundRIP = true
			if dl.Opcodes == "" || len(dl.Bytes) == 0 || dl.Text == "" {
				t.Fatalf("incomplete RIP disasm line: %+v", dl)
			}
			if dl.File == "" || dl.Line == 0 {
				t.Fatalf("expected mode-5 source info on RIP line, got %+v", dl)
			}
		}
	}
	if !foundRIP {
		t.Fatalf("RIP 0x%x not found in snap.Disasm", snap.RIP)
	}

	if err := eng.SetDisassemblyFlavor("intel"); err != nil {
		t.Fatalf("SetDisassemblyFlavor(intel): %v", err)
	}
	intelSnap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if intelSnap.DisasmFlavor != "intel" {
		t.Fatalf("DisasmFlavor = %q, want intel", intelSnap.DisasmFlavor)
	}
	for _, dl := range intelSnap.Disasm {
		if dl.Address == intelSnap.RIP && strings.Contains(dl.Text, "%") {
			t.Fatalf("intel disassembly unexpectedly contains '%%': %q", dl.Text)
		}
	}

	if err := eng.SetDisassemblyFlavor("att"); err != nil {
		t.Fatalf("SetDisassemblyFlavor(att): %v", err)
	}
	attSnap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if attSnap.DisasmFlavor != "att" {
		t.Fatalf("DisasmFlavor = %q, want att", attSnap.DisasmFlavor)
	}
	for _, dl := range attSnap.Disasm {
		if dl.Address == attSnap.RIP && !strings.Contains(dl.Text, "%") {
			t.Fatalf("att disassembly missing '%%' register prefix: %q", dl.Text)
		}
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
	if len(movLine.Bytes) < 4 {
		t.Fatalf("expected multi-byte mov instruction at RIP, got %+v", movLine)
	}
	midAddr := movLine.Address + 3
	if err := eng.SetAddressBreakpoints([]uint64{midAddr}); !errors.Is(err, ErrMidInstruction) {
		t.Fatalf("SetAddressBreakpoints(0x%x) = %v, want ErrMidInstruction", midAddr, err)
	}

	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("StepInstruction: %v", err)
	}
	after := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if rax, _ := regValue(after, "RAX"); rax.Value != 1 {
		t.Fatalf("RAX after stepping mov rax,1 = %d, want 1 (instruction corrupted?)", rax.Value)
	}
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

	if len(snap.BreakpointAddrs) == 0 {
		t.Fatalf("expected source breakpoint address in snap.BreakpointAddrs, got empty")
	}

	// Pick the 3rd instruction (`mov rdi, rbx`) from Disasm for an address BP.
	var targetAddr uint64
	for _, dl := range snap.Disasm {
		if dl.Address > snap.RIP && strings.Contains(dl.Text, "rdi") {
			targetAddr = dl.Address
			break
		}
	}
	if targetAddr == 0 {
		t.Fatalf("could not find `mov rdi, rbx` in Disasm: %+v", snap.Disasm)
	}
	if err := eng.SetAddressBreakpoints([]uint64{targetAddr}); err != nil {
		t.Fatalf("SetAddressBreakpoints(0x%x): %v", targetAddr, err)
	}

	// First Continue hits source BP at line 6.
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue 1: %v", err)
	}
	s1 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if s1.Line != 6 {
		t.Fatalf("stop 1 line = %d, want 6", s1.Line)
	}
	if !slices.Contains(s1.BreakpointAddrs, targetAddr) {
		t.Fatalf("expected targetAddr 0x%x in BreakpointAddrs %v", targetAddr, s1.BreakpointAddrs)
	}

	// Second Continue hits address BP at targetAddr.
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue 2: %v", err)
	}
	s2 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if s2.RIP != targetAddr {
		t.Fatalf("stop 2 RIP = 0x%x, want 0x%x", s2.RIP, targetAddr)
	}

	// Clearing address BPs lets the target exit with 7.
	if err := eng.SetAddressBreakpoints(nil); err != nil {
		t.Fatalf("SetAddressBreakpoints(nil): %v", err)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue 3: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 7 {
		t.Fatalf("exit code = %d, want 7", ev.ExitCode)
	}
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
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			t.Cleanup(eng.Stop)

			ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
			if snap.StepOut.Method != StepOutDisabled {
				t.Fatalf("at _start StepOut = %+v, want Disabled", snap.StepOut)
			}

			// Single-step into outer -> midpush -> past push rax onto nop.
			step := func() Snapshot {
				t.Helper()
				if err := eng.StepInstruction(); err != nil {
					t.Fatalf("StepInstruction: %v", err)
				}
				return waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			}
			step()      // into outer (`call midpush`)
			step()      // into midpush (`mov rax, 1`)
			step()      // `push rax`
			s := step() // `nop` inside midpush with modified RSP
			if s.StepOut.Method == StepOutDisabled {
				t.Fatalf("inside single-stepped midpush StepOut = %+v, want enabled (shadow or finish)", s.StepOut)
			}
			if err := eng.StepOut(); err != nil {
				t.Fatalf("StepOut from midpush: %v", err)
			}
			inOuter := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			if inOuter.StepOut.Method == StepOutDisabled {
				t.Fatalf("back in outer StepOut = %+v, want enabled", inOuter.StepOut)
			}
			if err := eng.StepOut(); err != nil {
				t.Fatalf("StepOut from outer: %v", err)
			}
			backStart := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
			if backStart.StepOut.Method != StepOutDisabled {
				t.Fatalf("back at _start StepOut = %+v, want Disabled", backStart.StepOut)
			}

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
			if err := eng.Continue(); err != nil {
				t.Fatalf("Continue to midpush nop: %v", err)
			}
			atMid := waitEvent(t, ch2, EventStopped, 5*time.Second).Snapshot
			if atMid.StepOut.Method == StepOutShadow {
				t.Fatalf("after Continue, shadow stack should be invalidated: %+v", atMid.StepOut)
			}
			if atMid.StepOut.Method == StepOutDisabled {
				if err := eng.StepOut(); err == nil {
					t.Fatal("expected StepOut error when Disabled")
				}
			}
			// Session must still be responsive.
			if err := eng.StepInstruction(); err != nil {
				t.Fatalf("StepInstruction after disabled StepOut: %v", err)
			}
			waitEvent(t, ch2, EventStopped, 5*time.Second)

			// Continue to framed nop: -exec-finish should succeed.
			if err := eng.Continue(); err != nil {
				t.Fatalf("Continue to framed nop: %v", err)
			}
			atFramed := waitEvent(t, ch2, EventStopped, 5*time.Second).Snapshot
			if atFramed.StepOut.Method != StepOutFinish {
				t.Fatalf("inside framed callee StepOut = %+v, want StepOutFinish", atFramed.StepOut)
			}
			if err := eng.StepOut(); err != nil {
				t.Fatalf("StepOut from framed: %v", err)
			}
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

	if err := eng.RunToLocation(Breakpoint{File: br.SourcePath, Line: 7}); err != nil {
		t.Fatalf("RunToLocation: %v", err)
	}
	s1 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if s1.Line != 7 {
		t.Fatalf("RunToLocation stopped at line %d, want 7", s1.Line)
	}

	// Refuse mid-instruction address.
	if err := eng.RunToAddress(snap.RIP + 1); !errors.Is(err, ErrMidInstruction) {
		t.Fatalf("RunToAddress mid-insn = %v, want ErrMidInstruction", err)
	}

	// Run to `syscall`.
	var sysAddr uint64
	for _, dl := range s1.Disasm {
		if strings.Contains(dl.Text, "syscall") {
			sysAddr = dl.Address
			break
		}
	}
	if sysAddr == 0 {
		t.Fatalf("could not find syscall in Disasm: %+v", s1.Disasm)
	}
	if err := eng.RunToAddress(sysAddr); err != nil {
		t.Fatalf("RunToAddress(0x%x): %v", sysAddr, err)
	}
	s2 := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if s2.RIP != sysAddr {
		t.Fatalf("RunToAddress stopped at 0x%x, want 0x%x", s2.RIP, sysAddr)
	}
}

func TestGDBEngineEvalConsole(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	if err := eng.EvalConsole("p 1\np 2"); err == nil {
		t.Fatal("expected newline injection error from EvalConsole")
	}

	if err := eng.EvalConsole("info registers rax"); err != nil {
		t.Fatalf("EvalConsole(info registers rax): %v", err)
	}
	outEv := waitEvent(t, ch, EventOutput, 5*time.Second)
	if !strings.Contains(strings.ToLower(outEv.Text), "rax") {
		t.Fatalf("expected rax in EvalConsole output, got %q", outEv.Text)
	}
	// Wait for the snapshot refresh triggered by the first EvalConsole.
	waitEvent(t, ch, EventStopped, 5*time.Second)

	if err := eng.EvalConsole("set $rax = 0x1234"); err != nil {
		t.Fatalf("EvalConsole(set $rax = 0x1234): %v", err)
	}
	snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if rax, _ := regValue(snap, "RAX"); rax.Value != 0x1234 {
		t.Fatalf("RAX after set = 0x%x, want 0x1234", rax.Value)
	}
}

func TestGDBEngineReadMemoryRangeGaps(t *testing.T) {
	eng, br := gdbFixture(t, "")
	_, _ = startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	ef, err := elf.Open(br.BinaryPath)
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
	var base uint64
	for _, p := range ef.Progs {
		if p.Type == elf.PT_LOAD && p.Off == 0 {
			base = p.Vaddr
			break
		}
	}
	_ = ef.Close()
	if base == 0 {
		t.Fatal("could not determine ELF load base")
	}

	reg, err := eng.ReadMemoryRange(base-16, 32)
	if err != nil {
		t.Fatalf("ReadMemoryRange(base-16, 32): %v", err)
	}
	for i := range 16 {
		if reg.Valid[i] {
			t.Fatalf("expected unmapped byte at offset %d to be invalid", i)
		}
	}
	for i := 16; i < 32; i++ {
		if !reg.Valid[i] {
			t.Fatalf("expected mapped byte at offset %d to be valid", i)
		}
	}
	if string(reg.Data[16:20]) != "\x7fELF" {
		t.Fatalf("mapped header = %x, want 7f454c46", reg.Data[16:20])
	}

	zeroReg, err := eng.ReadMemoryRange(0, 16)
	if err != nil {
		t.Fatalf("ReadMemoryRange(0, 16) returned error: %v", err)
	}
	for i, v := range zeroReg.Valid {
		if v {
			t.Fatalf("zero page byte %d unexpectedly valid", i)
		}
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
		if err := eng.StepInstruction(); err != nil {
			t.Fatalf("StepInstruction: %v", err)
		}
		return waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	}
	step()         // after xor -> cmp
	atJe := step() // after cmp -> je target
	if atJe.Branch == nil || atJe.Branch.Mnemonic != "je" || !atJe.Branch.Taken || atJe.Branch.FlagState != "ZF=1" {
		t.Fatalf("at je target Branch = %+v, want je Taken ZF=1", atJe.Branch)
	}
	atCall := step() // after je -> call helper
	preCallRSP := atCall.RSP
	inHelper := step() // after call -> helper
	if len(inHelper.Stack) == 0 || !strings.HasPrefix(inHelper.Stack[0].Symbol, "target+") {
		t.Fatalf("expected stack[0].Symbol starting with target+, got %+v", inHelper.Stack)
	}
	rspEntry, ok := regValue(inHelper, "RSP")
	if !ok || !rspEntry.Changed || rspEntry.PrevValue != preCallRSP {
		t.Fatalf("RSP PrevValue = 0x%x (Changed=%v), want 0x%x (true)", rspEntry.PrevValue, rspEntry.Changed, preCallRSP)
	}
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
		if err := eng.StepInstruction(); err != nil {
			t.Fatalf("StepInstruction: %v", err)
		}
		snap = waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	}

	var sawStack, sawBinary bool
	for _, m := range snap.VMMap {
		sawStack = sawStack || m.Path == "[stack]"
		sawBinary = sawBinary || strings.HasSuffix(m.Path, filepath.Base(br.BinaryPath))
	}
	if !sawStack || !sawBinary {
		t.Fatalf("VMMap stack=%v binary=%v, want both: %+v", sawStack, sawBinary, snap.VMMap)
	}
	if len(snap.Stack) < 3 {
		t.Fatalf("Stack has %d slots, want at least 3", len(snap.Stack))
	}
	top := snap.Stack[0]
	if top.Class != "data" {
		t.Fatalf("top slot class = %q, want data: %+v", top.Class, top)
	}
	if len(top.Chain) == 0 || top.Chain[len(top.Chain)-1].ASCII != "hello" {
		t.Fatalf("top slot chain = %+v, want a hop previewing %q", top.Chain, "hello")
	}
	if argc := snap.Stack[1]; argc.Value != 1 || argc.Class != "" || len(argc.Chain) != 0 {
		t.Fatalf("argc slot = %+v, want plain integer 1", argc)
	}
	if argv0 := snap.Stack[2]; argv0.Class != "stack" || len(argv0.Chain) == 0 || !strings.HasPrefix(argv0.Chain[0].ASCII, "/") {
		t.Fatalf("argv[0] slot = %+v, want a stack pointer previewing the program path", argv0)
	}
}

func TestGDBEngineSetDisassemblyFlavorPreservesDelta(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	// Step twice: first is xor rax,rax (already 0), second is mov rcx,5.
	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("StepInstruction 1: %v", err)
	}
	waitEvent(t, ch, EventStopped, 5*time.Second)
	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("StepInstruction 2: %v", err)
	}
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
	if changedName == "" {
		t.Fatalf("expected at least one changed non-RIP register after step, got %+v", afterStep.Registers)
	}

	if err := eng.SetDisassemblyFlavor("intel"); err != nil {
		t.Fatalf("SetDisassemblyFlavor(intel): %v", err)
	}
	refreshed := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if refreshed.StopReason != "refresh" {
		t.Fatalf("StopReason = %q, want refresh", refreshed.StopReason)
	}
	got, ok := regValue(refreshed, changedName)
	if !ok || !got.Changed || got.PrevValue != prevVal || got.Value != curVal {
		t.Fatalf("after flavor toggle %s = %+v, want Value=0x%x PrevValue=0x%x Changed=true", changedName, got, curVal, prevVal)
	}
}

func TestGDBEngineEvalConsoleContinue(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})

	if err := eng.EvalConsole("continue"); err != nil {
		t.Fatalf("EvalConsole(continue): %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 15 {
		t.Fatalf("exit code = %d, want 15", ev.ExitCode)
	}
	waitClosed(t, ch, 5*time.Second)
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
	if err := eng.WriteRegister("rdi", 42); err != nil {
		t.Fatalf("WriteRegister(rdi, 42): %v", err)
	}
	afterReg := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	rdi, ok := regValue(afterReg, "RDI")
	if !ok || rdi.Value != 42 || !rdi.Changed {
		t.Fatalf("after WriteRegister RDI = %+v (ok=%v), want 42 changed=true", rdi, ok)
	}

	// 2. ToggleFlag flips ZF.
	var zfBefore bool
	for _, f := range afterReg.Flags {
		if f.Name == "ZF" {
			zfBefore = f.Set
		}
	}
	if err := eng.ToggleFlag("ZF"); err != nil {
		t.Fatalf("ToggleFlag(ZF): %v", err)
	}
	afterFlag := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var zfAfter, zfChanged bool
	for _, f := range afterFlag.Flags {
		if f.Name == "ZF" {
			zfAfter = f.Set
			zfChanged = f.Changed
		}
	}
	if zfAfter == zfBefore || !zfChanged {
		t.Fatalf("after ToggleFlag ZF = %v (changed=%v), want %v changed=true", zfAfter, zfChanged, !zfBefore)
	}

	// 3. WriteMemory modifies data byte read back by ReadMemory.
	bufAddr, err := eng.EvalAddress("val")
	if err != nil {
		t.Fatalf("EvalAddress(val): %v", err)
	}
	if err := eng.WriteMemory(bufAddr, []byte{0x33}); err != nil {
		t.Fatalf("WriteMemory: %v", err)
	}
	afterMem := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if afterMem.StopReason != "refresh" {
		t.Fatalf("WriteMemory republish StopReason = %q, want refresh", afterMem.StopReason)
	}
	var zfAfterMemChanged bool
	for _, f := range afterMem.Flags {
		if f.Name == "ZF" {
			zfAfterMemChanged = f.Changed
		}
	}
	if !zfAfterMemChanged {
		t.Fatalf("WriteMemory cleared previous ZF Changed highlight: %+v", afterMem.Flags)
	}
	gotMem, err := eng.ReadMemory(bufAddr, 1)
	if err != nil || len(gotMem) != 1 || gotMem[0] != 0x33 {
		t.Fatalf("ReadMemory after WriteMemory = %x (err=%v), want [33]", gotMem, err)
	}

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
		if fErr != nil {
			t.Fatalf("concurrent ToggleFlag: %v", fErr)
		}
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
	if cfAfter == cfBefore || zfAfter2 == zfBefore2 {
		t.Fatalf("concurrent ToggleFlag lost an update: CF %v->%v ZF %v->%v", cfBefore, cfAfter, zfBefore2, zfAfter2)
	}

	// 4. SetNextInstruction rejects mid-instruction target without moving PC.
	if err := eng.SetNextInstruction(entry.RIP + 1); !errors.Is(err, ErrMidInstruction) {
		t.Fatalf("SetNextInstruction(entry+1) err = %v, want ErrMidInstruction", err)
	}

	// 5. SetNextInstruction to exit_here jumps $pc, refreshes Line, clears stale signal/crash, and exits with patched byte 0x33.
	exitAddr, err := eng.EvalAddress("exit_here")
	if err != nil {
		t.Fatalf("EvalAddress(exit_here): %v", err)
	}
	if err := eng.SetNextInstruction(exitAddr); err != nil {
		t.Fatalf("SetNextInstruction(exit_here): %v", err)
	}
	afterJump := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if afterJump.RIP != exitAddr {
		t.Fatalf("after SetNextInstruction RIP = 0x%x, want 0x%x", afterJump.RIP, exitAddr)
	}
	if afterJump.Line == entry.Line || afterJump.Line == 0 {
		t.Fatalf("after SetNextInstruction Line = %d (entry=%d), want exit_here line", afterJump.Line, entry.Line)
	}
	if afterJump.Signal != "" || afterJump.Crash != nil || afterJump.Syscall != nil {
		t.Fatalf("after SetNextInstruction stale context: signal=%q crash=%+v syscall=%+v", afterJump.Signal, afterJump.Crash, afterJump.Syscall)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 0x33 {
		t.Fatalf("exit code = 0x%x, want 0x33", ev.ExitCode)
	}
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

	if err := eng.StepInstruction(); err != nil {
		t.Fatalf("StepInstruction: %v", err)
	}
	afterLoad := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var xmm0 *SIMDRegister
	for i := range afterLoad.SIMD {
		if strings.HasSuffix(afterLoad.SIMD[i].Name, "MM0") {
			xmm0 = &afterLoad.SIMD[i]
			break
		}
	}
	if xmm0 == nil {
		t.Fatalf("expected XMM0/YMM0/ZMM0 in snap.SIMD, got %d entries", len(afterLoad.SIMD))
	}
	lanes := DecodeSIMDLanes(xmm0.Bytes, SIMDFmtF32)
	if len(lanes) < 4 || lanes[0] != "1" || lanes[1] != "-2.5" || lanes[2] != "3" {
		t.Fatalf("decoded %s f32 lanes = %v, want [1 -2.5 3 ...]", xmm0.Name, lanes)
	}

	if err := eng.WriteSIMDLane(xmm0.Name, string(SIMDFmtF32), 0, "2.5"); err != nil {
		t.Fatalf("WriteSIMDLane: %v", err)
	}
	afterEdit := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	var edited *SIMDRegister
	for i := range afterEdit.SIMD {
		if afterEdit.SIMD[i].Name == xmm0.Name {
			edited = &afterEdit.SIMD[i]
			break
		}
	}
	if edited == nil || !edited.Changed {
		t.Fatalf("expected %s Changed=true after WriteSIMDLane, got %+v", xmm0.Name, edited)
	}
	editedLanes := DecodeSIMDLanes(edited.Bytes, SIMDFmtF32)
	if len(editedLanes) == 0 || editedLanes[0] != "2.5" {
		t.Fatalf("after WriteSIMDLane %s lane 0 = %v, want 2.5", xmm0.Name, editedLanes)
	}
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
		if err != nil {
			t.Fatalf("AddWatchpoint(%s): %v", name, err)
		}
		wps = append(wps, wp)
	}
	if _, err := eng.AddWatchpoint(WatchpointSpec{Expr: "v4", Width: 8, Kind: WatchWrite}); !errors.Is(err, ErrWatchpointLimit) {
		t.Fatalf("5th AddWatchpoint err = %v, want ErrWatchpointLimit", err)
	}

	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	hit := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if hit.StopReason != "watchpoint-trigger" {
		t.Fatalf("StopReason = %q, want watchpoint-trigger", hit.StopReason)
	}

	if err := eng.RemoveWatchpoint(wps[0].ID); err != nil {
		t.Fatalf("RemoveWatchpoint(v0): %v", err)
	}
	if _, err := eng.AddWatchpoint(WatchpointSpec{Expr: "v4", Width: 8, Kind: WatchWrite}); err != nil {
		t.Fatalf("AddWatchpoint(v4) after removing v0: %v", err)
	}
	if got := len(eng.Watchpoints()); got != 4 {
		t.Fatalf("len(Watchpoints) = %d, want 4", got)
	}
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
	if err := eng.SetSyscallCatch(true); err != nil {
		t.Fatalf("SetSyscallCatch(true): %v", err)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue 1: %v", err)
	}
	entryStop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if entryStop.Syscall == nil || entryStop.Syscall.Phase != "entry" || entryStop.Syscall.Number != 39 {
		t.Fatalf("entry syscall = %+v, want entry 39 (getpid)", entryStop.Syscall)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue 2: %v", err)
	}
	retStop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if retStop.Syscall == nil || retStop.Syscall.Phase != "return" || retStop.Syscall.Number != 39 || retStop.Syscall.RetVal <= 0 || retStop.Syscall.Errno != "" {
		t.Fatalf("return syscall = %+v, want return 39 RetVal>0 Errno=\"\"", retStop.Syscall)
	}
	if err := eng.SetSyscallCatch(false); err != nil {
		t.Fatalf("SetSyscallCatch(false): %v", err)
	}

	// One-shot ContinueUntilSyscall stops on next syscall (exit=60) without staying armed.
	if err := eng.ContinueUntilSyscall(); err != nil {
		t.Fatalf("ContinueUntilSyscall: %v", err)
	}
	exitSys := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if exitSys.Syscall == nil || exitSys.Syscall.Number != 60 {
		t.Fatalf("one-shot syscall = %+v, want 60 (exit)", exitSys.Syscall)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue to exit: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", ev.ExitCode)
	}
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
	if err != nil {
		t.Fatalf("EvalAddress(_start): %v", err)
	}
	if err := eng.ContinueUntilCall(); err != nil {
		t.Fatalf("ContinueUntilCall: %v", err)
	}
	stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	if stop.RIP != callAddr+2 { // after two 1-byte NOPs
		t.Fatalf("stopped RIP = 0x%x, want 0x%x (call helper)", stop.RIP, callAddr+2)
	}
	sess := eng.currentSession()
	sess.bpMu.Lock()
	remaining := len(sess.tempCallBPs)
	sess.bpMu.Unlock()
	if remaining != 0 {
		t.Fatalf("remaining tempCallBPs = %d, want 0", remaining)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	if ev := waitEvent(t, ch, EventExited, 5*time.Second); ev.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", ev.ExitCode)
	}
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
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		if stop.Crash == nil || stop.Crash.Signal != "SIGSEGV" || stop.Crash.CodeName != "SEGV_MAPERR" || stop.Crash.FaultAddr != 0 {
			t.Fatalf("Crash = %+v, want SIGSEGV SEGV_MAPERR FaultAddr=0", stop.Crash)
		}
		if stop.Crash.Summary == "" || stop.Crash.Hint == "" {
			t.Fatalf("expected Summary and Hint, got %+v", stop.Crash)
		}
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
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		if stop.Crash == nil || stop.Crash.CodeName != "SI_KERNEL" || !strings.Contains(stop.Crash.Hint, "multiple of 16") {
			t.Fatalf("Crash = %+v, want SI_KERNEL with an alignment hint", stop.Crash)
		}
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
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		if stop.Crash == nil || stop.Crash.Signal != "SIGFPE" || stop.Crash.CodeName != "FPE_INTDIV" {
			t.Fatalf("Crash = %+v, want SIGFPE FPE_INTDIV", stop.Crash)
		}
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
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		stop := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
		if stop.Crash == nil || stop.Crash.Signal != "SIGSEGV" || stop.Crash.CodeName != "SEGV_ACCERR" {
			t.Fatalf("Crash = %+v, want SIGSEGV SEGV_ACCERR", stop.Crash)
		}
		if !strings.Contains(stop.Crash.Mapping, "r--p") && !strings.Contains(stop.Crash.Summary, "r") {
			t.Fatalf("expected read-only mapping perms in %+v", stop.Crash)
		}
	})
}

// stepWait runs one exec command and returns the stop it produces.
func stepWait(t *testing.T, ch <-chan Event, exec func() error) Snapshot {
	t.Helper()
	if err := exec(); err != nil {
		t.Fatalf("exec command: %v", err)
	}
	return waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
}

func raxOf(t *testing.T, snap Snapshot) uint64 {
	t.Helper()
	r, ok := regValue(snap, "RAX")
	if !ok {
		t.Fatal("RAX missing from snapshot")
	}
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

	if err := eng.ReverseStepInstruction(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("ReverseStepInstruction before recording = %v, want ErrNoHistory", err)
	}
	if err := eng.SetRecording(true); err != nil {
		t.Fatalf("SetRecording(true): %v", err)
	}
	if st := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot; st.Record.Mode != RecordFull {
		t.Fatalf("Record.Mode after SetRecording = %v, want full", st.Record.Mode)
	}

	var afterRet Snapshot
	for range 4 { // mov, call, add, ret
		afterRet = stepWait(t, ch, eng.StepInstruction)
	}
	if got := raxOf(t, afterRet); got != 41 {
		t.Fatalf("RAX after ret = %d, want 41", got)
	}
	if afterRet.Record.Mode != RecordFull || afterRet.Record.Logged < 4 {
		t.Fatalf("Record after 4 steps = %+v, want full with >=4 logged", afterRet.Record)
	}

	stepWait(t, ch, eng.ReverseStepInstruction) // undo ret
	atAdd := stepWait(t, ch, eng.ReverseStepInstruction)
	if got := raxOf(t, atAdd); got != 1 {
		t.Fatalf("RAX after reversing add = %d, want 1", got)
	}

	atStart := stepWait(t, ch, eng.ReverseContinue)
	if atStart.StopReason != "no-history" || !atStart.Record.AtHistoryStart {
		t.Fatalf("ReverseContinue stop = reason %q record %+v, want no-history at history start", atStart.StopReason, atStart.Record)
	}
	if got := raxOf(t, atStart); got != 0 {
		t.Fatalf("RAX at history start = %d, want 0", got)
	}

	// GDB 18.1 steps forward when asked to reverse again at no-history.
	if err := eng.ReverseStepInstruction(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("ReverseStepInstruction at history start = %v, want ErrNoHistory", err)
	}
	if eng.currentSession().running.Load() {
		t.Fatal("refused reverse step left the session running")
	}

	// A forward exec lifts the guard. GDB 18.1 replays the first step after the
	// history start unevenly (it can skip ahead), so only the state machine is
	// asserted here: the session left the start and reverse stepping is allowed.
	forward := stepWait(t, ch, eng.StepInstruction)
	if forward.Record.AtHistoryStart || forward.RIP == atStart.RIP {
		t.Fatalf("forward step stayed at history start: rip 0x%x record %+v", forward.RIP, forward.Record)
	}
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

	if err := eng.SetRecording(true); err != nil {
		t.Fatalf("SetRecording(true): %v", err)
	}
	if st := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot; st.Record.Mode != RecordFull || st.Record.Max != 6 {
		t.Fatalf("Record after enabling = %+v, want full with Max=6", st.Record)
	}

	var degraded Snapshot
	for range 12 {
		snap := stepWait(t, ch, eng.StepInstruction)
		if snap.Record.Mode == RecordReadOnly {
			degraded = snap
			break
		}
	}
	if degraded.Record.Mode != RecordReadOnly {
		t.Fatal("recording never degraded to read-only after exceeding the 6-instruction cap")
	}
	if !strings.Contains(degraded.Record.Message, "Record cap reached (6 instructions)") {
		t.Fatalf("Record.Message = %q, want cap-reached text", degraded.Record.Message)
	}
	if err := eng.ReverseStepInstruction(); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("ReverseStepInstruction in read-only mode = %v, want ErrNoHistory", err)
	}
	next := stepWait(t, ch, eng.StepInstruction) // forward stepping must keep working
	if next.Record.Mode != RecordReadOnly {
		t.Fatalf("Record.Mode after forward step = %v, want readonly", next.Record.Mode)
	}
}

func TestGDBEngineRecordAVXAndUnsupported(t *testing.T) {
	cpu, _ := os.ReadFile("/proc/cpuinfo")
	if !strings.Contains(string(cpu), " avx2") || !strings.Contains(string(cpu), " fma") {
		t.Skip("host CPU lacks AVX2/FMA; VEX instructions would raise SIGILL")
	}
	ymm1 := func(t *testing.T, snap Snapshot) []byte {
		t.Helper()
		for _, r := range snap.SIMD {
			if strings.HasSuffix(r.Name, "MM1") {
				return r.Bytes
			}
		}
		t.Fatal("YMM1 missing from snapshot")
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
		if err := eng.SetRecording(true); err != nil {
			t.Fatalf("SetRecording(true): %v", err)
		}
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
			if !strings.Contains(strings.ToLower(snap.Record.Message), "does not support") {
				t.Fatalf("read-only without GDB's reason: %q", snap.Record.Message)
			}
			return
		}
		if snap.Record.Mode != RecordFull {
			t.Fatalf("Record.Mode after AVX = %v (%q), want full or readonly", snap.Record.Mode, snap.Record.Message)
		}
		if !nonZero(ymm1(t, snap)) {
			t.Fatal("YMM1 still zero after vpbroadcastq")
		}
		stepWait(t, ch, eng.ReverseStepInstruction)        // undo vpbroadcastq
		snap = stepWait(t, ch, eng.ReverseStepInstruction) // undo vmovq
		if nonZero(ymm1(t, snap)) {
			t.Fatalf("YMM1 = %x after reversing vmovq, want all zero", ymm1(t, snap))
		}
	})

	// Single steps look at the instruction about to run: stopping the recording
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
		if err := eng.SetRecording(true); err != nil {
			t.Fatalf("SetRecording(true): %v", err)
		}
		waitEvent(t, ch, EventStopped, 5*time.Second)
		atFMA := stepWait(t, ch, eng.StepInstruction) // nop
		past := stepWait(t, ch, eng.StepInstruction)  // the FMA itself
		if past.RIP <= atFMA.RIP {
			t.Fatalf("RIP after stepping the FMA = 0x%x, want past 0x%x", past.RIP, atFMA.RIP)
		}
		if past.Record.Mode != RecordReadOnly || !strings.Contains(past.Record.Message, "vfmadd213ps") ||
			!strings.Contains(past.Record.Message, "before it ran") {
			t.Fatalf("Record = %v %q, want read-only naming vfmadd213ps and that recording stopped before it ran", past.Record.Mode, past.Record.Message)
		}
		if next := stepWait(t, ch, eng.StepInstruction); next.RIP <= past.RIP {
			t.Fatalf("session did not resume after the FMA: RIP 0x%x", next.RIP)
		}
	})

	// Continue cannot look ahead, so it still meets the instruction inside GDB.
	t.Run("unsupported_fma_via_continue_degrades", func(t *testing.T) {
		const src = `.intel_syntax noprefix
.text
.global _start
_start:
    nop
    vfmadd213ps ymm0, ymm1, ymm2
    nop
`
		eng, br := gdbFixture(t, src)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel"})
		if err := eng.SetRecording(true); err != nil {
			t.Fatalf("SetRecording(true): %v", err)
		}
		waitEvent(t, ch, EventStopped, 5*time.Second)
		before := stepWait(t, ch, eng.StepInstruction) // nop

		// GDB refuses to log the FMA after ^running; the engine must downgrade
		// recording and re-publish the unchanged stop instead of hanging.
		stuck := stepWait(t, ch, eng.Continue)
		if stuck.Record.Mode != RecordReadOnly {
			t.Fatalf("Record.Mode after unsupported insn = %v (%q), want readonly", stuck.Record.Mode, stuck.Record.Message)
		}
		if !strings.Contains(strings.ToLower(stuck.Record.Message), "does not support") {
			t.Fatalf("Record.Message = %q, want unsupported-instruction text", stuck.Record.Message)
		}
		if stuck.RIP != before.RIP {
			t.Fatalf("RIP after refused FMA = 0x%x, want unchanged 0x%x", stuck.RIP, before.RIP)
		}
		// GDB 16–18 leave the thread flagged running after the refusal, so the
		// session cannot resume and the engine says so; GDB 12–15 stay usable and
		// the forward step executes the FMA unrecorded.
		err := eng.StepInstruction()
		if errors.Is(err, ErrRecordUnsupported) {
			if err := eng.ReverseStepInstruction(); !errors.Is(err, ErrRecordUnsupported) {
				t.Fatalf("ReverseStepInstruction on wedged session = %v, want ErrRecordUnsupported", err)
			}
			if err := eng.SetRecording(true); !errors.Is(err, ErrRecordUnsupported) {
				t.Fatalf("SetRecording(true) on wedged session = %v, want ErrRecordUnsupported", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("StepInstruction after refused FMA: %v", err)
		}
		after := waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
		if after.RIP == stuck.RIP {
			t.Fatalf("forward step stayed at RIP 0x%x after downgrade", after.RIP)
		}
	})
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
	if err := eng.SetRecording(true); err != nil {
		t.Fatalf("SetRecording(true): %v", err)
	}
	waitEvent(t, ch, EventStopped, 5*time.Second)

	fwd := stepWait(t, ch, eng.StepInstruction)
	if !strings.Contains(fwd.PreviousInsn, "mov") || !strings.Contains(fwd.CurrentInsn, "add") {
		t.Fatalf("forward step Previous/Current = %q / %q, want mov / add", fwd.PreviousInsn, fwd.CurrentInsn)
	}
	stepWait(t, ch, eng.StepInstruction)

	back := stepWait(t, ch, eng.ReverseStepInstruction)
	if back.PreviousInsn != "" {
		t.Fatalf("reverse step PreviousInsn = %q, want empty (the delta runs backward)", back.PreviousInsn)
	}
	atStart := stepWait(t, ch, eng.ReverseContinue)
	if atStart.PreviousInsn != "" || !atStart.Record.AtHistoryStart {
		t.Fatalf("reverse continue = previous %q record %+v, want empty previous at history start", atStart.PreviousInsn, atStart.Record)
	}

	// A console-driven forward step is not a tracked exec, yet it must still
	// lift the history-start guard and must not be attributed to one insn.
	console := stepWait(t, ch, func() error { return eng.EvalConsole("stepi") })
	if console.PreviousInsn != "" || console.Record.AtHistoryStart {
		t.Fatalf("console stepi = previous %q record %+v, want empty previous and a lifted history-start guard", console.PreviousInsn, console.Record)
	}
	stepWait(t, ch, eng.ReverseStepInstruction) // fails with ErrNoHistory while the guard is stale

	// A manual flag edit after a single step must not blame the unexecuted
	// instruction currently at RIP for the flag change.
	stepWait(t, ch, eng.StepInstruction)
	if err := eng.ToggleFlag("ZF"); err != nil {
		t.Fatalf("ToggleFlag(ZF): %v", err)
	}
	edited := waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot
	if edited.PreviousInsn != "" || len(edited.FlagReasons) != 0 {
		t.Fatalf("ToggleFlag after StepInstruction = PreviousInsn %q FlagReasons %+v, want both empty", edited.PreviousInsn, edited.FlagReasons)
	}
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
			if snap := step(); len(snap.ABI.Violations) != 0 || !snap.ABI.Checked {
				t.Fatalf("stop after %s: ABI = %+v, want checked and clean", what, snap.ABI)
			}
		}
		snap := step() // ret
		if len(snap.ABI.Violations) != 1 {
			t.Fatalf("after clobber returns: ABI = %+v, want one violation", snap.ABI)
		}
		v := snap.ABI.Violations[0]
		if v.Kind != ABIClobber || v.Register != "rbx" || v.Before != 1 || v.After != 0x99 {
			t.Fatalf("violation = %+v, want rbx 1 -> 0x99", v)
		}

		// A balanced callee under next.
		snap = next() // call clean
		if !snap.ABI.Checked || len(snap.ABI.Violations) != 0 {
			t.Fatalf("next over clean call: ABI = %+v, want checked and clean", snap.ABI)
		}
		// GDB's nexti on a frameless `sub rsp` runs to exit (it mistakes the new
		// rsp for a call), so use stepi here.
		step()        // sub rsp, 8
		snap = next() // misaligned call clean
		if len(snap.ABI.Violations) != 1 || snap.ABI.Violations[0].Kind != ABIMisalignedCall || snap.ABI.Violations[0].RSP%16 != 8 {
			t.Fatalf("next over misaligned call: ABI = %+v, want one ABIMisalignedCall with rsp%%16 == 8", snap.ABI)
		}
	})

	t.Run("continue_pauses_checks", func(t *testing.T) {
		eng, br := gdbFixture(t, abiCheckerSource)
		ch, _ := startSession(t, eng, LaunchSpec{
			BinaryPath:  br.BinaryPath,
			Syntax:      "intel",
			Breakpoints: []Breakpoint{{File: br.SourcePath, Line: 19}}, // inside clean
		})
		snap := stepWait(t, ch, eng.Continue)
		if snap.ABI.Checked || !strings.Contains(snap.ABI.Reason, "Continue") {
			t.Fatalf("ABI after Continue = %+v, want unchecked with a Continue reason", snap.ABI)
		}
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
	if !ok {
		t.Fatalf("%s missing from snapshot", name)
	}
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
			if !ok {
				t.Fatal("event channel closed before EventExited")
			}
			switch ev.Kind {
			case EventOutput:
				b.WriteString(ev.Text)
			case EventStopped:
				stops++
			case EventExited:
				return b.String(), stops
			}
		case <-deadline:
			t.Fatalf("timed out waiting for EventExited; output so far: %q", b.String())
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
		if snap.Line != 8 || regOf(t, snap, "RCX") != 2 {
			t.Fatalf("stop line=%d rcx=%d, want line 8 rcx 2", snap.Line, regOf(t, snap, "RCX"))
		}
	})

	t.Run("ignore count", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 9, IgnoreCount: 1})
		snap := stepWait(t, ch, eng.Continue)
		if snap.Line != 9 || raxOf(t, snap) != 5 {
			t.Fatalf("stop line=%d rax=%d, want line 9 rax 5", snap.Line, raxOf(t, snap))
		}
	})

	t.Run("disabled", func(t *testing.T) {
		eng, ch, entry, _ := launch(t, Breakpoint{Line: 8, Disabled: true})
		if len(entry.BreakpointAddrs) != 0 {
			t.Fatalf("entry BreakpointAddrs = %v, want none for a disabled breakpoint", entry.BreakpointAddrs)
		}
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		if _, stops := drainUntilExit(t, ch); stops != 0 {
			t.Fatalf("stopped %d times, want a straight run to exit", stops)
		}
	})

	t.Run("logpoint", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 10, LogMessage: "rax={$rax} rcx={$rcx:d}"})
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		out, stops := drainUntilExit(t, ch)
		for _, want := range []string{"rax=0x3 rcx=2", "rax=0x5 rcx=1", "rax=0x6 rcx=0"} {
			if !strings.Contains(out, want) {
				t.Errorf("output %q lacks %q", out, want)
			}
		}
		if stops != 0 {
			t.Errorf("logpoint stopped the program %d times", stops)
		}
	})

	t.Run("leading dash logpoint", func(t *testing.T) {
		eng, ch, _, _ := launch(t, Breakpoint{Line: 10, LogMessage: "-rax={$rax}"})
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		out, stops := drainUntilExit(t, ch)
		if !strings.Contains(out, "-rax=0x3") {
			t.Errorf("output %q lacks %q", out, "-rax=0x3")
		}
		if stops != 0 {
			t.Errorf("logpoint stopped the program %d times", stops)
		}
	})

	t.Run("live condition change", func(t *testing.T) {
		eng, ch, _, br := launch(t, Breakpoint{Line: 8, Condition: "$rcx == 2"})
		if snap := stepWait(t, ch, eng.Continue); regOf(t, snap, "RCX") != 2 {
			t.Fatalf("first stop rcx = %d, want 2", regOf(t, snap, "RCX"))
		}
		if err := eng.SetBreakpoints([]Breakpoint{{File: br.SourcePath, Line: 8, Condition: "$rcx == 1"}}); err != nil {
			t.Fatalf("SetBreakpoints: %v", err)
		}
		if snap := stepWait(t, ch, eng.Continue); regOf(t, snap, "RCX") != 1 {
			t.Fatalf("second stop rcx = %d, want 1", regOf(t, snap, "RCX"))
		}
	})

	t.Run("bad condition reported and others applied", func(t *testing.T) {
		eng, ch, _, br := launch(t)
		err := eng.SetBreakpoints([]Breakpoint{
			{File: br.SourcePath, Line: 8, Condition: "$rcx =="},
			{File: br.SourcePath, Line: 9},
		})
		if err == nil || !strings.Contains(err.Error(), br.SourcePath+":8") {
			t.Fatalf("SetBreakpoints error = %v, want one naming %s:8", err, br.SourcePath)
		}
		if snap := stepWait(t, ch, eng.Continue); snap.Line != 9 {
			t.Fatalf("stopped at line %d, want the valid breakpoint on line 9", snap.Line)
		}
	})
}

func TestGDBEngineLogpointFailurePauses(t *testing.T) {
	eng, br := gdbFixture(t, bpPipelineSource)
	ch, _ := startSession(t, eng, LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Syntax:      "intel",
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: 9, LogMessage: "{nosuch}"}},
	})
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	sawFailure := false
	deadline := time.After(5 * time.Second)
	var stop Snapshot
wait:
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("event channel closed")
			}
			if ev.Kind == EventOutput && strings.Contains(ev.Text, "logpoint failed") {
				sawFailure = true
			}
			if ev.Kind == EventStopped {
				stop = ev.Snapshot
				break wait
			}
		case <-deadline:
			t.Fatalf("no stop within 5s (saw failure line: %v)", sawFailure)
		}
	}
	if stop.StopReason != "logpoint-error" || stop.Line != 9 {
		t.Fatalf("stop reason=%q line=%d, want logpoint-error at line 9", stop.StopReason, stop.Line)
	}
	if !sawFailure {
		t.Error("no \"logpoint failed\" output before the stop")
	}
	if err := eng.SetBreakpoints(nil); err != nil {
		t.Fatalf("SetBreakpoints(nil): %v", err)
	}
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue after the failed logpoint: %v", err)
	}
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
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	sawLogpointFailure := false
	deadline := time.After(5 * time.Second)
	var stop Snapshot
wait:
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("event channel closed")
			}
			if ev.Kind == EventOutput && strings.Contains(ev.Text, "logpoint failed") {
				sawLogpointFailure = true
			}
			if ev.Kind == EventStopped {
				stop = ev.Snapshot
				break wait
			}
		case <-deadline:
			t.Fatalf("no stop within 5s")
		}
	}
	if stop.Line != 8 || stop.StopReason != "breakpoint-hit" {
		t.Fatalf("stop line=%d reason=%q, want line 8 breakpoint-hit", stop.Line, stop.StopReason)
	}
	if sawLogpointFailure {
		t.Fatal("conditional breakpoint error was misclassified as logpoint failure")
	}
}

// A replay server that exits before listening (an unusable trace, rr's Zen
// check) must fail Start at once with everything it said.
func TestGDBReplayServerExitReportsStderr(t *testing.T) {
	eng, br := gdbFixture(t, "")
	trace := t.TempDir()
	if err := os.WriteFile(filepath.Join(trace, "version"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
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
			if err := os.WriteFile(filepath.Join(bin, "rr"), []byte(script+"exit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			began := time.Now()
			_, err := eng.Start(ctx, LaunchSpec{BinaryPath: br.BinaryPath, ReplayTrace: trace})
			if took := time.Since(began); took > 10*time.Second {
				t.Errorf("Start took %v", took)
			}
			if err == nil {
				t.Fatal("Start succeeded")
			}
			for _, l := range lines {
				if !strings.Contains(err.Error(), l) {
					t.Errorf("error %q lacks %q", err, l)
				}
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
	if len(fp) != 3 {
		t.Fatalf("entry FPControl = %v", fp)
	}
	for i, want := range []uint64{0x1f80, 0x37f, 0} {
		if fp[i].Value != want || fp[i].Changed {
			t.Errorf("entry %s = 0x%x changed=%v, want 0x%x unchanged", fp[i].Name, fp[i].Value, fp[i].Changed, want)
		}
	}
	for _, r := range entry.Registers {
		if r.Name == "MXCSR" || r.Name == "FCTRL" || r.Name == "FSTAT" {
			t.Errorf("%s leaked into the general register list", r.Name)
		}
	}

	step := func() []ControlRegister {
		if err := eng.StepInstruction(); err != nil {
			t.Fatalf("StepInstruction: %v", err)
		}
		return waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.FPControl
	}
	field := func(r ControlRegister, name string) ControlField {
		i := slices.IndexFunc(r.Fields, func(f ControlField) bool { return f.Name == name })
		return r.Fields[i]
	}

	fp = step() // fldz
	if top := field(fp[2], "TOP"); !fp[2].Changed || !top.Changed || top.Text != "7" {
		t.Errorf("after fldz FSW = %+v", fp[2])
	}
	if fp[0].Changed || fp[1].Changed {
		t.Errorf("after fldz MXCSR changed=%v FCW changed=%v, want neither", fp[0].Changed, fp[1].Changed)
	}

	fp = step() // ldmxcsr
	if rc := field(fp[0], "RC"); !fp[0].Changed || !rc.Changed || rc.Text != "up" {
		t.Errorf("after ldmxcsr MXCSR = %+v", fp[0])
	}
}

func TestGDBEngineStopNamesItsBreakpoint(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $0, %rax\n1:  inc %rax\n    nop\n    cmp $3, %rax\n    jl 1b\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	bp := Breakpoint{File: br.SourcePath, Line: 5, Condition: "$rax == 2"}
	ch, entry := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Breakpoints: []Breakpoint{bp}})
	if entry.Breakpoint != nil {
		t.Errorf("entry stop names %+v", *entry.Breakpoint)
	}
	hit := stepWait(t, ch, eng.Continue)
	if hit.Breakpoint == nil || *hit.Breakpoint != bp || raxOf(t, hit) != 2 {
		t.Fatalf("stop names %+v, want %+v", hit.Breakpoint, bp)
	}
	if step := stepWait(t, ch, eng.StepInstruction); step.Breakpoint != nil {
		t.Errorf("step names %+v", *step.Breakpoint)
	}
	if err := eng.Continue(); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, ch, EventExited, 5*time.Second)
}

// The breakpoint an ASSERT annotation becomes stops only when the expression
// is false, and an expression GDB cannot resolve is refused on every sync.
func TestGDBEngineAssertAnnotationShape(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $1, %rax\n    nop\n    mov $5, %rax\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	bad := Breakpoint{File: br.SourcePath, Line: 4, Condition: "!(that rax is positive)"}
	for range 2 {
		err := eng.SetBreakpoints([]Breakpoint{bad})
		if want := br.SourcePath + ":4: "; err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Fatalf("SetBreakpoints = %v, want prefix %q", err, want)
		}
	}
	holds := Breakpoint{File: br.SourcePath, Line: 4, Condition: "!($rax == 1)"}
	fails := Breakpoint{File: br.SourcePath, Line: 6, Condition: "!($rax == 1)"}
	if err := eng.SetBreakpoints([]Breakpoint{holds, fails}); err != nil {
		t.Fatal(err)
	}
	hit := stepWait(t, ch, eng.Continue)
	if hit.Line != 6 || hit.Breakpoint == nil || *hit.Breakpoint != fails {
		t.Fatalf("stopped at line %d naming %+v, want %+v", hit.Line, hit.Breakpoint, fails)
	}
}

// Two comment-only annotations bind to one address: the LOG must print without
// resuming past the failed ASSERT.
func TestGDBEngineAssertSharesAddressWithLog(t *testing.T) {
	eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $5, %rax\n# log\n# assert\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n")
	log := Breakpoint{File: br.SourcePath, Line: 4, LogMessage: "seen {$rax}"}
	fails := Breakpoint{File: br.SourcePath, Line: 5, Condition: "!($rax == 1)"}
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	if err := eng.SetBreakpoints([]Breakpoint{log, fails}); err != nil {
		t.Fatal(err)
	}
	hit := stepWait(t, ch, eng.Continue)
	if hit.Line != 6 || hit.Breakpoint == nil || *hit.Breakpoint != fails {
		t.Fatalf("stopped at line %d naming %+v, want %+v", hit.Line, hit.Breakpoint, fails)
	}
}

// A failed ASSERT stays reported when the instruction before it triggers a
// watchpoint, whichever of the two was set first.
func TestGDBEngineAssertSharesStopWithWatchpoint(t *testing.T) {
	for _, watchFirst := range []bool{true, false} {
		eng, br := gdbFixture(t, ".global _start\n_start:\n    mov $1, %rax\n    mov %rax, c(%rip)\n    nop\n    mov $60, %eax\n    xor %edi, %edi\n    syscall\n.bss\nc: .quad 0\n")
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
		fails := Breakpoint{File: br.SourcePath, Line: 5, Condition: "!($rax == 2)"}
		watch := func() {
			if _, err := eng.AddWatchpoint(WatchpointSpec{Expr: "c", Width: 8, Kind: WatchWrite}); err != nil {
				t.Fatal(err)
			}
		}
		if watchFirst {
			watch()
		}
		if err := eng.SetBreakpoints([]Breakpoint{fails}); err != nil {
			t.Fatal(err)
		}
		if !watchFirst {
			watch()
		}
		hit := stepWait(t, ch, eng.Continue)
		if hit.Line != 5 || hit.Breakpoint == nil || *hit.Breakpoint != fails {
			t.Errorf("watch first %v: line %d reason %s names %+v", watchFirst, hit.Line, hit.StopReason, hit.Breakpoint)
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
	if got, err := eng.EvalAddress("(long)$rsp % 16"); err != nil || got != 0 {
		t.Fatalf("EvalAddress((long)$rsp %% 16) = %d, %v; want 0, nil", got, err)
	}
	stepWait(t, ch, eng.StepInstruction)
	if got, err := eng.EvalAddress("$rax == 42"); err != nil || got != 1 {
		t.Fatalf("EvalAddress($rax == 42) = %d, %v; want 1, nil", got, err)
	}
	if got, err := eng.EvalAddress("$rax == 7"); err != nil || got != 0 {
		t.Fatalf("EvalAddress($rax == 7) = %d, %v; want 0, nil", got, err)
	}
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
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"as", "--64", "-o", obj, srcPath},
		append([]string{"ld", "-o", bin, obj}, ldArgs...),
	} {
		if out, err := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	ef, err := elf.Open(bin)
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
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
		if !snap.LoadBiasKnown || snap.LoadBias != 0 {
			t.Fatalf("load bias = 0x%x known %v, want 0, true", snap.LoadBias, snap.LoadBiasKnown)
		}
		if err := eng.SetAddressBreakpoints([]uint64{target + 3}); !errors.Is(err, ErrMidInstruction) {
			t.Fatalf("mid-instruction breakpoint = %v, want ErrMidInstruction", err)
		}
		if err := eng.SetAddressBreakpoints([]uint64{target}); err != nil {
			t.Fatalf("SetAddressBreakpoints(0x%x): %v", target, err)
		}
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		if got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP; got != target {
			t.Fatalf("stopped at 0x%x, want the breakpoint at 0x%x", got, target)
		}
	})

	t.Run("nil InsnStart", func(t *testing.T) {
		eng := gdbEngine(t)
		startSession(t, eng, LaunchSpec{BinaryPath: bin})
		if err := eng.SetAddressBreakpoints([]uint64{target}); !errors.Is(err, ErrMidInstruction) {
			t.Fatalf("breakpoint without InsnStart = %v, want ErrMidInstruction", err)
		}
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
			if err := eng.StepInstruction(); err != nil {
				t.Fatalf("StepInstruction: %v", err)
			}
			waitEvent(t, ch, EventStopped, 5*time.Second)
			// The entry stop's disassembly would vouch for the address by itself.
			s := eng.currentSession()
			s.gatherMu.Lock()
			clear(s.knownInsns)
			s.gatherMu.Unlock()
			if err := eng.RunToAddress(entry); err != nil {
				t.Fatalf("RunToAddress(entry 0x%x): %v", entry, err)
			}
			if got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP; got != entry {
				t.Fatalf("stopped at 0x%x, want entry 0x%x", got, entry)
			}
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
		if !snap.LoadBiasKnown || snap.LoadBias == 0 || snap.RIP-snap.LoadBias != entry {
			t.Fatalf("RIP 0x%x - bias 0x%x (known %v), want entry 0x%x", snap.RIP, snap.LoadBias, snap.LoadBiasKnown, entry)
		}
	})

	// starti stops in the loader here, so only the auxiliary vector can tell
	// where the program landed.
	t.Run("dynamic", func(t *testing.T) {
		bin, entry := ldFixture(t, src, "-pie", "--dynamic-linker", systemLoader(t), "-s")
		eng := gdbEngine(t)
		ch, snap := startSession(t, eng, LaunchSpec{BinaryPath: bin})
		if !snap.LoadBiasKnown || snap.LoadBias == 0 {
			t.Fatalf("load bias = 0x%x known %v, want a relocation", snap.LoadBias, snap.LoadBiasKnown)
		}
		want := entry + snap.LoadBias
		if err := eng.RunToAddress(want); err != nil {
			t.Fatalf("RunToAddress(0x%x): %v", want, err)
		}
		if got := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP; got != want {
			t.Fatalf("stopped at 0x%x, want the relocated entry 0x%x", got, want)
		}
	})
}

func TestLoadELFSymbolsSkipsCompressedTables(t *testing.T) {
	bin, entry := ldFixture(t, ".global _start\n_start:\n    ret\n")
	if es := loadELFSymbols(bin); es == nil || len(es.syms) == 0 {
		t.Fatalf("plain binary: symbols = %+v, want some", es)
	}
	for _, name := range []string{".symtab", ".strtab"} {
		es := loadELFSymbols(compressSection(t, bin, name))
		if es == nil || len(es.syms) != 0 || len(es.segs) == 0 || es.entry != entry {
			t.Errorf("compressed %s: got %+v, want segments and entry without symbols", name, es)
		}
	}
}

// compressSection returns a copy of bin whose section name is a valid
// SHF_COMPRESSED one, which debug/elf would expand transparently.
func compressSection(t *testing.T, bin, name string) string {
	t.Helper()
	raw, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	ef, err := elf.NewFile(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(ef.Sections, func(s *elf.Section) bool { return s.Name == name })
	if idx < 0 {
		t.Fatalf("no section %s", name)
	}
	data, err := ef.Sections[idx].Data()
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	var packed bytes.Buffer
	if err := binary.Write(&packed, le, elf.Chdr64{Type: uint32(elf.COMPRESS_ZLIB), Size: uint64(len(data)), Addralign: 1}); err != nil {
		t.Fatal(err)
	}
	zw := zlib.NewWriter(&packed)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	// Elf64_Ehdr.e_shoff and e_shentsize, then Elf64_Shdr flags, offset and size.
	hdr := raw[le.Uint64(raw[0x28:])+uint64(idx)*uint64(le.Uint16(raw[0x3a:])):]
	le.PutUint64(hdr[0x08:], le.Uint64(hdr[0x08:])|uint64(elf.SHF_COMPRESSED))
	le.PutUint64(hdr[0x18:], uint64(len(raw)))
	le.PutUint64(hdr[0x20:], uint64(packed.Len()))
	out := filepath.Join(t.TempDir(), "compressed")
	if err := os.WriteFile(out, append(raw, packed.Bytes()...), 0o700); err != nil {
		t.Fatal(err)
	}
	return out
}

// systemLoader returns the dynamic linker /bin/sh asks for, which differs
// between glibc and musl systems.
func systemLoader(t *testing.T) string {
	t.Helper()
	ef, err := elf.Open("/bin/sh")
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
	defer func() { _ = ef.Close() }()
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			path, err := io.ReadAll(p.Open())
			if err != nil {
				t.Fatalf("read PT_INTERP: %v", err)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	ef, err := elf.Open(br.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ef.Close() }()
	return eng, image, ef.Entry
}

func writeProgram(t *testing.T, path string, image []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, image, 0o700); err != nil {
		t.Fatal(err)
	}
}

func exitCode(t *testing.T, eng *GDBEngine, ch <-chan Event) int {
	t.Helper()
	if err := eng.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}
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
		if snap.RIP != entry {
			t.Fatalf("stopped at 0x%x, want the program's entry 0x%x", snap.RIP, entry)
		}
		if code := exitCode(t, eng, ch); code != 7 {
			t.Fatalf("exit code %d, want 7", code)
		}
		eng.Stop()
		if _, err := os.Stat(filepath.Join(dir, "marker")); err == nil {
			t.Fatal("the name ran a command")
		}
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
		if err := os.Symlink("d[1]", filepath.Join(dir, "safe")); err != nil {
			t.Fatal(err)
		}
		// The script names the resolved directory, so argv[0] does too.
		startSession(t, eng, LaunchSpec{BinaryPath: filepath.Join(dir, "safe", "p")})
		script, err := os.ReadFile(filepath.Join(eng.currentSession().launcherDir, "launcher"))
		if err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(filepath.Join(dir, "d[1]"))
		if err != nil {
			t.Fatal(err)
		}
		if want := "exec '" + filepath.Join(real, "p") + "'\n"; !strings.HasSuffix(string(script), want) {
			t.Fatalf("launcher = %q, want it to end in %q", script, want)
		}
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
	if err := os.WriteFile(stdin, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	const arg = "two  words \"q\" 'r'\n`x`"
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Args: []string{arg}, StdinPath: stdin})
	if code := exitCode(t, eng, ch); code != len(arg)+5 {
		t.Fatalf("exit code %d, want %d", code, len(arg)+5)
	}
}

// The launcher must outlive the first run, and go away with the session.
func TestGDBStartLauncherLifetime(t *testing.T) {
	eng, image, entry := programImage(t, exitSevenSrc)
	path := filepath.Join(t.TempDir(), "p[1]")
	writeProgram(t, path, image)

	// A relative, awkward TMPDIR: the launcher's path must still work from WorkDir.
	t.Chdir(t.TempDir())
	if err := os.Mkdir("tmp [dir]", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", "tmp [dir]")
	launchers := func() []string {
		t.Helper()
		entries, err := os.ReadDir("tmp [dir]")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "asm-ide-launch-") {
				names = append(names, e.Name())
			}
		}
		return names
	}

	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: path, WorkDir: t.TempDir()})
	if got := launchers(); len(got) != 1 {
		t.Fatalf("launcher directories during the session: %q", got)
	}
	if err := eng.EvalConsole("starti"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if rip := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP; rip != entry {
		t.Fatalf("restart stopped at 0x%x, want 0x%x", rip, entry)
	}
	if code := exitCode(t, eng, ch); code != 7 {
		t.Fatalf("exit code after restart %d", code)
	}
	eng.Stop()
	if got := launchers(); len(got) != 0 {
		t.Fatalf("left after Stop: %q", got)
	}

	// GDB starts, then cannot run the program.
	if _, err := eng.Start(t.Context(), LaunchSpec{BinaryPath: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("started a missing program")
	}
	if got := launchers(); len(got) != 0 {
		t.Fatalf("left after a failed start: %q", got)
	}
	// GDB itself does not start.
	t.Setenv("PATH", "")
	if _, err := eng.Start(t.Context(), LaunchSpec{BinaryPath: path}); err == nil {
		t.Fatal("started without gdb")
	}
	if got := launchers(); len(got) != 0 {
		t.Fatalf("left after gdb failed to start: %q", got)
	}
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
	if err := os.Symlink("a", link); err != nil {
		t.Fatal(err)
	}
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: filepath.Join(link, "p")})
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b", link); err != nil {
		t.Fatal(err)
	}
	if err := eng.EvalConsole("starti"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if rip := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot.RIP; rip != entry {
		t.Fatalf("restart stopped at 0x%x, want 0x%x", rip, entry)
	}
	if code := exitCode(t, eng, ch); code != 7 {
		t.Fatalf("exit code %d, want 7 (9 is the retargeted directory)", code)
	}
}

// GDB runs its console's "shell" through $SHELL too, which is the launcher: it
// must run the command, not the program.
func TestGDBConsoleShellStillRunsCommands(t *testing.T) {
	eng, br := gdbFixture(t, exitSevenSrc)
	startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	out := filepath.Join(t.TempDir(), "out")
	if err := eng.EvalConsole(`shell echo "$SHELL" > ` + out); err != nil {
		t.Fatalf("EvalConsole: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the shell command did not run: %v", err)
	}
	if string(got) != "/bin/sh\n" {
		t.Fatalf("SHELL in the shell command = %q", got)
	}
}

// A relative $TMPDIR makes build outputs relative. Start must keep accepting
// them, and they must name the same file whatever WorkDir GDB is given.
func TestGDBStartRelativeProgramPath(t *testing.T) {
	eng, br := gdbFixture(t, "")
	image, err := os.ReadFile(br.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile("prog", image, 0o700); err != nil {
		t.Fatal(err)
	}
	startSession(t, eng, LaunchSpec{BinaryPath: "prog", WorkDir: t.TempDir()})
}

// traceUntil collects trace hits and output until the program stops or exits;
// stop is nil after an exit.
func traceUntil(t *testing.T, ch <-chan Event) (hits [][]uint64, output string, stop *Snapshot) {
	t.Helper()
	hits, output, stop, errs := traceErrsUntil(t, ch)
	if len(errs) != 0 {
		t.Errorf("trace errors = %q, want none", errs)
	}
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
			if !ok {
				t.Fatal("event channel closed")
			}
			switch ev.Kind {
			case EventTrace:
				if ev.Trace.ID != traceTestID {
					t.Errorf("trace hit has ID %d, want %d", ev.Trace.ID, traceTestID)
				}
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
			t.Fatalf("no stop or exit in 10s; %d hits, output %q", len(hits), b.String())
		}
	}
}

const traceTestID = 7

func traceBP(file string, line int, exprs ...string) Breakpoint {
	return Breakpoint{File: file, Line: line, TraceID: traceTestID, TraceExprs: strings.Join(exprs, "\n")}
}

func wantHits(t *testing.T, got [][]uint64, want ...[]uint64) {
	t.Helper()
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("hits = %v, want %v", got, want)
	}
}

func TestGDBEngineTrace(t *testing.T) {
	launch := func(t *testing.T, mk func(file string) []Breakpoint) (*GDBEngine, <-chan Event, string) {
		eng, br := gdbFixture(t, bpPipelineSource)
		ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath, Syntax: "intel", Breakpoints: mk(br.SourcePath)})
		return eng, ch, br.SourcePath
	}
	cont := func(t *testing.T, eng *GDBEngine) {
		t.Helper()
		if err := eng.Continue(); err != nil {
			t.Fatalf("Continue: %v", err)
		}
	}
	const rcx, rax = "(long)$rcx", "(long)$rax"

	t.Run("hits", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx, rax)} })
		cont(t, eng)
		hits, out, stop := traceUntil(t, ch)
		wantHits(t, hits, []uint64{3, 0}, []uint64{2, 3}, []uint64{1, 5})
		if stop != nil {
			t.Errorf("stopped at line %d (%s), want a straight run to exit", stop.Line, stop.StopReason)
		}
		if strings.Contains(out, traceTag) {
			t.Errorf("trace text reached the output: %q", out)
		}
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

	for _, first := range []string{"breakpoint first", "trace first"} {
		t.Run(first, func(t *testing.T) {
			eng, ch, file := launch(t, func(string) []Breakpoint { return nil })
			bps := []Breakpoint{{File: file, Line: 8}, traceBP(file, 8, rcx)}
			if first == "trace first" {
				slices.Reverse(bps)
			}
			for n := range bps {
				if err := eng.SetBreakpoints(bps[:n+1]); err != nil {
					t.Fatalf("SetBreakpoints: %v", err)
				}
			}
			for want := uint64(3); want >= 1; want-- {
				cont(t, eng)
				hits, _, stop := traceUntil(t, ch)
				wantHits(t, hits, []uint64{want})
				if stop == nil || stop.Line != 8 {
					t.Fatalf("stop = %+v, want line 8", stop)
				}
			}
		})
	}

	t.Run("step onto the line", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx)} })
		var all [][]uint64
		for range 3 { // mov, xor, then add itself
			if err := eng.StepInstruction(); err != nil {
				t.Fatal(err)
			}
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
			if stop == nil || stop.StopReason != "logpoint-error" || stop.Line != 8 {
				t.Fatalf("stop = %+v, want a logpoint-error on line 8", stop)
			}
			if strings.Contains(out, traceTag) || !strings.Contains(out, "Cannot access memory") {
				t.Errorf("output = %q, want only the reason", out)
			}
			if err := eng.SetBreakpoints(nil); err != nil {
				t.Fatal(err)
			}
			cont(t, eng)
			if _, _, stop := traceUntil(t, ch); stop != nil {
				t.Errorf("stopped again at line %d", stop.Line)
			}
		})
	}

	t.Run("a failing logpoint beside it", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			return []Breakpoint{traceBP(f, 8, rcx), {File: f, Line: 8, LogMessage: "v {nosuch}"}}
		})
		cont(t, eng)
		_, _, stop := traceUntil(t, ch) // fails on a trace error
		if stop == nil || stop.StopReason != "logpoint-error" {
			t.Fatalf("stop = %+v, want a logpoint-error", stop)
		}
	})

	t.Run("unknown symbol", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint { return []Breakpoint{traceBP(f, 8, rcx, "(long)&nosuch")} })
		cont(t, eng)
		hits, _, stop, errs := traceErrsUntil(t, ch)
		wantHits(t, hits)
		if stop == nil || stop.StopReason != "logpoint-error" {
			t.Fatalf("stop = %+v, want a logpoint-error", stop)
		}
		if len(errs) != 1 || !strings.Contains(errs[0], "nosuch") {
			t.Errorf("trace errors = %q, want GDB's reason", errs)
		}
	})

	t.Run("reverse adds nothing", func(t *testing.T) {
		eng, ch, _ := launch(t, func(f string) []Breakpoint {
			return []Breakpoint{traceBP(f, 8, rcx), {File: f, Line: 11}}
		})
		if err := eng.SetRecording(true); err != nil {
			t.Fatal(err)
		}
		traceUntil(t, ch) // the refresh that announces recording
		cont(t, eng)
		hits, _, _ := traceUntil(t, ch)
		wantHits(t, hits, []uint64{3}, []uint64{2}, []uint64{1})
		if err := eng.ReverseContinue(); err != nil {
			t.Fatal(err)
		}
		hits, _, _ = traceUntil(t, ch)
		wantHits(t, hits)
		// Forward again, each way a program can be resumed. Only the rows are
		// counted: back at the start of a recording, GDB 18 itself shows a stale
		// rcx at the first stop.
		for _, resume := range []func() error{
			func() error { return eng.EvalConsole("continue") },
			eng.Continue,
		} {
			if err := resume(); err != nil {
				t.Fatal(err)
			}
			if hits, _, _ = traceUntil(t, ch); len(hits) != 3 {
				t.Errorf("forward again: hits = %v, want 3", hits)
			}
			if err := eng.ReverseContinue(); err != nil {
				t.Fatal(err)
			}
			if hits, _, _ = traceUntil(t, ch); len(hits) != 0 {
				t.Errorf("backward again: hits = %v, want none", hits)
			}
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
		if err := eng.Continue(); err != nil {
			t.Fatal(err)
		}
		hits, out, _ := traceUntil(t, ch)
		if len(hits) != 1 || !slices.Equal(hits[0], want) {
			t.Errorf("%q\n = %#x\nwant %#x\noutput %q", exprs, hits, want, out)
		}
	}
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
	if err := eng.Continue(); err != nil {
		t.Fatal(err)
	}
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
			if err != nil {
				t.Fatalf("SetBreakpoints(nil) while running: %v", err)
			}
			quiet.Reset(300 * time.Millisecond)
			removed = nil
		case <-quiet.C:
			done = true
		}
	}
	if removed != nil {
		t.Fatalf("SetBreakpoints(nil) did not return; %d hits", hits)
	}
	if err := eng.Interrupt(); err != nil {
		t.Fatal(err)
	}
	late, _, stop := traceUntil(t, ch)
	if len(late) != 0 || stop == nil {
		t.Errorf("after removal: %d more hits, stop %v", len(late), stop)
	}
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
		if snap.StopReason != "no-history" || !snap.Record.AtHistoryStart || snap.RIP != entry.RIP {
			t.Fatalf("stop = %q %+v rip=%#x, want the start %#x", snap.StopReason, snap.Record, snap.RIP, entry.RIP)
		}
		if err := eng.EvalConsole("reverse-continue"); !errors.Is(err, ErrNoHistory) {
			t.Fatalf("typed at the start = %v, want ErrNoHistory", err)
		}
	})

	t.Run("commands that do not run", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		paused := func(cmd string) {
			t.Helper()
			waitEvent(t, ch, EventStopped, 5*time.Second)
			if eng.currentSession().running.Load() {
				t.Fatalf("%s left the session running", cmd)
			}
		}
		if err := eng.EvalConsole("reverse-search start"); err != nil {
			t.Fatalf("reverse-search: %v", err)
		}
		paused("reverse-search")
		if err := eng.EvalConsole("reverse-stepi nowhere"); err == nil || !strings.Contains(err.Error(), "No symbol") {
			t.Fatalf("reverse-stepi nowhere = %v, want GDB's error", err)
		}
		paused("reverse-stepi nowhere")
		if err := eng.EvalConsole("rsi 0"); err != nil {
			t.Fatalf("rsi 0: %v", err)
		}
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
		if snap := stepWait(t, ch, eng.Continue); snap.RIP != end.RIP {
			t.Fatalf("continue stopped at %#x, want the end of the log %#x", snap.RIP, end.RIP)
		}
		if err := eng.EvalConsole("reverse-stepi nowhere"); err == nil {
			t.Fatal("reverse-stepi nowhere was accepted")
		}
		waitEvent(t, ch, EventStopped, 5*time.Second)
		if snap := stepWait(t, ch, typed(eng, "record goto 3")); snap.Record.AtHistoryStart {
			t.Fatalf("parked at %#x: %+v", snap.RIP, snap.Record)
		}
		stepWait(t, ch, eng.ReverseStepInstruction)
	})

	t.Run("record goto leaves the start", func(t *testing.T) {
		eng, ch, entry := recorded(t)
		stepWait(t, ch, eng.ReverseContinue)
		if snap := stepWait(t, ch, typed(eng, "print 1")); !snap.Record.AtHistoryStart {
			t.Fatalf("print moved the session off the start: %+v", snap.Record)
		}
		snap := stepWait(t, ch, typed(eng, "record goto end"))
		if snap.RIP == entry.RIP || snap.Record.AtHistoryStart || snap.Record.Message != "" {
			t.Fatalf("goto end: rip=%#x %+v, want the end of the log", snap.RIP, snap.Record)
		}
		if back := stepWait(t, ch, typed(eng, "reverse-stepi")); back.RIP == snap.RIP {
			t.Fatalf("reverse-stepi stayed at %#x", back.RIP)
		}
		// GDB 18.1 itself can stop one instruction late here.
		if snap := stepWait(t, ch, eng.ReverseContinue); !snap.Record.AtHistoryStart {
			t.Fatalf("not parked at %#x: %+v", snap.RIP, snap.Record)
		}
	})

	t.Run("a refused forward command stays at the start", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		stepWait(t, ch, eng.ReverseContinue)
		err := eng.runExecWithPrep(func(*gdbSession) (string, string, error) { return "-exec-until nowhere", "", nil })
		if err == nil {
			t.Fatal("-exec-until nowhere was accepted")
		}
		if snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot; !snap.Record.AtHistoryStart {
			t.Fatalf("the refused command lost the start: %+v", snap.Record)
		}
	})

	t.Run("a late answer still parks at the start", func(t *testing.T) {
		eng, ch, entry := recorded(t)
		gdb := eng.currentSession().cmd.Process
		if err := gdb.Signal(syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		err := eng.ReverseContinue()
		if cerr := gdb.Signal(syscall.SIGCONT); cerr != nil {
			t.Fatal(cerr)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ReverseContinue = %v, want a timeout", err)
		}
		if snap := waitEvent(t, ch, EventStopped, 10*time.Second).Snapshot; snap.RIP != entry.RIP || !snap.Record.AtHistoryStart {
			t.Fatalf("rip=%#x %+v, want the start %#x", snap.RIP, snap.Record, entry.RIP)
		}
	})

	t.Run("a user command with a similar name", func(t *testing.T) {
		eng, ch, _ := recorded(t)
		script := filepath.Join(t.TempDir(), "helpers.gdb")
		if err := os.WriteFile(script, []byte("define rc_info\ninfo registers rip\nend\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stepWait(t, ch, typed(eng, "source "+script))
		stepWait(t, ch, typed(eng, "rc_info"))
		stepWait(t, ch, eng.ReverseStepInstruction)
	})

	t.Run("a typed record", func(t *testing.T) {
		eng, ch, entry := start(t)
		if err := eng.EvalConsole("reverse-stepi"); err == nil || errors.Is(err, ErrNoHistory) {
			t.Fatalf("reverse-stepi without a recording = %v, want GDB's error", err)
		}
		if eng.currentSession().running.Load() {
			t.Fatal("the refused command left the session running")
		}
		stepWait(t, ch, typed(eng, "record"))
		stepWait(t, ch, eng.StepInstruction)
		if snap := stepWait(t, ch, typed(eng, "reverse-stepi")); snap.RIP != entry.RIP {
			t.Fatalf("rip = %#x, want %#x", snap.RIP, entry.RIP)
		}
	})
}

// Stepping over pushfq or popfq leaves the trap flag set, and Continue then
// stops with SIGTRAP. The io64 macros have to work without them, and keep the
// stack aligned at their calls, or the learner sees a warning about it.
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
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				t.Cleanup(eng.Stop)
				// Without a terminal the program's text lands in GDB's own output.
				master, slave, err := pty.Open()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
				spec := LaunchSpec{BinaryPath: br.BinaryPath, StdinPath: os.DevNull, TTY: slave.Name()}
				ch, _ := startSession(t, eng, spec)
				// Go one instruction past the macro: the flag shows up a step late.
				for steps := 0; ; steps++ {
					if steps == 20 {
						t.Fatal("the macro did not end after 20 steps")
					}
					if err := eng.NextInstruction(); err != nil {
						t.Fatal(err)
					}
					snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
					for _, v := range snap.ABI.Violations {
						t.Errorf("ABI finding: %s", v.Message)
					}
					if rbp, _ := regValue(snap, "RBP"); rbp.Value == 77 {
						break
					}
				}
				if err := eng.Continue(); err != nil {
					t.Fatal(err)
				}
				for ev := range ch {
					if ev.Kind == EventStopped {
						t.Fatalf("Continue stopped on line %d with %q", ev.Snapshot.Line, ev.Snapshot.Signal)
					}
				}
				if strings.HasPrefix(macro, "GET_DEC") {
					return // it calls nothing
				}

				// The call inside the macro's function, for a learner who steps in.
				spec.AddressBreakpoints = []uint64{symbolAddr(t, br.BinaryPath, "__asmide_write_all")}
				ch, _ = startSession(t, eng, spec)
				if err := eng.Continue(); err != nil {
					t.Fatal(err)
				}
				snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
				if snap.RIP != spec.AddressBreakpoints[0] || snap.RSP%16 != 8 {
					t.Errorf("rip = %#x, rsp = %#x, want an aligned call of %#x", snap.RIP, snap.RSP, spec.AddressBreakpoints[0])
				}
			})
		}
	}
}

func symbolAddr(t *testing.T, path, name string) uint64 {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if s.Name == name {
			return s.Value
		}
	}
	t.Fatalf("no symbol %s", name)
	return 0
}
