; Reads a count and that many numbers, then prints their total and the largest.
default rel
%include "io64.inc"             ; PRINT_DEC and NEWLINE

section .bss
numbers:
    resq    32                  ; room for 32 numbers

section .text
global _start

_start:
    lea     rdi, [numbers]
    call    read_list           ; rax = how many were read
    mov     rbx, rax

    lea     rdi, [numbers]
    mov     rsi, rbx
    call    total
    PRINT_DEC rax
    NEWLINE
    call    largest             ; rdi and rsi are still set
    PRINT_DEC rax
    NEWLINE

    xor     edi, edi
    mov     eax, 60             ; exit
    syscall

; Three functions over an array of signed 64-bit numbers. Each one takes
;   rdi = the array
;   rsi = how many numbers, at least 1
; returns its result in rax and changes rcx. rdi and rsi stay as they were.

; total: the sum.
total:
    xor     eax, eax
    xor     ecx, ecx
.next:
    add     rax, [rdi + rcx*8]
    inc     rcx
    cmp     rcx, rsi
    jl      .next
    ret

; largest: the largest number.
largest:
    mov     rax, [rdi]
    mov     ecx, 1
.next:
    cmp     rcx, rsi
    jge     .done
    cmp     [rdi + rcx*8], rax
    cmovg   rax, [rdi + rcx*8]
    inc     rcx
    jmp     .next
.done:
    ret

; smallest: the smallest number.
smallest:
    mov     rax, [rdi]
    mov     ecx, 1
.next:
    cmp     rcx, rsi
    jge     .done
    cmp     [rdi + rcx*8], rax
    cmovl   rax, [rdi + rcx*8]
    inc     rcx
    jmp     .next
.done:
    ret

; The library, after the exit call too.
%include "lib/input.inc"
