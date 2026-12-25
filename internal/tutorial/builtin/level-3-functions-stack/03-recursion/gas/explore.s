# Lesson 3: a function that calls itself.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rbx, rsp                 # where the stack is before the first call
    mov rdi, 3
    call sum_to                  # @first-call
    mov rdi, rax                 # @result
    mov rax, 60
    syscall

# sum_to(n): n + (n-1) + ... + 1 + 0 in rax
sum_to:
    push rdi                     # @save
    cmp rdi, 0
    je bottom
    sub rdi, 1
    call sum_to
    add rax, [rsp]               # @add
    pop rdi
    ret
bottom:
    mov rax, [rsp + 16]          # @bottom
    mov rax, 0                   # @looked
    pop rdi                      # @unwind
    ret
