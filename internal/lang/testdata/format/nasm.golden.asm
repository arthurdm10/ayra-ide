; NASM sample
%include "io64.inc"
%define SYS_EXIT 60
%macro  PRINT 2
mov     rsi, %1
    mov     rdx, %2
%endmacro
section .data
msg db      "hello, world", 10          ; greeting
msg_len equ     $-msg
buf: times   16 db 0
section .text
global  _start
_start:
    PRINT   msg, msg_len
    xor     edi, edi
.loop: dec     rcx
    jnz     .loop                       ; spin
    mov     eax, [rel msg+4*rcx]
    call    _start.loop
    syscall
