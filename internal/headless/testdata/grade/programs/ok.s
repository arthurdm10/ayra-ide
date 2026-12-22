# Doubles the number on stdin; exits with status 3 when there is none.
.intel_syntax noprefix
.include "io64.s"
.text
.global _start
_start:
    GET_DEC rax
    test rax, rax
    jz none
    add rax, rax
    PRINT_DEC rax
    NEWLINE
    mov eax, 60
    xor edi, edi
    syscall
none:
    mov eax, 60
    mov edi, 3
    syscall
