# Practice: write a repeated character once, with a count in front of it.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .bss
line:
    .space 256

.section .text
.global _start

_start:
    # Write your code here.  @encode

    mov rdi, 0
    mov rax, 60
    syscall
