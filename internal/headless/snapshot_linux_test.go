package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func realDeps() Deps {
	return Deps{Backends: toolchain.NewLinuxBackends(), Engine: debug.NewGDBEngine()}
}

func writeSource(t *testing.T, name, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(src), 0o644))
	return p
}

func runJSON(t *testing.T, opts SnapshotOptions) (app.HeadlessSnapshot, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunSnapshot(context.Background(), opts, realDeps(), &out, &errOut)
	var h app.HeadlessSnapshot
	err := json.Unmarshal(out.Bytes(), &h)
	require.NoError(t, err, "exit %d, bad JSON\nstdout: %s\nstderr: %s", code, out.String(), errOut.String())
	return h, code
}

func reg(t *testing.T, h app.HeadlessSnapshot, name string) app.Hex64 {
	t.Helper()
	for _, r := range h.Registers {
		if r.Name == name {
			return r.Value
		}
	}
	require.FailNow(t, fmt.Sprintf("no register %s in %+v", name, h))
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
	require.Equal(t, 0, code)
	require.Equal(t, 1, h.Schema)
	require.Equal(t, "gas", h.Assembler)
	require.Equal(t, "stopped", h.State)
	require.Equal(t, 6, h.Line)
	require.Equal(t, app.Hex64(0xc), reg(t, h, "rax"), "rax")
	require.Nil(t, h.Memory, "memory without MemExpr")
}

func TestRunSnapshotBreakOnFirstInstruction(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", addProg), Breaks: []int{4}})
	require.Equal(t, 0, code, "exit %d, line %d, state %s", code, h.Line, h.State)
	require.Equal(t, 4, h.Line, "exit %d, line %d, state %s", code, h.Line, h.State)
}

func TestRunSnapshotSteps(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", addProg), Steps: 1})
	require.Equal(t, 0, code, "exit %d, %+v", code, h)
	require.Equal(t, app.Hex64(5), reg(t, h, "rax"), "exit %d, %+v", code, h)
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
	require.Equal(t, 0, code)
	require.Equal(t, "syscall-entry", h.StopReason)
	require.Equal(t, app.Hex64(3), reg(t, h, "rdi"))
	b, err := json.Marshal(h.Memory.Bytes)
	require.NoError(t, err, "memory = %s", b)
	require.Equal(t, `"2a00000000000000"`, string(b), "memory = %s", b)

	// The default length must not return the stale rsp region.
	h, code = runJSON(t, SnapshotOptions{Path: path, Stdin: []byte("21\n"), UntilExit: true, MemExpr: "result"})
	require.Equal(t, 0, code)
	require.Len(t, h.Memory.Bytes.Data, 128)
	require.Equal(t, byte(42), h.Memory.Bytes.Data[0])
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
		if assert.Equal(t, 0, code, "stdin %q", stdin) {
			assert.Equal(t, want, reg(t, h, "rdi"), "stdin %q", stdin)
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
	require.Equal(t, 0, code, "status %q", h.Status)
	require.Equal(t, app.Hex64(len(stdin)), reg(t, h, "rbx"), "rbx, status %q", h.Status)
}

// Output written just before exit is part of the final console.
func TestRunSnapshotConsoleHasProgramOutput(t *testing.T) {
	src := "%include \"io64.inc\"\nsection .text\nglobal _start\n_start:\n    PRINT_DEC 1234\n    NEWLINE\n    mov eax, 60\n    syscall\n"
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "o.asm", src), UntilExit: true})
	require.Equal(t, 0, code, "exit %d, console %q", code, h.Console)
	require.Contains(t, strings.Join(h.Console, "\n"), "1234", "exit %d, console %q", code, h.Console)
}

func TestRunSnapshotCrash(t *testing.T) {
	src := ".intel_syntax noprefix\n.global _start\n_start:\n    ud2\n"
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "c.s", src), UntilExit: true, Steps: 1})
	require.Equal(t, 1, code)
	require.Equal(t, "SIGILL", h.Signal)
	require.Equal(t, "stopped", h.State)
}

