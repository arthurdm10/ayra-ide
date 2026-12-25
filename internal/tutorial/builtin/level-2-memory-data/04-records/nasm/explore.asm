; Lesson 4: load bytes as one number, and measure the gap inside a record.
default rel

section .rodata
four:
    db 0x12, 0x34, 0x56, 0x78    ; @four

align 8, db 0                    ; start at a multiple of 8
kind:
    db 7                         ; @kind
align 8, db 0
size:
    dq 1000                      ; @size

section .text
global _start

_start:
    mov eax, [rel four]          ; @load
    bswap eax                    ; @swap
    lea rbx, [rel kind]          ; @after-swap
    lea rcx, [rel size]
    sub rcx, rbx                 ; @offset
    mov rdi, 0                   ; @end
    mov rax, 60
    syscall
