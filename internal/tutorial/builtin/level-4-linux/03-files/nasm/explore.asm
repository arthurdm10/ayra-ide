; Lesson 3: open a small file and read it to its end.
default rel

section .rodata
path:
    db "tide.txt", 0

section .bss
buffer:
    resb 64

section .text
global _start

_start:
    mov rax, 2                   ; open
    lea rdi, [rel path]
    mov rsi, 0                   ; only for reading
    syscall                      ; @open
    mov rbx, rax                 ; @opened

    mov rax, 0                   ; read
    mov rdi, rbx
    lea rsi, [rel buffer]
    mov rdx, 64
    syscall                      ; 21 bytes, the whole file
    mov r12, rax

    mov rax, 0
    mov rdi, rbx
    lea rsi, [rel buffer]
    mov rdx, 64
    syscall                      ; @read-again
    mov r12, rax                 ; @read-end

    mov rax, 3                   ; close
    mov rdi, rbx
    syscall

    mov rdi, 0
    mov rax, 60
    syscall
