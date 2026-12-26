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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/pty"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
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
	require.NoError(t, err, "GASBackend.Build failed\nlog:\n%s", buildLog(br))
	require.Equal(t, toolchain.KindGAS, br.Assembler, "expected assembler")
	require.Positive(t, br.BinarySize, "expected positive ELF binary size")

	rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
	require.NoError(t, err, "Run failed")
	require.False(t, rr.TimedOut, "binary unexpectedly timed out")
	const wantStdout = "Hello from x86-64 Assembly!\n"
	require.Equal(t, wantStdout, rr.Stdout, "unexpected stdout")
	require.Equal(t, 15, rr.ExitCode, "expected exit code 15")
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
	require.NoError(t, err, "NASMBackend.Build failed\nlog:\n%s", buildLog(br))

	rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
	require.NoError(t, err, "Run failed")
	require.False(t, rr.TimedOut, "binary unexpectedly timed out")
	require.Equal(t, "Hello from x86-64 Assembly!\n", rr.Stdout, "unexpected stdout")
	require.Equal(t, 15, rr.ExitCode, "expected exit code 15")
}

func TestGASBackendBuildErrorCleansUpWorkDir(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}

	br, err := backend.Build(t.Context(), toolchain.BuildRequest{
		Source: ".intel_syntax noprefix\n.global _start\n_start:\n    not_a_real_opcode rax, rbx\n",
	})
	if err == nil && br != nil {
		_ = br.Cleanup()
	}
	require.Error(t, err, "expected build error for invalid assembly")
	require.NotNil(t, br, "expected non-empty BuildLog on assembly error")
	require.NotEmpty(t, br.BuildLog, "expected non-empty BuildLog on assembly error")
	require.Empty(t, br.WorkDir, "expected WorkDir cleared after failed build, got WorkDir")
	require.NotEmpty(t, br.SourcePath, "expected SourcePath retained after failed build so diagnostics can map to the source tab")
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
	require.NoError(t, err, "build infinite-loop fixture failed")

	t.Run("timeout", func(t *testing.T) {
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 150*time.Millisecond)
		require.NoError(t, err, "Run returned unexpected error on timeout")
		require.True(t, rr.TimedOut, "expected TimedOut=true, got %+v", rr)
		require.Equal(t, -1, rr.ExitCode, "expected ExitCode=-1 on timeout")
	})

	t.Run("parent_cancel", func(t *testing.T) {
		parent, cancel := context.WithCancel(t.Context())
		time.AfterFunc(80*time.Millisecond, cancel)

		_, err := toolchain.Run(parent, br.BinaryPath, 5*time.Second)
		require.ErrorIs(t, err, context.Canceled, "expected context.Canceled on parent cancellation")
	})
}

