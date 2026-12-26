# Reads a count and that many numbers, then prints their total, the largest,
# and the largest minus the smallest.
.intel_syntax noprefix
.include "io64.s"               # PRINT_DEC and NEWLINE

.section .bss
numbers:
    .skip   32 * 8              # room for 32 numbers

.section .text
.global _start

_start:
    lea     rdi, [rip + numbers]
    call    read_list           # rax = how many were read
    mov     rbx, rax

    lea     rdi, [rip + numbers]
    mov     rsi, rbx
    call    total
    PRINT_DEC rax
    NEWLINE
    call    largest             # rdi and rsi are still set
    PRINT_DEC rax
    NEWLINE
    mov     rbx, rax
    call    smallest
    sub     rbx, rax
    PRINT_DEC rbx
    NEWLINE

    xor     edi, edi
    mov     eax, 60             # exit
    syscall

# The functions, after the exit call.
.include "lib/input.inc"
.include "lib/stats.inc"
