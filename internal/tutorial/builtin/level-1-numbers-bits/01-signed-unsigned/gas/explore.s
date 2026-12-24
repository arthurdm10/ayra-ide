# Lesson 1: step through this file and predict the jumps and the flags.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov al, 100
    mov bl, 200              # the same bits as -56
    cmp al, bl               # @cmp
    mov rcx, 1               # @before-jl
    jl signed_less
    mov rcx, 0
signed_less:
    mov rdx, 1               # @before-jb
    jb unsigned_less
    mov rdx, 0
unsigned_less:
    mov al, 100              # @second-part
    add al, 100              # @add-signed
    mov al, 200              # @after-signed
    add al, 100              # @add-unsigned
    mov rdi, 0               # @end
    mov rax, 60
    syscall
