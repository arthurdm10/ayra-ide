package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/app"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
)

func realDeps() Deps {
	return Deps{Backends: toolchain.NewLinuxBackends(), Engine: debug.NewGDBEngine()}
}

func writeSource(t *testing.T, name, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func runJSON(t *testing.T, opts SnapshotOptions) (app.HeadlessSnapshot, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunSnapshot(context.Background(), opts, realDeps(), &out, &errOut)
	var h app.HeadlessSnapshot
	if err := json.Unmarshal(out.Bytes(), &h); err != nil {
		t.Fatalf("exit %d, bad JSON: %v\nstdout: %s\nstderr: %s", code, err, out.String(), errOut.String())
	}
	return h, code
}

func reg(t *testing.T, h app.HeadlessSnapshot, name string) app.Hex64 {
	t.Helper()
	for _, r := range h.Registers {
		if r.Name == name {
			return r.Value
		}
	}
	t.Fatalf("no register %s in %+v", name, h)
	return 0
}

const addProg = `.intel_syntax noprefix
.global _start
_start:
    mov rax, 5
    add rax, 7
    mov eax, 60
    xor edi, edi
    syscall
`

func TestRunSnapshotAtBreakpoint(t *testing.T) {
	// The line is repeated: a toggled breakpoint would cancel itself.
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", addProg), Breaks: []int{6, 6}})
	if code != 0 || h.Schema != 1 || h.Assembler != "gas" || h.State != "stopped" || h.Line != 6 {
		t.Fatalf("exit %d, %+v", code, h)
	}
	if got := reg(t, h, "rax"); got != 0xc {
		t.Fatalf("rax = %#x, want 0xc", got)
	}
	if h.Memory != nil {
		t.Fatalf("memory without MemExpr: %+v", h.Memory)
	}
}

func TestRunSnapshotBreakOnFirstInstruction(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", addProg), Breaks: []int{4}})
	if code != 0 || h.Line != 4 {
		t.Fatalf("exit %d, line %d, state %s", code, h.Line, h.State)
	}
}

func TestRunSnapshotSteps(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", addProg), Steps: 1})
	if code != 0 || reg(t, h, "rax") != 5 {
		t.Fatalf("exit %d, %+v", code, h)
	}
}

const doubleProg = `%include "io64.inc"
section .bss
result: resq 1
section .text
global _start
_start:
    GET_DEC rax
    add rax, rax
    mov [result], rax
    mov eax, 60
    mov edi, 3
    syscall
`

func TestRunSnapshotUntilExitWithStdin(t *testing.T) {
	path := writeSource(t, "d.asm", doubleProg)
	h, code := runJSON(t, SnapshotOptions{Path: path, Stdin: []byte("21"), UntilExit: true, MemExpr: "result", MemLen: 8})
	if code != 0 || h.StopReason != "syscall-entry" || reg(t, h, "rdi") != 3 {
		t.Fatalf("exit %d, %+v", code, h)
	}
	b, err := json.Marshal(h.Memory.Bytes)
	if err != nil || string(b) != `"2a00000000000000"` {
		t.Fatalf("memory = %s, %v", b, err)
	}

	// The default length must not return the stale rsp region.
	h, code = runJSON(t, SnapshotOptions{Path: path, Stdin: []byte("21\n"), UntilExit: true, MemExpr: "result"})
	if code != 0 || len(h.Memory.Bytes.Data) != 128 || h.Memory.Bytes.Data[0] != 42 {
		t.Fatalf("exit %d, memory %+v", code, h.Memory)
	}
}

// A raw read sees exactly the bytes of the stdin file, with no added newline.
func TestRunSnapshotStdinIsExact(t *testing.T) {
	src := `.intel_syntax noprefix
.global _start
_start:
    sub rsp, 64
    xor eax, eax
    xor edi, edi
    mov rsi, rsp
    mov edx, 64
    syscall
    mov rdi, rax
    mov eax, 60
    syscall
`
	for stdin, want := range map[string]app.Hex64{"21": 2, "21\n": 3, "": 0} {
		h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "r.s", src), Stdin: []byte(stdin), UntilExit: true})
		if code != 0 || reg(t, h, "rdi") != want {
			t.Errorf("stdin %q: exit %d, rdi %d, want %d", stdin, code, reg(t, h, "rdi"), want)
		}
	}
}

