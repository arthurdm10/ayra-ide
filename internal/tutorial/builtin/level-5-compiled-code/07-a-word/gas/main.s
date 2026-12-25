# Puzzle: which word does accepts() accept?
# GCC 16.2.1 compiled the function with -O2. Names of labels were changed.
.intel_syntax noprefix
.include "io64.s"                # PRINT_STRING and NEWLINE

.section .rodata
yes:
    .asciz "accepted"
no:
    .asciz "rejected"
key:
    .string "skuaw"
answer:
    .asciz "?????"               # your answer  @answer

.section .text
.global _start

_start:
    lea rdi, [rip + answer]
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
    xor eax, eax                 # @accepts
next_letter:
    movsx rdx, BYTE PTR [rdi+rax]
    add rax, 1
    movsx rcx, BYTE PTR key[rax-1]
    xor rdx, rax
    cmp rdx, rcx                 # @compare
    jne wrong
    cmp rax, 5
    jne next_letter
    xor eax, eax
    cmp BYTE PTR [rdi+5], 0
    sete al
    ret
wrong:
    xor eax, eax
    ret
