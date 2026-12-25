; Lesson 5: step through this file to see memory operands and the stack.
default rel

section .data
numbers:
    dq 10, 20, 30, 40                   ; four 8-byte integers
value:
    dq 0x1234

section .text
global _start

_start:
    lea rbx, [rel numbers]              ; @lea
    mov rax, [rbx + 8]                  ; @load
    lea rdx, [rbx + 8]                  ; @address
    mov rcx, 1                          ; @one
    mov rax, [rbx + rcx*8 + 16]         ; @index
    mov byte [rel value], 0xff          ; @byte
    mov rbx, rsp                        ; @save
    push 7                              ; @push
    push 9                              ; @after-push
    pop rax                             ; @pop
    pop rcx                             ; @after-pop
    mov rdi, 0                          ; @end
    mov rax, 60
    syscall
