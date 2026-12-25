# Practice: one for you, one for me.
.intel_syntax noprefix

.section .text
.global _start

_start:
    # Write your code here.  @two-fer

    mov rdi, 0
    mov rax, 60
    syscall
