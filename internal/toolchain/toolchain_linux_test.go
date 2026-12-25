package toolchain_test

import (
	"context"
	"debug/dwarf"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"asm-ide/internal/pty"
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
	if br.WorkDir != "" {
		t.Fatalf("expected WorkDir cleared after failed build, got WorkDir=%q", br.WorkDir)
	}
	if br.SourcePath == "" {
		t.Fatalf("expected SourcePath retained after failed build so diagnostics can map to the source tab")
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
	if (toolchain.ClangBackend{}).Available() {
		if last := backends[len(backends)-1].Kind(); last != toolchain.KindClang {
			t.Fatalf("last backend = %q, want clang: it is never a default", last)
		}
	}
}

// TestBuildKeepsUnsavedSource: a buffer named like a file of the build
// directory must not share its path.
func TestBuildKeepsUnsavedSource(t *testing.T) {
	t.Parallel()
	sources := map[toolchain.Kind]string{
		toolchain.KindGAS:   ".globl _start\n_start: hlt\n",
		toolchain.KindNASM:  "global _start\n_start: hlt\n",
		toolchain.KindClang: ".globl _start\n_start: hlt\n",
	}
	for _, backend := range toolchain.NewLinuxBackends() {
		for _, name := range []string{"main", "main.o", "main.lst", "_asmide_inc", "asm-ide-expanded.s"} {
			t.Run(string(backend.Kind())+"/"+name, func(t *testing.T) {
				t.Parallel()
				src := sources[backend.Kind()]
				br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: src, SourcePath: name})
				if err != nil {
					t.Fatalf("Build: %v\nlog:\n%s", err, buildLog(br))
				}
				t.Cleanup(func() { _ = br.Cleanup() })
				if got, err := os.ReadFile(br.SourcePath); err != nil || string(got) != src {
					t.Errorf("source after the build = %q, %v, want %q", got, err, src)
				}
			})
		}
	}
}

// buildClang builds req with Clang and fails the test when the build fails.
func buildClang(t *testing.T, req toolchain.BuildRequest) *toolchain.BuildResult {
	t.Helper()
	backend := toolchain.ClangBackend{}
	if !backend.Available() {
		t.Skip("clang/ld not available on PATH")
	}
	br, err := backend.Build(t.Context(), req)
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("ClangBackend.Build failed: %v\nlog:\n%s", err, buildLog(br))
	}
	return br
}

func TestClangBackendBuildAndRun(t *testing.T) {
	start, _ := toolchain.TemplateByID("gas-start")
	libc, _ := toolchain.TemplateByID("gas-main")
	onDisk := func(name, src string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	tests := []struct {
		name     string
		req      toolchain.BuildRequest
		wantExit int
	}{
		{"gas-start", toolchain.BuildRequest{Source: start.Source}, 15},
		{"gas-main", toolchain.BuildRequest{Source: libc.Source, LinkLibc: true}, 0},
		{"no C preprocessor for .S", toolchain.BuildRequest{
			SourcePath: onDisk("x.S", "# if this were C, cpp would fail\n"+start.Source),
		}, 15},
		{"GAS syntax in .asm", toolchain.BuildRequest{SourcePath: onDisk("x.asm", start.Source)}, 15},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			br := buildClang(t, tt.req)
			if br.Assembler != toolchain.KindClang || br.ListingPath != "" {
				t.Errorf("Assembler = %q, ListingPath = %q, want clang and no listing", br.Assembler, br.ListingPath)
			}
			rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if rr.TimedOut || rr.ExitCode != tt.wantExit || rr.Stdout != "Hello from x86-64 Assembly!\n" {
				t.Fatalf("got %+v, want exit code %d and the greeting", rr, tt.wantExit)
			}
		})
	}
}

func TestClangBuildError(t *testing.T) {
	backend := toolchain.ClangBackend{}
	if !backend.Available() {
		t.Skip("clang/ld not available on PATH")
	}
	br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: "bad eax\n"})
	if err == nil {
		_ = br.Cleanup()
		t.Fatal("Build accepted an unknown instruction")
	}
	if br == nil || br.WorkDir != "" {
		t.Fatalf("got %+v, want a result with an empty WorkDir", br)
	}
	first, _, _ := strings.Cut(br.BuildLog, "\n")
	got, ok := toolchain.ParseDiagnostic(first)
	want := toolchain.Diagnostic{
		File: br.SourcePath, Line: 1, Col: 1,
		Severity: toolchain.SeverityError, Message: "invalid instruction mnemonic 'bad'",
	}
	if !ok || got != want {
		t.Fatalf("ParseDiagnostic(%q) = %+v, %v, want %+v", first, got, ok, want)
	}
}

