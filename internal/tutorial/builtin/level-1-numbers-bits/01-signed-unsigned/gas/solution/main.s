# Lesson 1: print the larger of two file sizes, then limit three temperatures.
.intel_syntax noprefix
.include "io64.s"            # PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov edi, 3000000000      # size of file 1 in bytes
    mov esi, 1200000000      # size of file 2 in bytes
    call larger
    PRINT_DEC rax
    NEWLINE

    mov rdi, -56             # too cold
    call clamp
    PRINT_DEC rax
    NEWLINE
    mov rdi, 21              # in range
    call clamp
    PRINT_DEC rax
    NEWLINE
    mov rdi, 140             # too hot
    call clamp
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# larger(a, b): unsigned 32-bit sizes in edi and esi, result in eax
larger:
    mov eax, edi             # start with file 1
    cmp eax, esi             # @compare
    jae larger_done          # @branch
    mov eax, esi             # file 2 is larger
larger_done:
    ret                      # @larger-done

# clamp(t): signed 64-bit temperature in rdi, result in rax
clamp:
    mov rax, rdi             # @clamp
    cmp rax, -40
    jge not_cold
    mov rax, -40
not_cold:
    cmp rax, 125
    jle not_hot
    mov rax, 125
not_hot:
    ret
