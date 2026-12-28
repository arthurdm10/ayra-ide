//go:build linux

package toolchain

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBundledIncludeAPI(t *testing.T) {
	names := BundledIncludeNames()
	want := []string{"io64.inc", "io64.s"}
	require.True(t, slices.Equal(names, want), "BundledIncludeNames() = %v, want %v", names, want)
	for _, n := range want {
		content, ok := BundledInclude(n)
		require.True(t, ok, "BundledInclude(%q) = (len=%d, ok=%v), want non-empty true", n, len(content), ok)
		require.NotEmpty(t, strings.TrimSpace(content), "BundledInclude(%q) = (len=%d, ok=%v), want non-empty true", n, len(content), ok)
	}
	_, ok := BundledInclude("../secret")
	require.False(t, ok, "BundledInclude(../secret) returned true, want false")
	_, ok = BundledInclude("missing.inc")
	require.False(t, ok, "BundledInclude(missing.inc) returned true, want false")
}

func runWithStdin(t *testing.T, bin, stdin string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	require.NoError(t, err, "run %s failed (stderr=%q stdout=%q)", bin, errBuf.String(), out.String())
	return out.String()
}

func TestBundledIO64NASMAndGAS(t *testing.T) {
	const wantStdout = "-1234567890123\n0x00000000DEADBEEF\nok\n-42\n"

	t.Run("nasm", func(t *testing.T) {
		b := NASMBackend{}
		if !b.Available() {
			t.Skip("nasm/ld not available")
		}
		const src = `section .data
%include "io64.inc"
mutable_byte db 1
msg db "ok", 10, 0
section .text
global _start
_start:
    mov byte [rel mutable_byte], 2 ; fails with SIGSEGV if __SECT__ was clobbered
    mov r15, 0x123456789abcdef0
    mov rax, -1234567890123
    xor edx, edx ; set ZF=1
    PRINT_DEC rax
    jnz fail
    NEWLINE
    jnz fail
    mov rcx, 0x00000000DEADBEEF
    PRINT_HEX rcx
    jnz fail
    NEWLINE
    jnz fail
    PRINT_STRING msg
    jnz fail
    ; PRINT_HEX rsp must match PRINT_HEX of a copy of rsp.
    mov r14, rsp
    PRINT_HEX r14
    NEWLINE
    PRINT_HEX rsp
    jnz fail
    NEWLINE
    mov rdi, 0x123456789abcdef0
    cmp r15, rdi
    jne fail
    GET_DEC rbx
    PRINT_DEC rbx
    NEWLINE
    xor edi, edi
    mov eax, 60
    syscall
fail:
    mov edi, 1
    mov eax, 60
    syscall
`
		br, err := b.Build(t.Context(), BuildRequest{Source: src})
		if br != nil {
			defer func() { _ = br.Cleanup() }()
		}
		require.NoError(t, err, "NASM build failed\nlog:\n%s", br.BuildLog)
		got := runWithStdin(t, br.BinaryPath, "-42\n")
		lines := strings.Split(got, "\n")
		require.Len(t, lines, 7, "NASM PRINT_HEX rsp mismatch")
		require.Equal(t, lines[4], lines[3], "NASM PRINT_HEX rsp mismatch")
		rebuilt := strings.Join([]string{lines[0], lines[1], lines[2], lines[5]}, "\n") + "\n"
		require.Equal(t, wantStdout, rebuilt, "NASM stdout = %q", got)
	})

	t.Run("gas", func(t *testing.T) {
		b := GASBackend{}
		if !b.Available() {
			t.Skip("as/ld not available")
		}
		const src = `.intel_syntax noprefix
.include "io64.s"
.data
msg:
    .asciz "ok\n"
.text
.global _start
_start:
    mov r15, 0x123456789abcdef0
    mov rax, -1234567890123
    xor edx, edx # set ZF=1
    PRINT_DEC rax
    jnz fail
    NEWLINE
    jnz fail
    mov rcx, 0x00000000DEADBEEF
    PRINT_HEX rcx
    jnz fail
    NEWLINE
    jnz fail
    PRINT_STRING msg
    jnz fail
    mov r14, rsp
    PRINT_HEX r14
    NEWLINE
    PRINT_HEX rsp
    jnz fail
    NEWLINE
    mov rdi, 0x123456789abcdef0
    cmp r15, rdi
    jne fail
    GET_DEC rbx
    PRINT_DEC rbx
    NEWLINE
    xor edi, edi
    mov eax, 60
    syscall
fail:
    mov edi, 1
    mov eax, 60
    syscall
`
		br, err := b.Build(t.Context(), BuildRequest{Source: src})
		if br != nil {
			defer func() { _ = br.Cleanup() }()
		}
		require.NoError(t, err, "GAS build failed\nlog:\n%s", br.BuildLog)
		got := runWithStdin(t, br.BinaryPath, "-42\n")
		lines := strings.Split(got, "\n")
		require.Len(t, lines, 7, "GAS PRINT_HEX rsp mismatch")
		require.Equal(t, lines[4], lines[3], "GAS PRINT_HEX rsp mismatch")
		rebuilt := strings.Join([]string{lines[0], lines[1], lines[2], lines[5]}, "\n") + "\n"
		require.Equal(t, wantStdout, rebuilt, "GAS stdout = %q", got)
	})
}