// TestClangLateErrorWithInclude: Clang ignores line markers for errors it finds
// after parsing.
func TestClangLateErrorWithInclude(t *testing.T) {
	backend := toolchain.ClangBackend{}
	if !backend.Available() {
		t.Skip("clang/ld not available on PATH")
	}
	const bad = ".data\nua: .long 0\n.long ua - ub\n"
	tests := []struct {
		name, main, inc, wantFile string
		wantLine                  int
	}{
		{"in the source", ".include \"inc.s\"\n" + bad, "nop\nnop\n", "main.s", 4},
		{"in the included file", "nop\n.include \"inc.s\"\n", bad, "inc.s", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, src := range map[string]string{"main.s": tt.main, "inc.s": tt.inc} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: filepath.Join(dir, "main.s")})
			if err == nil {
				_ = br.Cleanup()
				t.Fatal("Build accepted an undefined symbol in a subtraction")
			}
			first, _, _ := strings.Cut(br.BuildLog, "\n")
			got, ok := toolchain.ParseDiagnostic(first)
			if !ok || got.File != filepath.Join(dir, tt.wantFile) || got.Line != tt.wantLine {
				t.Fatalf("ParseDiagnostic(%q) = %+v, %v, want %s:%d", first, got, ok, tt.wantFile, tt.wantLine)
			}
		})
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
			t.Fatalf("echo not available on PATH: %v", err)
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
			t.Fatalf("pwd not available on PATH: %v", err)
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

// buildGAS assembles src with the GAS backend, skipping when as/ld are missing.
func buildGAS(t *testing.T, src string) *toolchain.BuildResult {
	t.Helper()
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}
	br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: src})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	if err != nil {
		t.Fatalf("build fixture failed: %v\nlog:\n%s", err, buildLog(br))
	}
	return br
}

// openConsole opens a pty and copies everything the master reads into a
// buffer whose snapshot the returned func reports.
func openConsole(t *testing.T) (master, slave *os.File, output func() string) {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatalf("pty.Open: %v", err)
	}
	var mu sync.Mutex
	var out strings.Builder
	done := make(chan struct{})
	go func() {
		defer close(done)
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
		_ = slave.Close()
		_ = master.Close()
		<-done
	})
	return master, slave, func() string {
		mu.Lock()
		defer mu.Unlock()
		return out.String()
	}
}