// Input larger than the terminal buffer is fed while the program reads it.
func TestRunSnapshotLargeStdin(t *testing.T) {
	src := `.intel_syntax noprefix
.global _start
_start:
    sub rsp, 4096
    xor ebx, ebx
1:  xor eax, eax
    xor edi, edi
    mov rsi, rsp
    mov edx, 4096
    syscall
    add rbx, rax
    test rax, rax
    jnz 1b
    mov rdi, rbx
    mov eax, 60
    syscall
`
	stdin := []byte(strings.Repeat(strings.Repeat("x", 63)+"\n", 2000))
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "l.s", src), Stdin: stdin, Breaks: []int{14}, Timeout: 60 * time.Second})
	if code != 0 || reg(t, h, "rbx") != app.Hex64(len(stdin)) {
		t.Fatalf("exit %d, rbx %d, want %d; status %q", code, reg(t, h, "rbx"), len(stdin), h.Status)
	}
}

// Output written just before exit is part of the final console.
func TestRunSnapshotConsoleHasProgramOutput(t *testing.T) {
	src := "%include \"io64.inc\"\nsection .text\nglobal _start\n_start:\n    PRINT_DEC 1234\n    NEWLINE\n    mov eax, 60\n    syscall\n"
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "o.asm", src), UntilExit: true})
	if code != 0 || !strings.Contains(strings.Join(h.Console, "\n"), "1234") {
		t.Fatalf("exit %d, console %q", code, h.Console)
	}
}

func TestRunSnapshotCrash(t *testing.T) {
	src := ".intel_syntax noprefix\n.global _start\n_start:\n    ud2\n"
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "c.s", src), UntilExit: true})
	if code != 1 || h.Signal != "SIGILL" || h.State != "stopped" {
		t.Fatalf("exit %d, %+v", code, h)
	}
}

func TestRunSnapshotTextFormat(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSnapshot(context.Background(), SnapshotOptions{Path: writeSource(t, "p.s", addProg), Format: "text"}, realDeps(), &out, &errOut)
	if code != 0 || !strings.HasPrefix(out.String(), "assembler: gas\n") || !strings.Contains(out.String(), "== registers ==") {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestRunSnapshotBuildError(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "b.s", ".intel_syntax noprefix\n.global _start\n_start:\n    bogus rax\n")})
	if code != 1 || len(h.Diagnostics) != 1 || h.Diagnostics[0].Severity != "error" || h.Diagnostics[0].Line != 4 {
		t.Fatalf("exit %d, diagnostics %+v", code, h.Diagnostics)
	}
}

func TestRunSnapshotTimeoutKillsSession(t *testing.T) {
	path := writeSource(t, "j.s", ".intel_syntax noprefix\n.global _start\n_start:\n    jmp _start\n")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	start := time.Now()
	_, code := runJSON(t, SnapshotOptions{Path: path, UntilExit: true, Timeout: 2 * time.Second})
	if code != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("exit %d after %s", code, time.Since(start))
	}
	// Killing is asynchronous in the kernel.
	var alive []string
	for range 50 {
		alive = alive[:0]
		links, err := filepath.Glob("/proc/[0-9]*/exe")
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range links {
			if target, err := os.Readlink(l); err == nil && strings.HasPrefix(target, tmp) {
				alive = append(alive, target)
			}
		}
		if len(alive) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("still running: %v", alive)
}

func TestRunSnapshotUsageErrors(t *testing.T) {
	good := writeSource(t, "p.s", addProg)
	noNASM := realDeps()
	noNASM.Backends = noNASM.Backends[:0]
	cases := map[string]struct {
		opts SnapshotOptions
		deps Deps
	}{
		"empty path":     {SnapshotOptions{}, realDeps()},
		"missing file":   {SnapshotOptions{Path: good + ".nope"}, realDeps()},
		"directory":      {SnapshotOptions{Path: t.TempDir()}, realDeps()},
		"format":         {SnapshotOptions{Path: good, Format: "xml"}, realDeps()},
		"assembler":      {SnapshotOptions{Path: good, Assembler: "masm"}, realDeps()},
		"no backend":     {SnapshotOptions{Path: good}, noNASM},
		"break":          {SnapshotOptions{Path: good, Breaks: []int{0}}, realDeps()},
		"steps":          {SnapshotOptions{Path: good, Steps: -1}, realDeps()},
		"exit and break": {SnapshotOptions{Path: good, UntilExit: true, Breaks: []int{4}}, realDeps()},
	}
	for name, tc := range cases {
		var out, errOut bytes.Buffer
		if code := RunSnapshot(context.Background(), tc.opts, tc.deps, &out, &errOut); code != 2 || out.Len() != 0 || strings.Count(errOut.String(), "\n") != 1 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out.String(), errOut.String())
		}
	}
}
