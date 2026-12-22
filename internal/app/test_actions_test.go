package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/toolchain"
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
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{backend}, nil)
	waitForWorkspaceOpen(t, ctrl, root)
	return ctrl
}

func runTestcases(t *testing.T, ctrl *Controller) StateSnapshot {
	t.Helper()
	ctrl.RunTestcases(ctrl.Snapshot().ActiveContent)
	waitUntil(t, 20*time.Second, "testcases done", func() bool { return !ctrl.Snapshot().Busy })
	return ctrl.Snapshot()
}

func testLines(logs []string) []string {
	return slices.DeleteFunc(slices.Clone(logs), func(l string) bool { return !strings.HasPrefix(l, "[test] ") })
}

func TestRunTestcasesLogsResults(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{"tests/bad.out": "no\n", "tests/good.out": "hi\n"}))
	lines := testLines(s.Logs)
	if len(lines) != 3 ||
		lines[0] != `[test] FAIL bad: stdout line 1: expected "no", got "hi"` ||
		!strings.HasPrefix(lines[1], "[test] PASS good (") ||
		lines[2] != "[test] 1/2 testcases passed" {
		t.Fatalf("lines = %q", lines)
	}
	if s.StatusKind != statusErr || s.StatusText != "Testcases: 1/2 passed" {
		t.Fatalf("status = %s %q", s.StatusKind, s.StatusText)
	}
}

func TestRunTestcasesAllPassStatusOK(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{"tests/good.out": "hi\n"}))
	if s.StatusKind != statusOk || s.StatusText != "Testcases: 1/1 passed" {
		t.Fatalf("status = %s %q %q", s.StatusKind, s.StatusText, testLines(s.Logs))
	}
}

func TestRunTestcasesNoFolder(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), []toolchain.Backend{toolchain.GASBackend{}}, nil)
	s := runTestcases(t, ctrl)
	if want := []string{"[test] open a folder to run testcases (expects a tests/ directory)"}; !slices.Equal(testLines(s.Logs), want) {
		t.Fatalf("lines = %q", testLines(s.Logs))
	}
}

func TestRunTestcasesNoCases(t *testing.T) {
	for name, files := range map[string]map[string]string{"missing": {}, "empty": {"tests/readme": ""}} {
		s := runTestcases(t, testWorkspace(t, sayHi, files))
		want := []string{"[test] no testcases in tests/ (add NAME.out, optional NAME.in and NAME.exit)"}
		if !slices.Equal(testLines(s.Logs), want) {
			t.Errorf("%s: lines = %q", name, testLines(s.Logs))
		}
	}
}

func TestRunTestcasesUsesTestsDir(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{
		".asmide.json": `{"tests_dir":"cases"}`,
		"cases/c.out":  "hi\n",
	}))
	if s.StatusText != "Testcases: 1/1 passed" {
		t.Fatalf("status = %q %q", s.StatusText, testLines(s.Logs))
	}
}

func TestRunTestcasesBuildErrorReportsDiagnostics(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, "bogus\n", map[string]string{"tests/good.out": "hi\n"}))
	if len(testLines(s.Logs)) != 0 || len(s.Diagnostics) == 0 || s.StatusKind != statusErr {
		t.Fatalf("lines %q diags %v status %s", testLines(s.Logs), s.Diagnostics, s.StatusKind)
	}
}

func TestShowSizeReportLogsTables(t *testing.T) {
	ctrl := testWorkspace(t, sayHi, map[string]string{})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctrl.ShowSizeReport(ctrl.Snapshot().ActiveContent)
	waitUntil(t, 20*time.Second, "report", func() bool { return !ctrl.Snapshot().Busy })

	lines := slices.DeleteFunc(slices.Clone(ctrl.Snapshot().Logs), func(l string) bool { return !strings.HasPrefix(l, "[size] ") })
	out := strings.Join(lines, "\n")
	if !strings.Contains(out, "[size] .text ") || !strings.Contains(out, "[size] total ") {
		t.Fatalf("lines = %q", lines)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Fatalf("build directory left behind: %v, %v", left, err)
	}
}

func TestRunTestcasesInWorkspaceRoot(t *testing.T) {
	s := runTestcases(t, testWorkspace(t, sayHi, map[string]string{".asmide.json": `{"tests_dir":"."}`, "c.out": "hi\n"}))
	if s.StatusText != "Testcases: 1/1 passed" {
		t.Fatalf("status = %q %q", s.StatusText, testLines(s.Logs))
	}
}

func TestRunTestcasesPassesProjectArgs(t *testing.T) {
	const exitArgc = ".global _start\n_start:\n mov (%rsp), %rdi\n mov $60, %eax\n syscall\n"
	s := runTestcases(t, testWorkspace(t, exitArgc, map[string]string{
		".asmide.json": `{"args":["5","6"]}`,
		"tests/a.out":  "",
		"tests/a.exit": "3",
	}))
	if s.StatusText != "Testcases: 1/1 passed" {
		t.Fatalf("status = %q %q", s.StatusText, testLines(s.Logs))
	}
}

func TestStopDebugEndsTestcases(t *testing.T) {
	ctrl := testWorkspace(t, ".global _start\n_start: jmp _start\n", map[string]string{"tests/a.out": "", "tests/b.out": ""})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctrl.RunTestcases(ctrl.Snapshot().ActiveContent)
	waitUntil(t, 10*time.Second, "program built", func() bool {
		built, _ := filepath.Glob(filepath.Join(tmp, "*", "main"))
		return len(built) > 0
	})
	if s := ctrl.Snapshot(); !s.TestsRunning || s.ProgramRunning {
		t.Fatalf("TestsRunning %v, ProgramRunning %v", s.TestsRunning, s.ProgramRunning)
	}
	ctrl.InterruptDebug() // no terminal to interrupt
	ctrl.StopDebug()
	waitUntil(t, 5*time.Second, "batch stopped", func() bool { return !ctrl.Snapshot().Busy })
	s := ctrl.Snapshot()
	if s.TestsRunning || s.StatusText != "Testcases stopped" || !slices.Equal(testLines(s.Logs), []string{"[test] stopped"}) {
		t.Fatalf("TestsRunning %v, status %q, lines %q", s.TestsRunning, s.StatusText, testLines(s.Logs))
	}
}
