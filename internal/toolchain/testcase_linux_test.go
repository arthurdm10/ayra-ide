package toolchain_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const echoNumber = `.intel_syntax noprefix
.include "io64.s"
.text
.global _start
_start:
    GET_DEC rax
    PRINT_DEC rax
    NEWLINE
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRunInputFeedsStdin(t *testing.T) {
	br := buildGAS(t, echoNumber)
	res, err := toolchain.RunInput(t.Context(), br.BinaryPath, nil, "", []byte("42\n"), 5*time.Second)
	require.NoError(t, err, "res %+v, %v", res, err)
	require.Equal(t, "42\n", res.Stdout, "res %+v, %v", res, err)
	require.Equal(t, 0, res.ExitCode, "res %+v, %v", res, err)
	require.False(t, res.Truncated, "res %+v, %v", res, err)
}

func runCase(t *testing.T, src string, tc toolchain.Testcase, timeout time.Duration) toolchain.TestResult {
	t.Helper()
	res, err := toolchain.RunTestcase(t.Context(), buildGAS(t, src).BinaryPath, nil, tc, "", timeout)
	require.NoError(t, err)
	return res
}

func TestRunTestcasePassAndFail(t *testing.T) {
	tc := toolchain.Testcase{Name: "n", Stdin: []byte("42\n"), WantStdout: []byte("42\n")}
	res := runCase(t, echoNumber, tc, 5*time.Second)
	require.True(t, res.Pass, "pass: %+v", res)
	require.Empty(t, res.Diff, "pass: %+v", res)
	require.Equal(t, "n", res.Name, "pass: %+v", res)
	tc.WantStdout = []byte("43\n")
	res = runCase(t, echoNumber, tc, 5*time.Second)
	require.False(t, res.Pass, "stdout: %+v", res)
	require.Equal(t, `stdout line 1: expected "43", got "42"`, res.Diff, "stdout: %+v", res)
	tc.WantStdout, tc.WantExit = []byte("42\n"), 2
	res = runCase(t, echoNumber, tc, 5*time.Second)
	require.False(t, res.Pass, "exit: %+v", res)
	require.Equal(t, "exit code: expected 2, got 0", res.Diff, "exit: %+v", res)
}

func TestRunTestcaseTimesOut(t *testing.T) {
	start := time.Now()
	res := runCase(t, ".global _start\n_start: jmp _start\n", toolchain.Testcase{}, 300*time.Millisecond)
	elapsed := time.Since(start)
	require.True(t, res.TimedOut, "%+v after %s", res, elapsed)
	require.False(t, res.Pass, "%+v after %s", res, elapsed)
	require.Equal(t, "timed out after 300ms", res.Diff, "%+v after %s", res, elapsed)
	require.LessOrEqual(t, elapsed, 3*time.Second, "%+v", res)
}

// 1 MiB + 1 newline of output: the capped capture equals the expected text.
func TestRunTestcaseTruncatedOutputFails(t *testing.T) {
	src := `.intel_syntax noprefix
.global _start
_start:
    mov r12d, 1048577
1:  mov eax, 1
    mov edi, 1
    lea rsi, [rip + nl]
    mov edx, 1
    syscall
    dec r12d
    jnz 1b
    mov eax, 60
    xor edi, edi
    syscall
nl: .byte 10
`
	res := runCase(t, src, toolchain.Testcase{WantStdout: []byte(strings.Repeat("\n", 1<<20))}, 30*time.Second)
	require.True(t, res.Truncated, "truncated %v pass %v diff %.80q", res.Truncated, res.Pass, res.Diff)
	require.False(t, res.Pass, "truncated %v pass %v diff %.80q", res.Truncated, res.Pass, res.Diff)
	require.True(t, strings.HasPrefix(res.Diff, "output exceeded 1 MiB"), "truncated %v pass %v diff %.80q", res.Truncated, res.Pass, res.Diff)
}

func TestRunTestcaseSignalExit(t *testing.T) {
	res := runCase(t, ".global _start\n_start: ud2\n", toolchain.Testcase{}, 5*time.Second)
	require.False(t, res.Pass, "%+v", res)
	require.Contains(t, res.Diff, "got -1 (killed by a signal)", "%+v", res)
}

// The parent exits 0 at once; its child would run until killed.
func TestRunTestcaseKillsForkedChild(t *testing.T) {
	br := buildGAS(t, `.intel_syntax noprefix
.global _start
_start:
    mov eax, 57
    syscall
    test eax, eax
1:  jz 1b
    mov eax, 60
    xor edi, edi
    syscall
`)
	res, err := toolchain.RunTestcase(t.Context(), br.BinaryPath, nil, toolchain.Testcase{Name: "fork"}, "", 5*time.Second)
	require.NoError(t, err, "%+v, %v", res, err)
	require.True(t, res.Pass, "%+v, %v", res, err)
	// Killing is asynchronous in the kernel.
	for range 100 {
		if !isRunning(t, br.BinaryPath) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.FailNow(t, "the forked child is still running")
}

func isRunning(t *testing.T, binary string) bool {
	t.Helper()
	links, err := filepath.Glob("/proc/[0-9]*/exe")
	require.NoError(t, err)
	return slices.ContainsFunc(links, func(l string) bool {
		target, err := os.Readlink(l)
		return err == nil && target == binary
	})
}
