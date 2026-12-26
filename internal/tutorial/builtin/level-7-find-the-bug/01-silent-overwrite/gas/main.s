# Takes in one line of sales, one digit each, and prints their total.
# The till has room for 8 sales. Any further ones are left out.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC, PRINT_STRING and NEWLINE

.section .rodata
total_label:
    .asciz "total: "

.section .bss
line:
    .skip 64                     # the digits as typed
sales:
    .skip 64                     # 8 sales of 8 bytes each
total:
    .skip 8                      # the sum of the sales

.section .text
.global _start

_start:
    mov rax, 0                   # read
    mov rdi, 0
    lea rsi, [rip + line]
    mov rdx, 64
    syscall

    mov rbx, rax                 # number of bytes received
    call record

    PRINT_STRING total_label
    mov rax, [rip + total]
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# record: stores each digit of line in sales and adds it to total.
# It takes the number of bytes in rbx.
record:
    lea rsi, [rip + line]
    lea rdi, [rip + sales]
    mov rcx, 0                   # the number of the sale, counted from 0
next:
    cmp rcx, rbx
    jae done                     # no bytes left
    movzx rax, byte ptr [rsi + rcx]
    cmp rax, '0'
    jb done                      # the newline
    cmp rcx, 8
    ja done                      # the till is full
    sub rax, '0'
    mov [rdi + rcx * 8], rax
    add [rip + total], rax       # @sum
    inc rcx
    jmp next
done:
    ret
