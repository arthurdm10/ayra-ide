; Lesson 1: a decimal number, its whole part and its bits.
default rel

section .rodata
align 8, db 0
weight:
    dq 2.9
eight:
    dq 8.0

section .text
global _start

_start:
    movsd xmm0, [rel weight]
    cvttsd2si rax, xmm0          ; @cut
    mov rbx, rax                 ; @cut-done
    cvtsd2si rcx, xmm0           ; the same, but rounded

    ; Look at the bits of 8.0.
    movsd xmm1, [rel eight]
    movq rax, xmm1               ; copies the 64 bits as they are  @bits
    shr rax, 52                  ; @exponent
    mov rbx, rax                 ; @exponent-done

    mov rdi, 0
    mov rax, 60
    syscall
