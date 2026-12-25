# Lesson 4: where is the letter i in this text?
.intel_syntax noprefix

.section .rodata
.balign 16
text:
    .ascii "a bird in a tree"    # 16 characters

.section .text
.global _start

_start:
    # Put the letter in all 16 bytes of xmm0.
    mov eax, 'i'                 # 0x69
    imul eax, eax, 0x01010101    # 0x69696969
    movd xmm0, eax
    pshufd xmm0, xmm0, 0         # lane 0 in every lane

    pcmpeqb xmm0, [rip + text]   # @compare
    pmovmskb eax, xmm0           # @mask
    bsf ecx, eax                 # @first
    mov rbx, rcx                 # @first-done

    mov rdi, 0
    mov rax, 60
    syscall
