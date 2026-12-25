# Lesson 1: the same write call twice, once with a descriptor that is not open.
.intel_syntax noprefix

.section .rodata
msg:
    .ascii "ready\n"
msg_len = . - msg

.section .text
.global _start

_start:
    mov rax, 1                   # write
    mov rdi, 1                   # standard output
    lea rsi, [rip + msg]
    mov rdx, OFFSET msg_len
    syscall                      # @good-write
    mov rbx, rax                 # @good-result

    mov rax, 1
    mov rdi, 99                  # nothing is open under this number
    lea rsi, [rip + msg]
    mov rdx, OFFSET msg_len
    syscall                      # @bad-write
    mov rbx, rax                 # @bad-result

    mov rdi, 0
    mov rax, 60
    syscall
