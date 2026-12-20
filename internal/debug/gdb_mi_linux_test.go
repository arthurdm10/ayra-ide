package debug

import (
	"debug/elf"
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"asm-ide/internal/toolchain"
)

func TestGDBEngineStepAndReadMemory(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindGAS),
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("GASBackend.Build failed: %v", err)
	}

	snap, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
	})
	if err != nil {
		t.Fatalf("GDBEngine.Start failed: %v", err)
	}
	t.Cleanup(eng.Stop)

	if !snap.Running || snap.RIP == 0 || snap.RSP == 0 {
		t.Fatalf("expected running initial snapshot with non-zero RIP/RSP, got %+v", snap)
	}
	ef, err := elf.Open(br.BinaryPath)
	if err != nil {
		t.Fatalf("elf.Open: %v", err)
	}
	entry := ef.Entry
	_ = ef.Close()
	if snap.StopReason != "entry" || snap.File != br.SourcePath || snap.RIP != entry {
		t.Fatalf("initial stop = reason %q file %q rip 0x%x, want entry %q 0x%x", snap.StopReason, snap.File, snap.RIP, br.SourcePath, entry)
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

	// Verify ReadMemory bounds enforcement while active.
	if _, err := eng.ReadMemory(snap.RSP, 0); err == nil {
		t.Fatalf("expected error for length=0")
	}
	if _, err := eng.ReadMemory(snap.RSP, 4097); err == nil {
		t.Fatalf("expected error for length=4097")
	}

	// Read 16 bytes at RSP and verify consistency with initial stack slots.
	mem, err := eng.ReadMemory(snap.RSP, 16)
	if err != nil {
		t.Fatalf("ReadMemory(RSP, 16) failed: %v", err)
	}
	if len(mem) != 16 {
		t.Fatalf("expected 16 bytes from ReadMemory, got %d", len(mem))
	}
	firstQword := binary.LittleEndian.Uint64(mem[:8])
	if firstQword != snap.Stack[0].Value {
		t.Fatalf("ReadMemory first qword 0x%x != Stack[0].Value 0x%x", firstQword, snap.Stack[0].Value)
	}

	// Step twice: `xor rax, rax` then `mov rcx, 5`.
	snap1, err := eng.StepInstruction()
	if err != nil {
		t.Fatalf("step 1 failed: %v", err)
	}
	snap2, err := eng.StepInstruction()
	if err != nil {
		t.Fatalf("step 2 failed: %v", err)
	}
	if snap2.RIP == snap1.RIP {
		t.Fatalf("expected RIP to advance after step: 0x%x -> 0x%x", snap1.RIP, snap2.RIP)
	}

	var rcx RegisterEntry
	var foundRCX bool
	for _, r := range snap2.Registers {
		if r.Name == "RCX" {
			rcx = r
			foundRCX = true
			break
		}
	}
	if !foundRCX || rcx.Value != 5 || !rcx.Changed {
		t.Fatalf("expected RCX=5 (Changed=true) after `mov rcx, 5`, got found=%v entry=%+v", foundRCX, rcx)
	}

	// Continue to program exit and confirm exit code 15 (sum 1..5).
	endSnap, err := eng.Continue()
	if err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if !endSnap.Exited || endSnap.ExitCode != 15 {
		t.Fatalf("expected clean exit with code 15, got exited=%v code=%d reason=%q", endSnap.Exited, endSnap.ExitCode, endSnap.StopReason)
	}

	// Session must transition to inactive on target exit.
	if _, err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive after target exit, got %v", err)
	}

	// Idempotent Stop.
	eng.Stop()
	eng.Stop()
}

