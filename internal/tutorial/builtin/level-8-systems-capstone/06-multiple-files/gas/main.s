# Reads a count and that many numbers, then prints how many it read.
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
    PRINT_DEC rbx
    NEWLINE

    xor     edi, edi
    mov     eax, 60             # exit
    syscall

# The functions, after the exit call.
.include "lib/input.inc"
