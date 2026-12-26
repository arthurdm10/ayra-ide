# Practice for going backward. This program has no bug.
.intel_syntax noprefix

.section .data
saved:
    .quad 0

.section .text
.global _start

_start:
    mov rbx, 5
    mov rcx, 3
    add rbx, rcx                 # @add
    mov [rip + saved], rbx
    mov rbx, 100
    mov rcx, 0

    mov rdi, 0                   # @turn
    mov rax, 60
    syscall