func TestRunSnapshotBlankMemExpr(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", addProg), MemExpr: "   "})
	require.Equal(t, 0, code)
	require.Nil(t, h.Memory)
}

func TestRunSnapshotTextFormat(t *testing.T) {
	var out, errOut bytes.Buffer
	code := RunSnapshot(context.Background(), SnapshotOptions{Path: writeSource(t, "p.s", addProg), Format: "text"}, realDeps(), &out, &errOut)
	require.Equal(t, 0, code, "%s%s", out.String(), errOut.String())
	require.True(t, strings.HasPrefix(out.String(), "assembler: gas\n"), "got %q, stderr %q", out.String(), errOut.String())
	require.Contains(t, out.String(), "== registers ==", "stderr %q", errOut.String())
}

func TestRunSnapshotBuildError(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "b.s", ".intel_syntax noprefix\n.global _start\n_start:\n    bogus rax\n")})
	require.Equal(t, 1, code)
	require.Len(t, h.Diagnostics, 1)
	require.Equal(t, "error", h.Diagnostics[0].Severity)
	require.Equal(t, 4, h.Diagnostics[0].Line)
}

func TestRunSnapshotTimeoutKillsSession(t *testing.T) {
	path := writeSource(t, "j.s", ".intel_syntax noprefix\n.global _start\n_start:\n    jmp _start\n")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	start := time.Now()
	_, code := runJSON(t, SnapshotOptions{Path: path, UntilExit: true, Timeout: 2 * time.Second})
	require.Equal(t, 1, code)
	require.LessOrEqual(t, time.Since(start), 5*time.Second)
	// Killing is asynchronous in the kernel.
	var alive []string
	for range 50 {
		alive = alive[:0]
		links, err := filepath.Glob("/proc/[0-9]*/exe")
		require.NoError(t, err)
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
	require.FailNow(t, fmt.Sprintf("still running: %v", alive))
}

func TestRunSnapshotUsageErrors(t *testing.T) {
	good := writeSource(t, "p.s", addProg)
	noNASM := realDeps()
	noNASM.Backends = noNASM.Backends[:0]
	noEngine := realDeps()
	noEngine.Engine = nil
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
		"no debugger":    {SnapshotOptions{Path: good}, noEngine},
		"mem-len":        {SnapshotOptions{Path: good, MemLen: -1}, realDeps()},
		"mem-len max":    {SnapshotOptions{Path: good, MemLen: 4097}, realDeps()},
		"break":          {SnapshotOptions{Path: good, Breaks: []int{0}}, realDeps()},
		"steps":          {SnapshotOptions{Path: good, Steps: -1}, realDeps()},
		"exit and break": {SnapshotOptions{Path: good, UntilExit: true, Breaks: []int{4}}, realDeps()},
	}
	for name, tc := range cases {
		var out, errOut bytes.Buffer
		code := RunSnapshot(context.Background(), tc.opts, tc.deps, &out, &errOut)
		assert.Equal(t, 2, code, "%s: stderr %q", name, errOut.String())
		assert.Empty(t, out.String(), name)
		assert.Equal(t, 1, strings.Count(errOut.String(), "\n"), "%s: stderr %q", name, errOut.String())
	}
}

// Every read past the input returns 0, as it does from a pipe.
func TestRunSnapshotReadsPastEndOfInput(t *testing.T) {
	src := `.intel_syntax noprefix
.global _start
_start:
    sub rsp, 16
    mov ebx, 5
    xor r12d, r12d
1:  xor eax, eax
    xor edi, edi
    mov rsi, rsp
    mov edx, 1
    syscall
    add r12, rax
    dec ebx
    jnz 1b
    mov rdi, r12
    mov eax, 60
    syscall
`
	for stdin, want := range map[string]app.Hex64{"": 0, "a": 1, "\x03\x04": 2} {
		h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "e.s", src), Stdin: []byte(stdin), UntilExit: true})
		if assert.Equal(t, 0, code, "stdin %q", stdin) {
			assert.Equal(t, want, reg(t, h, "rdi"), "stdin %q", stdin)
		}
	}
}