func TestGDBEngineLineBreakpoint(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindGAS),
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("GASBackend.Build failed: %v", err)
	}

	// Line 24 is `push rax` right after the 1..5 sum loop in DefaultSource(KindGAS).
	const bpLine = 24
	if _, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath:  br.BinaryPath,
		Breakpoints: []Breakpoint{{File: br.SourcePath, Line: bpLine}},
	}); err != nil {
		t.Fatalf("GDBEngine.Start failed: %v", err)
	}
	t.Cleanup(eng.Stop)

	bpSnap, err := eng.Continue()
	if err != nil {
		t.Fatalf("Continue to breakpoint failed: %v", err)
	}
	if bpSnap.Exited || bpSnap.Line != bpLine {
		t.Fatalf("expected stop at line %d, got exited=%v line=%d reason=%q", bpLine, bpSnap.Exited, bpSnap.Line, bpSnap.StopReason)
	}

	var raxVal uint64
	for _, r := range bpSnap.Registers {
		if r.Name == "RAX" {
			raxVal = r.Value
			break
		}
	}
	if raxVal != 15 {
		t.Fatalf("expected RAX=15 at line %d, got %d", bpLine, raxVal)
	}

	endSnap, err := eng.Continue()
	if err != nil {
		t.Fatalf("Continue to exit failed: %v", err)
	}
	if !endSnap.Exited || endSnap.ExitCode != 15 {
		t.Fatalf("expected clean exit with code 15, got exited=%v code=%d", endSnap.Exited, endSnap.ExitCode)
	}
}

func TestGDBEngineConcurrentStopDuringContinue(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: ".intel_syntax noprefix\n.section .text\n.global _start\n_start:\n    jmp _start\n",
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("build infinite-loop fixture failed: %v", err)
	}

	if _, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
	}); err != nil {
		t.Fatalf("GDBEngine.Start failed: %v", err)
	}
	t.Cleanup(eng.Stop)

	contDone := make(chan error, 1)
	go func() {
		_, err := eng.Continue()
		contDone <- err
	}()

	// Give Continue a brief moment to enter the running infinite loop.
	time.Sleep(100 * time.Millisecond)

	stopDone := make(chan struct{})
	go func() {
		eng.Stop()
		close(stopDone)
	}()

	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("GDBEngine.Stop deadlocked while Continue was running")
	}

	select {
	case err := <-contDone:
		if err != nil && !errors.Is(err, ErrNotActive) {
			t.Fatalf("unexpected error from interrupted Continue: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Continue did not return promptly after Stop")
	}

	if _, err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive after Stop, got %v", err)
	}
}

func TestGDBStartWithArgs(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}

	const argcExitSrc = `.intel_syntax noprefix
.section .text
.global _start
_start:
    mov rdi, [rsp]
    mov rax, 60
    syscall
`
	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: argcExitSrc,
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("GASBackend.Build failed: %v", err)
	}

	snap, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{"arg1", "arg2"},
		WorkDir:    t.TempDir(),
	})
	if err != nil {
		t.Fatalf("GDBEngine.Start with args failed: %v", err)
	}
	t.Cleanup(eng.Stop)

	if !snap.Running {
		t.Fatalf("expected running initial snapshot, got %+v", snap)
	}

	endSnap, err := eng.Continue()
	if err != nil {
		t.Fatalf("Continue failed: %v", err)
	}
	if !endSnap.Exited || endSnap.ExitCode != 3 {
		t.Fatalf("expected clean exit with code 3 (argv[0] + 2 args), got exited=%v code=%d reason=%q", endSnap.Exited, endSnap.ExitCode, endSnap.StopReason)
	}

	// Verify an argument containing spaces stays a single argv element (argc == 3).
	if _, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
		Args:       []string{"arg with space", "arg2"},
	}); err != nil {
		t.Fatalf("GDBEngine.Start with spaced arg failed: %v", err)
	}
	endSnap2, err := eng.Continue()
	if err != nil {
		t.Fatalf("Continue (spaced arg) failed: %v", err)
	}
	if !endSnap2.Exited || endSnap2.ExitCode != 3 {
		t.Fatalf("expected clean exit with code 3 for spaced arg, got exited=%v code=%d reason=%q", endSnap2.Exited, endSnap2.ExitCode, endSnap2.StopReason)
	}
}

func TestGDBStartInvalidWorkDirFailsCleanly(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	eng := NewGDBEngine()
	if !eng.Available() {
		t.Skip("gdb not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindGAS),
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("GASBackend.Build failed: %v", err)
	}

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := eng.Start(t.Context(), LaunchSpec{
		BinaryPath: br.BinaryPath,
		WorkDir:    missingDir,
	}); err == nil {
		eng.Stop()
		t.Fatalf("expected Start to fail for non-existent WorkDir %q", missingDir)
	}

	// Verify session was cleaned up and GDB process reaped.
	if _, err := eng.StepInstruction(); !errors.Is(err, ErrNotActive) {
		t.Fatalf("expected ErrNotActive after failed Start, got %v", err)
	}
}
