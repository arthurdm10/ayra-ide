; Takes in one line of sales, one digit each, and prints their total.
; The till has room for 8 sales. Any further ones are left out.
default rel
%include "io64.inc"              ; PRINT_DEC, PRINT_STRING and NEWLINE

section .rodata
total_label:
    db "total: ", 0

section .bss
line:
    resb 64                      ; the digits as typed
sales:
    resq 8                       ; 8 sales of 8 bytes each
total:
    resq 1                       ; the sum of the sales

section .text
global _start

_start:
    mov rax, 0                   ; read
    mov rdi, 0
    lea rsi, [line]
    mov rdx, 64
    syscall

    mov rbx, rax                 ; number of bytes received
    call record

    PRINT_STRING total_label
    mov rax, [total]
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; record: stores each digit of line in sales and adds it to total.
; It takes the number of bytes in rbx.
record:
    lea rsi, [line]
    lea rdi, [sales]
    mov rcx, 0                   ; the number of the sale, counted from 0
next:
    cmp rcx, rbx
    jae done                     ; no bytes left
    movzx rax, byte [rsi + rcx]
    cmp rax, '0'
    jb done                      ; the newline
    cmp rcx, 8
    ja done                      ; the till is full
    sub rax, '0'
    mov [rdi + rcx * 8], rax
    add [total], rax             ; @sum
    inc rcx
    jmp next
done:
    ret
