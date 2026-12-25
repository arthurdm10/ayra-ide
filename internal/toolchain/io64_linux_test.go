//go:build linux

package toolchain

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBundledIncludeAPI(t *testing.T) {
	names := BundledIncludeNames()
	want := []string{"io64.inc", "io64.s"}
	if !slices.Equal(names, want) {
		t.Fatalf("BundledIncludeNames() = %v, want %v", names, want)
	}
	for _, n := range want {
		content, ok := BundledInclude(n)
		if !ok || strings.TrimSpace(content) == "" {
			t.Fatalf("BundledInclude(%q) = (len=%d, ok=%v), want non-empty true", n, len(content), ok)
		}
	}
	if _, ok := BundledInclude("../secret"); ok {
		t.Fatal("BundledInclude(../secret) returned true, want false")
	}
	if _, ok := BundledInclude("missing.inc"); ok {
		t.Fatal("BundledInclude(missing.inc) returned true, want false")
	}
}

func runWithStdin(t *testing.T, bin, stdin string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("run %s failed: %v (stderr=%q stdout=%q)", bin, err, errBuf.String(), out.String())
	}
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
		if err != nil {
			t.Fatalf("NASM build failed: %v\nlog:\n%s", err, br.BuildLog)
		}
		got := runWithStdin(t, br.BinaryPath, "-42\n")
		lines := strings.Split(got, "\n")
		if len(lines) != 7 || lines[3] != lines[4] {
			t.Fatalf("NASM PRINT_HEX rsp mismatch: lines = %q", lines)
		}
		rebuilt := strings.Join([]string{lines[0], lines[1], lines[2], lines[5]}, "\n") + "\n"
		if rebuilt != wantStdout {
			t.Fatalf("NASM stdout = %q, want %q", got, wantStdout)
		}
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
		if err != nil {
			t.Fatalf("GAS build failed: %v\nlog:\n%s", err, br.BuildLog)
		}
		got := runWithStdin(t, br.BinaryPath, "-42\n")
		lines := strings.Split(got, "\n")
		if len(lines) != 7 || lines[3] != lines[4] {
			t.Fatalf("GAS PRINT_HEX rsp mismatch: lines = %q", lines)
		}
		rebuilt := strings.Join([]string{lines[0], lines[1], lines[2], lines[5]}, "\n") + "\n"
		if rebuilt != wantStdout {
			t.Fatalf("GAS stdout = %q, want %q", got, wantStdout)
		}
	})
}

// Each macro runs once with SF, OF and AF set and once with CF and PF set.
func TestBundledIO64KeepsFlags(t *testing.T) {
	var body strings.Builder
	for _, macro := range []string{"PRINT_DEC rbx", "PRINT_HEX rbx", "PRINT_STRING msg", "GET_DEC rbx", "NEWLINE"} {
		for _, sum := range [][2]int{{127, 1}, {200, 103}} {
			fmt.Fprintf(&body, `    mov al, %d
    add al, %d
    pushfq
    pop r12
    %s
    pushfq
    pop r13
    cmp r12, r13
    jne fail
`, sum[0], sum[1], macro)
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
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if got, want := runWithStdin(t, br.BinaryPath, "5\n6\n"), "000x00000000000000000x0000000000000000okok\n\n"; got != want {
				t.Fatalf("stdout = %q, want %q", got, want)
			}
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
	if err := os.WriteFile(filepath.Join(dir, "io64.s"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatalf("shadow build failed: %v\nlog:\n%s", err, br.BuildLog)
	}
	res, err := Run(t.Context(), br.BinaryPath, 0)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.ExitCode != 7 {
		t.Fatalf("exit code = %d, want 7 (user io64.s did not shadow bundled)", res.ExitCode)
	}
}
