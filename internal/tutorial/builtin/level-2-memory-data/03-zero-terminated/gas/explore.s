# Lesson 3: load the bytes of a string, then count them up to the zero.
.intel_syntax noprefix

.section .rodata
text:
    .asciz "Hi!"                 # @text
text_end:

.section .text
.global _start

_start:
    lea rbx, [rip + text]
    movzx eax, byte ptr [rbx]    # @first
    movzx eax, byte ptr [rbx + 3]    # @last
    lea rdx, [rip + text_end]    # @after-last
    sub rdx, rbx                 # @size
    mov rcx, 0                   # @count
next:
    cmp byte ptr [rbx + rcx], 0
    je counted
    add rcx, 1
    jmp next
counted:
    mov rdi, 0                   # @counted
    mov rax, 60
    syscall
