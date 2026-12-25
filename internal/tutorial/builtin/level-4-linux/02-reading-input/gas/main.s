# Lesson 2: copy the input to the output and count its lines.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC, PRINT_STRING and NEWLINE

.section .rodata
lines_label:
    .asciz "lines: "

.section .data
buffer:
    .fill 64, 1, '.'             # 64 dots, so that you can see what is written

.section .text
.global _start

_start:
    call copy
    PRINT_STRING lines_label
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# copy: copies standard input to standard output and returns the number of
# lines in rax
copy:
    push rbx                     # room for a count that survives a syscall
    mov rbx, 0

    mov rax, 0                   # @copy
    mov rdi, 0
    lea rsi, [rip + buffer]
    mov rdx, 64
    syscall

    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + buffer]
    mov rdx, 64                  # @how-many
    syscall                      # @echo

    mov rax, rbx
    pop rbx
    ret
