package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// sayHi writes "hi\n" and exits 0.
const sayHi = `.intel_syntax noprefix
.global _start
_start:
    mov eax, 1
    mov edi, 1
    lea rsi, [rip + msg]
    mov edx, 3
    syscall
    mov eax, 60
    xor edi, edi
    syscall
msg: .ascii "hi\n"
`

// testWorkspace opens a folder holding prog.s plus files and returns the
// controller with prog.s active.
func testWorkspace(t *testing.T, src string, files map[string]string) *Controller {
	t.Helper()
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}
	root := t.TempDir()
	files["prog.s"] = src
	for name, content := range files {
		p := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{backend}, nil)
	waitForWorkspaceOpen(t, ctrl, root)
	return ctrl
}

func runTestcases(t *testing.T, ctrl *Controller) StateSnapshot {
	t.Helper()
	ctrl.RunTestcases(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	waitUntil(t, 20*time.Second, "testcases done", func() bool { return !ctrl.Snapshot().Busy })
	return ctrl.Snapshot()
}

func testLines(logs []string) []string {
	return slices.DeleteFunc(slices.Clone(logs), func(l string) bool { return !strings.HasPrefix(l, "[test] ") })
}

func TestRunTestcasesLogsResults(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{"tests/bad.out": "no\n", "tests/good.out": "hi\n"}))
	lines := testLines(s.Logs)
	require.Len(t, lines, 3, "lines = %q", lines)
	require.Equal(t, `[test] FAIL bad: stdout line 1: expected "no", got "hi"`, lines[0], "lines = %q", lines)
	require.True(t, strings.HasPrefix(lines[1], "[test] PASS good ("), "lines = %q", lines)
	require.Equal(t, "[test] 1/2 testcases passed", lines[2], "lines = %q", lines)
	require.Equal(t, statusErr, s.StatusKind)
	require.Equal(t, "Testcases: 1/2 passed", s.StatusText)
}

func TestRunTestcasesAllPassStatusOK(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{"tests/good.out": "hi\n"}))
	require.Equal(t, statusOk, s.StatusKind, "lines = %q", testLines(s.Logs))
	require.Equal(t, "Testcases: 1/1 passed", s.StatusText, "lines = %q", testLines(s.Logs))
}

func TestRunTestcasesNoFolder(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, nil)
	s := runTestcases(t, ctrl)
	require.Equal(t, []string{"[test] open a folder to run testcases (expects a tests/ directory)"}, testLines(s.Logs))
}

func TestRunTestcasesNoCases(t *testing.T) {
	for name, files := range map[string]map[string]string{"missing": {}, "empty": {"tests/readme": ""}} {
		s := runTestcases(t, testWorkspace(t, sayHi, files))
		want := []string{"[test] no testcases in tests/ (add NAME.out, optional NAME.in and NAME.exit)"}
		assert.Equal(t, want, testLines(s.Logs), "%s", name)
	}
}

func TestRunTestcasesUsesTestsDir(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{
		".ayra.json":  `{"tests_dir":"cases"}`,
		"cases/c.out": "hi\n",
	}))
	require.Equal(t, "Testcases: 1/1 passed", s.StatusText, "lines = %q", testLines(s.Logs))
}

func TestRunTestcasesBuildErrorReportsDiagnostics(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, "bogus\n", map[string]string{"tests/good.out": "hi\n"}))
	require.Empty(t, testLines(s.Logs))
	require.NotEmpty(t, s.Diagnostics)
	require.Equal(t, statusErr, s.StatusKind)
}

func TestShowSizeReportLogsTables(t *testing.T) {
	ctrl := testWorkspace(t, sayHi, map[string]string{})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctrl.ShowSizeReport(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	waitUntil(t, 20*time.Second, "report", func() bool { return !ctrl.Snapshot().Busy })

	lines := slices.DeleteFunc(slices.Clone(ctrl.Snapshot().Logs), func(l string) bool { return !strings.HasPrefix(l, "[size] ") })
	out := strings.Join(lines, "\n")
	require.Contains(t, out, "[size] .text ", "lines = %q", lines)
	require.Contains(t, out, "[size] total ", "lines = %q", lines)
	left, err := os.ReadDir(tmp)
	require.NoError(t, err, "build directory left behind")
	require.Empty(t, left, "build directory left behind")
}

func TestRunTestcasesInWorkspaceRoot(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{".ayra.json": `{"tests_dir":"."}`, "c.out": "hi\n"}))
	require.Equal(t, "Testcases: 1/1 passed", s.StatusText, "lines = %q", testLines(s.Logs))
}

func TestRunTestcasesPassesProjectArgs(t *testing.T) {
	const exitArgc = ".global _start\n_start:\n mov (%rsp), %rdi\n mov $60, %eax\n syscall\n"
	s := runTestcases(t, testWorkspace(t, exitArgc, map[string]string{
		".ayra.json":   `{"args":["5","6"]}`,
		"tests/a.out":  "",
		"tests/a.exit": "3",
	}))
	require.Equal(t, "Testcases: 1/1 passed", s.StatusText, "lines = %q", testLines(s.Logs))
}

func TestStopDebugEndsTestcases(t *testing.T) {
	ctrl := testWorkspace(t, ".global _start\n_start: jmp _start\n", map[string]string{"tests/a.out": "", "tests/b.out": ""})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctrl.RunTestcases(ctrl.Snapshot().ActiveContent, activeTab(ctrl))
	waitUntil(t, 10*time.Second, "program built", func() bool {
		built, _ := filepath.Glob(filepath.Join(tmp, "*", "main"))
		return len(built) > 0
	})
	{
		s := ctrl.Snapshot()
		require.True(t, s.TestsRunning, "TestsRunning")
		require.False(t, s.ProgramRunning, "ProgramRunning")
	}
	ctrl.InterruptDebug() // no terminal to interrupt
	ctrl.StopDebug()
	waitUntil(t, 5*time.Second, "batch stopped", func() bool { return !ctrl.Snapshot().Busy })
	s := ctrl.Snapshot()
	require.False(t, s.TestsRunning, "TestsRunning")
	require.Equal(t, "Testcases stopped", s.StatusText)
	require.Equal(t, []string{"[test] stopped"}, testLines(s.Logs))
}
