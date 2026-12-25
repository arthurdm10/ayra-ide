# Puzzle: which number does accepts() accept?
# GCC 16.2.1 compiled the function with -O0. Only the label was changed.
.intel_syntax noprefix
.include "io64.s"                # PRINT_STRING and NEWLINE

.section .rodata
yes:
    .asciz "accepted"
no:
    .asciz "rejected"

.section .text
.global _start

_start:
    mov rdi, 0                   # your answer  @answer
    call accepts
    cmp eax, 0                   # @verdict
    je rejected
    PRINT_STRING yes
    NEWLINE
    mov rdi, 0
    mov rax, 60
    syscall
rejected:
    PRINT_STRING no
    NEWLINE
    mov rdi, 0
    mov rax, 60
    syscall

accepts:
    push rbp                     # @accepts
    mov rbp, rsp
    mov QWORD PTR [rbp-8], rdi
    sub QWORD PTR [rbp-8], 17
    xor QWORD PTR [rbp-8], 90
    mov rdx, QWORD PTR [rbp-8]
    mov rax, rdx
    sal rax, 2
    add rax, rdx
    mov QWORD PTR [rbp-8], rax
    add QWORD PTR [rbp-8], 1000
    cmp QWORD PTR [rbp-8], 6945
    sete al
    movzx eax, al
    pop rbp
    ret
