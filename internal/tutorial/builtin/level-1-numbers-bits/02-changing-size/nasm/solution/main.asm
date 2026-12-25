; Lesson 2: add up two lists of one-byte numbers and print the totals.
default rel
%include "io64.inc"              ; PRINT_DEC and NEWLINE

section .rodata
readings:
    db 12, 200, 7, 90            ; unsigned, 0 to 255
readings_end:
changes:
    db 5, -3, -10, 2, -1         ; signed, -128 to 127
changes_end:

section .text
global _start

_start:
    lea rdi, [rel readings]
    lea rdx, [rel readings_end]
    mov rsi, rdx
    sub rsi, rdi                 ; how many bytes there are
    call sum_unsigned
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rel changes]
    lea rdx, [rel changes_end]
    mov rsi, rdx
    sub rsi, rdi
    call sum_signed
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; sum_unsigned(p, n): address in rdi, count in rsi, total in rax
sum_unsigned:
    mov rax, 0                   ; the total
    mov rcx, 0                   ; the index
next_reading:
    movzx edx, byte [rdi + rcx]  ; @load
    add rax, rdx                 ; @add
    add rcx, 1
    cmp rcx, rsi
    jne next_reading
    ret                          ; @sum-done

; sum_signed(p, n): the same, for signed bytes
sum_signed:
    mov rax, 0                   ; @signed
    mov rcx, 0
next_change:
    movsx rdx, byte [rdi + rcx]
    add rax, rdx
    add rcx, 1
    cmp rcx, rsi
    jne next_change
    ret
