; Lesson 1: reach the items of an array by index, then by moving a pointer.
default rel

section .rodata
numbers:
    dd 5, 10, 15, 20             ; four 4-byte integers  @data
numbers_end:

section .text
global _start

_start:
    lea rbx, [rel numbers]
    lea rdx, [rel numbers_end]
    mov rcx, 1
    mov eax, [rbx + rcx*4]       ; @index
    mov eax, [rbx + rcx*8]       ; @scale8
    mov rax, [rbx + rcx*4]       ; @load8
    add rbx, 4                   ; @step
    add rbx, 4
    mov eax, [rbx]               ; @pointer
    sub rdx, rbx                 ; @left
    mov rdi, 0                   ; @end
    mov rax, 60
    syscall
