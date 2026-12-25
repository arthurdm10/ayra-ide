# Practice: shift every letter of a text by a key.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC

.section .bss
buffer:
    .space 64

.section .text
.global _start

_start:
    GET_DEC rbx                  # the key, from the first line of the input

    # Write your code here.  @cipher

    mov rdi, 0
    mov rax, 60
    syscall
