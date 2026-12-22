.intel_syntax noprefix
.section .data
msg: .ascii "0123456789012345678901234567890123456789"
.section .text
.globl _start
_start:
    movabs rdi, 0x1122334455667788
    mov eax, 60
    .ascii "012345678901234567890123456789"
.include "inc.s"
    syscall
