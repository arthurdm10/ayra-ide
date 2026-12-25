; Lesson 1: add up a week of step counts, then find the warmest night.
default rel
%include "io64.inc"              ; PRINT_DEC and NEWLINE

section .rodata
steps:
    dd 4000, 6500, 3000, 8000, 5000
steps_end:
nights:
    dd -12, -7, -30, -9          ; degrees
nights_end:

section .text
global _start

_start:
    lea rdi, [rel steps]
    lea rsi, [rel steps_end]
    sub rsi, rdi                 ; the size in bytes
    shr rsi, 2                   ; 4 bytes each, so this is the count
    call sum
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rel nights]
    lea rsi, [rel nights_end]
    sub rsi, rdi
    shr rsi, 2
    call largest
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; sum(p, n): address in rdi, count in rsi, total in rax
sum:
    mov rax, 0                   ; the total
    mov rcx, 0                   ; the index
next_day:
    movsxd rdx, dword [rdi + rcx*4]        ; @load
    add rax, rdx                 ; @add
    add rcx, 1
    cmp rcx, rsi
    jne next_day
    ret                          ; @sum-done

; largest(p, n): address in rdi, count in rsi, the largest item in rax
largest:
    movsxd rax, dword [rdi]      ; the largest so far  @largest
    lea rsi, [rdi + rsi*4]       ; the address after the last item
next_night:
    add rdi, 4
    cmp rdi, rsi
    je largest_done
    movsxd rdx, dword [rdi]
    cmp rdx, rax
    jle next_night
    mov rax, rdx
    jmp next_night
largest_done:
    ret
