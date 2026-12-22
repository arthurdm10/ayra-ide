; Like ok.s, but prints the value plus one.
%include "io64.inc"
%include "lib.inc"
section .text
global _start
_start:
    GET_DEC rax
    test rax, rax
    jz .none
    add rax, OFF_BY
    add rax, rax
    dec rax
    PRINT_DEC rax
    NEWLINE
    mov eax, 60
    xor edi, edi
    syscall
.none:
    mov eax, 60
    mov edi, 3
    syscall
