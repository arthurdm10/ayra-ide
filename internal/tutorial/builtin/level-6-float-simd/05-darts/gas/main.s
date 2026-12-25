# Practice: how many points is a dart worth?
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
.balign 8
ten:
    .double 10.0

.section .text
.global _start

_start:
    GET_DEC rax                  # x in tenths, so 35 is 3.5
    cvtsi2sd xmm0, rax
    divsd xmm0, [rip + ten]
    GET_DEC rax                  # y in tenths
    cvtsi2sd xmm1, rax
    divsd xmm1, [rip + ten]
    call score
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# score(x, y): doubles in xmm0 and xmm1; the points in rax
score:
    mov rax, 0                   # replace this line with your code  @score
    ret
