# Lesson 3: open a small file and read it to its end.
.intel_syntax noprefix

.section .rodata
path:
    .asciz "tide.txt"

.section .bss
buffer:
    .space 64

.section .text
.global _start

_start:
    mov rax, 2                   # open
    lea rdi, [rip + path]
    mov rsi, 0                   # only for reading
    syscall                      # @open
    mov rbx, rax                 # @opened

    mov rax, 0                   # read
    mov rdi, rbx
    lea rsi, [rip + buffer]
    mov rdx, 64
    syscall                      # 21 bytes, the whole file
    mov r12, rax

    mov rax, 0
    mov rdi, rbx
    lea rsi, [rip + buffer]
    mov rdx, 64
    syscall                      # @read-again
    mov r12, rax                 # @read-end

    mov rax, 3                   # close
    mov rdi, rbx
    syscall

    mov rdi, 0
    mov rax, 60
    syscall
