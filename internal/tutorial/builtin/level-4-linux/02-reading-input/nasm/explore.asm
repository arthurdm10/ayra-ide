; Lesson 2: read a line, cut the newline off and measure what is left.
default rel

section .bss
line:
    resb 16

section .text
global _start

_start:
    mov rax, 0                   ; read
    mov rdi, 0                   ; standard input
    lea rsi, [rel line]
    mov rdx, 15                  ; at most 15 bytes
    syscall                      ; @typed
    mov rbx, rax                 ; @read-result

    lea rsi, [rel line]
    mov byte [rsi + rbx - 1], 0
    mov rcx, 0                   ; @measure
next:
    cmp byte [rsi + rcx], 0
    je measured
    add rcx, 1
    jmp next
measured:
    mov rbx, rcx                 ; @measured

    mov rdi, 0
    mov rax, 60
    syscall
