# Lesson 3: four additions in one instruction, and moving lanes around.
.intel_syntax noprefix

.section .rodata
.balign 16
ones:
    .long 1, 2, 3, 4
tens:
    .long 10, 20, 30, 40

.section .text
.global _start

_start:
    movdqa xmm0, [rip + ones]
    movdqa xmm1, [rip + tens]
    paddd xmm0, xmm1             # @add
    pshufd xmm2, xmm0, 0x4E      # swap the two halves  @swap
    paddd xmm0, xmm2             # @swap-done
    pshufd xmm2, xmm0, 0xB1      # swap the neighbours
    paddd xmm0, xmm2
    movd eax, xmm0               # lane 0 is now the sum of all four
    mov rbx, rax                 # @sum-done

    mov rdi, 0
    mov rax, 60
    syscall
