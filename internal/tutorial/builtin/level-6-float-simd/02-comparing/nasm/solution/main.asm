; Lesson 2: the larger of two numbers, and the largest of many.
default rel
%include "io64.inc"              ; GET_DEC, PRINT_DEC and NEWLINE

section .rodata
align 8, db 0
low:
    dq 2.5
high:
    dq 4.0
ten:
    dq 10.0

section .data
align 8, db 0
items:                           ; full of old values, as memory often is
    %rep 50
    dq 5000.5
    %endrep

section .text
global _start

_start:
    movsd xmm0, [rel low]
    movsd xmm1, [rel high]
    call larger
    mulsd xmm0, [rel ten]
    cvtsd2si rbx, xmm0
    PRINT_DEC rbx                ; in tenths  @first
    NEWLINE
    movsd xmm0, [rel high]
    movsd xmm1, [rel low]
    call larger
    mulsd xmm0, [rel ten]
    cvtsd2si rbx, xmm0
    PRINT_DEC rbx
    NEWLINE

    GET_DEC r12                  ; how many numbers, 1 to 40
    lea rax, [r12 - 1]
    cmp rax, 39
    ja exit
    lea rbx, [rel items]
    mov r13, 0
read_item:
    GET_DEC rax                  ; in tenths, so 25 is 2.5
    cvtsi2sd xmm0, rax
    divsd xmm0, [rel ten]
    movsd [rbx + r13*8], xmm0
    add r13, 1
    cmp r13, r12
    jne read_item

    mov rdi, rbx
    mov rsi, r12
    call largest
    mulsd xmm0, [rel ten]
    cvtsd2si rax, xmm0
    PRINT_DEC rax                ; in tenths again
    NEWLINE

exit:
    mov rdi, 0
    mov rax, 60
    syscall

; larger(a, b): the larger of the doubles in xmm0 and xmm1, in xmm0
larger:
    comisd xmm0, xmm1
    ja keep                      ; @larger
    movsd xmm0, xmm1
keep:
    ret

; largest(p, n): address of doubles in rdi, count in rsi; the largest in xmm0
largest:
    movsd xmm0, [rdi]            ; the largest so far  @largest
    mov rcx, 1
next_item:
    cmp rcx, rsi
    jge largest_done
    comisd xmm0, [rdi + rcx*8]
    jae not_larger
    movsd xmm0, [rdi + rcx*8]
not_larger:
    add rcx, 1
    jmp next_item
largest_done:
    ret
