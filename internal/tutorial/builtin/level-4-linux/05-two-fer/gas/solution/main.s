# Practice: one for you, one for me.
.intel_syntax noprefix

.section .rodata
before:
    .ascii "One for "
before_len = . - before
you:
    .ascii "you"
you_len = . - you
after:
    .ascii ", one for me.\n"
after_len = . - after

.section .bss
person:
    .space 64

.section .text
.global _start

_start:
    mov rax, 0                   # @two-fer
    mov rdi, 0
    lea rsi, [rip + person]
    mov rdx, 64
    syscall
    mov rbx, rax                 # the length of the name
    cmp rbx, 0
    jle no_name                  # the input is empty
    cmp byte ptr [rsi + rbx - 1], 10
    jne have_length
    sub rbx, 1                   # leave the newline out
have_length:
    lea r12, [rip + person]
    cmp rbx, 0
    jne say_it
no_name:
    lea r12, [rip + you]
    mov rbx, OFFSET you_len

say_it:
    lea rdi, [rip + before]
    mov rsi, OFFSET before_len
    call print
    mov rdi, r12
    mov rsi, rbx
    call print
    lea rdi, [rip + after]
    mov rsi, OFFSET after_len
    call print

    mov rdi, 0
    mov rax, 60
    syscall

# print(text, length): writes the text to standard output
print:
    mov rdx, rsi
    mov rsi, rdi
    mov rdi, 1
    mov rax, 1
    syscall
    ret
