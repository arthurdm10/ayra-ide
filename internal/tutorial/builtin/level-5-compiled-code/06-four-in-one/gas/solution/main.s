# Puzzle: which four hexadecimal digits does accepts() accept?
# GCC 16.2.1 compiled the function with -O2. Names of labels were changed.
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
    mov edi, 0x2527              # your answer  @answer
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
    mov eax, edi                 # @accepts
    mov edx, edi
    shr eax, 4
    and edx, 15
    mov ecx, eax
    and ecx, 15
    lea esi, [rdx+rcx]
    cmp esi, 9
    jne wrong
    sub edx, ecx
    cmp edx, 5
    je go_on
wrong:
    xor eax, eax
    ret
go_on:
    mov edx, edi
    xor eax, edi
    shr edx, 8
    and eax, 15
    and edx, 15
    cmp eax, edx
    jne wrong
    shr edi, 12
    add eax, 1
    lea edx, [rdi+rdi*2]
    cmp edx, eax
    sete al
    movzx eax, al
    ret
