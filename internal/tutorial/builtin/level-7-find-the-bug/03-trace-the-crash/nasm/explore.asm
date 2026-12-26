; Practice for going backward. This program has no bug.
default rel

section .data
saved:
    dq 0

section .text
global _start

_start:
    mov rbx, 5
    mov rcx, 3
    add rbx, rcx                 ; @add
    mov [saved], rbx
    mov rbx, 100
    mov rcx, 0

    mov rdi, 0                   ; @turn
    mov rax, 60
    syscall