const echoStdinSrc = `.intel_syntax noprefix
.section .bss
buf: .skip 64
.section .text
.global _start
_start:
    xor eax, eax
    xor edi, edi
    lea rsi, [rip + buf]
    mov edx, 64
    syscall
    mov rdx, rax
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + buf]
    syscall
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRunConsoleInteractive(t *testing.T) {
	br := buildGAS(t, echoStdinSrc)
	master, slave, output := openConsole(t)

	type result struct {
		rr  *toolchain.RunResult
		err error
	}
	res := make(chan result, 1)
	go func() {
		rr, err := toolchain.RunConsole(t.Context(), br.BinaryPath, nil, "", slave, toolchain.RunLimit{Wall: 5 * time.Second})
		res <- result{rr, err}
	}()
	if _, err := master.WriteString("abc\n"); err != nil {
		t.Fatalf("master write: %v", err)
	}

	var r result
	select {
	case r = <-res:
	case <-time.After(5 * time.Second):
		t.Fatal("RunConsole did not return")
	}
	if r.err != nil || r.rr.ExitCode != 0 || r.rr.TimedOut {
		t.Fatalf("RunConsole = %+v, %v; want exit 0", r.rr, r.err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for strings.Count(output(), "abc") < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := output(); strings.Count(got, "abc") != 2 {
		t.Fatalf("master output %q, want \"abc\" twice (echo + program)", got)
	}
}

func TestRunConsoleCtrlC(t *testing.T) {
	br := buildGAS(t, ".section .text\n.global _start\n_start:\n    jmp _start\n")
	master, slave, _ := openConsole(t)

	type result struct {
		rr  *toolchain.RunResult
		err error
	}
	res := make(chan result, 1)
	go func() {
		rr, err := toolchain.RunConsole(t.Context(), br.BinaryPath, nil, "", slave, toolchain.RunLimit{})
		res <- result{rr, err}
	}()

	// The foreground process group exists only once the child has taken the
	// terminal, so resend ^C until the run ends.
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-res:
			if r.err != nil || r.rr.ExitCode != -1 || r.rr.TimedOut {
				t.Fatalf("RunConsole after ^C = %+v, %v; want ExitCode -1", r.rr, r.err)
			}
			return
		case <-tick.C:
			_, _ = master.WriteString("\x03")
		case <-deadline:
			t.Fatal("^C did not end the run within 2s")
		}
	}
}

func TestBuildDiagnosticsFromRealTools(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		backend     toolchain.Backend
		src         string
		wantLine    int
		wantContain string
	}{
		{
			name:     "gas error",
			backend:  toolchain.GASBackend{},
			src:      ".globl _start\n_start:\n  foo %rax\n",
			wantLine: 3,
		},
		{
			name:     "nasm error",
			backend:  toolchain.NASMBackend{},
			src:      "section .text\nglobal _start\n_start:\n  foo rax\n",
			wantLine: 4,
		},
		{
			name:        "ld undefined reference",
			backend:     toolchain.GASBackend{},
			src:         ".globl _start\n_start:\n  call nothere\n",
			wantLine:    3,
			wantContain: "undefined reference",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !tc.backend.Available() {
				t.Skip("toolchain backend not available on PATH")
			}

			res, err := tc.backend.Build(t.Context(), toolchain.BuildRequest{Source: tc.src})
			if err == nil {
				if res != nil {
					_ = res.Cleanup()
				}
				t.Fatalf("expected build failure, got nil")
			}
			if res == nil || res.SourcePath == "" {
				t.Fatalf("expected res.SourcePath set on failure, got %+v", res)
			}
			if res.WorkDir != "" {
				t.Fatalf("expected res.WorkDir empty on failure, got %q", res.WorkDir)
			}

			var matched bool
			for line := range strings.SplitSeq(res.BuildLog, "\n") {
				d, ok := toolchain.ParseDiagnostic(line)
				if !ok {
					continue
				}
				if d.File == res.SourcePath && d.Line == tc.wantLine && d.Severity == toolchain.SeverityError &&
					(tc.wantContain == "" || strings.Contains(d.Message, tc.wantContain)) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("no diagnostic matched File=%q Line=%d contain=%q in log:\n%s",
					res.SourcePath, tc.wantLine, tc.wantContain, res.BuildLog)
			}
		})
	}
}

func TestBuildWritesListing(t *testing.T) {
	for _, backend := range []toolchain.Backend{toolchain.GASBackend{}, toolchain.NASMBackend{}} {
		t.Run(string(backend.Kind()), func(t *testing.T) {
			if !backend.Available() {
				t.Skipf("%s not available on PATH", backend.Kind())
			}
			src := toolchain.DefaultSource(backend.Kind())
			br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: src})
			if err != nil {
				t.Fatalf("Build: %v\n%s", err, br.BuildLog)
			}
			t.Cleanup(func() { _ = br.Cleanup() })

			if br.ListingPath == "" || filepath.Dir(br.ListingPath) != br.WorkDir {
				t.Fatalf("ListingPath = %q, want a file inside WorkDir %q", br.ListingPath, br.WorkDir)
			}
			text, err := os.ReadFile(br.ListingPath)
			if err != nil || len(text) == 0 {
				t.Fatalf("listing unreadable or empty: %v", err)
			}
			if got := toolchain.ParseListing(backend.Kind(), string(text), src); len(got) == 0 {
				t.Fatalf("ParseListing found no bytes in the listing:\n%s", text)
			}
			if err := br.Cleanup(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(br.ListingPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("listing survived Cleanup: %v", err)
			}
		})
	}
}

// clangIO64 uses the bundled include on lines 2 and 7-12.
const clangIO64 = `.intel_syntax noprefix
.include "io64.s"
.text
.global _start
_start:
    mov rax, -42
    PRINT_DEC rax
    NEWLINE
    PRINT_HEX rax
    NEWLINE
    mov eax, 60
    xor edi, edi
    syscall
