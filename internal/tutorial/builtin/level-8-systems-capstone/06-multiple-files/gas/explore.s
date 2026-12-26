# A small program for the first pages of this lesson.
.intel_syntax noprefix
.section .text
.global _start

_start:
    mov     rbx, 5              # @start
.include "twice.inc"
    mov     rdi, rbx            # @after
    mov     eax, 60             # exit
    syscall
