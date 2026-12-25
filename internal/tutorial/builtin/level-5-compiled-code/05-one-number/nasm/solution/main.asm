; Puzzle: which number does accepts() accept?
; GCC 16.2.1 compiled the function with -O0. Only the label was changed.
; The code is rewritten for NASM.
default rel
%include "io64.inc"              ; PRINT_STRING and NEWLINE

section .rodata
yes:
    db "accepted", 0
no:
    db "rejected", 0

section .text
global _start

_start:
    mov rdi, 1296                ; your answer  @answer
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
    push rbp                     ; @accepts
    mov rbp, rsp
    mov qword [rbp-8], rdi
    sub qword [rbp-8], 17
    xor qword [rbp-8], 90
    mov rdx, qword [rbp-8]
    mov rax, rdx
    sal rax, 2
    add rax, rdx
    mov qword [rbp-8], rax
    add qword [rbp-8], 1000
    cmp qword [rbp-8], 6945
    sete al
    movzx eax, al
    pop rbp
    ret
