package toolchain_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestGASBuildStartAndMainTemplates(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not available on PATH")
	}

	const wantStdout = "Hello from x86-64 Assembly!\n"

	t.Run("gas-start", func(t *testing.T) {
		tmpl, ok := toolchain.TemplateByID("gas-start")
		if !ok {
			t.Fatalf("missing gas-start template")
		}
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			Source:   tmpl.Source,
			LinkLibc: tmpl.LinkLibc,
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		if err != nil {
			t.Fatalf("build gas-start failed: %v\nlog:\n%s", err, buildLog(br))
		}
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		if err != nil {
			t.Fatalf("run gas-start failed: %v", err)
		}
		if rr.TimedOut || rr.ExitCode != 15 || rr.Stdout != wantStdout {
			t.Fatalf("unexpected gas-start result: %+v", rr)
		}
	})

	t.Run("gas-main", func(t *testing.T) {
		tmpl, ok := toolchain.TemplateByID("gas-main")
		if !ok {
			t.Fatalf("missing gas-main template")
		}
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			Source:   tmpl.Source,
			LinkLibc: tmpl.LinkLibc,
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		if err != nil {
			t.Fatalf("build gas-main failed: %v\nlog:\n%s", err, buildLog(br))
		}
		if strings.Contains(strings.ToLower(br.BuildLog), "executable stack") {
			t.Fatalf("unexpected executable-stack warning in gas-main BuildLog:\n%s", br.BuildLog)
		}
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		if err != nil {
			t.Fatalf("run gas-main failed: %v", err)
		}
		if rr.TimedOut || rr.ExitCode != 0 || rr.Stdout != wantStdout {
			t.Fatalf("unexpected gas-main result: %+v", rr)
		}
	})
}

func TestGASBuildWithIncludePathsAndSourcePath(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	projDir := t.TempDir()
	incDir := filepath.Join(projDir, "inc")
	srcDir := filepath.Join(projDir, "src")
	if err := os.MkdirAll(incDir, 0o755); err != nil {
		t.Fatalf("mkdir inc: %v", err)
	}
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}

	const incSrc = ".equ EXIT_VAL, 42\n"
	if err := os.WriteFile(filepath.Join(incDir, "consts.inc"), []byte(incSrc), 0o600); err != nil {
		t.Fatalf("write consts.inc: %v", err)
	}

	const mainSrc = `.intel_syntax noprefix
.include "consts.inc"
.section .text
.global _start
_start:
    mov rdi, EXIT_VAL
    mov rax, 60
    syscall
`
	srcPath := filepath.Join(srcDir, "main.s")
	if err := os.WriteFile(srcPath, []byte(mainSrc), 0o600); err != nil {
		t.Fatalf("write main.s: %v", err)
	}

	t.Run("on_disk_source_path", func(t *testing.T) {
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			SourcePath:   srcPath,
			WorkDir:      projDir,
			IncludePaths: []string{"inc"},
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		if err != nil {
			t.Fatalf("build on-disk source failed: %v\nlog:\n%s", err, buildLog(br))
		}
		if br.SourcePath != srcPath {
			t.Fatalf("expected SourcePath %q, got %q", srcPath, br.SourcePath)
		}
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if rr.ExitCode != 42 {
			t.Fatalf("expected exit code 42, got %d", rr.ExitCode)
		}
	})

	t.Run("unsaved_source_with_source_path", func(t *testing.T) {
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			Source:       mainSrc,
			SourcePath:   srcPath,
			WorkDir:      projDir,
			IncludePaths: []string{"inc"},
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		if err != nil {
			t.Fatalf("build unsaved source failed: %v\nlog:\n%s", err, buildLog(br))
		}
		if br.SourcePath == srcPath {
			t.Fatalf("expected temp SourcePath distinct from on-disk %q", srcPath)
		}
		if filepath.Base(br.SourcePath) != "main.s" {
			t.Fatalf("expected temp source filename main.s, got %q", br.SourcePath)
		}
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if rr.ExitCode != 42 {
			t.Fatalf("expected exit code 42, got %d", rr.ExitCode)
		}
	})

	t.Run("empty_source_and_source_path_fails", func(t *testing.T) {
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{})
		if err == nil {
			if br != nil {
				_ = br.Cleanup()
			}
			t.Fatalf("expected error when both Source and SourcePath are empty")
		}
	})
}

func TestRunArgsPassesArgumentsAndWorkDir(t *testing.T) {
	t.Run("arguments", func(t *testing.T) {
		echoBin, err := exec.LookPath("echo")
		if err != nil {
			t.Skip("echo not available on PATH")
		}
		rr, err := toolchain.RunArgs(t.Context(), echoBin, []string{"alpha", "beta gamma"}, "", 5*time.Second)
		if err != nil {
			t.Fatalf("RunArgs(echo) failed: %v", err)
		}
		if rr.ExitCode != 0 || rr.Stdout != "alpha beta gamma\n" {
			t.Fatalf("unexpected echo result: %+v", rr)
		}
	})

	t.Run("workdir", func(t *testing.T) {
		pwdBin, err := exec.LookPath("pwd")
		if err != nil {
			t.Skip("pwd not available on PATH")
		}
		dir := t.TempDir()
		resolvedDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			resolvedDir = dir
		}
		rr, err := toolchain.RunArgs(t.Context(), pwdBin, nil, dir, 5*time.Second)
		if err != nil {
			t.Fatalf("RunArgs(pwd) failed: %v", err)
		}
		got := strings.TrimSpace(rr.Stdout)
		if rr.ExitCode != 0 || got != resolvedDir {
			t.Fatalf("expected pwd %q, got %q (exit=%d)", resolvedDir, got, rr.ExitCode)
		}
	})
}

func buildLog(br *toolchain.BuildResult) string {
	if br == nil {
		return ""
	}
	return br.BuildLog
}
