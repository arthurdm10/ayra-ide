; Practice: write a repeated character once, with a count in front of it.
default rel
%include "io64.inc"              ; PRINT_DEC and NEWLINE

section .bss
line:
    resb 256

section .text
global _start

_start:
    ; Write your code here.  @encode

    mov rdi, 0
    mov rax, 60
    syscall
