%macro EXIT 1
    mov eax, 60
    mov edi, %1
    syscall
%endmacro
section .data
msg: db "hi", 10
section .text
global _start
_start:
    mov rdi, 0x1122334455667788
    lea rsi, [rel msg]
    times 4 db 0
%include "inc.inc"
    EXIT 0
