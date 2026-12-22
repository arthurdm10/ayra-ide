# Lesson 2: exit with (a + b) * c as the status.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rax, 6         # a
    mov rcx, 4         # b
    mov rdx, 5         # c
    # Work out (a + b) * c here.  @compute
    add rax, rcx       # a + b
    imul rax, rdx      # (a + b) * c
    mov rdi, rax       # the status to report  @status
    mov rax, 60        # exit
    syscall