// Each macro runs with every combination of the six arithmetic flags, including
// those that no single arithmetic instruction gives.
func TestBundledIO64KeepsFlags(t *testing.T) {
	macros := []string{"PRINT_DEC rbx", "PRINT_HEX rbx", "PRINT_STRING msg", "GET_DEC rbx", "NEWLINE"}
	var body strings.Builder
	for _, macro := range macros {
		for combo := range 64 {
			flags := 0x202 // IF and the bit that is always set
			for i, bit := range []int{0, 2, 4, 6, 7, 11} {
				flags |= combo >> i & 1 << bit
			}
			fmt.Fprintf(&body, `    mov r12d, %d
    mov r14, rsp
    lea r15, [r12 + 1]
    push r12
    popfq
    %s
    pushfq
    pop r13
    cmp r12, r13
    jne fail
    cmp r14, rsp
    jne fail
    sub r15, r12
    cmp r15, 1
    jne fail
`, flags, macro)
		}
	}
	const exits = `    mov edi, 0
    mov eax, 60
    syscall
fail:
    mov edi, 1
    mov eax, 60
    syscall
`
	for _, c := range []struct {
		backend Backend
		head    string
	}{
		{GASBackend{}, ".intel_syntax noprefix\n.include \"io64.s\"\n.data\nmsg: .asciz \"ok\"\n.text\n.global _start\n_start:\n"},
		{ClangBackend{}, ".intel_syntax noprefix\n.include \"io64.s\"\n.data\nmsg: .asciz \"ok\"\n.text\n.global _start\n_start:\n"},
		{NASMBackend{}, "%include \"io64.inc\"\nsection .data\nmsg: db \"ok\", 0\nsection .text\nglobal _start\n_start:\n"},
	} {
		t.Run(string(c.backend.Kind()), func(t *testing.T) {
			if !c.backend.Available() {
				t.Skip("assembler not available")
			}
			br, err := c.backend.Build(t.Context(), BuildRequest{Source: c.head + body.String() + exits})
			if br != nil {
				defer func() { _ = br.Cleanup() }()
			}
			require.NoError(t, err, "build")
			got := runWithStdin(t, br.BinaryPath, strings.Repeat("5\n", 64))
			want := strings.Repeat("0", 64) + strings.Repeat("0x0000000000000000", 64) + strings.Repeat("ok", 64) + strings.Repeat("\n", 64)
			require.Equal(t, want, got, "stdout")
		})
	}
}

func TestUserIncludeShadowsBundled(t *testing.T) {
	b := GASBackend{}
	if !b.Available() {
		t.Skip("as/ld not available")
	}
	dir := t.TempDir()
	custom := `.macro CUSTOM_SHADOW_OK
    mov edi, 7
.endm
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "io64.s"), []byte(custom), 0o600))
	const src = `.intel_syntax noprefix
.include "io64.s"
.text
.global _start
_start:
    CUSTOM_SHADOW_OK
    mov eax, 60
    syscall
`
	br, err := b.Build(t.Context(), BuildRequest{Source: src, WorkDir: dir})
	if br != nil {
		defer func() { _ = br.Cleanup() }()
	}
	require.NoError(t, err, "shadow build failed\nlog:\n%s", br.BuildLog)
	res, err := Run(t.Context(), br.BinaryPath, 0)
	require.NoError(t, err, "Run failed")
	require.Equal(t, 7, res.ExitCode, "exit code = %d, want 7 (user io64.s did not shadow bundled)", res.ExitCode)
}

// A breakpoint on a PRINT_DEC line, and a step over it, need machine code that
// belongs to that line and not to the file the macro comes from.
func TestIO64MacrosKeepTheCallersLine(t *testing.T) {
	for _, tc := range []struct {
		backend Backend
		src     string
	}{
		{GASBackend{}, ".intel_syntax noprefix\n.include \"io64.s\"\n.global _start\n.data\ns: .asciz \"x\"\n.text\n_start:\nPRINT_DEC rax\nPRINT_HEX rax\nPRINT_STRING s\nGET_DEC rbx\nNEWLINE\nmov eax, 60\nsyscall\n"},
		{NASMBackend{}, "default rel\n%include \"io64.inc\"\nglobal _start\nsection .data\ns: db \"x\", 0\nsection .text\n_start:\nPRINT_DEC rax\nPRINT_HEX rax\nPRINT_STRING s\nGET_DEC rbx\nNEWLINE\nmov eax, 60\nsyscall\n"},
	} {
		t.Run(string(tc.backend.Kind()), func(t *testing.T) {
			require.True(t, tc.backend.Available())
			br, err := tc.backend.Build(t.Context(), BuildRequest{Source: tc.src, WorkDir: t.TempDir()})
			require.NoError(t, err)
			t.Cleanup(func() { _ = br.Cleanup() })
			f, err := elf.Open(br.BinaryPath)
			require.NoError(t, err)
			t.Cleanup(func() { _ = f.Close() })
			data, err := f.DWARF()
			require.NoError(t, err)

			lines := map[int]bool{}
			r := data.Reader()
			for {
				unit, err := r.Next()
				require.NoError(t, err)
				if unit == nil {
					break
				}
				r.SkipChildren()
				lr, err := data.LineReader(unit)
				require.NoError(t, err)
				if lr == nil {
					continue
				}
				var e dwarf.LineEntry
				for lr.Next(&e) == nil {
					if filepath.Base(e.File.Name) == filepath.Base(br.SourcePath) {
						lines[e.Line] = true
					}
				}
			}
			for line := 8; line <= 14; line++ {
				assert.True(t, lines[line], "no code for line %d", line)
			}
		})
	}
}