func TestNewLinuxBackends(t *testing.T) {
	backends := toolchain.NewLinuxBackends()
	for _, b := range backends {
		require.True(t, b.Available(), "NewLinuxBackends returned unavailable backend %q", b.Kind())
	}
	if (toolchain.ClangBackend{}).Available() {
		last := backends[len(backends)-1].Kind()
		require.Equal(t, toolchain.KindClang, last, "last backend = %q, want clang: it is never a default", last)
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
		for _, name := range []string{"main", "main.o", "main.lst", "_ayra_inc", "ayra-ide-expanded.s"} {
			t.Run(string(backend.Kind())+"/"+name, func(t *testing.T) {
				t.Parallel()
				src := sources[backend.Kind()]
				br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: src, SourcePath: name})
				require.NoError(t, err, "Build\nlog:\n%s", buildLog(br))
				t.Cleanup(func() { _ = br.Cleanup() })
				got, err := os.ReadFile(br.SourcePath)
				assert.NoError(t, err, "source after the build = %q", got)
				assert.Equal(t, src, string(got), "source after the build = %q", got)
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
	require.NoError(t, err, "ClangBackend.Build failed\nlog:\n%s", buildLog(br))
	return br
}

func TestClangBackendBuildAndRun(t *testing.T) {
	start, _ := toolchain.TemplateByID("gas-start")
	libc, _ := toolchain.TemplateByID("gas-main")
	onDisk := func(name, src string) string {
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, []byte(src), 0o600))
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
			assert.Equal(t, toolchain.KindClang, br.Assembler)
			assert.Empty(t, br.ListingPath)
			rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
			require.NoError(t, err)
			require.False(t, rr.TimedOut, "got %+v, want exit code %d and the greeting", rr, tt.wantExit)
			require.Equal(t, tt.wantExit, rr.ExitCode, "got %+v, want exit code %d and the greeting", rr, tt.wantExit)
			require.Equal(t, "Hello from x86-64 Assembly!\n", rr.Stdout, "got %+v, want exit code %d and the greeting", rr, tt.wantExit)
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
	}
	require.Error(t, err, "Build accepted an unknown instruction")
	require.NotNil(t, br)
	require.Empty(t, br.WorkDir)
	first, _, _ := strings.Cut(br.BuildLog, "\n")
	got, ok := toolchain.ParseDiagnostic(first)
	want := toolchain.Diagnostic{
		File: br.SourcePath, Line: 1, Col: 1,
		Severity: toolchain.SeverityError, Message: "invalid instruction mnemonic 'bad'",
	}
	require.True(t, ok, "ParseDiagnostic(%q) = %+v, %v, want %+v", first, got, ok, want)
	require.Equal(t, want, got, "ParseDiagnostic(%q) = %+v, %v, want %+v", first, got, ok, want)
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
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600))
			}
			br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: filepath.Join(dir, "main.s")})
			if err == nil {
				_ = br.Cleanup()
			}
			require.Error(t, err, "Build accepted an undefined symbol in a subtraction")
			first, _, _ := strings.Cut(br.BuildLog, "\n")
			got, ok := toolchain.ParseDiagnostic(first)
			require.True(t, ok, "ParseDiagnostic(%q) = %+v, %v, want %s:%d", first, got, ok, tt.wantFile, tt.wantLine)
			require.Equal(t, filepath.Join(dir, tt.wantFile), got.File, "ParseDiagnostic(%q) = %+v, %v, want %s:%d", first, got, ok, tt.wantFile, tt.wantLine)
			require.Equal(t, tt.wantLine, got.Line, "ParseDiagnostic(%q) = %+v, %v, want %s:%d", first, got, ok, tt.wantFile, tt.wantLine)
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
		require.True(t, ok, "missing gas-start template")
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			Source:   tmpl.Source,
			LinkLibc: tmpl.LinkLibc,
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		require.NoError(t, err, "build gas-start failed\nlog:\n%s", buildLog(br))
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		require.NoError(t, err, "run gas-start failed")
		require.False(t, rr.TimedOut, "unexpected gas-start result: %+v", rr)
		require.Equal(t, 15, rr.ExitCode, "unexpected gas-start result: %+v", rr)
		require.Equal(t, wantStdout, rr.Stdout, "unexpected gas-start result: %+v", rr)
	})

	t.Run("gas-main", func(t *testing.T) {
		tmpl, ok := toolchain.TemplateByID("gas-main")
		require.True(t, ok, "missing gas-main template")
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			Source:   tmpl.Source,
			LinkLibc: tmpl.LinkLibc,
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		require.NoError(t, err, "build gas-main failed\nlog:\n%s", buildLog(br))
		require.NotContains(t, strings.ToLower(br.BuildLog), "executable stack", "unexpected executable-stack warning in gas-main BuildLog:\n%s", br.BuildLog)
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		require.NoError(t, err, "run gas-main failed")
		require.False(t, rr.TimedOut, "unexpected gas-main result: %+v", rr)
		require.Equal(t, 0, rr.ExitCode, "unexpected gas-main result: %+v", rr)
		require.Equal(t, wantStdout, rr.Stdout, "unexpected gas-main result: %+v", rr)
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
	require.NoError(t, os.MkdirAll(incDir, 0o755), "mkdir inc")
	require.NoError(t, os.MkdirAll(srcDir, 0o755), "mkdir src")

	const incSrc = ".equ EXIT_VAL, 42\n"
	require.NoError(t, os.WriteFile(filepath.Join(incDir, "consts.inc"), []byte(incSrc), 0o600), "write consts.inc")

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
	require.NoError(t, os.WriteFile(srcPath, []byte(mainSrc), 0o600), "write main.s")

	t.Run("on_disk_source_path", func(t *testing.T) {
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{
			SourcePath:   srcPath,
			WorkDir:      projDir,
			IncludePaths: []string{"inc"},
		})
		if br != nil {
			t.Cleanup(func() { _ = br.Cleanup() })
		}
		require.NoError(t, err, "build on-disk source failed\nlog:\n%s", buildLog(br))
		require.Equal(t, srcPath, br.SourcePath, "expected SourcePath")
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		require.NoError(t, err, "run failed")
		require.Equal(t, 42, rr.ExitCode, "expected exit code 42")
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
		require.NoError(t, err, "build unsaved source failed\nlog:\n%s", buildLog(br))
		require.NotEqual(t, srcPath, br.SourcePath, "expected temp SourcePath distinct from on-disk")
		require.Equal(t, "main.s", filepath.Base(br.SourcePath), "expected temp source filename main.s, got %q", br.SourcePath)
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		require.NoError(t, err, "run failed")
		require.Equal(t, 42, rr.ExitCode, "expected exit code 42")
	})

	t.Run("empty_source_and_source_path_fails", func(t *testing.T) {
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{})
		if err == nil && br != nil {
			_ = br.Cleanup()
		}
		require.Error(t, err, "expected error when both Source and SourcePath are empty")
	})
}

