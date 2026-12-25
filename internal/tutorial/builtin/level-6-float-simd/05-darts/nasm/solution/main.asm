; Practice: how many points is a dart worth?
default rel
%include "io64.inc"              ; GET_DEC, PRINT_DEC and NEWLINE

section .rodata
align 8, db 0
ten:
    dq 10.0
inner:                           ; the radius of each circle, squared
    dq 1.0
middle:
    dq 25.0
outer:
    dq 100.0

section .text
global _start

_start:
    GET_DEC rax                  ; x in tenths, so 35 is 3.5
    cvtsi2sd xmm0, rax
    divsd xmm0, [rel ten]
    GET_DEC rax                  ; y in tenths
    cvtsi2sd xmm1, rax
    divsd xmm1, [rel ten]
    call score
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; score(x, y): doubles in xmm0 and xmm1; the points in rax
score:
    mulsd xmm0, xmm0             ; @score
    mulsd xmm1, xmm1
    addsd xmm0, xmm1             ; the distance, squared
    mov rax, 10
    comisd xmm0, [rel inner]
    jbe score_done
    mov rax, 5
    comisd xmm0, [rel middle]
    jbe score_done
    mov rax, 1
    comisd xmm0, [rel outer]
    jbe score_done
    mov rax, 0
score_done:
    ret
