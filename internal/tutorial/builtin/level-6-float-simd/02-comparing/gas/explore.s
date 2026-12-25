# Lesson 2: decimal numbers that are nearly equal, and the flags of comisd.
.intel_syntax noprefix

.section .rodata
.balign 8
tenth:
    .double 0.1
two_tenths:
    .double 0.2
three_tenths:
    .double 0.3
low:
    .double 2.5
high:
    .double 4.0

.section .text
.global _start

_start:
    movsd xmm0, [rip + tenth]
    addsd xmm0, [rip + two_tenths]
    comisd xmm0, [rip + three_tenths]    # @before-je
    je equal                     # @equal
    mov rbx, 1                   # only runs if they differ
equal:
    movsd xmm1, [rip + low]
    comisd xmm1, [rip + high]    # @flags
    mov rbx, 2                   # @flags-done

    mov rdi, 0
    mov rax, 60
    syscall
