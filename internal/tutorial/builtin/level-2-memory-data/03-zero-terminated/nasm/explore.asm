; Lesson 3: load the bytes of a string, then count them up to the zero.
default rel

section .rodata
text:
    db "Hi!", 0                  ; @text
text_end:

section .text
global _start

_start:
    lea rbx, [rel text]
    movzx eax, byte [rbx]        ; @first
    movzx eax, byte [rbx + 3]    ; @last
    lea rdx, [rel text_end]      ; @after-last
    sub rdx, rbx                 ; @size
    mov rcx, 0                   ; @count
next:
    cmp byte [rbx + rcx], 0
    je counted
    add rcx, 1
    jmp next
counted:
    mov rdi, 0                   ; @counted
    mov rax, 60
    syscall
