package toolchain

import "slices"

// Template describes a starter Linux x86-64 assembly program.
type Template struct {
	ID          string // "gas-start", "gas-main", "nasm-start", "nasm-main"
	Name        string // human label e.g. "GAS _start"
	Description string
	Kind        Kind
	EntrySymbol string // "_start" or "main"
	LinkLibc    bool   // true for *-main
	DefaultFile string // "main.s" / "main.asm"
	Source      string
}

var builtinTemplates = []Template{
	{
		ID:          "gas-start",
		Name:        "GAS _start",
		Description: "Standalone Linux x86-64 program using GNU as and direct syscalls (no libc).",
		Kind:        KindGAS,
		EntrySymbol: "_start",
		LinkLibc:    false,
		DefaultFile: "main.s",
		Source: `# Linux x86-64 (GNU Assembler — Intel syntax)
# Click Run to execute, or Debug + Step to inspect live registers & RFLAGS!

.intel_syntax noprefix

.section .data
msg:
    .ascii "Hello from x86-64 Assembly!\n"
    len = . - msg

.section .text
.global _start

_start:
    # Sum 1..5 into RAX (result = 15 = 0x0F)
    xor rax, rax
    mov rcx, 5
sum_loop:
    add rax, rcx
    dec rcx
    jnz sum_loop

    # Push result on stack so you can inspect it in the Stack panel
    push rax

    # write(1, msg, len)
    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + msg]
    mov rdx, OFFSET len     # without OFFSET, Clang would read memory at address len
    syscall

    pop rdi                 # exit code = 15 (0x0F)
    mov rax, 60             # sys_exit
    syscall
`,
	},
	{
		ID:          "gas-main",
		Name:        "GAS main (libc)",
		Description: "Linux x86-64 program using GNU as linked against libc (gcc -no-pie) calling puts.",
		Kind:        KindGAS,
		EntrySymbol: "main",
		LinkLibc:    true,
		DefaultFile: "main.s",
		Source: `# Linux x86-64 (GNU Assembler — Intel syntax, linked with libc)
# Calls puts from libc with SysV 16-byte stack alignment and returns 0.

.intel_syntax noprefix

.section .rodata
msg:
    .asciz "Hello from x86-64 Assembly!"

.section .text
.global main
.extern puts

main:
    push rbp
    mov rbp, rsp

    lea rdi, [rip + msg]
    call puts

    xor eax, eax
    pop rbp
    ret

.section .note.GNU-stack,"",@progbits
`,
	},
	{
		ID:          "nasm-start",
		Name:        "NASM _start",
		Description: "Standalone Linux x86-64 program using NASM and direct syscalls (no libc).",
		Kind:        KindNASM,
		EntrySymbol: "_start",
		LinkLibc:    false,
		DefaultFile: "main.asm",
		Source: `; Linux x86-64 (NASM Intel syntax)
; Click Run to execute, or Debug + Step to inspect registers & RFLAGS!

section .data
    msg db "Hello from x86-64 Assembly!", 10
    len equ $ - msg

section .text
    global _start

_start:
    ; Sum 1..5 into RAX (result = 15 = 0x0F)
    xor rax, rax
    mov rcx, 5
.sum_loop:
    add rax, rcx
    dec rcx
    jnz .sum_loop

    ; Push result on stack so you can see it in the Stack panel
    push rax

    ; write(1, msg, len)
    mov rax, 1
    mov rdi, 1
    lea rsi, [rel msg]
    mov rdx, len
    syscall

    pop rdi                 ; exit code = 15 (0x0F)
    mov rax, 60             ; sys_exit
    syscall
`,
	},
	{
		ID:          "nasm-main",
		Name:        "NASM main (libc)",
		Description: "Linux x86-64 program using NASM linked against libc (gcc -no-pie) calling puts.",
		Kind:        KindNASM,
		EntrySymbol: "main",
		LinkLibc:    true,
		DefaultFile: "main.asm",
		Source: `; Linux x86-64 (NASM Intel syntax, linked with libc)
; Calls puts from libc with SysV 16-byte stack alignment and returns 0.

default rel

section .rodata
    msg db "Hello from x86-64 Assembly!", 0

section .text
    global main
    extern puts

main:
    push rbp
    mov rbp, rsp

    lea rdi, [rel msg]
    call puts

    xor eax, eax
    pop rbp
    ret

section .note.GNU-stack noalloc noexec nowrite progbits
`,
	},
	{
		ID:          "gas-scratch",
		Name:        "GAS scratchpad",
		Description: "Minimal GAS program for trying instructions with Run Through This Line (Ctrl+Enter).",
		Kind:        KindGAS,
		EntrySymbol: "_start",
		LinkLibc:    false,
		DefaultFile: "scratch.s",
		Source: `# Scratchpad: put the caret on a line and press Ctrl+Enter to run through it.
.intel_syntax noprefix

.section .text
.global _start

_start:
    # type instructions below this line


    # exit(0)
    mov rax, 60
    xor rdi, rdi
    syscall
`,
	},
	{
		ID:          "nasm-scratch",
		Name:        "NASM scratchpad",
		Description: "Minimal NASM program for trying instructions with Run Through This Line (Ctrl+Enter).",
		Kind:        KindNASM,
		EntrySymbol: "_start",
		LinkLibc:    false,
		DefaultFile: "scratch.asm",
		Source: `; Scratchpad: put the caret on a line and press Ctrl+Enter to run through it.

section .text
global _start

_start:
    ; type instructions below this line


    ; exit(0)
    mov rax, 60
    xor rdi, rdi
    syscall
`,
	},
}

// Templates returns a fresh copy of all built-in starter assembly templates.
func Templates() []Template {
	return slices.Clone(builtinTemplates)
}

// TemplateByID returns the built-in template matching id and reports whether
// it was found.
func TemplateByID(id string) (Template, bool) {
	idx := slices.IndexFunc(builtinTemplates, func(t Template) bool {
		return t.ID == id
	})
	if idx < 0 {
		return Template{}, false
	}
	return builtinTemplates[idx], true
}

// DefaultSource returns a working Linux x86-64 starter program for kind that
// sums 1..5 into RAX, prints a greeting, and exits with code 15.
func DefaultSource(kind Kind) string {
	if kind == KindNASM {
		t, _ := TemplateByID("nasm-start")
		return t.Source
	}
	t, _ := TemplateByID("gas-start")
	return t.Source
}
