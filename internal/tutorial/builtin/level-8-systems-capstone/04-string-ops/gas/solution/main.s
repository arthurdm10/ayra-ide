# Lesson 4: put a text into a field of exactly 10 characters.
.intel_syntax noprefix

.section .data
row:
    .ascii "["
field:
    .fill 10, 1, '#'             # old contents
    .ascii "]\n"

.section .bss
line:
    .skip 64

.section .text
.global _start

_start:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + line]
    mov rdx, 64
    syscall
    mov rdx, 0                   # length of the text without its newline
    cmp rax, 1
    jl have_length
    mov rdx, rax
    cmp byte ptr [rsi + rax - 1], 10
    jne have_length
    sub rdx, 1
have_length:
    lea rdi, [rip + field]
    call fill_field

    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + row]
    mov rdx, 13                  # [, the field, ] and a newline
    syscall

    mov rdi, 0
    mov rax, 60
    syscall

# fill_field(field, text, length): writes exactly 10 characters
#   rdi  address of the field
#   rsi  address of the text
#   rdx  length of the text, 0 or more
fill_field:
    mov rcx, rdx                 # @fill
    cmp rcx, 10
    jle fits
    mov rcx, 10
fits:
    mov rdx, 10
    sub rdx, rcx                 # room left for dots
    cld
    rep movsb
    mov rcx, rdx
    mov al, '.'
    rep stosb
    ret
