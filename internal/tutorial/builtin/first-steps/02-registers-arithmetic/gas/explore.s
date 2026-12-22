# Lesson 2: step through this file and predict rax before each line runs.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rax, 5                    # @mov
    add rax, 7                    # @add
    mov rcx, 3                    # @rcx
    sub rax, rcx                  # @sub
    mov rax, 0x1122334455667788   # @pattern
    mov al, 1                     # @al
    mov eax, 1                    # @eax
    sub al, 2                     # @wrap
    mov rdi, 0                    # @end
    mov rax, 60
    syscall
