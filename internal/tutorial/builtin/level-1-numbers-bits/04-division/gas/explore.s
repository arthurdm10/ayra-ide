# Lesson 4: step through this file and predict what div and idiv leave behind.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rax, 200
    mov rcx, 7
    mov rdx, 0
    div rcx                  # @div-1
    mov rax, 45              # @after-div-1
    mov rcx, 6
    mov rdx, 0
    div rcx                  # @div-2
    mov rax, -7              # @after-div-2
    mov rcx, 2
    cqo                      # @cqo
    idiv rcx                 # @idiv
    mov rax, -7              # @after-idiv
    sar rax, 1               # @sar
    mov rdi, 0               # @end
    mov rax, 60
    syscall
