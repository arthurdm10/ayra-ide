; Lesson 4: what the stack holds when a program starts.
default rel

section .text
global _start

_start:
    mov rbx, [rsp]               ; @count
    mov rsi, [rsp + 8]           ; @counted
    mov rsi, [rsp + 16]
    movzx ecx, byte [rsi]        ; @first-byte
    mov rdx, 0                   ; @first-byte-read

    mov rdi, 0
    mov rax, 60
    syscall
