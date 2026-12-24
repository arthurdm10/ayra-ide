# Practice: decide whether a year is a leap year.
.intel_syntax noprefix
.include "io64.s"            # GET_DEC, PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    GET_DEC rdi              # read a number from the input
    call leap_year
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# leap_year(year): year in rdi; result in rax, 1 for a leap year and 0 otherwise
leap_year:
    mov rax, 0               # replace this line with your code  @leap
    ret