// writeLoop prints "x\n" 60 times with one syscall each, then runs end.
func writeLoop(end string) string {
	return `.intel_syntax noprefix
.global _start
_start:
    mov ebx, 60
1:  mov eax, 1
    mov edi, 1
    lea rsi, [rip + msg]
    mov edx, 2
    syscall
    dec ebx
    jnz 1b
` + end + `
msg: .ascii "x\n"
`
}

func countLines(lines []string, want string) (n int) {
	for _, l := range lines {
		if l == want {
			n++
		}
	}
	return n
}

func TestRunSnapshotUntilExitKeepsProgramOutput(t *testing.T) {
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "w.s", writeLoop("mov eax, 60\n xor edi, edi\n syscall")), UntilExit: true})
	n := countLines(h.Console, "│ x")
	require.Equal(t, 0, code, "exit %d, %d output lines of 60: %q", code, n, h.Console)
	require.Equal(t, 60, n, "exit %d, %d output lines of 60: %q", code, n, h.Console)
}

// The 32-bit exit is number 1, which is write for the 64-bit instruction.
func TestRunSnapshotUntilExitInt80(t *testing.T) {
	for _, nr := range []string{"1", "252"} {
		h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "i.s", writeLoop("mov eax, "+nr+"\n mov ebx, 9\n int 0x80")), UntilExit: true})
		require.Equal(t, 0, code, "int 0x80 exit %s", nr)
		require.Equal(t, "stopped", h.State, "int 0x80 exit %s", nr)
		require.Equal(t, app.Hex64(9), reg(t, h, "rbx"), "int 0x80 exit %s", nr)
	}
}

// A program that ends before the stop still has its whole console.
func TestRunSnapshotEndedEarlyHasFinalLines(t *testing.T) {
	src := writeLoop("mov eax, 60\n mov edi, 7\n syscall\n nop")
	path := writeSource(t, "w.s", src)
	for range 10 {
		h, code := runJSON(t, SnapshotOptions{Path: path, Breaks: []int{15}})
		require.Equal(t, 1, code, "exit %d, console %q", code, h.Console)
		require.Equal(t, 60, countLines(h.Console, "│ x"), "exit %d, console %q", code, h.Console)
		require.Equal(t, 1, countLines(h.Console, "[debug] exited with code 7"), "exit %d, console %q", code, h.Console)
	}
}

func TestRunSnapshotDiagnosticOutsideWorkspace(t *testing.T) {
	ext := writeSource(t, "ext.s", "bogus rax\n")
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "m.s", ".include \""+ext+"\"\n")})
	require.Equal(t, 1, code)
	require.NotEmpty(t, h.Diagnostics)
	require.Equal(t, ext, h.Diagnostics[0].File)
	require.Equal(t, 1, h.Diagnostics[0].Line)
}

type brokenResume struct{ debug.Engine }

func (brokenResume) Continue() error { return errors.New("cannot insert breakpoint") }

func TestRunSnapshotReportsFailedResume(t *testing.T) {
	deps := realDeps()
	deps.Engine = brokenResume{deps.Engine}
	var out, errOut bytes.Buffer
	start := time.Now()
	code := RunSnapshot(t.Context(), SnapshotOptions{Path: writeSource(t, "p.s", addProg), Breaks: []int{6}, Timeout: 30 * time.Second}, deps, &out, &errOut)
	require.Equal(t, 1, code)
	require.Contains(t, errOut.String(), "cannot insert breakpoint")
	require.LessOrEqual(t, time.Since(start), 15*time.Second)
}

// GDB itself rejects this one: the breakpoint address cannot be written.
func TestRunSnapshotReportsResumeRejectedByGDB(t *testing.T) {
	deps := realDeps()
	deps.Engine = badBreakpoint{deps.Engine}
	var out, errOut bytes.Buffer
	start := time.Now()
	code := RunSnapshot(t.Context(), SnapshotOptions{Path: writeSource(t, "p.s", addProg), Breaks: []int{6}, Timeout: 30 * time.Second}, deps, &out, &errOut)
	require.Equal(t, 1, code)
	require.Contains(t, errOut.String(), "resume the program: ")
	require.LessOrEqual(t, time.Since(start), 15*time.Second)
}

