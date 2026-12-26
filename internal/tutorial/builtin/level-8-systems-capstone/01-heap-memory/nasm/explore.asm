; Lesson 1: ask Linux for memory with mmap, then ask the C library with malloc.
default rel

section .text
global main
extern malloc
extern free

main:
    push rbx
    push r12                     ; @second-push
    sub rsp, 8                   ; @adjust

    mov rax, 9                   ; mmap
    mov rdi, 0                   ; Linux picks the address
    mov rsi, 100                 ; this many bytes
    mov rdx, 3                   ; to read and to write
    mov r10, 0x22                ; private, and not from a file
    mov r8, -1                   ; so there is no descriptor
    mov r9, 0                    ; and no position in a file
    syscall                      ; @map
    mov rbx, rax                 ; @mapped

    mov rcx, [rbx + 48]          ; @fresh
    mov qword [rbx + 48], 7      ; @store

    mov rax, 11                  ; munmap
    mov rdi, rbx                 ; the address from mmap
    mov rsi, 100                 ; the same number of bytes
    syscall

    mov rax, 9                   ; mmap again, for 0 bytes
    mov rdi, 0
    mov rsi, 0
    mov rdx, 3
    mov r10, 0x22
    mov r8, -1
    mov r9, 0
    syscall                      ; @map-nothing
    mov rcx, rax                 ; @nothing

    mov rdi, 100                 ; malloc(100)
    call malloc                  ; @malloc
    mov r12, rax
    mov qword [r12], 7
    mov rdi, r12                 ; free takes the address and no length
    call free

    mov rdi, -1                  ; unsigned, this is the largest number there is
    call malloc                  ; @malloc-huge
    mov rcx, rax                 ; @huge

    mov eax, 0
    add rsp, 8
    pop r12
    pop rbx
    ret

section .note.GNU-stack noalloc noexec nowrite progbits ; tells the linker: no code on the stack
