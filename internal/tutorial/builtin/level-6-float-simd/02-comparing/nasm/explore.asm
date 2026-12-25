; Lesson 2: decimal numbers that are nearly equal, and the flags of comisd.
default rel

section .rodata
align 8, db 0
tenth:
    dq 0.1
two_tenths:
    dq 0.2
three_tenths:
    dq 0.3
low:
    dq 2.5
high:
    dq 4.0

section .text
global _start

_start:
    movsd xmm0, [rel tenth]
    addsd xmm0, [rel two_tenths]
    comisd xmm0, [rel three_tenths]      ; @before-je
    je equal                     ; @equal
    mov rbx, 1                   ; only runs if they differ
equal:
    movsd xmm1, [rel low]
    comisd xmm1, [rel high]      ; @flags
    mov rbx, 2                   ; @flags-done

    mov rdi, 0
    mov rax, 60
    syscall
