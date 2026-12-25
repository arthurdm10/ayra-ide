# Lesson 1: a function with a frame and two locals.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rdi, 7
    call square_plus_5
    mov rdi, rax
    mov rax, 60
    syscall

# square_plus_5(n): n*n + 5 in rax
square_plus_5:
    push rbp                     # @enter
    mov rbp, rsp
    sub rsp, 32
    mov [rbp - 8], rdi           # @first-local
    mov qword ptr [rbp - 16], 5
    mov rax, [rsp + 24]          # @load
    imul rax, rax                # @loaded
    add rax, [rbp - 16]
    mov rsp, rbp                 # @leave
    pop rbp                      # @restore
    ret                          # @return
