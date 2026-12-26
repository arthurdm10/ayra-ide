; Reads a count and that many numbers, then prints how many it read.
default rel
%include "io64.inc"             ; PRINT_DEC and NEWLINE

section .bss
numbers:
    resq    32                  ; room for 32 numbers

section .text
global _start

_start:
    lea     rdi, [numbers]
    call    read_list           ; rax = how many were read
    mov     rbx, rax
    PRINT_DEC rbx
    NEWLINE

    xor     edi, edi
    mov     eax, 60             ; exit
    syscall

; The functions, after the exit call.
%include "lib/input.inc"
