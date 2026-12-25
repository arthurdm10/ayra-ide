# Lesson 1: a decimal number, its whole part and its bits.
.intel_syntax noprefix

.section .rodata
.balign 8
weight:
    .double 2.9
eight:
    .double 8.0

.section .text
.global _start

_start:
    movsd xmm0, [rip + weight]
    cvttsd2si rax, xmm0          # @cut
    mov rbx, rax                 # @cut-done
    cvtsd2si rcx, xmm0           # the same, but rounded

    # Look at the bits of 8.0.
    movsd xmm1, [rip + eight]
    movq rax, xmm1               # copies the 64 bits as they are  @bits
    shr rax, 52                  # @exponent
    mov rbx, rax                 # @exponent-done

    mov rdi, 0
    mov rax, 60
    syscall
