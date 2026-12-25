; Practice: one for you, one for me.
default rel

section .rodata
before:
    db "One for "
before_len equ $ - before
you:
    db "you"
you_len equ $ - you
after:
    db ", one for me.", 10
after_len equ $ - after

section .bss
person:
    resb 64

section .text
global _start

_start:
    mov rax, 0                   ; @two-fer
    mov rdi, 0
    lea rsi, [rel person]
    mov rdx, 64
    syscall
    mov rbx, rax                 ; the length of the name
    cmp rbx, 0
    jle no_name                  ; the input is empty
    cmp byte [rsi + rbx - 1], 10
    jne have_length
    sub rbx, 1                   ; leave the newline out
have_length:
    lea r12, [rel person]
    cmp rbx, 0
    jne say_it
no_name:
    lea r12, [rel you]
    mov rbx, you_len

say_it:
    lea rdi, [rel before]
    mov rsi, before_len
    call print
    mov rdi, r12
    mov rsi, rbx
    call print
    lea rdi, [rel after]
    mov rsi, after_len
    call print

    mov rdi, 0
    mov rax, 60
    syscall

; print(text, length): writes the text to standard output
print:
    mov rdx, rsi
    mov rsi, rdi
    mov rdi, 1
    mov rax, 1
    syscall
    ret
