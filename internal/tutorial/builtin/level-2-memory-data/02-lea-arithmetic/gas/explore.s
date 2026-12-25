# Lesson 2: use lea for arithmetic, and see what it does to the flags.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rdi, 7
    lea rax, [rdi + rdi*4]       # @times5
    lea rax, [rdi*8 - 6]         # @scaled
    cmp rdi, 3                   # @after-scaled
    lea rax, [rdi - 7]           # @lea-zero
    sub rdi, 7                   # @sub-zero
    mov rdi, 0                   # @end
    mov rax, 60
    syscall
