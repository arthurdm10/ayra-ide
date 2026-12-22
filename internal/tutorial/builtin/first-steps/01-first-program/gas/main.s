# Lesson 1: a program that ends and reports a status.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mvo rax, 60        # 60 is the number of the exit system call
    mov rdi, 0         # the status to report  @status
    syscall            # ask the kernel to run the call