`

// lineRows returns the source lines that binary's line table names, per file.
func lineRows(t *testing.T, binary string) map[string][]int {
	t.Helper()
	f, err := elf.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	d, err := f.DWARF()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rows := make(map[string][]int)
	for r := d.Reader(); ; {
		cu, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if cu == nil {
			return rows
		}
		r.SkipChildren()
		lr, err := d.LineReader(cu)
		if err != nil {
			t.Fatal(err)
		}
		if lr == nil {
			continue
		}
		var entry dwarf.LineEntry
		for {
			if err := lr.Next(&entry); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			if !entry.EndSequence {
				// Clang files an absolute name under directory 0, which debug/dwarf
				// joins to it. GDB and objdump take the name as it is.
				name := strings.TrimPrefix(entry.File.Name, cwd)
				rows[name] = append(rows[name], entry.Line)
			}
		}
	}
}

func TestClangIncludes(t *testing.T) {
	backend := toolchain.ClangBackend{}
	if !backend.Available() {
		t.Skip("clang/ld not available on PATH")
	}
	write := func(t *testing.T, dir, name, text string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	for _, sub := range []string{"plain", "my dir"} {
		t.Run("io64 in "+sub, func(t *testing.T) {
			path := write(t, filepath.Join(t.TempDir(), sub), "prog.s", clangIO64)
			br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
			if br.SourcePath != path {
				t.Errorf("SourcePath = %q, want %q", br.SourcePath, path)
			}
			rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if want := "-42\n0xFFFFFFFFFFFFFFD6\n"; rr.Stdout != want || rr.ExitCode != 0 {
				t.Fatalf("got %+v, want stdout %q", rr, want)
			}
			var lib int
			for file, lines := range lineRows(t, br.BinaryPath) {
				switch {
				case file == path:
					// 11 is `mov eax, 60`: nothing after the include is shifted.
					if lo, hi := slices.Min(lines), slices.Max(lines); lo != 6 || hi != 13 || !slices.Contains(lines, 11) {
						t.Errorf("main file lines = %v, want 6 to 13", lines)
					}
				case filepath.Base(file) == "io64.s":
					lib += len(lines)
				default:
					t.Errorf("line table names %q", file)
				}
			}
			if lib == 0 {
				t.Error("line table has no rows for io64.s")
			}
		})
	}

	// firstDiagnostic builds a program that must fail to assemble.
	firstDiagnostic := func(t *testing.T, path string) toolchain.Diagnostic {
		t.Helper()
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: path})
		if err == nil {
			_ = br.Cleanup()
			t.Fatal("Build succeeded")
		}
		for line := range strings.Lines(br.BuildLog) {
			if d, ok := toolchain.ParseDiagnostic(strings.TrimSuffix(line, "\n")); ok {
				return d
			}
		}
		t.Fatalf("no diagnostic in %q", br.BuildLog)
		return toolchain.Diagnostic{}
	}
	t.Run("error in an included file", func(t *testing.T) {
		dir := t.TempDir()
		lib := write(t, dir, "lib.s", "nop\nnop\nbad eax\n")
		d := firstDiagnostic(t, write(t, dir, "prog.s", "nop\n.include \"lib.s\"\n"))
		if d.File != lib || d.Line != 3 {
			t.Fatalf("got %+v, want %s:3", d, lib)
		}
	})
	t.Run("error in a macro", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "lib.s", ".macro inner x\n bad \\x\n.endm\n.macro outer x\n inner \\x\n.endm\n")
		path := write(t, dir, "prog.s", ".include \"lib.s\"\nnop\n outer 5\n")
		if d := firstDiagnostic(t, path); d.File != path || d.Line != 3 || !strings.Contains(d.Message, "`bad 5`") {
			t.Fatalf("got %+v, want %s:3 about `bad 5`", d, path)
		}
	})
	t.Run("warning in a macro", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s", ".macro m\n.warning \"careful\"\n.endm\n.globl _start\n_start:\n nop\n m\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
		first, _, _ := strings.Cut(br.BuildLog, "\n")
		d, ok := toolchain.ParseDiagnostic(first)
		if !ok || d.File != path || d.Line != 7 || d.Severity != toolchain.SeverityWarning || !strings.HasPrefix(d.Message, "careful") {
			t.Fatalf("build log %q, want a warning at %s:7", br.BuildLog, path)
		}
	})
	t.Run("unclosed macro in an included file", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "lib.s", ".macro m\n nop\n")
		path := write(t, dir, "prog.s", "nop\n.include \"lib.s\"\n")
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: path})
		if err == nil {
			_ = br.Cleanup()
			t.Fatal("Build succeeded")
		}
		if !strings.Contains(br.BuildLog, "Included from "+path+":2:") || strings.Contains(br.BuildLog, "asm-ide-expanded") {
			t.Fatalf("build log %q, want it to name %s:2", br.BuildLog, path)
		}
	})
	t.Run("include found through extra flags", func(t *testing.T) {
		dir := t.TempDir()
		lib := write(t, filepath.Join(dir, "inc"), "lib.s", " nop\n nop\n")
		path := write(t, dir, "prog.s", ".globl _start\n_start:\n.include \"lib.s\"\n nop\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path, ExtraAsm: []string{"-Wa,-I", "-Wa," + filepath.Dir(lib)}})
		rows := lineRows(t, br.BinaryPath)
		if !slices.Equal(rows[lib], []int{1, 2}) || !slices.Equal(rows[path], []int{4}) {
			t.Fatalf("line rows = %v, want 1, 2 of %s and 4 of %s", rows, lib, path)
		}
	})
	t.Run("missing include", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s", "nop\n.include \"none.s\"\n")
		if d := firstDiagnostic(t, path); d.File != path || d.Line != 2 {
			t.Fatalf("got %+v, want %s:2", d, path)
		}
	})
	t.Run("guarded self-include", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s",
			".ifndef G\n.set G, 1\n.include \"prog.s\"\n.globl _start\n_start:\n nop\n.endif\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
		if rows := lineRows(t, br.BinaryPath); !slices.Equal(rows[path], []int{6}) {
			t.Fatalf("line rows = %v, want line 6 of %s", rows, path)
		}
	})
	t.Run("include in a macro", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "lib.s", " nop\n")
		buildClang(t, toolchain.BuildRequest{SourcePath: write(t, dir, "prog.s",
			".globl _start\n_start:\n.macro m\n.include \"lib.s\"\n.endm\nm\n.rept 2\n.include \"lib.s\"\n.endr\n")})
	})
	// Clang reads an unguarded cycle forever, so the caller's deadline has to
	// end it. Without one this test would hang until go test gives up.
	t.Run("unguarded cycle", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s", ".include \"prog.s\"\n")
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		start := time.Now()
		br, err := backend.Build(ctx, toolchain.BuildRequest{SourcePath: path})
		if err == nil {
			_ = br.Cleanup()
			t.Fatal("Build succeeded")
		}
		if br == nil || br.WorkDir != "" {
			t.Fatalf("got %+v, want a result with an empty WorkDir", br)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("Build returned after %v, want at most 5s", took)
		}
	})
	// GAS and plain Clang read each guarded header once, but expansion copies it
	// once per path to it. The build must still work, with a warning.
	t.Run("guarded headers too large to expand", func(t *testing.T) {
		dir := t.TempDir()
		for i := range 24 {
			var b strings.Builder
			fmt.Fprintf(&b, ".ifndef H%d\n.set H%d, 1\n", i, i)
			for j := max(0, i-3); j < i; j++ {
				fmt.Fprintf(&b, ".include \"h%d.s\"\n", j)
			}
			b.WriteString(strings.Repeat("# padding\n", 40) + ".endif\n")
			write(t, dir, fmt.Sprintf("h%d.s", i), b.String())
		}
		path := write(t, dir, "prog.s", ".include \"h23.s\"\n.globl _start\n_start:\n nop\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
		first, _, _ := strings.Cut(br.BuildLog, "\n")
		d, ok := toolchain.ParseDiagnostic(first)
		if !ok || d.File != path || d.Severity != toolchain.SeverityWarning || !strings.Contains(d.Message, "more than 16 MiB") {
			t.Fatalf("build log %q, want a warning about the includes", br.BuildLog)
		}
	})
}

// TestClangIncludeFromCurrentDir: both assemblers look in the current
// directory before any -I directory. It changes directory, so it is not
// parallel.
func TestClangIncludeFromCurrentDir(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	for path, text := range map[string]string{
		filepath.Join(dir, "prog.s"): ".globl _start\n_start:\n.include \"code.s\"\n mov $60, %eax\n syscall\n",
		filepath.Join(dir, "code.s"): " mov $1, %edi\n",
		filepath.Join(cwd, "code.s"): " mov $2, %edi\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(cwd)
	req := toolchain.BuildRequest{SourcePath: filepath.Join(dir, "prog.s")}
	for _, backend := range []toolchain.Backend{toolchain.GASBackend{}, toolchain.ClangBackend{}} {
		if !backend.Available() {
			t.Skipf("%s not available on PATH", backend.Kind())
		}
		br, err := backend.Build(t.Context(), req)
		if err != nil {
			t.Fatalf("%s: %v\n%s", backend.Kind(), err, buildLog(br))
		}
		t.Cleanup(func() { _ = br.Cleanup() })
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		if err != nil || rr.ExitCode != 2 {
			t.Errorf("%s: exit code %+v, %v, want 2", backend.Kind(), rr, err)
		}
	}
}
