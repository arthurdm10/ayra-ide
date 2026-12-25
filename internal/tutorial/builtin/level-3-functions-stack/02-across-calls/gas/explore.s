# Lesson 2: what is left in the registers after a call.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rbx, 10
    mov rcx, 20
    mov rdi, 4
    call times_100               # @call-1
    mov rdi, 5                   # @after-1
    call times_100               # @call-2
    mov rdi, 0                   # @after-2
    mov rax, 60
    syscall

# times_100(n): n*100 in rax
times_100:
    push rbx
    mov rbx, rdi
    mov rcx, 100
    imul rbx, rcx
    mov rax, rbx
    pop rbx
    ret
