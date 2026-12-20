package toolchain_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"asm-ide/internal/toolchain"
)

func TestGASBackendBuildAndRun(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindGAS),
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		logText := ""
		if br != nil {
			logText = br.BuildLog
		}
		t.Fatalf("GASBackend.Build failed: %v\nlog:\n%s", err, logText)
	}
	if br.Assembler != toolchain.KindGAS {
		t.Fatalf("expected assembler %q, got %q", toolchain.KindGAS, br.Assembler)
	}
	if br.BinarySize <= 0 {
		t.Fatalf("expected positive ELF binary size, got %d", br.BinarySize)
	}

	rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rr.TimedOut {
		t.Fatalf("binary unexpectedly timed out")
	}
	const wantStdout = "Hello from x86-64 Assembly!\n"
	if rr.Stdout != wantStdout {
		t.Fatalf("unexpected stdout: got %q, want %q", rr.Stdout, wantStdout)
	}
	if rr.ExitCode != 15 {
		t.Fatalf("expected exit code 15, got %d", rr.ExitCode)
	}
}

func TestNASMBackendBuildAndRun(t *testing.T) {
	backend := toolchain.NASMBackend{}
	if !backend.Available() {
		t.Skip("nasm/ld not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindNASM),
	})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		logText := ""
		if br != nil {
			logText = br.BuildLog
		}
		t.Fatalf("NASMBackend.Build failed: %v\nlog:\n%s", err, logText)
	}

	rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rr.TimedOut {
		t.Fatalf("binary unexpectedly timed out")
	}
	if rr.Stdout != "Hello from x86-64 Assembly!\n" {
		t.Fatalf("unexpected stdout: %q", rr.Stdout)
	}
	if rr.ExitCode != 15 {
		t.Fatalf("expected exit code 15, got %d", rr.ExitCode)
	}
}

func TestGASBackendBuildErrorCleansUpWorkDir(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: ".intel_syntax noprefix\n.global _start\n_start:\n    not_a_real_opcode rax, rbx\n",
	})
	if err == nil {
		if br != nil {
			_ = br.Cleanup()
		}
		t.Fatalf("expected build error for invalid assembly, got nil")
	}
	if br == nil || br.BuildLog == "" {
		t.Fatalf("expected non-empty BuildLog on assembly error, got %+v", br)
	}
	if br.WorkDir != "" || br.SourcePath != "" {
		t.Fatalf("expected WorkDir and SourcePath cleared after failed build, got WorkDir=%q SourcePath=%q", br.WorkDir, br.SourcePath)
	}
}

func TestRunTimeoutAndParentCancel(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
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

	t.Run("timeout", func(t *testing.T) {
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 150*time.Millisecond)
		if err != nil {
			t.Fatalf("Run returned unexpected error on timeout: %v", err)
		}
		if !rr.TimedOut {
			t.Fatalf("expected TimedOut=true, got %+v", rr)
		}
		if rr.ExitCode != -1 {
			t.Fatalf("expected ExitCode=-1 on timeout, got %d", rr.ExitCode)
		}
	})

	t.Run("parent_cancel", func(t *testing.T) {
		parent, cancel := context.WithCancel(t.Context())
		time.AfterFunc(80*time.Millisecond, cancel)

		_, err := toolchain.Run(parent, br.BinaryPath, 5*time.Second)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on parent cancellation, got %v", err)
		}
	})
}

func TestNewLinuxBackends(t *testing.T) {
	backends := toolchain.NewLinuxBackends()
	for _, b := range backends {
		if !b.Available() {
			t.Fatalf("NewLinuxBackends returned unavailable backend %q", b.Kind())
		}
	}
}