type badBreakpoint struct{ debug.Engine }

func (e badBreakpoint) Continue() error {
	if err := e.EvalConsole("break *0x10"); err != nil {
		return err
	}
	return e.Engine.Continue()
}

func TestRunSnapshotIgnoresAnnotations(t *testing.T) {
	src := strings.Replace(addProg, "mov rax, 5", "mov rax, 5  # ASSERT $rax == 99", 1)
	// GDB never checks a breakpoint on the entry instruction, so this later
	// line is the one that would stop an annotated run.
	src = strings.Replace(src, "xor edi, edi", "xor edi, edi  # ASSERT $rax == 99", 1)
	h, code := runJSON(t, SnapshotOptions{Path: writeSource(t, "p.s", src), UntilExit: true})
	require.Equal(t, 0, code)
	require.Equal(t, "syscall-entry", h.StopReason)
	require.Zero(t, reg(t, h, "rdi"))
	for _, l := range h.Console {
		assert.False(t, strings.HasPrefix(l, "[assert]"), "console: %q", l)
	}
}

// An ELF file opens no workspace, so open must refuse it rather than wait.
func TestSessionOpenRefusesELF(t *testing.T) {
	self, err := os.Executable()
	require.NoError(t, err)
	s := newSession(realDeps())
	defer s.ctrl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = s.open(ctx, self, toolchain.KindGAS)
	require.Error(t, err)
	require.Contains(t, err.Error(), "it is a binary")
	// The log line is written when objdump's listing arrives.
	st := s.ctrl.Snapshot()
	require.Equal(t, app.Analysis{Selected: -1}, st.Analysis, "the binary was analyzed: %+v %v", st.Analysis, st.Logs)
	require.NotContains(t, strings.Join(st.Logs, "\n"), "[binary]", "the binary was analyzed: %+v %v", st.Analysis, st.Logs)
}

func TestRunSnapshotClangOnlyWhenAsked(t *testing.T) {
	if !(toolchain.ClangBackend{}).Available() {
		t.Skip("clang/ld not available on PATH")
	}
	path := writeSource(t, "p.s", addProg)
	for asked, want := range map[string]string{"clang": "clang", "": "gas"} {
		h, code := runJSON(t, SnapshotOptions{Path: path, Assembler: asked, Breaks: []int{6}})
		assert.Equal(t, 0, code, "Assembler %q", asked)
		assert.Equal(t, want, h.Assembler, "Assembler %q", asked)
		assert.Equal(t, "stopped", h.State, "Assembler %q", asked)
		assert.Equal(t, 6, h.Line, "Assembler %q", asked)
	}
}

func TestRunSnapshotProjectAssembler(t *testing.T) {
	if !(toolchain.ClangBackend{}).Available() {
		t.Skip("clang/ld not available on PATH")
	}
	tests := []struct{ file, project, asked, want string }{
		{"p.s", `{"assembler":"clang"}`, "", "clang"},
		{"p.s", `{"assembler":"clang"}`, "gas", "gas"},
		{"p.asm", `{"assembler":"clang"}`, "", "clang"},
		{"p.s", `{"args":[]}`, "", "gas"},
	}
	for _, tt := range tests {
		t.Run(tt.file+tt.project+tt.asked, func(t *testing.T) {
			path := writeSource(t, tt.file, addProg)
			require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), ".ayra.json"), []byte(tt.project), 0o644))
			h, code := runJSON(t, SnapshotOptions{Path: path, Assembler: tt.asked, Breaks: []int{6}})
			require.Equal(t, 0, code)
			require.Equal(t, tt.want, h.Assembler)
			require.Equal(t, 6, h.Line)
		})
	}
}
