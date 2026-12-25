; Puzzle: which word does accepts() accept?
; GCC 16.2.1 compiled the function with -O2. Names of labels were changed.
; The code is rewritten for NASM.
default rel
%include "io64.inc"              ; PRINT_STRING and NEWLINE

section .rodata
yes:
    db "accepted", 0
no:
    db "rejected", 0
key:
    db "skuaw", 0
answer:
    db "?????", 0                ; your answer  @answer

section .text
global _start

_start:
    lea rdi, [rel answer]
    call accepts
    cmp eax, 0                   ; @verdict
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
    xor eax, eax                 ; @accepts
next_letter:
    movsx rdx, byte [rdi+rax]
    add rax, 1
    movsx rcx, byte [key+rax-1]
    xor rdx, rax
    cmp rdx, rcx                 ; @compare
    jne wrong
    cmp rax, 5
    jne next_letter
    xor eax, eax
    cmp byte [rdi+5], 0
    sete al
    ret
wrong:
    xor eax, eax
    ret