func TestRunArgsPassesArgumentsAndWorkDir(t *testing.T) {
	t.Run("arguments", func(t *testing.T) {
		echoBin, err := exec.LookPath("echo")
		require.NoError(t, err, "echo not available on PATH")
		rr, err := toolchain.RunArgs(t.Context(), echoBin, []string{"alpha", "beta gamma"}, "", 5*time.Second)
		require.NoError(t, err, "RunArgs(echo) failed")
		require.Equal(t, 0, rr.ExitCode, "unexpected echo result")
		require.Equal(t, "alpha beta gamma\n", rr.Stdout, "unexpected echo result")
	})

	t.Run("workdir", func(t *testing.T) {
		pwdBin, err := exec.LookPath("pwd")
		require.NoError(t, err, "pwd not available on PATH")
		dir := t.TempDir()
		resolvedDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			resolvedDir = dir
		}
		rr, err := toolchain.RunArgs(t.Context(), pwdBin, nil, dir, 5*time.Second)
		require.NoError(t, err, "RunArgs(pwd) failed")
		got := strings.TrimSpace(rr.Stdout)
		require.Equal(t, 0, rr.ExitCode, "expected pwd")
		require.Equal(t, resolvedDir, got, "expected pwd")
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
	require.NoError(t, err, "build fixture failed\nlog:\n%s", buildLog(br))
	return br
}

// openConsole opens a pty and copies everything the master reads into a
// buffer whose snapshot the returned func reports.
func openConsole(t *testing.T) (master, slave *os.File, output func() string) {
	t.Helper()
	master, slave, err := pty.Open()
	require.NoError(t, err, "pty.Open")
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
	_, err := master.WriteString("abc\n")
	require.NoError(t, err, "master write")

	var r result
	select {
	case r = <-res:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "RunConsole did not return")
	}
	require.NoError(t, r.err, "RunConsole = %+v, %v; want exit 0", r.rr, r.err)
	require.Equal(t, 0, r.rr.ExitCode, "RunConsole = %+v, %v; want exit 0", r.rr, r.err)
	require.False(t, r.rr.TimedOut, "RunConsole = %+v, %v; want exit 0", r.rr, r.err)
	deadline := time.Now().Add(2 * time.Second)
	for strings.Count(output(), "abc") < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := output()
	require.Equal(t, 2, strings.Count(got, "abc"), "master output %q, want \"abc\" twice (echo + program)", got)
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
			require.NoError(t, r.err, "RunConsole after ^C = %+v, %v; want ExitCode -1", r.rr, r.err)
			require.Equal(t, -1, r.rr.ExitCode, "RunConsole after ^C = %+v, %v; want ExitCode -1", r.rr, r.err)
			require.False(t, r.rr.TimedOut, "RunConsole after ^C = %+v, %v; want ExitCode -1", r.rr, r.err)
			return
		case <-tick.C:
			_, _ = master.WriteString("\x03")
		case <-deadline:
			require.FailNow(t, "^C did not end the run within 2s")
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
			if err == nil && res != nil {
				_ = res.Cleanup()
			}
			require.Error(t, err, "expected build failure")
			require.NotNil(t, res, "expected res.SourcePath set on failure")
			require.NotEmpty(t, res.SourcePath, "expected res.SourcePath set on failure")
			require.Empty(t, res.WorkDir, "expected res.WorkDir empty on failure")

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
			require.True(t, matched, "no diagnostic matched File=%q Line=%d contain=%q in log:\n%s",
				res.SourcePath, tc.wantLine, tc.wantContain, res.BuildLog)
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
			require.NoError(t, err, "Build:\n%s", br.BuildLog)
			t.Cleanup(func() { _ = br.Cleanup() })

			require.NotEmpty(t, br.ListingPath)
			require.Equal(t, br.WorkDir, filepath.Dir(br.ListingPath))
			text, err := os.ReadFile(br.ListingPath)
			require.NoError(t, err, "listing unreadable or empty")
			require.NotEmpty(t, text, "listing unreadable or empty")
			require.NotEmpty(t, toolchain.ParseListing(backend.Kind(), string(text), src), "ParseListing found no bytes in the listing:\n%s", text)
			require.NoError(t, br.Cleanup())
			_, err = os.Stat(br.ListingPath)
			require.ErrorIs(t, err, os.ErrNotExist, "listing survived Cleanup")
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
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	d, err := f.DWARF()
	require.NoError(t, err)
	cwd, err := os.Getwd()
	require.NoError(t, err)
	rows := make(map[string][]int)
	for r := d.Reader(); ; {
		cu, err := r.Next()
		require.NoError(t, err)
		if cu == nil {
			return rows
		}
		r.SkipChildren()
		lr, err := d.LineReader(cu)
		require.NoError(t, err)
		if lr == nil {
			continue
		}
		var entry dwarf.LineEntry
		for {
			err := lr.Next(&entry)
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err)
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
		require.NoError(t, os.MkdirAll(dir, 0o755))
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return path
	}

	for _, sub := range []string{"plain", "my dir"} {
		t.Run("io64 in "+sub, func(t *testing.T) {
			path := write(t, filepath.Join(t.TempDir(), sub), "prog.s", clangIO64)
			br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
			assert.Equal(t, path, br.SourcePath)
			rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
			require.NoError(t, err)
			want := "-42\n0xFFFFFFFFFFFFFFD6\n"
			require.Equal(t, want, rr.Stdout)
			require.Equal(t, 0, rr.ExitCode)
			var lib int
			for file, lines := range lineRows(t, br.BinaryPath) {
				switch {
				case file == path:
					// 11 is `mov eax, 60`: nothing after the include is shifted.
					lo, hi := slices.Min(lines), slices.Max(lines)
					assert.Equal(t, 6, lo, "main file lines")
					assert.Equal(t, 13, hi, "main file lines")
					assert.Contains(t, lines, 11, "main file lines")
				case filepath.Base(file) == "io64.s":
					lib += len(lines)
				default:
					assert.Fail(t, fmt.Sprintf("line table names %q", file))
				}
			}
			assert.NotEqual(t, 0, lib, "line table has no rows for io64.s")
		})
	}

	// firstDiagnostic builds a program that must fail to assemble.
	firstDiagnostic := func(t *testing.T, path string) toolchain.Diagnostic {
		t.Helper()
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: path})
		if err == nil {
			_ = br.Cleanup()
		}
		require.Error(t, err, "Build succeeded")
		for line := range strings.Lines(br.BuildLog) {
			if d, ok := toolchain.ParseDiagnostic(strings.TrimSuffix(line, "\n")); ok {
				return d
			}
		}
		require.FailNow(t, fmt.Sprintf("no diagnostic in %q", br.BuildLog))
		return toolchain.Diagnostic{}
	}
	t.Run("error in an included file", func(t *testing.T) {
		dir := t.TempDir()
		lib := write(t, dir, "lib.s", "nop\nnop\nbad eax\n")
		d := firstDiagnostic(t, write(t, dir, "prog.s", "nop\n.include \"lib.s\"\n"))
		require.Equal(t, lib, d.File)
		require.Equal(t, 3, d.Line)
	})
	t.Run("error in a macro", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "lib.s", ".macro inner x\n bad \\x\n.endm\n.macro outer x\n inner \\x\n.endm\n")
		path := write(t, dir, "prog.s", ".include \"lib.s\"\nnop\n outer 5\n")
		d := firstDiagnostic(t, path)
		require.Equal(t, path, d.File)
		require.Equal(t, 3, d.Line)
		require.Contains(t, d.Message, "`bad 5`")
	})
	t.Run("warning in a macro", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s", ".macro m\n.warning \"careful\"\n.endm\n.globl _start\n_start:\n nop\n m\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
		first, _, _ := strings.Cut(br.BuildLog, "\n")
		d, ok := toolchain.ParseDiagnostic(first)
		require.True(t, ok, "build log %q, want a warning at %s:7", br.BuildLog, path)
		require.Equal(t, path, d.File, "build log %q, want a warning at %s:7", br.BuildLog, path)
		require.Equal(t, 7, d.Line, "build log %q", br.BuildLog)
		require.Equal(t, toolchain.SeverityWarning, d.Severity, "build log %q", br.BuildLog)
		require.True(t, strings.HasPrefix(d.Message, "careful"), "build log %q", br.BuildLog)
	})
	t.Run("unclosed macro in an included file", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "lib.s", ".macro m\n nop\n")
		path := write(t, dir, "prog.s", "nop\n.include \"lib.s\"\n")
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: path})
		if err == nil {
			_ = br.Cleanup()
		}
		require.Error(t, err, "Build succeeded")
		require.Contains(t, br.BuildLog, "Included from "+path+":2:", "build log %q, want it to name %s:2", br.BuildLog, path)
		require.NotContains(t, br.BuildLog, "ayra-ide-expanded", "build log %q, want it to name %s:2", br.BuildLog, path)
	})
	t.Run("include found through extra flags", func(t *testing.T) {
		dir := t.TempDir()
		lib := write(t, filepath.Join(dir, "inc"), "lib.s", " nop\n nop\n")
		path := write(t, dir, "prog.s", ".globl _start\n_start:\n.include \"lib.s\"\n nop\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path, ExtraAsm: []string{"-Wa,-I", "-Wa," + filepath.Dir(lib)}})
		rows := lineRows(t, br.BinaryPath)
		require.Equal(t, []int{1, 2}, rows[lib], "line rows = %v, want 1, 2 of %s and 4 of %s", rows, lib, path)
		require.Equal(t, []int{4}, rows[path], "line rows = %v, want 1, 2 of %s and 4 of %s", rows, lib, path)
	})
	t.Run("missing include", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s", "nop\n.include \"none.s\"\n")
		d := firstDiagnostic(t, path)
		require.Equal(t, path, d.File)
		require.Equal(t, 2, d.Line)
	})
	t.Run("guarded self-include", func(t *testing.T) {
		path := write(t, t.TempDir(), "prog.s",
			".ifndef G\n.set G, 1\n.include \"prog.s\"\n.globl _start\n_start:\n nop\n.endif\n")
		br := buildClang(t, toolchain.BuildRequest{SourcePath: path})
		rows := lineRows(t, br.BinaryPath)
		require.Equal(t, []int{6}, rows[path], "line rows = %v, want line 6 of %s", rows, path)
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
		}
		require.Error(t, err, "Build succeeded")
		require.NotNil(t, br)
		require.Empty(t, br.WorkDir)
		took := time.Since(start)
		require.LessOrEqual(t, took, 5*time.Second, "Build returned after %v, want at most 5s", took)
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
		require.True(t, ok, "build log %q, want a warning about the includes", br.BuildLog)
		require.Equal(t, path, d.File, "build log %q, want a warning about the includes", br.BuildLog)
		require.Equal(t, toolchain.SeverityWarning, d.Severity, "build log %q, want a warning about the includes", br.BuildLog)
		require.Contains(t, d.Message, "more than 16 MiB", "build log %q, want a warning about the includes", br.BuildLog)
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
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	t.Chdir(cwd)
	req := toolchain.BuildRequest{SourcePath: filepath.Join(dir, "prog.s")}
	for _, backend := range []toolchain.Backend{toolchain.GASBackend{}, toolchain.ClangBackend{}} {
		if !backend.Available() {
			t.Skipf("%s not available on PATH", backend.Kind())
		}
		br, err := backend.Build(t.Context(), req)
		require.NoError(t, err, "%s\n%s", backend.Kind(), buildLog(br))
		t.Cleanup(func() { _ = br.Cleanup() })
		rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
		if assert.NoError(t, err, "%s", backend.Kind()) {
			assert.Equal(t, 2, rr.ExitCode, "%s: exit code %+v", backend.Kind(), rr)
		}
	}
}
